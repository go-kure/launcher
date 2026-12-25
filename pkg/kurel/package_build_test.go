package kurel

import (
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	kio "github.com/go-kure/kure/pkg/io"
	appsv1 "k8s.io/api/apps/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/model"
)

// packageProfile is a ClusterProfile whose spec is spec, one line per entry.
func packageProfile(t *testing.T, spec ...string) *oam.ClusterProfile {
	t.Helper()
	if len(spec) == 0 {
		spec = []string{"capabilities: {}"}
	}
	doc := "apiVersion: launcher.gokure.dev/v1alpha1\nkind: ClusterProfile\nmetadata:\n  name: test-cluster\nspec:\n  " +
		strings.Join(spec, "\n  ") + "\n"
	profile, err := oam.ParseClusterProfile([]byte(doc))
	if err != nil {
		t.Fatalf("ParseClusterProfile: %v", err)
	}
	return profile
}

// packageApp is an Application "shop" in namespace "shop"; body is what follows
// `spec:`, indented by two.
func packageApp(body string) string {
	return "apiVersion: launcher.gokure.dev/v1alpha1\nkind: Application\nmetadata:\n  name: shop\n  namespace: shop\nspec:\n" + body
}

func oneComponent(name, typ, props string) string {
	return packageApp("  components:\n    - name: " + name + "\n      type: " + typ + "\n      properties: " + props + "\n")
}

// packageBuildIn runs what Build will run: the transform with PackageBuild, the
// generation, the collision check and the final-object check. namespace is the
// one the application names.
func packageBuildIn(t *testing.T, namespace string, tr *oam.Transformer, appYAML string, profile *oam.ClusterProfile, policy oam.EnvironmentPolicy) ([]oam.GeneratedApplication, error) {
	t.Helper()
	app, err := oam.ParseWithExtraTypes([]byte(appYAML), nil, tr.LowerableTypes())
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	cluster, err := tr.Transform(app, oam.TransformContext{
		PackageBuild: true,
		Classes:      profile.Spec.Classes,
		Domain:       kurelDomain,
		Policy:       policy,
	})
	if err != nil {
		return nil, err
	}
	apps, err := oam.GenerateApplications(cluster)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	if err := oam.CheckInDocumentCollisions(apps); err != nil {
		t.Fatalf("collisions: %v", err)
	}
	return apps, tr.CheckPackageObjects(apps, namespace, profile.Spec)
}

// packageBuild is packageBuildIn for a packageApp.
func packageBuild(t *testing.T, tr *oam.Transformer, appYAML string, profile *oam.ClusterProfile, policy oam.EnvironmentPolicy) ([]oam.GeneratedApplication, error) {
	t.Helper()
	return packageBuildIn(t, "shop", tr, appYAML, profile, policy)
}

func buildPackageApp(t *testing.T, appYAML string, spec ...string) error {
	t.Helper()
	_, err := packageBuild(t, NewBuiltinTransformer(), appYAML, packageProfile(t, spec...), nil)
	return err
}

func requireAccepted(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("package build: %v", err)
	}
}

// manifestsInline is a `manifests` component holding doc.
func manifestsInline(name, doc string) string {
	return "    - name: " + name + "\n      type: manifests\n      properties:\n        inline: |\n          " +
		strings.ReplaceAll(strings.TrimSpace(doc), "\n", "\n          ") + "\n"
}

const helmReleaseDoc = `
apiVersion: helm.toolkit.fluxcd.io/v2
kind: HelmRelease
metadata:
  name: by-hand
spec:
  interval: 10m
  chartRef:
    kind: OCIRepository
    name: charts
`

