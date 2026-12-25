package oam

import (
	"errors"
	"reflect"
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

type capAwareHandler struct {
	stubTraitHandler
}

func (h *capAwareHandler) CapabilityRequired() bool { return true }

type capAwareWithVAD struct {
	stubTraitHandler
}

func (h *capAwareWithVAD) CapabilityRequired() bool { return true }
func (h *capAwareWithVAD) ValidateAndApplyDefaults(rendering map[string]any) (map[string]any, error) {
	return rendering, nil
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

// capAwarePipelineHandler is a CapabilityAware+ValidateAndApplyDefaults trait handler.
type capAwarePipelineHandler struct{ typ string }

func (h *capAwarePipelineHandler) CanHandle(t string) bool  { return t == h.typ }
func (h *capAwarePipelineHandler) CapabilityRequired() bool { return true }
func (h *capAwarePipelineHandler) Apply(_ *Trait, _ *stack.Application, _ *stack.Bundle) error {
	return nil
}
func (h *capAwarePipelineHandler) ValidateAndApplyDefaults(r map[string]any) (map[string]any, error) {
	return r, nil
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

func TestNewTransformer_PanicsIfPreloadedCapabilityAwareWithoutVAD(t *testing.T) {
	mustPanic(t, func() {
		NewTransformer(nil, map[string]TraitHandler{
			"ingress": &capAwareHandler{stubTraitHandler{typ: "ingress"}},
		})
	})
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

func TestTransformer_RegisterTrait_PanicsIfCapabilityAwareWithoutVAD(t *testing.T) {
	tr := NewTransformer(nil, nil)
	mustPanic(t, func() {
		tr.RegisterTrait("ingress", &capAwareHandler{stubTraitHandler{typ: "ingress"}})
	})
}

func TestTransformer_RegisterTrait_CapabilityAwareWithVAD_OK(t *testing.T) {
	tr := NewTransformer(nil, nil)
	th := &capAwareWithVAD{stubTraitHandler{typ: "ingress"}}
	tr.RegisterTrait("ingress", th)
	if got := tr.findTraitHandler("ingress"); got != th {
		t.Errorf("findTraitHandler(ingress) = %v, want %v", got, th)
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

// --- Pipeline: resolveCapability / buildCapabilityKey ---

func TestResolveCapability_NoCapabilities(t *testing.T) {
	trait := Trait{Type: "publish", Properties: map[string]any{"port": 80}}
	got, _, _ := resolveCapability(trait, nil, nil)
	if got.Properties["port"] != 80 {
		t.Errorf("expected port 80, got %v", got.Properties["port"])
	}
	if len(got.Properties) != 1 {
		t.Errorf("expected 1 property, got %d", len(got.Properties))
	}
}

func TestResolveCapability_MergesRendering(t *testing.T) {
	caps := map[string]CapabilityBinding{
		"ingress": {Rendering: map[string]any{"host": "example.com", "tls": true}},
	}
	// OAM inline value takes precedence.
	trait := Trait{Type: "ingress", Properties: map[string]any{"host": "override.com"}}
	got, _, _ := resolveCapability(trait, caps, nil)
	if got.Properties["host"] != "override.com" {
		t.Errorf("expected OAM value to win: got %v", got.Properties["host"])
	}
	if got.Properties["tls"] != true {
		t.Errorf("expected rendering value to be merged: got %v", got.Properties["tls"])
	}
}

func TestBuildCapabilityKey_Scoped(t *testing.T) {
	trait := Trait{Type: "ingress", Properties: map[string]any{"scope": "internal"}}
	if got := buildCapabilityKey(trait); got != "ingress.internal" {
		t.Errorf("buildCapabilityKey = %q, want %q", got, "ingress.internal")
	}
}

func TestBuildCapabilityKey_Bare(t *testing.T) {
	trait := Trait{Type: "ingress", Properties: map[string]any{}}
	if got := buildCapabilityKey(trait); got != "ingress" {
		t.Errorf("buildCapabilityKey = %q, want %q", got, "ingress")
	}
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

func TestTransform_CapabilityMissing(t *testing.T) {
	tr := NewTransformer(
		map[string]ComponentHandler{"webservice": &pipelineComponentHandler{typ: "webservice"}},
		map[string]TraitHandler{"ingress": &capAwarePipelineHandler{typ: "ingress"}},
	)
	comp := Component{
		Name:   "web",
		Type:   "webservice",
		Traits: []Trait{{Type: "ingress", Properties: map[string]any{}}},
	}
	app := makeApp("myapp", comp)
	_, err := tr.Transform(app, TransformContext{}) // no capabilities
	if err == nil {
		t.Fatal("expected error for missing capability")
	}
	if !errors.Is(err, ErrMissingCapability) {
		t.Errorf("expected ErrMissingCapability in chain, got: %v", err)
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

// --- Pipeline: PolicyResult.ConsumedCapabilities (go-kure/launcher#290) ---

func TestConsumedCapabilities_DispatchPath(t *testing.T) {
	tr := NewTransformer(
		map[string]ComponentHandler{"webservice": &pipelineComponentHandler{typ: "webservice"}},
		map[string]TraitHandler{"endpoint": &capAwarePipelineHandler{typ: "endpoint"}},
	)
	comp := Component{
		Name:   "web",
		Type:   "webservice",
		Traits: []Trait{{Type: "endpoint", Properties: map[string]any{}}},
	}
	app := makeApp("myapp", comp)
	ctx := TransformContext{
		Capabilities: map[string]CapabilityBinding{
			"endpoint": {Rendering: map[string]any{"host": "example.com"}},
		},
	}
	_, result, err := tr.TransformWithPolicy(app, ctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := result.ConsumedCapabilities; len(got) != 1 || got[0] != "endpoint" {
		t.Errorf("expected ConsumedCapabilities = [endpoint], got %v", got)
	}
}

func TestConsumedCapabilities_ScopedKey(t *testing.T) {
	tr := NewTransformer(
		map[string]ComponentHandler{"webservice": &pipelineComponentHandler{typ: "webservice"}},
		map[string]TraitHandler{"endpoint": &capAwarePipelineHandler{typ: "endpoint"}},
	)
	comp := Component{
		Name:   "web",
		Type:   "webservice",
		Traits: []Trait{{Type: "endpoint", Properties: map[string]any{"scope": "internal"}}},
	}
	app := makeApp("myapp", comp)
	ctx := TransformContext{
		Capabilities: map[string]CapabilityBinding{
			// Both keys present simultaneously: proves scoped-before-bare precedence,
			// not just presence (a scoped-only map couldn't distinguish the two).
			"endpoint.internal": {Rendering: map[string]any{"host": "internal.example.com"}},
			"endpoint":          {Rendering: map[string]any{"host": "example.com"}},
		},
	}
	_, result, err := tr.TransformWithPolicy(app, ctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := result.ConsumedCapabilities; len(got) != 1 || got[0] != "endpoint.internal" {
		t.Errorf("expected ConsumedCapabilities = [endpoint.internal], got %v", got)
	}
}

func TestConsumedCapabilities_EmptyRendering_StillCounted(t *testing.T) {
	tr := NewTransformer(
		map[string]ComponentHandler{"webservice": &pipelineComponentHandler{typ: "webservice"}},
		map[string]TraitHandler{"endpoint": &capAwarePipelineHandler{typ: "endpoint"}},
	)
	comp := Component{
		Name:   "web",
		Type:   "webservice",
		Traits: []Trait{{Type: "endpoint", Properties: map[string]any{}}},
	}
	app := makeApp("myapp", comp)
	ctx := TransformContext{
		Capabilities: map[string]CapabilityBinding{
			"endpoint": {}, // no Rendering: match, not merge, still counts
		},
	}
	_, result, err := tr.TransformWithPolicy(app, ctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := result.ConsumedCapabilities; len(got) != 1 || got[0] != "endpoint" {
		t.Errorf("expected ConsumedCapabilities = [endpoint], got %v", got)
	}
}

func TestConsumedCapabilities_NoMatch_NotReported(t *testing.T) {
	// stubTraitHandler, not CapabilityAware: applyTraits never early-returns
	// ErrMissingCapability, so a clean "no match, no error" result is reachable.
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
	ctx := TransformContext{
		Capabilities: map[string]CapabilityBinding{
			"other": {Rendering: map[string]any{"x": "y"}},
		},
	}
	_, result, err := tr.TransformWithPolicy(app, ctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(result.ConsumedCapabilities) != 0 {
		t.Errorf("expected no consumed capabilities, got %v", result.ConsumedCapabilities)
	}
}

func TestConsumedCapabilities_Deduped(t *testing.T) {
	tr := NewTransformer(
		map[string]ComponentHandler{"webservice": &pipelineComponentHandler{typ: "webservice"}},
		map[string]TraitHandler{"endpoint": &capAwarePipelineHandler{typ: "endpoint"}},
	)
	comp1 := Component{Name: "web1", Type: "webservice", Traits: []Trait{{Type: "endpoint", Properties: map[string]any{}}}}
	comp2 := Component{Name: "web2", Type: "webservice", Traits: []Trait{{Type: "endpoint", Properties: map[string]any{}}}}
	app := makeApp("myapp", comp1, comp2)
	ctx := TransformContext{
		Capabilities: map[string]CapabilityBinding{
			"endpoint": {Rendering: map[string]any{"host": "example.com"}},
		},
	}
	_, result, err := tr.TransformWithPolicy(app, ctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := result.ConsumedCapabilities; len(got) != 1 || got[0] != "endpoint" {
		t.Errorf("expected deduped ConsumedCapabilities = [endpoint], got %v", got)
	}
}

func TestConsumedCapabilities_Sorted(t *testing.T) {
	tr := NewTransformer(
		map[string]ComponentHandler{"webservice": &pipelineComponentHandler{typ: "webservice"}},
		map[string]TraitHandler{
			"zeta":  &capAwarePipelineHandler{typ: "zeta"},
			"alpha": &capAwarePipelineHandler{typ: "alpha"},
			"mid":   &capAwarePipelineHandler{typ: "mid"},
		},
	)
	comp1 := Component{Name: "c1", Type: "webservice", Traits: []Trait{{Type: "zeta", Properties: map[string]any{}}}}
	comp2 := Component{Name: "c2", Type: "webservice", Traits: []Trait{{Type: "alpha", Properties: map[string]any{}}}}
	comp3 := Component{Name: "c3", Type: "webservice", Traits: []Trait{{Type: "mid", Properties: map[string]any{}}}}
	app := makeApp("myapp", comp1, comp2, comp3)
	ctx := TransformContext{
		Capabilities: map[string]CapabilityBinding{
			"zeta":  {Rendering: map[string]any{"x": "1"}},
			"alpha": {Rendering: map[string]any{"x": "1"}},
			"mid":   {Rendering: map[string]any{"x": "1"}},
		},
	}
	_, result, err := tr.TransformWithPolicy(app, ctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []string{"alpha", "mid", "zeta"}
	got := result.ConsumedCapabilities
	if len(got) != len(want) {
		t.Fatalf("expected %d keys, got %d: %v", len(want), len(got), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("expected sorted ConsumedCapabilities %v, got %v", want, got)
			break
		}
	}
}

func TestConsumedCapabilities_EmptyCapabilities_NoPanic(t *testing.T) {
	// stubTraitHandler, ctx.Capabilities unset: exercises resolveCapability's
	// len(capabilities) == 0 early return through the full pipeline.
	tr := NewTransformer(
		map[string]ComponentHandler{"webservice": &pipelineComponentHandler{typ: "webservice"}},
		map[string]TraitHandler{"publish": &stubTraitHandler{typ: "publish"}},
	)
	comp := Component{Name: "web", Type: "webservice", Traits: []Trait{{Type: "publish", Properties: map[string]any{}}}}
	app := makeApp("myapp", comp)
	_, result, err := tr.TransformWithPolicy(app, TransformContext{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(result.ConsumedCapabilities) != 0 {
		t.Errorf("expected no consumed capabilities, got %v", result.ConsumedCapabilities)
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

// --- EvaluateProfile ---

type errVADHandler struct {
	stubTraitHandler
	err error
	out map[string]any
}

func (h *errVADHandler) CapabilityRequired() bool { return true }
func (h *errVADHandler) ValidateAndApplyDefaults(rendering map[string]any) (map[string]any, error) {
	if h.err != nil {
		return nil, h.err
	}
	if h.out != nil {
		return h.out, nil
	}
	return rendering, nil
}

func TestEvaluateProfile_NilProfile(t *testing.T) {
	tr := NewTransformer(nil, nil)
	got, err := tr.EvaluateProfile(nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != nil {
		t.Errorf("expected nil for nil profile, got %v", got)
	}
}

func TestEvaluateProfile_EmptyCapabilities(t *testing.T) {
	tr := NewTransformer(nil, nil)
	profile := &ClusterProfile{Metadata: ClusterProfileMetadata{Name: "test"}}
	got, err := tr.EvaluateProfile(profile)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != profile {
		t.Error("expected same pointer for profile with no capabilities")
	}
}

func TestEvaluateProfile_UnknownCapability_Passthrough(t *testing.T) {
	tr := NewTransformer(nil, nil)
	profile := &ClusterProfile{
		Spec: ClusterProfileSpec{
			Capabilities: map[string]CapabilityBinding{
				"unknown-trait": {Rendering: map[string]any{"x": "y"}},
			},
		},
	}
	got, err := tr.EvaluateProfile(profile)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.Spec.Capabilities["unknown-trait"].Rendering["x"] != "y" {
		t.Error("unknown capability rendering should pass through unchanged")
	}
}

func TestEvaluateProfile_GitopsEnginePreserved(t *testing.T) {
	tr := NewTransformer(nil, nil)
	// Must include at least one capability so EvaluateProfile reaches the spec-rebuild
	// path (it returns early when Capabilities is empty, which would not catch the bug).
	profile := &ClusterProfile{
		Metadata: ClusterProfileMetadata{Name: "test"},
		Spec: ClusterProfileSpec{
			GitopsEngine: "fluxcd",
			Capabilities: map[string]CapabilityBinding{
				"unknown-cap": {Rendering: map[string]any{"k": "v"}},
			},
		},
	}
	got, err := tr.EvaluateProfile(profile)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.Spec.GitopsEngine != "fluxcd" {
		t.Errorf("GitopsEngine = %q, want %q", got.Spec.GitopsEngine, "fluxcd")
	}
}

func TestEvaluateProfile_NonVADHandler_Passthrough(t *testing.T) {
	// A plain TraitHandler (no CapabilityAware, no ValidateAndApplyDefaults)
	// is registered successfully; EvaluateProfile must pass its rendering through.
	tr := NewTransformer(nil, map[string]TraitHandler{
		"publish": &stubTraitHandler{typ: "publish"},
	})
	profile := &ClusterProfile{
		Spec: ClusterProfileSpec{
			Capabilities: map[string]CapabilityBinding{
				"publish": {Rendering: map[string]any{"controllerType": "ingress"}},
			},
		},
	}
	got, err := tr.EvaluateProfile(profile)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.Spec.Capabilities["publish"].Rendering["controllerType"] != "ingress" {
		t.Error("non-VAD handler should pass rendering through unchanged")
	}
}

func TestEvaluateProfile_ValidCapability_AppliesDefaults(t *testing.T) {
	enriched := map[string]any{"controllerType": "ingress", "ingressClassName": "nginx"}
	handler := &errVADHandler{stubTraitHandler: stubTraitHandler{typ: "publish"}, out: enriched}
	tr := NewTransformer(nil, map[string]TraitHandler{"publish": handler})
	profile := &ClusterProfile{
		Spec: ClusterProfileSpec{
			Capabilities: map[string]CapabilityBinding{
				"publish": {Rendering: map[string]any{"controllerType": "ingress"}},
			},
		},
	}
	got, err := tr.EvaluateProfile(profile)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.Spec.Capabilities["publish"].Rendering["ingressClassName"] != "nginx" {
		t.Error("expected enriched rendering from VAD handler")
	}
}

func TestEvaluateProfile_InvalidCapability_ReturnsError(t *testing.T) {
	handler := &errVADHandler{stubTraitHandler: stubTraitHandler{typ: "publish"}, err: errors.New("bad rendering")}
	tr := NewTransformer(nil, map[string]TraitHandler{"publish": handler})
	profile := &ClusterProfile{
		Spec: ClusterProfileSpec{
			Capabilities: map[string]CapabilityBinding{
				"publish": {Rendering: map[string]any{"controllerType": "unknown"}},
			},
		},
	}
	_, err := tr.EvaluateProfile(profile)
	if err == nil {
		t.Fatal("expected error for invalid capability rendering")
	}
	var te *TransformError
	if !errors.As(err, &te) {
		t.Errorf("expected TransformError, got %T: %v", err, err)
	}
}

func TestEvaluateProfile_ScopedKey(t *testing.T) {
	enriched := map[string]any{"controllerType": "ingress", "ingressClassName": "traefik"}
	handler := &errVADHandler{stubTraitHandler: stubTraitHandler{typ: "publish"}, out: enriched}
	tr := NewTransformer(nil, map[string]TraitHandler{"publish": handler})
	profile := &ClusterProfile{
		Spec: ClusterProfileSpec{
			Capabilities: map[string]CapabilityBinding{
				"publish.prod": {Rendering: map[string]any{"controllerType": "ingress"}},
			},
		},
	}
	got, err := tr.EvaluateProfile(profile)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.Spec.Capabilities["publish.prod"].Rendering["ingressClassName"] != "traefik" {
		t.Error("scoped key should resolve to base type and call VAD handler")
	}
}

// --- CapabilityDefinition tests ---

func TestTransformer_CapabilityValidated(t *testing.T) {
	tr := NewTransformer(nil, nil)
	tr.RegisterTrait("handler", &markingVADHandler{stubTraitHandler: stubTraitHandler{typ: "handler"}})
	tr.RegisterTraitLowering(markingVADLoweringRule{typ: "rule"})
	tr.RegisterTrait("handler-plain", &stubTraitHandler{typ: "handler-plain"})
	tr.RegisterTrait("handler-plain-def", &stubTraitHandler{typ: "handler-plain-def"})
	tr.RegisterTraitLowering(plainLoweringRule{typ: "rule-plain"})
	tr.RegisterBuiltinTrait("builtin-def", &stubTraitHandler{typ: "builtin-def"})
	tr.SetCapabilityDefs(map[string]*CapabilityDefinition{
		"definition":        capDefFixture("definition"),
		"handler-plain-def": capDefFixture("handler-plain-def"),
		"builtin-def":       capDefFixture("builtin-def"),
	})

	// Every type here is one outcome of capabilityValidators. For each rendering,
	// CapabilityValidated must agree with whether EvaluateProfile refused it or
	// changed it: a validator that acts is a validated type, and one that does not
	// is a pass-through.
	tests := []struct {
		name      string
		typeName  string
		rendering map[string]any
		want      bool
		wantError bool
	}{
		{"handler with VAD", "handler", map[string]any{"anything": "accepted"}, true, false},
		{"rule with VAD", "rule", map[string]any{"anything": "accepted"}, true, false},
		{"definition only, valid", "definition", map[string]any{"timeout": float64(30)}, true, false},
		{"definition only, invalid", "definition", map[string]any{"mode": "custom"}, true, true},
		{"handler without VAD, with definition, valid", "handler-plain-def", map[string]any{"timeout": float64(30)}, true, false},
		{"handler without VAD, with definition, invalid", "handler-plain-def", map[string]any{"mode": "custom"}, true, true},
		{"handler without VAD, no definition", "handler-plain", map[string]any{"anything": "passed through"}, false, false},
		{"rule without VAD, no definition", "rule-plain", map[string]any{"anything": "passed through"}, false, false},
		{"built-in with definition", "builtin-def", map[string]any{"mode": "custom"}, false, false},
		{"unknown", "unknown", map[string]any{"anything": "passed through"}, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			profile := &ClusterProfile{Spec: ClusterProfileSpec{
				Capabilities: map[string]CapabilityBinding{
					tt.typeName: {Rendering: tt.rendering},
				},
			}}
			evaluated, err := tr.EvaluateProfile(profile)
			if (err != nil) != tt.wantError {
				t.Fatalf("EvaluateProfile() error = %v, wantError %t", err, tt.wantError)
			}
			if got := tr.CapabilityValidated(tt.typeName); got != tt.want {
				t.Errorf("CapabilityValidated(%q) = %t, want %t", tt.typeName, got, tt.want)
			}
			acted := err != nil || !reflect.DeepEqual(evaluated.Spec.Capabilities[tt.typeName].Rendering, tt.rendering)
			if acted != tt.want {
				t.Errorf("EvaluateProfile refused or changed the rendering = %t, but CapabilityValidated = %t", acted, tt.want)
			}
		})
	}
}

// TestTransformer_CapabilityValidated_DefinitionDefaults pins what a definition does to
// a rendering that passes, for a type with no handler or rule: its default is applied.
func TestTransformer_CapabilityValidated_DefinitionDefaults(t *testing.T) {
	tr := NewTransformer(nil, nil)
	tr.SetCapabilityDefs(map[string]*CapabilityDefinition{"definition": capDefFixture("definition")})
	profile := &ClusterProfile{Spec: ClusterProfileSpec{Capabilities: map[string]CapabilityBinding{
		"definition": {Rendering: map[string]any{"timeout": float64(30)}},
	}}}
	got, err := tr.EvaluateProfile(profile)
	if err != nil {
		t.Fatalf("EvaluateProfile() valid definition rendering: %v", err)
	}
	if mode := got.Spec.Capabilities["definition"].Rendering["mode"]; mode != "auto" {
		t.Errorf("definition schema default mode = %v, want auto", mode)
	}
}

// plainLoweringRule is a TraitLoweringRule that does not implement ValidateAndApplyDefaults.
type plainLoweringRule struct{ typ string }

func (r plainLoweringRule) TraitType() string { return r.typ }
func (r plainLoweringRule) LowerTrait(trait *Trait, lctx LoweringContext) (LoweringResult, error) {
	return LoweringResult{Traits: []Trait{{Type: "ingress", Properties: map[string]any{}}}}, nil
}

// withValidatedMarker returns a copy of rendering with "validated" set, so a test can
// see that a ValidateAndApplyDefaults implementation ran.
func withValidatedMarker(rendering map[string]any) map[string]any {
	out := make(map[string]any, len(rendering)+1)
	for k, v := range rendering {
		out[k] = v
	}
	out["validated"] = true
	return out
}

// markingVADHandler accepts any rendering and marks the one it validated.
type markingVADHandler struct{ stubTraitHandler }

func (h *markingVADHandler) CapabilityRequired() bool { return false }
func (h *markingVADHandler) ValidateAndApplyDefaults(r map[string]any) (map[string]any, error) {
	return withValidatedMarker(r), nil
}

// markingVADLoweringRule is the trait-lowering-rule counterpart of markingVADHandler.
type markingVADLoweringRule struct{ typ string }

func (r markingVADLoweringRule) TraitType() string { return r.typ }
func (r markingVADLoweringRule) LowerTrait(trait *Trait, lctx LoweringContext) (LoweringResult, error) {
	return LoweringResult{Traits: []Trait{{Type: "ingress", Properties: map[string]any{}}}}, nil
}
func (r markingVADLoweringRule) ValidateAndApplyDefaults(rendering map[string]any) (map[string]any, error) {
	return withValidatedMarker(rendering), nil
}

// customVADHandler is a trait handler for test custom types that accepts any rendering.
type customVADHandler struct{ stubTraitHandler }

func (h *customVADHandler) CapabilityRequired() bool { return false }
func (h *customVADHandler) ValidateAndApplyDefaults(r map[string]any) (map[string]any, error) {
	return r, nil
}

// capDefFixture returns a CapabilityDefinition with one required integer property.
func capDefFixture(traitType string) *CapabilityDefinition {
	return &CapabilityDefinition{
		APIVersion: "launcher.gokure.dev/v1alpha1",
		Kind:       "CapabilityDefinition",
		Metadata:   Metadata{Name: traitType},
		Spec: CapabilityDefSpec{
			Rendering: CapabilityRenderingSchema{
				Properties: map[string]PropertySchema{
					"timeout": {Type: "integer", Required: true},
					"mode":    {Type: "string", Default: "auto"},
				},
			},
		},
	}
}

func TestEvaluateProfile_CapabilityDefinition_AppliesSchemaBeforeVAD(t *testing.T) {
	// Custom trait registered via RegisterTrait; definition loaded; valid rendering.
	// The definition applies a default for "mode", so VAD should receive it.
	tr := NewTransformer(nil, nil)
	tr.RegisterTrait("custom", &customVADHandler{stubTraitHandler: stubTraitHandler{typ: "custom"}})
	tr.SetCapabilityDefs(map[string]*CapabilityDefinition{"custom": capDefFixture("custom")})

	profile := &ClusterProfile{
		Spec: ClusterProfileSpec{
			Capabilities: map[string]CapabilityBinding{
				"custom": {Rendering: map[string]any{"timeout": float64(30)}},
			},
		},
	}
	got, err := tr.EvaluateProfile(profile)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// "mode" default should have been applied.
	if got.Spec.Capabilities["custom"].Rendering["mode"] != "auto" {
		t.Errorf("mode = %v, want %q", got.Spec.Capabilities["custom"].Rendering["mode"], "auto")
	}
}

func TestEvaluateProfile_CapabilityDefinition_SchemaViolationReturnsError(t *testing.T) {
	tr := NewTransformer(nil, nil)
	tr.RegisterTrait("custom", &customVADHandler{stubTraitHandler: stubTraitHandler{typ: "custom"}})
	tr.SetCapabilityDefs(map[string]*CapabilityDefinition{"custom": capDefFixture("custom")})

	profile := &ClusterProfile{
		Spec: ClusterProfileSpec{
			Capabilities: map[string]CapabilityBinding{
				// timeout is required but missing → definition schema rejects this.
				"custom": {Rendering: map[string]any{"mode": "fast"}},
			},
		},
	}
	_, err := tr.EvaluateProfile(profile)
	if err == nil {
		t.Fatal("expected error for missing required property in definition schema")
	}
}

// customVADLoweringRule is a TraitLoweringRule + ValidateAndApplyDefaults fixture for
// the F5 regression test below — the trait-lowering-rule counterpart of
// customVADHandler, reached through t.traitLoweringRules instead of t.traitHandlers.
type customVADLoweringRule struct{ typ string }

func (r customVADLoweringRule) TraitType() string { return r.typ }
func (r customVADLoweringRule) LowerTrait(trait *Trait, lctx LoweringContext) (LoweringResult, error) {
	return LoweringResult{Traits: []Trait{{Type: "ingress", Properties: map[string]any{}}}}, nil
}
func (r customVADLoweringRule) ValidateAndApplyDefaults(rendering map[string]any) (map[string]any, error) {
	return rendering, nil
}

// TestEvaluateProfile_TraitLoweringRule_AppliesCapabilityDefinitionSchemaBeforeVAD is
// the regression test for the Codex review finding F5: EvaluateProfile's
// traitLoweringRules fallback called ValidateAndApplyDefaults directly on the raw
// rendering, skipping the applyDefinitionSchema step the traitHandlers branch applies
// first. This is the trait-lowering-rule mirror of
// TestEvaluateProfile_CapabilityDefinition_AppliesSchemaBeforeVAD above: same
// capDefFixture (declares a default for "mode"), same missing-field rendering, but
// dispatched through a TraitLoweringRule instead of a TraitHandler.
func TestEvaluateProfile_TraitLoweringRule_AppliesCapabilityDefinitionSchemaBeforeVAD(t *testing.T) {
	tr := NewTransformer(nil, nil)
	tr.RegisterTraitLowering(customVADLoweringRule{typ: "custom-lowering"})
	tr.SetCapabilityDefs(map[string]*CapabilityDefinition{"custom-lowering": capDefFixture("custom-lowering")})

	profile := &ClusterProfile{
		Spec: ClusterProfileSpec{
			Capabilities: map[string]CapabilityBinding{
				"custom-lowering": {Rendering: map[string]any{"timeout": float64(30)}},
			},
		},
	}
	got, err := tr.EvaluateProfile(profile)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// "mode" default should have been applied by applyDefinitionSchema before VAD ran.
	if got.Spec.Capabilities["custom-lowering"].Rendering["mode"] != "auto" {
		t.Errorf("mode = %v, want %q", got.Spec.Capabilities["custom-lowering"].Rendering["mode"], "auto")
	}
}

// TestEvaluateProfile_TraitLoweringRule_BuiltinIgnoresDefinition is the regression
// test for a second-round Codex review finding: EvaluateProfile's traitLoweringRules
// branch applied a loaded CapabilityDefinition unconditionally, with no built-in
// exemption — unlike the traitHandlers branch, mirrored by
// TestEvaluateProfile_CapabilityDefinition_BuiltinIgnoresDefinition below. A rule
// registered via RegisterBuiltinTraitLowering (e.g. "publish") must be exempt from a
// CapabilityDefinition that happens to share its type name, exactly like a built-in
// TraitHandler is. The fixture definition does not declare "controllerType"; the
// rendering supplies it, so if the exemption isn't honored, applyDefinitionSchema
// rejects it as an unknown rendering property before VAD ever runs.
func TestEvaluateProfile_TraitLoweringRule_BuiltinIgnoresDefinition(t *testing.T) {
	tr := NewTransformer(nil, nil)
	tr.RegisterBuiltinTraitLowering(customVADLoweringRule{typ: "publish"})
	tr.SetCapabilityDefs(map[string]*CapabilityDefinition{"publish": capDefFixture("publish")})

	profile := &ClusterProfile{
		Spec: ClusterProfileSpec{
			Capabilities: map[string]CapabilityBinding{
				"publish": {Rendering: map[string]any{"controllerType": "ingress"}},
			},
		},
	}
	_, err := tr.EvaluateProfile(profile)
	if err != nil {
		t.Fatalf("built-in trait-lowering rule should ignore definition schema; got error: %v", err)
	}
}

func TestEvaluateProfile_CapabilityDefinition_BuiltinIgnoresDefinition(t *testing.T) {
	// Definition for a built-in type declares timeout as required; even though the
	// rendering omits it, no error fires because built-ins skip definition schema.
	tr := NewTransformer(nil, nil)
	tr.RegisterBuiltinTrait("publish", &customVADHandler{stubTraitHandler: stubTraitHandler{typ: "publish"}})
	tr.SetCapabilityDefs(map[string]*CapabilityDefinition{"publish": capDefFixture("publish")})

	profile := &ClusterProfile{
		Spec: ClusterProfileSpec{
			Capabilities: map[string]CapabilityBinding{
				"publish": {Rendering: map[string]any{"controllerType": "ingress"}},
			},
		},
	}
	_, err := tr.EvaluateProfile(profile)
	if err != nil {
		t.Fatalf("built-in type should ignore definition schema; got error: %v", err)
	}
}

// TestEvaluateProfile_TraitLoweringRule_NoVAD_StillAppliesDefinitionSchema is the
// round-8 Codex regression test (transform.go:302-324): a custom TraitLoweringRule
// with a loaded CapabilityDefinition but no ValidateAndApplyDefaults implementation
// (registration permits this unless the rule also implements CapabilityAware) fell
// through the `if vad, ok := rule.(ValidateAndApplyDefaults); ok` branch entirely,
// so applyDefinitionSchema — nested inside that same branch — never ran and the
// rendering reached lowerDocumentBody's unconditional merge with no schema defaults
// applied, unlike the identical-shaped traitHandlers branch just below it (which
// applies definition-schema defaults regardless of whether the handler implements
// VAD). Uses stubTraitLoweringRule, which implements neither CapabilityAware nor
// ValidateAndApplyDefaults, with capDefFixture's "mode" default.
func TestEvaluateProfile_TraitLoweringRule_NoVAD_StillAppliesDefinitionSchema(t *testing.T) {
	tr := NewTransformer(nil, nil)
	tr.RegisterTraitLowering(stubTraitLoweringRule{typ: "custom-no-vad"})
	tr.SetCapabilityDefs(map[string]*CapabilityDefinition{"custom-no-vad": capDefFixture("custom-no-vad")})

	profile := &ClusterProfile{
		Spec: ClusterProfileSpec{
			Capabilities: map[string]CapabilityBinding{
				"custom-no-vad": {Rendering: map[string]any{"timeout": float64(30)}},
			},
		},
	}
	got, err := tr.EvaluateProfile(profile)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.Spec.Capabilities["custom-no-vad"].Rendering["mode"] != "auto" {
		t.Errorf("mode = %v, want %q (definition schema default was skipped)", got.Spec.Capabilities["custom-no-vad"].Rendering["mode"], "auto")
	}
}

// minimalApp returns an OAM Application with one component and one trait for pipeline tests.
func minimalApp(componentType, traitType string) *Application {
	return &Application{
		APIVersion: "core.oam.dev/v1beta1",
		Kind:       "Application",
		Metadata:   Metadata{Name: "test-app"},
		Spec: ApplicationSpec{
			Components: []Component{
				{
					Name:       "comp",
					Type:       componentType,
					Properties: map[string]any{},
					Traits: []Trait{
						{Type: traitType, Properties: map[string]any{}},
					},
				},
			},
		},
	}
}

func TestTransform_CustomTrait_CapabilityResolved_NoDefinition_Warns(t *testing.T) {
	tr := NewTransformer(
		map[string]ComponentHandler{"comp": &pipelineComponentHandler{typ: "comp"}},
		map[string]TraitHandler{"custom": &stubTraitHandler{typ: "custom"}},
	)
	var warned string
	tr.SetWarningHandler(func(msg string) { warned = msg })

	ctx := TransformContext{
		ClusterID:    "test",
		Capabilities: map[string]CapabilityBinding{"custom": {Rendering: map[string]any{"x": "y"}}},
	}
	_, err := tr.Transform(minimalApp("comp", "custom"), ctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if warned == "" {
		t.Error("expected warning for custom trait with resolved capability but no definition")
	}
}

func TestTransform_CustomTrait_CapabilityResolved_NoDefinition_StrictErrors(t *testing.T) {
	tr := NewTransformer(
		map[string]ComponentHandler{"comp": &pipelineComponentHandler{typ: "comp"}},
		map[string]TraitHandler{"custom": &stubTraitHandler{typ: "custom"}},
	)
	tr.SetStrictCapabilities(true)

	ctx := TransformContext{
		ClusterID:    "test",
		Capabilities: map[string]CapabilityBinding{"custom": {Rendering: map[string]any{"x": "y"}}},
	}
	_, err := tr.Transform(minimalApp("comp", "custom"), ctx)
	if err == nil {
		t.Fatal("expected error with strict-capabilities and no definition")
	}
}

func TestTransform_CustomTrait_NoCapabilityResolved_NoWarn(t *testing.T) {
	// No capability in profile → check never fires even for custom types.
	var warned string
	tr := NewTransformer(
		map[string]ComponentHandler{"comp": &pipelineComponentHandler{typ: "comp"}},
		map[string]TraitHandler{"custom": &stubTraitHandler{typ: "custom"}},
	)
	tr.SetStrictCapabilities(true)
	tr.SetWarningHandler(func(msg string) { warned = msg })

	ctx := TransformContext{ClusterID: "test", Capabilities: map[string]CapabilityBinding{}}
	_, err := tr.Transform(minimalApp("comp", "custom"), ctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if warned != "" {
		t.Errorf("unexpected warning: %q", warned)
	}
}

func TestTransform_BuiltinTrait_CapabilityResolved_NoDefinition_NoWarn(t *testing.T) {
	// Built-in trait with resolved capability and no definition: no warning, no error.
	var warned string
	tr := NewTransformer(
		map[string]ComponentHandler{"comp": &pipelineComponentHandler{typ: "comp"}},
		nil,
	)
	tr.RegisterBuiltinTrait("publish", &stubTraitHandler{typ: "publish"})
	tr.SetStrictCapabilities(true)
	tr.SetWarningHandler(func(msg string) { warned = msg })

	ctx := TransformContext{
		ClusterID:    "test",
		Capabilities: map[string]CapabilityBinding{"publish": {Rendering: map[string]any{"type": "ingress"}}},
	}
	_, err := tr.Transform(minimalApp("comp", "publish"), ctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if warned != "" {
		t.Errorf("unexpected warning for built-in trait: %q", warned)
	}
}
