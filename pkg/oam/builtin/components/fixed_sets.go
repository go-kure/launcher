package components

import (
	"maps"
	"reflect"
	"slices"

	certv1 "github.com/cert-manager/cert-manager/pkg/apis/certmanager/v1"
	ciliumv2 "github.com/cilium/cilium/pkg/k8s/apis/cilium.io/v2"
	ciliumapi "github.com/cilium/cilium/pkg/policy/api"
	cnpgv1 "github.com/cloudnative-pg/cloudnative-pg/api/v1"
	fluxoperatorv1 "github.com/controlplaneio-fluxcd/flux-operator/api/v1"
	esv1 "github.com/external-secrets/external-secrets/apis/externalsecrets/v1"
	helmv2 "github.com/fluxcd/helm-controller/api/v2"
	imagev1 "github.com/fluxcd/image-reflector-controller/api/v1"
	kustv1 "github.com/fluxcd/kustomize-controller/api/v1"
	notificationv1 "github.com/fluxcd/notification-controller/api/v1"
	sourcev1 "github.com/fluxcd/source-controller/api/v1"
	vmv1alpha1 "github.com/go-kure/kure/pkg/kubernetes/victoriametrics/api/v1alpha1"
	mdbv1 "github.com/mariadb-operator/mariadb-operator/v26/api/v1alpha1"
	monitoringv1 "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1"
	metallbv1beta2 "go.universe.tf/metallb/api/v1beta2"
	admissionregistrationv1 "k8s.io/api/admissionregistration/v1"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	networkingv1 "k8s.io/api/networking/v1"
	policyv1 "k8s.io/api/policy/v1"
	storagev1 "k8s.io/api/storage/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/go-kure/launcher/pkg/oam"
)

// This file holds the fixed value sets the kind components publish as `enum`
// (go-kure/launcher#1945): each is what the API server's validation accepts for
// the field, from the constants of the linked API package where it has them.
// TestKindEnums_DeclareEveryFixedSet holds every published set to its source.

// withEnum is prop with set as its enum, on the items where prop is an array.
func withEnum[T ~string](prop oam.PropertySchema, set ...T) oam.PropertySchema {
	if prop.Type == oam.PropertyTypeArray && prop.Items != nil {
		items := withEnum(*prop.Items, set...)
		prop.Items = &items
		return prop
	}
	prop.Enum = enumValues(set)
	return prop
}

// withTypeEnum declares the `type` field of an open object, whose other fields
// stay open.
func withTypeEnum[T ~string](prop oam.PropertySchema, set ...T) oam.PropertySchema {
	properties := map[string]oam.PropertySchema{}
	maps.Copy(properties, prop.Properties)
	properties["type"] = withEnum(oam.PropertySchema{Type: oam.PropertyTypeString, Description: "The type, one of the listed values."}, set...)
	prop.Properties = properties
	return prop
}

// orEmpty is set and "", for a property whose handler accepts "".
func orEmpty[T ~string](set []T) []T {
	return append(slices.Clone(set), "")
}

