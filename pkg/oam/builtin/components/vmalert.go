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

// VMAlertHandler handles OAM vm-alert components: the kind-named projection of
// an operator.victoriametrics.com/v1beta1 VMAlert, the rule evaluator the
// operator runs (go-kure/launcher#1820).
//
// Its properties are exactly the top-level fields of VMAlertSpec, decoded and
// emitted as VMSingleHandler's are (vmsingle.go). The environment policy holds the
// replica count, the images the object names, and every place of the walk in
// vm_common.go. The operator creates no Role or ClusterRole for a VMAlert, only
// its service account.
type VMAlertHandler struct{}

// CanHandle returns true for the vm-alert component type.
func (h *VMAlertHandler) CanHandle(componentType string) bool {
	return componentType == "vm-alert"
}

// vmAlertBoundsExtra are the classes of the properties the walk does not reach:
// see vmSingleBoundsExtra.
var vmAlertBoundsExtra = map[string][]oam.RefusalClass{
	"replicaCount":           {oam.RefusalReplicaMaximum},
	"hostNetwork":            {oam.RefusalHostNamespace},
	"image":                  {oam.RefusalRegistry},
	"configReloaderImage":    {oam.RefusalRegistry},
	"configReloaderImageTag": {oam.RefusalRegistry},
	"vpa":                    {oam.RefusalResourceMaximum},
}

// PropertySchema declares every top-level VMAlertSpec field by its json name,
// and every field below it.
func (h *VMAlertHandler) PropertySchema() map[string]oam.PropertySchema {
	return vmDepthSchema("vm-alert", h.declaredSchema)
}

// declaredSchema declares the top-level fields.
func (h *VMAlertHandler) declaredSchema() map[string]oam.PropertySchema {
	notes := map[string]string{
		"replicaCount":    "Held to the policy's replica maximum.",
		"image":           "Under a registry allowlist it is held to it, and a repository left out is refused, since the operator then chooses the image. A digest goes in `tag`, as `sha256:<hex>`.",
		"resources":       "The cpu and memory limits and requests are held to the policy's maxima.",
		"securityContext": "privileged, the capabilities it adds and windowsOptions.hostProcess are held to the policy.",
		"volumes":         "A hostPath volume is refused unless the policy allows host paths; the storage request of an ephemeral volume's claim is held to the storage maximum.",
		"vpa":             "Refused where the policy bounds cpu or memory: the operator's VerticalPodAutoscaler changes the pods' resources after admission.",
	}
	return publishNestedRequired("vm-alert", oam.DeclareBounds(
		vmSchema("VMAlert", reflect.TypeFor[vmv1beta1.VMAlertSpec](), notes),
		vmBounds(reflect.TypeFor[vmv1beta1.VMAlertSpec](), vmAlertBoundsExtra)))
}

// vmAlertImages are the images a VMAlert names, or leaves to the operator.
func vmAlertImages(spec *vmv1beta1.VMAlertSpec) []vmImage {
	return vmCommonImages(&spec.CommonAppsParams, &spec.CommonConfigReloaderParams, spec.ComponentVersion, spec.License, spec.HasConfigReloader())
}

// enforceVMAlert holds a VMAlert to the policy.
func enforceVMAlert(spec *vmv1beta1.VMAlertSpec, p oam.EnvironmentPolicy) error {
	if err := enforceMaxReplicas(vmReplicaCount(spec.ReplicaCount), p.MaxReplicas()); err != nil {
		return errors.Wrap(err, "replicaCount")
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
	if err := enforceVMImages(vmAlertImages(spec), p); err != nil {
		return err
	}
	return enforceVMWalk(spec, p)
}

// The label selectors a VMAlert spec reaches, by path: see vmSingleOpenSelectors.
var vmAlertOpenSelectors = []string{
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

var vmAlertCRDSelectors = []string{
	"networkPolicy.egress[].to[].namespaceSelector",
	"networkPolicy.egress[].to[].podSelector",
	"networkPolicy.ingress[].from[].namespaceSelector",
	"networkPolicy.ingress[].from[].podSelector",
	"notifier.selector.labelSelector",
	"notifiers[].selector.labelSelector",
	"ruleNamespaceSelector",
	"ruleSelector",
}

// vmAlertRequiredText: see vmSingleRequiredText.
var vmAlertRequiredText = labelSelectorRequired(vmAlertCRDSelectors...)

// vmAlertKindValue is the vm-alert kind: see policyHeldKind. The CRD requires
// datasource at the top level of the spec.
var vmAlertKindValue = &policyHeldKind[vmv1beta1.VMAlertSpec]{
	policyFreeKind: policyFreeKind[vmv1beta1.VMAlertSpec]{
		upstream:          "operator.victoriametrics.com/v1beta1 VMAlertSpec",
		required:          labelSelectorRequired(vmAlertOpenSelectors...),
		generatedRequired: generatedKindRequired("vm-alert"),
		validateAt: func(spec *vmv1beta1.VMAlertSpec, level oam.ImageReferenceLevel) error {
			return validateVMImages(vmAlertImages(spec), level)
		},
		validate: func(spec *vmv1beta1.VMAlertSpec) error {
			return validateVMImages(vmAlertImages(spec), oam.ImageLevelTagged)
		},
		images: func(spec *vmv1beta1.VMAlertSpec) []oam.ImageReference {
			return vmImageReferences(vmAlertImages(spec))
		},
		build: func(name, namespace string, spec *vmv1beta1.VMAlertSpec) client.Object {
			obj := victoriametrics.CreateVMAlert(name, namespace)
			obj.Spec = *spec.DeepCopySpec()
			return obj
		},
	},
	enforce: enforceVMAlert,
}

// ToApplicationConfig decodes an OAM vm-alert component into its config.
func (h *VMAlertHandler) ToApplicationConfig(component *oam.Component, _ string) (stack.ApplicationConfig, error) {
	return vmAlertKindValue.config(component)
}

// ContractMetadata declares the vm-alert kind's contract.
func (h *VMAlertHandler) ContractMetadata() oam.ContractMetadata { return contract("vm-alert") }

// ComponentObject declares the vm-alert kind's VMAlert.
func (h *VMAlertHandler) ComponentObject() (schema.GroupKind, oam.ObjectScope) {
	return vmKind("VMAlert"), oam.ObjectScopeNamespaced
}
