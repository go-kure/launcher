package components_test

import (
	"encoding/json"
	"maps"
	"math"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	helmv2 "github.com/fluxcd/helm-controller/api/v2"
	"github.com/go-kure/kure/pkg/stack"
	"go.yaml.in/yaml/v3"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

// hrChart is the smallest valid chart block: a chart in an existing HelmRepository.
func hrChart() map[string]any {
	return map[string]any{"spec": map[string]any{
		"chart":     "podinfo",
		"sourceRef": map[string]any{"kind": "HelmRepository", "name": "podinfo"},
	}}
}

func hrConfig(t *testing.T, name string, props map[string]any) stack.ApplicationConfig {
	t.Helper()
	cfg, err := (&components.HelmReleaseHandler{}).ToApplicationConfig(
		&oam.Component{Name: name, Type: "helmrelease", Properties: props}, "demo")
	if err != nil {
		t.Fatalf("ToApplicationConfig: %v", err)
	}
	return cfg
}

// hrGenerate renders cfg, under fluxNS when non-empty, and returns its one
// object, the HelmRelease.
func hrGenerate(t *testing.T, cfg stack.ApplicationConfig, fluxNS string) *helmv2.HelmRelease {
	t.Helper()
	if fluxNS != "" {
		cfg.(interface{ SetFluxNamespace(string) }).SetFluxNamespace(fluxNS)
	}
	objs, err := cfg.Generate(stack.NewApplication("x", "demo", cfg))
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if len(objs) != 1 {
		t.Fatalf("Generate emitted %d objects, want exactly the HelmRelease", len(objs))
	}
	hr, ok := (*objs[0]).(*helmv2.HelmRelease)
	if !ok {
		t.Fatalf("Generate emitted %T, want a HelmRelease", *objs[0])
	}
	return hr
}

func TestHelmReleaseHandler_CanHandle(t *testing.T) {
	h := &components.HelmReleaseHandler{}
	if !h.CanHandle("helmrelease") || h.CanHandle("helm") {
		t.Error("CanHandle must accept helmrelease only")
	}
}

// TestHelmReleaseHandler_SchemaMatchesSpec ties the published schema to the
// struct: exactly HelmReleaseSpec's top-level JSON keys, each with the
// property type its Go field encodes as. An upstream field added or removed on
// a helm-controller bump turns this red.
func TestHelmReleaseHandler_SchemaMatchesSpec(t *testing.T) {
	schema := (&components.HelmReleaseHandler{}).PropertySchema()
	want := map[string]oam.PropertyType{}
	durationType := reflect.TypeFor[metav1.Duration]()
	for f := range reflect.TypeFor[helmv2.HelmReleaseSpec]().Fields() {
		key, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		ft := f.Type
		if ft.Kind() == reflect.Pointer {
			ft = ft.Elem()
		}
		var pt oam.PropertyType
		switch {
		case ft == durationType, ft.Kind() == reflect.String:
			pt = oam.PropertyTypeString
		case ft.Kind() == reflect.Bool:
			pt = oam.PropertyTypeBoolean
		case ft.Kind() == reflect.Int:
			pt = oam.PropertyTypeInteger
		case ft.Kind() == reflect.Slice:
			pt = oam.PropertyTypeArray
		case ft.Kind() == reflect.Struct:
			pt = oam.PropertyTypeObject
		default:
			t.Fatalf("field %s: unmapped kind %s", f.Name, ft.Kind())
		}
		want[key] = pt
	}
	got := map[string]oam.PropertyType{}
	for k, s := range schema {
		got[k] = s.Type
		if s.Description == "" {
			t.Errorf("property %q has no description", k)
		}
	}
	// The one named exception to "exactly HelmReleaseSpec's keys": `endpoints` is
	// launcher's own declaration of the pods the chart renders (go-kure/launcher#1132),
	// split off before the strict decode and never part of the spec. Everything else must
	// still be the struct's.
	if s, ok := schema["endpoints"]; !ok || s.Type != oam.PropertyTypeArray {
		t.Errorf("schema[endpoints] = %+v, want the launcher-owned array", s)
	}
	delete(got, "endpoints")
	if !reflect.DeepEqual(got, want) {
		t.Errorf("schema keys/types = %v\nwant %v", got, want)
	}
}

// TestHelmReleaseHandler_EveryFieldReachable: no HelmReleaseSpec field is
// unreachable through the strict decode. The exclusion list is explicit and
// must stay empty.
func TestHelmReleaseHandler_EveryFieldReachable(t *testing.T) {
	excluded := []string{}
	got := builtin.UnreachableJSONFields(reflect.TypeFor[helmv2.HelmReleaseSpec]())
	if !slices.Equal(got, excluded) {
		t.Errorf("unreachable HelmReleaseSpec fields: %v, want %v", got, excluded)
	}
}

// fullHelmReleaseProps sets every top-level HelmReleaseSpec key except
// chartRef (exclusive with chart), with durations in the canonical form
// metav1.Duration re-encodes to, so the emitted spec can be compared with the
// authored map key for key.
const fullHelmReleaseProps = `
chart:
  spec:
    chart: podinfo
    version: 6.x
    sourceRef: {kind: HelmRepository, name: podinfo, namespace: sources}
interval: 10m0s
kubeConfig:
  secretRef: {name: remote, key: value}
suspend: true
releaseName: web
targetNamespace: web-ns
storageNamespace: helm-state
dependsOn:
  - {name: db, namespace: data}
timeout: 5m0s
maxHistory: 3
serviceAccountName: deployer
persistentClient: false
driftDetection:
  mode: warn
install:
  crds: Create
  remediation: {retries: 2}
upgrade:
  crds: CreateReplace
  cleanupOnFail: true
test:
  enable: true
rollback:
  recreate: true
uninstall:
  keepHistory: true
valuesFrom:
  - {kind: Secret, name: creds, valuesKey: v.yaml, targetPath: auth.token, optional: true}
values:
  replicaCount: 2
  big: 9007199254740993
  image: {tag: "1.2"}
commonMetadata:
  labels: {team: web}
postRenderers:
  - kustomize:
      patches:
        - patch: '[{"op":"add","path":"/metadata/labels/x","value":"y"}]'
          target: {kind: Deployment}
postRenderStrategy: combined
waitStrategy:
  name: poller
healthCheckExprs:
  - {apiVersion: example.com/v1, kind: Thing, current: status.ready == true}
`

func yamlProps(t *testing.T, doc string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := yaml.Unmarshal([]byte(doc), &m); err != nil {
		t.Fatalf("yaml: %v", err)
	}
	return m
}

func jsonShape(t *testing.T, v any) any {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.UseNumber()
	var out any
	if err := dec.Decode(&out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return out
}

// TestHelmReleaseHandler_ProjectsEveryField: an authored map carrying every
// top-level key comes out as spec unchanged, key for key, big integers exact.
func TestHelmReleaseHandler_ProjectsEveryField(t *testing.T) {
	props := yamlProps(t, fullHelmReleaseProps)
	hr := hrGenerate(t, hrConfig(t, "web", props), "")
	if got, want := jsonShape(t, hr.Spec), jsonShape(t, props); !reflect.DeepEqual(got, want) {
		gj, _ := json.MarshalIndent(got, "", " ")
		wj, _ := json.MarshalIndent(want, "", " ")
		t.Errorf("emitted spec differs from authored properties\ngot:  %s\nwant: %s", gj, wj)
	}
	var authoredKeys []string
	for k := range props {
		authoredKeys = append(authoredKeys, k)
	}
	if len(authoredKeys) != len((&components.HelmReleaseHandler{}).PropertySchema())-2 { // minus chartRef and the launcher-owned endpoints
		t.Errorf("fixture sets %d keys; it must set every spec key but chartRef", len(authoredKeys))
	}
}

func TestHelmReleaseHandler_Identity(t *testing.T) {
	hr := hrGenerate(t, hrConfig(t, "web", map[string]any{"chart": hrChart()}), "")
	if hr.Name != "web" || hr.Namespace != "demo" {
		t.Errorf("HelmRelease %s/%s, want demo/web", hr.Namespace, hr.Name)
	}
	if hr.APIVersion != "helm.toolkit.fluxcd.io/v2" || hr.Kind != "HelmRelease" {
		t.Errorf("TypeMeta %s %s", hr.APIVersion, hr.Kind)
	}
	if hr.Spec.TargetNamespace != "" {
		t.Errorf("targetNamespace %q set without a Flux namespace", hr.Spec.TargetNamespace)
	}

	hr = hrGenerate(t, hrConfig(t, "web", map[string]any{"chart": hrChart()}), "flux-system")
	if hr.Namespace != "flux-system" {
		t.Errorf("namespace %q under a Flux namespace, want flux-system", hr.Namespace)
	}
}

// TestHelmReleaseHandler_TargetNamespaceUnderFluxNamespace (C20): with a Flux
// namespace and no authored targetNamespace, the release still installs into
// the application namespace; an authored value wins. The release keeps the
// component's name: spec.releaseName is set, so Flux does not prefix the target
// namespace (go-kure/launcher#785).
func TestHelmReleaseHandler_TargetNamespaceUnderFluxNamespace(t *testing.T) {
	hr := hrGenerate(t, hrConfig(t, "web", map[string]any{"chart": hrChart()}), "flux-system")
	if hr.Spec.TargetNamespace != "demo" {
		t.Errorf("targetNamespace = %q, want the application namespace demo", hr.Spec.TargetNamespace)
	}
	if got := hr.GetReleaseName(); got != "web" {
		t.Errorf("release name = %q, want web", got)
	}

	hr = hrGenerate(t, hrConfig(t, "web", map[string]any{"chart": hrChart(), "targetNamespace": "elsewhere"}), "flux-system")
	if hr.Spec.TargetNamespace != "elsewhere" {
		t.Errorf("authored targetNamespace lost: %q", hr.Spec.TargetNamespace)
	}
}

// TestHelmReleaseHandler_StorageNamespace (go-kure/launcher#988): under a Flux
// namespace an unauthored storageNamespace is the effective targetNamespace,
// authored or defaulted, so the release's Helm storage stays with the release
// rather than in the Flux namespace. An authored storageNamespace is written
// as it is, and without a Flux namespace none is set.
func TestHelmReleaseHandler_StorageNamespace(t *testing.T) {
	cases := []struct {
		name        string
		fluxNS      string
		props       map[string]any
		wantStorage string
	}{
		{"Flux namespace, target defaulted", "flux-system", map[string]any{}, "demo"},
		{"Flux namespace, target authored", "flux-system", map[string]any{"targetNamespace": "elsewhere"}, "elsewhere"},
		{"Flux namespace, storage authored", "flux-system", map[string]any{"storageNamespace": "helm-state"}, "helm-state"},
		{"Flux namespace, both authored", "flux-system", map[string]any{"targetNamespace": "elsewhere", "storageNamespace": "helm-state"}, "helm-state"},
		{"no Flux namespace", "", map[string]any{}, ""},
		{"no Flux namespace, target authored", "", map[string]any{"targetNamespace": "elsewhere"}, ""},
		{"no Flux namespace, storage authored", "", map[string]any{"storageNamespace": "helm-state"}, "helm-state"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			props := map[string]any{"chart": hrChart()}
			maps.Copy(props, tc.props)
			hr := hrGenerate(t, hrConfig(t, "web", props), tc.fluxNS)
			if hr.Spec.StorageNamespace != tc.wantStorage {
				t.Errorf("storageNamespace = %q, want %q", hr.Spec.StorageNamespace, tc.wantStorage)
			}
		})
	}
}

func TestHelmReleaseHandler_IntervalDefault(t *testing.T) {
	hr := hrGenerate(t, hrConfig(t, "web", map[string]any{"chart": hrChart()}), "")
	if hr.Spec.Interval.Duration != 60*time.Minute {
		t.Errorf("default interval = %v, want 60m", hr.Spec.Interval.Duration)
	}
	hr = hrGenerate(t, hrConfig(t, "web", map[string]any{"chart": hrChart(), "interval": "10m"}), "")
	if hr.Spec.Interval.Duration != 10*time.Minute {
		t.Errorf("authored interval = %v, want 10m", hr.Spec.Interval.Duration)
	}
}

func TestHelmReleaseHandler_ChartRef(t *testing.T) {
	ref := map[string]any{"kind": "OCIRepository", "name": "podinfo"}
	hr := hrGenerate(t, hrConfig(t, "web", map[string]any{"chartRef": ref}), "")
	if hr.Spec.ChartRef == nil || hr.Spec.ChartRef.Kind != "OCIRepository" || hr.Spec.ChartRef.Name != "podinfo" || hr.Spec.Chart != nil {
		t.Errorf("chartRef not projected: %+v / %+v", hr.Spec.ChartRef, hr.Spec.Chart)
	}
}

// TestHelmReleaseHandler_ValuesNumbersStayExact: the pass over the authored
// chart keys reads numbers as the decode does, exact, so a Helm value a float64
// cannot hold is neither refused nor rounded, with chart or chartRef.
func TestHelmReleaseHandler_ValuesNumbersStayExact(t *testing.T) {
	for name, source := range map[string]map[string]any{
		"chart":    {"chart": hrChart()},
		"chartRef": {"chartRef": map[string]any{"kind": "OCIRepository", "name": "podinfo"}},
	} {
		t.Run(name, func(t *testing.T) {
			props := maps.Clone(source)
			props["values"] = map[string]any{"n": json.Number("1e400")}
			hr := hrGenerate(t, hrConfig(t, "web", props), "")
			if got := string(hr.Spec.Values.Raw); got != `{"n":1e400}` {
				t.Errorf("values = %s, want {\"n\":1e400}", got)
			}
		})
	}
}

func TestHelmReleaseHandler_Refuses(t *testing.T) {
	ref := map[string]any{"kind": "OCIRepository", "name": "podinfo"}
	cases := []struct {
		name  string
		props map[string]any
		want  string
	}{
		{"neither chart nor chartRef", map[string]any{}, "exactly one of chart and chartRef"},
		{"both chart and chartRef", map[string]any{"chart": hrChart(), "chartRef": ref}, "exactly one of chart and chartRef"},
		{"unknown top-level key", map[string]any{"chart": hrChart(), "chartt": "x"}, `unknown field "chartt"`},
		{"unknown nested key", map[string]any{"chart": map[string]any{"spec": map[string]any{"chart": "p", "sourceRef": map[string]any{"kind": "HelmRepository", "name": "p"}, "chartVersion": "1"}}}, `unknown field "chartVersion"`},
		{"unknown key in valuesFrom item", map[string]any{"chart": hrChart(), "valuesFrom": []any{map[string]any{"kind": "Secret", "name": "s", "key": "x"}}}, `unknown field "key"`},
		// valuesFrom kind is Flux's enum, checked at build time
		// (go-kure/launcher#748): exact case, no other kind, any entry.
		{"valuesFrom kind missing", map[string]any{"chart": hrChart(), "valuesFrom": []any{map[string]any{"name": "s"}}}, "helmrelease: valuesFrom[0].kind is required: one of Secret, ConfigMap"},
		{"valuesFrom kind lowercase", map[string]any{"chart": hrChart(), "valuesFrom": []any{map[string]any{"kind": "secret", "name": "s"}}}, `helmrelease: valuesFrom[0].kind "secret" is not one of Secret, ConfigMap`},
		{"valuesFrom kind a source kind", map[string]any{"chart": hrChart(), "valuesFrom": []any{map[string]any{"kind": "HelmRepository", "name": "s"}}}, `helmrelease: valuesFrom[0].kind "HelmRepository" is not one of Secret, ConfigMap`},
		{"valuesFrom kind on a later entry", map[string]any{"chart": hrChart(), "valuesFrom": []any{map[string]any{"kind": "ConfigMap", "name": "a"}, map[string]any{"kind": "Configmap", "name": "b"}}}, `helmrelease: valuesFrom[1].kind "Configmap" is not one of Secret, ConfigMap`},
		// name, valuesKey and targetPath follow the CRD's limits and patterns
		// (go-kure/launcher#762); lengths count characters.
		{"valuesFrom name missing", hrValuesFrom(map[string]any{"kind": "Secret"}), "helmrelease: valuesFrom[0].name is required"},
		{"valuesFrom name too long", hrValuesFrom(map[string]any{"kind": "Secret", "name": strings.Repeat("a", 254)}), "helmrelease: valuesFrom[0].name is 254 characters, more than 253"},
		{"valuesFrom valuesKey with a space", hrValuesFrom(map[string]any{"kind": "Secret", "name": "s", "valuesKey": "values yaml"}), `helmrelease: valuesFrom[0].valuesKey "values yaml" does not match ^[\-._a-zA-Z0-9]+$`},
		{"valuesFrom valuesKey too long", hrValuesFrom(map[string]any{"kind": "Secret", "name": "s", "valuesKey": strings.Repeat("k", 254)}), "helmrelease: valuesFrom[0].valuesKey is 254 characters, more than 253"},
		{"valuesFrom targetPath with a space", hrValuesFrom(map[string]any{"kind": "Secret", "name": "s", "targetPath": "a b"}), `helmrelease: valuesFrom[0].targetPath "a b" does not match `},
		{"valuesFrom targetPath index too long", hrValuesFrom(map[string]any{"kind": "Secret", "name": "s", "targetPath": "a[123456]"}), `helmrelease: valuesFrom[0].targetPath "a[123456]" does not match `},
		{"valuesFrom targetPath too long", hrValuesFrom(map[string]any{"kind": "Secret", "name": "s", "targetPath": strings.Repeat("p", 251)}), "helmrelease: valuesFrom[0].targetPath is 251 characters, more than 250"},
		{"valuesFrom name on a later entry", hrValuesFrom(map[string]any{"kind": "Secret", "name": "s"}, map[string]any{"kind": "ConfigMap", "name": ""}), "helmrelease: valuesFrom[1].name is required"},
		{"wrong type bool", map[string]any{"chart": hrChart(), "suspend": "yes"}, "suspend"},
		{"wrong type integer", map[string]any{"chart": hrChart(), "maxHistory": "3"}, "maxHistory"},
		{"wrong type object", map[string]any{"chart": "podinfo"}, "chart"},
		{"invalid duration", map[string]any{"chart": hrChart(), "interval": "5minutes"}, "5minutes"},
		{"values not an object", map[string]any{"chart": hrChart(), "values": []any{1}}, "values must be a JSON object"},
		{"NaN in values", map[string]any{"chart": hrChart(), "values": map[string]any{"x": math.NaN()}}, "NaN"},
		{"+Inf in values", map[string]any{"chart": hrChart(), "values": map[string]any{"x": map[string]any{"y": math.Inf(1)}}}, "+Inf"},
		// valuesMode moved to the helm component (go-kure/launcher#702): any
		// value is an unknown key, with a pointer to what replaced it.
		{"valuesMode configMap", map[string]any{"chart": hrChart(), "valuesMode": "configMap", "values": map[string]any{"a": 1}}, `unknown field "valuesMode"; helmrelease no longer takes valuesMode (go-kure/launcher#702)`},
		{"valuesMode inline", map[string]any{"chart": hrChart(), "valuesMode": "inline"}, `unknown field "valuesMode"; helmrelease no longer takes valuesMode`},
		// The chart template (helm-controller api v1.7.1): of kind HelmChart,
		// a sourceRef and a chart, and none of the OCIRepository fields it
		// inlines, whatever their value. Kind OCIRepository's own rules are
		// TestHelmReleaseOCIChart_Refuses'.
		{"chart kind OCIRepository with a HelmChart template", hrChartWith(map[string]any{"kind": "OCIRepository"}, nil), "helmrelease: chart.spec.url is required under chart.kind OCIRepository"},
		{"chart kind another", hrChartWith(map[string]any{"kind": "GitRepository"}, nil), `chart.kind "GitRepository": the Flux API takes HelmChart (the default) or OCIRepository`},
		{"chart without a sourceRef", map[string]any{"chart": map[string]any{"spec": map[string]any{"chart": "podinfo"}}}, "chart.spec.sourceRef: required"},
		{"chart sourceRef without a kind", map[string]any{"chart": map[string]any{"spec": map[string]any{"chart": "podinfo", "sourceRef": map[string]any{"name": "podinfo"}}}}, "chart.spec.sourceRef.kind: required"},
		{"chart without a chart", map[string]any{"chart": map[string]any{"spec": map[string]any{"sourceRef": map[string]any{"kind": "HelmRepository", "name": "podinfo"}}}}, "chart.spec.chart: required"},
		{"chart with an empty chart", hrChartWith(nil, map[string]any{"chart": ""}), "chart.spec.chart: required"},
		{"chart url", hrChartWith(nil, map[string]any{"url": "oci://ghcr.io/org/charts/podinfo"}), "chart.spec.url: not read for a chart template of kind HelmChart"},
		{"chart suspend false", hrChartWith(nil, map[string]any{"suspend": false}), "chart.spec.suspend: not read for a chart template of kind HelmChart"},
		{"chart insecure null", hrChartWith(nil, map[string]any{"insecure": nil}), "chart.spec.insecure: not read for a chart template of kind HelmChart"},
		// Refused as inert, not held to the form kind OCIRepository reads it in.
		{"chart timeout with h", hrChartWith(nil, map[string]any{"timeout": "1h"}), "chart.spec.timeout: not read for a chart template of kind HelmChart"},
		{"chart proxySecretRef", hrChartWith(nil, map[string]any{"proxySecretRef": map[string]any{"name": "p"}}), "chart.spec.proxySecretRef: not read for a chart template of kind HelmChart"},
		{"chart folded key", hrChartWith(nil, map[string]any{"LayerSelector": map[string]any{}}), "chart.spec.layerSelector: not read for a chart template of kind HelmChart"},
		{"chart verify matchOIDCIdentity", hrChartWith(nil, map[string]any{"verify": map[string]any{"provider": "cosign", "matchOIDCIdentity": []any{}}}), "chart.spec.verify.matchOIDCIdentity: not read for a chart template of kind HelmChart"},
		{"chart verify trustedRootSecretRef", hrChartWith(nil, map[string]any{"verify": map[string]any{"provider": "cosign", "trustedRootSecretRef": map[string]any{"name": "root"}}}), "chart.spec.verify.trustedRootSecretRef: not read for a chart template of kind HelmChart"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := (&components.HelmReleaseHandler{}).ToApplicationConfig(
				&oam.Component{Name: "web", Type: "helmrelease", Properties: tc.props}, "demo")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want one containing %q", err, tc.want)
			}
		})
	}
}

