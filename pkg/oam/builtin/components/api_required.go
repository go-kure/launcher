package components

import (
	"maps"
	"reflect"
	"slices"

	admissionregistrationv1 "k8s.io/api/admissionregistration/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	networkingv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/go-kure/launcher/pkg/oam"
)

// This file holds the fields of the core Kubernetes types that the schema of a
// kind publishes as required whenever their parent is written
// (go-kure/launcher#2069). The Gateway and cert-manager kinds take theirs from
// their CRDs (kind_required.go).

// apiRequired lists, by type, the json names of the fields the API server
// refuses an object without. The server is kube-apiserver 1.37.0 with its
// default feature gates: a field whose parent is behind a gate that is on by
// default is listed (ContainerRestartRule.action), one whose parent is behind a
// gate that is off by default is not. Each verdict is a server-side dry run of
// an object with the parent written and the field left out;
// api_required_internal_test.go holds the list to the fields the types declare
// required, and says why each other one is not here.
//
// The types of that module version declare 15 fields required that 1.37.0 does
// not require, so a new version needs the same runs:
//   - accepted left out: PodFailurePolicy.rules, HTTPHeader.value,
//     ISCSIVolumeSource.lun, ISCSIPersistentVolumeSource.lun,
//     PreferredSchedulingTerm.preference, ScaleIOVolumeSource.secretRef,
//     ScaleIOPersistentVolumeSource.secretRef, SleepAction.seconds,
//     Sysctl.value, ForZone.name, TokenRequest.audience;
//   - behind a gate that is off by default: EvictionResponder.name,
//     EvictionResponder.priority, TopologyConstraint.key,
//     WorkloadPodGroupResourceClaim.name.
var apiRequired = map[reflect.Type][]string{
	reflect.TypeFor[admissionregistrationv1.AuditAnnotation]():        {"key", "valueExpression"},
	reflect.TypeFor[admissionregistrationv1.MatchCondition]():         {"expression", "name"},
	reflect.TypeFor[admissionregistrationv1.MutatingWebhook]():        {"admissionReviewVersions", "clientConfig", "name", "sideEffects"},
	reflect.TypeFor[admissionregistrationv1.Mutation]():               {"patchType"},
	reflect.TypeFor[admissionregistrationv1.ServiceReference]():       {"name", "namespace"},
	reflect.TypeFor[admissionregistrationv1.ValidatingWebhook]():      {"admissionReviewVersions", "clientConfig", "name", "sideEffects"},
	reflect.TypeFor[admissionregistrationv1.Validation]():             {"expression"},
	reflect.TypeFor[admissionregistrationv1.Variable]():               {"expression", "name"},
	reflect.TypeFor[autoscalingv2.ContainerResourceMetricSource]():    {"container", "name", "target"},
	reflect.TypeFor[autoscalingv2.CrossVersionObjectReference]():      {"kind", "name"},
	reflect.TypeFor[autoscalingv2.ExternalMetricSource]():             {"metric", "target"},
	reflect.TypeFor[autoscalingv2.HPAScalingPolicy]():                 {"periodSeconds", "type", "value"},
	reflect.TypeFor[autoscalingv2.MetricIdentifier]():                 {"name"},
	reflect.TypeFor[autoscalingv2.MetricSpec]():                       {"type"},
	reflect.TypeFor[autoscalingv2.MetricTarget]():                     {"type"},
	reflect.TypeFor[autoscalingv2.ObjectMetricSource]():               {"describedObject", "metric", "target"},
	reflect.TypeFor[autoscalingv2.PodsMetricSource]():                 {"metric", "target"},
	reflect.TypeFor[autoscalingv2.ResourceMetricSource]():             {"name", "target"},
	reflect.TypeFor[batchv1.JobSpec]():                                {"template"},
	reflect.TypeFor[batchv1.PodFailurePolicyOnExitCodesRequirement](): {"operator", "values"},
	reflect.TypeFor[batchv1.PodFailurePolicyOnPodConditionsPattern](): {"type"},
	reflect.TypeFor[batchv1.PodFailurePolicyRule]():                   {"action"},
	reflect.TypeFor[batchv1.SuccessPolicy]():                          {"rules"},
	reflect.TypeFor[corev1.AWSElasticBlockStoreVolumeSource]():        {"volumeID"},
	reflect.TypeFor[corev1.AppArmorProfile]():                         {"type"},
	reflect.TypeFor[corev1.AzureDiskVolumeSource]():                   {"diskName", "diskURI"},
	reflect.TypeFor[corev1.AzureFilePersistentVolumeSource]():         {"secretName", "shareName"},
	reflect.TypeFor[corev1.AzureFileVolumeSource]():                   {"secretName", "shareName"},
	reflect.TypeFor[corev1.CSIPersistentVolumeSource]():               {"driver", "volumeHandle"},
	reflect.TypeFor[corev1.CSIVolumeSource]():                         {"driver"},
	reflect.TypeFor[corev1.CephFSPersistentVolumeSource]():            {"monitors"},
	reflect.TypeFor[corev1.CephFSVolumeSource]():                      {"monitors"},
	reflect.TypeFor[corev1.CinderPersistentVolumeSource]():            {"volumeID"},
	reflect.TypeFor[corev1.CinderVolumeSource]():                      {"volumeID"},
	reflect.TypeFor[corev1.ClusterTrustBundleProjection]():            {"path"},
	reflect.TypeFor[corev1.ConfigMapKeySelector]():                    {"key"},
	reflect.TypeFor[corev1.Container]():                               {"name"},
	reflect.TypeFor[corev1.ContainerPort]():                           {"containerPort"},
	reflect.TypeFor[corev1.ContainerResizePolicy]():                   {"resourceName", "restartPolicy"},
	reflect.TypeFor[corev1.ContainerRestartRule]():                    {"action"},
	reflect.TypeFor[corev1.ContainerRestartRuleOnExitCodes]():         {"operator"},
	reflect.TypeFor[corev1.DownwardAPIVolumeFile]():                   {"path"},
	reflect.TypeFor[corev1.EnvVar]():                                  {"name"},
	reflect.TypeFor[corev1.EphemeralContainerCommon]():                {"name"},
	reflect.TypeFor[corev1.FileKeySelector]():                         {"key", "path", "volumeName"},
	reflect.TypeFor[corev1.FlexPersistentVolumeSource]():              {"driver"},
	reflect.TypeFor[corev1.FlexVolumeSource]():                        {"driver"},
	reflect.TypeFor[corev1.GCEPersistentDiskVolumeSource]():           {"pdName"},
	reflect.TypeFor[corev1.GRPCAction]():                              {"port"},
	reflect.TypeFor[corev1.GitRepoVolumeSource]():                     {"repository"},
	reflect.TypeFor[corev1.GlusterfsPersistentVolumeSource]():         {"endpoints", "path"},
	reflect.TypeFor[corev1.GlusterfsVolumeSource]():                   {"endpoints", "path"},
	reflect.TypeFor[corev1.HTTPGetAction]():                           {"port"},
	reflect.TypeFor[corev1.HTTPHeader]():                              {"name"},
	reflect.TypeFor[corev1.HostAlias]():                               {"ip"},
	reflect.TypeFor[corev1.HostPathVolumeSource]():                    {"path"},
	reflect.TypeFor[corev1.ISCSIPersistentVolumeSource]():             {"iqn", "targetPortal"},
	reflect.TypeFor[corev1.ISCSIVolumeSource]():                       {"iqn", "targetPortal"},
	reflect.TypeFor[corev1.KeyToPath]():                               {"key", "path"},
	reflect.TypeFor[corev1.LimitRangeItem]():                          {"type"},
	reflect.TypeFor[corev1.LocalVolumeSource]():                       {"path"},
	reflect.TypeFor[corev1.NFSVolumeSource]():                         {"path", "server"},
	reflect.TypeFor[corev1.NodeSelector]():                            {"nodeSelectorTerms"},
	reflect.TypeFor[corev1.NodeSelectorRequirement]():                 {"key", "operator"},
	reflect.TypeFor[corev1.ObjectFieldSelector]():                     {"fieldPath"},
	reflect.TypeFor[corev1.PersistentVolumeClaimTemplate]():           {"spec"},
	reflect.TypeFor[corev1.PersistentVolumeClaimVolumeSource]():       {"claimName"},
	reflect.TypeFor[corev1.PhotonPersistentDiskVolumeSource]():        {"pdID"},
	reflect.TypeFor[corev1.PodAffinityTerm]():                         {"topologyKey"},
	reflect.TypeFor[corev1.PodCertificateProjection]():                {"keyType", "signerName"},
	reflect.TypeFor[corev1.PodOS]():                                   {"name"},
	reflect.TypeFor[corev1.PodReadinessGate]():                        {"conditionType"},
	reflect.TypeFor[corev1.PodResourceClaim]():                        {"name"},
	reflect.TypeFor[corev1.PodSchedulingGate]():                       {"name"},
	reflect.TypeFor[corev1.PodSpec]():                                 {"containers"},
	reflect.TypeFor[corev1.PortworxVolumeSource]():                    {"volumeID"},
	reflect.TypeFor[corev1.PreferredSchedulingTerm]():                 {"weight"},
	reflect.TypeFor[corev1.QuobyteVolumeSource]():                     {"registry", "volume"},
	reflect.TypeFor[corev1.RBDPersistentVolumeSource]():               {"image", "monitors"},
	reflect.TypeFor[corev1.RBDVolumeSource]():                         {"image", "monitors"},
	reflect.TypeFor[corev1.ResourceClaim]():                           {"name"},
	reflect.TypeFor[corev1.ResourceFieldSelector]():                   {"resource"},
	reflect.TypeFor[corev1.ScaleIOPersistentVolumeSource]():           {"gateway", "system"},
	reflect.TypeFor[corev1.ScaleIOVolumeSource]():                     {"gateway", "system"},
	reflect.TypeFor[corev1.ScopedResourceSelectorRequirement]():       {"operator", "scopeName"},
	reflect.TypeFor[corev1.SeccompProfile]():                          {"type"},
	reflect.TypeFor[corev1.SecretKeySelector]():                       {"key"},
	reflect.TypeFor[corev1.ServiceAccountTokenProjection]():           {"path"},
	reflect.TypeFor[corev1.ServicePort]():                             {"port"},
	reflect.TypeFor[corev1.Sysctl]():                                  {"name"},
	reflect.TypeFor[corev1.TCPSocketAction]():                         {"port"},
	reflect.TypeFor[corev1.TopologySelectorLabelRequirement]():        {"key", "values"},
	reflect.TypeFor[corev1.TopologySpreadConstraint]():                {"maxSkew", "topologyKey", "whenUnsatisfiable"},
	reflect.TypeFor[corev1.TypedLocalObjectReference]():               {"kind", "name"},
	reflect.TypeFor[corev1.TypedObjectReference]():                    {"kind", "name"},
	reflect.TypeFor[corev1.Volume]():                                  {"name"},
	reflect.TypeFor[corev1.VolumeDevice]():                            {"devicePath", "name"},
	reflect.TypeFor[corev1.VolumeMount]():                             {"mountPath", "name"},
	reflect.TypeFor[corev1.VsphereVirtualDiskVolumeSource]():          {"volumePath"},
	reflect.TypeFor[corev1.WeightedPodAffinityTerm]():                 {"podAffinityTerm", "weight"},
	reflect.TypeFor[discoveryv1.Endpoint]():                           {"addresses"},
	reflect.TypeFor[discoveryv1.ForNode]():                            {"name"},
	reflect.TypeFor[metav1.LabelSelectorRequirement]():                {"key", "operator"},
	reflect.TypeFor[networkingv1.HTTPIngressPath]():                   {"backend", "pathType"},
	reflect.TypeFor[networkingv1.HTTPIngressRuleValue]():              {"paths"},
	reflect.TypeFor[networkingv1.IPBlock]():                           {"cidr"},
	reflect.TypeFor[networkingv1.IngressClassParametersReference]():   {"kind", "name"},
	reflect.TypeFor[networkingv1.IngressServiceBackend]():             {"name"},
	reflect.TypeFor[rbacv1.PolicyRule]():                              {"verbs"},
	reflect.TypeFor[rbacv1.RoleRef]():                                 {"kind", "name"},
	reflect.TypeFor[rbacv1.Subject]():                                 {"kind", "name"},
}

