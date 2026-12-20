package kurel

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"k8s.io/client-go/kubernetes/scheme"

	"github.com/go-kure/launcher/pkg/oam"
)

// The platform needs a built-in declares are the API groups its output needs the
// platform to serve (oam.ContractMetadata.PlatformNeeds, go-kure/launcher#2035).
// The one list of declarations is platformNeedsByKind in
// pkg/oam/builtin/components; these tests tie it to what the built-ins emit, in
// both directions, so a kind that emits a custom resource of a group it does not
// declare fails, and so does a declaration the kind does not emit.
//
// Traits are out: Transformer.platformNeeds reads components only
// (go-kure/launcher#2036 covers the trait half).

// fluxBaseGroups are the Flux API groups. A launcher package is delivered
// through Flux, so Flux is part of the base a package assumes, like core
// Kubernetes: no kind declares them, and these tests read them as base, not as
// missing.
var fluxBaseGroups = map[string]bool{
	"source.toolkit.fluxcd.io":       true,
	"helm.toolkit.fluxcd.io":         true,
	"kustomize.toolkit.fluxcd.io":    true,
	"notification.toolkit.fluxcd.io": true,
	"image.toolkit.fluxcd.io":        true, // image reflector and image automation
	"source.extensions.fluxcd.io":    true, // artifactgenerator (source-watcher)
	"fluxcd.controlplane.io":         true, // Flux Operator
}

// isBaseGroup reports whether a package may assume the group without declaring
// it: the groups the Kubernetes API server itself serves (client-go's scheme,
// plus the two it leaves out) and the Flux groups.
func isBaseGroup(group string) bool {
	switch group {
	case "", "apiextensions.k8s.io", "apiregistration.k8s.io":
		return true
	}
	return scheme.Scheme.IsGroupRegistered(group) || fluxBaseGroups[group]
}

// objectGroup is the API group of an emitted document: "" for a core object.
func objectGroup(doc map[string]any) string {
	apiVersion, _ := doc["apiVersion"].(string)
	group, _, versioned := strings.Cut(apiVersion, "/")
	if !versioned {
		return ""
	}
	return group
}

// customGroups is the sorted set of the groups of docs that are not base.
func customGroups(docs []map[string]any) []string {
	set := map[string]bool{}
	for _, doc := range docs {
		if g := objectGroup(doc); !isBaseGroup(g) {
			set[g] = true
		}
	}
	return slices.Sorted(maps.Keys(set))
}

// declaredGroups is the sorted set of capabilities a built-in declares.
func declaredGroups(meta oam.ContractMetadata) []string {
	set := map[string]bool{}
	for _, need := range meta.PlatformNeeds {
		set[need.Capability] = true
	}
	return slices.Sorted(maps.Keys(set))
}

// TestBuiltins_BaseGroupsAreRead pins the base test on the groups it must tell
// apart, so a scheme that gains or loses one is seen here and not as a wrong
// declaration somewhere else.
func TestBuiltins_BaseGroupsAreRead(t *testing.T) {
	for group, want := range map[string]bool{
		"": true, "apps": true, "batch": true, "rbac.authorization.k8s.io": true,
		"networking.k8s.io": true, "admissionregistration.k8s.io": true,
		"apiextensions.k8s.io": true, "apiregistration.k8s.io": true,
		"source.toolkit.fluxcd.io": true, "helm.toolkit.fluxcd.io": true,
		"gateway.networking.k8s.io": false, "cert-manager.io": false, "postgresql.cnpg.io": false,
		"monitoring.coreos.com": false, "cilium.io": false,
	} {
		if got := isBaseGroup(group); got != want {
			t.Errorf("isBaseGroup(%q) = %t, want %t", group, got, want)
		}
	}
}

// TestBuiltins_ComponentPlatformNeedsFollowWhatTheyEmit renders the fixture of
// every component type (componentLabelFixtures, complete against the registries)
// and requires the type to declare exactly the custom groups the output holds: a
// kind declares the one group of its object, and none where the object is a base
// kind. A rule declares the groups of the kinds it may lower into
// (TestBuiltins_RulePlatformNeedsAreTheirTargets). The four types whose emitted
// object depends on their input declare none, by name.
func TestBuiltins_ComponentPlatformNeedsFollowWhatTheyEmit(t *testing.T) {
	contracts := newBuiltinTransformer().HandlerContracts().Components
	rules := builtinComponentLoweringRules()
	for _, typ := range slices.Sorted(maps.Keys(componentLabelFixtures)) {
		t.Run(typ, func(t *testing.T) {
			meta, ok := contracts[typ]
			if !ok {
				t.Fatalf("component type %q has a fixture and no published contract", typ)
			}
			got := declaredGroups(meta)
			if reason, input := noObjectNameTypes[typ]; input {
				// The emitted object is whatever the input authors.
				if len(got) != 0 {
					t.Errorf("%s emits what its input authors (%s) and declares %v, want none", typ, reason, got)
				}
				return
			}
			if loweringOnlyTypes[typ] {
				// A member the role rules lower into: a Deployment, a base kind.
				if len(got) != 0 {
					t.Errorf("%s declares %v, want none", typ, got)
				}
				return
			}
			fx := componentLabelFixtures[typ]
			name, props := fx.directly(t, "widget")
			emitted := customGroups(renderLabelInvariant(t, labelInvariantApp(name, typ, props, "", nil)))
			if _, isRule := rules[typ]; isRule {
				// A rule declares the superset of what it may emit: the one
				// fixture emits some of it, never more.
				for _, g := range emitted {
					if !slices.Contains(got, g) {
						t.Errorf("rule %s emits a %s object and declares %v", typ, g, got)
					}
				}
				return
			}
			if !slices.Equal(got, emitted) {
				t.Errorf("%s declares platform needs %v, its output holds custom resources of %v", typ, got, emitted)
			}
			for _, need := range meta.PlatformNeeds {
				if need.When != "" {
					t.Errorf("%s declares %q only when %q; a kind's one group is always needed", typ, need.Capability, need.When)
				}
			}
		})
	}
}

// TestBuiltins_RulePlatformNeedsAreTheirTargets: a lowering rule declares what
// the kinds it lowers into declare, nothing more and nothing less, so a rule that
// lowers into a kind needing a group needs it too (postgresql, tls-certificate).
// A target type that is a trait is left out: traits declare nothing yet.
func TestBuiltins_RulePlatformNeedsAreTheirTargets(t *testing.T) {
	contracts := newBuiltinTransformer().HandlerContracts().Components
	for _, name := range slices.Sorted(maps.Keys(builtinComponentLoweringRules())) {
		rule := builtinComponentLoweringRules()[name]
		declarer, ok := rule.(oam.LoweringTargetDeclarer)
		if !ok {
			t.Errorf("rule %q does not declare its targets", name)
			continue
		}
		union := map[string]bool{}
		for _, target := range declarer.LoweringTargets().ComponentTypes {
			meta, ok := contracts[target]
			if !ok {
				t.Errorf("rule %q lowers into %q, which publishes no contract", name, target)
				continue
			}
			for _, g := range declaredGroups(meta) {
				union[g] = true
			}
		}
		want := slices.Sorted(maps.Keys(union))
		if got := declaredGroups(contracts[name]); !slices.Equal(got, want) {
			t.Errorf("rule %q declares platform needs %v, the kinds it lowers into declare %v", name, got, want)
		}
	}
}
