package traits_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack/layout"
	networkingv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
	"github.com/go-kure/launcher/pkg/oam/builtin/traits"
)

// Tests for go-kure/launcher#2125: networkpolicy, rbac, ingress and httproute
// refuse a workload or Service of a `manifests` or `helmtemplate` component that
// their object, in the application's namespace, cannot reach.

// reachWorkload is a Deployment named name, in namespace ("" writes none),
// running as account ("" names none).
func reachWorkload(name, namespace, account string) string {
	meta := "  name: " + name + "\n"
	if namespace != "" {
		meta += "  namespace: " + namespace + "\n"
	}
	spec := "      containers:\n        - name: c\n          image: ghcr.io/org/app:v1\n"
	if account != "" {
		spec = "      serviceAccountName: " + account + "\n" + spec
	}
	return "apiVersion: apps/v1\nkind: Deployment\nmetadata:\n" + meta +
		"spec:\n  selector:\n    matchLabels:\n      app: " + name +
		"\n  template:\n    metadata:\n      labels:\n        app: " + name + "\n    spec:\n" + spec
}

// reachService is a Service named name, in namespace ("" writes none).
func reachService(name, namespace string) string {
	meta := "  name: " + name + "\n"
	if namespace != "" {
		meta += "  namespace: " + namespace + "\n"
	}
	return "apiVersion: v1\nkind: Service\nmetadata:\n" + meta +
		"spec:\n  selector:\n    app: " + name + "\n  ports:\n    - port: 80\n"
}

func inlineManifests(docs ...string) map[string]any {
	return map[string]any{"inline": strings.Join(docs, "---\n")}
}

func reachTransformer() *oam.Transformer {
	tr := oam.NewTransformer(map[string]oam.ComponentHandler{
		"manifests":      &components.ManifestsHandler{},
		"helmtemplate":   &components.HelmTemplateHandler{},
		"deployment":     &components.DeploymentHandler{},
		"serviceaccount": &components.ServiceAccountHandler{},
	}, nil)
	tr.RegisterBuiltinTrait("networkpolicy", &traits.NetworkPolicyHandler{})
	tr.RegisterBuiltinTrait("rbac", &traits.RBACHandler{})
	tr.RegisterBuiltinTrait("ingress", &traits.IngressHandler{})
	tr.RegisterBuiltinTrait("httproute", &traits.HTTPRouteHandler{})
	tr.RegisterBuiltinTrait("security-context", &traits.SecurityContextHandler{})
	tr.RegisterBuiltinTrait("configmap", &traits.ConfigMapHandler{})
	tr.RegisterBuiltinTraitLowering(traits.ExposeRule{})
	return tr
}

var reachContext = oam.TransformContext{Classes: []oam.ClusterClass{
	{Name: "nginx", Type: "networking.k8s.io/v1/IngressClass", Default: true, Serves: []string{"public"}},
}}

// buildReach transforms one component in the application namespace "default"
// and generates every application.
func buildReach(componentType string, props map[string]any, trs ...oam.Trait) ([]client.Object, error) {
	cluster, err := reachTransformer().Transform(mountApplication(componentType, props, trs...), reachContext)
	if err != nil {
		return nil, err
	}
	apps, err := oam.GenerateApplications(cluster)
	if err != nil {
		return nil, err
	}
	var out []client.Object
	for _, a := range apps {
		for _, o := range a.Objects {
			out = append(out, *o)
		}
	}
	return out, nil
}

func mustBuildReach(t *testing.T, componentType string, props map[string]any, trs ...oam.Trait) []client.Object {
	t.Helper()
	objects, err := buildReach(componentType, props, trs...)
	if err != nil {
		t.Fatalf("expected the document to build: %v", err)
	}
	return objects
}

func reachYAML(t *testing.T, objects []client.Object) string {
	t.Helper()
	var out strings.Builder
	for _, o := range objects {
		b, err := yaml.Marshal(o)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		out.WriteString("---\n")
		out.Write(b)
	}
	return out.String()
}

// subjects returns the subject name of every RoleBinding among objects.
func subjects(objects []client.Object) []string {
	var out []string
	for _, o := range objects {
		if rb, ok := o.(*rbacv1.RoleBinding); ok {
			for _, s := range rb.Subjects {
				out = append(out, s.Name)
			}
		}
	}
	return out
}

func wantSubject(t *testing.T, objects []client.Object, name string) {
	t.Helper()
	if got := subjects(objects); len(got) != 1 || got[0] != name {
		t.Errorf("RoleBinding subjects = %v, want [%s]", got, name)
	}
}

