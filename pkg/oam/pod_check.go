package oam

import (
	"reflect"
	"sync/atomic"

	"github.com/go-kure/kure/pkg/stack"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
)

// PodCheck holds the pods the traits wrote to the environment policy. before and
// after are the objects a component's own config generates, and the objects it
// generates once its traits replaced that config (a decorator, which is how a
// trait writes a pod: the pod changes in the decorator's Generate, after every
// policy gate ran); a PodCheck reads what the traits added or changed in each
// workload's pod, and returns the policy refusal for it, or nil. The engine runs
// it each time such an application generates, and names the trait and the trait
// document that asked for it in the refusal.
type PodCheck func(before, after []*client.Object, p EnvironmentPolicy) error

var registeredPodCheck atomic.Pointer[PodCheck]

// RegisterPodCheck installs the pod check the engine runs after each trait. It is
// the only registration, and it is a package-level one on purpose: the check is a
// policy gate, and a gate that a consumer has to remember to install fails open
// for the consumer that forgets. pkg/oam cannot import the packages that hold
// the gates and the knowledge of which objects are workloads
// (pkg/oam/builtin/components and pkg/oam/builtin/traits import pkg/oam), so the
// traits package registers its own implementation from its init, and every
// consumer that links the built-in traits has it. A second registration panics.
func RegisterPodCheck(check PodCheck) {
	if check == nil {
		panic("oam: RegisterPodCheck with a nil check")
	}
	if !registeredPodCheck.CompareAndSwap(nil, &check) {
		panic("oam: RegisterPodCheck called twice: the pod check has one registration")
	}
}

// FinishedPodCheck is a trait's config that reads the pods again once every
// trait has written to them, for a rule about a pod as a whole: the trait's own
// Generate sees only what the traits before it wrote. A transform calls it, each
// time the application generates, on the config a trait put in place, with the
// objects the application generated. A config that wraps such a config forwards
// the method. It runs where a pod check is registered (RegisterPodCheck).
type FinishedPodCheck interface {
	CheckFinishedPods(objs []*client.Object) error
}

// podLayer is one trait that replaced the config of an application: the config
// the trait was given, and the trait with the component it ran on.
type podLayer struct {
	before    stack.ApplicationConfig
	component Component
	trait     Trait
}

// podLayers is what the transform records for one application whose config a
// trait replaced: the traits in the order they ran, and the policy they were
// applied under. The check itself runs at generation, on the objects the
// application emits (ownedConfig.Generate, siblingGroupConfig.Generate): that is
// after every step that sets values on the configs, and it needs no extra
// generation per trait on the way. The baseline is the objects of the
// component's own config, before any trait.
type podLayers struct {
	policy EnvironmentPolicy
	layers []podLayer
}

// podLayerSet holds the podLayers of each application of a transform.
type podLayerSet map[*stack.Application]*podLayers

// record notes that a trait replaced the config of app, which it was given as before.
func (s podLayerSet) record(app *stack.Application, before stack.ApplicationConfig, component Component, trait Trait, p EnvironmentPolicy) {
	if before == nil {
		return
	}
	l := s[app]
	if l == nil {
		l = &podLayers{policy: p}
		s[app] = l
	}
	l.layers = append(l.layers, podLayer{before: before, component: component, trait: trait})
}

// baseline returns a copy of the objects the component's own config generates,
// taken before the real generation so that a trait that changes the objects it
// is given in place shows against it. A failure is the generation's own.
func (l *podLayers) baseline(app *stack.Application) ([]*client.Object, error) {
	if l == nil || registeredPodCheck.Load() == nil {
		return nil, nil
	}
	objs, err := l.layers[0].before.Generate(app)
	if err != nil {
		return nil, err
	}
	return copyGenerated(objs), nil
}

// verify holds objs, what final generated, to the pod check against baseline.
// On a refusal it names the first trait after which the refusal holds, found by
// generating each layer in order, and the trait document that asked for it; the
// success path generates no layer.
func (l *podLayers) verify(app *stack.Application, final stack.ApplicationConfig, baseline, objs []*client.Object) error {
	check := registeredPodCheck.Load()
	if l == nil || check == nil {
		return nil
	}
	if err := l.checkFinished(final, objs); err != nil {
		return err
	}
	return l.verifyWith(*check, app, final, baseline, objs)
}

// checkFinished asks each config a trait put in place about objs, where it is a
// FinishedPodCheck.
func (l *podLayers) checkFinished(final stack.ApplicationConfig, objs []*client.Object) error {
	for i := range l.layers {
		cfg := final
		if i+1 < len(l.layers) {
			cfg = l.layers[i+1].before
		}
		if c, ok := cfg.(FinishedPodCheck); ok {
			if err := c.CheckFinishedPods(objs); err != nil {
				return err
			}
		}
	}
	return nil
}

// verifyWith is verify with the check given.
func (l *podLayers) verifyWith(check PodCheck, app *stack.Application, final stack.ApplicationConfig, baseline, objs []*client.Object) error {
	err := check(baseline, objs, l.policy)
	if err == nil {
		return nil
	}
	for i := range l.layers {
		cfg := final
		if i+1 < len(l.layers) {
			cfg = l.layers[i+1].before
		}
		got, gerr := cfg.Generate(app)
		if gerr != nil {
			continue
		}
		// The first layer that has the emitted pod's refusal, not another one an
		// earlier layer had and a later trait corrected. The error is the emitted
		// pod's own, with its class and cause.
		if lerr := check(baseline, got, l.policy); lerr != nil && lerr.Error() == err.Error() {
			return podCheckError(&l.layers[i].component, &l.layers[i].trait, err)
		}
	}
	last := &l.layers[len(l.layers)-1]
	return podCheckError(&last.component, &last.trait, err)
}

// withhold returns err as withholdGeneration would for the application's own
// config: a refusal quotes the object it read, and a chart derives objects from
// its values. A sibling group's member is not wrapped by ownedConfig, so the group
// asks here for every failure of the member's generation (its baseline, the
// generation and the pod check), with the member's own config before any trait.
func (l *podLayers) withhold(app *stack.Application, err error) error {
	if l == nil || err == nil {
		return err
	}
	sensitive, _ := l.layers[0].before.(SensitiveRenderer)
	return withholdSensitive(sensitive, app, err, l.layers[0].component.Name)
}

// copyGenerated returns a deep copy of objs, so a later change of the originals
// shows against it. A nil or typed nil object is kept as nil.
func copyGenerated(objs []*client.Object) []*client.Object {
	out := make([]*client.Object, len(objs))
	for i, o := range objs {
		if o == nil || *o == nil {
			continue
		}
		if v := reflect.ValueOf(*o); v.Kind() == reflect.Pointer && v.IsNil() {
			continue
		}
		c := (*o).DeepCopyObject().(client.Object)
		out[i] = &c
	}
	return out
}

// configReplaced reports whether a trait put another config in place of the one
// it was given. A comparison that cannot be made (a value type holding a map in
// an interface field panics) counts as a replacement: this is a policy
// decision, where sameConfig's provenance report reads the other way.
func configReplaced(a, b stack.ApplicationConfig) (replaced bool) {
	defer func() {
		if recover() != nil {
			replaced = true
		}
	}()
	return reflect.TypeOf(a) != reflect.TypeOf(b) || a != b
}

// podCheckError names the trait that wrote what the policy refused, and where the
// trait came from: the lowering rule, and so the trait document, that emitted it.
func podCheckError(component *Component, trait *Trait, cause error) error {
	return NewViolationError(component.Name, errors.Wrapf(cause, "trait %q %s", trait.Type, traitLocation(component, trait.origin)))
}
