package components

import (
	"fmt"
	"reflect"
	"slices"

	"github.com/go-kure/kure/pkg/kubernetes/victoriametrics"
	vmv1 "github.com/go-kure/kure/pkg/kubernetes/victoriametrics/api/v1"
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

// PropertySchema declares every top-level VLDistributedSpec field by its json name.
func (h *VLDistributedHandler) PropertySchema() map[string]oam.PropertySchema {
	return publishNestedRequired("vl-distributed", oam.DeclareBounds(
		vmSchema("VLDistributed", reflect.TypeFor[vmv1alpha1.VLDistributedSpec](), vmDistributedNotes("a VLCluster or VLSingle (backendType), a VLAgent and the remote write")),
		vmBounds(reflect.TypeFor[vmv1alpha1.VLDistributedSpec](), vmDistributedBoundsExtra)))
}

// vlZoneAgentImages are the images of a zone's agent: its spec has no
// componentVersion and the operator starts no config reloader for it.
func vlZoneAgentImages(a *vmv1alpha1.VLDistributedZoneAgentSpec) []vmImage {
	return vmCommonImages(&a.CommonAppsParams, nil, "", a.License, false)
}

// vlDistributedImages are the images the document names, each by its path: see
// vmDistributedImages.
func vlDistributedImages(spec *vmv1alpha1.VLDistributedSpec) []vmImage {
	images := vmDistributedPrefixed("vmauth.spec", vmAuthImages(&spec.VMAuth.Spec))
	part := func(at string, c *vmv1alpha1.VLDistributedZoneCluster, s *vmv1alpha1.VLDistributedZoneSingle, a *vmv1alpha1.VLDistributedZoneAgent) {
		images = append(images, vmDistributedPrefixed(at+".vlcluster.spec", vlClusterImages(&c.Spec))...)
		if s != nil && s.Spec != nil {
			images = append(images, vmDistributedPrefixed(at+".vlsingle.spec", vlSingleImages(s.Spec))...)
		}
		images = append(images, vmDistributedPrefixed(at+".vlagent.spec", vlZoneAgentImages(&a.Spec))...)
	}
	zc := &spec.ZoneCommon
	part("zoneCommon", &zc.VLCluster, zc.VLSingle, &zc.VLAgent)
	for i := range spec.Zones {
		z := &spec.Zones[i]
		part(fmt.Sprintf("zones[%d]", i), &z.VLCluster, z.VLSingle, &z.VLAgent)
	}
	return images
}

// enforceVLZoneAgent holds a zone's merged agent spec as enforceVMZoneAgent
// does. The operator starts no config reloader for a VLAgent, and its
// ClusterRole is made only for the log collector, which a zone's agent spec
// cannot enable.
func enforceVLZoneAgent(spec *vmv1alpha1.VLDistributedZoneAgentSpec, p oam.Policy) error {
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
func enforceVLDistributed(spec *vmv1alpha1.VLDistributedSpec, p oam.Policy) error {
	if err := enforceVMWalk(spec, p); err != nil {
		return err
	}
	if err := enforceDistributedAuth(&spec.VMAuth, p); err != nil {
		return err
	}
	for i := range spec.Zones {
		if err := enforceVLZone(spec, i, p); err != nil {
			return err
		}
	}
	return nil
}

// enforceVLZone holds what the operator builds for zone i: its database (a
// VLSingle under backendType VLSingle, else a VLCluster), its agent and the
// remote write it gives every agent.
func enforceVLZone(spec *vmv1alpha1.VLDistributedSpec, i int, p oam.Policy) error {
	zc, z := &spec.ZoneCommon, &spec.Zones[i]
	at := fmt.Sprintf("zones[%d]", i)
	if spec.BackendType == vmv1alpha1.VLDistributedBackendTypeVLSingle {
		var common, own *vmv1.VLSingleSpec
		if zc.VLSingle != nil {
			common = zc.VLSingle.Spec
		}
		if z.VLSingle != nil {
			own = z.VLSingle.Spec
		}
		merged, err := vmDistributedMerge(common, own, z.Name)
		if err != nil {
			return errors.Wrap(err, at+".vlsingle.spec")
		}
		if err := enforceVLSingle(merged, p); err != nil {
			return errors.Wrap(err, at+".vlsingle.spec")
		}
	} else {
		merged, err := vmDistributedMerge(&zc.VLCluster.Spec, &z.VLCluster.Spec, z.Name)
		if err != nil {
			return errors.Wrap(err, at+".vlcluster.spec")
		}
		if err := enforceVLCluster(merged, p); err != nil {
			return errors.Wrap(err, at+".vlcluster.spec")
		}
	}
	agent, err := vmDistributedMerge(&zc.VLAgent.Spec, &z.VLAgent.Spec, z.Name)
	if err != nil {
		return errors.Wrap(err, at+".vlagent.spec")
	}
	if err := enforceVLZoneAgent(agent, p); err != nil {
		return errors.Wrap(err, at+".vlagent.spec")
	}
	remote, err := vmDistributedMerge(&zc.RemoteWrite, &z.RemoteWrite, z.Name)
	if err != nil {
		return errors.Wrap(err, at+".remoteWrite")
	}
	return errors.Wrap(enforceVMWalk(remote, p), at+".remoteWrite")
}

// The label selectors a VLDistributed spec reaches, by path: see
// vmDistributedOpenSelectors. The agent's are the VLAgent's, of which the
// zone's agent spec has the pod and claim ones.
var vlDistributedOpenSelectors = slices.Concat(
	vmDistributedAuthSelectors(vmAuthOpenSelectors),
	vmDistributedUnder("vlcluster.spec", slices.Concat(vlClusterOpenSelectors, vlClusterCRDSelectors)),
	vmDistributedUnder("vlsingle.spec", slices.Concat(vlSingleOpenSelectors, vlSingleCRDSelectors)),
	vmDistributedUnder("vlagent.spec", slices.DeleteFunc(slices.Clone(vlAgentOpenSelectors), vmZoneAgentLacks)),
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
		required:          labelSelectorRequired(vlDistributedOpenSelectors...),
		generatedRequired: generatedKindRequired("vl-distributed"),
		validateAt: func(spec *vmv1alpha1.VLDistributedSpec, level oam.ImageReferenceLevel) error {
			return validateVMImages(vlDistributedImages(spec), level)
		},
		validate: func(spec *vmv1alpha1.VLDistributedSpec) error {
			return validateVMImages(vlDistributedImages(spec), oam.ImageLevelTagged)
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
