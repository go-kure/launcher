package components

import (
	"fmt"
	"reflect"
	"slices"

	"github.com/go-kure/kure/pkg/kubernetes/victoriametrics"
	vmv1alpha1 "github.com/go-kure/kure/pkg/kubernetes/victoriametrics/api/v1alpha1"
	"github.com/go-kure/kure/pkg/stack"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// VLDistributedHandler handles OAM vl-distributed components: the kind-named
// projection of an operator.victoriametrics.com/v1alpha1 VLDistributed, the
// VictoriaLogs counterpart of a VMDistributed (go-kure/launcher#1820): one
// VLCluster or VLSingle and one VLAgent for each zone behind one VMAuth.
//
// It is held as a VMDistributed is (vmdistributed.go). The operator creates no
// ClusterRole for the objects of a VLDistributed, so none is refused, and it
// starts no config reloader for a VLAgent (operator v0.76.0
// factory/vlagent/vlagent.go, 811 lines, names none), so the reloader limit of a
// VMDistributed does not arise.
type VLDistributedHandler struct{}

// CanHandle returns true for the vl-distributed component type.
func (h *VLDistributedHandler) CanHandle(componentType string) bool {
	return componentType == "vl-distributed"
}

// PropertySchema declares every field of a VLDistributedSpec by its json name, to
// the full depth.
func (h *VLDistributedHandler) PropertySchema() map[string]oam.PropertySchema {
	return vmDepthSchema("vl-distributed", h.declaredSchema)
}

// declaredSchema is what PropertySchema adds the fields of the API type to.
func (h *VLDistributedHandler) declaredSchema() map[string]oam.PropertySchema {
	return publishNestedRequired("vl-distributed", oam.DeclareBounds(
		vmSchema("VLDistributed", reflect.TypeFor[vmv1alpha1.VLDistributedSpec](), vmDistributedNotes("a VLCluster or VLSingle (backendType), a VLAgent and the remote write")),
		vmBounds(reflect.TypeFor[vmv1alpha1.VLDistributedSpec](), vmDistributedBoundsExtra)))
}

// vlZoneAgentImages are the images of a zone's agent: its spec has no
// componentVersion and the operator starts no config reloader for it.
func vlZoneAgentImages(a *vmv1alpha1.VLDistributedZoneAgentSpec) []vmImage {
	return vmCommonImages(&a.CommonAppsParams, nil, "", a.License, false)
}

// vlDistributedImages are the images the operator builds, each by its path: see
// vmDistributedImages (the VMAuth's only where the operator builds one). A document that cannot be built lists none: validation
// refuses it first (validateVLDistributed).
func vlDistributedImages(spec *vmv1alpha1.VLDistributedSpec) []vmImage {
	built, err := buildVLDistributed(spec)
	if err != nil {
		return nil
	}
	var images []vmImage
	if distributedAuthBuilt(spec.VMAuth.Enabled, len(built.zones)) {
		images = vmDistributedPrefixed("vmauth.spec", vmAuthImages(built.auth))
	}
	for i, z := range built.zones {
		at := fmt.Sprintf("zones[%d]", i)
		if z.single != nil {
			images = append(images, vmDistributedPrefixed(at+".vlsingle.spec", vlSingleImages(z.single))...)
		} else {
			images = append(images, vmDistributedPrefixed(at+".vlcluster.spec", vlClusterImages(z.cluster))...)
		}
		images = append(images, vmDistributedPrefixed(at+".vlagent.spec", vlZoneAgentImages(z.agent))...)
	}
	return images
}

// validateVLDistributed refuses a document that cannot be built, and holds each
// image the operator builds to level.
func validateVLDistributed(spec *vmv1alpha1.VLDistributedSpec, level oam.ImageReferenceLevel) error {
	built, err := buildVLDistributed(spec)
	if err != nil {
		return err
	}
	for i, z := range built.zones {
		if err := validateVLZoneSelectors(z, fmt.Sprintf("zones[%d]", i)); err != nil {
			return err
		}
	}
	return validateVMImages(vlDistributedImages(spec), level)
}

// validateVLZoneSelectors is validateVMZoneSelectors for a zone of a VLDistributed.
func validateVLZoneSelectors(z vlZoneBuilt, at string) error {
	if z.single != nil {
		if err := refuseUnsetSelectorFields(z.single, vlDistributedSingleRequired); err != nil {
			return errors.Wrap(err, at+".vlsingle.spec")
		}
	} else if err := refuseUnsetSelectorFields(z.cluster, vlDistributedClusterRequired); err != nil {
		return errors.Wrap(err, at+".vlcluster.spec")
	}
	return errors.Wrap(refuseUnsetSelectorFields(z.agent, vlDistributedAgentRequired), at+".vlagent.spec")
}

// enforceVLZoneAgent holds a zone's merged agent spec as enforceVMZoneAgent
// does. The operator starts no config reloader for a VLAgent, and its
// ClusterRole is made only for the log collector, which a zone's agent spec
// cannot enable.
func enforceVLZoneAgent(spec *vmv1alpha1.VLDistributedZoneAgentSpec, p oam.EnvironmentPolicy) error {
	if err := enforceMaxReplicas(vmReplicaCount(spec.ReplicaCount), p.MaxReplicas()); err != nil {
		return errors.Wrap(err, "replicaCount")
	}
	if err := enforceHostNamespaces(PodSpecConfig{PodSpec: corev1.PodSpec{HostNetwork: spec.HostNetwork}}, p); err != nil {
		return err
	}
	if err := refuseVMVPA(spec.VPA, p); err != nil {
		return err
	}
	if err := refuseVMDefaultResources(vmCommonResources(&spec.CommonAppsParams, nil, false), p); err != nil {
		return err
	}
	if err := enforceVMImages(vlZoneAgentImages(spec), p); err != nil {
		return err
	}
	return enforceVMWalk(spec, p)
}

// enforceVLDistributed holds a VLDistributed to the policy: see
// enforceVMDistributed.
func enforceVLDistributed(spec *vmv1alpha1.VLDistributedSpec, p oam.EnvironmentPolicy) error {
	built, err := buildVLDistributed(spec)
	if err != nil {
		return err
	}
	written := spec
	if len(built.zones) == 0 {
		// No VMAuth is built, so its written spec is held for credentials alone.
		off := false
		written = spec.DeepCopy()
		written.VMAuth.Enabled = &off
	}
	if err := enforceVMWalk(written, p); err != nil {
		return err
	}
	if err := enforceDistributedAuth(spec.VMAuth.Enabled, built.auth, len(built.zones), p); err != nil {
		return err
	}
	for i, z := range built.zones {
		if err := enforceVLZone(z, fmt.Sprintf("zones[%d]", i), p); err != nil {
			return err
		}
	}
	return nil
}

// enforceVLZone holds what the operator builds for one zone, named at: its
// database (a VLSingle under backendType VLSingle, else a VLCluster), its agent
// and the remote write it gives every agent.
func enforceVLZone(z vlZoneBuilt, at string, p oam.EnvironmentPolicy) error {
	if z.single != nil {
		if err := enforceVLSingle(z.single, p); err != nil {
			return errors.Wrap(err, at+".vlsingle.spec")
		}
	} else if err := enforceVLCluster(z.cluster, p); err != nil {
		return errors.Wrap(err, at+".vlcluster.spec")
	}
	if err := enforceVLZoneAgent(z.agent, p); err != nil {
		return errors.Wrap(err, at+".vlagent.spec")
	}
	return errors.Wrap(enforceVMWalk(z.remote, p), at+".remoteWrite")
}

// The label selectors a VLDistributed spec reaches, by path: see
// vmDistributedOpenSelectors. The agent's are the VLAgent's, of which the
// zone's agent spec has the pod and claim ones.
var vlDistributedOpenSelectors = slices.Concat(
	vmDistributedAuthSelectors(vmAuthOpenSelectors),
	vmDistributedUnder("vlcluster.spec", vlDistributedClusterSelectors),
	vmDistributedUnder("vlsingle.spec", vlDistributedSingleSelectors),
	vmDistributedUnder("vlagent.spec", vlDistributedAgentSelectors),
)

// The selectors of each part of a zone, by path below the part's spec: the part
// is merged for each zone, so they are read on the built zones
// (validateVLZoneSelectors) and not on the written tree.
var (
	vlDistributedClusterSelectors = slices.Concat(vlClusterOpenSelectors, vlClusterCRDSelectors)
	vlDistributedSingleSelectors  = slices.Concat(vlSingleOpenSelectors, vlSingleCRDSelectors)
	vlDistributedAgentSelectors   = slices.DeleteFunc(slices.Clone(vlAgentOpenSelectors), vmZoneAgentLacks)

	vlDistributedClusterRequired = labelSelectorRequired(vlDistributedClusterSelectors...)
	vlDistributedSingleRequired  = labelSelectorRequired(vlDistributedSingleSelectors...)
	vlDistributedAgentRequired   = labelSelectorRequired(vlDistributedAgentSelectors...)
)

// vlDistributedCRDSelectors are the label selectors the VLDistributed CRD describes.
var vlDistributedCRDSelectors = slices.Concat(
	vmDistributedAuthSelectors(vmAuthCRDSelectors),
	vmDistributedUnder("vlagent.spec", slices.DeleteFunc(slices.Clone(vlAgentCRDSelectors), vmZoneAgentLacks)),
)

// vlDistributedRequiredText: see vmSingleRequiredText.
var vlDistributedRequiredText = labelSelectorRequired(vlDistributedCRDSelectors...)

// vlDistributedDefaultedZeros: see vmDistributedDefaultedZeros.
var vlDistributedDefaultedZeros = vmDistributedZeros(vlClusterDefaultedZeros, "vlcluster", nil, "vlagent")

// vlDistributedKindValue is the vl-distributed kind: see policyHeldKind.
var vlDistributedKindValue = &policyHeldKind[vmv1alpha1.VLDistributedSpec]{
	policyFreeKind: policyFreeKind[vmv1alpha1.VLDistributedSpec]{
		upstream:          "operator.victoriametrics.com/v1alpha1 VLDistributedSpec",
		defaultedZeros:    vlDistributedDefaultedZeros,
		required:          labelSelectorRequired(vmDistributedAuthSelectors(vmAuthOpenSelectors)...),
		generatedRequired: generatedKindRequired("vl-distributed"),
		validateAt:        validateVLDistributed,
		validate: func(spec *vmv1alpha1.VLDistributedSpec) error {
			return validateVLDistributed(spec, oam.ImageLevelTagged)
		},
		images: func(spec *vmv1alpha1.VLDistributedSpec) []oam.ImageReference {
			return vmImageReferences(vlDistributedImages(spec))
		},
		build: func(name, namespace string, spec *vmv1alpha1.VLDistributedSpec) client.Object {
			obj := victoriametrics.CreateVLDistributed(name, namespace)
			obj.Spec = *spec.DeepCopySpec()
			return obj
		},
	},
	enforce: enforceVLDistributed,
}

// ToApplicationConfig decodes an OAM vl-distributed component into its config.
func (h *VLDistributedHandler) ToApplicationConfig(component *oam.Component, _ string) (stack.ApplicationConfig, error) {
	return vlDistributedKindValue.config(component)
}

// ContractMetadata declares the vl-distributed kind's contract.
func (h *VLDistributedHandler) ContractMetadata() oam.ContractMetadata {
	return contract("vl-distributed")
}

// ComponentObject declares the vl-distributed kind's VLDistributed.
func (h *VLDistributedHandler) ComponentObject() (schema.GroupKind, oam.ObjectScope) {
	return schema.GroupKind{Group: vmGroupName, Kind: "VLDistributed"}, oam.ObjectScopeNamespaced
}
