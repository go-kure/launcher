package oam

import (
	"strings"
	"testing"
)

// go-kure/launcher#2009: an Origin records which kind of element it names, so an
// unnamed policy and a trait with no type are never read as the document or as their
// component. Parse refuses both, so only a programmatic Application reaches them.

// An unnamed policy at index 0 holds every field a document origin holds, so only
// Position tells the two apart.
func TestLoweringError_UnnamedPolicyNamesAPolicy(t *testing.T) {
	tr := NewTransformer(nil, nil)
	tr.RegisterPolicyLowering(originProbePolicyRule{typ: "probe-policy", empty: true})
	app := originProbeApp("Application", "webservice", "", "probe-policy")
	app.Spec.Policies[0].Name = ""

	le, err := lowerForOrigin(t, tr, app)

	want := Origin{Document: "myapp", DocumentKind: "Application", Namespace: "test", Position: PositionPolicy}
	if le.Origin != want {
		t.Errorf("Origin\n got: %+v\nwant: %+v", le.Origin, want)
	}
	const once = `policy at index 0 in document "myapp" (kind "Application")`
	if n := strings.Count(err.Error(), once); n != 1 {
		t.Errorf("the origin %q appears %d times, want once in: %s", once, n, err.Error())
	}
	if strings.HasPrefix(err.Error(), `lowering document "myapp" in document`) {
		t.Errorf("the unnamed policy reads as the document: %s", err.Error())
	}
}

// A trait with no type sits on a component and holds the fields its component's origin
// holds, so only Position tells the two apart.
func TestLoweringError_TypelessTraitNamesATrait(t *testing.T) {
	tr := NewTransformer(nil, nil)
	tr.RegisterComponentLowering(originProbeComponentRule{typ: "unused", empty: true})
	app := originProbeApp("Application", "webservice", "", "")
	app.Spec.Components[0].Traits = []Trait{{Type: "", Properties: map[string]any{}}}

	le, err := lowerForOrigin(t, tr, app)

	want := Origin{Document: "myapp", DocumentKind: "Application", Namespace: "test", Component: "web", ComponentType: "webservice", Position: PositionTrait}
	if le.Origin != want {
		t.Errorf("Origin\n got: %+v\nwant: %+v", le.Origin, want)
	}
	const once = `trait at index 0 on component "web" in document "myapp" (kind "Application")`
	if n := strings.Count(err.Error(), once); n != 1 {
		t.Errorf("the origin %q appears %d times, want once in: %s", once, n, err.Error())
	}
}

func TestOrigin_StringByPosition(t *testing.T) {
	doc := Origin{Document: "app", DocumentKind: "Application"}
	const tail = ` in document "app" (kind "Application")`
	cases := []struct {
		name   string
		origin Origin
		want   string
	}{
		{"document", doc, `document "app"` + tail},
		{"component", Origin{Document: "app", DocumentKind: "Application", Component: "web", ComponentType: "webservice", Position: PositionComponent}, `component "web" (type "webservice")` + tail},
		{"unnamed component", Origin{Document: "app", DocumentKind: "Application", ComponentType: "webservice", Index: 2, Position: PositionComponent}, `component at index 2 (type "webservice")` + tail},
		{"typed trait", Origin{Document: "app", DocumentKind: "Application", Component: "web", ComponentType: "webservice", TraitType: "expose", Index: 2, Position: PositionTrait}, `trait "expose" on component "web"` + tail},
		{"typeless trait", Origin{Document: "app", DocumentKind: "Application", Component: "web", ComponentType: "webservice", Index: 1, Position: PositionTrait}, `trait at index 1 on component "web"` + tail},
		{"named policy", Origin{Document: "app", DocumentKind: "Application", PolicyName: "p1", Index: 3, Position: PositionPolicy}, `policy "p1"` + tail},
		{"unnamed policy", Origin{Document: "app", DocumentKind: "Application", Index: 0, Position: PositionPolicy}, `policy at index 0` + tail},
		// Position "" is not stated: the name fields decide, as they did before the field.
		{"unstated component", Origin{Document: "app", DocumentKind: "Application", Component: "web", ComponentType: "webservice"}, `component "web" (type "webservice")` + tail},
		{"unstated trait", Origin{Document: "app", DocumentKind: "Application", Component: "web", TraitType: "expose"}, `trait "expose" on component "web"` + tail},
		{"unstated policy", Origin{Document: "app", DocumentKind: "Application", PolicyName: "p1"}, `policy "p1"` + tail},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.origin.String(); got != tc.want {
				t.Errorf("String()\n got: %s\nwant: %s", got, tc.want)
			}
		})
	}
}