func npTrait() oam.Trait {
	return oam.Trait{Type: "networkpolicy", Properties: map[string]any{"ingress": []any{}}}
}

func rbacTrait(extra map[string]any) oam.Trait {
	props := map[string]any{"rules": []any{map[string]any{
		"apiGroups": []any{""}, "resources": []any{"configmaps"}, "verbs": []any{"get"},
	}}}
	maps.Copy(props, extra)
	return oam.Trait{Type: "rbac", Properties: props}
}

func bindTo(account string) oam.Trait {
	return rbacTrait(map[string]any{"serviceAccountName": account})
}

func ingressTo(backend string) oam.Trait {
	return oam.Trait{Type: "ingress", Properties: map[string]any{"rules": []any{map[string]any{
		"host":  "app.example.com",
		"paths": []any{map[string]any{"path": "/", "backend": backend, "port": 80}},
	}}}}
}

func httpRouteRule(rule map[string]any) oam.Trait {
	return oam.Trait{Type: "httproute", Properties: map[string]any{
		"parentRefs": []any{map[string]any{"name": "gw", "namespace": "gateway-system"}},
		"rules":      []any{rule},
	}}
}

func httpRouteTo(backend string) oam.Trait {
	return httpRouteRule(map[string]any{"backendRefs": []any{map[string]any{"name": backend, "port": 80}}})
}

func exposeTo(backend string) oam.Trait {
	t := ingressTo(backend)
	t.Type = "expose"
	return t
}

func TestTraitReach_NetworkPolicy(t *testing.T) {
	t.Run("a workload of another namespace", func(t *testing.T) {
		_, err := buildReach("manifests", inlineManifests(reachWorkload("api", "jobs", "")), npTrait())
		wantError(t, err, "networkpolicy", `Deployment/api is in namespace "jobs"`, `in namespace "default"`)
	})
	t.Run("one of two workloads elsewhere", func(t *testing.T) {
		_, err := buildReach("manifests", inlineManifests(reachWorkload("web", "", ""), reachWorkload("api", "jobs", "")), npTrait())
		wantError(t, err, `Deployment/api is in namespace "jobs"`)
	})
	t.Run("the application's namespace written or not", func(t *testing.T) {
		unwritten := mustBuildReach(t, "manifests", inlineManifests(reachWorkload("api", "", "")), npTrait())
		written := mustBuildReach(t, "manifests", inlineManifests(reachWorkload("api", "default", "")), npTrait())
		if a, b := reachYAML(t, unwritten), reachYAML(t, written); a != b {
			t.Errorf("builds differ:\n%s\n%s", a, b)
		}
		var policies int
		for _, o := range unwritten {
			if p, ok := o.(*networkingv1.NetworkPolicy); ok && p.Namespace == "default" {
				policies++
			}
		}
		if policies != 1 {
			t.Errorf("got %d policies in default, want 1", policies)
		}
	})
	t.Run("no workload", func(t *testing.T) {
		// Nothing to select (go-kure/launcher#2276).
		_, err := buildReach("manifests", inlineManifests(reachService("api", "jobs")), npTrait())
		wantError(t, err, "networkpolicy", "runs no pods")
	})
}

// A decorating trait before the trait replaces the component's config, so the
// trait reads the objects through the decorator.
func TestTraitReach_BehindADecorator(t *testing.T) {
	securityContext := oam.Trait{Type: "security-context", Properties: map[string]any{"psaLevel": "baseline"}}
	configMap := oam.Trait{Type: "configmap", Properties: map[string]any{
		"name": "settings", "data": map[string]any{"a": "b"},
	}}
	for name, decorating := range map[string]oam.Trait{"security-context": securityContext, "configmap": configMap} {
		for trait, under := range map[string]oam.Trait{"networkpolicy": npTrait(), "rbac": bindTo("runner")} {
			t.Run(name+" before "+trait, func(t *testing.T) {
				_, err := buildReach("manifests", inlineManifests(reachWorkload("api", "jobs", "runner")), decorating, under)
				wantError(t, err, trait, `namespace "jobs"`, `namespace "default"`)
			})
		}
	}
}

