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

// VTClusterHandler handles OAM vt-cluster components: the kind-named projection of an
// operator.victoriametrics.com/v1 VTCluster, the clustered VictoriaTraces database
// the operator runs (go-kure/launcher#1820).
//
// Its properties are exactly the top-level fields of VTClusterSpec, decoded and
// emitted as VMSingleHandler's are (vmsingle.go). The environment policy holds
// each section the operator starts pods from (storage, select, insert,
// and requestsLoadBalancer where it is enabled) as it holds those of a
// VMCluster (vmcluster.go), and every place of the walk in vm_common.go. The
// operator creates no Role or ClusterRole for a VTCluster.
type VTClusterHandler struct{}

// CanHandle returns true for the vt-cluster component type.
func (h *VTClusterHandler) CanHandle(componentType string) bool {
	return componentType == "vt-cluster"
}

// vtClusterSections are the sections the operator starts pods from (operator
// v0.76.0 build/defaults.go addVTClusterDefaults): each present component, and
// the load balancer where it is enabled. A component takes its own
// componentVersion, else clusterVersion; the load balancer only its own.
func vtClusterSections(spec *vmv1.VTClusterSpec) []vmClusterSection {
	var sections []vmClusterSection
	if s := spec.Storage; s != nil {
		sections = append(sections, vmClusterSection{"storage", &s.CommonAppsParams, s.HPA, s.VPA, vmSectionVersion(s.ComponentVersion, spec.ClusterVersion)})
	}
	if s := spec.Select; s != nil {
		sections = append(sections, vmClusterSection{"select", &s.CommonAppsParams, s.HPA, s.VPA, vmSectionVersion(s.ComponentVersion, spec.ClusterVersion)})
	}
	if s := spec.Insert; s != nil {
		sections = append(sections, vmClusterSection{"insert", &s.CommonAppsParams, s.HPA, s.VPA, vmSectionVersion(s.ComponentVersion, spec.ClusterVersion)})
	}
	return vmWithBalancer(sections, &spec.RequestsLoadBalancer)
}

// vtClusterBoundsExtra are the classes of the properties the walk does not reach,
// which sit in each section.
var vtClusterBoundsExtra = map[string][]oam.RefusalClass{
	"storage":              vmSectionClasses,
	"select":               vmSectionClasses,
	"insert":               vmSectionClasses,
	"requestsLoadBalancer": vmBalancerClasses,
}

// PropertySchema declares every top-level VTClusterSpec field by its json name,
// and every field below it.
func (h *VTClusterHandler) PropertySchema() map[string]oam.PropertySchema {
	return vmDepthSchema("vt-cluster", h.declaredSchema)
}

// declaredSchema declares the top-level fields.
func (h *VTClusterHandler) declaredSchema() map[string]oam.PropertySchema {
	notes := map[string]string{
		"storage":              vmSectionNote,
		"select":               vmSectionNote,
		"insert":               vmSectionNote,
		"requestsLoadBalancer": "Held as a component section where enabled is true.",
	}
	return publishNestedRequired("vt-cluster", oam.DeclareBounds(
		vmSchema("VTCluster", reflect.TypeFor[vmv1.VTClusterSpec](), notes),
		vmBounds(reflect.TypeFor[vmv1.VTClusterSpec](), vtClusterBoundsExtra)))
}

// vtClusterImages are the images a VTCluster names, or leaves to the operator, each by
// its path in the spec.
func vtClusterImages(spec *vmv1.VTClusterSpec) []vmImage {
	return vmSectionImages(vtClusterSections(spec), nil)
}

// enforceVTCluster holds a VTCluster to the policy.
func enforceVTCluster(spec *vmv1.VTClusterSpec, p oam.EnvironmentPolicy) error {
	if err := enforceVMSections(vtClusterSections(spec), p); err != nil {
		return err
	}
	if err := enforceVMImages(vtClusterImages(spec), p); err != nil {
		return err
	}
	return enforceVMWalk(spec, p)
}

