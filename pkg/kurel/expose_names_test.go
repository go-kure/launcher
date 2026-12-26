package kurel

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// These tests pin the names of what an `expose` trait creates
// (go-kure/launcher#2076): the route is called `<component>`, or
// `<component>-<name>`, and the Secret of a managed certificate adds `-tls`.

// exposeAuthored is an `expose` trait with props, to follow another trait.
func exposeAuthored(props string) string {
	return "        - type: expose\n          properties: {" + props + "}\n"
}

// routeNames lists the name of the Ingress or HTTPRoute of kind, and of the
// Secret its certificate is written to.
func routeNames(t *testing.T, docs []map[string]any, kind string) (route, secret string) {
	t.Helper()
	d := docOfKind(docs, kind, "")
	if d == nil {
		t.Fatalf("no %s among %d documents", kind, len(docs))
	}
	route, _ = d["metadata"].(map[string]any)["name"].(string)
	spec, _ := d["spec"].(map[string]any)
	if tls, _ := spec["tls"].([]any); len(tls) == 1 {
		secret, _ = tls[0].(map[string]any)["secretName"].(string)
	}
	return route, secret
}

func TestExposeNames(t *testing.T) {
	long := strings.Repeat("a", 250)
	for _, tc := range []struct {
		name, props, kind, route, secret string
	}{
		{
			name: "unnamed Ingress", props: "class: public, hostnames: [app.example.com]",
			kind: "Ingress", route: "frontend", secret: "frontend-tls",
		},
		{
			name: "named Ingress", props: "class: public, hostnames: [app.example.com], name: admin",
			kind: "Ingress", route: "frontend-admin", secret: "frontend-admin-tls",
		},
		{
			name: "unnamed HTTPRoute", props: "class: internal, hostnames: [app.office.test]",
			kind: "HTTPRoute", route: "frontend",
		},
		{
			name: "named HTTPRoute", props: "class: internal, hostnames: [app.office.test], name: admin",
			kind: "HTTPRoute", route: "frontend-admin",
		},
		{
			name: "a name at the length limit is shortened", props: "class: public, hostnames: [app.example.com], name: " + long,
			kind:   "Ingress",
			route:  oam.ShortenNameWithSuffix("frontend", "-"+long, oam.ShortenLimitSubdomain),
			secret: oam.ShortenNameWithSuffix(oam.ShortenNameWithSuffix("frontend", "-"+long, oam.ShortenLimitSubdomain), "-tls", oam.ShortenLimitSubdomain),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			docs, _ := buildExpose(t, exposeTrait(tc.props), routeProfile)
			route, secret := routeNames(t, docs, tc.kind)
			if route != tc.route || secret != tc.secret {
				t.Errorf("route = %q, secret = %q, want %q and %q", route, secret, tc.route, tc.secret)
			}
		})
	}
}

// TestExposeNames_Twice: two unnamed exposures of one kind name one object, two
// of different kinds name two.
func TestExposeNames_Twice(t *testing.T) {
	public := "class: public, hostnames: [app.example.com]"

	t.Run("one kind", func(t *testing.T) {
		app := exposeTrait(public) + exposeAuthored("class: public, hostnames: [admin.example.com]")
		_, _, err := buildPVCDocsWithProfile(t, app, routeProfile)
		for _, want := range []string{
			`name collision: Ingress.networking.k8s.io "default/frontend" is named by `,
			`component "frontend" traits[0] "expose" (role "ingress", its default)`,
			`component "frontend" traits[1] "expose" (role "ingress", its default)`,
		} {
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("err = %v\nwant it to contain %q", err, want)
			}
		}
	})

	t.Run("two kinds", func(t *testing.T) {
		app := exposeTrait(public) + exposeAuthored("class: internal, hostnames: [app.office.test]")
		docs, _ := buildExpose(t, app, routeProfile)
		if route, _ := routeNames(t, docs, "Ingress"); route != "frontend" {
			t.Errorf("Ingress = %q, want frontend", route)
		}
		if route, _ := routeNames(t, docs, "HTTPRoute"); route != "frontend" {
			t.Errorf("HTTPRoute = %q, want frontend", route)
		}
	})
}

