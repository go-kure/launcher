package oam

import (
	"errors"
	"slices"
	"testing"

	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/kure/pkg/stack"
)

// --- stub handlers for tests ---

type stubComponentHandler struct{ typ string }

func (h *stubComponentHandler) CanHandle(t string) bool { return t == h.typ }
func (h *stubComponentHandler) ToApplicationConfig(_ *Component, _ string) (stack.ApplicationConfig, error) {
	return nil, nil
}

type stubTraitHandler struct{ typ string }

func (h *stubTraitHandler) CanHandle(t string) bool { return t == h.typ }
func (h *stubTraitHandler) Apply(_ *Trait, _ *stack.Application, _ *stack.Bundle) error {
	return nil
}

type stubPolicyHandler struct{ typ string }

func (h *stubPolicyHandler) CanHandle(t string) bool { return t == h.typ }
func (h *stubPolicyHandler) Apply(_ *ApplicationPolicy, _ []string, _ *PolicyResult) error {
	return nil
}

// --- pipeline stubs ---

// stubAppConfig is a minimal ApplicationConfig that generates nothing.
type stubAppConfig struct{}

func (s *stubAppConfig) Generate(_ *stack.Application) ([]*client.Object, error) { return nil, nil }

// pipelineComponentHandler returns a real (non-nil) stubAppConfig.
type pipelineComponentHandler struct{ typ string }

func (h *pipelineComponentHandler) CanHandle(t string) bool { return t == h.typ }
func (h *pipelineComponentHandler) ToApplicationConfig(_ *Component, _ string) (stack.ApplicationConfig, error) {
	return &stubAppConfig{}, nil
}

// enforcingConfig implements ApplicationConfig and Enforceable; fails when failPolicy is set.
type enforcingConfig struct {
	failPolicy bool
}

func (e *enforcingConfig) Generate(_ *stack.Application) ([]*client.Object, error) { return nil, nil }
func (e *enforcingConfig) ApplyPolicy(_ EnvironmentPolicy) error {
	if e.failPolicy {
		return errors.New("policy violation")
	}
	return nil
}

// enforcingComponentHandler returns an enforcingConfig.
type enforcingComponentHandler struct {
	typ        string
	failPolicy bool
}

func (h *enforcingComponentHandler) CanHandle(t string) bool { return t == h.typ }
func (h *enforcingComponentHandler) ToApplicationConfig(_ *Component, _ string) (stack.ApplicationConfig, error) {
	return &enforcingConfig{failPolicy: h.failPolicy}, nil
}

// depWritingPolicyHandler writes a dependency into PolicyResult.
type depWritingPolicyHandler struct {
	from, to string
}

func (h *depWritingPolicyHandler) CanHandle(t string) bool { return t == "dependency" }
func (h *depWritingPolicyHandler) Apply(_ *ApplicationPolicy, _ []string, result *PolicyResult) error {
	result.Dependencies[h.from] = append(result.Dependencies[h.from], h.to)
	return nil
}

// makeApp builds a minimal Application for pipeline tests.
func makeApp(name string, components ...Component) *Application {
	return &Application{
		Metadata: Metadata{Name: name, Namespace: "test"},
		Spec:     ApplicationSpec{Components: components},
	}
}

// makeComponent builds a Component with the given name and type.
func makeComponent(name, typ string) Component {
	return Component{Name: name, Type: typ}
}

// mustPanic asserts that f panics.
func mustPanic(t *testing.T, f func()) {
	t.Helper()
	defer func() {
		if r := recover(); r == nil {
			t.Error("expected panic, got none")
		}
	}()
	f()
}

// --- NewTransformer ---

func TestNewTransformer_Empty(t *testing.T) {
	// Both nil and empty maps are valid.
	tr1 := NewTransformer(nil, nil)
	if tr1.findComponentHandler("any") != nil {
		t.Error("expected nil for unregistered component handler")
	}
	if tr1.findTraitHandler("any") != nil {
		t.Error("expected nil for unregistered trait handler")
	}

	tr2 := NewTransformer(map[string]ComponentHandler{}, map[string]TraitHandler{})
	if tr2.findComponentHandler("any") != nil {
		t.Error("expected nil for unregistered component handler (empty map)")
	}
}

