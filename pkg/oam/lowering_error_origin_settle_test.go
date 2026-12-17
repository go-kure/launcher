package oam

import (
	stderrors "errors"
	"strings"
	"testing"

	kureerrors "github.com/go-kure/launcher/pkg/errors"
)

// go-kure/launcher#2007: a type that a lowering rule emitted and that does not resolve, and a
// settled document that fails validation, return a *LoweringError whose Origin names the
// component, trait or policy at fault. A failure no element carries (the document's own
// apiVersion, name or component list) keeps the document origin.

// settleProbeComponentRule emits what emit builds from the component it lowers.
type settleProbeComponentRule struct {
	typ  string
	emit func(*Component) LoweringResult
}

func (r settleProbeComponentRule) ComponentType() string { return r.typ }
func (r settleProbeComponentRule) LowerComponent(c *Component, _ LoweringContext) (LoweringResult, error) {
	return r.emit(c), nil
}

// settleProbePolicyRule emits what emit builds from the policy it lowers.
type settleProbePolicyRule struct {
	typ  string
	emit func(*ApplicationPolicy) LoweringResult
}

func (r settleProbePolicyRule) PolicyType() string { return r.typ }
func (r settleProbePolicyRule) LowerPolicy(p *ApplicationPolicy, _ LoweringContext) (LoweringResult, error) {
	return r.emit(p), nil
}

const (
	settleDocTail = ` in document "shop" (kind "Application")`
	ghostIdentity = "ghost.acme.example@v1"
)

// settleOrigin is an element origin in document "shop": a component when only comp and
// compType are set, a trait of it when trait is, a policy when policy is.
func settleOrigin(comp, compType, trait, policy string, index int) Origin {
	return Origin{
		Document: "shop", DocumentKind: "Application", Namespace: "demo",
		Component: comp, ComponentType: compType, TraitType: trait, PolicyName: policy, Index: index,
	}
}

func settleApp(components []Component, policies ...ApplicationPolicy) *Application {
	return &Application{
		APIVersion: SupportedAPIVersion, Kind: "Application",
		Metadata: Metadata{Name: "shop", Namespace: "demo"},
		Spec:     ApplicationSpec{Components: components, Policies: policies},
	}
}

func settleComp(name, typ string, traits ...Trait) Component {
	return Component{Name: name, Type: typ, Properties: map[string]any{}, Traits: traits}
}

// settleTransformer has the type handlers the cases refuse against, and one unrelated lowering rule so
// that lower runs the fixpoint and so the settled check at all.
func settleTransformer() *Transformer {
	tr := NewTransformer(
		map[string]ComponentHandler{"gizmo": &pipelineComponentHandler{typ: "gizmo"}},
		map[string]TraitHandler{"scaler": &stubTraitHandler{typ: "scaler"}},
	)
	tr.RegisterPolicy("placement", &stubPolicyHandler{typ: "placement"})
	tr.RegisterComponentLowering(stubComponentLoweringRule{typ: "unrelated"})
	return tr
}

// makerEmitting returns the transformer of declared (identities declared for widget, gadget, sticky
// and placement) with a component rule `maker` that emits what emit builds from the maker component.
func makerEmitting(t *testing.T, emit func(*Component) LoweringResult) *Transformer {
	t.Helper()
	tr, _ := declared(t)
	tr.RegisterComponentLowering(settleProbeComponentRule{typ: "maker", emit: emit})
	return tr
}

type settleCase struct {
	name string
	tr   func(*testing.T) *Transformer
	app  *Application
	// want is the whole Origin; once is the text of the origin that Error() prints exactly once.
	want Origin
	once string
	// has is text Error() carries beside the origin: the cause, and the failing element's own name
	// where the Origin names its authored ancestor.
	has []string
	// lacks is text Error() must not carry: a prefix that repeats the element the Origin names.
	lacks []string
	// is is a sentinel the cause still answers.
	is error
}

