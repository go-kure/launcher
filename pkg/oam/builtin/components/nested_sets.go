package components

import (
	"cmp"
	"maps"
	"reflect"
	"slices"
	"strings"

	volsyncv1alpha1 "github.com/backube/volsync/api/v1alpha1"
	cmacme "github.com/cert-manager/cert-manager/pkg/apis/acme/v1"
	certv1 "github.com/cert-manager/cert-manager/pkg/apis/certmanager/v1"
	ciliumv2 "github.com/cilium/cilium/pkg/k8s/apis/cilium.io/v2"
	barmanapi "github.com/cloudnative-pg/barman-cloud/pkg/api"
	cnpgv1 "github.com/cloudnative-pg/cloudnative-pg/api/v1"
	barmanv1 "github.com/cloudnative-pg/plugin-barman-cloud/api/v1"
	esv1 "github.com/external-secrets/external-secrets/apis/externalsecrets/v1"
	helmv2 "github.com/fluxcd/helm-controller/api/v2"
	imageautov1 "github.com/fluxcd/image-automation-controller/api/v1"
	kustv1 "github.com/fluxcd/kustomize-controller/api/v1"
	fluxmeta "github.com/fluxcd/pkg/apis/meta"
	sourcev1 "github.com/fluxcd/source-controller/api/v1"
	swv1beta1 "github.com/fluxcd/source-watcher/api/v2/v1beta1"
	vmv1alpha1 "github.com/go-kure/kure/pkg/kubernetes/victoriametrics/api/v1alpha1"
	mdbv1 "github.com/mariadb-operator/mariadb-operator/v26/api/v1alpha1"
	monitoringv1 "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1"
	admissionregistrationv1 "k8s.io/api/admissionregistration/v1"
	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/go-kure/launcher/pkg/oam"
)

// This file declares the fixed-set fields one level inside the objects a kind
// component's schema leaves open (go-kure/launcher#1948). The object stays
// open: only those fields are added to it, each with its `enum`. Left without
// one, as the API takes other values too: gateway `addresses[].type` and
// `addresses[].routability`, backendtlspolicy
// `validation.wellKnownCACertificates` and limitrange `limits[].type` (each
// takes a domain-prefixed name).