func TestNewTransformer_WithHandlers(t *testing.T) {
	ch := &stubComponentHandler{typ: "webservice"}
	th := &stubTraitHandler{typ: "publish"}

	tr := NewTransformer(
		map[string]ComponentHandler{"webservice": ch},
		map[string]TraitHandler{"publish": th},
	)

	if got := tr.findComponentHandler("webservice"); got != ch {
		t.Errorf("findComponentHandler(webservice) = %v, want %v", got, ch)
	}
	if got := tr.findTraitHandler("publish"); got != th {
		t.Errorf("findTraitHandler(publish) = %v, want %v", got, th)
	}
}

// --- RegisterComponent ---

func TestTransformer_RegisterComponent_OK(t *testing.T) {
	tr := NewTransformer(nil, nil)
	ch := &stubComponentHandler{typ: "worker"}
	tr.RegisterComponent("worker", ch)
	if got := tr.findComponentHandler("worker"); got != ch {
		t.Errorf("findComponentHandler(worker) = %v, want %v", got, ch)
	}
}

func TestTransformer_RegisterComponent_PanicsOnDuplicate(t *testing.T) {
	tr := NewTransformer(nil, nil)
	tr.RegisterComponent("worker", &stubComponentHandler{typ: "worker"})
	mustPanic(t, func() {
		tr.RegisterComponent("worker", &stubComponentHandler{typ: "worker"})
	})
}

func TestTransformer_RegisterComponent_PanicsOnCanHandleMismatch(t *testing.T) {
	tr := NewTransformer(nil, nil)
	mustPanic(t, func() {
		tr.RegisterComponent("worker", &stubComponentHandler{typ: "webservice"})
	})
}

// --- RegisterTrait ---

func TestTransformer_RegisterTrait_OK(t *testing.T) {
	tr := NewTransformer(nil, nil)
	th := &stubTraitHandler{typ: "publish"}
	tr.RegisterTrait("publish", th)
	if got := tr.findTraitHandler("publish"); got != th {
		t.Errorf("findTraitHandler(publish) = %v, want %v", got, th)
	}
}

func TestTransformer_RegisterTrait_PanicsOnDuplicate(t *testing.T) {
	tr := NewTransformer(nil, nil)
	tr.RegisterTrait("publish", &stubTraitHandler{typ: "publish"})
	mustPanic(t, func() {
		tr.RegisterTrait("publish", &stubTraitHandler{typ: "publish"})
	})
}

func TestTransformer_RegisterTrait_PanicsOnCanHandleMismatch(t *testing.T) {
	tr := NewTransformer(nil, nil)
	mustPanic(t, func() {
		tr.RegisterTrait("publish", &stubTraitHandler{typ: "certificate"})
	})
}

// --- RegisterPolicy ---

func TestTransformer_RegisterPolicy(t *testing.T) {
	tr := NewTransformer(nil, nil)
	ph := &stubPolicyHandler{typ: "dependency"}
	tr.RegisterPolicy("dependency", ph)
	if got := tr.findPolicyHandler("dependency"); got != ph {
		t.Errorf("findPolicyHandler(dependency) = %v, want %v", got, ph)
	}
}

func TestTransformer_RegisterPolicy_PanicsOnDuplicate(t *testing.T) {
	tr := NewTransformer(nil, nil)
	tr.RegisterPolicy("dependency", &stubPolicyHandler{typ: "dependency"})
	mustPanic(t, func() {
		tr.RegisterPolicy("dependency", &stubPolicyHandler{typ: "dependency"})
	})
}

func TestTransformer_RegisterPolicy_PanicsOnCanHandleMismatch(t *testing.T) {
	tr := NewTransformer(nil, nil)
	mustPanic(t, func() {
		tr.RegisterPolicy("dependency", &stubPolicyHandler{typ: "placement"})
	})
}

// --- F1: reciprocal collision checks (RegisterComponent/RegisterTrait/RegisterPolicy
// vs their *Lowering counterparts) --------------------------------------------------
//
// RegisterComponentLowering/RegisterTraitLowering/RegisterPolicyLowering already
// panicked when a handler-registered-FIRST type was claimed by a lowering rule
// (TestRegisterComponentLowering_KindClaimedByHandler and friends, lowering_test.go /
// lowering_negative_test.go). What was missing is the REVERSE order: a lowering rule
// registered first, then a dispatchable handler claiming the same type — which
// silently succeeded before this fix, letting the lowering path win the dispatch with
// no registration-time signal. These fixtures exist solely to exercise that direction.

