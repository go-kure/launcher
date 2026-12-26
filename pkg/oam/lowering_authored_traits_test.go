package oam

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"
)

// A component rule that hand-writes a trait is sealed by the engine when its input
// counted as checked, so the trait skips the platform-reserved refusal (D3)
// (go-kure/launcher#1562). A rule that declares EmitsAuthoredTraits writes traits
// that are authored in kind (a model's traits), so they travel unsealed. These
// tests pin the checks such a trait takes, each with an authored control that must
// behave the same, and the sealed case.

// schemaEmitRule declares a property schema, so the engine counts its input as
// checked, and emits one part carrying a trait it wrote itself.
type schemaEmitRule struct {
	typ   string
	trait string
	props map[string]any
}

func (r schemaEmitRule) ComponentType() string { return r.typ }
func (schemaEmitRule) PropertySchema() map[string]PropertySchema {
	return map[string]PropertySchema{}
}

func (r schemaEmitRule) LowerComponent(c *Component, _ LoweringContext) (LoweringResult, error) {
	props := map[string]any{}
	for k, v := range r.props {
		props[k] = v
	}
	part := Component{
		Name:       c.Name,
		Type:       "part",
		Properties: map[string]any{},
		Traits:     []Trait{{Type: r.trait, Properties: props}},
	}
	return LoweringResult{Components: []Component{part}}, nil
}

// authoredEmitRule is the same rule marked as writing authored traits.
type authoredEmitRule struct{ schemaEmitRule }

func (authoredEmitRule) EmitsAuthoredTraits() bool { return true }

// reservingHandler is a trait handler that records the properties its Apply
// received, and declares one platform-reserved property.
type reservingHandler struct {
	typ string
	got *map[string]any
}

func (h reservingHandler) CanHandle(t string) bool { return t == h.typ }
func (reservingHandler) PropertySchema() map[string]PropertySchema {
	return map[string]PropertySchema{
		"class": {Type: PropertyTypeString, PlatformReserved: true},
		"host":  {Type: PropertyTypeString},
	}
}

func (h reservingHandler) Apply(trait *Trait, _ *stack.Application, _ *stack.Bundle) error {
	*h.got = trait.Properties
	return nil
}

// runAuthoredTraitCase transforms one component "web" through rule, or, when
// authoredTrait is set, authors the trait on a plain part component.
func runAuthoredTraitCase(t *testing.T, rule ComponentLoweringRule, authoredTrait *Trait) (map[string]any, error) {
	t.Helper()
	var got map[string]any
	tr := NewTransformer(
		map[string]ComponentHandler{"part": &pipelineComponentHandler{typ: "part"}},
		map[string]TraitHandler{"publish": reservingHandler{typ: "publish", got: &got}},
	)
	comp := Component{Name: "web", Type: "part", Properties: map[string]any{}}
	if rule != nil {
		tr.RegisterComponentLowering(rule)
		comp.Type = rule.ComponentType()
	}
	if authoredTrait != nil {
		comp.Traits = []Trait{*authoredTrait}
	}
	_, _, err := tr.TransformWithPolicy(siblingDoc(comp), TransformContext{})
	return got, err
}

// A value for a platform-reserved property is refused (D3), once.
func TestAuthoredEmit_ReservedPropertyIsRefused(t *testing.T) {
	props := map[string]any{"class": "evil"}
	_, err := runAuthoredTraitCase(t, nil, &Trait{Type: "publish", Properties: props})
	if !errors.Is(err, ErrPlatformReserved) {
		t.Fatalf("authored control: want ErrPlatformReserved, got %v", err)
	}

	rule := authoredEmitRule{schemaEmitRule{typ: "bundle", trait: "publish", props: props}}
	_, err = runAuthoredTraitCase(t, rule, nil)
	if !errors.Is(err, ErrPlatformReserved) {
		t.Fatalf("emitted trait: want ErrPlatformReserved, got %v", err)
	}
	if n := strings.Count(err.Error(), `trait "publish"`); n != 1 {
		t.Errorf("the refusal must name the trait once, named it %d times: %v", n, err)
	}
	if !strings.Contains(err.Error(), `component "web"`) {
		t.Errorf("refusal must name the component, got: %v", err)
	}
}

// A rule without the marker keeps sealing what it writes: the trait the test above
// refuses passes, so the marker is what changes behaviour.
func TestAuthoredEmit_UnmarkedRuleStaysSealed(t *testing.T) {
	rule := schemaEmitRule{typ: "bundle", trait: "publish", props: map[string]any{"class": "kept"}}

	got, err := runAuthoredTraitCase(t, rule, nil)
	if err != nil {
		t.Fatalf("unmarked rule with a reserved value in its own trait: %v", err)
	}
	if want := map[string]any{"class": "kept"}; !reflect.DeepEqual(got, want) {
		t.Errorf("sealed trait got %v, want it untouched %v", got, want)
	}
}

// authoredFnRule is provenance_test.go's emitRule marked as writing authored traits.
type authoredFnRule struct{ emitRule }

func (authoredFnRule) EmitsAuthoredTraits() bool { return true }