// typeSets are the fixed sets of the named string types, by type. The
// VictoriaMetrics kinds also read it for their top-level properties. A set
// holds "" where the kinds take an authored "".
var typeSets = map[reflect.Type][]any{
	reflect.TypeFor[appsv1.DaemonSetUpdateStrategyType]():                  enumValues(orEmpty(daemonSetUpdates)),
	reflect.TypeFor[appsv1.DeploymentStrategyType]():                       enumValues(orEmpty(deploymentUpdates)),
	reflect.TypeFor[appsv1.StatefulSetUpdateStrategyType]():                enumValues(orEmpty(statefulSetUpdates)),
	reflect.TypeFor[appsv1.PersistentVolumeClaimRetentionPolicyType]():     enumValues(orEmpty([]appsv1.PersistentVolumeClaimRetentionPolicyType{appsv1.RetainPersistentVolumeClaimRetentionPolicyType, appsv1.DeletePersistentVolumeClaimRetentionPolicyType})),
	reflect.TypeFor[autoscalingv2.MetricSourceType]():                      enumValues(orEmpty([]autoscalingv2.MetricSourceType{autoscalingv2.ObjectMetricSourceType, autoscalingv2.PodsMetricSourceType, autoscalingv2.ResourceMetricSourceType, autoscalingv2.ContainerResourceMetricSourceType, autoscalingv2.ExternalMetricSourceType})),
	reflect.TypeFor[imageautov1.UpdateStrategyName]():                      enumValues([]string{"Setters"}),
	reflect.TypeFor[admissionregistrationv1.FailurePolicyType]():           enumValues(orEmpty(failurePolicies)),
	reflect.TypeFor[admissionregistrationv1.MatchPolicyType]():             enumValues(orEmpty([]admissionregistrationv1.MatchPolicyType{admissionregistrationv1.Exact, admissionregistrationv1.Equivalent})),
	reflect.TypeFor[admissionregistrationv1.ParameterNotFoundActionType](): enumValues([]admissionregistrationv1.ParameterNotFoundActionType{admissionregistrationv1.AllowAction, admissionregistrationv1.DenyAction}),
	reflect.TypeFor[admissionregistrationv1.PatchType]():                   enumValues(orEmpty([]admissionregistrationv1.PatchType{admissionregistrationv1.PatchTypeApplyConfiguration, admissionregistrationv1.PatchTypeJSONPatch})),
	reflect.TypeFor[admissionregistrationv1.ReinvocationPolicyType]():      enumValues(orEmpty(reinvocationPolicies)),
	// The API server takes Unknown and Some on no new object.
	reflect.TypeFor[admissionregistrationv1.SideEffectClass](): enumValues(orEmpty([]admissionregistrationv1.SideEffectClass{admissionregistrationv1.SideEffectClassNone, admissionregistrationv1.SideEffectClassNoneOnDryRun})),
	// The reasons a ValidatingAdmissionPolicy validation takes.
	reflect.TypeFor[metav1.StatusReason]():                    enumValues(orEmpty([]metav1.StatusReason{metav1.StatusReasonForbidden, metav1.StatusReasonInvalid, metav1.StatusReasonRequestEntityTooLarge})),
	reflect.TypeFor[monitoringv1.AdditionalLabelSelectors]():  enumValues(orEmpty([]string{"OnResource", "OnShard"})),
	reflect.TypeFor[monitoringv1.RemoteWriteMessageVersion](): enumValues(orEmpty(monitoringRemoteWrites)),
	reflect.TypeFor[monitoringv1.RemoteWriteMode]():           enumValues([]monitoringv1.RemoteWriteMode{monitoringv1.RemoteWriteModeNone, monitoringv1.RemoteWriteModeStateless, monitoringv1.RemoteWriteModeStatelessST}),
	reflect.TypeFor[monitoringv1.Scheme]():                    enumValues(orEmpty([]string{"HTTP", "HTTPS", "http", "https"})),
	reflect.TypeFor[monitoringv1.ScrapeProtocol]():            enumValues(orEmpty(monitoringScrapeProtocols)),
	reflect.TypeFor[monitoringv1.ShardingStrategyMode]():      enumValues(orEmpty([]string{"Address", "Topology"})),
	reflect.TypeFor[monitoringv1.TLSVersion]():                enumValues(orEmpty([]string{"TLS10", "TLS11", "TLS12", "TLS13"})),
	reflect.TypeFor[monitoringv1.TranslationStrategyOption](): enumValues(orEmpty([]string{"NoTranslation", "NoUTF8EscapingWithSuffixes", "UnderscoreEscapingWithSuffixes", "UnderscoreEscapingWithoutSuffixes"})),
	reflect.TypeFor[volsyncv1alpha1.CopyMethodType]():         enumValues(orEmpty([]string{"Clone", "Direct", "None", "Snapshot"})),
	reflect.TypeFor[vmv1alpha1.VLDistributedBackendType]():    enumValues(orEmpty([]vmv1alpha1.VLDistributedBackendType{vmv1alpha1.VLDistributedBackendTypeVLCluster, vmv1alpha1.VLDistributedBackendTypeVLSingle})),
	reflect.TypeFor[vmv1alpha1.VMDistributedBackendType]():    enumValues(orEmpty([]vmv1alpha1.VMDistributedBackendType{vmv1alpha1.VMDistributedBackendTypeVMCluster, vmv1alpha1.VMDistributedBackendTypeVMSingle})),
	reflect.TypeFor[vmv1alpha1.VLDistributedTrafficMode]():    enumValues(orEmpty([]vmv1alpha1.VLDistributedTrafficMode{vmv1alpha1.VLDistributedTrafficModeReadWrite, vmv1alpha1.VLDistributedTrafficModeReadOnly, vmv1alpha1.VLDistributedTrafficModeWriteOnly, vmv1alpha1.VLDistributedTrafficModeMaintenance})),
	reflect.TypeFor[vmv1alpha1.VMDistributedTrafficMode]():    enumValues(orEmpty([]vmv1alpha1.VMDistributedTrafficMode{vmv1alpha1.VMDistributedTrafficModeReadWrite, vmv1alpha1.VMDistributedTrafficModeReadOnly, vmv1alpha1.VMDistributedTrafficModeWriteOnly, vmv1alpha1.VMDistributedTrafficModeMaintenance})),
	reflect.TypeFor[cmacme.ACMERenewalInformationSource]():    enumValues(orEmpty([]string{"ARI", "None"})),
	reflect.TypeFor[certv1.CertificateOutputFormatType]():     enumValues(orEmpty([]string{"CombinedPEM", "DER"})),
	reflect.TypeFor[certv1.PrivateKeyAlgorithm]():             enumValues(orEmpty([]string{"ECDSA", "Ed25519", "MLDSA", "RSA"})),
	reflect.TypeFor[certv1.PrivateKeyEncoding]():              enumValues(orEmpty([]string{"PKCS1", "PKCS8"})),
	reflect.TypeFor[certv1.PrivateKeyRotationPolicy]():        enumValues(orEmpty([]string{"Always", "Never"})),
	reflect.TypeFor[esv1.ExternalSecretCreationPolicy]():      enumValues([]string{"CreateOrMerge", "Merge", "None", "Orphan", "Owner"}),
	reflect.TypeFor[esv1.ExternalSecretDeletionPolicy]():      enumValues([]string{"Delete", "Merge", "Retain"}),
	reflect.TypeFor[esv1.ExternalSecretRefreshPolicy]():       enumValues(orEmpty(secretRefreshPolicies)),
	reflect.TypeFor[esv1.ExternalSecretSyncWindowKind]():      enumValues(orEmpty([]string{"allow", "deny"})),
	reflect.TypeFor[cnpgv1.PgBouncerPoolMode]():               enumValues([]string{"session", "transaction"}),
	reflect.TypeFor[cnpgv1.PasswordMode]():                    enumValues(orEmpty([]cnpgv1.PasswordMode{cnpgv1.PasswordModeGenerate, cnpgv1.PasswordModeSecret, cnpgv1.PasswordModeExternal, cnpgv1.PasswordModeSetNull})),
	reflect.TypeFor[corev1.DNSPolicy]():                       enumValues(orEmpty(dnsPolicies)),
	reflect.TypeFor[corev1.NodeInclusionPolicy]():             enumValues(orEmpty([]corev1.NodeInclusionPolicy{corev1.NodeInclusionPolicyIgnore, corev1.NodeInclusionPolicyHonor})),
	reflect.TypeFor[corev1.MountPropagationMode]():            enumValues(orEmpty([]corev1.MountPropagationMode{corev1.MountPropagationNone, corev1.MountPropagationHostToContainer, corev1.MountPropagationBidirectional})),
	reflect.TypeFor[corev1.RecursiveReadOnlyMode]():           enumValues(orEmpty([]corev1.RecursiveReadOnlyMode{corev1.RecursiveReadOnlyDisabled, corev1.RecursiveReadOnlyIfPossible, corev1.RecursiveReadOnlyEnabled})),
	reflect.TypeFor[corev1.PersistentVolumeAccessMode]():      enumValues(orEmpty(accessModeSet)),
	reflect.TypeFor[corev1.PersistentVolumeMode]():            enumValues(orEmpty(volumeModeSet)),
	reflect.TypeFor[corev1.PodFSGroupChangePolicy]():          enumValues(orEmpty([]corev1.PodFSGroupChangePolicy{corev1.FSGroupChangeOnRootMismatch, corev1.FSGroupChangeAlways})),
	reflect.TypeFor[corev1.ProcMountType]():                   enumValues(orEmpty([]corev1.ProcMountType{corev1.DefaultProcMount, corev1.UnmaskedProcMount})),
	reflect.TypeFor[corev1.Protocol]():                        enumValues(orEmpty([]corev1.Protocol{corev1.ProtocolTCP, corev1.ProtocolUDP, corev1.ProtocolSCTP})),
	reflect.TypeFor[corev1.PullPolicy]():                      enumValues(orEmpty(pullPolicies)),
	reflect.TypeFor[corev1.ServiceAffinity]():                 enumValues(orEmpty([]corev1.ServiceAffinity{corev1.ServiceAffinityClientIP, corev1.ServiceAffinityNone})),
	reflect.TypeFor[corev1.ServiceExternalTrafficPolicy]():    enumValues(orEmpty([]corev1.ServiceExternalTrafficPolicy{corev1.ServiceExternalTrafficPolicyCluster, corev1.ServiceExternalTrafficPolicyLocal})),
	reflect.TypeFor[corev1.ServiceType]():                     enumValues(orEmpty([]corev1.ServiceType{corev1.ServiceTypeClusterIP, corev1.ServiceTypeNodePort, corev1.ServiceTypeLoadBalancer, corev1.ServiceTypeExternalName})),
	reflect.TypeFor[corev1.TerminationMessagePolicy]():        enumValues(orEmpty(terminationMessagePolicies)),
	reflect.TypeFor[corev1.UnsatisfiableConstraintAction]():   enumValues(orEmpty([]corev1.UnsatisfiableConstraintAction{corev1.DoNotSchedule, corev1.ScheduleAnyway})),
	reflect.TypeFor[corev1.ResourceQuotaScope]():              enumValues(orEmpty([]corev1.ResourceQuotaScope{corev1.ResourceQuotaScopeTerminating, corev1.ResourceQuotaScopeNotTerminating, corev1.ResourceQuotaScopeBestEffort, corev1.ResourceQuotaScopeNotBestEffort, corev1.ResourceQuotaScopePriorityClass, corev1.ResourceQuotaScopeCrossNamespacePodAffinity, corev1.ResourceQuotaScopeVolumeAttributesClass})),
	reflect.TypeFor[corev1.ScopeSelectorOperator]():           enumValues(orEmpty([]corev1.ScopeSelectorOperator{corev1.ScopeSelectorOpIn, corev1.ScopeSelectorOpNotIn, corev1.ScopeSelectorOpExists, corev1.ScopeSelectorOpDoesNotExist})),
	reflect.TypeFor[autoscalingv2.MetricTargetType]():         enumValues(orEmpty([]autoscalingv2.MetricTargetType{autoscalingv2.UtilizationMetricType, autoscalingv2.ValueMetricType, autoscalingv2.AverageValueMetricType})),
	reflect.TypeFor[autoscalingv2.ScalingPolicySelect]():      enumValues(orEmpty([]autoscalingv2.ScalingPolicySelect{autoscalingv2.MaxChangePolicySelect, autoscalingv2.MinChangePolicySelect, autoscalingv2.DisabledPolicySelect})),
	reflect.TypeFor[autoscalingv2.HPAScalingPolicyType]():     enumValues(orEmpty([]autoscalingv2.HPAScalingPolicyType{autoscalingv2.PodsScalingPolicy, autoscalingv2.PercentScalingPolicy})),
	reflect.TypeFor[networkingv1.PathType]():                  enumValues(orEmpty([]networkingv1.PathType{networkingv1.PathTypeExact, networkingv1.PathTypePrefix, networkingv1.PathTypeImplementationSpecific})),
	reflect.TypeFor[admissionregistrationv1.OperationType]():  enumValues(orEmpty([]admissionregistrationv1.OperationType{admissionregistrationv1.OperationAll, admissionregistrationv1.Create, admissionregistrationv1.Update, admissionregistrationv1.Delete, admissionregistrationv1.Connect})),
	reflect.TypeFor[admissionregistrationv1.ScopeType]():      enumValues(orEmpty([]admissionregistrationv1.ScopeType{admissionregistrationv1.ClusterScope, admissionregistrationv1.NamespacedScope, admissionregistrationv1.AllScopes})),
}