// Kubernetes.
var (
	accessModeSet = []corev1.PersistentVolumeAccessMode{
		corev1.ReadWriteOnce, corev1.ReadOnlyMany, corev1.ReadWriteMany, corev1.ReadWriteOncePod,
	}
	addressTypes       = []discoveryv1.AddressType{discoveryv1.AddressTypeIPv4, discoveryv1.AddressTypeIPv6, discoveryv1.AddressTypeFQDN}
	completionModes    = []batchv1.CompletionMode{batchv1.NonIndexedCompletion, batchv1.IndexedCompletion}
	concurrencyModes   = []batchv1.ConcurrencyPolicy{batchv1.AllowConcurrent, batchv1.ForbidConcurrent, batchv1.ReplaceConcurrent}
	daemonSetUpdates   = []appsv1.DaemonSetUpdateStrategyType{appsv1.RollingUpdateDaemonSetStrategyType, appsv1.OnDeleteDaemonSetStrategyType}
	deploymentUpdates  = []appsv1.DeploymentStrategyType{appsv1.RecreateDeploymentStrategyType, appsv1.RollingUpdateDeploymentStrategyType}
	dnsPolicies        = []corev1.DNSPolicy{corev1.DNSClusterFirstWithHostNet, corev1.DNSClusterFirst, corev1.DNSDefault, corev1.DNSNone}
	failurePolicies    = []admissionregistrationv1.FailurePolicyType{admissionregistrationv1.Ignore, admissionregistrationv1.Fail}
	fsGroupPolicies    = []storagev1.FSGroupPolicy{storagev1.ReadWriteOnceWithFSTypeFSGroupPolicy, storagev1.FileFSGroupPolicy, storagev1.NoneFSGroupPolicy}
	hostPathTypes      = []corev1.HostPathType{corev1.HostPathDirectoryOrCreate, corev1.HostPathDirectory, corev1.HostPathFileOrCreate, corev1.HostPathFile, corev1.HostPathSocket, corev1.HostPathCharDev, corev1.HostPathBlockDev}
	podManagementModes = []appsv1.PodManagementPolicyType{appsv1.OrderedReadyPodManagement, appsv1.ParallelPodManagement}
	podReplacements    = []batchv1.PodReplacementPolicy{batchv1.TerminatingOrFailed, batchv1.Failed}
	policyTypes        = []networkingv1.PolicyType{networkingv1.PolicyTypeIngress, networkingv1.PolicyTypeEgress}
	preemptionPolicies = []corev1.PreemptionPolicy{corev1.PreemptLowerPriority, corev1.PreemptNever}
	quotaScopes        = []corev1.ResourceQuotaScope{
		corev1.ResourceQuotaScopeTerminating, corev1.ResourceQuotaScopeNotTerminating, corev1.ResourceQuotaScopeBestEffort,
		corev1.ResourceQuotaScopeNotBestEffort, corev1.ResourceQuotaScopePriorityClass,
		corev1.ResourceQuotaScopeCrossNamespacePodAffinity, corev1.ResourceQuotaScopeVolumeAttributesClass,
	}
	reclaimPolicies = []corev1.PersistentVolumeReclaimPolicy{
		corev1.PersistentVolumeReclaimRetain, corev1.PersistentVolumeReclaimRecycle, corev1.PersistentVolumeReclaimDelete,
	}
	// A StorageClass takes no Recycle.
	storageClassReclaimPolicies = []corev1.PersistentVolumeReclaimPolicy{corev1.PersistentVolumeReclaimRetain, corev1.PersistentVolumeReclaimDelete}
	reinvocationPolicies        = []admissionregistrationv1.ReinvocationPolicyType{admissionregistrationv1.NeverReinvocationPolicy, admissionregistrationv1.IfNeededReinvocationPolicy}
	restartPolicies             = []corev1.RestartPolicy{corev1.RestartPolicyAlways, corev1.RestartPolicyOnFailure, corev1.RestartPolicyNever}
	seccompProfileTypes         = []corev1.SeccompProfileType{corev1.SeccompProfileTypeRuntimeDefault, corev1.SeccompProfileTypeUnconfined, corev1.SeccompProfileTypeLocalhost}
	// Recreate needs the cluster's StatefulSetRecreateStrategy feature gate.
	statefulSetUpdates = []appsv1.StatefulSetUpdateStrategyType{
		appsv1.RollingUpdateStatefulSetStrategyType, appsv1.OnDeleteStatefulSetStrategyType, appsv1.RecreateStatefulSetStrategyType,
	}
	unhealthyEvictions  = []policyv1.UnhealthyPodEvictionPolicyType{policyv1.IfHealthyBudget, policyv1.AlwaysAllow}
	validationActionSet = []admissionregistrationv1.ValidationAction{admissionregistrationv1.Deny, admissionregistrationv1.Warn, admissionregistrationv1.Audit}
	volumeBindingModes  = []storagev1.VolumeBindingMode{storagev1.VolumeBindingImmediate, storagev1.VolumeBindingWaitForFirstConsumer}
	volumeLifecycles    = []storagev1.VolumeLifecycleMode{storagev1.VolumeLifecyclePersistent, storagev1.VolumeLifecycleEphemeral}
	volumeModeSet       = []corev1.PersistentVolumeMode{corev1.PersistentVolumeFilesystem, corev1.PersistentVolumeBlock}
)

