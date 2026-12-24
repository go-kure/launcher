package components_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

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

// A null at a published path does not turn a refused document into one that
// builds, and does not change what it builds. The inert fields of a HelmChart
// template are the exception, held by TestFluxDepth_InertChartFields.
func TestFluxDepth_NullFieldsBuildAsWritten(t *testing.T) {
	build := func(kind string, props map[string]any) (string, error) {
		config, err := registry.ComponentHandlers()[kind].ToApplicationConfig(&oam.Component{Name: "web", Type: kind, Properties: props}, "data")
		if err != nil {
			return "", err
		}
		objects, err := config.Generate(stack.NewApplication("web", "data", config))
		if err != nil {
			return "", err
		}
		data, err := json.Marshal(objects)
		return string(data), err
	}
	checked := func(kind string, props map[string]any) (string, error) {
		handler := registry.ComponentHandlers()[kind]
		app, err := oam.NewTransformer(map[string]oam.ComponentHandler{kind: handler}, nil).ValidateAuthoredProperties(&oam.Application{Spec: oam.ApplicationSpec{
			Components: []oam.Component{{Name: "web", Type: kind, Properties: props}},
		}})
		if err != nil {
			return "", err
		}
		return build(kind, app.Spec.Components[0].Properties)
	}
	chartBases := []func() map[string]any{
		func() map[string]any {
			return map[string]any{"chart": map[string]any{"spec": map[string]any{"chart": "c", "sourceRef": map[string]any{"kind": "HelmRepository", "name": "r"}}}}
		},
		func() map[string]any {
			return map[string]any{"chart": map[string]any{"kind": "OCIRepository", "spec": map[string]any{"url": "oci://example.com/charts/c"}}}
		},
	}
	compared := 0
	for _, kind := range fluxAPIKinds(t) {
		var paths []string
		var walk func(path string, node oam.PropertySchema)
		walk = func(path string, node oam.PropertySchema) {
			for name, field := range node.Properties {
				paths = append(paths, path+"/"+name)
				walk(path+"/"+name, field)
			}
			if node.Items != nil {
				walk(path+"[]", *node.Items)
			}
		}
		// A top-level field was declared before, so its null was dropped before.
		for name, field := range registry.ComponentHandlers()[kind].(oam.PropertySchemaProvider).PropertySchema() {
			walk(name, field)
		}
		slices.Sort(paths)
		bases := []func() map[string]any{func() map[string]any { return maps.Clone(enumBase(kind)) }}
		if kind == "helmrelease" {
			bases = chartBases
		}
		for _, base := range bases {
			for _, path := range paths {
				if strings.HasPrefix(path, "chart") && kind != "helmrelease" && kind != "helmchart" {
					continue
				}
				// A HelmChart template refuses a null handed to the handler
				// directly, which the schema check drops first. A template of
				// kind OCIRepository reads these fields, and is compared.
				if _, inert := fluxInertChartFields[strings.TrimPrefix(path, "chart/spec/")]; inert && kind == "helmrelease" && helmChartTemplate(base()) {
					continue
				}
				document := func() map[string]any {
					props := base()
					setAtPath(props, strings.Split(path, "/"), nil)
					return props
				}
				compared++
				want, buildErr := build(kind, document())
				got, checkErr := checked(kind, document())
				switch {
				case checkErr != nil:
				case buildErr != nil:
					t.Errorf("%s %s: a null is refused as written (%v) and builds after the schema check", kind, path, buildErr)
				case got != want:
					t.Errorf("%s %s: a null builds\n%s\nand built\n%s", kind, path, got, want)
				}
			}
		}
	}
	// A walk that finds no path passes every case above.
	if compared < 500 {
		t.Errorf("compared %d paths, want every nested path of the Flux kinds", compared)
	}
}

// helmChartTemplate reports whether props writes a chart template of kind
// HelmChart, the default.
func helmChartTemplate(props map[string]any) bool {
	chart, ok := props["chart"].(map[string]any)
	return ok && chart["kind"] == nil
}

// fluxInertChartFields are the fields below chart.spec that a chart template of
// kind HelmChart refuses, each with the zero of its type.
var fluxInertChartFields = map[string]any{
	"certSecretRef": map[string]any{}, "ignore": "", "insecure": false, "layerSelector": map[string]any{},
	"provider": "", "proxySecretRef": map[string]any{}, "ref": map[string]any{}, "secretRef": map[string]any{},
	"serviceAccountName": "", "suspend": false, "timeout": "0s", "url": "",
	"verify/matchOIDCIdentity": []any{}, "verify/trustedRootSecretRef": map[string]any{},
}

// An empty value of an inert chart field is refused, and a null is absent: it
// builds what the document builds without the line.
func TestFluxDepth_InertChartFields(t *testing.T) {
	const kind = "helmrelease"
	if len(fluxInertChartFields) != 14 {
		t.Fatalf("%d inert chart fields, want 14", len(fluxInertChartFields))
	}
	for _, field := range slices.Sorted(maps.Keys(fluxInertChartFields)) {
		base := func() map[string]any {
			return map[string]any{"chart": map[string]any{"spec": map[string]any{"chart": "c", "sourceRef": map[string]any{"kind": "HelmRepository", "name": "r"}}}}
		}
		with := func(value any) map[string]any {
			props := base()
			setAtPath(props, strings.Split("chart/spec/"+field, "/"), value)
			return props
		}
		name := "chart.spec." + strings.ReplaceAll(field, "/", ".")
		if checkErr, buildErr := buildDocument(kind, with(fluxInertChartFields[field])); !strings.Contains(fmt.Sprint(checkErr, buildErr), name) {
			t.Errorf("%s empty: check %v, build %v, want a refusal naming it", name, checkErr, buildErr)
		}
		// verify/x writes a verify object around the null, so it is compared
		// with that object left empty.
		omitted := base()
		if parent, _, nested := strings.Cut(field, "/"); nested {
			setAtPath(omitted, []string{"chart", "spec", parent}, map[string]any{})
		}
		if want, got := buildChecked(t, kind, omitted), buildChecked(t, kind, with(nil)); got != want {
			t.Errorf("%s: a null builds\n%s\nand built\n%s", name, got, want)
		}
	}
}

// A YAML date written where a selector takes a string builds as it did while
// the selector was open.
func TestFluxDepth_DateInASelectorBuildsAsWritten(t *testing.T) {
	props := func() map[string]any {
		var out map[string]any
		if err := yaml.Unmarshal([]byte("type: ExternalArtifact\nselectors: [{name: 2026-12-24, namespace: 2026-12-24}]\n"), &out); err != nil {
			t.Fatal(err)
		}
		// The document loader reads an unquoted date as a time.Time.
		date := time.Date(2026, time.December, 24, 0, 0, 0, 0, time.UTC)
		out["selectors"] = []any{map[string]any{"name": date, "namespace": date}}
		return out
	}
	const kind = "resourcesetinputprovider"
	if want, got := buildAsWritten(t, kind, props()), buildChecked(t, kind, props()); got != want {
		t.Errorf("%s builds\n%s\nand built\n%s", kind, got, want)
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