// hrChartWith is a helmrelease document whose chart is hrChart's with the keys
// of top set on the template and those of spec on its spec.
func hrChartWith(top, spec map[string]any) map[string]any {
	chart := hrChart()
	maps.Copy(chart, top)
	maps.Copy(chart["spec"].(map[string]any), spec)
	return map[string]any{"chart": chart}
}

// hrValuesFrom is a valid helmrelease document with the given valuesFrom
// entries.
func hrValuesFrom(entries ...map[string]any) map[string]any {
	from := make([]any, len(entries))
	for i, e := range entries {
		from[i] = e
	}
	return map[string]any{"chart": hrChart(), "valuesFrom": from}
}

// TestHelmReleaseHandler_ValuesFromAccepts: valuesFrom entries at the CRD's
// limits and covering its patterns build. The multi-byte name is 253
// characters but more bytes, so only a character count admits it.
func TestHelmReleaseHandler_ValuesFromAccepts(t *testing.T) {
	cases := map[string]map[string]any{
		"name at the limit":            {"kind": "Secret", "name": strings.Repeat("a", 253)},
		"multi-byte name at the limit": {"kind": "Secret", "name": strings.Repeat("é", 253)},
		"valuesKey at the limit":       {"kind": "ConfigMap", "name": "c", "valuesKey": strings.Repeat("k", 253)},
		"valuesKey every class":        {"kind": "ConfigMap", "name": "c", "valuesKey": "values-1_a.yaml"},
		"targetPath at the limit":      {"kind": "Secret", "name": "s", "targetPath": strings.Repeat("p", 250)},
		"targetPath every class":       {"kind": "Secret", "name": "s", "valuesKey": "token", "targetPath": `a.b_c-d[0]\e/f[12345]`},
	}
	for name, entry := range cases {
		t.Run(name, func(t *testing.T) {
			hrGenerate(t, hrConfig(t, "web", hrValuesFrom(entry)), "")
		})
	}
}