// fieldSets are the fixed sets a CRD marker puts on one field, by the struct
// that declares it and the json name: the field is a plain string, or its marker
// takes fewer values than its type. A field here wins over typeSets.
var fieldSets = map[reflect.Type]map[string][]any{
	reflect.TypeFor[kustv1.Decryption]():                    {"provider": enumValues(orEmpty([]string{"sops"}))},
	reflect.TypeFor[kustv1.PostBuild]():                     {"substituteStrategy": enumValues(orEmpty([]string{"Always", "WithVariables"}))},
	reflect.TypeFor[helmv2.CrossNamespaceSourceReference](): {"kind": enumValues(orEmpty([]string{"ExternalArtifact", "HelmChart", "OCIRepository"}))},
	reflect.TypeFor[helmv2.DriftDetection]():                {"mode": enumValues(orEmpty([]string{"disabled", "enabled", "warn"}))},
	reflect.TypeFor[helmv2.HelmChartTemplate]():             {"kind": enumValues(orEmpty([]string{"HelmChart", "OCIRepository"}))},
	reflect.TypeFor[helmv2.Install]():                       {"crds": enumValues(orEmpty([]string{"Create", "CreateReplace", "Skip"}))},
	reflect.TypeFor[helmv2.InstallStrategy]():               {"name": enumValues(orEmpty([]string{"RemediateOnFailure", "RetryOnFailure"}))},
	reflect.TypeFor[helmv2.UpgradeStrategy]():               {"name": enumValues(orEmpty([]string{"RemediateOnFailure", "RetryOnFailure"}))},
	reflect.TypeFor[helmv2.UpgradeRemediation]():            {"strategy": enumValues(orEmpty([]string{"rollback", "uninstall"}))},
	reflect.TypeFor[helmv2.Rollback]():                      {"serverSideApply": enumValues(orEmpty([]string{"auto", "disabled", "enabled"}))},
	reflect.TypeFor[helmv2.Uninstall]():                     {"deletionPropagation": enumValues(orEmpty([]string{"background", "foreground", "orphan"}))},
	reflect.TypeFor[helmv2.Upgrade](): {
		"chartNameChangeStrategy": enumValues(orEmpty([]string{"InPlaceUpdate", "Reinstall"})),
		"crds":                    enumValues(orEmpty([]string{"Create", "CreateReplace", "Skip"})),
		"serverSideApply":         enumValues(orEmpty([]string{"auto", "disabled", "enabled"})),
	},
	reflect.TypeFor[swv1beta1.CopyOperation]():  {"strategy": enumValues(orEmpty([]string{"Extract", "Merge", "Overwrite"}))},
	reflect.TypeFor[helmv2.WaitStrategy]():      {"name": enumValues(orEmpty([]string{"legacy", "poller"}))},
	reflect.TypeFor[fluxmeta.ValuesReference](): {"kind": enumValues([]string{"ConfigMap", "Secret"})},
	reflect.TypeFor[mdbv1.BootstrapFrom](): {
		// "" is taken with a point in time recovery and refused otherwise (mariadbZerosOf).
		"backupContentType": enumValues(orEmpty([]string{"Logical", "Physical"})),
		"logLevel":          enumValues(mariadbLogLevels),
	},
	reflect.TypeFor[mdbv1.Container]():       {"imagePullPolicy": enumValues(orEmpty(pullPolicies))},
	reflect.TypeFor[mdbv1.GaleraSpec]():      {"sst": enumValues(orEmpty([]string{"mariabackup", "mysqldump", "rsync"}))},
	reflect.TypeFor[mdbv1.ReplicationSpec](): {"semiSyncWaitPoint": enumValues(orEmpty([]string{"AfterCommit", "AfterSync"}))},
	reflect.TypeFor[monitoringv1.ObjectReference](): {
		"group":    enumValues([]string{"monitoring.coreos.com"}),
		"resource": enumValues(orEmpty([]string{"podmonitors", "probes", "prometheusrules", "scrapeconfigs", "servicemonitors"})),
	},
	reflect.TypeFor[monitoringv1.RelabelConfig](): {"action": enumValues([]string{
		"Drop", "DropEqual", "HashMod", "Keep", "KeepEqual", "LabelDrop", "LabelKeep", "LabelMap", "Lowercase", "Replace", "Uppercase",
		"drop", "dropequal", "hashmod", "keep", "keepequal", "labeldrop", "labelkeep", "labelmap", "lowercase", "replace", "uppercase",
	})},
	reflect.TypeFor[monitoringv1.ShardRetentionPolicy](): {"whenScaled": enumValues(orEmpty([]string{"Delete", "Retain"}))},
	reflect.TypeFor[monitoringv1.ThanosSpec](): {
		"logFormat": enumValues(orEmpty(monitoringLogFormats)),
		"logLevel":  enumValues(orEmpty(monitoringLogLevels)),
	},
	reflect.TypeFor[monitoringv1.TracingConfig](): {
		"clientType":  enumValues(orEmpty([]string{"GRPC", "HTTP", "grpc", "http"})),
		"compression": enumValues(orEmpty([]string{"Gzip", "gzip"})),
	},
	reflect.TypeFor[sourcev1.BucketSTSSpec]():             {"provider": enumValues(orEmpty([]string{"aws", "ldap"}))},
	reflect.TypeFor[sourcev1.GitRepositoryVerification](): {"mode": enumValues(orEmpty([]string{"HEAD", "Tag", "TagAndHEAD", "head"}))},
	reflect.TypeFor[sourcev1.HelmChartVerification]():     {"provider": enumValues([]string{"cosign", "notation"})},
	reflect.TypeFor[sourcev1.OCILayerSelector]():          {"operation": enumValues(orEmpty([]string{"copy", "extract"}))},
	reflect.TypeFor[sourcev1.OCIRepositoryVerification](): {"provider": enumValues([]string{"cosign", "notation"})},
	reflect.TypeFor[certv1.CertificateRenewal]():          {"policy": enumValues(orEmpty([]string{"Disabled", "RenewBefore"}))},
	reflect.TypeFor[ciliumv2.CiliumBGPFamily](): {
		"afi": enumValues(orEmpty([]string{"ipv4", "ipv6", "l2vpn", "ls", "opaque"})),
		"safi": enumValues(orEmpty([]string{
			"encapsulation", "evpn", "flowspec_unicast", "flowspec_vpn", "key_value", "ls", "mpls_label", "mpls_vpn",
			"mpls_vpn_multicast", "multicast", "mup", "route_target_constraints", "sr_policy", "unicast", "vpls",
		})),
	},
	reflect.TypeFor[esv1.SecretStoreRef]():                      {"kind": enumValues(orEmpty([]string{"ClusterSecretStore", "SecretStore"}))},
	reflect.TypeFor[cnpgv1.BackupConfiguration]():               {"target": enumValues(cnpgBackupTargets)},
	reflect.TypeFor[cnpgv1.DatabaseObjectSpec]():                {"ensure": enumValues(cnpgEnsureOptions)},
	reflect.TypeFor[barmanapi.BarmanObjectStoreConfiguration](): {"s3AddressingStyle": enumValues(orEmpty([]string{"auto", "path", "virtual"}))},
	reflect.TypeFor[barmanv1.InstanceSidecarConfiguration]():    {"logLevel": enumValues(cnpgLogLevels)},
}

