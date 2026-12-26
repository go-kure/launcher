package oam

import (
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"
)

// nullableTraitHandler is a trait handler with the schema a test gives it.
type nullableTraitHandler struct{ schema map[string]PropertySchema }

func (nullableTraitHandler) CanHandle(t string) bool { return t == "mark" }
func (nullableTraitHandler) Apply(*Trait, *stack.Application, *stack.Bundle) error {
	return nil
}
func (h nullableTraitHandler) PropertySchema() map[string]PropertySchema { return h.schema }

// nullableTraitRule is the same schema on a lowering rule.
type nullableTraitRule struct{ schema map[string]PropertySchema }

func (nullableTraitRule) TraitType() string                           { return "mark" }
func (r nullableTraitRule) PropertySchema() map[string]PropertySchema { return r.schema }
func (nullableTraitRule) LowerTrait(*Trait, LoweringContext) (LoweringResult, error) {
	return LoweringResult{Components: []Component{{Name: "extra", Type: "claim", Properties: map[string]any{"who": "extra"}}}}, nil
}

// Nullable is for a component's schema and for nodes below the top level: a trait
// that declares it on a top-level property is refused (go-kure/launcher#2069).
func TestTraitSchema_NullableTopLevelPropertyRefused(t *testing.T) {
	top := map[string]PropertySchema{"mode": {Type: PropertyTypeString, Nullable: true}}
	nested := map[string]PropertySchema{"opts": {Type: PropertyTypeObject, Properties: map[string]PropertySchema{
		"mode": {Type: PropertyTypeString, Nullable: true},
	}}}
	claim := map[string]ComponentHandler{"claim": claimFillerHandler{map[string]claimSeen{}}}
	for _, tc := range []struct {
		name    string
		tr      *Transformer
		refused bool
	}{
		{"handler", NewTransformer(claim, map[string]TraitHandler{"mark": nullableTraitHandler{top}}), true},
		{"rule", NewTransformer(claim, map[string]TraitHandler{}), true},
		{"handler, nested", NewTransformer(claim, map[string]TraitHandler{"mark": nullableTraitHandler{nested}}), false},
	} {
		if tc.name == "rule" {
			tc.tr.RegisterTraitLowering(nullableTraitRule{top})
		}
		w := makeComponent("w", "claim")
		w.Properties = map[string]any{"who": "w"}
		w.Traits = []Trait{{Type: "mark", Properties: map[string]any{}}}
		app := makeApp("myapp", w)
		app.APIVersion, app.Kind = SupportedAPIVersion, terminalDocumentKind
		_, _, err := tc.tr.TransformWithPolicy(app, TransformContext{})
		switch {
		case !tc.refused && err != nil:
			t.Errorf("%s: %v", tc.name, err)
		case tc.refused && (err == nil || !strings.Contains(err.Error(), "properties.mode: schema declares nullable")):
			t.Errorf("%s: got %v, want the schema error at properties.mode", tc.name, err)
		}
	}
}