// The unnamed policy and the document are two locations, and so are a typeless trait
// and the component it sits on: NameAllocator compares origins with this.
func TestOrigin_SameAuthoredLocationSeparatesElementKinds(t *testing.T) {
	doc := Origin{Document: "app", DocumentKind: "Application", Namespace: "test"}

	pol := policyOriginOf(&ApplicationPolicy{}, doc, 0)
	if doc.sameAuthoredLocation(pol) || pol.sameAuthoredLocation(doc) {
		t.Errorf("the document origin and an unnamed policy's are the same location: %+v and %+v", doc, pol)
	}

	comp := componentOriginOf(&Component{Name: "web", Type: "webservice"}, doc, 0)
	trait := traitOriginOf(&Trait{}, comp, 0)
	if comp.sameAuthoredLocation(trait) || trait.sameAuthoredLocation(comp) {
		t.Errorf("a component origin and its typeless trait's are the same location: %+v and %+v", comp, trait)
	}

	again := policyOriginOf(&ApplicationPolicy{}, doc, 0)
	again.Rule = "policy/other"
	if !pol.sameAuthoredLocation(again) {
		t.Errorf("one policy at two rules is two locations: %+v and %+v", pol, again)
	}
}

// The derivations a stamped origin falls back to carry the element's own Position.
func TestOrigin_DerivationsCarryThePositionOfTheirElement(t *testing.T) {
	doc := Origin{Document: "app", DocumentKind: "Application", Namespace: "test"}

	comp := componentOriginOf(&Component{Name: "web", Type: "webservice"}, doc, 1)
	if comp.Position != PositionComponent {
		t.Errorf("componentOriginOf Position = %q, want %q", comp.Position, PositionComponent)
	}
	if got := traitOriginOf(&Trait{Type: "expose"}, comp, 0).Position; got != PositionTrait {
		t.Errorf("traitOriginOf Position = %q, want %q", got, PositionTrait)
	}
	if got := policyOriginOf(&ApplicationPolicy{Name: "p1"}, doc, 0).Position; got != PositionPolicy {
		t.Errorf("policyOriginOf Position = %q, want %q", got, PositionPolicy)
	}
}

// A trait origin shown at its component never prints the trait's index as the component's:
// a named component reads as it did, an unnamed one stays unstated.
func TestOrigin_AtComponentLevel(t *testing.T) {
	tail := ` in document "app" (kind "Application")`
	named := Origin{Document: "app", DocumentKind: "Application", Component: "web", ComponentType: "webservice", TraitType: "expose", Index: 0, Position: PositionTrait}
	if got, want := named.atComponentLevel().String(), `component "web" (type "webservice")`+tail; got != want {
		t.Errorf("named component\n got: %s\nwant: %s", got, want)
	}
	unnamed := Origin{Document: "app", DocumentKind: "Application", ComponentType: "webservice", Index: 0, Position: PositionTrait}
	if got, want := emittedBy(&Origin{Document: "app", DocumentKind: "Application", ComponentType: "webservice", Index: 0, Position: PositionTrait, Rule: "trait/x"}), `, emitted by lowering rule trait/x for document "app"`+tail; got != want {
		t.Errorf("unnamed component\n got: %s\nwant: %s", got, want)
	}
	if got := unnamed.atComponentLevel(); got.Position != "" || got.TraitType != "" {
		t.Errorf("unnamed component left Position %q, TraitType %q", got.Position, got.TraitType)
	}
}

// posGuardDocRule forwards every component (a by-value copy, traits included) and every
// policy of its document to a terminal Application, and adds one component of its own
// with a trait of its own.
type posGuardDocRule struct{}

func (posGuardDocRule) Kind() string { return "PosGuardDoc" }
func (posGuardDocRule) LowerDocument(doc *Application, _ LoweringContext) (LoweringResult, error) {
	comps := make([]Component, 0, len(doc.Spec.Components)+1)
	for _, comp := range doc.Spec.Components {
		comp.Traits = append([]Trait(nil), comp.Traits...)
		comps = append(comps, comp)
	}
	comps = append(comps, Component{
		Name: "doc-added", Type: "webservice", Properties: map[string]any{"image": "nginx"},
		Traits: []Trait{{Type: "expose", Properties: map[string]any{}}},
	})
	return LoweringResult{Documents: []Application{{
		APIVersion: SupportedAPIVersion,
		Kind:       terminalDocumentKind,
		Metadata:   Metadata{Name: doc.Metadata.Name, Namespace: doc.Metadata.Namespace},
		Spec:       ApplicationSpec{Components: comps, Policies: append([]ApplicationPolicy(nil), doc.Spec.Policies...)},
	}}}, nil
}