// nestedEnumKinds is the API type whose fields each component kind publishes,
// for the kinds with a fixed set inside an open object. The VictoriaMetrics
// kinds are not here: vmSchema holds the type.
var nestedEnumKinds = map[string]reflect.Type{
	"alertmanager":                     reflect.TypeFor[monitoringv1.AlertmanagerSpec](),
	"artifactgenerator":                reflect.TypeFor[swv1beta1.ArtifactGeneratorSpec](),
	"backendtlspolicy":                 reflect.TypeFor[gatewayv1.BackendTLSPolicySpec](),
	"bucket":                           reflect.TypeFor[sourcev1.BucketSpec](),
	"certificate":                      reflect.TypeFor[certv1.CertificateSpec](),
	"cilium-bgppeerconfig":             reflect.TypeFor[ciliumv2.CiliumBGPPeerConfigSpec](),
	"clusterissuer":                    reflect.TypeFor[certv1.IssuerSpec](),
	"clusterexternalsecret":            reflect.TypeFor[esv1.ClusterExternalSecretSpec](),
	"cnpg-cluster":                     reflect.TypeFor[cnpgv1.ClusterSpec](),
	"cnpg-database":                    reflect.TypeFor[cnpgv1.DatabaseSpec](),
	"cnpg-databaserole":                reflect.TypeFor[cnpgv1.DatabaseRoleSpec](),
	"cnpg-objectstore":                 reflect.TypeFor[barmanv1.ObjectStoreSpec](),
	"cnpg-pooler":                      reflect.TypeFor[cnpgv1.PoolerSpec](),
	"endpointslice":                    reflect.TypeFor[discoveryv1.EndpointSlice](),
	"externalsecret":                   reflect.TypeFor[esv1.ExternalSecretSpec](),
	"fluxcd-kustomization":             reflect.TypeFor[kustv1.KustomizationSpec](),
	"gitrepository":                    reflect.TypeFor[sourcev1.GitRepositorySpec](),
	"helmchart":                        reflect.TypeFor[sourcev1.HelmChartSpec](),
	"helmrelease":                      reflect.TypeFor[helmv2.HelmReleaseSpec](),
	"horizontalpodautoscaler":          reflect.TypeFor[autoscalingv2.HorizontalPodAutoscalerSpec](),
	"imageupdateautomation":            reflect.TypeFor[imageautov1.ImageUpdateAutomationSpec](),
	"issuer":                           reflect.TypeFor[certv1.IssuerSpec](),
	"mariadb":                          reflect.TypeFor[mdbv1.MariaDBSpec](),
	"mariadb-backup":                   reflect.TypeFor[mdbv1.BackupSpec](),
	"mariadb-physicalbackup":           reflect.TypeFor[mdbv1.PhysicalBackupSpec](),
	"mariadb-restore":                  reflect.TypeFor[mdbv1.RestoreSpec](),
	"mariadb-sqljob":                   reflect.TypeFor[mdbv1.SqlJobSpec](),
	"mutatingadmissionpolicy":          reflect.TypeFor[admissionregistrationv1.MutatingAdmissionPolicySpec](),
	"mutatingadmissionpolicybinding":   reflect.TypeFor[admissionregistrationv1.MutatingAdmissionPolicyBindingSpec](),
	"mutatingwebhookconfiguration":     reflect.TypeFor[admissionregistrationv1.MutatingWebhookConfiguration](),
	"persistentvolume":                 reflect.TypeFor[corev1.PersistentVolumeSpec](),
	"ocirepository":                    reflect.TypeFor[sourcev1.OCIRepositorySpec](),
	"podmonitor":                       reflect.TypeFor[monitoringv1.PodMonitorSpec](),
	"prometheus":                       reflect.TypeFor[monitoringv1.PrometheusSpec](),
	"prometheus-probe":                 reflect.TypeFor[monitoringv1.ProbeSpec](),
	"replicationdestination":           reflect.TypeFor[volsyncv1alpha1.ReplicationDestinationSpec](),
	"replicationsource":                reflect.TypeFor[volsyncv1alpha1.ReplicationSourceSpec](),
	"servicemonitor":                   reflect.TypeFor[monitoringv1.ServiceMonitorSpec](),
	"statefulset":                      reflect.TypeFor[appsv1.StatefulSetSpec](),
	"thanosruler":                      reflect.TypeFor[monitoringv1.ThanosRulerSpec](),
	"validatingadmissionpolicy":        reflect.TypeFor[admissionregistrationv1.ValidatingAdmissionPolicySpec](),
	"validatingadmissionpolicybinding": reflect.TypeFor[admissionregistrationv1.ValidatingAdmissionPolicyBindingSpec](),
	"validatingwebhookconfiguration":   reflect.TypeFor[admissionregistrationv1.ValidatingWebhookConfiguration](),
}