func TestTraitReach_Routes(t *testing.T) {
	for name, route := range map[string]func(string) oam.Trait{"ingress": ingressTo, "httproute": httpRouteTo, "expose": exposeTo} {
		t.Run(name, func(t *testing.T) {
			t.Run("a Service of another namespace", func(t *testing.T) {
				_, err := buildReach("manifests", inlineManifests(reachService("api", "jobs")), route("api"))
				wantError(t, err, `Service/api`, `namespace "jobs"`, `namespace "default"`)
			})
			t.Run("the application's namespace written or not", func(t *testing.T) {
				a := reachYAML(t, mustBuildReach(t, "manifests", inlineManifests(reachService("api", "")), route("api")))
				b := reachYAML(t, mustBuildReach(t, "manifests", inlineManifests(reachService("api", "default")), route("api")))
				if a != b {
					t.Errorf("builds differ:\n%s\n%s", a, b)
				}
			})
			t.Run("a Service of that name in both", func(t *testing.T) {
				mustBuildReach(t, "manifests", inlineManifests(reachService("api", "jobs"), reachService("api", "")), route("api"))
			})
			t.Run("a Service the component does not render", func(t *testing.T) {
				mustBuildReach(t, "manifests", inlineManifests(reachWorkload("api", "jobs", ""), reachService("other", "jobs")), route("api"))
			})
		})
	}
}

func TestTraitReach_HTTPRouteFilters(t *testing.T) {
	backends := []any{map[string]any{"name": "elsewhere", "port": 80}}
	ref := map[string]any{"name": "api", "port": 80}
	for name, filter := range map[string]map[string]any{
		"mirror":       {"type": "RequestMirror", "requestMirror": map[string]any{"backendRef": ref}},
		"externalAuth": {"type": "ExternalAuth", "externalAuth": map[string]any{"protocol": "HTTP", "backendRef": ref}},
	} {
		t.Run(name, func(t *testing.T) {
			trait := httpRouteRule(map[string]any{"backendRefs": backends, "filters": []any{filter}})
			_, err := buildReach("manifests", inlineManifests(reachService("api", "jobs")), trait)
			wantError(t, err, "httproute", `Service/api`, `namespace "jobs"`)
		})
	}
}

func TestTraitReach_RBAC(t *testing.T) {
	build := func(trait oam.Trait, docs ...string) ([]client.Object, error) {
		return buildReach("manifests", inlineManifests(docs...), trait)
	}
	t.Run("a workload of another namespace", func(t *testing.T) {
		_, err := build(rbacTrait(nil), reachWorkload("api", "jobs", "runner"))
		wantError(t, err, "rbac", `Deployment/api is in namespace "jobs"`, `namespace "default"`)
	})
	t.Run("one account", func(t *testing.T) {
		objects, err := build(rbacTrait(nil), reachWorkload("api", "", "runner"), reachWorkload("web", "", "runner"))
		if err != nil {
			t.Fatal(err)
		}
		wantSubject(t, objects, "runner")
	})
	// A pod naming none runs as `default`: one account, which the other names.
	t.Run("default named by one, none by another", func(t *testing.T) {
		objects, err := build(rbacTrait(nil), reachWorkload("api", "", "default"), reachWorkload("web", "", ""))
		if err != nil {
			t.Fatal(err)
		}
		wantSubject(t, objects, "default")
	})
	t.Run("an account named after the component", func(t *testing.T) {
		unwritten, err := build(rbacTrait(nil), reachWorkload("api", "", "app"))
		if err != nil {
			t.Fatal(err)
		}
		written, err := build(rbacTrait(nil), reachWorkload("api", "default", "app"))
		if err != nil {
			t.Fatal(err)
		}
		wantSubject(t, unwritten, "app")
		if a, b := reachYAML(t, unwritten), reachYAML(t, written); a != b {
			t.Errorf("builds differ:\n%s\n%s", a, b)
		}
	})
	t.Run("no account", func(t *testing.T) {
		_, err := build(rbacTrait(nil), reachWorkload("api", "", ""))
		wantError(t, err, "runs as no ServiceAccount of its own", "write serviceAccountName on the trait")
	})
	t.Run("two accounts", func(t *testing.T) {
		_, err := build(rbacTrait(nil), reachWorkload("api", "", "runner"), reachWorkload("web", "", ""))
		wantError(t, err, `"runner"`, `"default"`, "write serviceAccountName on the trait")
	})
	t.Run("no workload", func(t *testing.T) {
		objects, err := build(rbacTrait(nil), reachService("api", "jobs"))
		if err != nil {
			t.Fatal(err)
		}
		wantSubject(t, objects, "app")
	})
}