func TestPackageBuild_RefusedComponents(t *testing.T) {
	const chart = `{chart: podinfo, version: "6.7.0", source: {url: "https://charts.example.test"}}`
	for _, tc := range []struct {
		typ, props string
		want       []string
	}{
		{"helmtemplate", chart, []string{"renders no Helm chart"}},
		{"helm", chart, []string{`(type "helm")`, `type "helmrelease"`, "Helm API"}},
		{"helmrelease", `{chart: {kind: OCIRepository, spec: {url: "oci://registry.example.test/charts/podinfo", ref: {tag: "6.7.0"}}}}`, []string{"Helm API"}},
		{"helmrepository", `{url: "https://charts.example.test"}`, []string{"Helm API"}},
		{"helmchart", chart, []string{"Helm API"}},
		{"manifests", `{url: "https://manifests.example.test/a.yaml"}`, []string{"does not fetch", "copy"}},
		{"crd", `{url: "https://manifests.example.test/crd.yaml"}`, []string{"does not fetch", "copy"}},
	} {
		t.Run(tc.typ, func(t *testing.T) {
			err := buildPackageApp(t, oneComponent("web", tc.typ, tc.props))
			requireRefused(t, err, append([]string{`component "web"`, `"` + tc.typ + `"`, "package build"}, tc.want...)...)
		})
	}
}

// parentRefs names a Gateway of one cluster, which a package is not built for.
func TestPackageBuild_RefusedHTTPRouteParentRefs(t *testing.T) {
	app := packageApp("  components:\n    - name: web\n      type: webservice\n      properties: {image: nginx:1.27, port: 80}\n" +
		"      traits:\n        - type: httproute\n          properties: {parentRefs: [{name: shared, namespace: infra}], rules: [{}]}\n")
	requireRefused(t, buildPackageApp(t, app), `component "web"`, "package build", "parentRefs names a Gateway of one cluster")
}

func TestPackageBuild_RefusedPolicyAndTierAnnotation(t *testing.T) {
	t.Run("placement", func(t *testing.T) {
		err := buildPackageApp(t, packageApp(`  components:
    - name: web
      type: webservice
      properties: {image: "registry.example.test/web:1", port: 8080}
  policies:
    - name: web-last
      type: placement
      properties: {component: web, tier: apps}
`))
		requireRefused(t, err, `policy "web-last"`, `"placement"`, "package build")
	})
	t.Run("tier annotation", func(t *testing.T) {
		err := buildPackageApp(t, packageApp(`  components:
    - name: web
      type: webservice
      annotations: {launcher.gokure.dev/tier: infra}
      properties: {image: "registry.example.test/web:1", port: 8080}
`))
		requireRefused(t, err, `component "web"`, `"launcher.gokure.dev/tier"`, "package build")
	})
}

func TestPackageBuild_AllRefusalsOfAStageTogether(t *testing.T) {
	err := buildPackageApp(t, packageApp(`  components:
    - name: charts
      type: helmrepository
      properties: {url: "https://charts.example.test"}
    - name: remote
      type: manifests
      properties: {url: "https://manifests.example.test/a.yaml"}
`))
	requireRefused(t, err, `component "charts"`, `component "remote"`)
}

func TestPackageBuild_RefusedInsideAModel(t *testing.T) {
	const doc = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Model
metadata:
  name: fetched.example.test
  version: v1
spec:
  outputs: {}
  components:
    - id: inner
      type: manifests@v1
      properties:
        url: https://manifests.example.test/a.yaml
`
	const outer = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Model
metadata:
  name: wrapper.example.test
  version: v1
spec:
  outputs: {}
  components:
    - id: nested
      type: fetched.example.test@v1
      properties: {}
`
	tr := NewBuiltinTransformer()
	registry := model.NewRegistry(tr)
	for _, d := range []string{doc, outer} {
		m, err := model.Load([]byte(d))
		if err != nil {
			t.Fatalf("model.Load: %v", err)
		}
		if err := registry.Register(m); err != nil {
			t.Fatalf("Register: %v", err)
		}
	}
	for _, typ := range []string{"fetched.example.test@v1", "wrapper.example.test@v1"} {
		t.Run(typ, func(t *testing.T) {
			_, err := packageBuild(t, tr, oneComponent("orders", typ, "{}"), packageProfile(t), nil)
			requireRefused(t, err, `component "orders"`, typ, `type "manifests"`, "does not fetch")
		})
	}
}