// withNestedEnums is withTypedEnums over the API type of the component kind. A
// kind that is not in nestedEnumKinds keeps its schema.
func withNestedEnums(kind string, schema map[string]oam.PropertySchema) map[string]oam.PropertySchema {
	typ, ok := nestedEnumKinds[kind]
	if !ok {
		return schema
	}
	schema = withTypedEnums(typ, schema)
	switch kind {
	case "alertmanager", "prometheus", "thanosruler":
		refuseEmptyOperatorValues(schema)
	}
	return schema
}

// refuseEmptyOperatorValues takes "" out of the fields of the containers and
// mounts the Prometheus operator kinds carry that they refuse an authored one
// of, where the other kinds take it. A pod's sets hold no "" for them.
func refuseEmptyOperatorValues(schema map[string]oam.PropertySchema) {
	containers := []string{"Container.imagePullPolicy", "Container.terminationMessagePolicy"}
	lists := map[string][]string{
		"containers":     containers,
		"initContainers": containers,
		"volumeMounts":   {"VolumeMount.mountPropagation", "VolumeMount.recursiveReadOnly"},
	}
	for name, keys := range lists {
		list := schema[name]
		if list.Items == nil {
			continue
		}
		item := *list.Items
		item.Properties = maps.Clone(item.Properties)
		for _, key := range keys {
			_, field, _ := strings.Cut(key, ".")
			node := item.Properties[field]
			node.Enum = slices.Clone(apiFieldEnums[key])
			item.Properties[field] = node
		}
		list.Items = &item
		schema[name] = list
	}
}

