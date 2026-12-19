package oam

import (
	"fmt"
	"sync/atomic"

	"github.com/go-kure/kure/pkg/stack"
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
// config of app. A Generate that fails on either side is not this check's to
// report: the same error reaches the caller at the real Generate, unchanged, so
// the check is skipped. The objects it generates are discarded.
func checkTraitPods(before stack.ApplicationConfig, app *stack.Application, p Policy) error {
	check := registeredPodCheck.Load()
	if check == nil || before == nil || app.Config == nil {
		return nil
	}
	prev, ok := generated(before, app)
	if !ok {
		return nil
	}
	next, ok := generated(app.Config, app)
	if !ok {
		return nil
	}
	return (*check)(prev, next, p)
}

// generated is what config generates for app, and whether it generated at all.
func generated(config stack.ApplicationConfig, app *stack.Application) ([]*client.Object, bool) {
	objs, err := config.Generate(app)
	return objs, err == nil
}

// podCheckError names the trait that wrote what the policy refused, and where the
// trait came from: the lowering rule, and so the trait document, that emitted it.
func podCheckError(component *Component, trait *Trait, cause error) error {
	return NewViolationError(component.Name, fmt.Errorf("trait %q %s: %w", trait.Type, traitLocation(component, trait.origin), cause))
}