// vtClusterKindValue is the vt-cluster kind: see policyHeldKind.
var vtClusterKindValue = &policyHeldKind[vmv1.VTClusterSpec]{
	policyFreeKind: policyFreeKind[vmv1.VTClusterSpec]{
		upstream:          "operator.victoriametrics.com/v1 VTClusterSpec",
		defaultedZeros:    vtClusterDefaultedZeros,
		required:          labelSelectorRequired(vtClusterOpenSelectors...),
		generatedRequired: generatedKindRequired("vt-cluster"),
		validateAt: func(spec *vmv1.VTClusterSpec, level oam.ImageReferenceLevel) error {
			return validateVMImages(vtClusterImages(spec), level)
		},
		validate: func(spec *vmv1.VTClusterSpec) error {
			return validateVMImages(vtClusterImages(spec), oam.ImageLevelTagged)
		},
		images: func(spec *vmv1.VTClusterSpec) []oam.ImageReference {
			return vmImageReferences(vtClusterImages(spec))
		},
		build: func(name, namespace string, spec *vmv1.VTClusterSpec) client.Object {
			obj := victoriametrics.CreateVTCluster(name, namespace)
			obj.Spec = *spec.DeepCopySpec()
			return obj
		},
	},
	enforce: enforceVTCluster,
}

// ToApplicationConfig decodes an OAM vt-cluster component into its config.
func (h *VTClusterHandler) ToApplicationConfig(component *oam.Component, _ string) (stack.ApplicationConfig, error) {
	return vtClusterKindValue.config(component)
}

// ContractMetadata declares the vt-cluster kind's contract.
func (h *VTClusterHandler) ContractMetadata() oam.ContractMetadata { return contract("vt-cluster") }

// ComponentObject declares the vt-cluster kind's VTCluster.
func (h *VTClusterHandler) ComponentObject() (schema.GroupKind, oam.ObjectScope) {
	return vmKind("VTCluster"), oam.ObjectScopeNamespaced
}

// vtClusterPodSections are the sections that describe pods.
var vtClusterPodSections = []string{"requestsLoadBalancer.spec", "insert", "select", "storage"}

// vtClusterDefaultedZeros: see vmClusterDefaultedZeros.
var vtClusterDefaultedZeros = vmSectionDefaultedZeros(vtClusterPodSections)