func TestPackageBuild_RefusedHelmObjects(t *testing.T) {
	list := "apiVersion: v1\nkind: List\nitems:\n  - " +
		strings.ReplaceAll(strings.TrimSpace(helmReleaseDoc), "\n", "\n    ")
	passthrough := `{object: {apiVersion: helm.toolkit.fluxcd.io/v2, kind: HelmRelease, metadata: {name: by-hand}, spec: {interval: 10m}}}`
	repository := "apiVersion: source.toolkit.fluxcd.io/v1\nkind: HelmRepository\nmetadata: {name: repo}\nspec: {url: \"https://charts.example.test\", interval: 10m}"
	chart := "apiVersion: source.toolkit.fluxcd.io/v1beta2\nkind: HelmChart\nmetadata: {name: chart}\nspec: {chart: podinfo, interval: 10m, sourceRef: {kind: HelmRepository, name: repo}}"
	for name, tc := range map[string]struct {
		app  string
		kind string
	}{
		"inline":               {packageApp("  components:\n" + manifestsInline("raw", helmReleaseDoc)), "HelmRelease"},
		"list member":          {packageApp("  components:\n" + manifestsInline("raw", list)), "HelmRelease"},
		"passthrough":          {oneComponent("raw", "passthrough", passthrough), "HelmRelease"},
		"repository":           {packageApp("  components:\n" + manifestsInline("raw", repository)), "HelmRepository"},
		"chart, older version": {packageApp("  components:\n" + manifestsInline("raw", chart)), "HelmChart"},
	} {
		t.Run(name, func(t *testing.T) {
			// The profile lists the API, so only the Helm rule can refuse.
			err := buildPackageApp(t, tc.app, "apis: [helm.toolkit.fluxcd.io, source.toolkit.fluxcd.io]")
			requireRefused(t, err, `component "raw"`, tc.kind, "Helm API", "package build")
		})
	}
}

func TestPackageBuild_ServedAPIs(t *testing.T) {
	widget := packageApp("  components:\n" + manifestsInline("raw", `
apiVersion: example.test/v1
kind: Widget
metadata: {name: one, namespace: shop}
`))
	t.Run("not listed", func(t *testing.T) {
		requireRefused(t, buildPackageApp(t, widget), `component "raw"`, "example.test/Widget", `"one"`, "apis", "example.test/v1/Widget")
	})
	for name, entry := range map[string]string{
		"group":         "apis: [example.test]",
		"group/version": "apis: [example.test/v1]",
		"kind":          "apis: [example.test/v1/Widget]",
	} {
		t.Run(name, func(t *testing.T) { requireAccepted(t, buildPackageApp(t, widget, entry)) })
	}
	t.Run("class", func(t *testing.T) {
		issuer := packageApp("  components:\n" + manifestsInline("raw", "apiVersion: cert-manager.io/v1\nkind: Certificate\nmetadata: {name: one, namespace: shop}"))
		requireRefused(t, buildPackageApp(t, issuer), "cert-manager.io/v1/Certificate")
		requireAccepted(t, buildPackageApp(t, issuer, "classes: [{name: public, type: cert-manager.io/v1/ClusterIssuer}]"))
	})
	t.Run("cluster-scoped", func(t *testing.T) {
		issuer := packageApp("  components:\n" + manifestsInline("raw", "apiVersion: cert-manager.io/v1\nkind: ClusterIssuer\nmetadata: {name: one}"))
		requireRefused(t, buildPackageApp(t, issuer), "cert-manager.io/v1/ClusterIssuer")
		requireAccepted(t, buildPackageApp(t, issuer, "apis: [cert-manager.io]"))
	})
	t.Run("a CRD the package brings is not an entry", func(t *testing.T) {
		app := packageApp("  components:\n" + manifestsInline("crd", `
apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata: {name: widgets.example.test}
spec:
  group: example.test
  scope: Namespaced
  names: {kind: Widget, plural: widgets}
  versions:
    - name: v1
      served: true
      storage: true
      schema: {openAPIV3Schema: {type: object}}
`) + manifestsInline("raw", "apiVersion: example.test/v1\nkind: Widget\nmetadata: {name: one, namespace: shop}"))
		requireRefused(t, buildPackageApp(t, app), "example.test/v1/Widget", "add", "apis")
	})
}