// apiUnchecked lists, by type, the fields below which the schema requires
// nothing: the API server does not validate what they hold.
var apiUnchecked = map[reflect.Type][]string{
	// A horizontal pod autoscaler's metric selector.
	reflect.TypeFor[autoscalingv2.MetricIdentifier](): {"selector"},
}

// withAPIRequired returns node, the schema of a value of the type typ, with
// every field below it that apiRequired lists marked Required. node is not
// modified.
func withAPIRequired(typ reflect.Type, node oam.PropertySchema) oam.PropertySchema {
	typ = baseType(typ)
	switch {
	case node.Items != nil && typ.Kind() == reflect.Slice:
		item := withAPIRequired(typ.Elem(), *node.Items)
		node.Items = &item
	case node.AdditionalPropertiesSchema != nil && typ.Kind() == reflect.Map:
		value := withAPIRequired(typ.Elem(), *node.AdditionalPropertiesSchema)
		node.AdditionalPropertiesSchema = &value
	case node.Properties != nil && typ.Kind() == reflect.Struct:
		fields := maps.Clone(node.Properties)
		eachJSONField(typ, func(owner reflect.Type, name string, f reflect.StructField) {
			if field, ok := fields[name]; ok && !slices.Contains(apiUnchecked[owner], name) {
				field = withAPIRequired(f.Type, field)
				field.Required = field.Required || slices.Contains(apiRequired[owner], name)
				fields[name] = field
			}
		})
		node.Properties = fields
	}
	return node
}
