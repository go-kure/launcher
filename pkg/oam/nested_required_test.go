package oam

import (
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"
)

// Nested Required is checked on a trait's properties (go-kure/launcher#765): by
// ValidateAuthoredProperties, and by Transform itself at both trait sites
// (applyTraits and the lowering fixpoint).

// issuerSchema has a required key inside an object, and one inside an array's
// elements.
func issuerSchema() map[string]PropertySchema {
	return map[string]PropertySchema{
		"secretName": {Type: PropertyTypeString, Required: true},
		"issuerRef": {Type: PropertyTypeObject, Properties: map[string]PropertySchema{
			"name": {Type: PropertyTypeString, Required: true},
			"kind": {Type: PropertyTypeString},
		}},
		"sans": {Type: PropertyTypeArray, Items: &PropertySchema{Type: PropertyTypeObject, Properties: map[string]PropertySchema{
			"host": {Type: PropertyTypeString, Required: true},
		}}},
	}
}

// issuerTrait is a TraitHandler declaring issuerSchema; it records what Apply was
// handed.
type issuerTrait struct{ got map[string]any }

func (h *issuerTrait) CanHandle(t string) bool { return t == "issuer" }
func (h *issuerTrait) Apply(trait *Trait, _ *stack.Application, _ *stack.Bundle) error {
	h.got = trait.Properties
	return nil
}
func (h *issuerTrait) PropertySchema() map[string]PropertySchema { return issuerSchema() }

// issuerRule is issuerTrait's lowering-rule counterpart: it claims "issuer-rule" and
// emits an "issuer-done" trait a recordingTraitHandler takes.
type issuerRule struct{ got *map[string]any }

func (issuerRule) TraitType() string { return "issuer-rule" }
func (r issuerRule) LowerTrait(trait *Trait, _ LoweringContext) (LoweringResult, error) {
	*r.got = trait.Properties
	return LoweringResult{Traits: []Trait{{Type: "issuer-done", Properties: map[string]any{}}}}, nil
}
func (issuerRule) PropertySchema() map[string]PropertySchema { return issuerSchema() }

func issuerTransformer(h *issuerTrait, ruleGot *map[string]any) *Transformer {
	tr := NewTransformer(
		map[string]ComponentHandler{"webservice": &pipelineComponentHandler{typ: "webservice"}},
		map[string]TraitHandler{
			"issuer":      h,
			"issuer-done": &recordingTraitHandler{typ: "issuer-done"},
		},
	)
	tr.RegisterTraitLowering(issuerRule{got: ruleGot})
	return tr
}

func issuerApp(traitType string, props map[string]any) *Application {
	return storeApp(Component{Name: "web", Type: "webservice", Traits: []Trait{{Type: traitType, Properties: props}}})
}

const plainRequired = `properties.issuerRef: "name" is required`

func TestValidateAuthoredProperties_NestedRequired(t *testing.T) {
	for name, tc := range map[string]struct {
		props   map[string]any
		wantErr string // "" means accept
	}{
		"nested key absent": {
			props:   map[string]any{"secretName": "tls", "issuerRef": map[string]any{"kind": "Issuer"}},
			wantErr: plainRequired,
		},
		"array element missing a required key": {
			props:   map[string]any{"secretName": "tls", "sans": []any{map[string]any{}}},
			wantErr: `properties.sans[0]: "host" is required`,
		},
		"written in full": {
			props: map[string]any{"secretName": "tls", "issuerRef": map[string]any{"name": "ca"}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			tr := issuerTransformer(&issuerTrait{}, new(map[string]any))
			_, err := tr.ValidateAuthoredProperties(issuerApp("issuer", tc.props))
			switch {
			case tc.wantErr == "" && err != nil:
				t.Fatalf("unexpected error: %v", err)
			case tc.wantErr != "" && (err == nil || !strings.HasSuffix(err.Error(), tc.wantErr)):
				t.Fatalf("error = %v, want it to end with %q", err, tc.wantErr)
			}
		})
	}
}

// TestTransform_NestedRequired: Transform checks nested Required at both trait
// sites, with no authored validation run first.
func TestTransform_NestedRequired(t *testing.T) {
	sites := []struct {
		name, traitType string
	}{
		{name: "dispatch", traitType: "issuer"},
		{name: "lowering", traitType: "issuer-rule"},
	}
	for _, site := range sites {
		t.Run(site.name, func(t *testing.T) {
			t.Run("array element missing a required key, after a null element: refused", func(t *testing.T) {
				tr := issuerTransformer(&issuerTrait{}, new(map[string]any))
				props := map[string]any{"secretName": "tls", "sans": []any{nil, map[string]any{"host": nil}}}
				_, err := tr.Transform(issuerApp(site.traitType, props), TransformContext{})
				want := `properties.sans[1]: "host" is required`
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Fatalf("error = %v, want it to contain %q", err, want)
				}
			})

			t.Run("nested key absent: refused", func(t *testing.T) {
				tr := issuerTransformer(&issuerTrait{}, new(map[string]any))
				partial := map[string]any{"secretName": "tls", "issuerRef": map[string]any{"kind": "Issuer"}}
				_, err := tr.Transform(issuerApp(site.traitType, partial), TransformContext{})
				if err == nil || !strings.Contains(err.Error(), plainRequired) {
					t.Fatalf("error = %v, want %q", err, plainRequired)
				}
				if !strings.Contains(err.Error(), `"web"`) || !strings.Contains(err.Error(), site.traitType) {
					t.Errorf("error %q must name the component and the trait", err)
				}
			})
		})
	}
}
