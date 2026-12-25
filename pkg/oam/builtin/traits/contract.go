package traits

import (
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

// This file holds the contract metadata of every built-in trait handler and
// lowering rule (oam.ContractDescriber), and the types each rule lowers into
// (oam.LoweringTargetDeclarer). The scheme is builtin.ContractVersion's: the
// family is the type name, and a type whose CapabilityRequired is true lists
// its own capability key.
//
// A trait that emits a custom resource declares the API group it needs the
// platform to serve, as its PlatformNeeds, with the rule of the component kinds
// (kindsByNeededGroup in package components, go-kure/launcher#2035): the group
// comes from that package's constants, whether or not any platform provides it,
// and a trait whose objects are of a base group (core Kubernetes, and Flux,
// through which a launcher package is delivered) declares none. A trait that
// writes no object of its own declares none either. The platform needs tests in
// pkg/kurel render every trait on its host and require the declaration to match
// what it adds, in both directions; for the expose rule, a superset, they require
// what it adds to be declared and the declaration to be the union of the traits
// it lowers into (go-kure/launcher#2036).

// contract is the metadata of the built-in trait type typ. capabilityKeys are
// the ClusterProfile capability keys the type cannot do without.
func contract(typ string, capabilityKeys ...string) oam.ContractMetadata {
	return oam.ContractMetadata{Family: typ, Version: builtin.ContractVersion, RequiredCapabilityKeys: capabilityKeys}
}

// needing is meta declaring the one API group its objects belong to, and every
// kind of it the trait can write, each as version/Kind.
func needing(meta oam.ContractMetadata, group string, kinds ...string) oam.ContractMetadata {
	meta.PlatformNeeds = []oam.PlatformNeed{need(group, kinds...)}
	return meta
}

func need(group string, kinds ...string) oam.PlatformNeed {
	full := make([]string, len(kinds))
	for i, kind := range kinds {
		full[i] = group + "/" + kind
	}
	return oam.PlatformNeed{Capability: group, Kinds: full}
}

// ContractMetadata implements oam.ContractDescriber.
func (h *IngressHandler) ContractMetadata() oam.ContractMetadata { return contract("ingress") }

// ContractMetadata implements oam.ContractDescriber.
func (h *HTTPRouteHandler) ContractMetadata() oam.ContractMetadata {
	return needing(contract("httproute"), components.GatewayAPIGroup, gatewayRouteKind)
}

// ContractMetadata implements oam.ContractDescriber.
func (h *CertificateHandler) ContractMetadata() oam.ContractMetadata {
	return needing(contract("certificate"), components.CertManagerGroup, "v1/Certificate")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *ScalerHandler) ContractMetadata() oam.ContractMetadata { return contract("scaler") }

// ContractMetadata implements oam.ContractDescriber.
func (h *PVCHandler) ContractMetadata() oam.ContractMetadata { return contract("pvc") }

// ContractMetadata implements oam.ContractDescriber.
func (h *ExternalSecretHandler) ContractMetadata() oam.ContractMetadata {
	return needing(contract("external-secret"), components.ExternalSecretsGroup, "v1/ExternalSecret")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *ConfigMapHandler) ContractMetadata() oam.ContractMetadata { return contract("configmap") }

// ContractMetadata implements oam.ContractDescriber.
func (h *SecretHandler) ContractMetadata() oam.ContractMetadata {
	meta := needing(contract(secretTraitType), components.ExternalSecretsGroup, "v1/ExternalSecret")
	meta.PlatformNeeds[0].When = "the Cluster Profile lists a ClusterSecretStore"
	return meta
}

// PlatformNeedsForTrait implements oam.TraitPlatformNeeds: a trait writes an
// ExternalSecret only where it has a secret store, and one that holds a lowering
// rule's literal values writes a Secret.
func (h *SecretHandler) PlatformNeedsForTrait(trait oam.Trait) []oam.PlatformNeed {
	if _, literal := trait.LiteralSecretData(); literal {
		return nil
	}
	if _, store := trait.Class("store"); !store {
		return nil
	}
	return h.ContractMetadata().PlatformNeeds
}

// ContractMetadata implements oam.ContractDescriber.
func (h *NetworkPolicyHandler) ContractMetadata() oam.ContractMetadata {
	return contract("networkpolicy")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *CiliumNetworkPolicyHandler) ContractMetadata() oam.ContractMetadata {
	return needing(contract("cilium-networkpolicy"), components.CiliumGroup, "v2/CiliumNetworkPolicy")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *VolSyncHandler) ContractMetadata() oam.ContractMetadata {
	return needing(contract("volsync"), components.VolsyncGroup,
		"v1alpha1/ReplicationDestination", "v1alpha1/ReplicationSource")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *RBACHandler) ContractMetadata() oam.ContractMetadata { return contract("rbac") }

// ContractMetadata implements oam.ContractDescriber.
func (h *PruneProtectionHandler) ContractMetadata() oam.ContractMetadata {
	return contract("prune-protection")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *ForceReplaceHandler) ContractMetadata() oam.ContractMetadata {
	return contract("force-replace")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *SecurityContextHandler) ContractMetadata() oam.ContractMetadata {
	return contract("security-context")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *TopologySpreadHandler) ContractMetadata() oam.ContractMetadata {
	return contract("topology-spread")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *DisruptionHandler) ContractMetadata() oam.ContractMetadata {
	return contract("disruption")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *MonitoringHandler) ContractMetadata() oam.ContractMetadata {
	return needing(contract("monitoring"), components.VictoriaMetricsGroup,
		vmAPIVersion+"/"+vmPodScrapeKind.Kind, vmAPIVersion+"/"+vmRuleKind.Kind, vmAPIVersion+"/"+vmServiceScrapeKind.Kind)
}

// ContractMetadata implements oam.ContractDescriber.
func (h *MetadataHandler) ContractMetadata() oam.ContractMetadata {
	return contract("metadata")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *EnvHandler) ContractMetadata() oam.ContractMetadata { return contract("env") }

// ContractMetadata implements oam.ContractDescriber.
func (h *EnvFromHandler) ContractMetadata() oam.ContractMetadata { return contract("env-from") }

// ContractMetadata implements oam.ContractDescriber.
func (h *VolumeHandler) ContractMetadata() oam.ContractMetadata { return contract("volume") }

// ContractMetadata implements oam.ContractDescriber.
func (h *SidecarHandler) ContractMetadata() oam.ContractMetadata { return contract("sidecar") }

// ContractMetadata implements oam.ContractDescriber.
func (h *InitContainerHandler) ContractMetadata() oam.ContractMetadata {
	return contract("init-container")
}

// ContractMetadata implements oam.ContractDescriber. `expose` takes a class of
// the Cluster Profile, which chooses between the two targets, and no capability.
// Like a component rule, it declares the superset of what it may lower into: the
// Gateway API group of the "httproute" target, which only a Gateway class emits
// (the "ingress" target is of a base group). A build reports the need of the
// trait it lowered into, so an expose that lowered into an ingress adds no need
// of its own.
func (ExposeRule) ContractMetadata() oam.ContractMetadata {
	meta := contract("expose")
	route := need(components.GatewayAPIGroup, gatewayRouteKind)
	route.When = "a Gateway class"
	meta.PlatformNeeds = []oam.PlatformNeed{route}
	return meta
}

// gatewayRouteKind is the kind of the route `httproute` writes, which `expose`
// may lower into.
const gatewayRouteKind = "v1/HTTPRoute"

// LoweringTargets implements oam.LoweringTargetDeclarer: the trait of the
// exposure the class of an "expose" trait selects.
func (ExposeRule) LoweringTargets() oam.LoweringTargets {
	return oam.LoweringTargets{TraitTypes: []string{"ingress", "httproute"}}
}
