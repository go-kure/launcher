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

// VTSingleHandler handles OAM vt-single components: the kind-named projection of an
// operator.victoriametrics.com/v1 VTSingle, the single-node VictoriaTraces database the operator runs
// (go-kure/launcher#1820).
//
// Its properties are exactly the top-level fields of VTSingleSpec, decoded and
// emitted as VMSingleHandler's are (vmsingle.go). The environment policy holds the
// replica count, the images the object names, and every place of the walk in
// vm_common.go. The operator starts no config reloader for a VTSingle, and
// creates no Role or ClusterRole for it.
type VTSingleHandler struct{}

// CanHandle returns true for the vt-single component type.
func (h *VTSingleHandler) CanHandle(componentType string) bool {
	return componentType == "vt-single"
}

// vtSingleBoundsExtra are the classes of the properties the walk does not reach: see
// vmSingleBoundsExtra.
var vtSingleBoundsExtra = map[string][]oam.RefusalClass{
	"replicaCount": {oam.RefusalReplicaMaximum},
	"hostNetwork":  {oam.RefusalHostNamespace},
	"image":        {oam.RefusalRegistry},
	"vpa":          {oam.RefusalResourceMaximum},
}

// PropertySchema declares every top-level VTSingleSpec field by its json name,
// and every field below it.
func (h *VTSingleHandler) PropertySchema() map[string]oam.PropertySchema {
	return vmDepthSchema("vt-single", h.declaredSchema)
}

// declaredSchema declares the top-level fields.
func (h *VTSingleHandler) declaredSchema() map[string]oam.PropertySchema {
	notes := map[string]string{
		"replicaCount":    "Held to the policy's replica maximum.",
		"image":           "Under a registry allowlist it is held to it, and a repository left out is refused, since the operator then chooses the image. A digest goes in `tag`, as `sha256:<hex>`.",
		"resources":       "The cpu and memory limits and requests are held to the policy's maxima.",
		"securityContext": "privileged, the capabilities it adds and windowsOptions.hostProcess are held to the policy.",
		"volumes":         "A hostPath volume is refused unless the policy allows host paths; the storage request of an ephemeral volume's claim is held to the storage maximum.",
		"vpa":             "Refused where the policy bounds cpu or memory: the operator's VerticalPodAutoscaler changes the pods' resources after admission.",
	}
	return publishNestedRequired("vt-single", oam.DeclareBounds(
		vmSchema("VTSingle", reflect.TypeFor[vmv1.VTSingleSpec](), notes),
		vmBounds(reflect.TypeFor[vmv1.VTSingleSpec](), vtSingleBoundsExtra)))
}

// vtSingleImages are the images a VTSingle names, or leaves to the operator.
func vtSingleImages(spec *vmv1.VTSingleSpec) []vmImage {
	return vmCommonImages(&spec.CommonAppsParams, nil, spec.ComponentVersion, nil, false)
}

// enforceVTSingle holds a VTSingle to the policy.
func enforceVTSingle(spec *vmv1.VTSingleSpec, p oam.EnvironmentPolicy) error {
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
	if err := enforceVMImages(vtSingleImages(spec), p); err != nil {
		return err
	}
	return enforceVMWalk(spec, p)
}

// The label selectors a VTSingle spec reaches, by path: see vmSingleOpenSelectors.
var vtSingleOpenSelectors = []string{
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

var vtSingleCRDSelectors = []string{
	"networkPolicy.egress[].to[].namespaceSelector",
	"networkPolicy.egress[].to[].podSelector",
	"networkPolicy.ingress[].from[].namespaceSelector",
	"networkPolicy.ingress[].from[].podSelector",
	"storage.selector",
}

// vtSingleRequiredText: see vmSingleRequiredText.
var vtSingleRequiredText = labelSelectorRequired(vtSingleCRDSelectors...)

// vtSingleKindValue is the vt-single kind: see policyHeldKind.
var vtSingleKindValue = &policyHeldKind[vmv1.VTSingleSpec]{
	policyFreeKind: policyFreeKind[vmv1.VTSingleSpec]{
		upstream:          "operator.victoriametrics.com/v1 VTSingleSpec",
		required:          labelSelectorRequired(vtSingleOpenSelectors...),
		generatedRequired: generatedKindRequired("vt-single"),
		validateAt: func(spec *vmv1.VTSingleSpec, level oam.ImageReferenceLevel) error {
			return validateVMImages(vtSingleImages(spec), level)
		},
		validate: func(spec *vmv1.VTSingleSpec) error {
			return validateVMImages(vtSingleImages(spec), oam.ImageLevelTagged)
		},
		images: func(spec *vmv1.VTSingleSpec) []oam.ImageReference {
			return vmImageReferences(vtSingleImages(spec))
		},
		build: func(name, namespace string, spec *vmv1.VTSingleSpec) client.Object {
			obj := victoriametrics.CreateVTSingle(name, namespace)
			obj.Spec = *spec.DeepCopySpec()
			return obj
		},
	},
	enforce: enforceVTSingle,
}

// ToApplicationConfig decodes an OAM vt-single component into its config.
func (h *VTSingleHandler) ToApplicationConfig(component *oam.Component, _ string) (stack.ApplicationConfig, error) {
	return vtSingleKindValue.config(component)
}

// ContractMetadata declares the vt-single kind's contract.
func (h *VTSingleHandler) ContractMetadata() oam.ContractMetadata { return contract("vt-single") }

// ComponentObject declares the vt-single kind's VTSingle.
func (h *VTSingleHandler) ComponentObject() (schema.GroupKind, oam.ObjectScope) {
	return vmKind("VTSingle"), oam.ObjectScopeNamespaced
}