func TestPackageBuild_NetworkPolicy(t *testing.T) {
	app := packageApp("  components:\n" + manifestsInline("raw", "apiVersion: networking.k8s.io/v1\nkind: NetworkPolicy\nmetadata: {name: deny}\nspec: {podSelector: {}}"))
	t.Run("neither", func(t *testing.T) {
		requireRefused(t, buildPackageApp(t, app, "apis: [networking.k8s.io]"),
			"NetworkPolicies", "neither networking.k8s.io/v1/NetworkPolicy nor networkPolicies: unenforced")
	})
	t.Run("listed", func(t *testing.T) {
		requireAccepted(t, buildPackageApp(t, app, "apis: [networking.k8s.io/v1/NetworkPolicy]"))
	})
	t.Run("unenforced", func(t *testing.T) {
		err := buildPackageApp(t, app, "networkPolicies: unenforced")
		requireRefused(t, err, `component "raw"`, `"deny"`, "unenforced")
		if strings.Contains(err.Error(), "neither") {
			t.Errorf("the refusal under unenforced uses the text of a profile that lists neither: %v", err)
		}
	})
}

func TestPackageBuild_Namespace(t *testing.T) {
	one := func(apiVersion, kind, namespace string) []oam.GeneratedApplication {
		return []oam.GeneratedApplication{generated("raw", object(apiVersion, kind, namespace))}
	}
	spec := packageProfile(t, "apis: [example.test]").Spec
	for name, tc := range map[string]struct {
		apps []oam.GeneratedApplication
		want []string
	}{
		"namespaced, the build's":    {one("v1", "ConfigMap", "shop"), nil},
		"namespaced, another":        {one("v1", "ConfigMap", "other"), []string{`"other"`, `"shop"`}},
		"namespaced, none":           {one("v1", "ConfigMap", ""), []string{"no namespace", `"shop"`}},
		"cluster-scoped":             {one("v1", "Namespace", ""), nil},
		"unknown scope, none":        {one("example.test/v1", "Widget", ""), nil},
		"unknown scope, the build's": {one("example.test/v1", "Widget", "shop"), nil},
		"unknown scope, another":     {one("example.test/v1", "Widget", "other"), []string{`"other"`, "scope", "not known"}},
	} {
		t.Run(name, func(t *testing.T) {
			err := NewBuiltinTransformer().CheckPackageObjects(tc.apps, "shop", spec)
			if tc.want == nil {
				requireAccepted(t, err)
				return
			}
			requireRefused(t, err, append([]string{`component "raw"`, `"one"`}, tc.want...)...)
		})
	}
	t.Run("through the pipeline", func(t *testing.T) {
		app := packageApp("  components:\n" + manifestsInline("raw", "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: one, namespace: other}"))
		requireRefused(t, buildPackageApp(t, app), `component "raw"`, `"other"`, `"shop"`)
	})
}

// object returns an object named "one".
func object(apiVersion, kind, namespace string) client.Object {
	u := &unstructured.Unstructured{}
	u.SetAPIVersion(apiVersion)
	u.SetKind(kind)
	u.SetName("one")
	u.SetNamespace(namespace)
	return u
}