func runSettleCases(t *testing.T, cases []settleCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			le, err := lowerForOrigin(t, tc.tr(t), tc.app)
			if le.Origin != tc.want {
				t.Errorf("Origin\n got: %+v\nwant: %+v", le.Origin, tc.want)
			}
			if n := strings.Count(err.Error(), tc.once); n != 1 {
				t.Errorf("the origin %q appears %d times, want once in: %s", tc.once, n, err.Error())
			}
			if !strings.HasPrefix(err.Error(), "lowering "+tc.once+": ") {
				t.Errorf("the message does not lead with the element's origin: %s", err.Error())
			}
			for _, h := range tc.has {
				if !strings.Contains(err.Error(), h) {
					t.Errorf("the message does not carry %q: %s", h, err.Error())
				}
			}
			for _, l := range tc.lacks {
				if strings.Contains(err.Error(), l) {
					t.Errorf("the message repeats %q: %s", l, err.Error())
				}
			}
			if tc.is != nil && !stderrors.Is(err, tc.is) {
				t.Errorf("err does not wrap %v: %v", tc.is, err)
			}
		})
	}
}

// The type of an element a rule emitted, or one that travelled with it, does not resolve.
func TestLoweringError_OriginNamesTheElementWhoseTypeDoesNotResolve(t *testing.T) {
	const makerOrigin = `component "orders" (type "maker")` + settleDocTail
	makerAt := settleOrigin("orders", "maker", "", "", 0)
	runSettleCases(t, []settleCase{
		{
			name: "R1 emitted component",
			tr: func(t *testing.T) *Transformer {
				return makerEmitting(t, func(c *Component) LoweringResult {
					return LoweringResult{Components: []Component{settleComp(c.Name+"-part", ghostIdentity)}}
				})
			},
			app:  settleApp([]Component{settleComp("orders", "maker")}),
			want: makerAt,
			once: makerOrigin,
			// The Origin names the authored component; the emitted one is named once, in the cause.
			has: []string{`component "orders-part"`, ghostIdentity},
			is:  ErrTypeReferenceUnknown,
		},
		{
			name: "R2 emitted trait of an emitted component",
			tr: func(t *testing.T) *Transformer {
				return makerEmitting(t, func(c *Component) LoweringResult {
					return LoweringResult{Components: []Component{settleComp(c.Name+"-part", "widget", Trait{Type: ghostIdentity, Properties: map[string]any{}})}}
				})
			},
			app:  settleApp([]Component{settleComp("orders", "maker")}),
			want: settleOrigin("orders", "maker", ghostIdentity, "", 0),
			once: `trait "` + ghostIdentity + `" on component "orders"` + settleDocTail,
			has:  []string{`component "orders-part" trait[0]`},
			is:   ErrTypeReferenceUnknown,
		},
		{
			name: "R3 policy emitted by a component rule",
			tr: func(t *testing.T) *Transformer {
				return makerEmitting(t, func(c *Component) LoweringResult {
					return LoweringResult{
						Components: []Component{settleComp(c.Name+"-part", "widget")},
						Policies:   []ApplicationPolicy{{Name: "orders-pol", Type: ghostIdentity, Properties: map[string]any{}}},
					}
				})
			},
			app: settleApp([]Component{settleComp("orders", "maker")}),
			// A policy a component rule emitted keeps the component's origin, PolicyName empty.
			want: makerAt,
			once: makerOrigin,
			has:  []string{`policy "orders-pol"`},
			is:   ErrTypeReferenceUnknown,
		},
		{
			name: "R4 policy emitted by a policy rule",
			tr: func(t *testing.T) *Transformer {
				tr, _ := declared(t)
				tr.RegisterPolicyLowering(settleProbePolicyRule{typ: "maker-pol", emit: func(p *ApplicationPolicy) LoweringResult {
					return LoweringResult{Policies: []ApplicationPolicy{{Name: p.Name + "-out", Type: ghostIdentity, Properties: map[string]any{}}}}
				}})
				return tr
			},
			app:  settleApp([]Component{settleComp("web", "widget")}, ApplicationPolicy{Name: "p1", Type: "maker-pol", Properties: map[string]any{}}),
			want: settleOrigin("", "", "", "p1", 0),
			once: `policy "p1"` + settleDocTail,
			has:  []string{`policy "p1-out"`},
			is:   ErrTypeReferenceUnknown,
		},
		{
			name: "R5 authored component the origin already names",
			tr: func(t *testing.T) *Transformer {
				return makerEmitting(t, func(c *Component) LoweringResult {
					return LoweringResult{Components: []Component{settleComp(c.Name+"-part", "widget")}}
				})
			},
			// "web" never resolves and no rule touches it; "orders" changes the round, so resolveEmitted reads it.
			app:  settleApp([]Component{settleComp("web", ghostIdentity), settleComp("orders", "maker")}),
			want: settleOrigin("web", ghostIdentity, "", "", 0),
			once: `component "web" (type "` + ghostIdentity + `")` + settleDocTail,
			has:  []string{ghostIdentity},
			// The origin names it once, so the resolver's own prefix is not repeated.
			lacks: []string{`component "web": `},
			is:    ErrTypeReferenceUnknown,
		},
	})
}