// Every element origin the engine stamps carries its Position. One stamp site that
// forgets it would leave the same location comparing unequal to itself in
// NameAllocator, with no other test failing.
func TestLower_EveryStampedOriginCarriesItsPosition(t *testing.T) {
	tr := NewTransformer(map[string]ComponentHandler{"webservice": &pipelineComponentHandler{typ: "webservice"}}, nil)
	tr.RegisterTrait("expose", &stubTraitHandler{typ: "expose"})
	tr.RegisterPolicy("dependency", &stubPolicyHandler{typ: "dependency"})
	tr.RegisterPolicy("noop-settled", &stubPolicyHandler{typ: "noop-settled"})
	tr.RegisterDocumentLowering(posGuardDocRule{})
	tr.RegisterComponentLowering(componentAndPolicyRule{})
	tr.RegisterComponentLowering(forwardingComponentRule{fromType: "wrapper", toType: "webservice"})
	tr.RegisterTraitLowering(traitEmitsEverythingRule{})
	tr.RegisterPolicyLowering(policySnapshotRule{seen: new([]string)})

	app := &Application{
		APIVersion: SupportedAPIVersion,
		Kind:       "PosGuardDoc",
		Metadata:   Metadata{Name: "myapp", Namespace: "test"},
		Spec: ApplicationSpec{
			Components: []Component{
				{Name: "shop", Type: "web-and-db", Properties: map[string]any{}},
				{Name: "wrapped", Type: "wrapper", Properties: map[string]any{}, Traits: []Trait{{Type: "expose", Properties: map[string]any{}}}},
				{Name: "web", Type: "webservice", Properties: map[string]any{"image": "nginx"}, Traits: []Trait{
					{Type: "expose", Properties: map[string]any{}},
					{Type: "provision", Properties: map[string]any{}},
				}},
			},
			Policies: []ApplicationPolicy{{Name: "snap", Type: "snapshot", Properties: map[string]any{}}},
		},
	}

	docs, err := tr.lower(app, TransformContext{})
	if err != nil {
		t.Fatalf("lower: %v", err)
	}

	// The Position each emitted element must carry. An element a rule emitted keeps the
	// origin of the authored element it descends from, so the sidecar and the two policies
	// are not at their own kind: the sidecar descends from trait "provision", a policy from
	// the component or trait rule that emitted it.
	want := map[string]Position{
		"component shop-web":     PositionComponent, // emitted from component "shop"
		"component wrapped":      PositionComponent, // forwarded by the wrapper rule
		"trait wrapped/expose":   PositionTrait,     // forwarded trait
		"component sidecar":      PositionTrait,     // emitted by trait "provision"
		"component web":          PositionComponent, // forwarded by the document rule
		"trait web/expose":       PositionTrait,     // authored, and emitted by trait "provision"
		"component doc-added":    PositionComponent, // built by the document rule
		"trait doc-added/expose": PositionTrait,     // built by the document rule
		"policy settled":         PositionPolicy,    // emitted by the policy rule
		"policy shop-db-order":   PositionComponent, // emitted by the component rule for "shop"
		"policy provision-order": PositionTrait,     // emitted by trait "provision"
	}
	seen := map[string]bool{}
	check := func(what string, origin Origin, ok bool) {
		t.Helper()
		if !ok {
			return
		}
		seen[what] = true
		wantPos, listed := want[what]
		if !listed {
			t.Errorf("%s is not an element the fixture expects: %+v", what, origin)
			return
		}
		if origin.Position != wantPos {
			t.Errorf("%s carries an origin at Position %q, want %q: %+v", what, origin.Position, wantPos, origin)
		}
	}
	for _, doc := range docs {
		for i := range doc.Spec.Components {
			comp := &doc.Spec.Components[i]
			o, ok := comp.Origin()
			check("component "+comp.Name, o, ok)
			for k := range comp.Traits {
				o, ok := comp.Traits[k].Origin()
				check("trait "+comp.Name+"/"+comp.Traits[k].Type, o, ok)
			}
		}
		for i := range doc.Spec.Policies {
			o, ok := doc.Spec.Policies[i].Origin()
			check("policy "+doc.Spec.Policies[i].Name, o, ok)
		}
	}
	// The control: every expected element was reached, or a pass proves nothing about it.
	for what := range want {
		if !seen[what] {
			t.Errorf("the fixture produced no %s with an origin", what)
		}
	}
}
