package definition_test

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/definition"
)

// The tests in this file hold that publishing a definition's CRD to full depth
// changes nothing a build does (go-kure/launcher#2069). The CRD is a made-up
// Gadget with the nodes where a null, an exact number, a set, a Go value or a
// key's letter case decides.

const depthCRD = `apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata:
  name: gadgets.example.gokure.dev
spec:
  group: example.gokure.dev
  names: {kind: Gadget, listKind: GadgetList, plural: gadgets, singular: gadget}
  scope: Namespaced
  versions:
  - name: v1alpha1
    served: true
    storage: true
    schema:
      openAPIV3Schema:
        type: object
        properties:
          spec:
            type: object
            required: [requiredNullable, required]
            properties:
              requiredNullable: {type: string, nullable: true}
              required: {type: string}
              optionalNullable: {type: string, nullable: true}
              optional: {type: string}
              set: {type: string, nullable: true, enum: [a, b]}
              items: {type: array, items: {type: string, nullable: true}}
              lists: {type: array, items: {type: array, items: {x-kubernetes-preserve-unknown-fields: true}}}
              byName: {type: object, additionalProperties: {x-kubernetes-preserve-unknown-fields: true}}
              nested:
                type: object
                properties:
                  any: {x-kubernetes-preserve-unknown-fields: true}
                  anys: {type: array, items: {x-kubernetes-preserve-unknown-fields: true}}
                  byKey: {type: object, additionalProperties: {x-kubernetes-preserve-unknown-fields: true}}
                  bag: {x-kubernetes-preserve-unknown-fields: true, additionalProperties: {type: string}}
                  either: {type: string, x-kubernetes-int-or-string: true, enum: ["A"]}
                  port: {x-kubernetes-int-or-string: true}
                  choice: {x-kubernetes-int-or-string: true, enum: [a, 1]}
                  big: {type: integer, enum: [1000000000000000100]}
                  huge: {type: integer, enum: [1, 18446744073709551615]}
                  count: {type: integer, enum: [1, 2]}
                  odd: {type: integer, enum: [1, a]}
                  ratio: {type: number}
                  mark: {type: string, enum: ["\uFFFD"]}
                  object: {type: object, properties: {plain: {type: integer}}}
                  text: {type: string}
                  nullable: {type: integer, nullable: true}
                  plain: {type: integer}
                  set: {type: string, nullable: true, enum: [a, null]}
`

func loadDepth(t *testing.T) *definition.Handler {
	t.Helper()
	h, err := definition.Load(noSpecDefinition(t, depthCRD, ""))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return h
}

// sourceRule lowers a gadget-source component into the gadget kind with props.
type sourceRule struct{ props map[string]any }

func (sourceRule) ComponentType() string { return "gadget-source" }

func (r sourceRule) LowerComponent(comp *oam.Component, _ oam.LoweringContext) (oam.LoweringResult, error) {
	return oam.LoweringResult{Components: []oam.Component{{Name: comp.Name, Type: "gadget", Properties: r.props}}}, nil
}

// buildDepth builds one component of the gadget kind with props, authored or as a
// lowering rule emits it, and returns the spec of the object as JSON.
func buildDepth(t *testing.T, h *definition.Handler, emitted bool, props map[string]any) (string, error) {
	t.Helper()
	tr := oam.NewTransformer(nil, nil)
	if err := definition.Register(tr, h); err != nil {
		t.Fatal(err)
	}
	component := oam.Component{Name: "web", Type: h.TypeName(), Properties: props}
	if emitted {
		tr.RegisterComponentLowering(sourceRule{props: props})
		component = oam.Component{Name: "web", Type: "gadget-source"}
	}
	app := &oam.Application{
		APIVersion: "launcher.gokure.dev/v1alpha1", Kind: "Application",
		Metadata: oam.Metadata{Name: "shop"},
		Spec:     oam.ApplicationSpec{Components: []oam.Component{component}},
	}
	// The authored check first, as a build runs it.
	app, err := tr.ValidateAuthoredProperties(app)
	if err != nil {
		return "", err
	}
	cluster, err := tr.Transform(app, oam.TransformContext{Namespace: "demo", Policy: &oam.NoopPolicy{}})
	if err != nil {
		return "", err
	}
	generated, err := oam.GenerateApplications(cluster)
	if err != nil {
		return "", err
	}
	if len(generated) != 1 || len(generated[0].Objects) != 1 {
		t.Fatalf("generated %v, want one object", generated)
	}
	data, err := json.Marshal(*generated[0].Objects[0])
	if err != nil {
		t.Fatal(err)
	}
	var object struct {
		Spec json.RawMessage `json:"spec"`
	}
	if err := json.Unmarshal(data, &object); err != nil {
		t.Fatal(err)
	}
	return string(object.Spec), nil
}

// wired is a Go string that writes itself as other text.
type wired string

func (wired) MarshalJSON() ([]byte, error) { return []byte(`"wire"`), nil }

