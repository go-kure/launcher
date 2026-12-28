package components_test

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	helmv2 "github.com/fluxcd/helm-controller/api/v2"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

// publishedActionSchemas are the two published schemas that declare Flux's
// action objects, each with the ones it declares.
func publishedActionSchemas() map[string]struct {
	schema map[string]oam.PropertySchema
	keys   []string
	// required are the fields the schema marks, those the CRD requires.
	required []string
} {
	type published = struct {
		schema   map[string]oam.PropertySchema
		keys     []string
		required []string
	}
	return map[string]published{
		"helm": {components.HelmRule{}.PropertySchema(), []string{"driftDetection", "install", "upgrade"}, nil},
		"helmrelease": {
			(&components.HelmReleaseHandler{}).PropertySchema(),
			[]string{"driftDetection", "install", "upgrade", "test", "rollback", "uninstall"},
			[]string{"driftDetection.ignore[].paths", "install.strategy.name", "upgrade.strategy.name", "test.filters[].name"},
		},
	}
}

// schemaNode is the node of schema at the dotted path, "[]" naming the entry of
// a list.
func schemaNode(t *testing.T, schema map[string]oam.PropertySchema, path string) oam.PropertySchema {
	t.Helper()
	var node oam.PropertySchema
	for _, step := range strings.Split(path, ".") {
		name, list := strings.CutSuffix(step, "[]")
		next, ok := schema[name]
		if !ok {
			t.Fatalf("the schema does not name %q of %q", name, path)
		}
		node = next
		if list {
			if node.Items == nil {
				t.Fatalf("%q of %q declares no entry", name, path)
			}
			node = *node.Items
		}
		schema = node.Properties
	}
	return node
}

func TestHelmActionSchema_NamesTheFields(t *testing.T) {
	var described func(t *testing.T, path string, node oam.PropertySchema, required *[]string)
	described = func(t *testing.T, path string, node oam.PropertySchema, required *[]string) {
		if node.Type == "" && len(node.Types) == 0 {
			t.Errorf("%s declares no type", path)
		}
		if node.Description == "" {
			t.Errorf("%s has no description", path)
		}
		for name, child := range node.Properties {
			if child.Required {
				*required = append(*required, path+"."+name)
			}
			described(t, path+"."+name, child, required)
		}
		if node.Type == oam.PropertyTypeObject && !node.AdditionalProperties && node.AdditionalPropertiesSchema == nil {
			t.Errorf("%s is closed", path)
		}
		if node.Items != nil {
			described(t, path+"[]", *node.Items, required)
		}
	}
	for kind, published := range publishedActionSchemas() {
		t.Run(kind, func(t *testing.T) {
			var required []string
			for _, key := range published.keys {
				node := published.schema[key]
				if len(node.Properties) == 0 {
					t.Fatalf("%s names no field", key)
				}
				described(t, key, node, &required)
			}
			slices.Sort(required)
			if want := slices.Sorted(slices.Values(published.required)); !slices.Equal(required, want) {
				t.Errorf("required: %v, want %v", required, want)
			}
			for path, want := range map[string]oam.PropertyType{
				"driftDetection.ignore[].paths[]": oam.PropertyTypeString,
				"driftDetection.ignore[].target":  oam.PropertyTypeObject,
				"install.timeout":                 oam.PropertyTypeString,
				"install.remediation.retries":     oam.PropertyTypeInteger,
				"install.strategy.retryInterval":  oam.PropertyTypeString,
				"upgrade.remediation.strategy":    oam.PropertyTypeString,
				"upgrade.preserveValues":          oam.PropertyTypeBoolean,
			} {
				if got := schemaNode(t, published.schema, path).Type; got != want {
					t.Errorf("%s is of type %q, want %q", path, got, want)
				}
			}
		})
	}
}

// A field with a fixed set declares it, the ones `helmrelease` published before
// the fields were derived among them.
func TestHelmActionSchema_FixedSets(t *testing.T) {
	sets := map[string]string{
		"driftDetection.mode":             "warn",
		"install.crds":                    "CreateReplace",
		"install.strategy.name":           "RetryOnFailure",
		"upgrade.crds":                    "Skip",
		"upgrade.chartNameChangeStrategy": "Reinstall",
		"upgrade.serverSideApply":         "auto",
		"rollback.serverSideApply":        "disabled",
		"uninstall.deletionPropagation":   "orphan",
	}
	for kind, published := range publishedActionSchemas() {
		for path, member := range sets {
			key, _, _ := strings.Cut(path, ".")
			if !slices.Contains(published.keys, key) {
				continue
			}
			if set := schemaNode(t, published.schema, path).Enum; !slices.Contains(set, any(member)) {
				t.Errorf("%s: %s: set %v does not hold %q", kind, path, set, member)
			}
		}
	}
}

// The strategy fields take only the values the CRD takes. An authored "" is
// refused too: the object would carry it, and the CRD's set lacks it.
func TestHelmActionSchema_StrategySets(t *testing.T) {
	paths := map[string]struct {
		member string
		extra  func(value string) map[string]any
	}{
		"install.strategy.name": {"RetryOnFailure", func(v string) map[string]any {
			return map[string]any{"install": map[string]any{"strategy": map[string]any{"name": v}}}
		}},
		"upgrade.strategy.name": {"RemediateOnFailure", func(v string) map[string]any {
			return map[string]any{"upgrade": map[string]any{"strategy": map[string]any{"name": v}}}
		}},
		"upgrade.remediation.strategy": {"uninstall", func(v string) map[string]any {
			return map[string]any{"upgrade": map[string]any{"remediation": map[string]any{"strategy": v}}}
		}},
	}
	for path, c := range paths {
		for _, kind := range []string{"helm", "helmrelease"} {
			for _, v := range []string{"bogus", ""} {
				if _, err := validateAction(kind, c.extra(v)); err == nil || !strings.Contains(err.Error(), path) {
					t.Errorf("%s: %s: %q: error = %v, want a refusal naming the field", kind, path, v, err)
				}
			}
			if _, err := validateAction(kind, c.extra(c.member)); err != nil {
				t.Errorf("%s: %s: %q refused: %v", kind, path, c.member, err)
			}
		}
	}
}

