package traits_test

import (
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"

	"github.com/go-kure/launcher/pkg/oam"
)

// These tests cover where a scaler's budget, or a disruption trait, can come from
// besides an authored trait on the component: a trait lowering rule, a workload name
// override, and a custom type that claims the name (go-kure/launcher#1266).

// A transform does not run the authored check, so a Go caller's pdbName of the wrong
// type reaches parseProperties: it is refused there instead of falling back to the
// default name.
func TestDisruption_PDBNameMustBeAString(t *testing.T) {
	for _, v := range []any{123, true, []any{"a"}} {
		budget := disruptionTrait(map[string]any{"minAvailable": 1, "pdbName": v})
		_, err := budgetsWith(t, disruptionTransformer(), oam.TransformContext{}, disruptionComponent("app", "deployment", budget))
		wantRefused(t, err, "pdbName", "string")
	}
}

// A null is absence (oam.IsNullValue), typed or not: one for pdbName or the eviction
// policy keeps the default, and is not refused as a wrong type.
func TestDisruption_TypedNullIsAbsent(t *testing.T) {
	for _, key := range []string{"pdbName", "unhealthyPodEvictionPolicy"} {
		for _, null := range []any{nil, []any(nil), map[string]any(nil)} {
			budget := disruptionTrait(map[string]any{"minAvailable": 1, key: null})
			pdbs, err := budgetsWith(t, disruptionTransformer(), oam.TransformContext{}, disruptionComponent("app", "deployment", budget))
			if err != nil {
				t.Fatalf("%s: %#v: transform: %v", key, null, err)
			}
			if len(pdbs) != 1 || pdbs[0].Name != "app-pdb" {
				t.Fatalf("%s: %#v: budgets = %v, want the one default app-pdb", key, null, pdbs)
			}
			if got := pdbs[0].Spec.UnhealthyPodEvictionPolicy; got != nil {
				t.Errorf("%s: %#v: unhealthyPodEvictionPolicy = %q, want it left out", key, null, *got)
			}
		}
	}
}

// scaleLowering is a trait lowering rule that emits a scaler trait, as a
// consumer's own rule would. The scaler it emits reaches the bundle like an
// authored one.
type scaleLowering struct{ enablePDB bool }

func (scaleLowering) TraitType() string { return "scale-lowered" }

func (r scaleLowering) LowerTrait(_ *oam.Trait, _ oam.LoweringContext) (oam.LoweringResult, error) {
	props := map[string]any{"minReplicas": 2, "maxReplicas": 4}
	if r.enablePDB {
		props["enablePDB"] = true
		props["pdbName"] = "app-scaler-pdb"
	}
	return oam.LoweringResult{Traits: []oam.Trait{{Type: "scaler", Properties: props}}}, nil
}

func TestDisruption_LoweringEmittedScaler(t *testing.T) {
	budget := disruptionTrait(map[string]any{"minAvailable": 1, "pdbName": "app-budget"})
	lowered := oam.Trait{Type: "scale-lowered"}

	t.Run("a lowered scaler with a budget conflicts", func(t *testing.T) {
		tr := disruptionTransformer()
		tr.RegisterTraitLowering(scaleLowering{enablePDB: true})
		_, err := budgetsWith(t, tr, oam.TransformContext{}, disruptionComponent("app", "deployment", lowered, budget))
		wantRefused(t, err, "enablePDB", "disruption", "drop one")
	})

	t.Run("a lowered scaler without a budget does not", func(t *testing.T) {
		tr := disruptionTransformer()
		tr.RegisterTraitLowering(scaleLowering{})
		pdbs, err := budgetsWith(t, tr, oam.TransformContext{}, disruptionComponent("app", "deployment", lowered, budget))
		if err != nil {
			t.Fatalf("transform: %v", err)
		}
		if len(pdbs) != 1 || pdbs[0].Name != "app-budget" {
			t.Fatalf("budgets = %v, want the one app-budget", pdbs)
		}
	})
}

// The scaler's target is the Deployment's name, which an author can override
// (deploymentObjectName); the component the budget selects is still "app". The check
// keys on the component, so the override must not hide the conflict.
func TestDisruption_ConflictSurvivesAWorkloadNameOverride(t *testing.T) {
	scaler := scalerTrait(map[string]any{"minReplicas": 2, "maxReplicas": 4, "enablePDB": true, "pdbName": "app-scaler-pdb"})
	budget := disruptionTrait(map[string]any{"minAvailable": 1, "pdbName": "app-budget"})
	comp := disruptionComponent("app", "webservice", scaler, budget)
	comp.Properties["deploymentObjectName"] = "app-v2"

	_, err := disruptionBudgets(t, comp)
	wantRefused(t, err, "enablePDB", "disruption", "drop one")
}

// rivalDisruption is a consumer's own trait handler claiming the built-in's name.
type rivalDisruption struct{}

func (rivalDisruption) CanHandle(traitType string) bool { return traitType == "disruption" }

func (rivalDisruption) Apply(_ *oam.Trait, _ *stack.Application, _ *stack.Bundle) error { return nil }

// rivalDisruptionLowering is a consumer's own trait lowering rule claiming it.
type rivalDisruptionLowering struct{}

func (rivalDisruptionLowering) TraitType() string { return "disruption" }

func (rivalDisruptionLowering) LowerTrait(_ *oam.Trait, _ oam.LoweringContext) (oam.LoweringResult, error) {
	return oam.LoweringResult{}, nil
}

func wantPanic(t *testing.T, part string, f func()) {
	t.Helper()
	defer func() {
		t.Helper()
		r := recover()
		if r == nil {
			t.Fatalf("no panic, want one containing %q", part)
		}
		if msg, _ := r.(string); !strings.Contains(msg, part) {
			t.Fatalf("panic %v does not contain %q", r, part)
		}
	}()
	f()
}

// The name is the built-in's: a consumer handler or lowering rule with the same
// type is refused at registration.
func TestDisruption_NameIsTheBuiltins(t *testing.T) {
	t.Run("a consumer trait handler", func(t *testing.T) {
		wantPanic(t, "already registered", func() { disruptionTransformer().RegisterTrait("disruption", rivalDisruption{}) })
	})

	t.Run("a consumer trait lowering rule", func(t *testing.T) {
		wantPanic(t, "already a dispatchable trait handler", func() { disruptionTransformer().RegisterTraitLowering(rivalDisruptionLowering{}) })
	})
}
