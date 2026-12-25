package components

import (
	"reflect"

	"github.com/go-kure/kure/pkg/kubernetes/victoriametrics"
	vmv1 "github.com/go-kure/kure/pkg/kubernetes/victoriametrics/api/v1"
	"github.com/go-kure/kure/pkg/stack"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// VMAnomalyHandler handles OAM vm-anomaly components: the kind-named projection
// of an operator.victoriametrics.com/v1 VMAnomaly, the anomaly detector the
// operator runs (go-kure/launcher#1820).
//
// Its properties are exactly the top-level fields of VMAnomalySpec, decoded and
// emitted as VMSingleHandler's are (vmsingle.go). The environment policy holds
// the replica count of each shard, the host network, the vpa section, the
// images the object names, a configuration written in the object, and every
// place of the walk in vm_common.go. The operator starts no config reloader for
// a VMAnomaly, and creates no Role or ClusterRole for it. Launcher checks
// neither the licence nor a configuration. The operator refuses the object
// without a licence (operator v0.76.0 VMAnomaly.Validate), and fails its
// reconciliation without a configuration (config.ParsedObjects.Load), which
// admission does not catch.
type VMAnomalyHandler struct{}

// CanHandle returns true for the vm-anomaly component type.
func (h *VMAnomalyHandler) CanHandle(componentType string) bool {
	return componentType == "vm-anomaly"
}

// vmAnomalyBoundsExtra are the classes of the properties the walk does not
// reach: see vmSingleBoundsExtra. configRawYaml is a whole vmanomaly
// configuration as one string.
var vmAnomalyBoundsExtra = map[string][]oam.RefusalClass{
	"replicaCount":  {oam.RefusalReplicaMaximum},
	"hostNetwork":   {oam.RefusalHostNamespace},
	"image":         {oam.RefusalRegistry},
	"vpa":           {oam.RefusalResourceMaximum},
	"configRawYaml": {oam.RefusalExplicitSecret},
}

// PropertySchema declares every top-level VMAnomalySpec field by its json name,
// and every field below it.
func (h *VMAnomalyHandler) PropertySchema() map[string]oam.PropertySchema {
	return vmDepthSchema("vm-anomaly", h.declaredSchema)
}

// declaredSchema declares the top-level fields.
func (h *VMAnomalyHandler) declaredSchema() map[string]oam.PropertySchema {
	notes := map[string]string{
		"replicaCount":    "Held to the policy's replica maximum, for each shard.",
		"image":           "Under a registry allowlist it is held to it, and a repository left out is refused, since the operator then chooses the image. A digest goes in `tag`, as `sha256:<hex>`.",
		"resources":       "The cpu and memory limits and requests are held to the policy's maxima.",
		"securityContext": "privileged, the capabilities it adds and windowsOptions.hostProcess are held to the policy.",
		"volumes":         "A hostPath volume is refused unless the policy allows host paths; the storage request of an ephemeral volume's claim is held to the storage maximum.",
		"vpa":             "Refused where the policy bounds cpu or memory: the operator's VerticalPodAutoscaler changes the pods' resources after admission.",
		"configRawYaml":   "Refused where the policy forbids explicit secrets: a whole configuration in the object can hold any credential. Use configSecret.",
		"license":         "The operator refuses a VMAnomaly with no licence (acceptEULA, key or keyRef); key is refused where the policy forbids explicit secrets.",
	}
	return publishNestedRequired("vm-anomaly", oam.DeclareBounds(
		vmSchema("VMAnomaly", reflect.TypeFor[vmv1.VMAnomalySpec](), notes),
		vmBounds(reflect.TypeFor[vmv1.VMAnomalySpec](), vmAnomalyBoundsExtra)))
}

// vmAnomalyImages are the images a VMAnomaly names, or leaves to the operator.
// The operator gives an image with no tag the componentVersion, with the
// enterprise suffix where a licence is provided (build/defaults.go
// addVMAnomalyDefaults, v0.76.0).
func vmAnomalyImages(spec *vmv1.VMAnomalySpec) []vmImage {
	return vmCommonImages(&spec.CommonAppsParams, nil, spec.ComponentVersion, spec.License, false)
}

// enforceVMAnomaly holds a VMAnomaly to the policy. The operator runs one
// StatefulSet of replicaCount pods for each shard (factory/vmanomaly), so the
// maximum holds each shard, as it does a VMAgent's.
func enforceVMAnomaly(spec *vmv1.VMAnomalySpec, p oam.EnvironmentPolicy) error {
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
	if spec.ConfigRawYaml != "" {
		if err := refuseVMLiteralCredential("configRawYaml", "configSecret", p); err != nil {
			return err
		}
	}
	if err := enforceVMImages(vmAnomalyImages(spec), p); err != nil {
		return err
	}
	return enforceVMWalk(spec, p)
}

// vmAnomalyKindValue is the vm-anomaly kind: see policyHeldKind.
var vmAnomalyKindValue = &policyHeldKind[vmv1.VMAnomalySpec]{
	policyFreeKind: policyFreeKind[vmv1.VMAnomalySpec]{
		upstream:          "operator.victoriametrics.com/v1 VMAnomalySpec",
		required:          labelSelectorRequired(vmAnomalyOpenSelectors...),
		generatedRequired: generatedKindRequired("vm-anomaly"),
		validateAt: func(spec *vmv1.VMAnomalySpec, level oam.ImageReferenceLevel) error {
			return validateVMImages(vmAnomalyImages(spec), level)
		},
		validate: func(spec *vmv1.VMAnomalySpec) error {
			return validateVMImages(vmAnomalyImages(spec), oam.ImageLevelTagged)
		},
		images: func(spec *vmv1.VMAnomalySpec) []oam.ImageReference {
			return vmImageReferences(vmAnomalyImages(spec))
		},
		build: func(name, namespace string, spec *vmv1.VMAnomalySpec) client.Object {
			obj := victoriametrics.CreateVMAnomaly(name, namespace)
			obj.Spec = *spec.DeepCopySpec()
			return obj
		},
	},
	enforce: enforceVMAnomaly,
}

// ToApplicationConfig decodes an OAM vm-anomaly component into its config.
func (h *VMAnomalyHandler) ToApplicationConfig(component *oam.Component, _ string) (stack.ApplicationConfig, error) {
	return vmAnomalyKindValue.config(component)
}

// ContractMetadata declares the vm-anomaly kind's contract.
func (h *VMAnomalyHandler) ContractMetadata() oam.ContractMetadata { return contract("vm-anomaly") }

// ComponentObject declares the vm-anomaly kind's VMAnomaly.
func (h *VMAnomalyHandler) ComponentObject() (schema.GroupKind, oam.ObjectScope) {
	return vmKind("VMAnomaly"), oam.ObjectScopeNamespaced
}

// The label selectors a VMAnomaly spec reaches, by path: see vmSingleOpenSelectors.
var vmAnomalyOpenSelectors = []string{
	"affinity.podAffinity.preferredDuringSchedulingIgnoredDuringExecution[].podAffinityTerm.labelSelector",
	"affinity.podAffinity.preferredDuringSchedulingIgnoredDuringExecution[].podAffinityTerm.namespaceSelector",
	"affinity.podAffinity.requiredDuringSchedulingIgnoredDuringExecution[].labelSelector",
	"affinity.podAffinity.requiredDuringSchedulingIgnoredDuringExecution[].namespaceSelector",
	"affinity.podAntiAffinity.preferredDuringSchedulingIgnoredDuringExecution[].podAffinityTerm.labelSelector",
	"affinity.podAntiAffinity.preferredDuringSchedulingIgnoredDuringExecution[].podAffinityTerm.namespaceSelector",
	"affinity.podAntiAffinity.requiredDuringSchedulingIgnoredDuringExecution[].labelSelector",
	"affinity.podAntiAffinity.requiredDuringSchedulingIgnoredDuringExecution[].namespaceSelector",
	"serviceScrapeSpec.selector",
	"topologySpreadConstraints[].labelSelector",
	"volumes[].ephemeral.volumeClaimTemplate.spec.selector",
	"volumes[].projected.sources[].clusterTrustBundle.labelSelector",
}

// vmAnomalyCRDSelectors are the label selectors the VMAnomaly CRD describes.
var vmAnomalyCRDSelectors = append([]string{
	"claimTemplates[].spec.selector",
	"configNamespaceSelector",
	"configSelector",
	"storage.volumeClaimTemplate.spec.selector",
}, vmNetworkPolicySelectors...)

// vmAnomalyRequiredText: see vmSingleRequiredText.
var vmAnomalyRequiredText = labelSelectorRequired(vmAnomalyCRDSelectors...)
