package kurel

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// These tests build one application document against one profile and read what comes out:
// objects, refusal texts, the domain stamped on them. They moved here from the command
// package: the engine is this package, and the command only passes flags and files to it.

func TestBuildCommand_CRDAndManifestsComponents(t *testing.T) {
	dir := t.TempDir()
	appPath := writeTempFile(t, dir, "app.yaml", testCRDManifestsAppYAML)
	profilePath := writeTempFile(t, dir, "cluster.yaml", testClusterYAML)
	var out bytes.Buffer
	if err := buildInto(&out, &out, appPath, profilePath, ""); err != nil {
		t.Fatalf("build with crd/manifests components failed: %v\noutput: %s", err, out.String())
	}

	got := out.String()
	if !strings.Contains(got, "kind: CustomResourceDefinition") {
		t.Errorf("expected emitted CustomResourceDefinition, got:\n%s", got)
	}
	if !strings.Contains(got, "widgets.example.com") {
		t.Errorf("expected CRD name in output, got:\n%s", got)
	}
	if !strings.Contains(got, "kind: ConfigMap") {
		t.Errorf("expected manifests ConfigMap in output, got:\n%s", got)
	}
	// The ConfigMap omitted metadata.namespace; the manifests handler must stamp
	// it with the app namespace.
	if !strings.Contains(got, "namespace: appns") {
		t.Errorf("expected namespaced manifest stamped with app namespace 'appns', got:\n%s", got)
	}
}

func TestBuildCommand_UnsupportedComponentType(t *testing.T) {
	const unknownApp = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: my-app
  namespace: default
spec:
  components:
    - name: backend
      type: unknownxyz
      properties:
        image: ghcr.io/example/backend:v1.0.0
`
	dir := t.TempDir()
	appPath := writeTempFile(t, dir, "app.yaml", unknownApp)
	profilePath := writeTempFile(t, dir, "cluster.yaml", testClusterYAML)
	var out bytes.Buffer
	err := buildInto(&out, &out, appPath, profilePath, "")
	if err == nil {
		t.Fatal("expected error for unsupported component type 'unknownxyz'")
	}
}

// kurel resolves the tier annotation under the launcher.gokure.dev domain (not the library
// default gokure.dev). A component annotated launcher.gokure.dev/tier with an invalid value
// must therefore fail the build — proving Domain is wired to kurelDomain. With the default
// domain, that annotation would be ignored and the build would succeed.
func TestBuildCommand_KurelDomain_TierAnnotationHonored(t *testing.T) {
	const appYAML = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: my-app
  namespace: default
spec:
  components:
    - name: frontend
      type: webservice
      annotations:
        launcher.gokure.dev/tier: not-a-valid-tier
      properties:
        image: ghcr.io/example/frontend:v1.0.0
        port: 8080
`
	dir := t.TempDir()
	appPath := writeTempFile(t, dir, "app.yaml", appYAML)
	profilePath := writeTempFile(t, dir, "cluster.yaml", testClusterYAML)
	var out bytes.Buffer
	err := buildInto(&out, &out, appPath, profilePath, "")
	if err == nil {
		t.Fatalf("expected invalid-tier error (proving kurel reads launcher.gokure.dev/tier), got nil\noutput: %s", out.String())
	}
	if !strings.Contains(err.Error(), "tier") {
		t.Errorf("expected a tier-related error, got: %v", err)
	}
}

