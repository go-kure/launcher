package oam

import (
	stderrors "errors"
	"strings"
	"testing"
)

// go-kure/launcher#2006: a lowering refusal at component, trait or policy position
// returns a *LoweringError whose Origin names that element, so a caller reads the
// refused component from the struct and never from the message. A refusal at
// document position names the document only.

var errOriginProbe = stderrors.New("origin probe refusal")

type originProbeComponentRule struct {
	typ   string
	empty bool // return an empty result (a position refusal) instead of an error
}

func (r originProbeComponentRule) ComponentType() string { return r.typ }
func (r originProbeComponentRule) LowerComponent(*Component, LoweringContext) (LoweringResult, error) {
	if r.empty {
		return LoweringResult{}, nil
	}
	return LoweringResult{}, errOriginProbe
}

type originProbeTraitRule struct {
	typ   string
	empty bool
}

func (r originProbeTraitRule) TraitType() string { return r.typ }
func (r originProbeTraitRule) LowerTrait(*Trait, LoweringContext) (LoweringResult, error) {
	if r.empty {
		return LoweringResult{}, nil
	}
	return LoweringResult{}, errOriginProbe
}

type originProbePolicyRule struct {
	typ   string
	empty bool
}

func (r originProbePolicyRule) PolicyType() string { return r.typ }
func (r originProbePolicyRule) LowerPolicy(*ApplicationPolicy, LoweringContext) (LoweringResult, error) {
	if r.empty {
		return LoweringResult{}, nil
	}
	return LoweringResult{}, errOriginProbe
}

type originProbeDocRule struct{ kind string }

func (r originProbeDocRule) Kind() string { return r.kind }
func (r originProbeDocRule) LowerDocument(*Application, LoweringContext) (LoweringResult, error) {
	return LoweringResult{}, errOriginProbe
}

// originProbeApp is document "myapp" with component "web" of type typ, one trait of
// type traitType when set, and one policy of type policyType when set.
func originProbeApp(kind, typ, traitType, policyType string) *Application {
	comp := Component{Name: "web", Type: typ, Properties: map[string]any{"image": "nginx"}}
	if traitType != "" {
		comp.Traits = []Trait{{Type: traitType, Properties: map[string]any{}}}
	}
	app := &Application{
		APIVersion: SupportedAPIVersion,
		Kind:       kind,
		Metadata:   Metadata{Name: "myapp", Namespace: "test"},
		Spec:       ApplicationSpec{Components: []Component{comp}},
	}
	if policyType != "" {
		app.Spec.Policies = []ApplicationPolicy{{Name: "p1", Type: policyType, Properties: map[string]any{}}}
	}
	return app
}

func lowerForOrigin(t *testing.T, tr *Transformer, app *Application) (*LoweringError, error) {
	t.Helper()
	_, err := tr.lower(app, TransformContext{})
	if err == nil {
		t.Fatal("lower accepted the document, want a refusal")
	}
	var le *LoweringError
	if !stderrors.As(err, &le) {
		t.Fatalf("error %T %v holds no *LoweringError", err, err)
	}
	return le, err
}