// apiFieldEnums holds the fixed value set of each field below a pod, a pod
// template or a job template (api_schema.go), keyed "<Go type>.<json name>".
// emptyDir.medium has none: HugePages-<size> is a prefix, so its set is open.
var apiFieldEnums = map[string][]any{
	"AppArmorProfile.type": enumValues(orEmpty([]corev1.AppArmorProfileType{
		corev1.AppArmorProfileTypeRuntimeDefault, corev1.AppArmorProfileTypeUnconfined, corev1.AppArmorProfileTypeLocalhost,
	})),
	"AzureDiskVolumeSource.cachingMode": enumValues(orEmpty([]corev1.AzureDataDiskCachingMode{
		corev1.AzureDataDiskCachingNone, corev1.AzureDataDiskCachingReadOnly, corev1.AzureDataDiskCachingReadWrite,
	})),
	"AzureDiskVolumeSource.kind": enumValues(orEmpty([]corev1.AzureDataDiskKind{
		corev1.AzureSharedBlobDisk, corev1.AzureDedicatedBlobDisk, corev1.AzureManagedDisk,
	})),
	"Container.imagePullPolicy": enumValues(pullPolicies),
	"Container.restartPolicy": enumValues(orEmpty([]corev1.ContainerRestartPolicy{
		corev1.ContainerRestartPolicyAlways, corev1.ContainerRestartPolicyNever, corev1.ContainerRestartPolicyOnFailure,
	})),
	"Container.terminationMessagePolicy":  enumValues(terminationMessagePolicies),
	"ContainerPort.protocol":              enumValues([]corev1.Protocol{corev1.ProtocolTCP, corev1.ProtocolUDP, corev1.ProtocolSCTP}),
	"ContainerResizePolicy.resourceName":  enumValues(orEmpty(resizeResources)),
	"ContainerResizePolicy.restartPolicy": enumValues(orEmpty(resizeRestartPolicies)),
	"ContainerRestartRule.action": enumValues(orEmpty([]corev1.ContainerRestartRuleAction{
		corev1.ContainerRestartRuleActionRestart, corev1.ContainerRestartRuleActionRestartAllContainers,
	})),
	"ContainerRestartRuleOnExitCodes.operator": enumValues(orEmpty(restartRuleOperators)),
	"GRPCAction.mode":                          enumValues(orEmpty([]corev1.GRPCProbeMode{corev1.GRPCProbeModePlaintext, corev1.GRPCProbeModeTLS})),
	"HTTPGetAction.protocol":                   enumValues(orEmpty([]corev1.HTTPProtocol{corev1.HTTPProtocolHTTP1, corev1.HTTPProtocolHTTP2})),
	"HTTPGetAction.scheme":                     enumValues([]corev1.URIScheme{corev1.URISchemeHTTP, corev1.URISchemeHTTPS}),
	"HostPathVolumeSource.type":                enumValues(orEmpty(hostPathTypes)),
	"ImageVolumeSource.pullPolicy":             enumValues(pullPolicies),
	"JobSpec.completionMode":                   enumValues(orEmpty(completionModes)),
	"JobSpec.podReplacementPolicy":             enumValues(orEmpty(podReplacements)),
	"LabelSelectorRequirement.operator": enumValues([]metav1.LabelSelectorOperator{
		metav1.LabelSelectorOpIn, metav1.LabelSelectorOpNotIn, metav1.LabelSelectorOpExists, metav1.LabelSelectorOpDoesNotExist,
	}),
	// The signals of the linked API, as corev1.Signal's constants spell them.
	"Lifecycle.stopSignal": enumValues(orEmpty(stopSignals)),
	"NodeSelectorRequirement.operator": enumValues(orEmpty([]corev1.NodeSelectorOperator{
		corev1.NodeSelectorOpIn, corev1.NodeSelectorOpNotIn, corev1.NodeSelectorOpExists,
		corev1.NodeSelectorOpDoesNotExist, corev1.NodeSelectorOpGt, corev1.NodeSelectorOpLt,
	})),
	"PersistentVolumeClaimSpec.accessModes": enumValues(orEmpty(accessModeSet)),
	"PersistentVolumeClaimSpec.volumeMode":  enumValues(orEmpty(volumeModeSet)),
	"PodFailurePolicyOnExitCodesRequirement.operator": enumValues(orEmpty([]batchv1.PodFailurePolicyOnExitCodesOperator{
		batchv1.PodFailurePolicyOnExitCodesOpIn, batchv1.PodFailurePolicyOnExitCodesOpNotIn,
	})),
	"PodFailurePolicyOnPodConditionsPattern.status": enumValues(orEmpty([]corev1.ConditionStatus{
		corev1.ConditionTrue, corev1.ConditionFalse, corev1.ConditionUnknown,
	})),
	"PodFailurePolicyRule.action": enumValues(orEmpty([]batchv1.PodFailurePolicyAction{
		batchv1.PodFailurePolicyActionFailJob, batchv1.PodFailurePolicyActionFailIndex,
		batchv1.PodFailurePolicyActionIgnore, batchv1.PodFailurePolicyActionCount,
	})),
	"PodOS.name": enumValues(orEmpty([]corev1.OSName{corev1.Linux, corev1.Windows})),
	"PodSecurityContext.fsGroupChangePolicy": enumValues(orEmpty([]corev1.PodFSGroupChangePolicy{
		corev1.FSGroupChangeOnRootMismatch, corev1.FSGroupChangeAlways,
	})),
	"PodSecurityContext.seLinuxChangePolicy": enumValues(orEmpty([]corev1.PodSELinuxChangePolicy{
		corev1.SELinuxChangePolicyRecursive, corev1.SELinuxChangePolicyMountOption,
	})),
	"PodSecurityContext.supplementalGroupsPolicy": enumValues(orEmpty([]corev1.SupplementalGroupsPolicy{
		corev1.SupplementalGroupsPolicyMerge, corev1.SupplementalGroupsPolicyStrict,
	})),
	"SeccompProfile.type":       enumValues(orEmpty(seccompProfileTypes)),
	"SecurityContext.procMount": enumValues(orEmpty([]corev1.ProcMountType{corev1.DefaultProcMount, corev1.UnmaskedProcMount})),
	"Toleration.effect": enumValues(orEmpty([]corev1.TaintEffect{
		corev1.TaintEffectNoSchedule, corev1.TaintEffectPreferNoSchedule, corev1.TaintEffectNoExecute,
	})),
	"Toleration.operator": enumValues(orEmpty([]corev1.TolerationOperator{
		corev1.TolerationOpExists, corev1.TolerationOpEqual, corev1.TolerationOpLt, corev1.TolerationOpGt,
	})),
	"TopologySpreadConstraint.nodeAffinityPolicy": enumValues(orEmpty(nodeInclusionPolicies)),
	"TopologySpreadConstraint.nodeTaintsPolicy":   enumValues(orEmpty(nodeInclusionPolicies)),
	"TopologySpreadConstraint.whenUnsatisfiable": enumValues(orEmpty([]corev1.UnsatisfiableConstraintAction{
		corev1.DoNotSchedule, corev1.ScheduleAnyway,
	})),
	"VolumeMount.mountPropagation": enumValues([]corev1.MountPropagationMode{
		corev1.MountPropagationNone, corev1.MountPropagationHostToContainer, corev1.MountPropagationBidirectional,
	}),
	"VolumeMount.recursiveReadOnly": enumValues([]corev1.RecursiveReadOnlyMode{
		corev1.RecursiveReadOnlyDisabled, corev1.RecursiveReadOnlyIfPossible, corev1.RecursiveReadOnlyEnabled,
	}),
}

