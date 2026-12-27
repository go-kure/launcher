package oam

import (
	stderrors "errors"
	"testing"
)

// --- go-kure/launcher#603: authored traits a component rule passes on ---------------

// forwardingTraitApp is a document with one component "web" of componentType
// carrying the given traits.
func forwardingTraitApp(componentType string, traits ...Trait) *Application {
	return &Application{
		APIVersion: SupportedAPIVersion,
		Kind:       terminalDocumentKind,
		Metadata:   Metadata{Name: "myapp", Namespace: "test"},
		Spec: ApplicationSpec{Components: []Component{{
			Name:       "web",
			Type:       componentType,
			Properties: map[string]any{"image": "nginx"},
			Traits:     traits,
		}}},
	}
}

// TestTransform_ForwardedTraitReservedValueIsRejected: an authored reserved value in
// a trait a component rule forwards, by pointer or by value, is refused.
func TestTransform_ForwardedTraitReservedValueIsRejected(t *testing.T) {
	rules := map[string]ComponentLoweringRule{
		"pointer": forwardingComponentRule{fromType: "wrapper", toType: "webservice"},
		"copy":    prependingForwardingComponentRule{fromType: "wrapper", toType: "webservice"},
	}
	for name, rule := range rules {
		t.Run(name, func(t *testing.T) {
			tr := reservedTraitTransformer()
			tr.RegisterComponent("webservice", &pipelineComponentHandler{typ: "webservice"})
			tr.RegisterComponentLowering(rule)

			app := forwardingTraitApp("wrapper", Trait{Type: "reserved-trait", Properties: authoredNetworkPolicy()})
			_, err := tr.Transform(app, TransformContext{})
			if !stderrors.Is(err, ErrPlatformReserved) {
				t.Fatalf("expected ErrPlatformReserved for the forwarded authored value, got: %v", err)
			}
		})
	}
}

// writingComponentRule forwards the component's traits. With write set it first
// writes into the component it was handed, so a test can prove that the write
// cannot reach the authored document; it then emits the traits as they were.
type writingComponentRule struct {
	write func(comp *Component)
}

func (writingComponentRule) ComponentType() string { return "writes" }

func (r writingComponentRule) LowerComponent(comp *Component, _ LoweringContext) (LoweringResult, error) {
	name, traits := comp.Name, comp.Traits
	if r.write != nil {
		traits = append([]Trait(nil), comp.Traits...)
		r.write(comp)
	}
	return LoweringResult{Components: []Component{{Name: name, Type: "webservice", Traits: traits}}}, nil
}

// TestLower_ComponentRuleDoesNotWriteThroughToAuthoredDocument: neither the engine
// stamping what a rule forwarded nor a rule writing into what it was handed changes
// the authored document. That includes appending to an empty trait slice that shares
// spare capacity with another component's traits.
func TestLower_ComponentRuleDoesNotWriteThroughToAuthoredDocument(t *testing.T) {
	cases := map[string]struct {
		write func(comp *Component)
		empty bool
	}{
		"pointer forward": {},
		"renames and replaces a trait": {write: func(comp *Component) {
			comp.Name = "rewritten"
			comp.Traits[0] = Trait{Type: "rewritten", Properties: map[string]any{}}
		}},
		"appends to an empty trait slice": {empty: true, write: func(comp *Component) {
			comp.Traits = append(comp.Traits, Trait{Type: "configmap", Properties: map[string]any{"k": "appended"}})
		}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			tr := NewTransformer(nil, nil)
			tr.RegisterComponentLowering(writingComponentRule{write: tc.write})

			backing := []Trait{{Type: "configmap", Properties: map[string]any{"k": "v"}}}
			app := forwardingTraitApp("writes", backing...)
			if tc.empty {
				app.Spec.Components[0].Traits = backing[:0]
			}
			app.Spec.Components = append(app.Spec.Components, Component{Name: "web2", Type: "webservice", Traits: backing})
			if _, err := tr.lower(app, TransformContext{}); err != nil {
				t.Fatalf("lower: %v", err)
			}
			comp := app.Spec.Components[0]
			if comp.Name != "web" {
				t.Errorf("authored component renamed to %q", comp.Name)
			}
			if _, stamped := comp.Origin(); stamped {
				t.Error("the authored component was origin-stamped through the rule's output")
			}
			other := app.Spec.Components[1].Traits[0]
			if other.Type != "configmap" || other.Properties["k"] != "v" || other.sealed || other.forwardedFrom != nil {
				t.Errorf("authored trait changed: %+v", other)
			}
		})
	}
}

