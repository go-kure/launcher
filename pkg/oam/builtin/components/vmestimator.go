package components

import (
	"reflect"
	"slices"

	"github.com/go-kure/kure/pkg/kubernetes/victoriametrics"
	vmv1 "github.com/go-kure/kure/pkg/kubernetes/victoriametrics/api/v1"
	"github.com/go-kure/kure/pkg/stack"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/oam"
)

// VMEstimatorHandler handles OAM vm-estimator components: the kind-named
// projection of an operator.victoriametrics.com/v1 VMEstimator, the cardinality
// estimator the operator runs (go-kure/launcher#1820).
//
// Its properties are exactly the top-level fields of VMEstimatorSpec, decoded
// and emitted as VMSingleHandler's are (vmsingle.go). The environment policy
// holds each section the operator starts pods from (storage, always, and select
// where it is set) as it holds those of a VMCluster (vmcluster.go), the config
// reloader of the storage pods, and every place of the walk in vm_common.go.
// The operator creates no Role or ClusterRole for a VMEstimator. That it needs
// streams or streamsConfigMap, not both (operator v0.76.0
// VMEstimator.Validate), is left to the operator.
type VMEstimatorHandler struct{}

// CanHandle returns true for the vm-estimator component type.
func (h *VMEstimatorHandler) CanHandle(componentType string) bool {
	return componentType == "vm-estimator"
}

// vmEstimatorSections are the sections the operator starts pods from (operator
// v0.76.0 build/defaults.go addVMEstimatorDefaults): storage, which it creates
// where the spec leaves it out, so an unset one is read as an empty one, and
// select where it is set. Both take the spec's componentVersion as the tag of an
// image that names none; the kind takes no licence.
func vmEstimatorSections(spec *vmv1.VMEstimatorSpec) []vmClusterSection {
	storage := vmEstimatorStorage(spec)
	sections := []vmClusterSection{{"storage", &storage.CommonAppsParams, nil, storage.VPA, spec.ComponentVersion}}
	if s := spec.Select; s != nil {
		sections = append(sections, vmClusterSection{"select", &s.CommonAppsParams, s.HPA, s.VPA, spec.ComponentVersion})
	}
	return sections
}

// vmEstimatorStorage is the storage section the operator runs: the spec's, or an
// empty one where the spec leaves it out.
func vmEstimatorStorage(spec *vmv1.VMEstimatorSpec) *vmv1.VMEstimatorStorage {
	if spec.Storage != nil {
		return spec.Storage
	}
	return &vmv1.VMEstimatorStorage{}
}

// vmEstimatorBoundsExtra are the classes of the properties the walk does not
// reach, which sit in each section; the storage section's registry class also
// holds its config reloader's image.
var vmEstimatorBoundsExtra = map[string][]oam.RefusalClass{
	"storage": vmSectionClasses,
	"select":  vmSectionClasses,
}

// PropertySchema declares every top-level VMEstimatorSpec field by its json name,
// and every field below it.
func (h *VMEstimatorHandler) PropertySchema() map[string]oam.PropertySchema {
	return vmDepthSchema("vm-estimator", h.declaredSchema)
}

// declaredSchema declares the top-level fields.
func (h *VMEstimatorHandler) declaredSchema() map[string]oam.PropertySchema {
	notes := map[string]string{
		"storage": "Its replicaCount is held to the replica maximum, " + vmSectionHeld + " Its configReloaderImage (or configReloaderImageTag) is held to the registry allowlist too. The operator creates the section where it is left out, so under a registry allowlist an estimator that leaves it out is refused.",
		"select":  vmSectionNote,
	}
	return publishNestedRequired("vm-estimator", oam.DeclareBounds(
		vmSchema("VMEstimator", reflect.TypeFor[vmv1.VMEstimatorSpec](), notes),
		vmBounds(reflect.TypeFor[vmv1.VMEstimatorSpec](), vmEstimatorBoundsExtra)))
}

