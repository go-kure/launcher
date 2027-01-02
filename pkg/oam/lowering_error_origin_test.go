package oam

import (
	stderrors "errors"
	"fmt"
	"io"
	"strings"
	"testing"
)

// go-kure/launcher#2006: a lowering refusal at component, trait or policy position
// returns a *LoweringError whose Origin names that element, so a caller reads the
// refused component from the struct and never from the message.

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
	err   error // the refusal, errOriginProbe where nil
}

// originProbeFormatted prints more under %v than its Error method returns.
type originProbeFormatted struct{}

func (originProbeFormatted) Error() string              { return "short" }
func (originProbeFormatted) Format(s fmt.State, _ rune) { _, _ = io.WriteString(s, "detailed") }

// originProbeNil is returned as a nil pointer, which its Error method cannot read.
type originProbeNil struct{ text string }

func (e *originProbeNil) Error() string { return e.text }

func (r originProbeTraitRule) TraitType() string { return r.typ }
func (r originProbeTraitRule) LowerTrait(*Trait, LoweringContext) (LoweringResult, error) {
	if r.empty {
		return LoweringResult{}, nil
	}
	if r.err != nil {
		return LoweringResult{}, r.err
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

// originProbeAddingRule lowers a component to a webservice with a trait of the
// rule's own.
type originProbeAddingRule struct{}

func (originProbeAddingRule) ComponentType() string { return "probe-adds" }
func (originProbeAddingRule) LowerComponent(c *Component, _ LoweringContext) (LoweringResult, error) {
	return LoweringResult{Components: []Component{{Name: c.Name, Type: "webservice", Properties: c.Properties,
		Traits: []Trait{{Type: "probe-trait", Properties: map[string]any{}}}}}}, nil
}

// A trait that a rule adds has the origin a written one has, so only the mark
// tells a caller that the author wrote the refused trait.
func TestLoweringError_LeavesAnAddedTraitUnmarked(t *testing.T) {
	tr := NewTransformer(nil, nil)
	tr.RegisterComponentLowering(originProbeAddingRule{})
	tr.RegisterTraitLowering(originProbeTraitRule{typ: "probe-trait"})
	le, err := lowerForOrigin(t, tr, originProbeApp("Application", "probe-adds", "", ""))
	if le.Origin.Component != "web" || le.Origin.TraitType != "probe-trait" || le.Origin.Position != PositionTrait {
		t.Errorf("Origin = %+v, want that of a trait of web", le.Origin)
	}
	var written interface{ BuiltAs() string }
	if stderrors.As(err, &written) {
		t.Errorf("err = %v is marked as a written trait's", err)
	}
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

// go-kure/launcher#2131: the refusal of a written trait's rule is marked as the
// trait's, which changes no text.
func TestLoweringError_MarksAWrittenTrait(t *testing.T) {
	tr := NewTransformer(nil, nil)
	tr.RegisterTraitLowering(originProbeTraitRule{typ: "probe-trait"})
	_, err := lowerForOrigin(t, tr, originProbeApp("Application", "webservice", "probe-trait", ""))
	var written interface{ BuiltAs() string }
	if !stderrors.As(err, &written) || written.BuiltAs() != "" {
		t.Errorf("err = %T %v, want the mark of a written trait", err, err)
	}
	if !stderrors.Is(err, errOriginProbe) {
		t.Errorf("err = %v, want it to match the rule's refusal", err)
	}
	const want = `lowering trait "probe-trait" on component "web" in document "myapp" (kind "Application"): origin probe refusal`
	if err.Error() != want {
		t.Errorf("Error() = %q, want %q", err, want)
	}

	// A refusal that prints more under %v is left unmarked, so that text stays.
	tr = NewTransformer(nil, nil)
	tr.RegisterTraitLowering(originProbeTraitRule{typ: "probe-trait", err: originProbeFormatted{}})
	_, err = lowerForOrigin(t, tr, originProbeApp("Application", "webservice", "probe-trait", ""))
	if !strings.HasSuffix(err.Error(), ": detailed") || stderrors.As(err, &written) {
		t.Errorf("Error() = %q, want the formatted text of the refusal, unmarked", err)
	}

	// So is a nil pointer, which prints and must not be asked for its text.
	tr = NewTransformer(nil, nil)
	tr.RegisterTraitLowering(originProbeTraitRule{typ: "probe-trait", err: (*originProbeNil)(nil)})
	_, err = lowerForOrigin(t, tr, originProbeApp("Application", "webservice", "probe-trait", ""))
	if !strings.HasSuffix(err.Error(), ": <nil>") || stderrors.As(err, &written) {
		t.Errorf("Error() = %q, want a nil refusal, unmarked", err)
	}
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
	var got any
	tr.RegisterTraitLowering(volumeRule{&got})
	app := originProbeApp("Application", "webservice", "volume", "")
	app.Spec.Components[0].Traits[0].Properties = map[string]any{"class": "shared"}
	_, err = tr.lower(app, TransformContext{Classes: []ClusterClass{{Name: "standard", Type: storageClassKind, Default: true}}})
	var missing *MissingClassError
	if !stderrors.Is(err, ErrMissingClass) || !stderrors.As(err, &missing) || missing.Name != "shared" {
		t.Errorf("err = %v, want ErrMissingClass and a *MissingClassError naming the alias", err)
	}
}
