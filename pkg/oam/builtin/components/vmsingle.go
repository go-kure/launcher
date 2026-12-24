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

// VMSingleHandler handles OAM vm-single components: the kind-named projection
// of an operator.victoriametrics.com/v1beta1 VMSingle, the single-node
// VictoriaMetrics database the operator runs (go-kure/launcher#1820).
//
// Its properties are exactly the top-level fields of VMSingleSpec, under their
// json names, decoded strictly (decodeKindSpec) into the base library's types of
// the operator's API (kure's pkg/kubernetes/victoriametrics). It emits the
// VMSingle, named after the component unless `objectName` names it, in the build
// namespace, and nothing else. A field on which an authored 0 or false differs
// from an absent one (the operator fills it when absent) is a pointer in the
// operator's type and in kure's, so it reaches the object as written; a string the operator defaults when
// it is empty is unset to the operator too. The environment policy holds the replica count, the images
// the object names, and every place of the walk in vm_common.go.
type VMSingleHandler struct{}

// CanHandle returns true for the vm-single component type.
func (h *VMSingleHandler) CanHandle(componentType string) bool {
	return componentType == "vm-single"
}

// vmSingleBoundsExtra are the classes of the properties that name an image, the
// instance count or a host namespace, which the walk does not reach: it reads
// types, and these are plain strings, numbers and booleans, or the `vpa` section.
var vmSingleBoundsExtra = map[string][]oam.RefusalClass{
	"replicaCount":           {oam.RefusalReplicaMaximum},
	"hostNetwork":            {oam.RefusalHostNamespace},
	"image":                  {oam.RefusalRegistry},
	"configReloaderImage":    {oam.RefusalRegistry},
	"configReloaderImageTag": {oam.RefusalRegistry},
	"vmBackup":               {oam.RefusalRegistry},
	"vpa":                    {oam.RefusalResourceMaximum},
}

// PropertySchema declares every top-level VMSingleSpec field by its json name,
// and every field below it.
func (h *VMSingleHandler) PropertySchema() map[string]oam.PropertySchema {
	return vmDepthSchema("vm-single", h.declaredSchema)
}

// declaredSchema declares the top-level fields.
func (h *VMSingleHandler) declaredSchema() map[string]oam.PropertySchema {
	notes := map[string]string{
		"replicaCount":    "Held to the policy's replica maximum.",
		"image":           "Under a registry allowlist it is held to it, and a repository left out is refused, since the operator then chooses the image. A digest goes in `tag`, as `sha256:<hex>`.",
		"resources":       "The cpu and memory limits and requests are held to the policy's maxima.",
		"securityContext": "privileged, the capabilities it adds and windowsOptions.hostProcess are held to the policy.",
		"storage":         "The storage request of the claim is held to the policy's storage maximum.",
		"volumes":         "A hostPath volume is refused unless the policy allows host paths; the storage request of an ephemeral volume's claim is held to the storage maximum.",
		"vpa":             "Refused where the policy bounds cpu or memory: the operator's VerticalPodAutoscaler changes the pods' resources after admission.",
	}
	return oam.DeclareBounds(
		vmSchema("VMSingle", reflect.TypeFor[vmv1beta1.VMSingleSpec](), notes),
		vmBounds(reflect.TypeFor[vmv1beta1.VMSingleSpec](), vmSingleBoundsExtra))
}

// vmSingleImages are the images a VMSingle names, or leaves to the operator: the
// common ones, and the image of the backup manager and the restore it runs.
func vmSingleImages(spec *vmv1beta1.VMSingleSpec) []vmImage {
	images := vmCommonImages(&spec.CommonAppsParams, &spec.CommonConfigReloaderParams, spec.ComponentVersion, spec.License, spec.HasConfigReloader())
	if b := spec.VMBackup; b != nil {
		images = append(images, vmImageField("vmBackup.image", b.Image, true))
	}
	return images
}