// stopSignals are the values a container's lifecycle.stopSignal takes.
var stopSignals = []string{
	"SIGABRT", "SIGALRM", "SIGBUS", "SIGCHLD", "SIGCLD", "SIGCONT", "SIGFPE", "SIGHUP", "SIGILL", "SIGINT", "SIGIO",
	"SIGIOT", "SIGKILL", "SIGPIPE", "SIGPOLL", "SIGPROF", "SIGPWR", "SIGQUIT", "SIGSEGV", "SIGSTKFLT", "SIGSTOP",
	"SIGSYS", "SIGTERM", "SIGTRAP", "SIGTSTP", "SIGTTIN", "SIGTTOU", "SIGURG", "SIGUSR1", "SIGUSR2", "SIGVTALRM",
	"SIGWINCH", "SIGXCPU", "SIGXFSZ",
	"SIGRTMIN", "SIGRTMIN+1", "SIGRTMIN+2", "SIGRTMIN+3", "SIGRTMIN+4", "SIGRTMIN+5", "SIGRTMIN+6", "SIGRTMIN+7",
	"SIGRTMIN+8", "SIGRTMIN+9", "SIGRTMIN+10", "SIGRTMIN+11", "SIGRTMIN+12", "SIGRTMIN+13", "SIGRTMIN+14",
	"SIGRTMIN+15",
	"SIGRTMAX-14", "SIGRTMAX-13", "SIGRTMAX-12", "SIGRTMAX-11", "SIGRTMAX-10", "SIGRTMAX-9", "SIGRTMAX-8",
	"SIGRTMAX-7", "SIGRTMAX-6", "SIGRTMAX-5", "SIGRTMAX-4", "SIGRTMAX-3", "SIGRTMAX-2", "SIGRTMAX-1", "SIGRTMAX",
}