// A settled document fails validation at one element.
func TestLoweringError_OriginNamesTheElementTheSettledCheckRefuses(t *testing.T) {
	long := strings.Repeat("a", 70)
	collide := ComponentLabelValue(long)
	runSettleCases(t, []settleCase{
		{
			name: "S1 component of an unsupported type",
			tr:   func(*testing.T) *Transformer { return settleTransformer() },
			app:  settleApp([]Component{settleComp("web", "mystery")}),
			want: settleOrigin("web", "mystery", "", "", 0),
			once: `component "web" (type "mystery")` + settleDocTail,
			has:  []string{"mystery"},
		},
		{
			name: "S2 duplicate component name names the later one",
			tr:   func(*testing.T) *Transformer { return settleTransformer() },
			app:  settleApp([]Component{settleComp("web", "webservice"), settleComp("web", "webservice")}),
			want: settleOrigin("web", "webservice", "", "", 1),
			once: `component "web" (type "webservice")` + settleDocTail,
			has:  []string{`duplicate component name "web"`},
		},
		{
			name: "S3 component label collision names the later one",
			tr:   func(*testing.T) *Transformer { return settleTransformer() },
			app:  settleApp([]Component{settleComp(long, "webservice"), settleComp(collide, "webservice")}),
			want: settleOrigin(collide, "webservice", "", "", 1),
			once: `component "` + collide + `" (type "webservice")` + settleDocTail,
			has:  []string{"share the component label value"},
		},
		{
			name: "S4 component with no type",
			tr:   func(*testing.T) *Transformer { return settleTransformer() },
			app:  settleApp([]Component{settleComp("web", "")}),
			want: settleOrigin("web", "", "", "", 0),
			once: `component "web" (type "")` + settleDocTail,
			has:  []string{"missing type"},
		},
		{
			name: "S5 trait restricted on its component type",
			tr:   func(*testing.T) *Transformer { return settleTransformer() },
			app:  settleApp([]Component{settleComp("gadget", "gizmo", Trait{Type: "scaler", Properties: map[string]any{}})}),
			want: settleOrigin("gadget", "gizmo", "scaler", "", 0),
			once: `trait "scaler" on component "gadget"` + settleDocTail,
			has:  []string{"gizmo"},
		},
		{
			name: "S6 trait of an unsupported type",
			tr:   func(*testing.T) *Transformer { return settleTransformer() },
			app:  settleApp([]Component{settleComp("web", "webservice", Trait{Type: "scaler", Properties: map[string]any{}}, Trait{Type: "mystery-trait", Properties: map[string]any{}})}),
			want: settleOrigin("web", "webservice", "mystery-trait", "", 1),
			once: `trait "mystery-trait" on component "web"` + settleDocTail,
			has:  []string{"mystery-trait"},
		},
		{
			name: "S7 trait of an emitted component",
			tr: func(t *testing.T) *Transformer {
				tr := settleTransformer()
				tr.RegisterComponentLowering(settleProbeComponentRule{typ: "maker", emit: func(c *Component) LoweringResult {
					return LoweringResult{Components: []Component{settleComp(c.Name+"-part", "gizmo", Trait{Type: "scaler", Properties: map[string]any{}})}}
				}})
				return tr
			},
			app: settleApp([]Component{settleComp("orders", "maker")}),
			// The emitted trait carries the origin of the authored component it descends from.
			want: settleOrigin("orders", "maker", "scaler", "", 0),
			once: `trait "scaler" on component "orders"` + settleDocTail,
			has:  []string{"gizmo", `component "orders-part"`},
		},
		{
			name: "S8 scaler on a component that authors replicas",
			tr:   func(*testing.T) *Transformer { return settleTransformer() },
			app: settleApp([]Component{{
				Name: "web", Type: "webservice", Properties: map[string]any{"replicas": 3},
				Traits: []Trait{{Type: "scaler", Properties: map[string]any{}}},
			}}),
			want: settleOrigin("web", "webservice", "scaler", "", 0),
			once: `trait "scaler" on component "web"` + settleDocTail,
			has:  []string{"replicas"},
		},
		{
			name: "S9 policy of an unsupported type",
			tr:   func(*testing.T) *Transformer { return settleTransformer() },
			app:  settleApp([]Component{settleComp("web", "webservice")}, ApplicationPolicy{Name: "p1", Type: "mystery-policy", Properties: map[string]any{}}),
			want: settleOrigin("", "", "", "p1", 0),
			once: `policy "p1"` + settleDocTail,
			has:  []string{"mystery-policy"},
		},
		{
			name: "S10 duplicate policy name names the later one",
			tr:   func(*testing.T) *Transformer { return settleTransformer() },
			app: settleApp([]Component{settleComp("web", "webservice")},
				ApplicationPolicy{Name: "p1", Type: "placement", Properties: map[string]any{}},
				ApplicationPolicy{Name: "p1", Type: "placement", Properties: map[string]any{}}),
			want: settleOrigin("", "", "", "p1", 1),
			once: `policy "p1"` + settleDocTail,
			has:  []string{`duplicate policy name "p1"`},
		},
		{
			name: "S11 policy emitted by a component rule",
			tr: func(t *testing.T) *Transformer {
				tr := settleTransformer()
				tr.RegisterComponentLowering(settleProbeComponentRule{typ: "maker", emit: func(c *Component) LoweringResult {
					return LoweringResult{
						Components: []Component{settleComp(c.Name+"-part", "webservice")},
						Policies:   []ApplicationPolicy{{Name: "orders-pol", Type: "mystery-policy", Properties: map[string]any{}}},
					}
				}})
				return tr
			},
			app:  settleApp([]Component{settleComp("orders", "maker")}),
			want: settleOrigin("orders", "maker", "", "", 0),
			once: `component "orders" (type "maker")` + settleDocTail,
			has:  []string{`"orders-pol"`},
		},
	})
}

