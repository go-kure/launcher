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

// VMClusterHandler handles OAM vm-cluster components: the kind-named projection
// of an operator.victoriametrics.com/v1beta1 VMCluster, the clustered database
// the operator runs (go-kure/launcher#1820).
//
// Its properties are exactly the top-level fields of VMClusterSpec, decoded and
// emitted as VMSingleHandler's are (vmsingle.go). The environment policy holds,
// for each section the operator starts pods from (vmstorage, vmselect, vminsert,
// and requestsLoadBalancer where it is enabled), the replica count and the
// autoscaler's bounds, the host network, the vpa section and the images, and
// every place of the walk in vm_common.go. The operator creates no Role or
// ClusterRole for a VMCluster.
type VMClusterHandler struct{}

// CanHandle returns true for the vm-cluster component type.
func (h *VMClusterHandler) CanHandle(componentType string) bool {
	return componentType == "vm-cluster"
}

// vmClusterSection is one set of pods a VMCluster describes.
type vmClusterSection struct {
	// name is the section's path in the spec.
	name string
	apps *vmv1beta1.CommonAppsParams
	hpa  *vmv1beta1.EmbeddedHPA
	vpa  *vmv1beta1.EmbeddedVPA
	// version is the tag the operator gives an image that names none.
	version string
}

// vmClusterSections are the sections the operator starts pods from (operator
// v0.76.0 build/defaults.go addVMClusterDefaults): each present component, and
// the load balancer where it is enabled. A component takes its own
// componentVersion, else clusterVersion; the load balancer only its own.
func vmClusterSections(spec *vmv1beta1.VMClusterSpec) []vmClusterSection {
	var sections []vmClusterSection
	if s := spec.VMStorage; s != nil {
		sections = append(sections, vmClusterSection{"vmstorage", &s.CommonAppsParams, s.HPA, s.VPA, vmSectionVersion(s.ComponentVersion, spec.ClusterVersion)})
	}
	if s := spec.VMSelect; s != nil {
		sections = append(sections, vmClusterSection{"vmselect", &s.CommonAppsParams, s.HPA, s.VPA, vmSectionVersion(s.ComponentVersion, spec.ClusterVersion)})
	}
	if s := spec.VMInsert; s != nil {
		sections = append(sections, vmClusterSection{"vminsert", &s.CommonAppsParams, s.HPA, s.VPA, vmSectionVersion(s.ComponentVersion, spec.ClusterVersion)})
	}
	return vmWithBalancer(sections, &spec.RequestsLoadBalancer)
}

// vmSectionVersion is a component's tag: its own, else the cluster's.
func vmSectionVersion(own, cluster string) string {
	if own != "" {
		return own
	}
	return cluster
}

// vmWithBalancer adds a cluster's load balancer to its sections where it is
// enabled.
func vmWithBalancer(sections []vmClusterSection, lb *vmv1beta1.VMAuthLoadBalancer) []vmClusterSection {
	if !lb.Enabled {
		return sections
	}
	return append(sections, vmClusterSection{"requestsLoadBalancer.spec", &lb.Spec.CommonAppsParams, lb.Spec.HPA, nil, lb.Spec.ComponentVersion})
}

// vmSectionImages are the images the sections of a cluster name, or leave to
// the operator, each by its path in the spec.
func vmSectionImages(sections []vmClusterSection, license *vmv1beta1.License) []vmImage {
	var images []vmImage
	for _, s := range sections {
		for _, im := range vmCommonImages(s.apps, nil, s.version, license, false) {
			im.field = s.name + "." + im.field
			images = append(images, im)
		}
	}
	return images
}

// enforceVMSections holds each section of a cluster to the replica maximum (one
// pod where replicaCount is unset), the host network rule, the vpa rule and the
// resources the operator fills.
func enforceVMSections(sections []vmClusterSection, p oam.EnvironmentPolicy) error {
	for _, s := range sections {
		if err := enforceMaxReplicas(vmReplicaCount(s.apps.ReplicaCount), p.MaxReplicas()); err != nil {
			return errors.Wrap(err, s.name+".replicaCount")
		}
		if err := enforceVMHPA(s.hpa, p); err != nil {
			return errors.Wrap(err, s.name)
		}
		if err := enforceHostNamespaces(PodSpecConfig{PodSpec: corev1.PodSpec{HostNetwork: s.apps.HostNetwork}}, p); err != nil {
			return errors.Wrap(err, s.name)
		}
		if err := refuseVMVPA(s.vpa, p); err != nil {
			return errors.Wrap(err, s.name)
		}
		if err := refuseVMDefaultResources([]vmResources{{s.name + ".resources", s.apps.Resources, s.apps.UseDefaultResources}}, p); err != nil {
			return err
		}
	}
	return nil
}

// The classes the walk does not reach in a cluster's component section and
// load balancer, and the sentence that says what a component section is held to.
var (
	vmSectionClasses  = []oam.RefusalClass{oam.RefusalReplicaMaximum, oam.RefusalHostNamespace, oam.RefusalRegistry, oam.RefusalResourceMaximum}
	vmBalancerClasses = []oam.RefusalClass{oam.RefusalReplicaMaximum, oam.RefusalHostNamespace, oam.RefusalRegistry}
)

