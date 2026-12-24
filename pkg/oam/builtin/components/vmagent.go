package components

import (
	"reflect"

	"github.com/go-kure/kure/pkg/kubernetes/victoriametrics"
	vmv1beta1 "github.com/go-kure/kure/pkg/kubernetes/victoriametrics/api/v1beta1"
	"github.com/go-kure/kure/pkg/stack"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// VMAgentHandler handles OAM vm-agent components: the kind-named projection of
// an operator.victoriametrics.com/v1beta1 VMAgent, the agent the operator runs to
// scrape targets and write samples to remote storage (go-kure/launcher#1820).
//
// Its properties are exactly the top-level fields of VMAgentSpec, decoded and
// emitted as VMSingleHandler's are (vmsingle.go). The environment policy holds the
// replica count and the autoscaler's bounds, the images the object names, the
// cluster-wide permissions the operator creates for it, and every place of the
// walk in vm_common.go.
type VMAgentHandler struct{}

// CanHandle returns true for the vm-agent component type.
func (h *VMAgentHandler) CanHandle(componentType string) bool {
	return componentType == "vm-agent"
}

// vmAgentBoundsExtra are the classes of the properties the walk does not reach:
// see vmSingleBoundsExtra. The refusal of the operator's cluster-wide
// permissions (refuseVMClusterRBAC) is of the object kind class, which is about
// the kind as a whole, so no property declares it.
var vmAgentBoundsExtra = map[string][]oam.RefusalClass{
	"replicaCount":           {oam.RefusalReplicaMaximum},
	"hpa":                    {oam.RefusalReplicaMaximum},
	"hostNetwork":            {oam.RefusalHostNamespace},
	"image":                  {oam.RefusalRegistry},
	"configReloaderImage":    {oam.RefusalRegistry},
	"configReloaderImageTag": {oam.RefusalRegistry},
	"vpa":                    {oam.RefusalResourceMaximum},
}

// PropertySchema declares every top-level VMAgentSpec field by its json name,
// and every field below it.
func (h *VMAgentHandler) PropertySchema() map[string]oam.PropertySchema {
	return vmDepthSchema("vm-agent", h.declaredSchema)
}

// declaredSchema declares the top-level fields.
func (h *VMAgentHandler) declaredSchema() map[string]oam.PropertySchema {
	notes := map[string]string{
		"replicaCount":       "Held to the policy's replica maximum, for each shard.",
		"hpa":                "maxReplicas and minReplicas are held to the policy's replica maximum.",
		"image":              "Under a registry allowlist it is held to it, and a repository left out is refused, since the operator then chooses the image. A digest goes in `tag`, as `sha256:<hex>`.",
		"resources":          "The cpu and memory limits and requests are held to the policy's maxima.",
		"securityContext":    "privileged, the capabilities it adds and windowsOptions.hostProcess are held to the policy.",
		"claimTemplates":     "The storage request of each claim is held to the policy's storage maximum.",
		"statefulStorage":    "The storage request of the claim is held to the policy's storage maximum.",
		"volumes":            "A hostPath volume is refused unless the policy allows host paths; the storage request of an ephemeral volume's claim is held to the storage maximum.",
		"vpa":                "Refused where the policy bounds cpu or memory: the operator's VerticalPodAutoscaler changes the pods' resources after admission.",
		"serviceAccountName": "Left out, the operator creates a ClusterRole and a ClusterRoleBinding unless ingestOnlyMode is true with no remote-write Secret; a policy that allows no cluster-scoped object refuses that.",
	}
	return publishNestedRequired("vm-agent", oam.DeclareBounds(
		vmSchema("VMAgent", reflect.TypeFor[vmv1beta1.VMAgentSpec](), notes),
		vmBounds(reflect.TypeFor[vmv1beta1.VMAgentSpec](), vmAgentBoundsExtra)))
}

// vmAgentImages are the images a VMAgent names, or leaves to the operator.
func vmAgentImages(spec *vmv1beta1.VMAgentSpec) []vmImage {
	return vmCommonImages(&spec.CommonAppsParams, &spec.CommonConfigReloaderParams, spec.ComponentVersion, spec.License, spec.HasConfigReloader())
}

// enforceVMHPA holds the autoscaler the operator creates from an `hpa` section to
// the policy's replica maximum: it scales the pods after admission, between its
// two bounds.
func enforceVMHPA(hpa *vmv1beta1.EmbeddedHPA, p oam.EnvironmentPolicy) error {
	if hpa == nil {
		return nil
	}
	if err := enforceMaxReplicas(hpa.MaxReplicas, p.MaxReplicas()); err != nil {
		return errors.Wrap(err, "hpa.maxReplicas")
	}
	if hpa.MinReplicas != nil {
		if err := enforceMaxReplicas(*hpa.MinReplicas, p.MaxReplicas()); err != nil {
			return errors.Wrap(err, "hpa.minReplicas")
		}
	}
	return nil
}

// enforceVMAgent holds a VMAgent to the policy.
func enforceVMAgent(spec *vmv1beta1.VMAgentSpec, p oam.EnvironmentPolicy) error {
	if err := enforceMaxReplicas(vmReplicaCount(spec.ReplicaCount), p.MaxReplicas()); err != nil {
		return errors.Wrap(err, "replicaCount")
	}
	if err := enforceVMHPA(spec.HPA, p); err != nil {
		return err
	}
	if err := enforceHostNamespaces(PodSpecConfig{PodSpec: corev1.PodSpec{HostNetwork: spec.HostNetwork}}, p); err != nil {
		return err
	}
	if err := refuseVMVPA(spec.VPA, p); err != nil {
		return err
	}
	if err := refuseVMDefaultResources(vmCommonResources(&spec.CommonAppsParams, &spec.CommonConfigReloaderParams, spec.HasConfigReloader()), p); err != nil {
		return err
	}
	if err := refuseVMClusterRBAC(spec.CreatesClusterRBAC(), p); err != nil {
		return err
	}
	if err := enforceVMImages(vmAgentImages(spec), p); err != nil {
		return err
	}
	return enforceVMWalk(spec, p)
}

// The label selectors a VMAgent spec reaches, by path: see vmSingleOpenSelectors.
var vmAgentOpenSelectors = []string{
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

var vmAgentCRDSelectors = []string{
	"claimTemplates[].spec.selector",
	"hpa.metrics[].external.metric.selector",
	"hpa.metrics[].object.metric.selector",
	"hpa.metrics[].pods.metric.selector",
	"networkPolicy.egress[].to[].namespaceSelector",
	"networkPolicy.egress[].to[].podSelector",
	"networkPolicy.ingress[].from[].namespaceSelector",
	"networkPolicy.ingress[].from[].podSelector",
	"nodeScrapeNamespaceSelector",
	"nodeScrapeSelector",
	"podScrapeNamespaceSelector",
	"podScrapeSelector",
	"probeNamespaceSelector",
	"probeSelector",
	"scrapeConfigNamespaceSelector",
	"scrapeConfigSelector",
	"serviceScrapeNamespaceSelector",
	"serviceScrapeSelector",
	"staticScrapeNamespaceSelector",
	"staticScrapeSelector",
	"statefulStorage.volumeClaimTemplate.spec.selector",
}

// vmAgentRequiredText: see vmSingleRequiredText.
var vmAgentRequiredText = labelSelectorRequired(vmAgentCRDSelectors...)

// vmAgentDefaultedZeros: the operator copies the `hpa` section into a
// HorizontalPodAutoscaler, whose metrics and scaling policies the API server
// defaults when the list is empty (hpaDefaultedZeros), so an authored [] there is
// refused.
var vmAgentDefaultedZeros = defaultedZeroFields{api: "Kubernetes", defaulter: "API server", fields: map[string]string{
	"hpa.metrics":                      hpaDefaultedZeros.fields["metrics"],
	"hpa.behaviour.scaleUp.policies":   hpaDefaultedZeros.fields["behavior.scaleUp.policies"],
	"hpa.behaviour.scaleDown.policies": hpaDefaultedZeros.fields["behavior.scaleDown.policies"],
}}

// vmAgentKindValue is the vm-agent kind: see policyHeldKind. The CRD requires
// remoteWrite at the top level of the spec.
var vmAgentKindValue = &policyHeldKind[vmv1beta1.VMAgentSpec]{
	policyFreeKind: policyFreeKind[vmv1beta1.VMAgentSpec]{
		upstream:          "operator.victoriametrics.com/v1beta1 VMAgentSpec",
		defaultedZeros:    vmAgentDefaultedZeros,
		required:          labelSelectorRequired(vmAgentOpenSelectors...),
		generatedRequired: generatedKindRequired("vm-agent"),
		validateAt: func(spec *vmv1beta1.VMAgentSpec, level oam.ImageReferenceLevel) error {
			return validateVMImages(vmAgentImages(spec), level)
		},
		validate: func(spec *vmv1beta1.VMAgentSpec) error {
			return validateVMImages(vmAgentImages(spec), oam.ImageLevelTagged)
		},
		images: func(spec *vmv1beta1.VMAgentSpec) []oam.ImageReference {
			return vmImageReferences(vmAgentImages(spec))
		},
		build: func(name, namespace string, spec *vmv1beta1.VMAgentSpec) client.Object {
			obj := victoriametrics.CreateVMAgent(name, namespace)
			obj.Spec = *spec.DeepCopySpec()
			return obj
		},
	},
	enforce: enforceVMAgent,
}

// ToApplicationConfig decodes an OAM vm-agent component into its config.
func (h *VMAgentHandler) ToApplicationConfig(component *oam.Component, _ string) (stack.ApplicationConfig, error) {
	return vmAgentKindValue.config(component)
}

// ContractMetadata declares the vm-agent kind's contract.
func (h *VMAgentHandler) ContractMetadata() oam.ContractMetadata { return contract("vm-agent") }

// ComponentObject declares the vm-agent kind's VMAgent.
func (h *VMAgentHandler) ComponentObject() (schema.GroupKind, oam.ObjectScope) {
	return vmKind("VMAgent"), oam.ObjectScopeNamespaced
}
