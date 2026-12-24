package model_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/model"
)

// These tests pin `traits[].when` (go-kure/launcher#1759): a trait of a component is emitted only
// when its when is true, with the grammar, the compile checks and the scope of `components[].when`.

// traitWhenDoc is a model document with the given spec.inputs block and parts.
func traitWhenDoc(inputs, parts string) string {
	return strings.Replace(modelHeader, "  components:\n", inputs+"  components:\n", 1) + parts
}

const traitWhenInputs = `  inputs:
    scale:
      type: boolean
    count:
      type: integer
    names:
      type: array
      items: {type: string}
    cfg:
      type: object
      properties:
        name: {type: string}
`

const traitWhenParts = `
    - id: p
      name: p
      type: configmap@v1
      properties: {}
      traits:
        - type: first.acme.example@v1
          when: "${ inputs.scale }"
          properties: {}
        - type: second.acme.example@v1
          properties: {}
`

// expandTraits compiles doc and expands it with the given inputs, returning the Trait Kinds of
// every component it emitted.
func expandTraits(t *testing.T, doc string, inputs map[string]any) [][]string {
	t.Helper()
	m, err := model.Load([]byte(doc))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	c, err := model.Compile(m)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	sc := model.Scope{Inputs: inputs, Self: model.Self{Name: "shop", Application: "shop"}}
	comps, err := c.Expand(expandTransformer(t), sc, nil, nil)
	if err != nil {
		t.Fatalf("Expand: %v", err)
	}
	out := make([][]string, len(comps))
	for i, comp := range comps {
		for _, tr := range comp.Traits {
			out[i] = append(out[i], tr.Type)
		}
	}
	return out
}

// A trait whose when is true is emitted, and one whose when is false is not. The component
// itself is emitted either way, and a trait with no when is always emitted.
func TestTraitWhen_TrueEmitsAndFalseOmits(t *testing.T) {
	doc := traitWhenDoc(traitWhenInputs, traitWhenParts)
	cases := []struct {
		name   string
		inputs map[string]any
		want   []string
	}{
		{"true", map[string]any{"scale": true}, []string{"first.acme.example@v1", "second.acme.example@v1"}},
		{"false", map[string]any{"scale": false}, []string{"second.acme.example@v1"}},
		// A null when is false, as it is for a part (the build reads a null as false).
		{"absent input", map[string]any{}, []string{"second.acme.example@v1"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := expandTraits(t, doc, tc.inputs)
			if len(got) != 1 {
				t.Fatalf("emitted %d components, want 1: %v", len(got), got)
			}
			if !reflect.DeepEqual(got[0], tc.want) {
				t.Fatalf("traits %v, want %v", got[0], tc.want)
			}
		})
	}
}

// The properties of a skipped trait are not evaluated, so a when can guard an expression that
// would fail on its own. This is what a model uses a conditional trait for.
func TestTraitWhen_SkippedTraitPropertiesAreNotEvaluated(t *testing.T) {
	doc := traitWhenDoc(traitWhenInputs, `
    - id: p
      name: p
      type: configmap@v1
      properties: {}
      traits:
        - type: first.acme.example@v1
          when: "${ inputs.scale }"
          properties:
            x: "${ inputs.cfg.name }"
`)
	// Expand fills nothing, so cfg is null here and its property cannot be evaluated.
	if got := expandTraits(t, doc, map[string]any{}); !reflect.DeepEqual(got, [][]string{nil}) {
		t.Fatalf("traits with cfg unset: %v, want none", got)
	}
	m, err := model.Load([]byte(doc))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	c, err := model.Compile(m)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	sc := model.Scope{Inputs: map[string]any{"scale": true, "cfg": map[string]any{"name": "n"}}, Self: model.Self{Name: "shop", Application: "shop"}}
	comps, err := c.Expand(expandTransformer(t), sc, nil, nil)
	if err != nil {
		t.Fatalf("Expand: %v", err)
	}
	if len(comps) != 1 || len(comps[0].Traits) != 1 || comps[0].Traits[0].Properties["x"] != "n" {
		t.Fatalf("traits with cfg set: %+v, want one with x=n", comps)
	}
}

// In a part with forEach the when is evaluated for each instance and does not see the loop
// variable, as the when of a part does not.
func TestTraitWhen_InAForEachPart(t *testing.T) {
	doc := traitWhenDoc(traitWhenInputs, `
    - id: p
      name: "${ item }"
      type: configmap@v1
      forEach: {as: item, in: "${ inputs.names }"}
      properties: {}
      traits:
        - type: first.acme.example@v1
          when: "${ inputs.scale }"
          properties: {}
`)
	inputs := map[string]any{"names": []any{"a", "b"}, "scale": true}
	want := [][]string{{"first.acme.example@v1"}, {"first.acme.example@v1"}}
	if got := expandTraits(t, doc, inputs); !reflect.DeepEqual(got, want) {
		t.Fatalf("scale true: %v, want %v", got, want)
	}
	inputs["scale"] = false
	if got := expandTraits(t, doc, inputs); !reflect.DeepEqual(got, [][]string{nil, nil}) {
		t.Fatalf("scale false: %v, want two components with no trait", got)
	}
}

