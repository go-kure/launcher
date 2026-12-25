package components

import (
	"reflect"

	"github.com/go-kure/kure/pkg/kubernetes/victoriametrics"
	vmv1 "github.com/go-kure/kure/pkg/kubernetes/victoriametrics/api/v1"
	"github.com/go-kure/kure/pkg/stack"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/oam"
)

// VLClusterHandler handles OAM vl-cluster components: the kind-named projection of an
// operator.victoriametrics.com/v1 VLCluster, the clustered VictoriaLogs database
// the operator runs (go-kure/launcher#1820).
//
// Its properties are exactly the top-level fields of VLClusterSpec, decoded and
// emitted as VMSingleHandler's are (vmsingle.go). The environment policy holds
// each section the operator starts pods from (vlstorage, vlselect, vlinsert,
// and requestsLoadBalancer where it is enabled) as it holds those of a
// VMCluster (vmcluster.go), and every place of the walk in vm_common.go. The
// operator creates no Role or ClusterRole for a VLCluster.
type VLClusterHandler struct{}

// CanHandle returns true for the vl-cluster component type.
func (h *VLClusterHandler) CanHandle(componentType string) bool {
	return componentType == "vl-cluster"
}

// vlClusterSections are the sections the operator starts pods from (operator
// v0.76.0 build/defaults.go addVLClusterDefaults): each present component, and
// the load balancer where it is enabled. A component takes its own
// componentVersion, else clusterVersion; the load balancer only its own.
func vlClusterSections(spec *vmv1.VLClusterSpec) []vmClusterSection {
	var sections []vmClusterSection
	if s := spec.VLStorage; s != nil {
		sections = append(sections, vmClusterSection{"vlstorage", &s.CommonAppsParams, s.HPA, s.VPA, vmSectionVersion(s.ComponentVersion, spec.ClusterVersion)})
	}
	if s := spec.VLSelect; s != nil {
		sections = append(sections, vmClusterSection{"vlselect", &s.CommonAppsParams, s.HPA, s.VPA, vmSectionVersion(s.ComponentVersion, spec.ClusterVersion)})
	}
	if s := spec.VLInsert; s != nil {
		sections = append(sections, vmClusterSection{"vlinsert", &s.CommonAppsParams, s.HPA, s.VPA, vmSectionVersion(s.ComponentVersion, spec.ClusterVersion)})
	}
	return vmWithBalancer(sections, &spec.RequestsLoadBalancer)
}

// vlClusterBoundsExtra are the classes of the properties the walk does not reach,
// which sit in each section.
var vlClusterBoundsExtra = map[string][]oam.RefusalClass{
	"vlstorage":            vmSectionClasses,
	"vlselect":             vmSectionClasses,
	"vlinsert":             vmSectionClasses,
	"requestsLoadBalancer": vmBalancerClasses,
}

// PropertySchema declares every top-level VLClusterSpec field by its json name,
// and every field below it.
func (h *VLClusterHandler) PropertySchema() map[string]oam.PropertySchema {
	return vmDepthSchema("vl-cluster", h.declaredSchema)
}

// declaredSchema declares the top-level fields.
func (h *VLClusterHandler) declaredSchema() map[string]oam.PropertySchema {
	notes := map[string]string{
		"vlstorage":            vmSectionNote,
		"vlselect":             vmSectionNote,
		"vlinsert":             vmSectionNote,
		"requestsLoadBalancer": "Held as a component section where enabled is true.",
	}
	return publishNestedRequired("vl-cluster", oam.DeclareBounds(
		vmSchema("VLCluster", reflect.TypeFor[vmv1.VLClusterSpec](), notes),
		vmBounds(reflect.TypeFor[vmv1.VLClusterSpec](), vlClusterBoundsExtra)))
}

// vlClusterImages are the images a VLCluster names, or leaves to the operator, each by
// its path in the spec.
func vlClusterImages(spec *vmv1.VLClusterSpec) []vmImage {
	return vmSectionImages(vlClusterSections(spec), spec.License)
}

// enforceVLCluster holds a VLCluster to the policy.
func enforceVLCluster(spec *vmv1.VLClusterSpec, p oam.EnvironmentPolicy) error {
	if err := enforceVMSections(vlClusterSections(spec), p); err != nil {
		return err
	}
	if err := enforceVMImages(vlClusterImages(spec), p); err != nil {
		return err
	}
	return enforceVMWalk(spec, p)
}

// vlClusterKindValue is the vl-cluster kind: see policyHeldKind.
var vlClusterKindValue = &policyHeldKind[vmv1.VLClusterSpec]{
	policyFreeKind: policyFreeKind[vmv1.VLClusterSpec]{
		upstream:          "operator.victoriametrics.com/v1 VLClusterSpec",
		defaultedZeros:    vlClusterDefaultedZeros,
		required:          labelSelectorRequired(vlClusterOpenSelectors...),
		generatedRequired: generatedKindRequired("vl-cluster"),
		validateAt: func(spec *vmv1.VLClusterSpec, level oam.ImageReferenceLevel) error {
			return validateVMImages(vlClusterImages(spec), level)
		},
		validate: func(spec *vmv1.VLClusterSpec) error {
			return validateVMImages(vlClusterImages(spec), oam.ImageLevelTagged)
		},
		images: func(spec *vmv1.VLClusterSpec) []oam.ImageReference {
			return vmImageReferences(vlClusterImages(spec))
		},
		build: func(name, namespace string, spec *vmv1.VLClusterSpec) client.Object {
			obj := victoriametrics.CreateVLCluster(name, namespace)
			obj.Spec = *spec.DeepCopySpec()
			return obj
		},
	},
	enforce: enforceVLCluster,
}

