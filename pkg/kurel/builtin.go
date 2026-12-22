package kurel

import (
	"fmt"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/registry"
)

// The five functions below are kurel's registration: NewBuiltinTransformer and
// the handler-schema tests read them. Each returns the library's exported set
// (pkg/oam/builtin/registry), which holds every built-in launcher implements,
// unfiltered: launcher has no handler for a Kind kurel leaves out. So
// app-dependency, which orders one application after others while a
// single-application build has nothing to order it against, keeps failing with
// "no handler for Policy Kind"; so do reconciliation and health-checks. The
// fluxcd-patches and fluxcd-postbuild traits fail with "no handler for Trait
// Kind". For those four the error says that they configure delivery, which
// kurel does not do (go-kure/launcher#781).

// builtinComponentHandlers returns the built-in component handlers keyed by type.
func builtinComponentHandlers() map[string]oam.ComponentHandler {
	return registry.ComponentHandlers()
}

// builtinTraitHandlers returns the built-in trait handlers keyed by type.
func builtinTraitHandlers() map[string]oam.TraitHandler {
	return registry.TraitHandlers()
}

// builtinTraitLoweringRules returns the built-in trait-position lowering rules
// (oam.TraitLoweringRule, D5) keyed by the trait type they claim.
func builtinTraitLoweringRules() map[string]oam.TraitLoweringRule {
	return registry.TraitLoweringRules()
}

// builtinComponentLoweringRules returns the built-in component-position lowering
// rules (oam.ComponentLoweringRule, D1) keyed by the component type they claim.
func builtinComponentLoweringRules() map[string]oam.ComponentLoweringRule {
	return registry.ComponentLoweringRules()
}

// builtinPolicyHandlers returns the built-in application policy handlers keyed
// by policy type.
func builtinPolicyHandlers() map[string]oam.PolicyHandler {
	return registry.PolicyHandlers()
}

// NewBuiltinTransformer creates a Transformer pre-loaded with all supported
// built-in component, trait and policy handlers and lowering rules. It does not
// load what launcher ships as definitions and models (pkg/oam/shipped): a caller
// that wants those registers them next.
func NewBuiltinTransformer() *oam.Transformer {
	t := oam.NewTransformer(builtinComponentHandlers(), nil)
	// "worker" is a component-position lowering rule, not a dispatchable handler:
	// it lowers into a terminal "role-deployment" component (plus a synthesized
	// "topology-spread" trait) for RoleDeploymentHandler/TopologySpreadHandler to
	// dispatch on the next fixpoint round. "webservice" lowers into a same-name
	// "role-deployment" and "service" pair, with the same synthesized trait on the
	// "role-deployment". "helm" likewise lowers into the
	// "helmrelease" or "helmtemplate" terminal, plus a generated Flux source for
	// an inline URL, and "postgresql" into the CNPG kinds ("cnpg-cluster" with a
	// post-policy step for its policy-dependent defaults, "cnpg-objectstore",
	// "cnpg-pooler", "cnpg-database", "cnpg-scheduledbackup"), and "oci" into a same-name "ocirepository"
	// and "fluxcd-kustomization" pair, or into the "fluxcd-kustomization" alone
	// beside a generated "ocirepository" that several "oci" components share.
	// None may also appear in
	// builtinComponentHandlers — RegisterBuiltinComponentLowering panics on that
	// collision.
	for _, r := range builtinComponentLoweringRules() {
		t.RegisterBuiltinComponentLowering(r)
	}
	for name, h := range builtinTraitHandlers() {
		t.RegisterBuiltinTrait(name, h)
	}
	for name, h := range builtinPolicyHandlers() {
		t.RegisterPolicy(name, h)
	}
	// "expose" is a trait-position lowering rule (D5), not a dispatchable handler:
	// it lowers into a terminal "ingress" or "httproute" trait for IngressHandler/
	// HTTPRouteHandler (registered above) to dispatch on the next fixpoint round.
	// It must not also appear in builtinTraitHandlers — RegisterTraitLowering
	// panics on that collision, which is the guard doing its job.
	// RegisterBuiltinTraitLowering (not RegisterTraitLowering) so EvaluateProfile
	// exempts "expose" from CapabilityDefinition schema application exactly like a
	// built-in TraitHandler is exempt.
	for _, r := range builtinTraitLoweringRules() {
		t.RegisterBuiltinTraitLowering(r)
	}
	// Every registered type is also known by its identity (`deployment.apps@v1`,
	// `webservice@v1`); a failure here is a defect in the built-in declarations,
	// which TestTypeIDs_* hold to.
	if err := registry.DeclareTypes(t); err != nil {
		panic(fmt.Sprintf("kurel: declaring the built-in type identities: %v", err))
	}
	return t
}