func TestLoweringError_OriginNamesTheRefusedElement(t *testing.T) {
	const docTail = ` in document "myapp" (kind "Application")`
	cases := []struct {
		name string
		tr   func() *Transformer
		app  func() *Application
		// want is the Origin the caller reads: the authored location of the refused
		// element. Rule is never set (the Chain names the rules).
		want Origin
		// once is the origin text Error() prints, which must appear exactly once.
		once string
	}{
		{
			name: "component rule refuses",
			tr: func() *Transformer {
				tr := NewTransformer(nil, nil)
				tr.RegisterComponentLowering(originProbeComponentRule{typ: "probe-comp"})
				return tr
			},
			app:  func() *Application { return originProbeApp("Application", "probe-comp", "", "") },
			want: Origin{Document: "myapp", DocumentKind: "Application", Namespace: "test", Component: "web", ComponentType: "probe-comp", Position: PositionComponent},
			once: `component "web" (type "probe-comp")` + docTail,
		},
		{
			name: "component rule emits nothing",
			tr: func() *Transformer {
				tr := NewTransformer(nil, nil)
				tr.RegisterComponentLowering(originProbeComponentRule{typ: "probe-comp", empty: true})
				return tr
			},
			app:  func() *Application { return originProbeApp("Application", "probe-comp", "", "") },
			want: Origin{Document: "myapp", DocumentKind: "Application", Namespace: "test", Component: "web", ComponentType: "probe-comp", Position: PositionComponent},
			once: `component "web" (type "probe-comp")` + docTail,
		},
		{
			name: "trait rule refuses",
			tr: func() *Transformer {
				tr := NewTransformer(nil, nil)
				tr.RegisterTraitLowering(originProbeTraitRule{typ: "probe-trait"})
				return tr
			},
			app:  func() *Application { return originProbeApp("Application", "webservice", "probe-trait", "") },
			want: Origin{Document: "myapp", DocumentKind: "Application", Namespace: "test", Component: "web", ComponentType: "webservice", TraitType: "probe-trait", Position: PositionTrait},
			once: `trait "probe-trait" on component "web"` + docTail,
		},
		{
			name: "trait rule emits nothing",
			tr: func() *Transformer {
				tr := NewTransformer(nil, nil)
				tr.RegisterTraitLowering(originProbeTraitRule{typ: "probe-trait", empty: true})
				return tr
			},
			app:  func() *Application { return originProbeApp("Application", "webservice", "probe-trait", "") },
			want: Origin{Document: "myapp", DocumentKind: "Application", Namespace: "test", Component: "web", ComponentType: "webservice", TraitType: "probe-trait", Position: PositionTrait},
			once: `trait "probe-trait" on component "web"` + docTail,
		},
		{
			name: "policy rule emits nothing",
			tr: func() *Transformer {
				tr := NewTransformer(nil, nil)
				tr.RegisterPolicyLowering(originProbePolicyRule{typ: "probe-policy", empty: true})
				return tr
			},
			app:  func() *Application { return originProbeApp("Application", "webservice", "", "probe-policy") },
			want: Origin{Document: "myapp", DocumentKind: "Application", Namespace: "test", PolicyName: "p1", Position: PositionPolicy},
			once: `policy "p1"` + docTail,
		},
		{
			name: "trait rule needs a capability the profile lacks",
			tr: func() *Transformer {
				tr := NewTransformer(nil, nil)
				tr.RegisterTraitLowering(capAwareTraitLoweringRuleWithVAD{capAwareTraitLoweringRule{typ: "needs-cap"}})
				return tr
			},
			app:  func() *Application { return originProbeApp("Application", "webservice", "needs-cap", "") },
			want: Origin{Document: "myapp", DocumentKind: "Application", Namespace: "test", Component: "web", ComponentType: "webservice", TraitType: "needs-cap", Position: PositionTrait},
			once: `trait "needs-cap" on component "web"` + docTail,
		},
		{
			name: "policy rule refuses",
			tr: func() *Transformer {
				tr := NewTransformer(nil, nil)
				tr.RegisterPolicyLowering(originProbePolicyRule{typ: "probe-policy"})
				return tr
			},
			app: func() *Application { return originProbeApp("Application", "webservice", "", "probe-policy") },
			// An authored policy sits at no component: Component stays empty.
			want: Origin{Document: "myapp", DocumentKind: "Application", Namespace: "test", PolicyName: "p1", Position: PositionPolicy},
			once: `policy "p1"` + docTail,
		},
		{
			name: "authored reserved value on a component",
			tr: func() *Transformer {
				tr := NewTransformer(nil, nil)
				tr.RegisterComponentLowering(&reservingComponentRule{})
				return tr
			},
			app: func() *Application {
				return singleComponentApp("Application", "reserving-component", authoredNetworkPolicy())
			},
			want: Origin{Document: "myapp", DocumentKind: "Application", Namespace: "test", Component: "web", ComponentType: "reserving-component", Position: PositionComponent},
			once: `component "web" (type "reserving-component")` + docTail,
		},
		{
			name: "authored reserved value on a trait",
			tr: func() *Transformer {
				tr := NewTransformer(nil, nil)
				tr.RegisterTraitLowering(&reservingRule{})
				return tr
			},
			app: func() *Application {
				return reservingApp(map[string]any{"networkPolicy": map[string]any{"trafficSources": []any{}}})
			},
			want: Origin{Document: "myapp", DocumentKind: "Application", Component: "web", ComponentType: "webservice", TraitType: "reserving-trait", Position: PositionTrait},
			once: `trait "reserving-trait" on component "web"` + docTail,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			le, err := lowerForOrigin(t, tc.tr(), tc.app())
			if le.Origin != tc.want {
				t.Errorf("Origin\n got: %+v\nwant: %+v", le.Origin, tc.want)
			}
			if n := strings.Count(err.Error(), tc.once); n != 1 {
				t.Errorf("the origin %q appears %d times, want once in: %s", tc.once, n, err.Error())
			}
			if !strings.HasPrefix(err.Error(), "lowering "+tc.once+": ") {
				t.Errorf("the message does not lead with the refused element's origin: %s", err.Error())
			}
		})
	}
}

