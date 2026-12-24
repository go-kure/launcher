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

// VMAlertmanagerHandler handles OAM vm-alertmanager components: the kind-named
// projection of an operator.victoriametrics.com/v1beta1 VMAlertmanager, the
// Alertmanager the operator runs (go-kure/launcher#1820).
//
// Its properties are exactly the top-level fields of VMAlertmanagerSpec, decoded
// and emitted as VMSingleHandler's are (vmsingle.go). The environment policy
// holds the replica count, the images the object names, a configuration written
// into the object, and every place of the walk in vm_common.go. The operator
// creates no Role or ClusterRole for a VMAlertmanager.
type VMAlertmanagerHandler struct{}

// CanHandle returns true for the vm-alertmanager component type.
func (h *VMAlertmanagerHandler) CanHandle(componentType string) bool {
	return componentType == "vm-alertmanager"
}

// vmAlertmanagerBoundsExtra are the classes of the properties the walk does not
// reach: see vmSingleBoundsExtra. configRawYaml is a whole Alertmanager
// configuration as one string.
var vmAlertmanagerBoundsExtra = map[string][]oam.RefusalClass{
	"replicaCount":           {oam.RefusalReplicaMaximum},
	"hostNetwork":            {oam.RefusalHostNamespace},
	"image":                  {oam.RefusalRegistry},
	"configReloaderImage":    {oam.RefusalRegistry},
	"configReloaderImageTag": {oam.RefusalRegistry},
	"vpa":                    {oam.RefusalResourceMaximum},
	"configRawYaml":          {oam.RefusalExplicitSecret},
}

// PropertySchema declares every top-level VMAlertmanagerSpec field by its json
// name, and every field below it.
func (h *VMAlertmanagerHandler) PropertySchema() map[string]oam.PropertySchema {
	return vmDepthSchema("vm-alertmanager", h.declaredSchema)
}

// declaredSchema declares the top-level fields.
func (h *VMAlertmanagerHandler) declaredSchema() map[string]oam.PropertySchema {
	notes := map[string]string{
		"replicaCount":    "Held to the policy's replica maximum.",
		"image":           "Under a registry allowlist it is held to it, and a repository left out is refused, since the operator then chooses the image. A digest goes in `tag`, as `sha256:<hex>`.",
		"resources":       "The cpu and memory limits and requests are held to the policy's maxima.",
		"securityContext": "privileged, the capabilities it adds and windowsOptions.hostProcess are held to the policy.",
		"storage":         "The storage request of the claim template is held to the policy's storage maximum.",
		"claimTemplates":  "The storage request of each claim is held to the policy's storage maximum.",
		"volumes":         "A hostPath volume is refused unless the policy allows host paths; the storage request of an ephemeral volume's claim is held to the storage maximum.",
		"vpa":             "Refused where the policy bounds cpu or memory: the operator's VerticalPodAutoscaler changes the pods' resources after admission.",
		"configRawYaml":   "Refused where the policy forbids explicit secrets: a whole configuration in the object can hold any credential. Use configSecret or vm-alertmanager-config components.",
		"webConfig":       "basic_auth_users is refused where the policy forbids explicit secrets.",
	}
	return publishNestedRequired("vm-alertmanager", oam.DeclareBounds(
		vmSchema("VMAlertmanager", reflect.TypeFor[vmv1beta1.VMAlertmanagerSpec](), notes),
		vmBounds(reflect.TypeFor[vmv1beta1.VMAlertmanagerSpec](), vmAlertmanagerBoundsExtra)))
}

// vmAlertmanagerImages are the images a VMAlertmanager names, or leaves to the
// operator. The kind takes no licence.
func vmAlertmanagerImages(spec *vmv1beta1.VMAlertmanagerSpec) []vmImage {
	return vmCommonImages(&spec.CommonAppsParams, &spec.CommonConfigReloaderParams, spec.ComponentVersion, nil, spec.HasConfigReloader())
}

// enforceVMAlertmanager holds a VMAlertmanager to the policy.
func enforceVMAlertmanager(spec *vmv1beta1.VMAlertmanagerSpec, p oam.EnvironmentPolicy) error {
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
	if spec.ConfigRawYaml != "" {
		if err := refuseVMLiteralCredential("configRawYaml", "configSecret", p); err != nil {
			return err
		}
	}
	if err := enforceVMImages(vmAlertmanagerImages(spec), p); err != nil {
		return err
	}
	return enforceVMWalk(spec, p)
}

// The label selectors a VMAlertmanager spec reaches, by path: see
// vmSingleOpenSelectors.
var vmAlertmanagerOpenSelectors = []string{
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

var vmAlertmanagerCRDSelectors = []string{
	"claimTemplates[].spec.selector",
	"configNamespaceSelector",
	"configSelector",
	"networkPolicy.egress[].to[].namespaceSelector",
	"networkPolicy.egress[].to[].podSelector",
	"networkPolicy.ingress[].from[].namespaceSelector",
	"networkPolicy.ingress[].from[].podSelector",
	"storage.volumeClaimTemplate.spec.selector",
}

// vmAlertmanagerRequiredText: see vmSingleRequiredText.
var vmAlertmanagerRequiredText = labelSelectorRequired(vmAlertmanagerCRDSelectors...)

// vmAlertmanagerKindValue is the vm-alertmanager kind: see policyHeldKind.
var vmAlertmanagerKindValue = &policyHeldKind[vmv1beta1.VMAlertmanagerSpec]{
	policyFreeKind: policyFreeKind[vmv1beta1.VMAlertmanagerSpec]{
		upstream:          "operator.victoriametrics.com/v1beta1 VMAlertmanagerSpec",
		required:          labelSelectorRequired(vmAlertmanagerOpenSelectors...),
		generatedRequired: generatedKindRequired("vm-alertmanager"),
		validateAt: func(spec *vmv1beta1.VMAlertmanagerSpec, level oam.ImageReferenceLevel) error {
			return validateVMImages(vmAlertmanagerImages(spec), level)
		},
		validate: func(spec *vmv1beta1.VMAlertmanagerSpec) error {
			return validateVMImages(vmAlertmanagerImages(spec), oam.ImageLevelTagged)
		},
		images: func(spec *vmv1beta1.VMAlertmanagerSpec) []oam.ImageReference {
			return vmImageReferences(vmAlertmanagerImages(spec))
		},
		build: func(name, namespace string, spec *vmv1beta1.VMAlertmanagerSpec) client.Object {
			obj := victoriametrics.CreateVMAlertmanager(name, namespace)
			obj.Spec = *spec.DeepCopySpec()
			return obj
		},
	},
	enforce: enforceVMAlertmanager,
}

// ToApplicationConfig decodes an OAM vm-alertmanager component into its config.
func (h *VMAlertmanagerHandler) ToApplicationConfig(component *oam.Component, _ string) (stack.ApplicationConfig, error) {
	return vmAlertmanagerKindValue.config(component)
}

// ContractMetadata declares the vm-alertmanager kind's contract.
func (h *VMAlertmanagerHandler) ContractMetadata() oam.ContractMetadata {
	return contract("vm-alertmanager")
}

// ComponentObject declares the vm-alertmanager kind's VMAlertmanager.
func (h *VMAlertmanagerHandler) ComponentObject() (schema.GroupKind, oam.ObjectScope) {
	return vmKind("VMAlertmanager"), oam.ObjectScopeNamespaced
}