// sharedTraitCopyComponentRule copies the component's traits once and attaches that
// one new slice to two components it emits.
type sharedTraitCopyComponentRule struct{}

func (sharedTraitCopyComponentRule) ComponentType() string { return "shared-trait-copy" }

func (sharedTraitCopyComponentRule) LowerComponent(comp *Component, _ LoweringContext) (LoweringResult, error) {
	shared := append([]Trait(nil), comp.Traits...)
	return LoweringResult{Components: []Component{
		{Name: "web", Type: "webservice", Traits: shared},
		{Name: "web2", Type: "webservice", Traits: shared},
	}}, nil
}

// TestLower_SharedForwardedTraitCopyStaysUnsealed: a rule may attach one slice of
// forwarded copies to several components. The forwarding mark must survive until
// the rule's whole output is classified, or every component after the first seals
// the shared trait as the rule's own.
func TestLower_SharedForwardedTraitCopyStaysUnsealed(t *testing.T) {
	tr := NewTransformer(nil, nil)
	tr.RegisterComponentLowering(sharedTraitCopyComponentRule{})

	app := forwardingTraitApp("shared-trait-copy", Trait{Type: "configmap", Properties: map[string]any{"k": "v"}})
	settled, err := tr.lower(app, TransformContext{})
	if err != nil {
		t.Fatalf("lower: %v", err)
	}
	comps := settled[0].Spec.Components
	if len(comps) != 2 {
		t.Fatalf("settled components = %d, want 2", len(comps))
	}
	for _, comp := range comps {
		trait := comp.Traits[0]
		if trait.sealed || trait.forwardedFrom != nil {
			t.Errorf("component %q: shared forwarded trait = %+v, want unsealed with no mark left", comp.Name, trait)
		}
	}
}

// movingTraitsRule moves the component's traits onto a second component "worker",
// leaving the first one without traits. By value it rebuilds them behind one trait
// of its own; by pointer it hands the new component the slice it was handed.
type movingTraitsRule struct{ byValue bool }

func (movingTraitsRule) ComponentType() string { return "moves" }

func (r movingTraitsRule) LowerComponent(comp *Component, _ LoweringContext) (LoweringResult, error) {
	traits := comp.Traits
	if r.byValue {
		traits = append([]Trait{{Type: "topology-spread", Properties: map[string]any{}}}, comp.Traits...)
	}
	return LoweringResult{Components: []Component{
		{Name: comp.Name, Type: "webservice", Properties: map[string]any{"image": "nginx"}},
		{Name: "worker", Type: "webservice", Properties: map[string]any{"image": "busybox"}, Traits: traits},
	}}, nil
}

// TestLower_MovedTraitKeepsSourceComponent: a trait a component rule moves to
// another component, by copy or by pointer, keeps the authored component and slot it
// came from in its origin, not the component it now sits on.
func TestLower_MovedTraitKeepsSourceComponent(t *testing.T) {
	for name, byValue := range map[string]bool{"copy": true, "pointer": false} {
		t.Run(name, func(t *testing.T) {
			var seen Origin
			tr := NewTransformer(nil, nil)
			tr.RegisterComponentLowering(movingTraitsRule{byValue: byValue})
			tr.RegisterTraitLowering(originCaptureTraitRule{typ: "probe-trait", seen: &seen})

			app := forwardingTraitApp("moves",
				Trait{Type: "configmap", Properties: map[string]any{}},
				Trait{Type: "probe-trait", Properties: map[string]any{}})
			if _, err := tr.lower(app, TransformContext{}); err != nil {
				t.Fatalf("lower: %v", err)
			}
			if seen.Component != "web" || seen.ComponentType != "moves" || seen.TraitType != "probe-trait" || seen.Index != 1 {
				t.Errorf("moved trait origin = %s/%s %s index %d, want web/moves probe-trait index 1 (its authored component and slot)", seen.Component, seen.ComponentType, seen.TraitType, seen.Index)
			}
		})
	}
}