// The refusal and what marks it still answer errors.Is and errors.As through the
// origin the engine carries.
func TestLoweringError_OriginKeepsTheCauseReachable(t *testing.T) {
	tr := NewTransformer(nil, nil)
	tr.RegisterComponentLowering(originProbeComponentRule{typ: "probe-comp"})
	le, err := lowerForOrigin(t, tr, originProbeApp("Application", "probe-comp", "", ""))
	// The cause is the rule's own error: nothing wraps it, so no origin is printed twice.
	if !stderrors.Is(err, errOriginProbe) || stderrors.Unwrap(le.Cause) != nil {
		t.Errorf("Cause = %v, want the rule's own error unwrapped", le.Cause)
	}

	tr = NewTransformer(nil, nil)
	tr.RegisterTraitLowering(capAwareTraitLoweringRuleWithVAD{capAwareTraitLoweringRule{typ: "needs-cap"}})
	_, err = lowerForOrigin(t, tr, originProbeApp("Application", "webservice", "needs-cap", ""))
	var ce *CapabilityError
	if !stderrors.Is(err, ErrMissingCapability) || !stderrors.As(err, &ce) || ce.Capability == "" {
		t.Errorf("err = %v, want ErrMissingCapability and a *CapabilityError naming the key", err)
	}
}

// The strict-capabilities refusal (no CapabilityDefinition loaded for a custom trait the
// profile resolved) is its own wrap site, apart from the missing-capability one.
func TestLoweringError_StrictCapabilitiesNamesTheTrait(t *testing.T) {
	tr := NewTransformer(nil, nil)
	tr.RegisterTraitLowering(capAwareTraitLoweringRuleWithVAD{capAwareTraitLoweringRule{typ: "needs-cap"}})
	tr.SetStrictCapabilities(true)
	app := originProbeApp("Application", "webservice", "needs-cap", "")
	caps := map[string]CapabilityBinding{"needs-cap": {Rendering: map[string]any{"key": "value"}}}
	_, err := tr.lower(app, TransformContext{Capabilities: caps})
	var le *LoweringError
	if !stderrors.As(err, &le) {
		t.Fatalf("err = %T %v, want a *LoweringError", err, err)
	}
	want := Origin{Document: "myapp", DocumentKind: "Application", Namespace: "test", Component: "web", ComponentType: "webservice", TraitType: "needs-cap", Position: PositionTrait}
	if le.Origin != want {
		t.Errorf("Origin\n got: %+v\nwant: %+v", le.Origin, want)
	}
	if !strings.Contains(err.Error(), "no CapabilityDefinition found for custom trait") {
		t.Errorf("err = %v, want the missing-definition refusal", err)
	}
	if once := `trait "needs-cap" on component "web"`; strings.Count(err.Error(), once) != 1 {
		t.Errorf("the origin %q is not printed once in: %v", once, err)
	}
}

// A refusal at document position names the document and no component. It passes on
// main as well: a guard for the position the change leaves alone.
func TestLoweringError_DocumentPositionCarriesNoComponent(t *testing.T) {
	tr := NewTransformer(nil, nil)
	tr.RegisterDocumentLowering(originProbeDocRule{kind: "ProbeDoc"})
	le, err := lowerForOrigin(t, tr, originProbeApp("ProbeDoc", "webservice", "", ""))
	want := Origin{Document: "myapp", DocumentKind: "ProbeDoc", Namespace: "test"}
	if le.Origin != want {
		t.Errorf("Origin\n got: %+v\nwant: %+v", le.Origin, want)
	}
	if !stderrors.Is(err, errOriginProbe) {
		t.Errorf("err = %v, want the rule's error reachable", err)
	}
}
