package kurel

import (
	stderrors "errors"
	"slices"
	"testing"

	"github.com/go-kure/kure/pkg/stack"

	"github.com/go-kure/launcher/pkg/oam"
)

// workerApp is an authored Application holding one worker component "w" with the
// given properties and traits, in namespace "ns".
func workerApp(props map[string]any, traits ...oam.Trait) *oam.Application {
	return &oam.Application{
		APIVersion: oam.SupportedAPIVersion,
		Kind:       "Application",
		Metadata:   oam.Metadata{Name: "app", Namespace: "ns"},
		Spec: oam.ApplicationSpec{Components: []oam.Component{{
			Name: "w", Type: "worker", Properties: props, Traits: traits,
		}}},
	}
}

// errOriginSeen stops the transform once originProbeRule has recorded what it
// was handed; the tests below only need the lowering round, not the build.
var errOriginSeen = stderrors.New("origin probe: seen")

// originProbeRule is a trait lowering rule that records the component it is
// attached to, as the engine hands it over (LoweringContext.Component).
type originProbeRule struct{ seen *oam.Component }

func (originProbeRule) TraitType() string { return "origin-probe" }

func (r originProbeRule) LowerTrait(_ *oam.Trait, lctx oam.LoweringContext) (oam.LoweringResult, error) {
	*r.seen = *lctx.Component
	return oam.LoweringResult{}, errOriginSeen
}

// TestWorkerRule_OriginRule asserts the provenance the engine stamps on the
// deployment component the worker rule emits: Origin.Rule names the rule and its
// contract version, "component/worker@v1alpha1", and every other Origin field still names the AUTHORED
// worker — the move to a lowering rule changes nothing else about where the
// component came from. The probe trait is authored on the worker and forwarded
// by the rule, so on the next round it sees the emitted component.
func TestWorkerRule_OriginRule(t *testing.T) {
	var seen oam.Component
	tr := NewBuiltinTransformer()
	tr.RegisterTraitLowering(originProbeRule{seen: &seen})

	_, err := tr.Transform(workerApp(map[string]any{"image": "nginx:1"}, oam.Trait{Type: "origin-probe"}),
		oam.TransformContext{Namespace: "ns", Domain: kurelDomain})
	if !stderrors.Is(err, errOriginSeen) {
		t.Fatalf("expected the probe to run, got: %v", err)
	}
	if seen.Name != "w" || seen.Type != "role-deployment" {
		t.Fatalf("probe saw component %q (type %q), want w (type role-deployment)", seen.Name, seen.Type)
	}
	got, ok := seen.Origin()
	if !ok {
		t.Fatal("the emitted component carries no Origin")
	}
	want := oam.Origin{
		Document: "app", DocumentKind: "Application", Namespace: "ns",
		Component: "w", ComponentType: "worker", Index: 0, Position: oam.PositionComponent,
		Rule: "component/worker@v1alpha1",
	}
	if got != want {
		t.Errorf("Origin = %+v\nwant   %+v", got, want)
	}
}

// TestWorkerRule_ParseErrorPrefix pins the one deliberate difference in how a
// worker is refused. The cause text is the former handler's, unchanged; the
// prefix is now the lowering engine's, naming the component's type and
// document. The former handler's error read:
//
//	component "w": image "UPPER CASE" rejected: could not parse reference: UPPER CASE
func TestWorkerRule_ParseErrorPrefix(t *testing.T) {
	_, err := NewBuiltinTransformer().Transform(workerApp(map[string]any{"image": "UPPER CASE"}),
		oam.TransformContext{Namespace: "ns", Domain: kurelDomain})
	const want = `lowering component "w" (type "worker") in document "app" (kind "Application"): ` +
		`image "UPPER CASE" rejected: could not parse reference: UPPER CASE`
	if err == nil || err.Error() != want {
		t.Errorf("err = %v\nwant  %s", err, want)
	}
	var le *oam.LoweringError
	if !stderrors.As(err, &le) {
		t.Errorf("err is %T, want it to carry *oam.LoweringError", err)
	}
}

// TestWorkerRule_ForwardedTraitKeepsCapabilityEnforcement: the policy's capability
// lists judge a trait the author wrote on a worker, and the rule forwards it, next
// to the topology-spread trait it synthesizes, to the component it emits.
func TestWorkerRule_ForwardedTraitKeepsCapabilityEnforcement(t *testing.T) {
	app := workerApp(map[string]any{"image": "nginx:1"}, oam.Trait{Type: forwardedTraitType})
	_, _, err := forwardingTransformer().TransformWithPolicy(app, forwardedForbidden())
	requireRefused(t, err, forwardedTraitType, "forbidden by environment policy")
	requireForwardedOnce(t, app, "w")
}

// forwardedTrait is a custom trait that only records what it is applied to, for the
// lists to judge and the rules to forward.
type forwardedTrait struct{ applied *[]string }

const forwardedTraitType = "forwarded"

func (forwardedTrait) CanHandle(traitType string) bool { return traitType == forwardedTraitType }
func (f forwardedTrait) Apply(_ *oam.Trait, app *stack.Application, _ *stack.Bundle) error {
	if f.applied != nil {
		*f.applied = append(*f.applied, app.Name)
	}
	return nil
}

// forwardingTransformer is the built-in transformer with forwardedTrait registered.
func forwardingTransformer() *oam.Transformer {
	t := NewBuiltinTransformer()
	t.RegisterTrait(forwardedTraitType, forwardedTrait{})
	return t
}

// requireForwardedOnce holds that, with nothing forbidding it, app's forwarded
// trait is applied once, to the application called name.
func requireForwardedOnce(t *testing.T, app *oam.Application, name string) {
	t.Helper()
	var applied []string
	transformer := NewBuiltinTransformer()
	transformer.RegisterTrait(forwardedTraitType, forwardedTrait{applied: &applied})
	if _, err := transformer.Transform(app, oam.TransformContext{Namespace: "ns", Domain: kurelDomain}); err != nil {
		t.Fatalf("Transform: %v", err)
	}
	if !slices.Equal(applied, []string{name}) {
		t.Errorf("the forwarded trait was applied to %v, want [%s]", applied, name)
	}
}

// forwardedForbidden is a build whose policy forbids forwardedTrait.
func forwardedForbidden() oam.TransformContext {
	policy := &builtinCapPolicy{forbidden: []string{forwardedTraitType}}
	return oam.TransformContext{Namespace: "ns", Domain: kurelDomain, Policy: policy}
}