// withTypedEnums declares, on each open object and open list item of schema
// whose field of the API type typ is a struct, the fields of that struct that
// are a fixed set. It changes schema and returns it.
func withTypedEnums(typ reflect.Type, schema map[string]oam.PropertySchema) map[string]oam.PropertySchema {
	eachJSONField(typ, func(_ reflect.Type, name string, f reflect.StructField) {
		prop, ok := schema[name]
		if !ok {
			return
		}
		ft := baseType(f.Type)
		if ft.Kind() == reflect.Slice && prop.Items != nil {
			item := withFieldEnums(*prop.Items, baseType(ft.Elem()))
			prop.Items = &item
		} else {
			prop = withFieldEnums(prop, ft)
		}
		schema[name] = prop
	})
	return schema
}

// listedValueText and listedValuesText describe a node, and a list, declared for
// its fixed set alone: they say nothing the enum does not, so withAPIFields puts
// the type's own text in their place.
const (
	listedValueText  = "One of the listed values."
	listedValuesText = "A list of the listed values."
)

// ownFieldTexts describes, by "<Go type>.<json name>", the fields whose type's
// text names a value the published set refuses: launcher's words stay there.
var ownFieldTexts = map[string]string{
	// The type spells the set's ReadOnly and ReadWrite as two words.
	"AzureDiskVolumeSource.cachingMode": "The host caching mode, one of the listed values.",
	// The type lists Unauthorized, which the API server refuses.
	"Validation.reason": "Why the validation failed, one of the listed values.",
}