// vmEstimatorImages are the images a VMEstimator names, or leaves to the
// operator, each by its path in the spec: those of each section, and the config
// reloader the storage pods always run (VMEstimatorSpec.HasConfigReloader).
func vmEstimatorImages(spec *vmv1.VMEstimatorSpec) []vmImage {
	reloader := vmReloaderImage(&vmEstimatorStorage(spec).CommonConfigReloaderParams, spec.HasConfigReloader())
	reloader.field = "storage." + reloader.field
	return append(vmSectionImages(vmEstimatorSections(spec), nil), reloader)
}

// enforceVMEstimator holds a VMEstimator to the policy.
func enforceVMEstimator(spec *vmv1.VMEstimatorSpec, p oam.EnvironmentPolicy) error {
	if err := enforceVMSections(vmEstimatorSections(spec), p); err != nil {
		return err
	}
	// The storage pods' config reloader takes the storage section's
	// useDefaultResources, as its main container does (operator v0.76.0
	// build/defaults.go addVMEstimatorDefaults).
	storage := vmEstimatorStorage(spec)
	reloader := []vmResources{{"storage.configReloaderResources", storage.ConfigReloaderResources, storage.UseDefaultResources}}
	if err := refuseVMDefaultResources(reloader, p); err != nil {
		return err
	}
	if err := enforceVMImages(vmEstimatorImages(spec), p); err != nil {
		return err
	}
	return enforceVMWalk(spec, p)
}

// vmEstimatorKindValue is the vm-estimator kind: see policyHeldKind.
var vmEstimatorKindValue = &policyHeldKind[vmv1.VMEstimatorSpec]{
	policyFreeKind: policyFreeKind[vmv1.VMEstimatorSpec]{
		upstream:          "operator.victoriametrics.com/v1 VMEstimatorSpec",
		defaultedZeros:    vmEstimatorDefaultedZeros,
		required:          labelSelectorRequired(vmEstimatorOpenSelectors...),
		generatedRequired: generatedKindRequired("vm-estimator"),
		validateAt: func(spec *vmv1.VMEstimatorSpec, level oam.ImageReferenceLevel) error {
			return validateVMImages(vmEstimatorImages(spec), level)
		},
		validate: func(spec *vmv1.VMEstimatorSpec) error {
			return validateVMImages(vmEstimatorImages(spec), oam.ImageLevelTagged)
		},
		images: func(spec *vmv1.VMEstimatorSpec) []oam.ImageReference {
			return vmImageReferences(vmEstimatorImages(spec))
		},
		build: func(name, namespace string, spec *vmv1.VMEstimatorSpec) client.Object {
			obj := victoriametrics.CreateVMEstimator(name, namespace)
			obj.Spec = *spec.DeepCopySpec()
			return obj
		},
	},
	enforce: enforceVMEstimator,
}

// ToApplicationConfig decodes an OAM vm-estimator component into its config.
func (h *VMEstimatorHandler) ToApplicationConfig(component *oam.Component, _ string) (stack.ApplicationConfig, error) {
	return vmEstimatorKindValue.config(component)
}

// ContractMetadata declares the vm-estimator kind's contract.
func (h *VMEstimatorHandler) ContractMetadata() oam.ContractMetadata {
	return contract("vm-estimator")
}

// ComponentObject declares the vm-estimator kind's VMEstimator.
func (h *VMEstimatorHandler) ComponentObject() (schema.GroupKind, oam.ObjectScope) {
	return vmKind("VMEstimator"), oam.ObjectScopeNamespaced
}

// vmEstimatorDefaultedZeros: see vmClusterDefaultedZeros.
var vmEstimatorDefaultedZeros = vmSectionDefaultedZeros([]string{"select", "storage"})

// The label selectors a VMEstimator spec reaches, by path: see vmClusterOpenSelectors.
var vmEstimatorOpenSelectors = slices.Concat(vmClusterUnder([]string{"select"}, vmHPASelectors...), vmClusterUnder([]string{"select", "storage"},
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
))

var vmEstimatorCRDSelectors = vmClusterUnder([]string{"select", "storage"}, vmNetworkPolicySelectors...)

// vmEstimatorRequiredText: see vmSingleRequiredText.
var vmEstimatorRequiredText = labelSelectorRequired(vmEstimatorCRDSelectors...)