// TestHelmReleaseHandler_ValuesModeHint: the authored-property check appends
// the pointer to helm's valuesMode for the removed valuesMode key only.
func TestHelmReleaseHandler_ValuesModeHint(t *testing.T) {
	h := &components.HelmReleaseHandler{}
	if got := h.UnsupportedFieldHint("valuesMode"); !strings.Contains(got, "helm component's valuesMode: configMap") {
		t.Errorf("valuesMode hint = %q", got)
	}
	for _, key := range []string{"valuesmode", "chartt", "values"} {
		if got := h.UnsupportedFieldHint(key); got != "" {
			t.Errorf("hint for %q = %q, want none", key, got)
		}
	}
}

// TestHelmReleaseHandler_GenerateDoesNotAlias: rendering twice gives equal,
// independent output, and editing one render leaves the config untouched.
func TestHelmReleaseHandler_GenerateDoesNotAlias(t *testing.T) {
	cfg := hrConfig(t, "web", map[string]any{
		"chart":      hrChart(),
		"values":     map[string]any{"a": 1},
		"valuesFrom": []any{map[string]any{"kind": "Secret", "name": "creds"}, map[string]any{"kind": "ConfigMap", "name": "extra"}},
	})
	hr1 := hrGenerate(t, cfg, "")
	hr1.Spec.ValuesFrom[0].Name = "mutated"
	hr1.Spec.Chart.Spec.Chart = "mutated"
	hr2 := hrGenerate(t, cfg, "")
	if hr2.Spec.ValuesFrom[0].Name != "creds" || hr2.Spec.Chart.Spec.Chart != "podinfo" {
		t.Errorf("second render saw the first render's edits: %+v", hr2.Spec)
	}
	spec := cfg.(*components.HelmReleaseConfig).Spec
	if spec.Values == nil || len(spec.ValuesFrom) != 2 || spec.Interval.Duration != 0 || spec.TargetNamespace != "" {
		t.Errorf("Generate mutated the config's spec: %+v", spec)
	}
}

