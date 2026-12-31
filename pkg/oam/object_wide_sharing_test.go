package oam

import "testing"

// twoPartsRule lowers one component to two of different names and forwards the
// component's traits to the first, or to both.
type twoPartsRule struct{ both bool }

func (twoPartsRule) ComponentType() string { return "two-parts" }

func (r twoPartsRule) LowerComponent(comp *Component, _ LoweringContext) (LoweringResult, error) {
	part := func(suffix string, traits []Trait) Component {
		return Component{Name: comp.Name + suffix, Type: "webservice", Properties: map[string]any{"image": "nginx"}, Traits: traits}
	}
	second := []Trait(nil)
	if r.both {
		second = comp.Traits
	}
	return LoweringResult{Components: []Component{part("-a", comp.Traits), part("-b", second)}}, nil
}

// An object-wide trait that a consumer's rule lowers into another one is shared
// once: what a rule makes of an object-wide trait is not shared again.
func TestLower_ObjectWideTraitLoweredAgainIsNotSharedTwice(t *testing.T) {
	for name, tc := range map[string]struct {
		both    bool
		written string
	}{
		"asked for on one part": {written: "asks"},
		"written on every part": {both: true, written: "prune-protection"},
	} {
		t.Run(name, func(t *testing.T) {
			tr := NewTransformer(nil, nil)
			tr.RegisterComponentLowering(twoPartsRule{both: tc.both})
			emit := func(typ string) func(*Trait) []Trait {
				return func(*Trait) []Trait { return []Trait{{Type: typ, Properties: map[string]any{}}} }
			}
			tr.RegisterTraitLowering(fnTraitRule{typ: "asks", fn: emit("prune-protection")})
			tr.RegisterTraitLowering(fnTraitRule{typ: "prune-protection", fn: emit("metadata")})

			app := makeApp("myapp", Component{Name: "app", Type: "two-parts", Traits: []Trait{{Type: tc.written}}})
			app.APIVersion = SupportedAPIVersion
			app.Kind = terminalDocumentKind

			settled, err := tr.lower(app, TransformContext{})
			if err != nil {
				t.Fatalf("lower: %v", err)
			}
			for _, comp := range settled.Spec.Components {
				if len(comp.Traits) != 1 || comp.Traits[0].Type != "metadata" {
					t.Errorf("%s traits = %+v, want one metadata", comp.Name, comp.Traits)
				}
			}
		})
	}
}