// generated returns one component's application holding objects.
func generated(component string, objects ...client.Object) oam.GeneratedApplication {
	app := oam.GeneratedApplication{Name: component, Component: component}
	for _, o := range objects {
		app.Objects = append(app.Objects, &o)
	}
	return app
}

func TestPackageBuild_FinalObjects(t *testing.T) {
	check := func(spec []string, apps ...oam.GeneratedApplication) error {
		return NewBuiltinTransformer().CheckPackageObjects(apps, "shop", packageProfile(t, spec...).Spec)
	}
	t.Run("a typed object that states no version", func(t *testing.T) {
		typed := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "one", Namespace: "shop"}}
		requireAccepted(t, check(nil, generated("raw", typed)))
	})
	t.Run("a request type is no resource", func(t *testing.T) {
		requireRefused(t, check(nil, generated("raw", object("apps/v1", "GetOptions", "shop"))), "apps/v1/GetOptions")
	})
	t.Run("a legacy NetworkPolicy", func(t *testing.T) {
		legacy := generated("raw", object("extensions/v1beta1", "NetworkPolicy", "shop"))
		requireRefused(t, check(nil, legacy), "does not serve extensions/v1beta1/NetworkPolicy")
		requireRefused(t, check([]string{"apis: [extensions]", "networkPolicies: unenforced"}, legacy), "unenforced")
	})
	t.Run("nil entries", func(t *testing.T) {
		app := generated("raw", nil, object("helm.toolkit.fluxcd.io/v2", "HelmRelease", "shop"))
		app.Objects = append([]*client.Object{nil}, app.Objects...)
		requireRefused(t, check(nil, app), "Helm API")
	})
	t.Run("two refusals of one object", func(t *testing.T) {
		requireRefused(t, check(nil, generated("raw", object("example.test/v1", "Widget", "other"))),
			"does not serve example.test/v1/Widget", `"other"`, "scope is not known")
		requireRefused(t, check(nil, generated("raw", object("networking.k8s.io/v1", "NetworkPolicy", ""))),
			"lists neither", "has no namespace")
	})
	t.Run("no build namespace", func(t *testing.T) {
		app := generated("raw", object("v1", "ConfigMap", ""))
		err := NewBuiltinTransformer().CheckPackageObjects([]oam.GeneratedApplication{app}, "", packageProfile(t).Spec)
		requireRefused(t, err, "a package build needs a namespace")
	})
}

func TestPackageBuild_CRDScope(t *testing.T) {
	crd := func(group, kind, scope string) client.Object {
		u := object("apiextensions.k8s.io/v1", "CustomResourceDefinition", "").(*unstructured.Unstructured)
		u.Object["spec"] = map[string]any{"group": group, "scope": scope, "names": map[string]any{"kind": kind}}
		return u
	}
	list := func(member client.Object) client.Object {
		u := object("v1", "List", "").(*unstructured.Unstructured)
		u.Object["items"] = []any{member.(*unstructured.Unstructured).Object}
		return u
	}
	widget := func(namespace string) client.Object { return object("example.test/v1", "Widget", namespace) }
	namespaced := crd("example.test", "Widget", "Namespaced")
	spec := packageProfile(t, "apis: [example.test, cert-manager.io]").Spec
	for name, tc := range map[string]struct {
		apps []oam.GeneratedApplication
		want []string
	}{
		"after the object, none":  {[]oam.GeneratedApplication{generated("raw", widget(""), namespaced)}, []string{"no namespace", `"shop"`}},
		"in a later component":    {[]oam.GeneratedApplication{generated("raw", widget("other")), generated("crd", namespaced)}, []string{`"other"`, `not in the build's namespace "shop"`}},
		"a list member":           {[]oam.GeneratedApplication{generated("raw", widget("")), generated("crd", list(namespaced))}, []string{"no namespace"}},
		"the build's namespace":   {[]oam.GeneratedApplication{generated("raw", widget("shop"), namespaced)}, nil},
		"says Cluster, none":      {[]oam.GeneratedApplication{generated("raw", widget(""), crd("example.test", "Widget", "Cluster"))}, nil},
		"says Cluster, another":   {[]oam.GeneratedApplication{generated("raw", widget("other"), crd("example.test", "Widget", "Cluster"))}, []string{"scope is not known"}},
		"a known scope wins over": {[]oam.GeneratedApplication{generated("raw", object("cert-manager.io/v1", "ClusterIssuer", ""), crd("cert-manager.io", "ClusterIssuer", "Namespaced"))}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			err := NewBuiltinTransformer().CheckPackageObjects(tc.apps, "shop", spec)
			if tc.want == nil {
				requireAccepted(t, err)
				return
			}
			requireRefused(t, err, append([]string{`component "raw"`}, tc.want...)...)
		})
	}
}

