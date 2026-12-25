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

// VLAgentHandler handles OAM vl-agent components: the kind-named projection of an
// operator.victoriametrics.com/v1 VLAgent, the VictoriaLogs agent the operator runs
// (go-kure/launcher#1820).
//
// Its properties are exactly the top-level fields of VLAgentSpec, decoded and
// emitted as VMSingleHandler's are (vmsingle.go). The environment policy holds the
// replica count, the images the object names, the host paths and
// cluster-wide permissions the operator adds for its log collector, and every place of the walk in
// vm_common.go. The operator starts no config reloader for a VLAgent. A DaemonSet, which
// k8sCollector.enabled makes, ignores replicaCount.
type VLAgentHandler struct{}

// CanHandle returns true for the vl-agent component type.
func (h *VLAgentHandler) CanHandle(componentType string) bool {
	return componentType == "vl-agent"
}

// vlAgentBoundsExtra are the classes of the properties the walk does not reach: see
// vmSingleBoundsExtra.
var vlAgentBoundsExtra = map[string][]oam.RefusalClass{
	"replicaCount": {oam.RefusalReplicaMaximum},
	"hostNetwork":  {oam.RefusalHostNamespace},
	"image":        {oam.RefusalRegistry},
	"vpa":          {oam.RefusalResourceMaximum},
	"k8sCollector": {oam.RefusalHostPath},
}

// PropertySchema declares every top-level VLAgentSpec field by its json name,
// and every field below it.
func (h *VLAgentHandler) PropertySchema() map[string]oam.PropertySchema {
	return vmDepthSchema("vl-agent", h.declaredSchema)
}

// declaredSchema declares the top-level fields.
func (h *VLAgentHandler) declaredSchema() map[string]oam.PropertySchema {
	notes := map[string]string{
		"replicaCount":    "Held to the policy's replica maximum.",
		"image":           "Under a registry allowlist it is held to it, and a repository left out is refused, since the operator then chooses the image. A digest goes in `tag`, as `sha256:<hex>`.",
		"resources":       "The cpu and memory limits and requests are held to the policy's maxima.",
		"securityContext": "privileged, the capabilities it adds and windowsOptions.hostProcess are held to the policy.",
		"volumes":         "A hostPath volume is refused unless the policy allows host paths; the storage request of an ephemeral volume's claim is held to the storage maximum.",
		"vpa":             "Refused where the policy bounds cpu or memory: the operator's VerticalPodAutoscaler changes the pods' resources after admission.",
		"k8sCollector":    "Where enabled, the operator may mount directories of the node (refused unless the policy allows host paths) and, with serviceAccountName unset, creates a ClusterRole (refused where cluster-scoped objects are forbidden).",
	}
	return publishNestedRequired("vl-agent", oam.DeclareBounds(
		vmSchema("VLAgent", reflect.TypeFor[vmv1.VLAgentSpec](), notes),
		vmBounds(reflect.TypeFor[vmv1.VLAgentSpec](), vlAgentBoundsExtra)))
}

// vlAgentImages are the images a VLAgent names, or leaves to the operator.
func vlAgentImages(spec *vmv1.VLAgentSpec) []vmImage {
	return vmCommonImages(&spec.CommonAppsParams, nil, spec.ComponentVersion, spec.License, false)
}

// enforceVLAgent holds a VLAgent to the policy.
func enforceVLAgent(spec *vmv1.VLAgentSpec, p oam.EnvironmentPolicy) error {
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
	if err := refuseVLAgentHostPaths(spec, p); err != nil {
		return err
	}
	if err := refuseVLAgentClusterRBAC(spec, p); err != nil {
		return err
	}
	if err := enforceVMImages(vlAgentImages(spec), p); err != nil {
		return err
	}
	return enforceVMWalk(spec, p)
}