type stubComponentLoweringRule struct{ typ string }

func (r stubComponentLoweringRule) ComponentType() string { return r.typ }
func (r stubComponentLoweringRule) LowerComponent(comp *Component, lctx LoweringContext) (LoweringResult, error) {
	return LoweringResult{Components: []Component{{Name: comp.Name, Type: "webservice", Properties: map[string]any{}}}}, nil
}

type stubTraitLoweringRule struct{ typ string }

func (r stubTraitLoweringRule) TraitType() string { return r.typ }
func (r stubTraitLoweringRule) LowerTrait(trait *Trait, lctx LoweringContext) (LoweringResult, error) {
	return LoweringResult{Traits: []Trait{{Type: "ingress", Properties: map[string]any{}}}}, nil
}

type stubPolicyLoweringRule struct{ typ string }

func (r stubPolicyLoweringRule) PolicyType() string { return r.typ }
func (r stubPolicyLoweringRule) LowerPolicy(pol *ApplicationPolicy, lctx LoweringContext) (LoweringResult, error) {
	return LoweringResult{Policies: []ApplicationPolicy{{Name: pol.Name, Type: "dependency", Properties: map[string]any{}}}}, nil
}

func TestTransformer_RegisterComponent_PanicsIfClaimedByComponentLowering(t *testing.T) {
	tr := NewTransformer(nil, nil)
	tr.RegisterComponentLowering(stubComponentLoweringRule{typ: "widget"})
	mustPanicContaining(t, "RegisterComponentLowering", func() {
		tr.RegisterComponent("widget", &stubComponentHandler{typ: "widget"})
	})
}

func TestTransformer_RegisterTrait_PanicsIfClaimedByTraitLowering(t *testing.T) {
	tr := NewTransformer(nil, nil)
	tr.RegisterTraitLowering(stubTraitLoweringRule{typ: "widget-trait"})
	mustPanicContaining(t, "RegisterTraitLowering", func() {
		tr.RegisterTrait("widget-trait", &stubTraitHandler{typ: "widget-trait"})
	})
}

func TestTransformer_RegisterPolicy_PanicsIfClaimedByPolicyLowering(t *testing.T) {
	tr := NewTransformer(nil, nil)
	tr.RegisterPolicyLowering(stubPolicyLoweringRule{typ: "widget-policy"})
	mustPanicContaining(t, "RegisterPolicyLowering", func() {
		tr.RegisterPolicy("widget-policy", &stubPolicyHandler{typ: "widget-policy"})
	})
}

// --- Pipeline: Transform / TransformWithPolicy ---