// Cert-manager, Cilium, CloudNativePG, External Secrets, Gateway API, MetalLB.
var (
	certificateUsages = []certv1.KeyUsage{
		certv1.UsageSigning, certv1.UsageDigitalSignature, certv1.UsageContentCommitment, certv1.UsageKeyEncipherment,
		certv1.UsageKeyAgreement, certv1.UsageDataEncipherment, certv1.UsageCertSign, certv1.UsageCRLSign,
		certv1.UsageEncipherOnly, certv1.UsageDecipherOnly, certv1.UsageAny, certv1.UsageServerAuth,
		certv1.UsageClientAuth, certv1.UsageCodeSigning, certv1.UsageEmailProtection, certv1.UsageSMIME,
		certv1.UsageIPsecEndSystem, certv1.UsageIPsecTunnel, certv1.UsageIPsecUser, certv1.UsageTimestamping,
		certv1.UsageOCSPSigning, certv1.UsageMicrosoftSGC, certv1.UsageNetscapeSGC,
	}
	certificateSignatureAlgorithms = []certv1.SignatureAlgorithm{
		certv1.SHA256WithRSA, certv1.SHA384WithRSA, certv1.SHA512WithRSA,
		certv1.ECDSAWithSHA256, certv1.ECDSAWithSHA384, certv1.ECDSAWithSHA512, certv1.PureEd25519,
	}
	ciliumAdvertisementTypes = []ciliumv2.BGPAdvertisementType{
		ciliumv2.BGPPodCIDRAdvert, ciliumv2.BGPCiliumPodIPPoolAdvert, ciliumv2.BGPServiceAdvert, ciliumv2.BGPInterfaceAdvert,
	}
	ciliumFirstLastIPs        = []ciliumv2.AllowFirstLastIPType{ciliumv2.AllowFirstLastIPYes, ciliumv2.AllowFirstLastIPNo}
	ciliumRedirectProtocols   = []ciliumapi.L4Proto{ciliumapi.ProtoTCP, ciliumapi.ProtoUDP}
	cnpgBackupMethods         = []cnpgv1.BackupMethod{cnpgv1.BackupMethodVolumeSnapshot, cnpgv1.BackupMethodBarmanObjectStore, cnpgv1.BackupMethodPlugin}
	cnpgBackupOwnerReferences = []string{"none", "self", "cluster"}
	cnpgBackupTargets         = []cnpgv1.BackupTarget{cnpgv1.BackupTargetPrimary, cnpgv1.BackupTargetStandby}
	cnpgDatabaseReclaims      = []cnpgv1.DatabaseReclaimPolicy{cnpgv1.DatabaseReclaimDelete, cnpgv1.DatabaseReclaimRetain}
	cnpgDatabaseRoleReclaims  = []cnpgv1.DatabaseRoleReclaimPolicy{cnpgv1.DatabaseRoleReclaimDelete, cnpgv1.DatabaseRoleReclaimRetain}
	cnpgEnsureOptions         = []cnpgv1.EnsureOption{cnpgv1.EnsurePresent, cnpgv1.EnsureAbsent}
	cnpgLogLevels             = []string{"error", "warning", "info", "debug", "trace"}
	cnpgPoolerTypes           = []cnpgv1.PoolerType{cnpgv1.PoolerTypeRW, cnpgv1.PoolerTypeRO, cnpgv1.PoolerTypeR}
	cnpgPrimaryUpdateMethods  = []cnpgv1.PrimaryUpdateMethod{cnpgv1.PrimaryUpdateMethodSwitchover, cnpgv1.PrimaryUpdateMethodRestart}
	cnpgPrimaryUpdates        = []cnpgv1.PrimaryUpdateStrategy{cnpgv1.PrimaryUpdateStrategySupervised, cnpgv1.PrimaryUpdateStrategyUnsupervised}
	cnpgPublicationReclaims   = []cnpgv1.PublicationReclaimPolicy{cnpgv1.PublicationReclaimDelete, cnpgv1.PublicationReclaimRetain}
	cnpgSubscriptionReclaims  = []cnpgv1.SubscriptionReclaimPolicy{cnpgv1.SubscriptionReclaimDelete, cnpgv1.SubscriptionReclaimRetain}
	secretRefreshPolicies     = []esv1.ExternalSecretRefreshPolicy{esv1.RefreshPolicyCreatedOnce, esv1.RefreshPolicyPeriodic, esv1.RefreshPolicyOnChange}
	gatewayDefaultScopes      = []gatewayv1.GatewayDefaultScope{gatewayv1.GatewayDefaultScopeAll, gatewayv1.GatewayDefaultScopeNone}
	metallbDynamicASNModes    = []metallbv1beta2.DynamicASNMode{metallbv1beta2.InternalASNMode, metallbv1beta2.ExternalASNMode}
)