// The label selectors a VLAgent spec reaches, by path: see vmSingleOpenSelectors.
var vlAgentOpenSelectors = []string{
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

var vlAgentCRDSelectors = []string{
	"claimTemplates[].spec.selector",
	"networkPolicy.egress[].to[].namespaceSelector",
	"networkPolicy.egress[].to[].podSelector",
	"networkPolicy.ingress[].from[].namespaceSelector",
	"networkPolicy.ingress[].from[].podSelector",
	"storage.volumeClaimTemplate.spec.selector",
}

// vlAgentRequiredText: see vmSingleRequiredText.
var vlAgentRequiredText = labelSelectorRequired(vlAgentCRDSelectors...)

// vlAgentKindValue is the vl-agent kind: see policyHeldKind.
var vlAgentKindValue = &policyHeldKind[vmv1.VLAgentSpec]{
	policyFreeKind: policyFreeKind[vmv1.VLAgentSpec]{
		upstream:          "operator.victoriametrics.com/v1 VLAgentSpec",
		required:          labelSelectorRequired(vlAgentOpenSelectors...),
		generatedRequired: generatedKindRequired("vl-agent"),
		validateAt: func(spec *vmv1.VLAgentSpec, level oam.ImageReferenceLevel) error {
			return validateVMImages(vlAgentImages(spec), level)
		},
		validate: func(spec *vmv1.VLAgentSpec) error {
			return validateVMImages(vlAgentImages(spec), oam.ImageLevelTagged)
		},
		images: func(spec *vmv1.VLAgentSpec) []oam.ImageReference {
			return vmImageReferences(vlAgentImages(spec))
		},
		build: func(name, namespace string, spec *vmv1.VLAgentSpec) client.Object {
			obj := victoriametrics.CreateVLAgent(name, namespace)
			obj.Spec = *spec.DeepCopySpec()
			return obj
		},
	},
	enforce: enforceVLAgent,
}

// ToApplicationConfig decodes an OAM vl-agent component into its config.
func (h *VLAgentHandler) ToApplicationConfig(component *oam.Component, _ string) (stack.ApplicationConfig, error) {
	return vlAgentKindValue.config(component)
}

// ContractMetadata declares the vl-agent kind's contract.
func (h *VLAgentHandler) ContractMetadata() oam.ContractMetadata { return contract("vl-agent") }

// ComponentObject declares the vl-agent kind's VLAgent.
func (h *VLAgentHandler) ComponentObject() (schema.GroupKind, oam.ObjectScope) {
	return vmKind("VLAgent"), oam.ObjectScopeNamespaced
}

// vlAgentDefaultLogsPath is the logs path at which the operator mounts the
// node's /var/log and /var/lib into a collecting VLAgent (operator v0.76.0,
// factory/vlagent/vlagent.go).
const vlAgentDefaultLogsPath = "/var/log/containers"

// refuseVLAgentHostPaths refuses a VLAgent that collects the cluster's container
// logs, where the policy forbids host path volumes and the operator mounts one:
// the node's log directories at the default logs path, and a node directory for
// its buffer where tmpDataPath is unset.
func refuseVLAgentHostPaths(spec *vmv1.VLAgentSpec, p oam.EnvironmentPolicy) error {
	c := spec.K8sCollector
	if !c.Enabled || p.AllowHostPathVolumes() {
		return nil
	}
	switch {
	case c.LogsPath == "" || c.LogsPath == vlAgentDefaultLogsPath:
		return oam.NewPolicyRefusal(oam.RefusalHostPath, "k8sCollector.enabled: the VictoriaMetrics operator mounts the node's /var/log and /var/lib into the agent's pods, and the environment policy forbids host path volumes")
	case spec.TmpDataPath == nil:
		return oam.NewPolicyRefusal(oam.RefusalHostPath, "k8sCollector.enabled: with tmpDataPath unset the VictoriaMetrics operator mounts a directory of the node for the agent's buffer, and the environment policy forbids host path volumes; set tmpDataPath")
	}
	return nil
}

// refuseVLAgentClusterRBAC refuses a spec for which the operator creates a
// ClusterRole and a ClusterRoleBinding under a policy that forbids
// cluster-scoped objects: the build never sees those objects.
func refuseVLAgentClusterRBAC(spec *vmv1.VLAgentSpec, p oam.EnvironmentPolicy) error {
	kp, ok := p.(oam.ObjectKindPolicy)
	if !spec.CreatesClusterRBAC() || !ok || kp.AllowClusterScopedObjects() {
		return nil
	}
	return oam.NewPolicyRefusal(oam.RefusalObjectKind, "serviceAccountName: unset with k8sCollector.enabled, so the VictoriaMetrics operator creates the service account and a ClusterRole and a ClusterRoleBinding, which the environment policy forbids (it allows no cluster-scoped object); name a service account whose permissions are granted outside the build")
}
