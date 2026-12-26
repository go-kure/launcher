package definition_test

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/definition"
)

// The tests in this file hold what a definition answers where a null, an exact
// number or a key's letter case decides (go-kure/launcher#2069). The CRD is a
// made-up Gadget with a required and an optional field of each nullability.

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
                  ratio: {type: number, enum: [1]}
                  huge: {type: integer, enum: [9223372036854775808]}
                  code: {type: integer, enum: ["A"]}
                  either: {type: string, x-kubernetes-int-or-string: true, enum: ["A"]}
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

// A node the CRD leaves without a type, and a set the CRD compares by conversion,
// build what they built before the depth was published.
func TestDepth_OpenNodes(t *testing.T) {
	h := loadDepth(t)
	type m = map[string]any
	const base = `"required":"s","requiredNullable":"r"`
	for _, c := range []struct {
		name  string
		props m
		want  string
	}{
		{"null under no type", m{"nested": m{"any": nil}}, `{"nested":{"any":null},` + base + `}`},
		{"null item under no type", m{"nested": m{"anys": []any{nil}}}, `{"nested":{"anys":[null]},` + base + `}`},
		{"null item of an inner list under no type", m{"lists": []any{[]any{nil}}}, `{"lists":[[null]],` + base + `}`},
		{"null map value under no type", m{"nested": m{"byKey": m{"k": nil}}}, `{"nested":{"byKey":{"k":null}},` + base + `}`},
		{"null map value of the spec under no type", m{"byName": m{"k": nil}}, `{"byName":{"k":null},` + base + `}`},
		{"map values beside no type", m{"nested": m{"bag": m{"k": "v"}}}, `{"nested":{"bag":{"k":"v"}},` + base + `}`},
		{"a fraction under a number set", m{"nested": m{"ratio": 1.5}}, `{"nested":{"ratio":1.5},` + base + `}`},
		{"an integer that rounds to a member past int64", m{"nested": m{"huge": int64(math.MaxInt64)}},
			`{"nested":{"huge":9223372036854775807},` + base + `}`},
		{"a number the CRD reads as a member of another type", m{"nested": m{"code": int64(65)}},
			`{"nested":{"code":65},` + base + `}`},
		{"a number on a node that is int-or-string beside its type", m{"nested": m{"either": int64(65)}},
			`{"nested":{"either":65},` + base + `}`},
	} {
		for _, emitted := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/emitted=%v", c.name, emitted), func(t *testing.T) {
				props := m{"requiredNullable": "r", "required": "s"}
				for key, value := range c.props {
					props[key] = value
				}
				got, err := buildDepth(t, h, emitted, props)
				if err != nil {
					t.Fatalf("refused: %v", err)
				}
				if got != c.want {
					t.Errorf("spec = %s, want %s", got, c.want)
				}
			})
		}
	}
}

// A lowering rule hands a definition kind decoded values: a Go value below the
// top level of the spec is refused, as one at the top level is.
func TestDepth_EmittedGoValues(t *testing.T) {
	h := loadDepth(t)
	type m = map[string]any
	text := "s"
	for _, c := range []struct {
		name  string
		value m
		path  string
	}{
		{"a struct", m{"object": struct {
			Plain int `json:"plain"`
		}{1}}, "properties.nested.object"},
		{"a pointer", m{"text": &text}, "properties.nested.text"},
		{"a byte slice", m{"text": []byte("s")}, "properties.nested.text"},
		{"an int-keyed map", m{"byKey": map[int]any{1: "a"}}, "properties.nested.byKey"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := buildDepth(t, h, true, m{"requiredNullable": "r", "required": "s", "nested": c.value})
			if err == nil {
				t.Fatalf("built %s", got)
			}
			if !strings.Contains(err.Error(), c.path) {
				t.Errorf("error %q does not name %q", err, c.path)
			}
		})
	}
}

func TestDepth_Nulls(t *testing.T) {
	h := loadDepth(t)
	type m = map[string]any
	with := func(extra m) m {
		props := m{"requiredNullable": "r", "required": "s"}
		for key, value := range extra {
			props[key] = value
		}
		return props
	}
	const base = `"required":"s","requiredNullable":"r"`
	cases := []struct {
		name  string
		props m
		// authored and emitted are the spec built, or a text the refusal holds.
		authored, emitted string
	}{
		{"required null", with(m{"required": nil}), `"required" is required`, `"required" is required`},
		// An authored null under a nullable key is the object's; an emitted one is
		// a key the rule did not fill.
		{"optional nullable null", with(m{"optionalNullable": nil}), `{"optionalNullable":null,` + base + `}`, `{` + base + `}`},
		{"optional null", with(m{"optional": nil}), `optional`, `{` + base + `}`},
		{"optional nullable null with a set", with(m{"set": nil}), `set`, `{` + base + `}`},
		{"nested nullable null", with(m{"nested": m{"nullable": nil}}), `{"nested":{"nullable":null},` + base + `}`, `{"nested":{"nullable":null},` + base + `}`},
		{"nested null with a set", with(m{"nested": m{"set": nil}}), `set`, `set`},
		{"a number stays exact", with(m{"nested": m{"plain": int64(9007199254740993)}}),
			`{"nested":{"plain":9007199254740993},` + base + `}`, `{"nested":{"plain":9007199254740993},` + base + `}`},
		{"a key in another letter case", with(m{"nested": m{"Plain": 1}}), `Plain`, `Plain`},
		// What the published depth newly accepts.
		{"required nullable null", with(m{"requiredNullable": nil}),
			`{"required":"s","requiredNullable":null}`, `{"required":"s","requiredNullable":null}`},
		{"nullable array element", with(m{"items": []any{"a", nil}}), `{"items":["a",null],` + base + `}`, `{"items":["a",null],` + base + `}`},
		{"nested null", with(m{"nested": m{"plain": nil}}), `{"nested":{},` + base + `}`, `{"nested":{},` + base + `}`},
	}
	for _, c := range cases {
		for _, route := range []struct {
			name    string
			emitted bool
			want    string
		}{{"authored", false, c.authored}, {"emitted", true, c.emitted}} {
			t.Run(c.name+"/"+route.name, func(t *testing.T) {
				got, err := buildDepth(t, h, route.emitted, c.props)
				switch built := strings.HasPrefix(route.want, "{"); {
				case built && err != nil:
					t.Errorf("refused: %v", err)
				case built && got != route.want:
					t.Errorf("spec = %s, want %s", got, route.want)
				case !built && err == nil:
					t.Errorf("built %s, want a refusal holding %q", got, route.want)
				case !built && !strings.Contains(err.Error(), route.want):
					t.Errorf("error %q does not hold %q", err, route.want)
				}
			})
		}
	}
}
