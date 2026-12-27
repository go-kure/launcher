package traits_test

import (
	"errors"
	"reflect"
	"regexp"
	"slices"
	"testing"

	"github.com/go-kure/kure/pkg/stack"
	networkingv1 "k8s.io/api/networking/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
	"github.com/go-kure/launcher/pkg/oam/builtin/traits"
)

// ingressApp transforms one application of one ingress component that routes
// path of shop.example.com, as the application called name.
func ingressApp(t *testing.T, name, path string, annotations map[string]any, carried ...oam.Trait) oam.ApplicationRoutes {
	t.Helper()
	tr := platformAnnotationsTransformer()
	tr.RegisterComponent("ingress", &components.IngressHandler{})
	tr.RegisterBuiltinTrait("metadata", &traits.MetadataHandler{})
	props := map[string]any{
		"ingressClassName": "nginx",
		"rules": []any{map[string]any{"host": "shop.example.com", "http": map[string]any{"paths": []any{map[string]any{
			"path": path, "pathType": "Prefix",
			"backend": map[string]any{"service": map[string]any{"name": "api", "port": map[string]any{"number": 80}}},
		}}}}},
	}
	if annotations != nil {
		props["annotations"] = annotations
	}
	app := webWithTrait(oam.Trait{})
	app.Spec.Components = []oam.Component{{Name: "edge", Type: "ingress", Properties: props, Traits: carried}}
	cluster, err := tr.Transform(app, oam.TransformContext{Namespace: "default", Classes: exposeClasses()})
	if err != nil {
		t.Fatalf("Transform %s: %v", name, err)
	}
	return oam.ApplicationRoutes{Application: name, Cluster: cluster}
}

// ingressPaths generates app and returns the paths of its Ingresses.
func ingressPaths(t *testing.T, app oam.ApplicationRoutes) []string {
	t.Helper()
	generated, err := oam.GenerateApplications(app.Cluster)
	if err != nil {
		t.Fatalf("generate %s: %v", app.Application, err)
	}
	var paths []string
	for _, a := range generated {
		for _, p := range a.Objects {
			ing, ok := (*p).(*networkingv1.Ingress)
			if !ok {
				continue
			}
			for _, rule := range ing.Spec.Rules {
				for _, path := range rule.HTTP.Paths {
					paths = append(paths, path.Path)
				}
			}
		}
	}
	slices.Sort(paths)
	return paths
}

func stripping(t *testing.T, name, path string) oam.ApplicationRoutes {
	t.Helper()
	props := shopProps(path)
	props["stripPath"] = true
	return exposed(t, name, props)
}

// callersWrapper is a wrapper of a caller's own around a transformed config.
type callersWrapper struct{ inner stack.ApplicationConfig }

func (w callersWrapper) Generate(app *stack.Application) ([]*client.Object, error) {
	return w.inner.Generate(app)
}

func (w callersWrapper) WrappedApplicationConfig() stack.ApplicationConfig { return w.inner }

// The paths another application routes on a host name that one strips a path on
// are written as patterns by the call, whatever holds its route
// (go-kure/launcher#2213).
func TestSettleSharedRoutes_WritesPatterns(t *testing.T) {
	metadata := oam.Trait{Type: "metadata", Properties: map[string]any{"labels": map[string]any{"team": "shop"}}}
	canary := map[string]any{"nginx.ingress.kubernetes.io/canary": "true"}
	for _, c := range []struct {
		name  string
		other func(t *testing.T) oam.ApplicationRoutes
	}{
		{"an expose trait", func(t *testing.T) oam.ApplicationRoutes { return exposed(t, "two/shop", shopProps("/api")) }},
		{"an ingress component", func(t *testing.T) oam.ApplicationRoutes { return ingressApp(t, "two/shop", "/api", nil) }},
		{"a canary", func(t *testing.T) oam.ApplicationRoutes { return ingressApp(t, "two/shop", "/api", canary) }},
		{"a metadata trait", func(t *testing.T) oam.ApplicationRoutes { return ingressApp(t, "two/shop", "/api", nil, metadata) }},
		{"a caller's wrappers", func(t *testing.T) oam.ApplicationRoutes {
			app := exposed(t, "two/shop", shopProps("/api"))
			var wrap func(*stack.Bundle)
			wrap = func(b *stack.Bundle) {
				for _, a := range b.Applications {
					a.Config = callersWrapper{callersWrapper{a.Config}}
				}
				for _, child := range b.Children {
					wrap(child)
				}
			}
			var walk func(*stack.Node)
			walk = func(n *stack.Node) {
				if n.Bundle != nil {
					wrap(n.Bundle)
				}
				for _, child := range n.Children {
					walk(child)
				}
			}
			walk(app.Cluster.Node)
			return app
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			// The control: alone on the cluster, its path is as written.
			if got := ingressPaths(t, c.other(t)); !reflect.DeepEqual(got, []string{"/api"}) {
				t.Fatalf("paths without the call = %q", got)
			}
			other := c.other(t)
			if _, err := oam.SettleSharedRoutes([]oam.ApplicationRoutes{stripping(t, "one/shop", "/app"), other}); err != nil {
				t.Fatalf("SettleSharedRoutes: %v", err)
			}
			paths := ingressPaths(t, other)
			if len(paths) != 1 {
				t.Fatalf("paths = %q, want one", paths)
			}
			pattern := regexp.MustCompile("(?i)^" + paths[0])
			if !pattern.MatchString("/api/x") || pattern.MatchString("/apis") {
				t.Errorf("path = %q, want a pattern that takes /api/x and not /apis", paths[0])
			}
		})
	}
}