// TestHelmReleaseConfig_GenerateValidatesDirectConfig: a config built directly
// is checked at the emission boundary as the parse path checks it.
func TestHelmReleaseConfig_GenerateValidatesDirectConfig(t *testing.T) {
	chartRef := &helmv2.CrossNamespaceSourceReference{Kind: "OCIRepository", Name: "p"}
	cases := map[string]*components.HelmReleaseConfig{
		"no chart":         {Name: "web"},
		"values not JSON":  {Name: "web", Spec: helmv2.HelmReleaseSpec{ChartRef: chartRef, Values: &apiextensionsv1.JSON{Raw: []byte(`{"a":`)}}},
		"values a string":  {Name: "web", Spec: helmv2.HelmReleaseSpec{ChartRef: chartRef, Values: &apiextensionsv1.JSON{Raw: []byte(`"s"`)}}},
		"trailing content": {Name: "web", Spec: helmv2.HelmReleaseSpec{ChartRef: chartRef, Values: &apiextensionsv1.JSON{Raw: []byte(`{"a":1} {}`)}}},
		"valuesFrom kind":  {Name: "web", Spec: helmv2.HelmReleaseSpec{ChartRef: chartRef, ValuesFrom: []helmv2.ValuesReference{{Kind: "Bucket", Name: "b"}}}},
		"valuesFrom name":  {Name: "web", Spec: helmv2.HelmReleaseSpec{ChartRef: chartRef, ValuesFrom: []helmv2.ValuesReference{{Kind: "Secret"}}}},
		"valuesFrom key":   {Name: "web", Spec: helmv2.HelmReleaseSpec{ChartRef: chartRef, ValuesFrom: []helmv2.ValuesReference{{Kind: "Secret", Name: "s", ValuesKey: "a/b"}}}},
		"valuesFrom path":  {Name: "web", Spec: helmv2.HelmReleaseSpec{ChartRef: chartRef, ValuesFrom: []helmv2.ValuesReference{{Kind: "Secret", Name: "s", TargetPath: "a b"}}}},
	}
	names := make([]string, 0, len(cases))
	for n := range cases {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		if _, err := cases[n].Generate(nil); err == nil {
			t.Errorf("%s: Generate accepted an invalid config", n)
		}
	}
}