func TestTransform_SingleComponent_Flat(t *testing.T) {
	tr := NewTransformer(
		map[string]ComponentHandler{"webservice": &pipelineComponentHandler{typ: "webservice"}},
		nil,
	)
	app := makeApp("myapp", makeComponent("web", "webservice"))
	cluster, err := tr.Transform(app, TransformContext{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cluster == nil {
		t.Fatal("expected non-nil cluster")
	}
	if cluster.Node == nil || cluster.Node.Bundle == nil {
		t.Fatal("expected flat cluster with root bundle")
	}
	if len(cluster.Node.Bundle.Applications) != 1 {
		t.Errorf("expected 1 application in bundle, got %d", len(cluster.Node.Bundle.Applications))
	}
}

// inTier returns c carrying the tier annotation: launcher places no component by
// its type (go-kure/launcher#783), so a test that wants tiers declares them.
func inTier(c Component, tier Tier) Component {
	c.Annotations = map[string]string{TierAnnotationKey(DefaultDomain): string(tier)}
	return c
}

func TestTransform_MultiTier_Hierarchical(t *testing.T) {
	tr := NewTransformer(
		map[string]ComponentHandler{
			"webservice": &pipelineComponentHandler{typ: "webservice"},
			"daemonset":  &pipelineComponentHandler{typ: "daemonset"},
		},
		nil,
	)
	app := makeApp("myapp",
		inTier(makeComponent("web", "webservice"), TierApps),
		inTier(makeComponent("log", "daemonset"), TierInfra),
	)
	cluster, err := tr.Transform(app, TransformContext{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cluster.Node == nil || cluster.Node.Bundle == nil {
		t.Fatal("expected umbrella bundle at root")
	}
	if !cluster.Node.Bundle.IsUmbrella() {
		t.Error("expected umbrella bundle for multi-tier app")
	}
	if len(cluster.Node.Bundle.Children) != 2 {
		t.Errorf("expected 2 tier children, got %d", len(cluster.Node.Bundle.Children))
	}
}

// TestTransform_MultiTier_UmbrellaHasNoWait pins that the tier umbrella leaves
// Wait unset: launcher sets no delivery field on a bundle, the umbrella
// included (go-kure/launcher#781). How the umbrella waits on its children is
// the consumer's to decide.
func TestTransform_MultiTier_UmbrellaHasNoWait(t *testing.T) {
	tr := NewTransformer(
		map[string]ComponentHandler{
			"webservice": &pipelineComponentHandler{typ: "webservice"},
			"daemonset":  &pipelineComponentHandler{typ: "daemonset"},
		},
		nil,
	)
	app := makeApp("myapp",
		inTier(makeComponent("web", "webservice"), TierApps),
		inTier(makeComponent("log", "daemonset"), TierInfra),
	)
	cluster, err := tr.Transform(app, TransformContext{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	umbrella := cluster.Node.Bundle
	if umbrella == nil || !umbrella.IsUmbrella() {
		t.Fatal("expected umbrella bundle at root")
	}
	if umbrella.Wait != nil {
		t.Errorf("umbrella Wait = %v, want nil: launcher sets no delivery field", *umbrella.Wait)
	}
}

func TestTransform_MultiTier_TierBundlesOrdered(t *testing.T) {
	// go-kure/launcher#575: without a dependency policy, each tier bundle must
	// still depend on the populated tier before it, skipping an empty tier. The
	// tiers are declared: none comes from a component's Component Kind (go-kure/launcher#783).
	tr := NewTransformer(
		map[string]ComponentHandler{
			"webservice": &pipelineComponentHandler{typ: "webservice"},
			"daemonset":  &pipelineComponentHandler{typ: "daemonset"},
			"postgresql": &pipelineComponentHandler{typ: "postgresql"},
		},
		nil,
	)
	tests := []struct {
		name       string
		components []Component
		want       map[string][]string // tier bundle -> the bundles it depends on
	}{
		{
			name: "three tiers",
			components: []Component{
				inTier(makeComponent("web", "webservice"), TierApps),
				inTier(makeComponent("db", "postgresql"), TierServices),
				inTier(makeComponent("log", "daemonset"), TierInfra),
			},
			want: map[string][]string{
				"myapp-infra":    nil,
				"myapp-services": {"myapp-infra"},
				"myapp-apps":     {"myapp-services"},
			},
		},
		{
			name: "empty services tier",
			components: []Component{
				inTier(makeComponent("web", "webservice"), TierApps),
				inTier(makeComponent("log", "daemonset"), TierInfra),
			},
			want: map[string][]string{
				"myapp-infra": nil,
				"myapp-apps":  {"myapp-infra"},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cluster, err := tr.Transform(makeApp("myapp", tt.components...), TransformContext{})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			children := cluster.Node.Bundle.Children
			if len(children) != len(tt.want) {
				t.Fatalf("got %d tier bundles, want %d", len(children), len(tt.want))
			}
			for _, b := range children {
				want, ok := tt.want[b.Name]
				if !ok {
					t.Errorf("unexpected tier bundle %q", b.Name)
					continue
				}
				var got []string
				for _, dep := range b.DependsOn {
					got = append(got, dep.Name)
				}
				if !slices.Equal(got, want) {
					t.Errorf("%s dependsOn = %v, want %v", b.Name, got, want)
				}
			}
		})
	}
}

// TestTransform_DependencyPolicy_OrderedGroups pins that a dependency rule gives
// one application bundle with ordered groups, not one bundle per component
// (go-kure/launcher#783).
func TestTransform_DependencyPolicy_OrderedGroups(t *testing.T) {
	tr := NewTransformer(
		map[string]ComponentHandler{
			"webservice": &pipelineComponentHandler{typ: "webservice"},
			"postgresql": &pipelineComponentHandler{typ: "postgresql"},
		},
		nil,
	)
	tr.RegisterPolicy("dependency", &depWritingPolicyHandler{from: "web", to: "db"})

	app := &Application{
		Metadata: Metadata{Name: "myapp", Namespace: "test"},
		Spec: ApplicationSpec{
			Components: []Component{
				makeComponent("web", "webservice"),
				makeComponent("db", "postgresql"),
			},
			Policies: []ApplicationPolicy{
				{Name: "order", Type: "dependency"},
			},
		},
	}
	cluster, result, err := tr.TransformWithPolicy(app, TransformContext{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !result.HasDependencies() {
		t.Error("expected PolicyResult to have dependencies")
	}
	if cluster.Node == nil || cluster.Node.Bundle == nil {
		t.Fatal("expected the application bundle at the root node")
	}
	if len(cluster.Node.Children) != 0 {
		t.Errorf("expected no child node, got %d", len(cluster.Node.Children))
	}
	root := cluster.Node.Bundle
	if root.Name != "myapp" || len(root.Applications) != 0 || len(root.Children) != 2 {
		t.Fatalf("root bundle %q has %d applications and %d groups, want myapp with none and 2", root.Name, len(root.Applications), len(root.Children))
	}
	first, second := root.Children[0], root.Children[1]
	if first.Name != "myapp-00" || len(first.Applications) != 1 || first.Applications[0].Name != "db" || len(first.DependsOn) != 0 {
		t.Errorf("first group = %q %v dependsOn %v, want myapp-00 holding db and depending on nothing", first.Name, first.Applications, first.DependsOn)
	}
	if second.Name != "myapp-01" || len(second.Applications) != 1 || second.Applications[0].Name != "web" || len(second.DependsOn) != 1 || second.DependsOn[0] != first {
		t.Errorf("second group = %q %v dependsOn %v, want myapp-01 holding web and depending on myapp-00", second.Name, second.Applications, second.DependsOn)
	}
}

func TestTransform_NoComponentHandler(t *testing.T) {
	tr := NewTransformer(nil, nil)
	app := makeApp("myapp", makeComponent("web", "webservice"))
	_, err := tr.Transform(app, TransformContext{})
	if err == nil {
		t.Fatal("expected error for missing handler")
	}
	var te *TransformError
	if !errors.As(err, &te) {
		t.Errorf("expected TransformError, got %T: %v", err, err)
	}
}

func TestTransform_NoTraitHandler(t *testing.T) {
	tr := NewTransformer(
		map[string]ComponentHandler{"webservice": &pipelineComponentHandler{typ: "webservice"}},
		nil,
	)
	comp := Component{
		Name:   "web",
		Type:   "webservice",
		Traits: []Trait{{Type: "publish", Properties: map[string]any{}}},
	}
	app := makeApp("myapp", comp)
	_, err := tr.Transform(app, TransformContext{})
	if err == nil {
		t.Fatal("expected error for missing trait handler")
	}
	var te *TransformError
	if !errors.As(err, &te) {
		t.Errorf("expected TransformError, got %T: %v", err, err)
	}
}

func TestTransform_PolicyViolation(t *testing.T) {
	tr := NewTransformer(
		map[string]ComponentHandler{
			"webservice": &enforcingComponentHandler{typ: "webservice", failPolicy: true},
		},
		nil,
	)
	app := makeApp("myapp", makeComponent("web", "webservice"))
	_, err := tr.Transform(app, TransformContext{})
	if err == nil {
		t.Fatal("expected ViolationError")
	}
	var ve *ViolationError
	if !errors.As(err, &ve) {
		t.Errorf("expected ViolationError, got %T: %v", err, err)
	}
}

func TestTransformWithPolicy_ReturnsPolicyResult(t *testing.T) {
	tr := NewTransformer(
		map[string]ComponentHandler{"webservice": &pipelineComponentHandler{typ: "webservice"}},
		nil,
	)
	app := makeApp("myapp", makeComponent("web", "webservice"))
	_, result, err := tr.TransformWithPolicy(app, TransformContext{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result == nil {
		t.Fatal("expected non-nil PolicyResult")
	}
}

func TestTransform_NilPolicyNormalized(t *testing.T) {
	tr := NewTransformer(
		map[string]ComponentHandler{"webservice": &pipelineComponentHandler{typ: "webservice"}},
		nil,
	)
	app := makeApp("myapp", makeComponent("web", "webservice"))
	// A nil TransformContext.Policy must not panic — normalized to NoopPolicy.
	_, err := tr.Transform(app, TransformContext{Policy: nil})
	if err != nil {
		t.Fatalf("unexpected error with nil policy: %v", err)
	}
}

// constrainedPolicy is an EnvironmentPolicy stub with configurable capability constraints.
type constrainedPolicy struct {
	NoopPolicy
	forbidden []string
	allowed   []string
	required  []string
}

func (p *constrainedPolicy) ForbiddenCapabilities() []string { return p.forbidden }
func (p *constrainedPolicy) AllowedCapabilities() []string   { return p.allowed }
func (p *constrainedPolicy) RequiredCapabilities() []string  { return p.required }

func TestTransform_CapabilityConstraint_Forbidden(t *testing.T) {
	tr := NewTransformer(
		map[string]ComponentHandler{"webservice": &pipelineComponentHandler{typ: "webservice"}},
		map[string]TraitHandler{"publish": &stubTraitHandler{typ: "publish"}},
	)
	comp := Component{
		Name:   "web",
		Type:   "webservice",
		Traits: []Trait{{Type: "publish", Properties: map[string]any{}}},
	}
	app := makeApp("myapp", comp)
	policy := &constrainedPolicy{forbidden: []string{"publish"}}
	_, err := tr.Transform(app, TransformContext{Policy: policy})
	if err == nil {
		t.Fatal("expected ViolationError for forbidden capability")
	}
	var ve *ViolationError
	if !errors.As(err, &ve) {
		t.Errorf("expected ViolationError, got %T: %v", err, err)
	}
}

func TestTransform_CapabilityConstraint_NotInAllowedList(t *testing.T) {
	tr := NewTransformer(
		map[string]ComponentHandler{"webservice": &pipelineComponentHandler{typ: "webservice"}},
		map[string]TraitHandler{"publish": &stubTraitHandler{typ: "publish"}},
	)
	comp := Component{
		Name:   "web",
		Type:   "webservice",
		Traits: []Trait{{Type: "publish", Properties: map[string]any{}}},
	}
	app := makeApp("myapp", comp)
	policy := &constrainedPolicy{allowed: []string{"ingress"}} // "publish" not in list
	_, err := tr.Transform(app, TransformContext{Policy: policy})
	if err == nil {
		t.Fatal("expected ViolationError for capability not in allowed list")
	}
	var ve *ViolationError
	if !errors.As(err, &ve) {
		t.Errorf("expected ViolationError, got %T: %v", err, err)
	}
}

func TestTransform_CapabilityConstraint_RequiredMissing(t *testing.T) {
	tr := NewTransformer(
		map[string]ComponentHandler{"webservice": &pipelineComponentHandler{typ: "webservice"}},
		nil,
	)
	app := makeApp("myapp", makeComponent("web", "webservice")) // no traits
	policy := &constrainedPolicy{required: []string{"ingress"}}
	_, err := tr.Transform(app, TransformContext{Policy: policy})
	if err == nil {
		t.Fatal("expected ViolationError for missing required capability")
	}
	var ve *ViolationError
	if !errors.As(err, &ve) {
		t.Errorf("expected ViolationError, got %T: %v", err, err)
	}
}

// --- find* with no match ---

func TestTransformer_FindHandler_NoMatch(t *testing.T) {
	tr := NewTransformer(nil, nil)
	if got := tr.findComponentHandler("unknown"); got != nil {
		t.Errorf("findComponentHandler(unknown) = %v, want nil", got)
	}
	if got := tr.findTraitHandler("unknown"); got != nil {
		t.Errorf("findTraitHandler(unknown) = %v, want nil", got)
	}
	if got := tr.findPolicyHandler("unknown"); got != nil {
		t.Errorf("findPolicyHandler(unknown) = %v, want nil", got)
	}
}