// Compile refuses a trait when that reads a name the scope does not hold, that gives no bool,
// or that reads the loop variable, and the error names the site.
func TestTraitWhen_CompileRefusals(t *testing.T) {
	cases := []struct {
		name  string
		parts string
		want  []string
	}{
		{
			"undeclared input",
			`
    - id: p
      name: p
      type: configmap@v1
      properties: {}
      traits:
        - type: first.acme.example@v1
          when: "${ inputs.nope }"
          properties: {}
`,
			[]string{"spec.components[0].traits[0].when"},
		},
		{
			"not a bool",
			`
    - id: p
      name: p
      type: configmap@v1
      properties: {}
      traits:
        - type: second.acme.example@v1
          properties: {}
        - type: first.acme.example@v1
          when: "${ inputs.count }"
          properties: {}
`,
			[]string{"spec.components[0].traits[1].when", "must give a bool"},
		},
		{
			"loop variable",
			`
    - id: p
      name: "${ item }"
      type: configmap@v1
      forEach: {as: item, in: "${ inputs.names }"}
      properties: {}
      traits:
        - type: first.acme.example@v1
          when: "${ item == 'a' }"
          properties: {}
`,
			[]string{"spec.components[0].traits[0].when"},
		},
		{
			"two holes",
			`
    - id: p
      name: p
      type: configmap@v1
      properties: {}
      traits:
        - type: first.acme.example@v1
          when: "${ inputs.scale } and ${ inputs.scale }"
          properties: {}
`,
			[]string{"spec.components[0].traits[0].when"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m, err := model.Load([]byte(traitWhenDoc(traitWhenInputs, tc.parts)))
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			_, err = model.Compile(m)
			if err == nil {
				t.Fatal("Compile accepted the model")
			}
			if !errors.Is(err, model.ErrInvalid) {
				t.Errorf("error %q does not wrap ErrInvalid", err)
			}
			for _, w := range tc.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q does not contain %q", err, w)
				}
			}
		})
	}
}

// A trait when reads an earlier part that has a when under the same guard rule as every other
// site: refused unless the part's own when holds it.
func TestTraitWhen_ReadsAConditionalPartOnlyWhereItsWhenHolds(t *testing.T) {
	inputs := "  inputs:\n    db:\n      type: boolean\n"
	unguarded := `
    - id: db
      name: db
      type: configmap@v1
      when: "${ inputs.db == true }"
      properties: {}
    - id: app
      name: app
      type: configmap@v1
      properties: {}
      traits:
        - type: first.acme.example@v1
          when: "${ components.db.name == 'db' }"
          properties: {}
`
	m, err := model.Load([]byte(traitWhenDoc(inputs, unguarded)))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	_, err = model.Compile(m)
	if err == nil {
		t.Fatal("Compile accepted an unguarded read of a part that has a when")
	}
	for _, w := range []string{"spec.components[1].traits[0].when", "components.db is not readable here"} {
		if !strings.Contains(err.Error(), w) {
			t.Errorf("error %q does not contain %q", err, w)
		}
	}

	guarded := strings.Replace(unguarded, "      name: app\n      type: configmap@v1\n", "      name: app\n      type: configmap@v1\n      when: \"${ inputs.db == true }\"\n", 1)
	m, err = model.Load([]byte(traitWhenDoc(inputs, guarded)))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if _, err := model.Compile(m); err != nil {
		t.Fatalf("Compile refused a read the part's own when guards: %v", err)
	}
}

// The registered rule emits the trait only when its when is true, in a real Transform.
func TestTraitWhen_InABuild(t *testing.T) {
	doc := traitWhenDoc("  inputs:\n    expose:\n      type: boolean\n", `
    - id: app
      name: app
      type: `+webType+`
      properties:
        image: registry.example/app:1
        port: 8080
      traits:
        - type: expose.launcher.gokure.dev@v1
          when: "${ inputs.expose == true }"
          properties:
            scope: internal
            hostnames: [app.example]
`)
	tr, _ := registered(t, doc)
	// With the input unset the trait is not emitted, so no capability is asked for.
	res, err := transformModelApp(t, tr, orders(), nil)
	if err != nil {
		t.Fatalf("expose unset: %v", err)
	}
	if len(res.ConsumedCapabilities) != 0 {
		t.Errorf("expose unset consumed %v, want none", res.ConsumedCapabilities)
	}
	// With it set the trait is emitted and needs its capability.
	on := []oam.Component{{Name: "orders", Type: webappType, Properties: map[string]any{"expose": true}}}
	if _, err := transformModelApp(t, tr, on, nil); !errors.Is(err, oam.ErrMissingCapability) {
		t.Fatalf("expose set without a binding: want ErrMissingCapability, got %v", err)
	}
	res, err = transformModelApp(t, tr, on, exposeCapabilities())
	if err != nil {
		t.Fatalf("expose set with a binding: %v", err)
	}
	if want := []string{"expose.internal"}; !reflect.DeepEqual(res.ConsumedCapabilities, want) {
		t.Errorf("expose set consumed %v, want %v", res.ConsumedCapabilities, want)
	}
}