// A settled-document failure that no element carries keeps naming the document. These pass on main too.
func TestLoweringError_SettledDocumentFailureNamesTheDocument(t *testing.T) {
	bad := func(edit func(*Application)) *Application {
		app := settleApp([]Component{settleComp("web", "webservice")})
		edit(app)
		return app
	}
	cases := []struct {
		name string
		app  *Application
		want Origin
	}{
		{"foreign apiVersion", bad(func(a *Application) { a.APIVersion = "other.example/v1" }),
			Origin{Document: "shop", DocumentKind: "Application", Namespace: "demo"}},
		{"invalid metadata.name", bad(func(a *Application) { a.Metadata.Name = "Bad_Name" }),
			Origin{Document: "Bad_Name", DocumentKind: "Application", Namespace: "demo"}},
		{"no components", bad(func(a *Application) { a.Spec.Components = nil }),
			Origin{Document: "shop", DocumentKind: "Application", Namespace: "demo"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			le, _ := lowerForOrigin(t, settleTransformer(), tc.app)
			if le.Origin != tc.want {
				t.Errorf("Origin\n got: %+v\nwant: %+v", le.Origin, tc.want)
			}
		})
	}
}

// The public ResolveTypes keeps its error contract: a ValidationError whose Cause is the resolver's
// error, with the element named in the text.
func TestResolveTypes_ErrorContractIsUnchanged(t *testing.T) {
	tr, _ := declared(t)
	app := settleApp([]Component{settleComp("a", ghostIdentity)})
	_, err := tr.ResolveTypes(app)
	var ve *kureerrors.ValidationError
	if !stderrors.As(err, &ve) {
		t.Fatalf("err = %T %v, want a *ValidationError", err, err)
	}
	if !stderrors.Is(err, ErrTypeReferenceUnknown) {
		t.Errorf("err does not wrap ErrTypeReferenceUnknown: %v", err)
	}
	if !strings.HasPrefix(ve.Cause.Error(), `component "a": `) || strings.Contains(err.Error(), "lowering") {
		t.Errorf("Cause = %q, want the resolver's error led by the component", ve.Cause.Error())
	}
}