// withFieldEnums adds to node, an object over the struct type typ, a property
// for each of its fields that is a fixed set, where node is open. A field
// declared already gets the set where it has no `enum`, keeps the rest of its
// declaration, and is read for the fields below it, open or not. A node
// api_schema.go derived from its type is left as it is: it holds its sets at
// every depth, and a field it lacks is one the kind refuses.
func withFieldEnums(node oam.PropertySchema, typ reflect.Type) oam.PropertySchema {
	if node.GoValue || node.Type != oam.PropertyTypeObject || typ.Kind() != reflect.Struct {
		return node
	}
	properties := map[string]oam.PropertySchema{}
	maps.Copy(properties, node.Properties)
	eachJSONField(typ, func(owner reflect.Type, name string, f reflect.StructField) {
		ft, list := baseType(f.Type), false
		if ft.Kind() == reflect.Slice {
			ft, list = baseType(ft.Elem()), true
		}
		set := fieldSet(owner, name, ft)
		field, declared := properties[name]
		// A node declared below holds its own fixed sets too.
		if declared && field.Items != nil {
			nested := withFieldEnums(*field.Items, ft)
			field.Items = &nested
		} else if declared {
			field = withFieldEnums(field, ft)
		}
		if set == nil || (!declared && !node.AdditionalProperties) {
			if declared {
				properties[name] = field
			}
			return
		}
		item := oam.PropertySchema{Type: oam.PropertyTypeString, Description: cmp.Or(ownFieldTexts[owner.Name()+"."+name], listedValueText), Enum: set}
		switch {
		case !declared && list:
			field = oam.PropertySchema{Type: oam.PropertyTypeArray, Description: listedValuesText, Items: &item}
		case !declared:
			field = item
		case list && field.Items != nil && len(field.Items.Enum) == 0:
			items := *field.Items
			items.Enum = set
			field.Items = &items
		case !list && field.Type == oam.PropertyTypeString && len(field.Enum) == 0:
			field.Enum = set
		}
		properties[name] = field
	})
	if len(properties) > 0 {
		node.Properties = properties
	}
	return node
}

