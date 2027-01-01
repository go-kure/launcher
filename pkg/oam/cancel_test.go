package oam

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-kure/kure/pkg/stack"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam/netpol"
)

// cancelComponentHandler records the components it is asked about, runs onName
// for each and hands back config, or a new stubAppConfig.
type cancelComponentHandler struct {
	asked  []string
	onName func(name string)
	config stack.ApplicationConfig
}

func (h *cancelComponentHandler) CanHandle(t string) bool { return t == "step" }

func (h *cancelComponentHandler) ToApplicationConfig(c *Component, _ string) (stack.ApplicationConfig, error) {
	h.asked = append(h.asked, c.Name)
	if h.onName != nil {
		h.onName(c.Name)
	}
	if h.config != nil {
		return h.config, nil
	}
	return &stubAppConfig{}, nil
}

// cancelTraitHandler runs apply when its trait is applied.
type cancelTraitHandler struct{ apply func() }

func (h *cancelTraitHandler) CanHandle(t string) bool { return t == "stop" }

func (h *cancelTraitHandler) Apply(*Trait, *stack.Application, *stack.Bundle) error {
	h.apply()
	return nil
}

// boundConfig records every context it is handed and runs policy from
// ApplyPolicy.
type boundConfig struct {
	stubAppConfig
	handed []context.Context
	policy func() error
}

func (c *boundConfig) SetCancellation(ctx context.Context) { c.handed = append(c.handed, ctx) }

func (c *boundConfig) ApplyPolicy(EnvironmentPolicy) error {
	if c.policy == nil {
		return nil
	}
	return c.policy()
}

// cancelRule lowers "composite" to "step", running onName with the context of
// the lowering it is part of.
type cancelRule struct {
	onName func(name string, ctx context.Context)
}

func (r cancelRule) ComponentType() string { return "composite" }

func (r cancelRule) LowerComponent(c *Component, lctx LoweringContext) (LoweringResult, error) {
	r.onName(c.Name, lctx.Cancellation())
	return LoweringResult{Components: []Component{{Name: c.Name, Type: "step", Properties: map[string]any{}}}}, nil
}

type cancelKey struct{}

func cancelTransformer(h *cancelComponentHandler) *Transformer {
	return NewTransformer(map[string]ComponentHandler{"step": h}, nil)
}

func stepApp(typ string, names ...string) *Application {
	components := make([]Component, len(names))
	for i, n := range names {
		components[i] = Component{Name: n, Type: typ, Properties: map[string]any{}}
	}
	return provApp(components...)
}

// Every exported function that takes a TransformContext returns at once, with
// nothing built, on a context that is already done.
func TestCancellation_DoneBeforeTheCall(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, stop := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer stop()

	app := stepApp("step", "a")
	calls := map[string]func(*Transformer, TransformContext) (bool, error){
		"Transform": func(tr *Transformer, c TransformContext) (bool, error) {
			cluster, err := tr.Transform(app, c)
			return cluster == nil, err
		},
		"TransformWithPolicy": func(tr *Transformer, c TransformContext) (bool, error) {
			cluster, result, err := tr.TransformWithPolicy(app, c)
			return cluster == nil && result == nil, err
		},
		"TransformWithProvenance": func(tr *Transformer, c TransformContext) (bool, error) {
			cluster, result, report, err := tr.TransformWithProvenance(app, c)
			return cluster == nil && result == nil && report == nil, err
		},
		"RoutedBackends": func(tr *Transformer, c TransformContext) (bool, error) {
			rows, err := tr.RoutedBackends(app, c)
			return rows == nil, err
		},
	}
	for name, call := range calls {
		for _, done := range []struct {
			name string
			ctx  context.Context
			want error
		}{{"canceled", canceled, context.Canceled}, {"deadline", expired, context.DeadlineExceeded}} {
			t.Run(name+"/"+done.name, func(t *testing.T) {
				h := &cancelComponentHandler{}
				empty, err := call(cancelTransformer(h), TransformContext{Cancellation: done.ctx})
				if !errors.Is(err, done.want) {
					t.Errorf("error = %v, want one that is %v", err, done.want)
				}
				if !empty {
					t.Error("a stopped call returned a result")
				}
				if len(h.asked) != 0 {
					t.Errorf("handler was asked about %v on a done context", h.asked)
				}
			})
		}
	}
}