// internalHostsPolicy lets the build reach the test server on its loopback
// address, so that a fetch which is not refused is counted.
type internalHostsPolicy struct {
	oam.NoopPolicy
	hosts []string
}

func (p *internalHostsPolicy) InternalSourceHosts() []string { return p.hosts }

func TestPackageBuild_NoRequest(t *testing.T) {
	var connections atomic.Int32
	srv := httptest.NewUnstartedServer(http.NotFoundHandler())
	srv.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			connections.Add(1)
		}
	}
	srv.Start()
	t.Cleanup(srv.Close)
	host, _, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	policy := &internalHostsPolicy{hosts: []string{host}}

	for typ, props := range map[string]string{
		"manifests":    `{url: "` + srv.URL + `/a.yaml"}`,
		"crd":          `{url: "` + srv.URL + `/crd.yaml"}`,
		"helmtemplate": `{chart: podinfo, version: "6.7.0", source: {url: "` + srv.URL + `"}}`,
	} {
		t.Run(typ, func(t *testing.T) {
			app, err := oam.ParseWithExtraTypes([]byte(oneComponent("web", typ, props)), nil, NewBuiltinTransformer().LowerableTypes())
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			run := func(packageBuild bool) int32 {
				before := connections.Load()
				ctx := oam.TransformContext{Domain: kurelDomain, Policy: policy, PackageBuild: packageBuild}
				cluster, err := NewBuiltinTransformer().Transform(app, ctx)
				if err == nil {
					_, err = oam.GenerateApplications(cluster)
				}
				if err == nil {
					t.Fatal("the server answers 404: the build cannot succeed")
				}
				return connections.Load() - before
			}
			// The control: the same input does reach the server without PackageBuild.
			if got := run(false); got < 1 || (typ == "manifests" && got != 1) {
				t.Fatalf("control: %d connections", got)
			}
			if got := run(true); got != 0 {
				t.Errorf("package build: %d connections, want 0", got)
			}
		})
	}
}

func TestPackageBuild_SameOutputAsRender(t *testing.T) {
	read := func(name string) []byte {
		data, err := os.ReadFile(filepath.Join("testdata", "webservice-full", name))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	app := read("app.yaml")
	parsed, err := oam.ParseWithExtraTypes(app, nil, NewBuiltinTransformer().LowerableTypes())
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	profile, err := oam.ParseClusterProfile(read("cluster.yaml"))
	if err != nil {
		t.Fatalf("ParseClusterProfile: %v", err)
	}
	rendered, err := Render(NewBuiltinTransformer(), RenderInput{Application: parsed, Profile: profile})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	// The fixture's application is in namespace "default".
	apps, err := packageBuildIn(t, "default", NewBuiltinTransformer(), string(app), profile, nil)
	requireAccepted(t, err)
	got, err := kio.EncodeObjectsToYAML(generatedObjects(apps))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(rendered.YAML) {
		t.Errorf("package build output differs from Render:\n%s\n---\n%s", got, rendered.YAML)
	}
}