// A program's pointer under a set `helmrelease` published before is refused, as
// it was: the set would not be checked on it.
func TestHelmActionSchema_SetFieldsRefusePointers(t *testing.T) {
	bogus := "bogus"
	cases := map[string]map[string]any{
		"driftDetection.mode": {"driftDetection": map[string]any{"mode": &bogus}},
		"install.crds":        {"install": map[string]any{"crds": &bogus}},
		"upgrade.crds":        {"upgrade": map[string]any{"crds": &bogus}},
	}
	for path, extra := range cases {
		for _, kind := range []string{"helm", "helmrelease"} {
			if _, err := validateAction(kind, extra); err == nil || !strings.Contains(err.Error(), path) {
				t.Errorf("%s: %s: error = %v, want the pointer refused", kind, path, err)
			}
		}
	}
}

// validateAction runs the authored-property check over a component of the kind
// with the action objects extra, and returns the properties it leaves.
func validateAction(kind string, extra map[string]any) (map[string]any, error) {
	tr := oam.NewTransformer(map[string]oam.ComponentHandler{"helmrelease": &components.HelmReleaseHandler{}}, nil)
	tr.RegisterBuiltinComponentLowering(components.HelmRule{})
	props := map[string]any{"chartRef": map[string]any{"kind": "OCIRepository", "name": "a"}}
	if kind == "helm" {
		props = map[string]any{"source": map[string]any{"kind": "OCIRepository", "name": "a"}}
	}
	for k, v := range extra {
		props[k] = v
	}
	app, err := tr.ValidateAuthoredProperties(&oam.Application{Spec: oam.ApplicationSpec{
		Components: []oam.Component{{Name: "web", Type: kind, Properties: props}},
	}})
	if err != nil {
		return nil, err
	}
	return app.Spec.Components[0].Properties, nil
}

// A key the schema does not name is not the schema's to refuse: the strict
// decode judges it, as it did before the fields were declared.
func TestHelmActionSchema_UnnamedKeysPass(t *testing.T) {
	for kind, published := range publishedActionSchemas() {
		for _, key := range published.keys {
			if _, err := validateAction(kind, map[string]any{key: map[string]any{"aLaterFluxField": true}}); err != nil {
				t.Errorf("%s: %s: %v", kind, key, err)
			}
		}
	}
}

func TestHelmActionSchema_RefusesNullListEntries(t *testing.T) {
	cases := map[string]map[string]any{
		"helm driftDetection.ignore":        {"driftDetection": map[string]any{"ignore": []any{nil}}},
		"helm driftDetection.paths":         {"driftDetection": map[string]any{"ignore": []any{map[string]any{"paths": []any{nil}}}}},
		"helmrelease driftDetection.ignore": {"driftDetection": map[string]any{"ignore": []any{nil}}},
		"helmrelease driftDetection.paths":  {"driftDetection": map[string]any{"ignore": []any{map[string]any{"paths": []any{nil}}}}},
		"helmrelease test.filters":          {"test": map[string]any{"filters": []any{nil}}},
	}
	for name, extra := range cases {
		kind, _, _ := strings.Cut(name, " ")
		if _, err := validateAction(kind, extra); err == nil || !strings.Contains(err.Error(), "null is not a valid array element") {
			t.Errorf("%s: error = %v, want the null entry refused", name, err)
		}
	}
}

// What passed before and still does: a null under a named key, a key in another
// case, and the Go values a library caller writes. Each decodes to the spec it
// decoded to without the schema check.
func TestHelmActionSchema_AcceptedInputsDecodeAsBefore(t *testing.T) {
	rollback := helmv2.RollbackRemediationStrategy
	cases := map[string]map[string]any{
		// Declared below a remediation for the first time: a pointer still passes.
		"Go pointer":     {"upgrade": map[string]any{"remediation": map[string]any{"strategy": &rollback}}},
		"null fields":    {"install": map[string]any{"timeout": nil, "strategy": nil, "remediation": nil}},
		"another case":   {"install": map[string]any{"Timeout": "5m"}},
		"integral float": {"install": map[string]any{"remediation": map[string]any{"retries": 3.0}}},
		"Go values":      {"upgrade": map[string]any{"timeout": &metav1.Duration{Duration: time.Minute}}},
	}
	decode := func(t *testing.T, props map[string]any) any {
		t.Helper()
		cfg, err := (&components.HelmReleaseHandler{}).ToApplicationConfig(&oam.Component{Name: "web", Type: "helmrelease", Properties: props}, "ns")
		if err != nil {
			t.Fatal(err)
		}
		return cfg.(*components.HelmReleaseConfig).Spec
	}
	for name, extra := range cases {
		t.Run(name, func(t *testing.T) {
			authored := map[string]any{"chartRef": map[string]any{"kind": "OCIRepository", "name": "a"}}
			for k, v := range extra {
				authored[k] = v
			}
			want := decode(t, authored)
			validated, err := validateAction("helmrelease", extra)
			if err != nil {
				t.Fatal(err)
			}
			if got := decode(t, validated); !reflect.DeepEqual(got, want) {
				t.Errorf("spec after the check = %#v, want %#v", got, want)
			}
		})
	}
}