func TestTraitReach_RBACServiceAccountName(t *testing.T) {
	build := func(trait oam.Trait, docs ...string) ([]client.Object, error) {
		return buildReach("manifests", inlineManifests(docs...), trait)
	}
	for name, tc := range map[string]struct {
		account string
		docs    []string
	}{
		"the account of the pods":         {"runner", []string{reachWorkload("api", "", "runner")}},
		"one of the accounts":             {"runner", []string{reachWorkload("api", "", "runner"), reachWorkload("web", "", "other")}},
		"used here and elsewhere":         {"runner", []string{reachWorkload("api", "", "runner"), reachWorkload("web", "jobs", "runner")}},
		"an account no rendered pod uses": {"runner", []string{reachWorkload("api", "jobs", "other")}},
		"no workload":                     {"runner", []string{reachService("api", "jobs")}},
		"default, for pods naming none":   {"default", []string{reachWorkload("api", "", "")}},
	} {
		t.Run(name, func(t *testing.T) {
			objects, err := build(bindTo(tc.account), tc.docs...)
			if err != nil {
				t.Fatal(err)
			}
			wantSubject(t, objects, tc.account)
		})
	}
	t.Run("run only elsewhere", func(t *testing.T) {
		_, err := build(bindTo("runner"), reachWorkload("api", "jobs", "runner"), reachWorkload("web", "", "other"))
		wantError(t, err, `Deployment/api is in namespace "jobs"`, `"runner"`, `namespace "default"`)
	})
	t.Run("not a name", func(t *testing.T) {
		_, err := build(bindTo("Not A Name"), reachWorkload("api", "", ""))
		wantError(t, err, "serviceAccountName")
	})
	t.Run("on a component that states its account", func(t *testing.T) {
		_, err := buildReach("serviceaccount", map[string]any{"objectName": "other"}, bindTo("runner"))
		wantError(t, err, "serviceAccountName", "on the component")
	})
	t.Run("on a component that runs pods", func(t *testing.T) {
		_, err := buildReach("deployment", map[string]any{"template": map[string]any{"spec": map[string]any{
			"containers": []any{map[string]any{"name": "c", "image": "ghcr.io/org/app:v1"}},
		}}}, bindTo("runner"))
		wantError(t, err, "serviceAccountName", "on the component")
	})
	t.Run("on any other component", func(t *testing.T) {
		objects := mustBuildReach(t, "serviceaccount", map[string]any{}, bindTo("runner"))
		wantSubject(t, objects, "runner")
	})
}

// reachChart serves a chart of the given templates and returns the component
// properties that render it.
func reachChart(t *testing.T, templates map[string]string) map[string]any {
	t.Helper()
	var chart bytes.Buffer
	gz := gzip.NewWriter(&chart)
	tw := tar.NewWriter(gz)
	files := map[string]string{"testchart/Chart.yaml": "apiVersion: v2\nname: testchart\nversion: 0.1.0\n"}
	for name, content := range templates {
		files["testchart/templates/"+name] = content
	}
	for name, content := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(content))}); err != nil {
			t.Fatalf("tar header: %v", err)
		}
		if _, err := tw.Write([]byte(content)); err != nil {
			t.Fatalf("tar write: %v", err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("tar close: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	// The chart URL is derived from the request: the handler runs on the
	// server's goroutines.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/index.yaml":
			fmt.Fprintf(w, "apiVersion: v1\nentries:\n  testchart:\n  - name: testchart\n    version: 0.1.0\n    urls:\n      - http://%s/testchart-0.1.0.tgz\ngenerated: \"2024-01-01T00:00:00Z\"\n", r.Host)
		case "/testchart-0.1.0.tgz":
			_, _ = w.Write(chart.Bytes())
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return map[string]any{"chart": "testchart", "version": "0.1.0", "source": map[string]any{"url": srv.URL}}
}

// hooked annotates a rendered document with a helm.sh/hook.
func hooked(doc, hook string) string {
	return strings.Replace(doc, "metadata:\n", "metadata:\n  annotations:\n    helm.sh/hook: "+hook+"\n", 1)
}

func TestTraitReach_HelmTemplate(t *testing.T) {
	elsewhere := func(t *testing.T) map[string]any {
		return reachChart(t, map[string]string{
			"deployment.yaml": reachWorkload("api", "jobs", "runner"),
			"service.yaml":    reachService("api", "jobs"),
		})
	}
	for name, tc := range map[string]struct {
		trait oam.Trait
		want  string
	}{
		"networkpolicy": {npTrait(), `Deployment/api is in namespace "jobs"`},
		"rbac":          {rbacTrait(nil), `Deployment/api is in namespace "jobs"`},
		"ingress":       {ingressTo("api"), `Service/api`},
		"httproute":     {httpRouteTo("api"), `Service/api`},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := buildReach("helmtemplate", elsewhere(t), tc.trait)
			wantError(t, err, name, tc.want, `namespace "jobs"`, `namespace "default"`)
		})
	}

	hookJob := func(account string) string {
		return hooked("apiVersion: batch/v1\nkind: Job\nmetadata:\n  name: migrate\nspec:\n  template:\n    spec:\n      serviceAccountName: "+account+
			"\n      restartPolicy: Never\n      containers:\n        - name: c\n          image: ghcr.io/org/app:v1\n", "pre-install")
	}
	t.Run("a hook Job with its own account", func(t *testing.T) {
		props := reachChart(t, map[string]string{
			"deployment.yaml": reachWorkload("api", "", "app"),
			"job.yaml":        hookJob("migrator"),
		})
		_, err := buildReach("helmtemplate", props, rbacTrait(nil))
		wantError(t, err, `"app"`, `"migrator"`, "write serviceAccountName on the trait")
		wantSubject(t, mustBuildReach(t, "helmtemplate", props, bindTo("app")), "app")
	})
	t.Run("a test hook does not count", func(t *testing.T) {
		pod := "apiVersion: v1\nkind: Pod\nmetadata:\n  name: probe\n  namespace: jobs\nspec:\n  serviceAccountName: probe\n  containers:\n    - name: c\n      image: ghcr.io/org/app:v1\n"
		props := reachChart(t, map[string]string{
			"deployment.yaml": reachWorkload("api", "", "runner"),
			"probe.yaml":      hooked(pod, "test"),
		})
		wantSubject(t, mustBuildReach(t, "helmtemplate", props, rbacTrait(nil)), "runner")
		mustBuildReach(t, "helmtemplate", props, npTrait())
	})
	t.Run("hook groups still build through the layout", func(t *testing.T) {
		props := reachChart(t, map[string]string{
			"deployment.yaml": reachWorkload("api", "", "runner"),
			"service.yaml":    reachService("api", ""),
			"job.yaml":        hookJob("runner"),
		})
		cluster, err := reachTransformer().Transform(mountApplication("helmtemplate", props, npTrait(), rbacTrait(nil), ingressTo("api")), reachContext)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := layout.WalkCluster(cluster, layout.DefaultLayoutRules()); err != nil {
			t.Fatalf("walking the layout: %v", err)
		}
	})
}

