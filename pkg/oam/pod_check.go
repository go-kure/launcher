package oam

import (
	"fmt"
	"reflect"
	"sync/atomic"

	"github.com/go-kure/kure/pkg/stack"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// PodCheck holds the pods a trait wrote to the environment policy. before and
// after are the objects a component's config generates, before and after one
// trait applied; a PodCheck reads what the trait added or changed in each
// workload's pod, and returns the policy refusal for it, or nil. The engine runs
// it after each trait that replaced its component's config (a decorator, which is
// how a trait writes a pod: the pod changes in the decorator's Generate, after
// every policy gate ran), and names the trait and the trait document that asked
// for it in the refusal.
type PodCheck func(before, after []*client.Object, p Policy) error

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

// checkTraitPods runs the registered pod check for one trait that replaced the
// config of entry's application: it generates the objects before and after the
// trait and passes both to the check. The objects are thrown away, so a
// component whose Generate returns objects it keeps and a trait that changes
// them in place would make the real Generate apply the trait twice: the check
// refuses that case, naming the trait, instead of letting the pod change under
// it. A Generate that fails on either side skips the check, and the same error
// reaches the caller at generation, where the ownership wrapper redacts it:
// returning it here would move every trait's Generate error into Transform. So
// a component whose Generate fails once and then succeeds (a URL source) is
// not read by the check.
func checkTraitPods(before stack.ApplicationConfig, app *stack.Application, component *Component, trait *Trait, p Policy) error {
	check := registeredPodCheck.Load()
	if check == nil || before == nil || app.Config == nil {
		return nil
	}
	prev, ok := generated(before, app)
	if !ok {
		return nil
	}
	snapshot := copyGenerated(prev)
	next, ok := generated(app.Config, app)
	if !ok {
		return nil
	}
	if !apiequality.Semantic.DeepEqual(snapshot, copyGenerated(prev)) {
		return NewViolationError(component.Name, fmt.Errorf(
			"trait %q %s: the component's Generate returns objects it keeps, and generating them again for the pod check changed them; return a copy from Generate",
			trait.Type, traitLocation(component, trait.origin)))
	}
	if err := (*check)(snapshot, next, p); err != nil {
		return podCheckError(component, trait, err)
	}
	return nil
}

// generated is what config generates for app, and whether it generated at all.
func generated(config stack.ApplicationConfig, app *stack.Application) ([]*client.Object, bool) {
	objs, err := config.Generate(app)
	return objs, err == nil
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
	return NewViolationError(component.Name, fmt.Errorf("trait %q %s: %w", trait.Type, traitLocation(component, trait.origin), cause))
}