// Flux and the Flux Operator.
var (
	artifactSourceKinds = []string{
		sourcev1.BucketKind, sourcev1.GitRepositoryKind, sourcev1.OCIRepositoryKind, sourcev1.HelmChartKind, sourcev1.ExternalArtifactKind,
	}
	gitRepositoryKinds = []string{sourcev1.GitRepositoryKind}
	chartSourceKinds   = []string{sourcev1.HelmRepositoryKind, sourcev1.GitRepositoryKind, sourcev1.BucketKind}
	fluxObjectKinds    = []string{
		fluxoperatorv1.FluxBucketKind, fluxoperatorv1.FluxGitRepositoryKind, fluxoperatorv1.FluxKustomizationKind,
		fluxoperatorv1.FluxHelmReleaseKind, fluxoperatorv1.FluxHelmChartKind, fluxoperatorv1.FluxHelmRepositoryKind,
		fluxoperatorv1.FluxImageRepositoryKind, fluxoperatorv1.FluxImagePolicyKind, fluxoperatorv1.FluxImageUpdateAutomationKind,
		fluxoperatorv1.FluxOCIRepositoryKind, fluxoperatorv1.FluxArtifactGeneratorKind, fluxoperatorv1.FluxExternalArtifactKind,
	}
	kustomizationSourceKinds = []string{
		sourcev1.OCIRepositoryKind, sourcev1.GitRepositoryKind, sourcev1.BucketKind, sourcev1.ExternalArtifactKind,
	}
	bucketProviders = []string{
		sourcev1.BucketProviderGeneric, sourcev1.BucketProviderAmazon, sourcev1.BucketProviderGoogle, sourcev1.BucketProviderAzure,
	}
	gitProviders = []string{sourcev1.GitProviderGeneric, sourcev1.GitProviderAWS, sourcev1.GitProviderAzure, sourcev1.GitProviderGitHub}
	ociProviders = []string{
		sourcev1.GenericOCIProvider, sourcev1.AmazonOCIProvider, sourcev1.AzureOCIProvider, sourcev1.GoogleOCIProvider,
	}
	helmRepositoryTypes  = []string{sourcev1.HelmRepositoryTypeDefault, sourcev1.HelmRepositoryTypeOCI}
	reconcileStrategies  = []string{sourcev1.ReconcileStrategyChartVersion, sourcev1.ReconcileStrategyRevision}
	postRenderStrategies = []helmv2.PostRenderStrategy{
		helmv2.PostRenderStrategyNoHooks, helmv2.PostRenderStrategyCombined, helmv2.PostRenderStrategySeparate,
	}
	reflectionPolicies = []imagev1.ReflectionPolicy{imagev1.ReflectAlways, imagev1.ReflectIfNotPresent, imagev1.ReflectNever}
	buildMetadataSet   = []kustv1.BuildMetadataOption{kustv1.BuildMetadataOriginAnnotations, kustv1.BuildMetadataTransformerAnnotations}
	deletionPolicies   = []string{
		kustv1.DeletionPolicyMirrorPrune, kustv1.DeletionPolicyDelete, kustv1.DeletionPolicyWaitForTermination, kustv1.DeletionPolicyOrphan,
	}
	eventSeverities    = []string{"info", "error"}
	fluxAlertProviders = []string{
		notificationv1.SlackProvider, notificationv1.DiscordProvider, notificationv1.MSTeamsProvider, notificationv1.RocketProvider,
		notificationv1.GenericProvider, notificationv1.GenericHMACProvider, notificationv1.GitHubProvider,
		notificationv1.GitHubPullRequestCommentProvider, notificationv1.GitLabProvider, notificationv1.GitLabMergeRequestCommentProvider,
		notificationv1.GiteaProvider, notificationv1.GiteaPullRequestCommentProvider, notificationv1.BitbucketServerProvider,
		notificationv1.BitbucketProvider, notificationv1.AzureDevOpsProvider, notificationv1.GoogleChatProvider,
		notificationv1.GooglePubSubProvider, notificationv1.WebexProvider, notificationv1.SentryProvider,
		notificationv1.AzureEventHubProvider, notificationv1.TelegramProvider, notificationv1.LarkProvider, notificationv1.Matrix,
		notificationv1.OpsgenieProvider, notificationv1.AlertManagerProvider, notificationv1.GrafanaProvider,
		notificationv1.GitHubDispatchProvider, notificationv1.PagerDutyProvider, notificationv1.DataDogProvider,
		notificationv1.NATSProvider, notificationv1.ZulipProvider, notificationv1.OTELProvider, notificationv1.ZoomProvider,
		notificationv1.IncidentioProvider, notificationv1.MastodonProvider,
	}
	fluxReceiverTypes = []string{
		notificationv1.GenericReceiver, notificationv1.GenericHMACReceiver, notificationv1.GenericOIDCReceiver,
		notificationv1.GitHubReceiver, notificationv1.GitLabReceiver, notificationv1.BitbucketReceiver,
		// The upstream Flux receiver type, not a reference to a consumer of this module.
		notificationv1.HarborReceiver, notificationv1.DockerHubReceiver, notificationv1.QuayReceiver, notificationv1.GCRReceiver, // allow-term:harbor
		notificationv1.NexusReceiver, notificationv1.ACRReceiver, notificationv1.CDEventsReceiver,
	}
	inputProviderTypes = []string{
		fluxoperatorv1.InputProviderStatic,
		fluxoperatorv1.InputProviderGitHubBranch, fluxoperatorv1.InputProviderGitHubTag, fluxoperatorv1.InputProviderGitHubPullRequest,
		fluxoperatorv1.InputProviderGitLabBranch, fluxoperatorv1.InputProviderGitLabTag, fluxoperatorv1.InputProviderGitLabMergeRequest,
		fluxoperatorv1.InputProviderGitLabEnvironment,
		fluxoperatorv1.InputProviderAzureDevOpsBranch, fluxoperatorv1.InputProviderAzureDevOpsPullRequest, fluxoperatorv1.InputProviderAzureDevOpsTag,
		fluxoperatorv1.InputProviderAWSCodeCommitBranch, fluxoperatorv1.InputProviderAWSCodeCommitTag, fluxoperatorv1.InputProviderAWSCodeCommitPullRequest,
		fluxoperatorv1.InputProviderGiteaBranch, fluxoperatorv1.InputProviderGiteaTag, fluxoperatorv1.InputProviderGiteaPullRequest,
		fluxoperatorv1.InputProviderOCIArtifactTag, fluxoperatorv1.InputProviderACRArtifactTag, fluxoperatorv1.InputProviderECRArtifactTag,
		fluxoperatorv1.InputProviderGARArtifactTag, fluxoperatorv1.InputProviderExternalService, fluxoperatorv1.InputProviderExternalArtifact,
	}
)