// A refusal on a component with secretValues quotes no word the render produced:
// a name, a kind or a namespace may come from a secret value.
func TestTraitReach_SecretValues(t *testing.T) {
	workload := func(name string) string {
		return reachWorkload("{{ .Values."+name+" }}", "{{ .Values.where }}", "{{ .Values.account }}")
	}
	props := func(t *testing.T, where string, templates map[string]string) map[string]any {
		p := reachChart(t, templates)
		p["secretValues"] = map[string]any{"first": "hidden-one", "second": "hidden-two", "account": "hidden-account", "where": where}
		return p
	}
	// written is a name the author wrote on the trait, which a refusal may quote.
	quotesNothing := func(t *testing.T, err error, written string) {
		t.Helper()
		if err == nil {
			return
		}
		msg := err.Error()
		if written != "" {
			msg = strings.ReplaceAll(msg, strconv.Quote(written), "")
		}
		if strings.Contains(msg, "hidden-") {
			t.Errorf("the refusal quotes a rendered word: %v", err)
		}
	}
	t.Run("another namespace", func(t *testing.T) {
		p := props(t, "hidden-ns", map[string]string{"one.yaml": workload("first")})
		for _, trait := range []oam.Trait{npTrait(), rbacTrait(nil), bindTo("hidden-account")} {
			_, err := buildReach("helmtemplate", p, trait)
			wantError(t, err, trait.Type, `component "app"`, `namespace "default"`)
			written, _ := trait.Properties["serviceAccountName"].(string)
			quotesNothing(t, err, written)
		}
	})
	t.Run("a Service of another namespace", func(t *testing.T) {
		p := props(t, "hidden-ns", map[string]string{"service.yaml": reachService("{{ .Values.first }}", "{{ .Values.where }}")})
		_, err := buildReach("helmtemplate", p, ingressTo("hidden-one"))
		wantError(t, err, "ingress", `component "app"`, `namespace "default"`)
		if strings.Contains(err.Error(), "hidden-ns") {
			t.Errorf("the refusal quotes a rendered namespace: %v", err)
		}
	})
	t.Run("several accounts", func(t *testing.T) {
		p := props(t, "default", map[string]string{
			"one.yaml": workload("first"),
			"two.yaml": reachWorkload("{{ .Values.second }}", "", ""),
		})
		_, err := buildReach("helmtemplate", p, rbacTrait(nil))
		wantError(t, err, "write serviceAccountName on the trait")
		quotesNothing(t, err, "")
	})
}
