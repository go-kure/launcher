package oam

import (
	"reflect"
	"slices"
	"testing"

	"github.com/go-kure/kure/pkg/stack"
)

// --- PolicyResult.PlatformNeeds (go-kure/launcher#1611) ---

// needyComponentHandler is a component handler that declares platform needs.
type needyComponentHandler struct {
	typ   string
	needs []PlatformNeed
}

func (h *needyComponentHandler) CanHandle(t string) bool { return t == h.typ }
func (h *needyComponentHandler) ToApplicationConfig(_ *Component, _ string) (stack.ApplicationConfig, error) {
	return &stubAppConfig{}, nil
}
func (h *needyComponentHandler) ContractMetadata() ContractMetadata {
	return ContractMetadata{Family: h.typ, Version: "v1alpha1", PlatformNeeds: h.needs}
}

// conditionalNeedHandler declares a static need and, through ComponentPlatformNeeds,
// a need that depends on the component's properties.
type conditionalNeedHandler struct {
	needyComponentHandler
}

func (h *conditionalNeedHandler) PlatformNeedsFor(c *Component) []PlatformNeed {
	if c.Properties["wants"] == "extra" {
		return []PlatformNeed{{Capability: "static.example.io"}, {Capability: "extra.example.io"}}
	}
	return []PlatformNeed{{Capability: "static.example.io"}}
}

// needyRule lowers its Kind into the Component Kind "emitted-b" and declares a
// need of its own, which the report must not carry: it reports what is emitted.
type needyRule struct{}

func (needyRule) ComponentType() string { return "rule-a" }
func (needyRule) LowerComponent(comp *Component, _ LoweringContext) (LoweringResult, error) {
	return LoweringResult{Components: []Component{{Name: comp.Name, Type: "emitted-b"}}}, nil
}
func (needyRule) ContractMetadata() ContractMetadata {
	return ContractMetadata{Family: "rule-a", Version: "v1alpha1", PlatformNeeds: []PlatformNeed{{Capability: "rule.example.io"}}}
}