// A cancel while a component is built stops before the next one. A cancel in the
// last one, which nothing after it in the loop sees, still fails the call.
func TestCancellation_BetweenComponents(t *testing.T) {
	for _, at := range []string{"b", "c"} {
		t.Run(at, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			h := &cancelComponentHandler{onName: func(name string) {
				if name == at {
					cancel()
				}
			}}
			cluster, result, err := cancelTransformer(h).TransformWithPolicy(stepApp("step", "a", "b", "c"), TransformContext{Cancellation: ctx})
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v, want context.Canceled", err)
			}
			if cluster != nil || result != nil {
				t.Error("a stopped transform returned a result")
			}
			want := []string{"a", "b", "c"}[:slices.Index([]string{"a", "b", "c"}, at)+1]
			if !slices.Equal(h.asked, want) {
				t.Errorf("handler was asked about %v, want %v", h.asked, want)
			}
		})
	}
}

// expiringContext is a context whose deadline passes when the test says so.
type expiringContext struct {
	context.Context
	expired bool
}

func (c *expiringContext) Err() error {
	if c.expired {
		return context.DeadlineExceeded
	}
	return nil
}

// A deadline that passes while a step runs ends the call with the deadline's error.
func TestCancellation_DeadlineDuringTheTransform(t *testing.T) {
	ctx := &expiringContext{Context: context.Background()}
	h := &cancelComponentHandler{onName: func(string) { ctx.expired = true }}
	_, err := cancelTransformer(h).Transform(stepApp("step", "a", "b"), TransformContext{Cancellation: ctx})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v, want context.DeadlineExceeded", err)
	}
	if !slices.Equal(h.asked, []string{"a"}) {
		t.Errorf("handler was asked about %v, want only a", h.asked)
	}
}

// A lowering rule reads the caller's context, and a cancel stops the lowering
// before the next component.
func TestCancellation_DuringLowering(t *testing.T) {
	ctx, cancel := context.WithCancel(context.WithValue(context.Background(), cancelKey{}, "caller"))
	defer cancel()
	var lowered []string
	var seen any
	tr := cancelTransformer(&cancelComponentHandler{})
	tr.RegisterComponentLowering(cancelRule{onName: func(name string, c context.Context) {
		lowered = append(lowered, name)
		seen = c.Value(cancelKey{})
		cancel()
	}})
	_, err := tr.Transform(stepApp("composite", "a", "b"), TransformContext{Cancellation: ctx})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if seen != "caller" {
		t.Errorf("the rule's context holds %v, want the caller's", seen)
	}
	if !slices.Equal(lowered, []string{"a"}) {
		t.Errorf("lowered %v, want only a", lowered)
	}
}

func TestCancellation_LoweringContextIsNeverNil(t *testing.T) {
	for _, lctx := range []LoweringContext{{}, {Namer: NewNameAllocator()}} {
		if got := lctx.Cancellation(); got != context.Background() {
			t.Errorf("Cancellation() = %v, want context.Background", got)
		}
	}
}

// RoutedBackends returns before the last steps of a transform; a cancel on that
// path fails it too.
func TestCancellation_RoutedBackends(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	tr := NewTransformer(
		map[string]ComponentHandler{"step": &cancelComponentHandler{}},
		map[string]TraitHandler{"stop": &cancelTraitHandler{apply: cancel}},
	)
	app := provApp(Component{Name: "a", Type: "step", Traits: []Trait{{Type: "stop"}}})
	rows, err := tr.RoutedBackends(app, TransformContext{Cancellation: ctx})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if rows != nil {
		t.Errorf("rows = %v, want none", rows)
	}
}