// The label selectors a VTCluster spec reaches, by path: see vmClusterOpenSelectors.
var vtClusterOpenSelectors = []string{
	"insert.affinity.podAffinity.preferredDuringSchedulingIgnoredDuringExecution[].podAffinityTerm.labelSelector",
	"insert.affinity.podAffinity.preferredDuringSchedulingIgnoredDuringExecution[].podAffinityTerm.namespaceSelector",
	"insert.affinity.podAffinity.requiredDuringSchedulingIgnoredDuringExecution[].labelSelector",
	"insert.affinity.podAffinity.requiredDuringSchedulingIgnoredDuringExecution[].namespaceSelector",
	"insert.affinity.podAntiAffinity.preferredDuringSchedulingIgnoredDuringExecution[].podAffinityTerm.labelSelector",
	"insert.affinity.podAntiAffinity.preferredDuringSchedulingIgnoredDuringExecution[].podAffinityTerm.namespaceSelector",
	"insert.affinity.podAntiAffinity.requiredDuringSchedulingIgnoredDuringExecution[].labelSelector",
	"insert.affinity.podAntiAffinity.requiredDuringSchedulingIgnoredDuringExecution[].namespaceSelector",
	"insert.hpa.metrics[].external.metric.selector",
	"insert.hpa.metrics[].object.metric.selector",
	"insert.hpa.metrics[].pods.metric.selector",
	"insert.serviceScrapeSpec.selector",
	"insert.topologySpreadConstraints[].labelSelector",
	"insert.volumes[].ephemeral.volumeClaimTemplate.spec.selector",
	"insert.volumes[].projected.sources[].clusterTrustBundle.labelSelector",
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
	"select.affinity.podAffinity.preferredDuringSchedulingIgnoredDuringExecution[].podAffinityTerm.labelSelector",
	"select.affinity.podAffinity.preferredDuringSchedulingIgnoredDuringExecution[].podAffinityTerm.namespaceSelector",
	"select.affinity.podAffinity.requiredDuringSchedulingIgnoredDuringExecution[].labelSelector",
	"select.affinity.podAffinity.requiredDuringSchedulingIgnoredDuringExecution[].namespaceSelector",
	"select.affinity.podAntiAffinity.preferredDuringSchedulingIgnoredDuringExecution[].podAffinityTerm.labelSelector",
	"select.affinity.podAntiAffinity.preferredDuringSchedulingIgnoredDuringExecution[].podAffinityTerm.namespaceSelector",
	"select.affinity.podAntiAffinity.requiredDuringSchedulingIgnoredDuringExecution[].labelSelector",
	"select.affinity.podAntiAffinity.requiredDuringSchedulingIgnoredDuringExecution[].namespaceSelector",
	"select.hpa.metrics[].external.metric.selector",
	"select.hpa.metrics[].object.metric.selector",
	"select.hpa.metrics[].pods.metric.selector",
	"select.serviceScrapeSpec.selector",
	"select.topologySpreadConstraints[].labelSelector",
	"select.volumes[].ephemeral.volumeClaimTemplate.spec.selector",
	"select.volumes[].projected.sources[].clusterTrustBundle.labelSelector",
	"storage.affinity.podAffinity.preferredDuringSchedulingIgnoredDuringExecution[].podAffinityTerm.labelSelector",
	"storage.affinity.podAffinity.preferredDuringSchedulingIgnoredDuringExecution[].podAffinityTerm.namespaceSelector",
	"storage.affinity.podAffinity.requiredDuringSchedulingIgnoredDuringExecution[].labelSelector",
	"storage.affinity.podAffinity.requiredDuringSchedulingIgnoredDuringExecution[].namespaceSelector",
	"storage.affinity.podAntiAffinity.preferredDuringSchedulingIgnoredDuringExecution[].podAffinityTerm.labelSelector",
	"storage.affinity.podAntiAffinity.preferredDuringSchedulingIgnoredDuringExecution[].podAffinityTerm.namespaceSelector",
	"storage.affinity.podAntiAffinity.requiredDuringSchedulingIgnoredDuringExecution[].labelSelector",
	"storage.affinity.podAntiAffinity.requiredDuringSchedulingIgnoredDuringExecution[].namespaceSelector",
	"storage.claimTemplates[].spec.selector",
	"storage.serviceScrapeSpec.selector",
	"storage.storage.volumeClaimTemplate.spec.selector",
	"storage.topologySpreadConstraints[].labelSelector",
	"storage.volumes[].ephemeral.volumeClaimTemplate.spec.selector",
	"storage.volumes[].projected.sources[].clusterTrustBundle.labelSelector",
}

var vtClusterCRDSelectors = []string{
	"insert.networkPolicy.egress[].to[].namespaceSelector",
	"insert.networkPolicy.egress[].to[].podSelector",
	"insert.networkPolicy.ingress[].from[].namespaceSelector",
	"insert.networkPolicy.ingress[].from[].podSelector",
	"select.networkPolicy.egress[].to[].namespaceSelector",
	"select.networkPolicy.egress[].to[].podSelector",
	"select.networkPolicy.ingress[].from[].namespaceSelector",
	"select.networkPolicy.ingress[].from[].podSelector",
	"storage.hpa.metrics[].external.metric.selector",
	"storage.hpa.metrics[].object.metric.selector",
	"storage.hpa.metrics[].pods.metric.selector",
	"storage.networkPolicy.egress[].to[].namespaceSelector",
	"storage.networkPolicy.egress[].to[].podSelector",
	"storage.networkPolicy.ingress[].from[].namespaceSelector",
	"storage.networkPolicy.ingress[].from[].podSelector",
}

// vtClusterRequiredText: see vmSingleRequiredText.
var vtClusterRequiredText = labelSelectorRequired(vtClusterCRDSelectors...)