func platformNeedsOf(t *testing.T, tr *Transformer, app *Application) []string {
	t.Helper()
	app.APIVersion = SupportedAPIVersion
	_, result, err := tr.TransformWithPolicy(app, TransformContext{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	return result.PlatformNeeds
}

// TestPlatformNeeds_ReportedForEmittedComponent: the need a component's handler
// declares is in the result.
func TestPlatformNeeds_ReportedForEmittedComponent(t *testing.T) {
	tr := NewTransformer(map[string]ComponentHandler{
		"needy": &needyComponentHandler{typ: "needy", needs: []PlatformNeed{{Capability: "x.example.io"}}},
	}, nil)
	got := platformNeedsOf(t, tr, singleComponentApp(terminalDocumentKind, "needy", nil))
	if want := []string{"x.example.io"}; !slices.Equal(got, want) {
		t.Errorf("PlatformNeeds = %v, want %v", got, want)
	}
}

// TestPlatformNeeds_ReportedThroughALoweringRule: a rule's own declaration is not
// reported, the declaration of the component it emitted is.
func TestPlatformNeeds_ReportedThroughALoweringRule(t *testing.T) {
	tr := NewTransformer(map[string]ComponentHandler{
		"emitted-b": &needyComponentHandler{typ: "emitted-b", needs: []PlatformNeed{{Capability: "b.example.io"}}},
	}, nil)
	tr.RegisterComponentLowering(needyRule{})
	got := platformNeedsOf(t, tr, singleComponentApp(terminalDocumentKind, "rule-a", nil))
	if want := []string{"b.example.io"}; !slices.Equal(got, want) {
		t.Errorf("PlatformNeeds = %v, want %v (the rule's own need rule.example.io must not appear)", got, want)
	}
	if contracts := tr.HandlerContracts().Components["rule-a"].PlatformNeeds; len(contracts) != 1 || contracts[0].Capability != "rule.example.io" {
		t.Errorf("HandlerContracts() publishes %+v for the rule, want its own declaration", contracts)
	}
}

// TestPlatformNeeds_AHandlerMayAnswerPerComponent: a handler that implements
// ComponentPlatformNeeds is asked for each component and its answer replaces the
// static list: one component of the type reports the extra need, another does not,
// and the static list the handler publishes stays what HandlerContracts shows.
func TestPlatformNeeds_AHandlerMayAnswerPerComponent(t *testing.T) {
	h := &conditionalNeedHandler{needyComponentHandler{typ: "cond", needs: []PlatformNeed{{Capability: "published.example.io"}}}}
	tr := NewTransformer(map[string]ComponentHandler{"cond": h}, nil)

	plain := singleComponentApp(terminalDocumentKind, "cond", nil)
	if got, want := platformNeedsOf(t, tr, plain), []string{"static.example.io"}; !slices.Equal(got, want) {
		t.Errorf("without the property: PlatformNeeds = %v, want %v (the published list is not read)", got, want)
	}

	extra := singleComponentApp(terminalDocumentKind, "cond", map[string]any{"wants": "extra"})
	if got, want := platformNeedsOf(t, tr, extra), []string{"extra.example.io", "static.example.io"}; !slices.Equal(got, want) {
		t.Errorf("with the property: PlatformNeeds = %v, want %v", got, want)
	}

	if got := tr.HandlerContracts().Components["cond"].PlatformNeeds; len(got) != 1 || got[0].Capability != "published.example.io" {
		t.Errorf("HandlerContracts() PlatformNeeds = %+v, want the published declaration unchanged", got)
	}
}

// TestHandlerContracts_PlatformNeeds: HandlerContracts publishes a handler's
// declared PlatformNeeds unchanged, When included, and a handler that declares
// none as nil.
func TestHandlerContracts_PlatformNeeds(t *testing.T) {
	declared := []PlatformNeed{{Capability: "x.example.io"}, {Capability: "y.example.io", When: "backup set"}}
	tr := NewTransformer(map[string]ComponentHandler{
		"needy": &needyComponentHandler{typ: "needy", needs: declared},
		"bare":  &needyComponentHandler{typ: "bare"},
	}, nil)
	set := tr.HandlerContracts().Components
	if !reflect.DeepEqual(set["needy"].PlatformNeeds, declared) {
		t.Errorf("needy PlatformNeeds = %+v, want %+v", set["needy"].PlatformNeeds, declared)
	}
	if got := set["bare"].PlatformNeeds; got != nil {
		t.Errorf("bare PlatformNeeds = %#v, want nil", got)
	}
}

// TestCanFill_NeedWithNoKinds: a need that states no kinds, as another
// program's type may declare, is met only by an `apis` entry that is its
// capability.
func TestCanFill_NeedWithNoKinds(t *testing.T) {
	tr := NewTransformer(nil, nil)
	tr.RegisterTrait("needy", &needyTraitHandler{
		stubTraitHandler: stubTraitHandler{typ: "needy"},
		needs:            []PlatformNeed{{Capability: "x.example.io"}},
	})
	missing := []FillGap{{Capability: "x.example.io"}}
	for name, tc := range map[string]struct {
		apis []string
		want []FillGap
	}{
		"the group":         {[]string{"x.example.io"}, nil},
		"one version of it": {[]string{"x.example.io/v1"}, missing},
		"nothing":           {nil, missing},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := tr.CanFill("needy", ClusterProfileSpec{APIs: tc.apis})
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("CanFill = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// TestCanFill_KindsWithoutCapability: the kinds a need states are asked for even
// where it names no capability, and a need that states nothing asks for nothing.
func TestCanFill_KindsWithoutCapability(t *testing.T) {
	const widget = "x.example.io/v1/Widget"
	tr := NewTransformer(nil, nil)
	tr.RegisterTrait("needy", &needyTraitHandler{
		stubTraitHandler: stubTraitHandler{typ: "needy"},
		needs:            []PlatformNeed{{Kinds: []string{widget}}, {}},
	})
	for name, tc := range map[string]struct {
		apis []string
		want []FillGap
	}{
		"nothing served":  {nil, []FillGap{{Kinds: []string{widget}}}},
		"the kind served": {[]string{widget}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := tr.CanFill("needy", ClusterProfileSpec{APIs: tc.apis})
			if err != nil || !reflect.DeepEqual(got, tc.want) {
				t.Errorf("CanFill = %+v, %v, want %+v", got, err, tc.want)
			}
		})
	}
}

// TestPlatformNeeds_SortedDedupedAndNilWhenNone: two components declaring the same
// need give one entry, several come sorted, and no declaration gives nil, not an
// empty list.
func TestPlatformNeeds_SortedDedupedAndNilWhenNone(t *testing.T) {
	tr := NewTransformer(map[string]ComponentHandler{
		"b":     &needyComponentHandler{typ: "b", needs: []PlatformNeed{{Capability: "z.example.io"}, {Capability: "a.example.io", When: "sometimes"}}},
		"c":     &needyComponentHandler{typ: "c", needs: []PlatformNeed{{Capability: "z.example.io"}}},
		"plain": &pipelineComponentHandler{typ: "plain"},
		"empty": &needyComponentHandler{typ: "empty"},
	}, nil)

	app := makeApp("myapp", makeComponent("one", "b"), makeComponent("two", "c"), makeComponent("three", "plain"))
	if got, want := platformNeedsOf(t, tr, app), []string{"a.example.io", "z.example.io"}; !slices.Equal(got, want) {
		t.Errorf("PlatformNeeds = %v, want %v", got, want)
	}

	none := makeApp("myapp", makeComponent("one", "plain"), makeComponent("two", "empty"))
	if got := platformNeedsOf(t, tr, none); got != nil {
		t.Errorf("PlatformNeeds = %#v, want nil when nothing declares a need", got)
	}
}

// TestPlatformNeeds_NotEnforced: a declared need with an empty ClusterProfile
// builds, and the output is the one an application with no declaration gets.
func TestPlatformNeeds_NotEnforced(t *testing.T) {
	needy := NewTransformer(map[string]ComponentHandler{
		"x": &needyComponentHandler{typ: "x", needs: []PlatformNeed{{Capability: "x.example.io"}}},
	}, nil)
	plain := NewTransformer(map[string]ComponentHandler{
		"x": &pipelineComponentHandler{typ: "x"},
	}, nil)
	ctx := TransformContext{Capabilities: map[string]CapabilityBinding{}}

	withNeed, _, err := needy.TransformWithPolicy(singleComponentApp(terminalDocumentKind, "x", nil), ctx)
	if err != nil {
		t.Fatalf("a declared need must not fail the build: %v", err)
	}
	without, _, err := plain.TransformWithPolicy(singleComponentApp(terminalDocumentKind, "x", nil), ctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !reflect.DeepEqual(withNeed, without) {
		t.Errorf("a declared need changed the output: %+v vs %+v", withNeed, without)
	}
}

// --- the traits of a component (go-kure/launcher#2036) ---

// needyTraitHandler is a trait handler that declares platform needs.
type needyTraitHandler struct {
	stubTraitHandler
	needs []PlatformNeed
}

func (h *needyTraitHandler) ContractMetadata() ContractMetadata {
	return ContractMetadata{Family: h.typ, Version: "v1alpha1", PlatformNeeds: h.needs}
}

// needyTraitRule lowers the trait "rule-t" into the trait "emitted-t" and declares
// a need of its own, which the report must not carry: it reports what is emitted.
type needyTraitRule struct{}

func (needyTraitRule) TraitType() string { return "rule-t" }
func (needyTraitRule) LowerTrait(_ *Trait, _ LoweringContext) (LoweringResult, error) {
	return LoweringResult{Traits: []Trait{{Type: "emitted-t"}}}, nil
}
func (needyTraitRule) ContractMetadata() ContractMetadata {
	return ContractMetadata{Family: "rule-t", Version: "v1alpha1", PlatformNeeds: []PlatformNeed{{Capability: "rule.example.io"}}}
}

// traitNeedsTransformer has a plain Component Kind "plain", a Component Kind
// "needy" declaring component.example.io and shared.example.io, and the traits
// "t-needy" (trait.example.io and shared.example.io) and "t-plain" (none).
func traitNeedsTransformer() *Transformer {
	tr := NewTransformer(map[string]ComponentHandler{
		"plain": &pipelineComponentHandler{typ: "plain"},
		"needy": &needyComponentHandler{typ: "needy", needs: []PlatformNeed{{Capability: "component.example.io"}, {Capability: "shared.example.io"}}},
	}, nil)
	tr.RegisterTrait("t-needy", &needyTraitHandler{stubTraitHandler{typ: "t-needy"}, []PlatformNeed{{Capability: "trait.example.io"}, {Capability: "shared.example.io"}}})
	tr.RegisterTrait("t-plain", &stubTraitHandler{typ: "t-plain"})
	tr.RegisterTrait("emitted-t", &needyTraitHandler{stubTraitHandler{typ: "emitted-t"}, []PlatformNeed{{Capability: "emitted.example.io"}}})
	tr.RegisterTraitLowering(needyTraitRule{})
	return tr
}

// componentWithTraits is a one-component application of type typ carrying traits.
func componentWithTraits(typ string, traits ...string) *Application {
	app := singleComponentApp(terminalDocumentKind, typ, nil)
	for _, trait := range traits {
		app.Spec.Components[0].Traits = append(app.Spec.Components[0].Traits, Trait{Type: trait})
	}
	return app
}

// TestPlatformNeeds_ReportedForATrait: the need a trait's handler declares is in the
// result, whether its component declares one or not, and a trait that declares none
// adds none.
func TestPlatformNeeds_ReportedForATrait(t *testing.T) {
	tr := traitNeedsTransformer()
	for _, tc := range []struct {
		name string
		app  *Application
		want []string
	}{
		{"a trait on a plain component", componentWithTraits("plain", "t-needy"), []string{"shared.example.io", "trait.example.io"}},
		{"a trait that declares none", componentWithTraits("plain", "t-plain"), nil},
		{"a trait and a plain trait", componentWithTraits("plain", "t-plain", "t-needy"), []string{"shared.example.io", "trait.example.io"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := platformNeedsOf(t, tr, tc.app); !slices.Equal(got, tc.want) {
				t.Errorf("PlatformNeeds = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestPlatformNeeds_ATraitAndItsComponentDeclareOnce: a capability the component and
// its trait both declare is one entry, and the union is sorted.
func TestPlatformNeeds_ATraitAndItsComponentDeclareOnce(t *testing.T) {
	got := platformNeedsOf(t, traitNeedsTransformer(), componentWithTraits("needy", "t-needy"))
	if want := []string{"component.example.io", "shared.example.io", "trait.example.io"}; !slices.Equal(got, want) {
		t.Errorf("PlatformNeeds = %v, want %v", got, want)
	}
}

// componentTypeNeedHandler answers a need that names the component type of the
// trait it is given.
type componentTypeNeedHandler struct{ stubTraitHandler }

func (h *componentTypeNeedHandler) PlatformNeedsForTrait(trait Trait) []PlatformNeed {
	return []PlatformNeed{{Capability: trait.ComponentType() + ".example.io"}}
}

// TestPlatformNeeds_ATraitAnswersForWhatApplyReceives: the trait a handler is
// asked about carries what Apply's does, its component type included.
func TestPlatformNeeds_ATraitAnswersForWhatApplyReceives(t *testing.T) {
	tr := traitNeedsTransformer()
	tr.RegisterTrait("t-typed", &componentTypeNeedHandler{stubTraitHandler{typ: "t-typed"}})
	got := platformNeedsOf(t, tr, componentWithTraits("plain", "t-typed"))
	if want := []string{"plain.example.io"}; !slices.Equal(got, want) {
		t.Errorf("PlatformNeeds = %v, want %v", got, want)
	}
}

// TestPlatformNeeds_ReportedThroughATraitLoweringRule: the need of the trait a rule
// lowered into is reported and the rule's own declaration is not (the synthetic
// rule declares a need of its own, apart from its target's, so the two cannot be
// confused).
func TestPlatformNeeds_ReportedThroughATraitLoweringRule(t *testing.T) {
	tr := traitNeedsTransformer()
	got := platformNeedsOf(t, tr, componentWithTraits("plain", "rule-t"))
	if want := []string{"emitted.example.io"}; !slices.Equal(got, want) {
		t.Errorf("PlatformNeeds = %v, want %v (the rule's own need rule.example.io must not appear)", got, want)
	}
	if published := tr.HandlerContracts().Traits["rule-t"].PlatformNeeds; len(published) != 1 || published[0].Capability != "rule.example.io" {
		t.Errorf("HandlerContracts() publishes %+v for the rule, want its own declaration", published)
	}
}
