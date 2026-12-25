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

// VTAgentHandler handles OAM vt-agent components: the kind-named projection of an
// operator.victoriametrics.com/v1 VTAgent, the VictoriaTraces agent the operator runs
// (go-kure/launcher#1820).
//
// Its properties are exactly the top-level fields of VTAgentSpec, decoded and
// emitted as VMSingleHandler's are (vmsingle.go). The environment policy holds the
// replica count, the images the object names, and every place of the walk in
// vm_common.go. The operator starts no config reloader for a VTAgent, and
// creates no Role or ClusterRole for it.
type VTAgentHandler struct{}

// CanHandle returns true for the vt-agent component type.
func (h *VTAgentHandler) CanHandle(componentType string) bool {
	return componentType == "vt-agent"
}

// vtAgentBoundsExtra are the classes of the properties the walk does not reach: see
// vmSingleBoundsExtra.
var vtAgentBoundsExtra = map[string][]oam.RefusalClass{
	"replicaCount": {oam.RefusalReplicaMaximum},
	"hostNetwork":  {oam.RefusalHostNamespace},
	"image":        {oam.RefusalRegistry},
	"vpa":          {oam.RefusalResourceMaximum},
}

// PropertySchema declares every top-level VTAgentSpec field by its json name,
// and every field below it.
func (h *VTAgentHandler) PropertySchema() map[string]oam.PropertySchema {
	return vmDepthSchema("vt-agent", h.declaredSchema)
}

// declaredSchema declares the top-level fields.
func (h *VTAgentHandler) declaredSchema() map[string]oam.PropertySchema {
	notes := map[string]string{
		"replicaCount":    "Held to the policy's replica maximum.",
		"image":           "Under a registry allowlist it is held to it, and a repository left out is refused, since the operator then chooses the image. A digest goes in `tag`, as `sha256:<hex>`.",
		"resources":       "The cpu and memory limits and requests are held to the policy's maxima.",
		"securityContext": "privileged, the capabilities it adds and windowsOptions.hostProcess are held to the policy.",
		"volumes":         "A hostPath volume is refused unless the policy allows host paths; the storage request of an ephemeral volume's claim is held to the storage maximum.",
		"vpa":             "Refused where the policy bounds cpu or memory: the operator's VerticalPodAutoscaler changes the pods' resources after admission.",
	}
	return publishNestedRequired("vt-agent", oam.DeclareBounds(
		vmSchema("VTAgent", reflect.TypeFor[vmv1.VTAgentSpec](), notes),
		vmBounds(reflect.TypeFor[vmv1.VTAgentSpec](), vtAgentBoundsExtra)))
}

// vtAgentImages are the images a VTAgent names, or leaves to the operator.
func vtAgentImages(spec *vmv1.VTAgentSpec) []vmImage {
	return vmCommonImages(&spec.CommonAppsParams, nil, spec.ComponentVersion, nil, false)
}

// enforceVTAgent holds a VTAgent to the policy.
func enforceVTAgent(spec *vmv1.VTAgentSpec, p oam.EnvironmentPolicy) error {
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
	if err := enforceVMImages(vtAgentImages(spec), p); err != nil {
		return err
	}
	return enforceVMWalk(spec, p)
}

// The label selectors a VTAgent spec reaches, by path: see vmSingleOpenSelectors.
var vtAgentOpenSelectors = []string{
	"affinity.podAffinity.preferredDuringSchedulingIgnoredDuringExecution[].podAffinityTerm.labelSelector",
	"affinity.podAffinity.preferredDuringSchedulingIgnoredDuringExecution[].podAffinityTerm.namespaceSelector",
	"affinity.podAffinity.requiredDuringSchedulingIgnoredDuringExecution[].labelSelector",
	"affinity.podAffinity.requiredDuringSchedulingIgnoredDuringExecution[].namespaceSelector",
	"affinity.podAntiAffinity.preferredDuringSchedulingIgnoredDuringExecution[].podAffinityTerm.labelSelector",
	"affinity.podAntiAffinity.preferredDuringSchedulingIgnoredDuringExecution[].podAffinityTerm.namespaceSelector",
	"affinity.podAntiAffinity.requiredDuringSchedulingIgnoredDuringExecution[].labelSelector",
	"affinity.podAntiAffinity.requiredDuringSchedulingIgnoredDuringExecution[].namespaceSelector",
	"topologySpreadConstraints[].labelSelector",
	"volumes[].ephemeral.volumeClaimTemplate.spec.selector",
	"volumes[].projected.sources[].clusterTrustBundle.labelSelector",
}

var vtAgentCRDSelectors = []string{
	"claimTemplates[].spec.selector",
	"networkPolicy.egress[].to[].namespaceSelector",
	"networkPolicy.egress[].to[].podSelector",
	"networkPolicy.ingress[].from[].namespaceSelector",
	"networkPolicy.ingress[].from[].podSelector",
	"serviceScrapeSpec.selector",
	"storage.volumeClaimTemplate.spec.selector",
}

// vtAgentRequiredText: see vmSingleRequiredText.
var vtAgentRequiredText = labelSelectorRequired(vtAgentCRDSelectors...)

// vtAgentKindValue is the vt-agent kind: see policyHeldKind.
var vtAgentKindValue = &policyHeldKind[vmv1.VTAgentSpec]{
	policyFreeKind: policyFreeKind[vmv1.VTAgentSpec]{
		upstream:          "operator.victoriametrics.com/v1 VTAgentSpec",
		required:          labelSelectorRequired(vtAgentOpenSelectors...),
		generatedRequired: generatedKindRequired("vt-agent"),
		validateAt: func(spec *vmv1.VTAgentSpec, level oam.ImageReferenceLevel) error {
			return validateVMImages(vtAgentImages(spec), level)
		},
		validate: func(spec *vmv1.VTAgentSpec) error {
			return validateVMImages(vtAgentImages(spec), oam.ImageLevelTagged)
		},
		images: func(spec *vmv1.VTAgentSpec) []oam.ImageReference {
			return vmImageReferences(vtAgentImages(spec))
		},
		build: func(name, namespace string, spec *vmv1.VTAgentSpec) client.Object {
			obj := victoriametrics.CreateVTAgent(name, namespace)
			obj.Spec = *spec.DeepCopySpec()
			return obj
		},
	},
	enforce: enforceVTAgent,
}

// ToApplicationConfig decodes an OAM vt-agent component into its config.
func (h *VTAgentHandler) ToApplicationConfig(component *oam.Component, _ string) (stack.ApplicationConfig, error) {
	return vtAgentKindValue.config(component)
}

// ContractMetadata declares the vt-agent kind's contract.
func (h *VTAgentHandler) ContractMetadata() oam.ContractMetadata { return contract("vt-agent") }

// ComponentObject declares the vt-agent kind's VTAgent.
func (h *VTAgentHandler) ComponentObject() (schema.GroupKind, oam.ObjectScope) {
	return vmKind("VTAgent"), oam.ObjectScopeNamespaced
}