// TestExposeNames_HeldAgainstOtherOwners: the route's name is claimed as any
// other, so a trait or a kind component that names the same object is refused.
func TestExposeNames_HeldAgainstOtherOwners(t *testing.T) {
	public := exposeTrait("class: public, hostnames: [app.example.com]")
	authored := claimIngressTrait + "            name: frontend\n"
	kind := claimKind("edge", "ingress", `        objectName: frontend
        defaultBackend:
          service:
            name: frontend
            port:
              number: 8080
`)
	for name, app := range map[string]string{
		"an authored ingress trait": public + authored,
		"a kind component":          public + kind,
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := buildPVCDocsWithProfile(t, app, routeProfile)
			want := `name collision: Ingress.networking.k8s.io "default/frontend" is named by `
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("err = %v\nwant it to contain %q", err, want)
			}
		})
	}
}

// TestExposeNames_CollisionNamesWhatWasWritten: the refusal names the `expose`
// the author wrote, in its place, not the `ingress` it is lowered to
// (go-kure/launcher#2187).
func TestExposeNames_CollisionNamesWhatWasWritten(t *testing.T) {
	app := exposeApp(claimIngressTrait + "            name: frontend\n" +
		exposeAuthored("class: public, hostnames: [app.example.com]"))
	_, _, err := buildPVCDocsWithProfile(t, app, routeProfile)
	var collision *oam.NameCollisionError
	if !errors.As(err, &collision) {
		t.Fatalf("err = %v, want a *oam.NameCollisionError", err)
	}
	if collision.First.Trait != "ingress" || collision.Second.Trait != "expose" {
		t.Errorf("traits = %q and %q, want %q and %q", collision.First.Trait, collision.Second.Trait, "ingress", "expose")
	}
	for _, want := range []string{
		`component "frontend" trait "expose": name collision: `,
		`component "frontend" traits[1] "expose" (role "ingress", its default)`,
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v\nwant it to contain %q", err, want)
		}
	}
}

// TestExposeNames_NamingHook: the defaults the hook is asked with are the new
// names, and it may rename the route and the Secret of a named exposure too.
func TestExposeNames_NamingHook(t *testing.T) {
	classes := []oam.ClusterClass{
		{Name: "nginx", Type: "networking.k8s.io/v1/IngressClass", Default: true, Serves: []string{"public"}},
		{Name: "letsencrypt", Type: "cert-manager.io/v1/ClusterIssuer", Default: true, Serves: []string{"public"}},
	}
	for _, tc := range []struct{ name, props, route, secret string }{
		{name: "unnamed", props: "hostnames: [app.example.com]", route: "frontend", secret: "frontend-tls"},
		{name: "named", props: "hostnames: [app.example.com], name: admin", route: "frontend-admin", secret: "frontend-admin-tls"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rename := renameBy(map[string]string{
				"ingress " + tc.route:     "shop-route",
				"tls-secret " + tc.secret: "shop-cert",
			})
			defaults := map[oam.NameRole]string{}
			ctx := oam.TransformContext{Classes: classes, Naming: func(req oam.NameRequest) (string, bool) {
				defaults[req.Role] = req.Default
				return rename(req)
			}}
			cluster, apps := namingTransform(t, exposeTrait(tc.props), ctx)
			if defaults[oam.NameRoleIngress] != tc.route || defaults[oam.NameRoleTLSSecret] != tc.secret {
				t.Errorf("defaults = %v, want the Ingress %q and the Secret %q", defaults, tc.route, tc.secret)
			}
			got := generatedNames(cluster, apps)
			if !slices.ContainsFunc(got, func(line string) bool { return strings.HasSuffix(line, ": Ingress default/shop-route") }) {
				t.Errorf("the Ingress was not renamed:\n  %s", strings.Join(got, "\n  "))
			}
		})
	}
}