// TestTransform_HelmRelease_FluxNamespace runs the transform pipeline with a
// Flux namespace: the HelmRelease lands in the Flux namespace and the release
// targets the application namespace, where its Helm storage stays too.
func TestTransform_HelmRelease_FluxNamespace(t *testing.T) {
	tr := oam.NewTransformer(map[string]oam.ComponentHandler{"helmrelease": &components.HelmReleaseHandler{}}, nil)
	app := &oam.Application{
		Metadata: oam.Metadata{Name: "shop", Namespace: "shop"},
		Spec: oam.ApplicationSpec{Components: []oam.Component{{
			Name: "web", Type: "helmrelease",
			Properties: map[string]any{"chart": hrChart(), "values": map[string]any{"a": 1}},
		}}},
	}
	cluster, err := tr.Transform(app, oam.TransformContext{FluxNamespace: "flux-system"})
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	var found bool
	var walk func(*stack.Node)
	walk = func(n *stack.Node) {
		if n == nil {
			return
		}
		if n.Bundle != nil {
			for _, a := range n.Bundle.Applications {
				if a.Name != "web" {
					continue
				}
				found = true
				hr := hrGenerate(t, a.Config, "")
				if hr.Namespace != "flux-system" || hr.Spec.TargetNamespace != "shop" || hr.Spec.StorageNamespace != "shop" {
					t.Errorf("HelmRelease %s, targetNamespace %q, storageNamespace %q", hr.Namespace, hr.Spec.TargetNamespace, hr.Spec.StorageNamespace)
				}
			}
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(cluster.Node)
	if !found {
		t.Fatal("helmrelease application not found")
	}
}
