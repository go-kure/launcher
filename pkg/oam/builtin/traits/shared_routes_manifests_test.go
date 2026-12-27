package traits_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

// ingressYAML is one Ingress that routes path of shop.example.com. class and
// annotation are left out where empty.
func ingressYAML(class, annotation, path, pathType string) string {
	doc := "apiVersion: networking.k8s.io/v1\nkind: Ingress\nmetadata:\n  name: raw\n"
	if annotation != "" {
		doc += "  annotations:\n    " + annotation + "\n"
	}
	doc += "spec:\n"
	if class != "" {
		doc += "  ingressClassName: " + class + "\n"
	}
	return doc + "  rules:\n  - host: shop.example.com\n    http:\n      paths:\n      - path: " + path +
		"\n        pathType: " + pathType + "\n        backend:\n          service:\n            name: api\n            port:\n              number: 80\n"
}

// withManifests transforms one application of a manifests component of source,
// and of more beside it, and returns it with the report lines of the transform.
func withManifests(t *testing.T, name string, source map[string]any, more ...oam.Component) (oam.ApplicationRoutes, []string) {
	t.Helper()
	tr := platformAnnotationsTransformer()
	tr.RegisterComponent("manifests", &components.ManifestsHandler{})
	var lines []string
	tr.SetWarningHandler(func(line string) { lines = append(lines, line) })
	app := webWithTrait(oam.Trait{})
	app.Spec.Components = append([]oam.Component{{Name: "raw", Type: "manifests", Properties: source}}, more...)
	cluster, err := tr.Transform(app, oam.TransformContext{Namespace: "default", Classes: exposeClasses()})
	if err != nil {
		t.Fatalf("Transform %s: %v", name, err)
	}
	return oam.ApplicationRoutes{Application: name, Cluster: cluster}, lines
}

func strippingWeb() oam.Component {
	props := shopProps("/app")
	props["stripPath"] = true
	return oam.Component{
		Name: "web", Type: "webservice", Properties: map[string]any{"image": "nginx:1.25", "port": 8080},
		Traits: []oam.Trait{{Type: "expose", Properties: props}},
	}
}

func unwrittenLines(lines []string) []string {
	var out []string
	for _, line := range lines {
		if strings.Contains(line, "an Ingress it carries") {
			out = append(out, line)
		}
	}
	return out
}

// Launcher writes the paths of no Ingress a component carries as manifests; a
// line says so where a pattern reading changes one, in a build and across
// applications (go-kure/launcher#2213).
func TestUnwrittenIngressLine(t *testing.T) {
	const canary = `nginx.ingress.kubernetes.io/canary: "true"`
	list := "apiVersion: v1\nkind: List\nitems:\n- " +
		strings.ReplaceAll(strings.TrimRight(ingressYAML("nginx", "", "/api", "Prefix"), "\n"), "\n", "\n  ") + "\n"
	for _, c := range []struct {
		name string
		yaml string
		want bool
	}{
		{"a prefix path", ingressYAML("nginx", "", "/api", "Prefix"), true},
		{"no class", ingressYAML("", "", "/api", "Prefix"), true},
		{"in a list", list, true},
		{"the root", ingressYAML("nginx", "", "/", "Prefix"), false},
		{"another class", ingressYAML("traefik", "", "/api", "Prefix"), false},
		{"another class by its annotation", ingressYAML("", `kubernetes.io/ingress.class: traefik`, "/api", "Prefix"), false},
		{"the class by its annotation", ingressYAML("", `kubernetes.io/ingress.class: nginx`, "/api", "Prefix"), true},
		{"a canary", ingressYAML("nginx", canary, "/api", "Prefix"), false},
		{"an object that is no Ingress", "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: c\n", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			source := map[string]any{"inline": c.yaml}
			want := 0
			if c.want {
				want = 1
			}
			_, lines := withManifests(t, "one/shop", source, strippingWeb())
			if got := unwrittenLines(lines); len(got) != want {
				t.Errorf("one application: lines = %q, want %d", got, want)
			}

			other, lines := withManifests(t, "two/shop", source)
			if got := unwrittenLines(lines); len(got) != 0 {
				t.Errorf("with no stripped path: lines = %q", got)
			}
			across, err := oam.SettleSharedRoutes([]oam.ApplicationRoutes{stripping(t, "one/shop", "/app"), other})
			if err != nil {
				t.Fatalf("SettleSharedRoutes: %v", err)
			}
			got := unwrittenLines(across)
			if len(got) != want {
				t.Fatalf("two applications: lines = %q, want %d", across, want)
			}
			if c.want {
				for _, text := range []string{`component "raw" of application "two/shop"`, `"shop.example.com"`} {
					if !strings.Contains(got[0], text) {
						t.Errorf("line = %q, want it to hold %q", got[0], text)
					}
				}
			}
		})
	}
}

// Where an application strips a path there itself, its own transform has said
// it, and the call does not say it again.
func TestUnwrittenIngressLine_SaidByItsOwnTransform(t *testing.T) {
	source := map[string]any{"inline": ingressYAML("nginx", "", "/api", "Prefix")}
	app, lines := withManifests(t, "one/shop", source, strippingWeb())
	if got := unwrittenLines(lines); len(got) != 1 {
		t.Fatalf("transform: lines = %q, want one", got)
	}
	across, err := oam.SettleSharedRoutes([]oam.ApplicationRoutes{app})
	if err != nil || len(across) != 0 {
		t.Errorf("SettleSharedRoutes = %q, %v, want nothing", across, err)
	}
}

// The line is never a reason for Transform to fail: a component whose source
// cannot be read is left out, the others are still read, and generation returns
// the error.
func TestUnwrittenIngressLine_UnreadableSourceInItsOwnTransform(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	kept := oam.Component{
		Name: "zz-kept", Type: "manifests",
		Properties: map[string]any{"inline": ingressYAML("nginx", "", "/api", "Prefix")},
	}
	app, lines := withManifests(t, "one/shop", map[string]any{"url": srv.URL + "/a.yaml"}, strippingWeb(), kept)
	if got := unwrittenLines(lines); len(got) != 1 || !strings.Contains(got[0], `component "zz-kept"`) {
		t.Errorf("lines = %q, want one for zz-kept", got)
	}
	if _, err := oam.GenerateApplications(app.Cluster); err == nil {
		t.Error("GenerateApplications = nil, want the source to fail")
	}
}

// A source that cannot be read stops the call, as it stops that application's
// own generation.
func TestUnwrittenIngressLine_UnreadableSource(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	other, _ := withManifests(t, "two/shop", map[string]any{"url": srv.URL + "/a.yaml"})
	_, err := oam.SettleSharedRoutes([]oam.ApplicationRoutes{stripping(t, "one/shop", "/app"), other})
	if err == nil || !strings.Contains(err.Error(), `component "raw" of application "two/shop": reading its objects`) {
		t.Errorf("SettleSharedRoutes = %v, want the read error with the component", err)
	}
	if _, err := oam.GenerateApplications(other.Cluster); err == nil {
		t.Error("GenerateApplications = nil, want the same source to fail without the call")
	}
}
