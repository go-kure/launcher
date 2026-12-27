package traits_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// exposed transforms one application that exposes its component "web" with
// props, as the application called name on a cluster it shares.
func exposed(t *testing.T, name string, props map[string]any) oam.ApplicationRoutes {
	t.Helper()
	cluster, err := platformAnnotationsTransformer().Transform(webWithTrait(oam.Trait{Type: "expose", Properties: props}),
		oam.TransformContext{Namespace: "default", Classes: exposeClasses()})
	if err != nil {
		t.Fatalf("Transform %s: %v", name, err)
	}
	return oam.ApplicationRoutes{Application: name, Cluster: cluster}
}

func shopProps(path string) map[string]any {
	return map[string]any{"hostnames": []any{"shop.example.com"}, "path": path}
}

// A component that asks for a sign-in on a host name may leave its own paths open
// there, whoever else asks for one: neither one application nor the call reports
// them (go-kure/launcher#2213).
func TestSettleSharedRoutes_OwnOpenPath(t *testing.T) {
	signed := func(path string) oam.Trait {
		props := shopProps(path)
		props["allowedGroups"] = []any{"staff"}
		return oam.Trait{Type: "expose", Properties: props}
	}
	component := func(name string, traits ...oam.Trait) oam.Component {
		return oam.Component{Name: name, Type: "webservice", Properties: map[string]any{"image": "nginx:1.25", "port": 8080}, Traits: traits}
	}
	// signInLines transforms one application of components and returns it with
	// the report lines about a sign-in.
	signInLines := func(t *testing.T, components ...oam.Component) (oam.ApplicationRoutes, []string) {
		t.Helper()
		app := webWithTrait(oam.Trait{})
		app.Spec.Components = components
		var lines []string
		tr := platformAnnotationsTransformer()
		tr.SetWarningHandler(func(line string) {
			if strings.Contains(line, "for a sign-in") {
				lines = append(lines, line)
			}
		})
		cluster, err := tr.Transform(app, oam.TransformContext{Namespace: "default", Classes: exposeClasses()})
		if err != nil {
			t.Fatalf("Transform: %v", err)
		}
		return oam.ApplicationRoutes{Application: components[0].Name, Cluster: cluster}, lines
	}

	// The second expose of a component needs a name of its own.
	public := shopProps("/public")
	public["name"] = "public"
	open := oam.Trait{Type: "expose", Properties: public}
	for _, c := range []struct {
		name  string
		first []oam.Trait
		want  int
	}{
		{"it asks on another path", []oam.Trait{signed("/admin"), open}, 0},
		// The control: with no sign-in of its own, its open path is reported.
		{"it asks for none", []oam.Trait{open}, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, b := component("a", c.first...), component("b", signed("/staff"))
			if _, lines := signInLines(t, a, b); len(lines) != c.want {
				t.Errorf("one application: lines = %q, want %d", lines, c.want)
			}
			appA, _ := signInLines(t, a)
			appB, _ := signInLines(t, b)
			lines, err := oam.SettleSharedRoutes([]oam.ApplicationRoutes{appA, appB})
			if err != nil || len(lines) != c.want {
				t.Errorf("two applications: SettleSharedRoutes = %q, %v, want %d lines", lines, err, c.want)
			}
		})
	}
}

// Two applications transformed one at a time, each with a component "web" on the
// same address, are refused by name of both (go-kure/launcher#2213).
func TestSettleSharedRoutes_TransformedApplications(t *testing.T) {
	t.Run("one address", func(t *testing.T) {
		_, err := oam.SettleSharedRoutes([]oam.ApplicationRoutes{
			exposed(t, "one/shop", shopProps("/api")),
			exposed(t, "two/shop", shopProps("/api")),
		})
		var refusal *oam.RouteError
		if !errors.As(err, &refusal) {
			t.Fatalf("SettleSharedRoutes = %v, want a *oam.RouteError", err)
		}
		got := []string{refusal.Application, refusal.Component, refusal.OtherApplication, refusal.OtherComponent, refusal.Host}
		want := []string{"two/shop", "web", "one/shop", "web", "shop.example.com"}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("refusal = %q, want %q", got, want)
		}
	})

	t.Run("signed in one, open in another", func(t *testing.T) {
		signed := shopProps("/admin")
		signed["allowedGroups"] = []any{"staff"}
		lines, err := oam.SettleSharedRoutes([]oam.ApplicationRoutes{
			exposed(t, "one/shop", signed),
			exposed(t, "two/shop", shopProps("/api")),
		})
		if err != nil {
			t.Fatalf("SettleSharedRoutes: %v", err)
		}
		want := []string{`hostname "shop.example.com": component "web" of application "one/shop" asks for a sign-in; ` +
			`open without one: "/api" (component "web" of application "two/shop")`}
		if !reflect.DeepEqual(lines, want) {
			t.Errorf("lines = %q, want %q", lines, want)
		}
	})

	// One application alone gets no line and generates what it did.
	t.Run("one application", func(t *testing.T) {
		alone := exposed(t, "one/shop", shopProps("/api"))
		lines, err := oam.SettleSharedRoutes([]oam.ApplicationRoutes{alone})
		if err != nil || lines != nil {
			t.Fatalf("SettleSharedRoutes = %q, %v, want nothing", lines, err)
		}
		want := clusterObjects(t, exposed(t, "one/shop", shopProps("/api")).Cluster)
		if got := clusterObjects(t, alone.Cluster); len(want) == 0 || !reflect.DeepEqual(got, want) {
			t.Errorf("objects = %v, want %v", got, want)
		}
	})
}