// fieldSet is the fixed set of the field name of the struct type owner, whose
// values are of the type ft, or nil: the field's own, else its type's, else, for
// a core/v1 type, the one a pod's schema holds for it (apiFieldEnums). It holds
// no "" the API server would refuse there (refusedEmpty).
func fieldSet(owner reflect.Type, name string, ft reflect.Type) []any {
	set := fieldSets[owner][name]
	if set == nil {
		set = typeSets[ft]
	}
	if set == nil && owner.PkgPath() == reflect.TypeFor[corev1.Container]().PkgPath() {
		set = apiFieldEnums[owner.Name()+"."+name]
	}
	set = slices.Clone(set) // a table's slice is not a caller's to write
	if refusedEmpty(owner, name) {
		set = slices.DeleteFunc(set, isEmptyString)
	}
	return set
}

func isEmptyString(v any) bool { return v == "" }

// eachJSONField calls visit for each field of the struct type t that has a json
// name, those of an embedded struct among them, with the struct that declares it.
func eachJSONField(t reflect.Type, visit func(owner reflect.Type, name string, f reflect.StructField)) {
	for f := range t.Fields() {
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		switch {
		case name == "" && f.Anonymous && baseType(f.Type).Kind() == reflect.Struct:
			eachJSONField(baseType(f.Type), visit)
		case f.IsExported() && name != "" && name != "-":
			visit(t, name, f)
		}
	}
}

// baseType is t with its pointers removed.
func baseType(t reflect.Type) reflect.Type {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t
}