// TestBuildCommand_HelmtemplateComponent builds a document authoring the
// kind-named helmtemplate component end to end — parser, authored-property
// validation, handler, trait decoration, kurel build's LayoutAugmenter guard —
// against a chart served locally. The chart has two hook groups, so the
// component is a LayoutAugmenter the guard must let through (its Generate
// covers AugmentLayout, also through a decorating trait), and both objects
// must reach the flat output in hook order. prune-protection sets a delivery
// intent on the application and writes nothing on the rendered objects
// (go-kure/launcher#782).
func TestBuildCommand_HelmtemplateComponent(t *testing.T) {
	chartFiles := map[string]string{
		"testchart/templates/cm.yaml":   "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: test-cm\ndata:\n  key: value\n",
		"testchart/templates/hook.yaml": "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: pre-install-cm\n  annotations:\n    helm.sh/hook: pre-install\ndata:\n  key: value\n",
		"testchart/templates/NOTES.txt": "chart: testchart\nversion: 0.1.0\n",
	}
	chartBuf := buildMinimalChartTar(t, "testchart", "0.1.0", chartFiles)

	// The chart URL is derived from the request (r.Host): the handler runs on the server's
	// goroutines, and a variable assigned after NewServer returns would be read unsynchronized.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/index.yaml":
			fmt.Fprint(w, helmIndexYAML("testchart", "0.1.0", "http://"+r.Host+"/testchart-0.1.0.tgz"))
		case "/testchart-0.1.0.tgz":
			w.Write(chartBuf)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	appYAML := fmt.Sprintf(`apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: my-app
  namespace: default
spec:
  components:
    - name: testapp
      type: helmtemplate
      properties:
        chart: testchart
        version: "0.1.0"
        source:
          url: %s
      traits:
        - type: security-context
          properties:
            psaLevel: baseline
        - type: prune-protection
`, srv.URL)

	dir := t.TempDir()
	appPath := writeTempFile(t, dir, "app.yaml", appYAML)
	profilePath := writeTempFile(t, dir, "cluster.yaml", testClusterYAML)
	var out bytes.Buffer
	if err := buildInto(&out, &out, appPath, profilePath, ""); err != nil {
		t.Fatalf("build failed: %v\noutput: %s", err, out.String())
	}

	got := out.String()
	hookIdx, mainIdx := strings.Index(got, "name: pre-install-cm"), strings.Index(got, "name: test-cm")
	if hookIdx < 0 || mainIdx < 0 {
		t.Fatalf("expected both rendered ConfigMaps in output, got:\n%s", got)
	}
	if hookIdx > mainIdx {
		t.Errorf("the pre-install hook object must precede the main group in the output, got:\n%s", got)
	}
	if strings.Contains(got, "chart: testchart") {
		t.Errorf("NOTES.txt content must not appear in output, got:\n%s", got)
	}
	if strings.Contains(got, "kind: HelmRelease") || strings.Contains(got, "kind: HelmRepository") {
		t.Errorf("helmtemplate must emit neither a HelmRelease nor a source CR, got:\n%s", got)
	}
	if strings.Contains(got, fluxObjectKeyPrefix) {
		t.Errorf("prune-protection must write no Flux annotation on the rendered objects, got:\n%s", got)
	}
}