// What the step under way reported stays readable, also where it wraps the
// context's error, and is no refusal of the document: errors.As finds nothing
// of it.
func TestCancellation_KeepsTheStepsReason(t *testing.T) {
	for name, reported := range map[string]error{
		"another error":       errors.New("host registry.example refused"),
		"the context wrapped": errors.Wrap(context.Canceled, "fetch from registry.example interrupted"),
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			cfg := &boundConfig{policy: func() error {
				cancel()
				return reported
			}}
			_, err := cancelTransformer(&cancelComponentHandler{config: cfg}).Transform(stepApp("step", "a"), TransformContext{Cancellation: ctx})
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v, want context.Canceled", err)
			}
			if !strings.Contains(err.Error(), reported.Error()) {
				t.Errorf("error %q does not say what the step reported", err)
			}
			var violation *ViolationError
			var transformErr *TransformError
			if errors.As(err, &violation) || errors.As(err, &transformErr) {
				t.Errorf("error %v reads as a refusal of the document", err)
			}
		})
	}
}

// panickingConfig panics when it is handed a context that is not Background.
type panickingConfig struct {
	stubAppConfig
	last context.Context
}

func (c *panickingConfig) SetCancellation(ctx context.Context) {
	c.last = ctx
	if ctx != context.Background() {
		panic("setter")
	}
}

// A setter that panics still has its config unbound.
func TestCancellation_UnbindsASetterThatPanics(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cfg := &panickingConfig{}
	func() {
		defer func() {
			if recover() == nil {
				t.Error("the setter's panic did not reach the caller")
			}
		}()
		_, _ = cancelTransformer(&cancelComponentHandler{config: cfg}).Transform(stepApp("step", "a"), TransformContext{Cancellation: ctx})
	}()
	if cfg.last != context.Background() {
		t.Errorf("the config was left holding %v", cfg.last)
	}
}

// A trait that cancels is the last one applied, also on its own component.
func TestCancellation_BetweenTraits(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	applied := 0
	tr := NewTransformer(
		map[string]ComponentHandler{"step": &cancelComponentHandler{}},
		map[string]TraitHandler{"stop": &cancelTraitHandler{apply: func() { applied++; cancel() }}},
	)
	app := provApp(Component{Name: "a", Type: "step", Traits: []Trait{{Type: "stop"}, {Type: "stop"}}})
	_, err := tr.Transform(app, TransformContext{Cancellation: ctx})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if applied != 1 {
		t.Errorf("%d traits were applied, want 1", applied)
	}
}

// peeringHandler answers an endpoints query and records what the query's context
// holds; its component's trait asks for that component as a peer.
type peeringHandler struct{ seen *any }

func (peeringHandler) CanHandle(t string) bool { return t == "peered" }

func (peeringHandler) ToApplicationConfig(*Component, string) (stack.ApplicationConfig, error) {
	return &stubAppConfig{}, nil
}

func (h peeringHandler) EndpointsNamed(_ *Component, lctx LoweringContext) ([]netpol.Endpoint, error) {
	*h.seen = lctx.Cancellation().Value(cancelKey{})
	ep := validEndpoint()
	ep.PodSelector = &metav1.LabelSelector{MatchLabels: map[string]string{"app": "a"}}
	return []netpol.Endpoint{ep}, nil
}

type peerAskingTrait struct{}

func (peerAskingTrait) CanHandle(t string) bool { return t == "ask" }

func (peerAskingTrait) Apply(trait *Trait, _ *stack.Application, _ *stack.Bundle) error {
	_, err := trait.ComponentPeers("a")
	return err
}

// The endpoints a peer by component asks for are asked under the caller's context.
func TestCancellation_PeerEndpointQuery(t *testing.T) {
	var seen any
	tr := NewTransformer(
		map[string]ComponentHandler{"peered": peeringHandler{seen: &seen}},
		map[string]TraitHandler{"ask": peerAskingTrait{}},
	)
	app := provApp(Component{Name: "a", Type: "peered", Traits: []Trait{{Type: "ask"}}})
	ctx := context.WithValue(context.Background(), cancelKey{}, "caller")
	if _, err := tr.Transform(app, TransformContext{Cancellation: ctx}); err != nil {
		t.Fatalf("transform: %v", err)
	}
	if seen != "caller" {
		t.Errorf("the query's context holds %v, want the caller's", seen)
	}
}