// A explicit null for a platform-reserved property is refused for a rule's own trait
// as it is for an authored one: emission validation drops a null, so the check must
// run before it.
func TestAuthoredEmit_ReservedNullIsRefused(t *testing.T) {
	props := map[string]any{"class": nil}
	_, err := runAuthoredTraitCase(t, nil, &Trait{Type: "publish", Properties: props})
	if !errors.Is(err, ErrPlatformReserved) {
		t.Fatalf("authored control: want ErrPlatformReserved, got %v", err)
	}

	rule := authoredEmitRule{schemaEmitRule{typ: "bundle", trait: "publish", props: props}}
	_, err = runAuthoredTraitCase(t, rule, nil)
	if !errors.Is(err, ErrPlatformReserved) {
		t.Fatalf("emitted trait: want ErrPlatformReserved, got %v", err)
	}
}

// requiredHandler declares one required property.
type requiredHandler struct{}

func (requiredHandler) CanHandle(t string) bool { return t == "secure" }
func (requiredHandler) PropertySchema() map[string]PropertySchema {
	return map[string]PropertySchema{"level": {Type: PropertyTypeString, Required: true}}
}

func (requiredHandler) Apply(*Trait, *stack.Application, *stack.Bundle) error { return nil }

// midEmitRule is a marked rule whose part is lowered again by another component rule.
type midEmitRule struct {
	trait string
	props map[string]any
}

func (midEmitRule) ComponentType() string                     { return "bundle" }
func (midEmitRule) PropertySchema() map[string]PropertySchema { return map[string]PropertySchema{} }
func (midEmitRule) EmitsAuthoredTraits() bool                 { return true }
func (r midEmitRule) LowerComponent(c *Component, _ LoweringContext) (LoweringResult, error) {
	mid := Component{Name: c.Name, Type: "mid", Properties: map[string]any{}, Traits: []Trait{{Type: r.trait, Properties: r.props}}}
	return LoweringResult{Components: []Component{mid}}, nil
}

// dropTraitsRule consumes the traits of the component it lowers and returns none.
type dropTraitsRule struct{}

func (dropTraitsRule) ComponentType() string { return "mid" }
func (dropTraitsRule) LowerComponent(c *Component, _ LoweringContext) (LoweringResult, error) {
	return LoweringResult{Components: []Component{{Name: c.Name, Type: "part", Properties: map[string]any{}}}}, nil
}

// budgetHandler declares a required exclusive group of two keys: exactly one of them.
type budgetHandler struct{}

func (budgetHandler) CanHandle(t string) bool { return t == "budget" }
func (budgetHandler) PropertySchema() map[string]PropertySchema {
	return map[string]PropertySchema{"min": {Type: PropertyTypeInteger}, "max": {Type: PropertyTypeInteger}}
}

func (budgetHandler) ExclusiveProperties() []ExclusiveGroup {
	return []ExclusiveGroup{{Keys: []string{"min", "max"}, Required: true}}
}

func (budgetHandler) Apply(*Trait, *stack.Application, *stack.Bundle) error { return nil }

// A rule's own trait is held to a required exclusive group at emission, so also
// when a later component rule drops it: both members are refused and one passes.
// None passes too: Required is not enforced on a trait's top level, and refusing
// that is the handler's.
func TestAuthoredEmit_RequiredExclusiveGroup(t *testing.T) {
	run := func(props map[string]any) error {
		tr := NewTransformer(
			map[string]ComponentHandler{"part": &pipelineComponentHandler{typ: "part"}},
			map[string]TraitHandler{"budget": budgetHandler{}},
		)
		tr.RegisterComponentLowering(midEmitRule{trait: "budget", props: props})
		tr.RegisterComponentLowering(dropTraitsRule{})
		comp := Component{Name: "web", Type: "bundle", Properties: map[string]any{}}
		_, _, err := tr.TransformWithPolicy(siblingDoc(comp), TransformContext{})
		return err
	}

	if err := run(map[string]any{"min": 1, "max": 2}); err == nil || !strings.Contains(err.Error(), "mutually exclusive") {
		t.Fatalf("both members: want them refused together, got %v", err)
	}
	for _, props := range []map[string]any{{"min": 1}, {}} {
		if err := run(props); err != nil {
			t.Fatalf("%v: %v", props, err)
		}
	}
}

// A required key nobody supplies is refused at emission even when a later component
// rule consumes the trait, which leaves applyTraits and the lowering fixpoint nothing
// to check.
func TestAuthoredEmit_RequiredKeyIsCheckedBeforeAnotherRuleConsumesTheTrait(t *testing.T) {
	run := func(props map[string]any) error {
		tr := NewTransformer(
			map[string]ComponentHandler{"part": &pipelineComponentHandler{typ: "part"}},
			map[string]TraitHandler{"secure": requiredHandler{}},
		)
		tr.RegisterComponentLowering(midEmitRule{trait: "secure", props: props})
		tr.RegisterComponentLowering(dropTraitsRule{})
		comp := Component{Name: "web", Type: "bundle", Properties: map[string]any{}}
		_, _, err := tr.TransformWithPolicy(siblingDoc(comp), TransformContext{})
		return err
	}

	if err := run(map[string]any{}); err == nil || !strings.Contains(err.Error(), "level") {
		t.Fatalf("want a refusal naming level, got %v", err)
	}
	if err := run(map[string]any{"level": "restricted"}); err != nil {
		t.Fatalf("the rule writes level: %v", err)
	}
}