// ToApplicationConfig decodes an OAM vl-cluster component into its config.
func (h *VLClusterHandler) ToApplicationConfig(component *oam.Component, _ string) (stack.ApplicationConfig, error) {
	return vlClusterKindValue.config(component)
}

// ContractMetadata declares the vl-cluster kind's contract.
func (h *VLClusterHandler) ContractMetadata() oam.ContractMetadata { return contract("vl-cluster") }

// ComponentObject declares the vl-cluster kind's VLCluster.
func (h *VLClusterHandler) ComponentObject() (schema.GroupKind, oam.ObjectScope) {
	return vmKind("VLCluster"), oam.ObjectScopeNamespaced
}

// vlClusterPodSections are the sections that describe pods.
var vlClusterPodSections = []string{"requestsLoadBalancer.spec", "vlinsert", "vlselect", "vlstorage"}

// vlClusterDefaultedZeros: see vmClusterDefaultedZeros.
var vlClusterDefaultedZeros = vmSectionDefaultedZeros(vlClusterPodSections)

// The label selectors a VLCluster spec reaches, by path: see vmClusterOpenSelectors.
var vlClusterOpenSelectors = []string{
	"requestsLoadBalancer.spec.affinity.podAffinity.preferredDuringSchedulingIgnoredDuringExecution[].podAffinityTerm.labelSelector",
	"requestsLoadBalancer.spec.affinity.podAffinity.preferredDuringSchedulingIgnoredDuringExecution[].podAffinityTerm.namespaceSelector",
	"requestsLoadBalancer.spec.affinity.podAffinity.requiredDuringSchedulingIgnoredDuringExecution[].labelSelector",
	"requestsLoadBalancer.spec.affinity.podAffinity.requiredDuringSchedulingIgnoredDuringExecution[].namespaceSelector",
	"requestsLoadBalancer.spec.affinity.podAntiAffinity.preferredDuringSchedulingIgnoredDuringExecution[].podAffinityTerm.labelSelector",
	"requestsLoadBalancer.spec.affinity.podAntiAffinity.preferredDuringSchedulingIgnoredDuringExecution[].podAffinityTerm.namespaceSelector",
	"requestsLoadBalancer.spec.affinity.podAntiAffinity.requiredDuringSchedulingIgnoredDuringExecution[].labelSelector",
	"requestsLoadBalancer.spec.affinity.podAntiAffinity.requiredDuringSchedulingIgnoredDuringExecution[].namespaceSelector",
	"requestsLoadBalancer.spec.hpa.metrics[].external.metric.selector",
	"requestsLoadBalancer.spec.hpa.metrics[].object.metric.selector",
	"requestsLoadBalancer.spec.hpa.metrics[].pods.metric.selector",
	"requestsLoadBalancer.spec.networkPolicy.egress[].to[].namespaceSelector",
	"requestsLoadBalancer.spec.networkPolicy.egress[].to[].podSelector",
	"requestsLoadBalancer.spec.networkPolicy.ingress[].from[].namespaceSelector",
	"requestsLoadBalancer.spec.networkPolicy.ingress[].from[].podSelector",
	"requestsLoadBalancer.spec.serviceScrapeSpec.selector",
	"requestsLoadBalancer.spec.topologySpreadConstraints[].labelSelector",
	"requestsLoadBalancer.spec.volumes[].ephemeral.volumeClaimTemplate.spec.selector",
	"requestsLoadBalancer.spec.volumes[].projected.sources[].clusterTrustBundle.labelSelector",
	"vlinsert.affinity.podAffinity.preferredDuringSchedulingIgnoredDuringExecution[].podAffinityTerm.labelSelector",
	"vlinsert.affinity.podAffinity.preferredDuringSchedulingIgnoredDuringExecution[].podAffinityTerm.namespaceSelector",
	"vlinsert.affinity.podAffinity.requiredDuringSchedulingIgnoredDuringExecution[].labelSelector",
	"vlinsert.affinity.podAffinity.requiredDuringSchedulingIgnoredDuringExecution[].namespaceSelector",
	"vlinsert.affinity.podAntiAffinity.preferredDuringSchedulingIgnoredDuringExecution[].podAffinityTerm.labelSelector",
	"vlinsert.affinity.podAntiAffinity.preferredDuringSchedulingIgnoredDuringExecution[].podAffinityTerm.namespaceSelector",
	"vlinsert.affinity.podAntiAffinity.requiredDuringSchedulingIgnoredDuringExecution[].labelSelector",
	"vlinsert.affinity.podAntiAffinity.requiredDuringSchedulingIgnoredDuringExecution[].namespaceSelector",
	"vlinsert.hpa.metrics[].external.metric.selector",
	"vlinsert.hpa.metrics[].object.metric.selector",
	"vlinsert.hpa.metrics[].pods.metric.selector",
	"vlinsert.serviceScrapeSpec.selector",
	"vlinsert.topologySpreadConstraints[].labelSelector",
	"vlinsert.volumes[].ephemeral.volumeClaimTemplate.spec.selector",
	"vlinsert.volumes[].projected.sources[].clusterTrustBundle.labelSelector",
	"vlselect.affinity.podAffinity.preferredDuringSchedulingIgnoredDuringExecution[].podAffinityTerm.labelSelector",
	"vlselect.affinity.podAffinity.preferredDuringSchedulingIgnoredDuringExecution[].podAffinityTerm.namespaceSelector",
	"vlselect.affinity.podAffinity.requiredDuringSchedulingIgnoredDuringExecution[].labelSelector",
	"vlselect.affinity.podAffinity.requiredDuringSchedulingIgnoredDuringExecution[].namespaceSelector",
	"vlselect.affinity.podAntiAffinity.preferredDuringSchedulingIgnoredDuringExecution[].podAffinityTerm.labelSelector",
	"vlselect.affinity.podAntiAffinity.preferredDuringSchedulingIgnoredDuringExecution[].podAffinityTerm.namespaceSelector",
	"vlselect.affinity.podAntiAffinity.requiredDuringSchedulingIgnoredDuringExecution[].labelSelector",
	"vlselect.affinity.podAntiAffinity.requiredDuringSchedulingIgnoredDuringExecution[].namespaceSelector",
	"vlselect.hpa.metrics[].external.metric.selector",
	"vlselect.hpa.metrics[].object.metric.selector",
	"vlselect.hpa.metrics[].pods.metric.selector",
	"vlselect.serviceScrapeSpec.selector",
	"vlselect.topologySpreadConstraints[].labelSelector",
	"vlselect.volumes[].ephemeral.volumeClaimTemplate.spec.selector",
	"vlselect.volumes[].projected.sources[].clusterTrustBundle.labelSelector",
	"vlstorage.affinity.podAffinity.preferredDuringSchedulingIgnoredDuringExecution[].podAffinityTerm.labelSelector",
	"vlstorage.affinity.podAffinity.preferredDuringSchedulingIgnoredDuringExecution[].podAffinityTerm.namespaceSelector",
	"vlstorage.affinity.podAffinity.requiredDuringSchedulingIgnoredDuringExecution[].labelSelector",
	"vlstorage.affinity.podAffinity.requiredDuringSchedulingIgnoredDuringExecution[].namespaceSelector",
	"vlstorage.affinity.podAntiAffinity.preferredDuringSchedulingIgnoredDuringExecution[].podAffinityTerm.labelSelector",
	"vlstorage.affinity.podAntiAffinity.preferredDuringSchedulingIgnoredDuringExecution[].podAffinityTerm.namespaceSelector",
	"vlstorage.affinity.podAntiAffinity.requiredDuringSchedulingIgnoredDuringExecution[].labelSelector",
	"vlstorage.affinity.podAntiAffinity.requiredDuringSchedulingIgnoredDuringExecution[].namespaceSelector",
	"vlstorage.claimTemplates[].spec.selector",
	"vlstorage.serviceScrapeSpec.selector",
	"vlstorage.storage.volumeClaimTemplate.spec.selector",
	"vlstorage.topologySpreadConstraints[].labelSelector",
	"vlstorage.volumes[].ephemeral.volumeClaimTemplate.spec.selector",
	"vlstorage.volumes[].projected.sources[].clusterTrustBundle.labelSelector",
}