// A config is handed the caller's context for the length of the transform and
// context.Background afterwards, whichever way the transform ends.
func TestCancellation_Binding(t *testing.T) {
	refuse := func() error { return errors.New("refused") }
	panicking := func() error { panic("boom") }
	for name, c := range map[string]struct {
		policy func() error
		ends   string // how the transform ends, as outcome words it
	}{
		"success": {nil, "returned"},
		"refusal": {refuse, "refused"},
		"panic":   {panicking, "panicked with boom"},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			cfg := &boundConfig{policy: c.policy}
			outcome := func() (outcome string) {
				defer func() {
					if r := recover(); r != nil {
						outcome = "panicked with " + r.(string)
					}
				}()
				_, err := cancelTransformer(&cancelComponentHandler{config: cfg}).Transform(stepApp("step", "a"), TransformContext{Cancellation: ctx})
				if err != nil {
					return err.Error()
				}
				return "returned"
			}()
			if !strings.Contains(outcome, c.ends) {
				t.Errorf("the transform ended %q, want %q", outcome, c.ends)
			}
			if len(cfg.handed) != 2 || cfg.handed[0] != ctx || cfg.handed[1] != context.Background() {
				t.Errorf("handed %v, want the caller's context then context.Background", cfg.handed)
			}
		})
	}
}

// addingTrait adds config as an application of its own.
type addingTrait struct{ config stack.ApplicationConfig }

func (addingTrait) CanHandle(t string) bool { return t == "add" }

func (a addingTrait) Apply(_ *Trait, app *stack.Application, bundle *stack.Bundle) error {
	bundle.Applications = append(bundle.Applications, stack.NewApplication(app.Name+"-add", app.Namespace, a.config))
	return nil
}

func addedTransform(ctx context.Context, cfg *boundConfig) error {
	tr := NewTransformer(
		map[string]ComponentHandler{"step": &cancelComponentHandler{}},
		map[string]TraitHandler{"add": addingTrait{config: cfg}},
	)
	app := provApp(Component{Name: "a", Type: "step", Traits: []Trait{{Type: "add"}}})
	_, err := tr.Transform(app, TransformContext{Cancellation: ctx})
	return err
}

// A config that a trait adds as an application of its own is bound as a
// component's is.
func TestCancellation_BindsWhatATraitAdds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cfg := &boundConfig{}
	if err := addedTransform(ctx, cfg); err != nil {
		t.Fatalf("transform: %v", err)
	}
	if len(cfg.handed) != 2 || cfg.handed[0] != ctx || cfg.handed[1] != context.Background() {
		t.Errorf("handed %v, want the caller's context then context.Background", cfg.handed)
	}
}

// The work of such a config sees the caller stop, and the build ends.
func TestCancellation_DuringAnAddedConfig(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cfg := &boundConfig{}
	var seen error
	cfg.policy = func() error {
		cancel()
		if len(cfg.handed) > 0 {
			seen = cfg.handed[0].Err()
		}
		return seen
	}
	err := addedTransform(ctx, cfg)
	if !errors.Is(seen, context.Canceled) {
		t.Errorf("the config's work saw %v, want context.Canceled", seen)
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
}

func TestCancellation_NoneGivenBindsNothing(t *testing.T) {
	cfg := &boundConfig{}
	if _, err := cancelTransformer(&cancelComponentHandler{config: cfg}).Transform(stepApp("step", "a"), TransformContext{}); err != nil {
		t.Fatalf("transform: %v", err)
	}
	if len(cfg.handed) != 0 {
		t.Errorf("handed %v on a transform given no context", cfg.handed)
	}
}
