package components_test

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"
	"sigs.k8s.io/yaml"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/registry"
)

// fluxAPIKinds are the component types of a Flux or Flux Operator API type.
func fluxAPIKinds(t *testing.T) []string {
	t.Helper()
	var out []string
	for kind, types := range enumKindTypes(t) {
		pkg := types[0].PkgPath()
		if strings.HasPrefix(pkg, "github.com/fluxcd/") || strings.HasPrefix(pkg, "github.com/controlplaneio-fluxcd/") {
			out = append(out, kind)
		}
	}
	slices.Sort(out)
	if len(out) != 15 {
		t.Fatalf("%d Flux kinds, want 15: %v", len(out), out)
	}
	return out
}

// buildAsWritten is what the handler builds from props with no schema check
// before it: what the document built while its schema left a node open.
func buildAsWritten(t *testing.T, kind string, props map[string]any) string {
	t.Helper()
	config, err := registry.ComponentHandlers()[kind].ToApplicationConfig(&oam.Component{Name: "web", Type: kind, Properties: props}, "data")
	if err != nil {
		t.Fatalf("%s: %v", kind, err)
	}
	objects, err := config.Generate(stack.NewApplication("web", "data", config))
	if err != nil {
		t.Fatalf("%s: %v", kind, err)
	}
	data, err := json.Marshal(objects)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// buildChecked is buildAsWritten of what the schema check returns.
func buildChecked(t *testing.T, kind string, props map[string]any) string {
	t.Helper()
	handler := registry.ComponentHandlers()[kind]
	app, err := oam.NewTransformer(map[string]oam.ComponentHandler{kind: handler}, nil).ValidateAuthoredProperties(&oam.Application{Spec: oam.ApplicationSpec{
		Components: []oam.Component{{Name: "web", Type: kind, Properties: props}},
	}})
	if err != nil {
		t.Fatalf("%s: %v", kind, err)
	}
	return buildAsWritten(t, kind, app.Spec.Components[0].Properties)
}

// fluxStringMapsLeftOpen are the maps of strings published without a value
// type, because the schema check drops a null entry of a typed map and the
// build writes "" for it.
var fluxStringMapsLeftOpen = map[string][]string{
	"fluxcd-kustomization": {"commonMetadata/annotations", "commonMetadata/labels", "postBuild/substitute"},
	"helmrelease":          {"chart/metadata/annotations", "chart/metadata/labels", "commonMetadata/annotations", "commonMetadata/labels"},
	"helmrepository":       {"accessFrom/namespaceSelectors[]/matchLabels"},
}

// A null entry of a map of strings builds as it did before the map was
// published: dropped from a selector it would select every namespace.
func TestFluxDepth_NullMapEntriesBuildAsWritten(t *testing.T) {
	compared := 0
	for _, kind := range fluxAPIKinds(t) {
		schema := registry.ComponentHandlers()[kind].(oam.PropertySchemaProvider).PropertySchema()
		typed := schemaMapPaths(schema)
		for _, path := range fluxStringMapsLeftOpen[kind] {
			if slices.Contains(typed, path) {
				t.Errorf("%s %s: declares a value type", kind, path)
			}
		}
		for _, path := range append(typed, fluxStringMapsLeftOpen[kind]...) {
			compared++
			document := func() map[string]any { return nullMapDocument(kind, path, map[string]any{"k": nil}) }
			if want, got := buildAsWritten(t, kind, document()), buildChecked(t, kind, document()); got != want {
				t.Errorf("%s %s: a null entry builds\n%s\nand built\n%s", kind, path, got, want)
			}
		}
	}
	// A walk that finds no map passes every case above.
	if compared < 19 {
		t.Errorf("compared %d maps, want the typed maps of the Flux kinds and the open ones", compared)
	}
}

// A full document of the two widest kinds builds the same object whether its
// schema check runs or not.
func TestFluxDepth_FullDocumentsBuildAsWritten(t *testing.T) {
	for kind, document := range map[string]string{
		"fluxcd-kustomization": `
interval: 10m
path: ./apps
prune: true
sourceRef: {kind: GitRepository, name: platform}
dependsOn: [{name: infrastructure}]
decryption: {provider: sops, secretRef: {name: sops-keys}}
kubeConfig: {secretRef: {name: remote, key: value}}
commonMetadata: {labels: {team: platform, unset: null}, annotations: {unset: null}}
postBuild:
  substitute: {region: eu, unset: null}
  substituteFrom: [{kind: ConfigMap, name: cluster-vars, optional: true}]
patches: [{patch: "- op: remove\n  path: /metadata/labels/env\n", target: {kind: Deployment}}]
images: [{name: podinfo, newTag: 6.7.0}]
healthChecks: [{apiVersion: apps/v1, kind: Deployment, name: podinfo}]
healthCheckExprs: [{apiVersion: example.com/v1, kind: Database, current: "true"}]
ignore: [{paths: [/spec/replicas], target: {kind: Deployment}}]
`,
		"helmrelease": `
interval: 10m
chart:
  spec:
    chart: podinfo
    version: 6.7.0
    sourceRef: {kind: HelmRepository, name: podinfo}
    verify: {provider: cosign, secretRef: {name: cosign-keys}}
dependsOn: [{name: database}]
kubeConfig: {secretRef: {name: remote}}
commonMetadata: {labels: {team: platform, unset: null}, annotations: {unset: null}}
driftDetection: {mode: enabled, ignore: [{paths: [/spec/replicas]}]}
install: {strategy: {name: RetryOnFailure}}
upgrade: {strategy: {name: RetryOnFailure}}
test: {enable: true, filters: [{name: smoke, exclude: true}]}
waitStrategy: {name: poller}
valuesFrom: [{kind: ConfigMap, name: podinfo-values}]
postRenderers:
  - kustomize:
      patches: [{patch: "- op: remove\n  path: /metadata/labels/env\n", target: {kind: Deployment}}]
      images: [{name: podinfo, newTag: 6.7.0}]
healthCheckExprs: [{apiVersion: example.com/v1, kind: Database, current: "true"}]
values: {replicaCount: 2}
`,
	} {
		props := func() map[string]any {
			var out map[string]any
			if err := yaml.Unmarshal([]byte(document), &out); err != nil {
				t.Fatal(err)
			}
			return out
		}
		if want, got := buildAsWritten(t, kind, props()), buildChecked(t, kind, props()); got != want {
			t.Errorf("%s builds\n%s\nand built\n%s", kind, got, want)
		}
	}
}

// What the published sets and lists refuse: a value outside a set, and a null
// list element, named by its index.
func TestFluxDepth_Refused(t *testing.T) {
	chartTemplate := func() map[string]any {
		return map[string]any{"chart": map[string]any{"spec": map[string]any{"chart": "c", "sourceRef": map[string]any{"kind": "HelmRepository", "name": "r"}}}}
	}
	ociTemplate := func() map[string]any {
		return map[string]any{"chart": map[string]any{"kind": "OCIRepository", "spec": map[string]any{"url": "oci://example.com/charts/c"}}}
	}
	commit := func(signingKey map[string]any) map[string]any {
		return map[string]any{"commit": map[string]any{"author": map[string]any{"email": "a@example.com"}, "signingKey": signingKey}}
	}
	nullElement := []any{nil}
	for _, c := range []struct {
		kind  string
		base  func() map[string]any
		path  string
		value any
		want  string
	}{
		{"fluxcd-kustomization", nil, "postBuild/substituteFrom", []any{map[string]any{"kind": "Pod", "name": "a"}}, "postBuild.substituteFrom[0].kind: value Pod not in allowed set"},
		{"fluxcd-kustomization", nil, "ignore[]/paths", nullElement, "ignore[0].paths[0]: null is not a valid array element"},
		{"helmchart", nil, "verify", map[string]any{"provider": "cosign", "matchOIDCIdentity": nullElement}, "verify.matchOIDCIdentity[0]: null is not a valid array element"},
		{"helmrelease", chartTemplate, "chart/spec/sourceRef/kind", "OCIRepository", "chart.spec.sourceRef.kind: value OCIRepository not in allowed set"},
		{"helmrelease", chartTemplate, "chart/spec/reconcileStrategy", "Always", "chart.spec.reconcileStrategy: value Always not in allowed set"},
		{"helmrelease", chartTemplate, "chart/spec/verify", map[string]any{"provider": "gpg"}, "chart.spec.verify.provider: value gpg not in allowed set"},
		{"helmrelease", ociTemplate, "chart/spec/provider", "gcs", "chart.spec.provider: value gcs not in allowed set"},
		{"helmrelease", ociTemplate, "chart/spec/layerSelector", map[string]any{"operation": "unpack"}, "chart.spec.layerSelector.operation: value unpack not in allowed set"},
		{"helmrelease", nil, "postRenderers[]/kustomize/images", nullElement, "postRenderers[0].kustomize.images[0]: null is not a valid array element"},
		{"helmrepository", nil, "accessFrom/namespaceSelectors", nullElement, "accessFrom.namespaceSelectors[0]: null is not a valid array element"},
		{"imagepolicy", nil, "policy", map[string]any{"alphabetical": map[string]any{"order": "up"}}, "policy.alphabetical.order: value up not in allowed set"},
		{"imagepolicy", nil, "policy", map[string]any{"numerical": map[string]any{"order": "up"}}, "policy.numerical.order: value up not in allowed set"},
		{"imageupdateautomation", nil, "git", commit(map[string]any{"type": "x509", "secretRef": map[string]any{"name": "key"}}), "git.commit.signingKey.type: value x509 not in allowed set"},
	} {
		base := c.base
		if base == nil {
			base = func() map[string]any { return maps.Clone(enumBase(c.kind)) }
		}
		props := base()
		setAtPath(props, strings.Split(c.path, "/"), c.value)
		checkErr, buildErr := buildDocument(c.kind, props)
		if checkErr == nil || !strings.Contains(checkErr.Error(), c.want) {
			t.Errorf("%s %s: check %v (build %v), want %q", c.kind, c.path, checkErr, buildErr, c.want)
		}
	}
}
