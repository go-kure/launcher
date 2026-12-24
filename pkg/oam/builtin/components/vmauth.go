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

// VMAuthHandler handles OAM vm-auth components: the kind-named projection of an
// operator.victoriametrics.com/v1beta1 VMAuth, the authenticating proxy the
// operator runs (go-kure/launcher#1820).
//
// Its properties are exactly the top-level fields of VMAuthSpec, decoded and
// emitted as VMSingleHandler's are (vmsingle.go). The environment policy holds the
// replica count and the autoscaler's bounds, the images the object names, and
// every place of the walk in vm_common.go. The operator creates no Role or
// ClusterRole for a VMAuth.
type VMAuthHandler struct{}

// CanHandle returns true for the vm-auth component type.
func (h *VMAuthHandler) CanHandle(componentType string) bool {
	return componentType == "vm-auth"
}

// vmAuthBoundsExtra are the classes of the properties the walk does not reach:
// see vmSingleBoundsExtra.
var vmAuthBoundsExtra = map[string][]oam.RefusalClass{
	"replicaCount":           {oam.RefusalReplicaMaximum},
	"hpa":                    {oam.RefusalReplicaMaximum},
	"hostNetwork":            {oam.RefusalHostNamespace},
	"image":                  {oam.RefusalRegistry},
	"configReloaderImage":    {oam.RefusalRegistry},
	"configReloaderImageTag": {oam.RefusalRegistry},
	"vpa":                    {oam.RefusalResourceMaximum},
	// Top-level fields of the inline user options that can carry a credential.
	"default_url":      {oam.RefusalExplicitSecret},
	"headers":          {oam.RefusalExplicitSecret},
	"response_headers": {oam.RefusalExplicitSecret},
}

// PropertySchema declares every top-level VMAuthSpec field by its json name,
// and every field below it.
func (h *VMAuthHandler) PropertySchema() map[string]oam.PropertySchema {
	return vmDepthSchema("vm-auth", h.declaredSchema)
}

// declaredSchema declares the top-level fields.
func (h *VMAuthHandler) declaredSchema() map[string]oam.PropertySchema {
	notes := map[string]string{
		"replicaCount":    "Held to the policy's replica maximum.",
		"hpa":             "maxReplicas and minReplicas are held to the policy's replica maximum.",
		"image":           "Under a registry allowlist it is held to it, and a repository left out is refused, since the operator then chooses the image. A digest goes in `tag`, as `sha256:<hex>`.",
		"resources":       "The cpu and memory limits and requests are held to the policy's maxima.",
		"securityContext": "privileged, the capabilities it adds and windowsOptions.hostProcess are held to the policy.",
		"volumes":         "A hostPath volume is refused unless the policy allows host paths; the storage request of an ephemeral volume's claim is held to the storage maximum.",
		"vpa":             "Refused where the policy bounds cpu or memory: the operator's VerticalPodAutoscaler changes the pods' resources after admission.",
		"httpRoute":       "Under a policy that forbids explicit secrets, a URL with a password anywhere in extraRules is refused.",
	}
	return publishNestedRequired("vm-auth", oam.DeclareBounds(
		vmSchema("VMAuth", reflect.TypeFor[vmv1beta1.VMAuthSpec](), notes),
		vmBounds(reflect.TypeFor[vmv1beta1.VMAuthSpec](), vmAuthBoundsExtra)))
}

// vmAuthImages are the images a VMAuth names, or leaves to the operator.
func vmAuthImages(spec *vmv1beta1.VMAuthSpec) []vmImage {
	return vmCommonImages(&spec.CommonAppsParams, &spec.CommonConfigReloaderParams, spec.ComponentVersion, spec.License, spec.HasConfigReloader())
}

// enforceVMAuth holds a VMAuth to the policy.
func enforceVMAuth(spec *vmv1beta1.VMAuthSpec, p oam.EnvironmentPolicy) error {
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
	if err := enforceVMImages(vmAuthImages(spec), p); err != nil {
		return err
	}
	return enforceVMWalk(spec, p)
}

// The label selectors a VMAuth spec reaches, by path: see vmSingleOpenSelectors.
// The CRD leaves the whole spec open, so which list holds a selector is what the
// generated list says.
var vmAuthOpenSelectors = []string{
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

var vmAuthCRDSelectors = []string{
	"hpa.metrics[].external.metric.selector",
	"hpa.metrics[].object.metric.selector",
	"hpa.metrics[].pods.metric.selector",
	"networkPolicy.egress[].to[].namespaceSelector",
	"networkPolicy.egress[].to[].podSelector",
	"networkPolicy.ingress[].from[].namespaceSelector",
	"networkPolicy.ingress[].from[].podSelector",
	"userNamespaceSelector",
	"userSelector",
}

// vmAuthRequiredText: see vmSingleRequiredText.
var vmAuthRequiredText = labelSelectorRequired(vmAuthCRDSelectors...)

// vmAuthKindValue is the vm-auth kind: see policyHeldKind.
var vmAuthKindValue = &policyHeldKind[vmv1beta1.VMAuthSpec]{
	policyFreeKind: policyFreeKind[vmv1beta1.VMAuthSpec]{
		upstream:          "operator.victoriametrics.com/v1beta1 VMAuthSpec",
		defaultedZeros:    vmAgentDefaultedZeros,
		required:          labelSelectorRequired(vmAuthOpenSelectors...),
		generatedRequired: generatedKindRequired("vm-auth"),
		validateAt: func(spec *vmv1beta1.VMAuthSpec, level oam.ImageReferenceLevel) error {
			return validateVMImages(vmAuthImages(spec), level)
		},
		validate: func(spec *vmv1beta1.VMAuthSpec) error {
			return validateVMImages(vmAuthImages(spec), oam.ImageLevelTagged)
		},
		images: func(spec *vmv1beta1.VMAuthSpec) []oam.ImageReference {
			return vmImageReferences(vmAuthImages(spec))
		},
		build: func(name, namespace string, spec *vmv1beta1.VMAuthSpec) client.Object {
			obj := victoriametrics.CreateVMAuth(name, namespace)
			obj.Spec = *spec.DeepCopySpec()
			return obj
		},
	},
	enforce: enforceVMAuth,
}

// ToApplicationConfig decodes an OAM vm-auth component into its config.
func (h *VMAuthHandler) ToApplicationConfig(component *oam.Component, _ string) (stack.ApplicationConfig, error) {
	return vmAuthKindValue.config(component)
}

// ContractMetadata declares the vm-auth kind's contract.
func (h *VMAuthHandler) ContractMetadata() oam.ContractMetadata { return contract("vm-auth") }

// ComponentObject declares the vm-auth kind's VMAuth.
func (h *VMAuthHandler) ComponentObject() (schema.GroupKind, oam.ObjectScope) {
	return vmKind("VMAuth"), oam.ObjectScopeNamespaced
}
