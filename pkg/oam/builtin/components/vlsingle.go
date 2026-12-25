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

// VLSingleHandler handles OAM vl-single components: the kind-named projection of an
// operator.victoriametrics.com/v1 VLSingle, the single-node VictoriaLogs database the operator runs
// (go-kure/launcher#1820).
//
// Its properties are exactly the top-level fields of VLSingleSpec, decoded and
// emitted as VMSingleHandler's are (vmsingle.go). The environment policy holds the
// replica count, the images the object names, and every place of the walk in
// vm_common.go. The operator starts no config reloader for a VLSingle, and
// creates no Role or ClusterRole for it.
type VLSingleHandler struct{}

// CanHandle returns true for the vl-single component type.
func (h *VLSingleHandler) CanHandle(componentType string) bool {
	return componentType == "vl-single"
}

// vlSingleBoundsExtra are the classes of the properties the walk does not reach: see
// vmSingleBoundsExtra.
var vlSingleBoundsExtra = map[string][]oam.RefusalClass{
	"replicaCount": {oam.RefusalReplicaMaximum},
	"hostNetwork":  {oam.RefusalHostNamespace},
	"image":        {oam.RefusalRegistry},
	"vpa":          {oam.RefusalResourceMaximum},
}

// PropertySchema declares every top-level VLSingleSpec field by its json name,
// and every field below it.
func (h *VLSingleHandler) PropertySchema() map[string]oam.PropertySchema {
	return vmDepthSchema("vl-single", h.declaredSchema)
}

// declaredSchema declares the top-level fields.
func (h *VLSingleHandler) declaredSchema() map[string]oam.PropertySchema {
	notes := map[string]string{
		"replicaCount":    "Held to the policy's replica maximum.",
		"image":           "Under a registry allowlist it is held to it, and a repository left out is refused, since the operator then chooses the image. A digest goes in `tag`, as `sha256:<hex>`.",
		"resources":       "The cpu and memory limits and requests are held to the policy's maxima.",
		"securityContext": "privileged, the capabilities it adds and windowsOptions.hostProcess are held to the policy.",
		"volumes":         "A hostPath volume is refused unless the policy allows host paths; the storage request of an ephemeral volume's claim is held to the storage maximum.",
		"vpa":             "Refused where the policy bounds cpu or memory: the operator's VerticalPodAutoscaler changes the pods' resources after admission.",
	}
	return publishNestedRequired("vl-single", oam.DeclareBounds(
		vmSchema("VLSingle", reflect.TypeFor[vmv1.VLSingleSpec](), notes),
		vmBounds(reflect.TypeFor[vmv1.VLSingleSpec](), vlSingleBoundsExtra)))
}

// vlSingleImages are the images a VLSingle names, or leaves to the operator.
func vlSingleImages(spec *vmv1.VLSingleSpec) []vmImage {
	return vmCommonImages(&spec.CommonAppsParams, nil, spec.ComponentVersion, spec.License, false)
}

// enforceVLSingle holds a VLSingle to the policy.
func enforceVLSingle(spec *vmv1.VLSingleSpec, p oam.EnvironmentPolicy) error {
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
	if err := enforceVMImages(vlSingleImages(spec), p); err != nil {
		return err
	}
	return enforceVMWalk(spec, p)
}

// The label selectors a VLSingle spec reaches, by path: see vmSingleOpenSelectors.
var vlSingleOpenSelectors = []string{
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

var vlSingleCRDSelectors = []string{
	"networkPolicy.egress[].to[].namespaceSelector",
	"networkPolicy.egress[].to[].podSelector",
	"networkPolicy.ingress[].from[].namespaceSelector",
	"networkPolicy.ingress[].from[].podSelector",
	"storage.selector",
}

// vlSingleRequiredText: see vmSingleRequiredText.
var vlSingleRequiredText = labelSelectorRequired(vlSingleCRDSelectors...)

// vlSingleKindValue is the vl-single kind: see policyHeldKind.
var vlSingleKindValue = &policyHeldKind[vmv1.VLSingleSpec]{
	policyFreeKind: policyFreeKind[vmv1.VLSingleSpec]{
		upstream:          "operator.victoriametrics.com/v1 VLSingleSpec",
		required:          labelSelectorRequired(vlSingleOpenSelectors...),
		generatedRequired: generatedKindRequired("vl-single"),
		validateAt: func(spec *vmv1.VLSingleSpec, level oam.ImageReferenceLevel) error {
			return validateVMImages(vlSingleImages(spec), level)
		},
		validate: func(spec *vmv1.VLSingleSpec) error {
			return validateVMImages(vlSingleImages(spec), oam.ImageLevelTagged)
		},
		images: func(spec *vmv1.VLSingleSpec) []oam.ImageReference {
			return vmImageReferences(vlSingleImages(spec))
		},
		build: func(name, namespace string, spec *vmv1.VLSingleSpec) client.Object {
			obj := victoriametrics.CreateVLSingle(name, namespace)
			obj.Spec = *spec.DeepCopySpec()
			return obj
		},
	},
	enforce: enforceVLSingle,
}

// ToApplicationConfig decodes an OAM vl-single component into its config.
func (h *VLSingleHandler) ToApplicationConfig(component *oam.Component, _ string) (stack.ApplicationConfig, error) {
	return vlSingleKindValue.config(component)
}

// ContractMetadata declares the vl-single kind's contract.
func (h *VLSingleHandler) ContractMetadata() oam.ContractMetadata { return contract("vl-single") }

// ComponentObject declares the vl-single kind's VLSingle.
func (h *VLSingleHandler) ComponentObject() (schema.GroupKind, oam.ObjectScope) {
	return vmKind("VLSingle"), oam.ObjectScopeNamespaced
}