// The Prometheus operator.
var (
	monitoringConfigFileSystemModes = []monitoringv1.AlertmanagerConfigFileSystemMode{
		monitoringv1.DenyAllAlertmanagerConfigFileSystemMode,
		monitoringv1.FromAlertmanagerConfigMatcherStrategyAlertmanagerConfigFileSystemMode,
		monitoringv1.AllowAllAlertmanagerConfigFileSystemMode,
	}
	monitoringMatcherStrategies = []monitoringv1.AlertmanagerConfigMatcherStrategyType{
		monitoringv1.OnNamespaceConfigMatcherStrategyType,
		monitoringv1.OnNamespaceExceptForAlertmanagerNamespaceConfigMatcherStrategyType,
		monitoringv1.NoneConfigMatcherStrategyType,
	}
	monitoringDNSPolicies = []monitoringv1.DNSPolicy{
		monitoringv1.DNSClusterFirstWithHostNet, monitoringv1.DNSClusterFirst, monitoringv1.DNSDefault, monitoringv1.DNSNone,
	}
	monitoringEscapingSchemes = []monitoringv1.NameEscapingSchemeOptions{
		monitoringv1.AllowUTF8NameEscapingScheme, monitoringv1.UnderscoresNameEscapingScheme,
		monitoringv1.DotsNameEscapingScheme, monitoringv1.ValuesNameEscapingScheme,
	}
	monitoringLogFormats       = []string{"logfmt", "json"}
	monitoringLogLevels        = []string{"debug", "info", "warn", "error"}
	monitoringPodManagement    = []monitoringv1.PodManagementPolicyType{monitoringv1.OrderedReadyPodManagement, monitoringv1.ParallelPodManagement}
	monitoringReloadStrategies = []monitoringv1.ReloadStrategyType{monitoringv1.HTTPReloadStrategyType, monitoringv1.ProcessSignalReloadStrategyType}
	monitoringRemoteWrites     = []monitoringv1.RemoteWriteMessageVersion{monitoringv1.RemoteWriteMessageVersion1_0, monitoringv1.RemoteWriteMessageVersion2_0}
	monitoringScrapeProtocols  = []monitoringv1.ScrapeProtocol{
		monitoringv1.PrometheusProto, monitoringv1.PrometheusText0_0_4, monitoringv1.PrometheusText1_0_0,
		monitoringv1.OpenMetricsText0_0_1, monitoringv1.OpenMetricsText1_0_0,
	}
	monitoringSelectorMechanisms = []monitoringv1.SelectorMechanism{monitoringv1.SelectorMechanismRelabel, monitoringv1.SelectorMechanismRole}
	monitoringDiscoveryRoles     = []monitoringv1.ServiceDiscoveryRole{monitoringv1.EndpointsRole, monitoringv1.EndpointSliceRole}
	monitoringStatefulSetUpdates = []monitoringv1.StatefulSetUpdateStrategyType{
		monitoringv1.RollingUpdateStatefulSetStrategyType, monitoringv1.OnDeleteStatefulSetStrategyType,
	}
	monitoringValidationSchemes = []monitoringv1.NameValidationSchemeOptions{monitoringv1.UTF8NameValidationScheme, monitoringv1.LegacyNameValidationScheme}
)