var vlClusterCRDSelectors = []string{
	"vlinsert.networkPolicy.egress[].to[].namespaceSelector",
	"vlinsert.networkPolicy.egress[].to[].podSelector",
	"vlinsert.networkPolicy.ingress[].from[].namespaceSelector",
	"vlinsert.networkPolicy.ingress[].from[].podSelector",
	"vlselect.networkPolicy.egress[].to[].namespaceSelector",
	"vlselect.networkPolicy.egress[].to[].podSelector",
	"vlselect.networkPolicy.ingress[].from[].namespaceSelector",
	"vlselect.networkPolicy.ingress[].from[].podSelector",
	"vlstorage.hpa.metrics[].external.metric.selector",
	"vlstorage.hpa.metrics[].object.metric.selector",
	"vlstorage.hpa.metrics[].pods.metric.selector",
	"vlstorage.networkPolicy.egress[].to[].namespaceSelector",
	"vlstorage.networkPolicy.egress[].to[].podSelector",
	"vlstorage.networkPolicy.ingress[].from[].namespaceSelector",
	"vlstorage.networkPolicy.ingress[].from[].podSelector",
}

// vlClusterRequiredText: see vmSingleRequiredText.
var vlClusterRequiredText = labelSelectorRequired(vlClusterCRDSelectors...)