// enforceVMSingle holds a VMSingle to the policy: its replica count (one where
// unset), its host network, its vpa section, the resources the operator fills,
// its images and every place of the walk.
func enforceVMSingle(spec *vmv1beta1.VMSingleSpec, p oam.EnvironmentPolicy) error {
	if err := enforceMaxReplicas(vmReplicaCount(spec.ReplicaCount), p.MaxReplicas()); err != nil {
		return errors.Wrap(err, "replicaCount")
	}
	if err := enforceHostNamespaces(PodSpecConfig{PodSpec: corev1.PodSpec{HostNetwork: spec.HostNetwork}}, p); err != nil {
		return err
	}
	if err := refuseVMVPA(spec.VPA, p); err != nil {
		return err
	}
	blocks := vmCommonResources(&spec.CommonAppsParams, &spec.CommonConfigReloaderParams, spec.HasConfigReloader())
	if err := refuseVMDefaultResources(vmBackupResources(blocks, "vmBackup.resources", spec.VMBackup, spec.UseDefaultResources), p); err != nil {
		return err
	}
	if err := refuseVMClusterRBAC(spec.CreatesClusterRBAC(), p); err != nil {
		return err
	}
	if err := enforceVMImages(vmSingleImages(spec), p); err != nil {
		return err
	}
	return enforceVMWalk(spec, p)
}

// The label selectors a VMSingle spec reaches, by path: the type writes the key
// and the operator of a match expression whether or not they were authored, so the
// kind refuses an unauthored one (labelSelectorRequired).
// TestLabelSelectorKinds_CoverEverySelector holds the two lists to the type: a
// selector neither names fails there. vmSingleOpenSelectors sit below a node the
// CRD leaves open, so the generated list does not reach them and the hand list
// holds them; vmSingleCRDSelectors are described by the CRD, which the generated
// list holds from its own derivation.
var vmSingleOpenSelectors = []string{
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

var vmSingleCRDSelectors = []string{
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
	"storage.selector",
}

// vmSingleRequiredText is what the generated paths of a VMSingle say of
// themselves where it is more than their class's sentence (kind_required.go): the
// selectors' key and operator, as every kind that holds a selector words them.
var vmSingleRequiredText = labelSelectorRequired(vmSingleCRDSelectors...)

// vmSingleKindValue is the vm-single kind: see policyHeldKind. The CRD requires
// no field at the top level of the spec; the fields it requires below an
// authored one that the type writes whether or not they were authored are the
// generated list's (kind_required.go).
var vmSingleKindValue = &policyHeldKind[vmv1beta1.VMSingleSpec]{
	policyFreeKind: policyFreeKind[vmv1beta1.VMSingleSpec]{
		upstream: "operator.victoriametrics.com/v1beta1 VMSingleSpec",
		// The selectors, those below the nodes the CRD leaves open included, which
		// the generated list does not reach; it holds the rest, from the CRD.
		required:          labelSelectorRequired(vmSingleOpenSelectors...),
		generatedRequired: generatedKindRequired("vm-single"),
		validateAt: func(spec *vmv1beta1.VMSingleSpec, level oam.ImageReferenceLevel) error {
			return validateVMImages(vmSingleImages(spec), level)
		},
		validate: func(spec *vmv1beta1.VMSingleSpec) error {
			return validateVMImages(vmSingleImages(spec), oam.ImageLevelTagged)
		},
		images: func(spec *vmv1beta1.VMSingleSpec) []oam.ImageReference {
			return vmImageReferences(vmSingleImages(spec))
		},
		build: func(name, namespace string, spec *vmv1beta1.VMSingleSpec) client.Object {
			obj := victoriametrics.CreateVMSingle(name, namespace)
			obj.Spec = *spec.DeepCopySpec()
			return obj
		},
	},
	enforce: enforceVMSingle,
}

// ToApplicationConfig decodes an OAM vm-single component into its config. The
// object takes the namespace of the application it is generated in.
func (h *VMSingleHandler) ToApplicationConfig(component *oam.Component, _ string) (stack.ApplicationConfig, error) {
	return vmSingleKindValue.config(component)
}

// ContractMetadata declares the vm-single kind's contract.
func (h *VMSingleHandler) ContractMetadata() oam.ContractMetadata { return contract("vm-single") }

// ComponentObject declares the vm-single kind's VMSingle.
func (h *VMSingleHandler) ComponentObject() (schema.GroupKind, oam.ObjectScope) {
	return vmKind("VMSingle"), oam.ObjectScopeNamespaced
}