// vmSectionHeld is what a section's note says after its replica bound, which a
// section without an hpa states for its replicaCount alone.
const (
	vmSectionHeld = "its images to the registry allowlist (a repository left out is refused under one), its resources to the cpu and memory maxima and its claims to the storage maximum."
	vmSectionNote = "Its replicaCount and hpa bounds are held to the replica maximum, " + vmSectionHeld
)

// vmClusterBoundsExtra are the classes of the properties the walk does not
// reach, which sit in each section.
var vmClusterBoundsExtra = map[string][]oam.RefusalClass{
	"vmstorage":            vmSectionClasses,
	"vmselect":             vmSectionClasses,
	"vminsert":             vmSectionClasses,
	"requestsLoadBalancer": vmBalancerClasses,
}

// PropertySchema declares every top-level VMClusterSpec field by its json name,
// and every field below it.
func (h *VMClusterHandler) PropertySchema() map[string]oam.PropertySchema {
	return vmDepthSchema("vm-cluster", h.declaredSchema)
}

// declaredSchema declares the top-level fields.
func (h *VMClusterHandler) declaredSchema() map[string]oam.PropertySchema {
	notes := map[string]string{
		"vmstorage":            vmSectionNote,
		"vmselect":             vmSectionNote + " claimTemplates is refused: the API server drops it.",
		"vminsert":             vmSectionNote,
		"requestsLoadBalancer": "Held as a component section where enabled is true.",
	}
	return publishNestedRequired("vm-cluster", oam.DeclareBounds(
		vmSchema("VMCluster", reflect.TypeFor[vmv1beta1.VMClusterSpec](), notes),
		vmBounds(reflect.TypeFor[vmv1beta1.VMClusterSpec](), vmClusterBoundsExtra)))
}

// vmClusterImages are the images a VMCluster names, or leaves to the operator,
// each by its path in the spec.
func vmClusterImages(spec *vmv1beta1.VMClusterSpec) []vmImage {
	images := vmSectionImages(vmClusterSections(spec), spec.License)
	if s := spec.VMStorage; s != nil && s.VMBackup != nil {
		images = append(images, vmImageField("vmstorage.vmBackup.image", s.VMBackup.Image, true))
	}
	return images
}

// validateVMCluster refuses what the API server would drop, and holds each named
// image to level.
func validateVMCluster(spec *vmv1beta1.VMClusterSpec, level oam.ImageReferenceLevel) error {
	// The CRD lists no property of the claim and preserves none (operator
	// v0.76.0), so what is set there never reaches the cluster.
	if spec.VMSelect != nil && len(spec.VMSelect.ClaimTemplates) > 0 {
		return errors.New("vmselect.claimTemplates: the operator's CRD keeps nothing of a claim set here, so the API server drops it; use vmselect.storage")
	}
	return validateVMImages(vmClusterImages(spec), level)
}

// enforceVMCluster holds a VMCluster to the policy.
func enforceVMCluster(spec *vmv1beta1.VMClusterSpec, p oam.EnvironmentPolicy) error {
	if err := enforceVMSections(vmClusterSections(spec), p); err != nil {
		return err
	}
	if s := spec.VMStorage; s != nil {
		if err := refuseVMDefaultResources(vmBackupResources(nil, "vmstorage.vmBackup.resources", s.VMBackup, s.UseDefaultResources), p); err != nil {
			return err
		}
	}
	if err := enforceVMImages(vmClusterImages(spec), p); err != nil {
		return err
	}
	return enforceVMWalk(spec, p)
}

// vmClusterKindValue is the vm-cluster kind: see policyHeldKind.
var vmClusterKindValue = &policyHeldKind[vmv1beta1.VMClusterSpec]{
	policyFreeKind: policyFreeKind[vmv1beta1.VMClusterSpec]{
		upstream:          "operator.victoriametrics.com/v1beta1 VMClusterSpec",
		defaultedZeros:    vmClusterDefaultedZeros,
		required:          labelSelectorRequired(vmClusterOpenSelectors...),
		generatedRequired: generatedKindRequired("vm-cluster"),
		validateAt:        validateVMCluster,
		validate: func(spec *vmv1beta1.VMClusterSpec) error {
			return validateVMCluster(spec, oam.ImageLevelTagged)
		},
		images: func(spec *vmv1beta1.VMClusterSpec) []oam.ImageReference {
			return vmImageReferences(vmClusterImages(spec))
		},
		build: func(name, namespace string, spec *vmv1beta1.VMClusterSpec) client.Object {
			obj := victoriametrics.CreateVMCluster(name, namespace)
			obj.Spec = *spec.DeepCopySpec()
			return obj
		},
	},
	enforce: enforceVMCluster,
}

// ToApplicationConfig decodes an OAM vm-cluster component into its config.
func (h *VMClusterHandler) ToApplicationConfig(component *oam.Component, _ string) (stack.ApplicationConfig, error) {
	return vmClusterKindValue.config(component)
}

// ContractMetadata declares the vm-cluster kind's contract.
func (h *VMClusterHandler) ContractMetadata() oam.ContractMetadata { return contract("vm-cluster") }

// ComponentObject declares the vm-cluster kind's VMCluster.
func (h *VMClusterHandler) ComponentObject() (schema.GroupKind, oam.ObjectScope) {
	return vmKind("VMCluster"), oam.ObjectScopeNamespaced
}