// TestBuildCommand_PartialNestedOverrideOfCapability: an external-secret trait
// that authors only secretStoreRef.kind builds against a profile rendering
// secretStoreRef.name.
// The rendering merges into the nested object (go-kure/launcher#750), and build
// checks nested Required on the merged properties, not as written
// (go-kure/launcher#765).
func TestBuildCommand_PartialNestedOverrideOfCapability(t *testing.T) {
	const appYAML = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: my-app
  namespace: default
spec:
  components:
    - name: frontend
      type: webservice
      properties:
        image: ghcr.io/example/frontend:v1.0.0
        port: 8080
      traits:
        - type: external-secret
          properties:
            secretName: db
            data:
              - secretKey: password
            secretStoreRef:
              kind: SecretStore
`
	const profileYAML = `apiVersion: launcher.gokure.dev/v1alpha1
kind: ClusterProfile
metadata:
  name: test-cluster
spec:
  capabilities:
    external-secret:
      rendering:
        secretStoreRef:
          name: vault-backend
          kind: ClusterSecretStore
`
	dir := t.TempDir()
	appPath := writeTempFile(t, dir, "app.yaml", appYAML)
	profilePath := writeTempFile(t, dir, "cluster.yaml", profileYAML)
	var out bytes.Buffer
	if err := buildInto(&out, &out, appPath, profilePath, ""); err != nil {
		t.Fatalf("build failed: %v\noutput: %s", err, out.String())
	}
	got := out.String()
	if !strings.Contains(got, "name: vault-backend") || !strings.Contains(got, "kind: SecretStore\n") {
		t.Errorf("want the ExternalSecret's secretStoreRef to keep the rendered name and the authored kind, got:\n%s", got)
	}
}

// TestBuildCommand_HelmtemplateUndeclaredPropertyRejected: a release-identity
// property helmtemplate does not declare (targetNamespace) is a build error
// naming it, before any chart is fetched — authored-property validation runs
// first.
func TestBuildCommand_HelmtemplateUndeclaredPropertyRejected(t *testing.T) {
	appYAML := `apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: my-app
  namespace: default
spec:
  components:
    - name: testapp
      type: helmtemplate
      properties:
        chart: testchart
        targetNamespace: elsewhere
        source:
          url: https://charts.example.com
`
	dir := t.TempDir()
	appPath := writeTempFile(t, dir, "app.yaml", appYAML)
	profilePath := writeTempFile(t, dir, "cluster.yaml", testClusterYAML)
	var out bytes.Buffer
	err := buildInto(&out, &out, appPath, profilePath, "")
	if err == nil {
		t.Fatalf("expected build to reject targetNamespace on a helmtemplate component, got success, output:\n%s", out.String())
	}
	if !strings.Contains(err.Error(), `unsupported field "targetNamespace"`) {
		t.Errorf("error should name the refused field, got: %v", err)
	}
}

// TestBuildCommand_TemplateRenderedReleaseName builds one chart, served
// locally, twice into one namespace: as a helmtemplate and as a helm component
// with delivery: template. The chart names its object after the release name.
// With no releaseName each renders under its component name, as its
// HelmRelease would be released under delivery: flux, so the two get distinct
// objects; an authored releaseName — on either type — replaces that name; the
// same releaseName on both makes their objects collide, which the build
// refuses.
func TestBuildCommand_TemplateRenderedReleaseName(t *testing.T) {
	chartBuf := buildMinimalChartTar(t, "testchart", "0.1.0", map[string]string{
		"testchart/templates/cm.yaml": "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: {{ .Release.Name }}-cm\n  namespace: {{ .Release.Namespace }}\ndata:\n  k: v\n",
	})
	// The chart URL is derived from the request (r.Host): the handler runs on
	// the server's goroutines, so it must not read a variable assigned after
	// NewServer returns.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/index.yaml":
			fmt.Fprint(w, helmIndexYAML("testchart", "0.1.0", "http://"+r.Host+"/testchart-0.1.0.tgz"))
		case "/testchart-0.1.0.tgz":
			_, _ = w.Write(chartBuf)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	build := func(t *testing.T, templateExtra, helmExtra string) (string, error) {
		t.Helper()
		appYAML := fmt.Sprintf(`apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: my-app
  namespace: shop
spec:
  components:
    - name: first
      type: helmtemplate
      properties:
        chart: testchart
        version: "0.1.0"%s
        source:
          url: %s
    - name: second
      type: helm
      properties:
        delivery: template
        chart: testchart
        version: "0.1.0"%s
        source:
          url: %s
`, templateExtra, srv.URL, helmExtra, srv.URL)
		dir := t.TempDir()
		appPath := writeTempFile(t, dir, "app.yaml", appYAML)
		profilePath := writeTempFile(t, dir, "cluster.yaml", testClusterYAML)
		var out bytes.Buffer
		err := buildInto(&out, &out, appPath, profilePath, "")
		return out.String(), err
	}
	const releaseName = "\n        releaseName: other"

	for name, tc := range map[string]struct {
		templateExtra, helmExtra string
		want                     []string
	}{
		"no releaseName: each under its component name":  {"", "", []string{"name: first-cm", "name: second-cm"}},
		"releaseName on the helmtemplate":                {releaseName, "", []string{"name: other-cm", "name: second-cm"}},
		"releaseName on the helm with template delivery": {"", releaseName, []string{"name: first-cm", "name: other-cm"}},
	} {
		t.Run(name, func(t *testing.T) {
			out, err := build(t, tc.templateExtra, tc.helmExtra)
			if err != nil {
				t.Fatalf("build failed: %v\noutput:\n%s", err, out)
			}
			for _, want := range tc.want {
				if !strings.Contains(out, want) {
					t.Errorf("output does not contain %q:\n%s", want, out)
				}
			}
		})
	}
	t.Run("same releaseName on both: collision refused", func(t *testing.T) {
		out, err := build(t, releaseName, releaseName)
		if err == nil {
			t.Fatalf("build succeeded; want a generated-object collision, output:\n%s", out)
		}
		for _, want := range []string{"generated-object collision", "other-cm"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error does not contain %q: %v", want, err)
			}
		}
	})
}

// TestBuildCommand_TopologySpreadTrait is the end-to-end registration check for
// the topology-spread trait: the validate.go allowlist admits it and
// builtinTraitHandlers dispatches it, so a deployment at three replicas comes
// out with both default constraints.
func TestBuildCommand_TopologySpreadTrait(t *testing.T) {
	if _, ok := builtinTraitHandlers()["topology-spread"]; !ok {
		t.Error(`builtinTraitHandlers() does not register "topology-spread"`)
	}

	dir := t.TempDir()
	appPath := writeTempFile(t, dir, "app.yaml", fmt.Sprintf(topologySpreadAppYAML, ""))
	profilePath := writeTempFile(t, dir, "cluster.yaml", testClusterYAML)
	var out bytes.Buffer
	if err := buildInto(&out, &out, appPath, profilePath, ""); err != nil {
		t.Fatalf("build failed: %v\noutput: %s", err, out.String())
	}

	got := out.String()
	for _, want := range []string{
		"topologySpreadConstraints:",
		"topologyKey: kubernetes.io/hostname",
		"whenUnsatisfiable: DoNotSchedule",
		"topologyKey: topology.kubernetes.io/zone",
		"whenUnsatisfiable: ScheduleAnyway",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("expected %q in output, got:\n%s", want, got)
		}
	}
}

// TestBuildCommand_TopologySpreadTrait_RejectsProperties: the trait takes no
// properties, and kurel build reports an authored one by name.
func TestBuildCommand_TopologySpreadTrait_RejectsProperties(t *testing.T) {
	dir := t.TempDir()
	appPath := writeTempFile(t, dir, "app.yaml",
		fmt.Sprintf(topologySpreadAppYAML, "\n          properties:\n            maxSkew: 2"))
	profilePath := writeTempFile(t, dir, "cluster.yaml", testClusterYAML)
	var out bytes.Buffer
	err := buildInto(&out, &out, appPath, profilePath, "")
	if err == nil {
		t.Fatalf("expected build to fail for an authored topology-spread property, output:\n%s", out.String())
	}
	if !strings.Contains(err.Error(), "maxSkew") {
		t.Errorf("error should name the rejected property, got: %v", err)
	}
}

// TestBuildCommand_SecurityContextTraitKeepsAuthoredContext is the reproduction
// of go-kure/launcher#1171: the trait used to replace the authored container
// context, losing the capability list and the Localhost seccomp profile, and
// never wrote an explicit runAsNonRoot at baseline.
func TestBuildCommand_SecurityContextTraitKeepsAuthoredContext(t *testing.T) {
	got, err := buildSecurityContextMerge(t, "            psaLevel: baseline\n            runAsNonRoot: true")
	if err != nil {
		t.Fatalf("build failed: %v\noutput: %s", err, got)
	}
	for _, want := range []string{
		"- NET_BIND_SERVICE",
		"- ALL",
		"type: Localhost",
		"localhostProfile: profiles/app.json",
		"runAsNonRoot: true",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("expected %q in output, got:\n%s", want, got)
		}
	}
	if strings.Count(got, "runAsNonRoot: true") != 2 {
		t.Errorf("expected runAsNonRoot on the pod and on the container, got:\n%s", got)
	}
}

// TestBuildCommand_SecurityContextTraitRefusesWhatTheLevelForbids: the merge
// keeps an authored capability, so the declared level is checked on the result;
// NET_BIND_SERVICE is fine, SYS_ADMIN is refused at baseline.
func TestBuildCommand_SecurityContextTraitRefusesWhatTheLevelForbids(t *testing.T) {
	appYAML := strings.Replace(securityContextMergeAppYAML, "add: [NET_BIND_SERVICE]", "add: [SYS_ADMIN]", 1)
	dir := t.TempDir()
	appPath := writeTempFile(t, dir, "app.yaml", fmt.Sprintf(appYAML, "            psaLevel: baseline"))
	profilePath := writeTempFile(t, dir, "cluster.yaml", testClusterYAML)
	var out bytes.Buffer
	err := buildInto(&out, &out, appPath, profilePath, "")
	if err == nil {
		t.Fatalf("expected the build to refuse SYS_ADMIN at baseline, output:\n%s", out.String())
	}
	for _, want := range []string{"SYS_ADMIN", "baseline", `container "web"`} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not name %q", err, want)
		}
	}
}

// testCRDManifestsAppYAML exercises the launcher-native crd and manifests
// component handlers: an inline CRD plus an inline namespaced manifest
// that omits metadata.namespace and must be stamped with the app namespace.
const testCRDManifestsAppYAML = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: my-app
  namespace: appns
spec:
  components:
    - name: widget-crds
      type: crd
      properties:
        inline: |
          apiVersion: apiextensions.k8s.io/v1
          kind: CustomResourceDefinition
          metadata:
            name: widgets.example.com
          spec:
            group: example.com
            names:
              kind: Widget
              plural: widgets
            scope: Namespaced
            versions:
              - name: v1
                served: true
                storage: true
                schema:
                  openAPIV3Schema:
                    type: object
    - name: extra
      type: manifests
      properties:
        inline: |
          apiVersion: v1
          kind: ConfigMap
          metadata:
            name: cm
          data:
            k: v
`

// topologySpreadAppYAML is a deployment component carrying the topology-spread
// trait; %s is spliced into the trait entry so the same document can carry an
// authored property.
const topologySpreadAppYAML = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: my-app
  namespace: default
spec:
  components:
    - name: api
      type: deployment
      properties:
        replicas: 3
        selector:
          matchLabels:
            app: api
        template:
          metadata:
            labels:
              app: api
          spec:
            containers:
              - name: api
                image: ghcr.io/example/api:v1.0.0
      traits:
        - type: topology-spread%s
`

// securityContextMergeAppYAML is a deployment that authors its own container
// security context next to a security-context trait; %s is the trait's
// properties.
const securityContextMergeAppYAML = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: my-app
  namespace: default
spec:
  components:
    - name: web
      type: deployment
      properties:
        selector:
          matchLabels:
            app: web
        template:
          metadata:
            labels:
              app: web
          spec:
            containers:
              - name: web
                image: ghcr.io/example/web:v1.0.0
                securityContext:
                  capabilities:
                    add: [NET_BIND_SERVICE]
                    drop: [ALL]
                  seccompProfile:
                    type: Localhost
                    localhostProfile: profiles/app.json
      traits:
        - type: security-context
          properties:
%s
`

func buildSecurityContextMerge(t *testing.T, traitProps string) (string, error) {
	t.Helper()
	dir := t.TempDir()
	appPath := writeTempFile(t, dir, "app.yaml", fmt.Sprintf(securityContextMergeAppYAML, traitProps))
	profilePath := writeTempFile(t, dir, "cluster.yaml", testClusterYAML)

	var out bytes.Buffer
	err := buildInto(&out, &out, appPath, profilePath, "")
	return out.String(), err
}