// An application alone, whose own transform wrote its patterns, generates the
// same objects after the call, and is told nothing.
func TestSettleSharedRoutes_OneApplicationAsTransformed(t *testing.T) {
	want := generatedByApp(t, stripping(t, "one/shop", "/app").Cluster)
	app := stripping(t, "one/shop", "/app")
	lines, err := oam.SettleSharedRoutes([]oam.ApplicationRoutes{app})
	if err != nil || len(lines) != 0 {
		t.Fatalf("SettleSharedRoutes = %q, %v, want nothing", lines, err)
	}
	if got := generatedByApp(t, app.Cluster); !reflect.DeepEqual(got, want) {
		t.Errorf("objects = %v, want %v", got, want)
	}
}

// A path the transform already wrote as a pattern is written the same once by
// the call, never a pattern of a pattern.
func TestSettleSharedRoutes_AfterTransformWrotePatterns(t *testing.T) {
	transformed := func() oam.ApplicationRoutes {
		strip := shopProps("/app")
		strip["stripPath"] = true
		plain := shopProps("/api")
		plain["name"] = "plain"
		app := webWithTrait(oam.Trait{Type: "expose", Properties: strip})
		app.Spec.Components[0].Traits = append(app.Spec.Components[0].Traits, oam.Trait{Type: "expose", Properties: plain})
		cluster, err := platformAnnotationsTransformer().Transform(app,
			oam.TransformContext{Namespace: "default", Classes: exposeClasses()})
		if err != nil {
			t.Fatalf("Transform: %v", err)
		}
		return oam.ApplicationRoutes{Application: "one/shop", Cluster: cluster}
	}
	want := ingressPaths(t, transformed())
	if !slices.Contains(want, "/api(/|$)(.*)") {
		t.Fatalf("paths of the transform = %q, want the plain route as a pattern", want)
	}
	app := transformed()
	if _, err := oam.SettleSharedRoutes([]oam.ApplicationRoutes{app, stripping(t, "two/shop", "/other")}); err != nil {
		t.Fatalf("SettleSharedRoutes: %v", err)
	}
	if got := ingressPaths(t, app); !reflect.DeepEqual(got, want) {
		t.Errorf("paths = %q, want %q", got, want)
	}
}

// A route that its transform accepted and that cannot be written as patterns is
// refused by the call.
func TestSettleSharedRoutes_AnnotationOnAPatternHost(t *testing.T) {
	other := ingressApp(t, "two/shop", "/api", map[string]any{"nginx.ingress.kubernetes.io/rewrite-target": "/"})
	_, err := oam.SettleSharedRoutes([]oam.ApplicationRoutes{stripping(t, "one/shop", "/app"), other})
	var refusal *oam.RouteError
	if !errors.As(err, &refusal) {
		t.Fatalf("SettleSharedRoutes = %v, want a *oam.RouteError", err)
	}
	if refusal.Application != "two/shop" || refusal.Component != "edge" || refusal.OtherApplication != "one/shop" {
		t.Errorf("refusal = %#v", refusal)
	}
}