// TestDepth_BuildsAsOnMain holds the schema the build reads of the Gadget, and
// what each input below builds or how it is refused, authored and as a lowering
// rule emits it, to testdata/depth_builds.json. The file was written by the code
// that published the top level only.
func TestDepth_BuildsAsOnMain(t *testing.T) {
	h := loadDepth(t)
	type m = map[string]any
	nested := func(key string, value any) m { return m{"nested": m{key: value}} }
	text := "s"
	cases := map[string]m{
		// Nodes of no type, and the values the CRD takes by converting them.
		"null under no type":                         nested("any", nil),
		"null item under no type":                    nested("anys", []any{nil}),
		"null item of an inner list under no type":   {"lists": []any{[]any{nil}}},
		"null map value under no type":               nested("byKey", m{"k": nil}),
		"null map value of the spec under no type":   {"byName": m{"k": nil}},
		"map values beside no type":                  nested("bag", m{"k": "v"}),
		"int-or-string beside a type, a number":      nested("either", int64(65)),
		"int-or-string beside a type, near":          nested("either", 1.0000000001),
		"int-or-string beside a type, json.Number":   nested("either", json.Number("7")),
		"a byte string written as a member":          nested("mark", "\xff"),
		"a named string that writes itself":          nested("text", wired("raw")),
		"int-or-string, near integer":                nested("port", 1.0000000001),
		"int-or-string, half":                        nested("port", 1.5),
		"int-or-string, float32":                     nested("port", float32(2)),
		"int-or-string, 1e19":                        nested("port", 1e19),
		"int-or-string, MaxInt64 as a float":         nested("port", float64(math.MaxInt64)),
		"int-or-string, 1e300":                       nested("port", 1e300),
		"int-or-string, MaxUint64":                   nested("port", uint64(math.MaxUint64)),
		"int-or-string, json.Number":                 nested("port", json.Number("7")),
		"int-or-string set, a number":                nested("choice", int64(1)),
		"int-or-string set, a string":                nested("choice", "a"),
		"int-or-string set, near":                    nested("choice", 1.0000000001),
		"integer set, a float written as a member":   nested("big", float64(1000000000000000100)),
		"integer set with a member past int64":       nested("huge", int64(1)),
		"integer set, near":                          nested("count", 1.0000000001),
		"integer set, half":                          nested("count", 1.5),
		"integer set with a string member, a number": nested("odd", int64(1)),
		"integer set with a string member, a string": nested("odd", "a"),
		"integer, near":                              nested("plain", 1.0000000001),
		"integer, 1e19":                              nested("plain", 1e19),
		"integer, json.Number":                       nested("plain", json.Number("7")),
		"integer, exact":                             nested("plain", int64(9007199254740993)),
		"number, 1e19":                               nested("ratio", 1e19),
		"number, json.Number":                        nested("ratio", json.Number("7")),

		// Nulls and letter case.
		"required null":                     {"required": nil},
		"required nullable null":            {"requiredNullable": nil},
		"optional null":                     {"optional": nil},
		"optional nullable null":            {"optionalNullable": nil},
		"optional nullable null with a set": {"set": nil},
		"nullable array item":               {"items": []any{"a", nil}},
		"nested null":                       nested("plain", nil),
		"nested nullable null":              nested("nullable", nil),
		"nested null with a set":            nested("set", nil),
		"a key in another letter case":      nested("Plain", 1),
		"a null key in another letter case": nested("Nullable", nil),
		"a field the CRD does not declare":  nested("other", "x"),
		"a value of the wrong type":         nested("plain", "x"),
		"a value outside a set":             {"set": "c"},

		// Go values a lowering rule can hand over.
		"a struct": nested("object", struct {
			Plain int `json:"plain"`
		}{1}),
		"a pointer":        nested("text", &text),
		"a byte slice":     nested("text", []byte("s")),
		"an int-keyed map": nested("byKey", map[int]any{1: "a"}),
	}

	got := map[string]any{"build schema": oam.BuildSchema(h)}
	for name, extra := range cases {
		for _, emitted := range []bool{false, true} {
			props := m{"requiredNullable": "r", "required": "s"}
			for key, value := range extra {
				props[key] = value
			}
			result, err := buildDepth(t, h, emitted, props)
			if err != nil {
				result = "refused: " + err.Error()
			}
			got[fmt.Sprintf("%s, emitted=%v", name, emitted)] = result
		}
	}
	data, err := json.MarshalIndent(got, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	const golden = "testdata/depth_builds.json"
	if os.Getenv("UPDATE_DEFINITION_GOLDEN") != "" {
		if err := os.WriteFile(golden, append(data, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	var want map[string]json.RawMessage
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	if len(want) != len(got) {
		t.Errorf("%d results, %s holds %d", len(got), golden, len(want))
	}
	for name, value := range got {
		if a, b := compactJSON(t, value), compactJSON(t, want[name]); a != b {
			t.Errorf("%s:\n got %s\nwant %s", name, a, b)
		}
	}
}

// compactJSON writes value with sorted keys and no indentation.
func compactJSON(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var decoded any
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}
	data, err = json.Marshal(decoded)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// TestDepth_PublishesOddNodes holds what a form is told of the nodes no shipped
// CRD has: a node of no type takes a null from the second level on, and no
// definition publishes a set.
func TestDepth_PublishesOddNodes(t *testing.T) {
	schema := loadDepth(t).PropertySchema()
	nested := schema["nested"].Properties
	for path, node := range map[string]oam.PropertySchema{
		"nested.any":      nested["any"],
		"nested.anys[]":   *nested["anys"].Items,
		"lists[][]":       *schema["lists"].Items.Items,
		"nested.byKey.*":  *nested["byKey"].AdditionalPropertiesSchema,
		"byName.*":        *schema["byName"].AdditionalPropertiesSchema,
		"items[]":         *schema["items"].Items,
		"nested.nullable": nested["nullable"],
	} {
		if !node.Nullable {
			t.Errorf("%s is not published nullable", path)
		}
	}
	for path, node := range map[string]oam.PropertySchema{"set": schema["set"], "nested.choice": nested["choice"]} {
		if node.Enum != nil {
			t.Errorf("%s publishes the set %v", path, node.Enum)
		}
	}
}