// The MariaDB operator.
var (
	mariadbCleanupPolicies = []mdbv1.CleanupPolicy{mdbv1.CleanupPolicySkip, mdbv1.CleanupPolicyDelete}
	mariadbCompressions    = []mdbv1.CompressAlgorithm{mdbv1.CompressNone, mdbv1.CompressBzip2, mdbv1.CompressGzip, mdbv1.CompressZstd}
	mariadbLogLevels       = []string{"debug", "info", "warn", "error", "dpanic", "panic", "fatal"}
	mariadbBackupTargets   = []mdbv1.PhysicalBackupTarget{mdbv1.PhysicalBackupTargetReplica, mdbv1.PhysicalBackupTargetPreferReplica}
	mariadbServiceTypes    = []corev1.ServiceType{corev1.ServiceTypeClusterIP, corev1.ServiceTypeNodePort, corev1.ServiceTypeLoadBalancer}
	mariadbUpdateTypes     = []mdbv1.UpdateType{
		mdbv1.ReplicasFirstPrimaryLastUpdateType, mdbv1.RollingUpdateUpdateType, mdbv1.OnDeleteUpdateType, mdbv1.NeverUpdateType,
	}
)

// The properties of the MariaDB kinds, whose schemas come from a table, by json
// name: the ones that are a fixed set, and the objects whose `type` is one.
var (
	mariadbFixedSets = map[string][]string{
		"cleanupPolicy":   orEmpty(stringsOf(mariadbCleanupPolicies)),
		"compression":     stringsOf(mariadbCompressions),
		"imagePullPolicy": orEmpty(stringsOf(pullPolicies)),
		"logLevel":        mariadbLogLevels,
		"restartPolicy":   stringsOf(restartPolicies),
		"target":          orEmpty(stringsOf(mariadbBackupTargets)),
	}
	mariadbTypeSets = map[string][]string{
		"primaryService":   stringsOf(mariadbServiceTypes),
		"secondaryService": stringsOf(mariadbServiceTypes),
		"service":          stringsOf(mariadbServiceTypes),
		"updateStrategy":   stringsOf(mariadbUpdateTypes),
	}
)

// vmFixedSets are the enums of the VictoriaMetrics kinds, whose schemas come
// from the Go types, by the type of the property. Their handlers accept "".
var vmFixedSets = map[reflect.Type][]any{
	reflect.TypeFor[corev1.DNSPolicy]():                     enumValues(orEmpty(dnsPolicies)),
	reflect.TypeFor[appsv1.DaemonSetUpdateStrategyType]():   enumValues(orEmpty(daemonSetUpdates)),
	reflect.TypeFor[appsv1.DeploymentStrategyType]():        enumValues(orEmpty(deploymentUpdates)),
	reflect.TypeFor[appsv1.StatefulSetUpdateStrategyType](): enumValues(orEmpty(statefulSetUpdates)),
	reflect.TypeFor[vmv1alpha1.VLDistributedBackendType](): enumValues(orEmpty([]vmv1alpha1.VLDistributedBackendType{
		vmv1alpha1.VLDistributedBackendTypeVLCluster, vmv1alpha1.VLDistributedBackendTypeVLSingle,
	})),
	reflect.TypeFor[vmv1alpha1.VMDistributedBackendType](): enumValues(orEmpty([]vmv1alpha1.VMDistributedBackendType{
		vmv1alpha1.VMDistributedBackendTypeVMCluster, vmv1alpha1.VMDistributedBackendTypeVMSingle,
	})),
}

// stringsOf returns a typed string set as strings.
func stringsOf[T ~string](set []T) []string {
	out := make([]string, len(set))
	for i, v := range set {
		out[i] = string(v)
	}
	return out
}
