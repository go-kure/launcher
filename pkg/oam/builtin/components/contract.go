package components

import (
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin"
)

// This file holds the contract metadata of every built-in component handler and
// lowering rule (oam.ContractDescriber), and the types each rule lowers into
// (oam.LoweringTargetDeclarer). The scheme is builtin.ContractVersion's: the
// family is the type name. No component requires a ClusterProfile capability.

// The API groups a built-in kind's output needs the platform to serve, as
// oam.PlatformNeed.Capability names them. The six a built-in trait also emits are
// exported, so the trait contracts (package traits) name the same constant and
// keep no second copy of the string (go-kure/launcher#2036).
const (
	cnpgGroup            = "postgresql.cnpg.io"
	barmanGroup          = "barmancloud.cnpg.io"
	CertManagerGroup     = "cert-manager.io"
	CiliumGroup          = "cilium.io"
	ExternalSecretsGroup = "external-secrets.io"
	garageGroup          = "garage.rajsingh.info"
	GatewayAPIGroup      = "gateway.networking.k8s.io"
	mariadbGroup         = "k8s.mariadb.com"
	metallbGroup         = "metallb.io"
	monitoringGroup      = "monitoring.coreos.com"
	VictoriaMetricsGroup = "operator.victoriametrics.com"
	VolsyncGroup         = "volsync.backube"
)

// kindsByNeededGroup is the one list of the platform needs of the built-in
// component kinds (go-kure/launcher#2035): the API group each kind's custom
// resource belongs to, so a kind that emits a custom resource declares the group
// it needs the platform to serve, whether or not any platform provides it. A kind
// not listed declares none, for one of two reasons:
//   - It emits an object of a base group. A launcher package is delivered through
//     Flux, so Flux is part of the base it assumes, like core Kubernetes: the
//     source, helm, kustomize, notification and image toolkit groups,
//     source.extensions.fluxcd.io (artifactgenerator) and fluxcd.controlplane.io
//     (resourcesetinputprovider) are not declared.
//   - The object it emits depends on its input (helmtemplate, manifests, crd and
//     passthrough emit what their author or chart gives them), so no group can be
//     declared for it.
//
// pkg/cmd/kurel's platform needs tests render every kind and require this list to
// match what it emits, in both directions. A lowering rule declares the groups of
// the kinds it lowers into (the postgresql rule below, a derived-defaults rule
// from its kind).
var kindsByNeededGroup = map[string][]string{
	cnpgGroup: {
		"cnpg-backup", "cnpg-cluster", "cnpg-clusterimagecatalog", "cnpg-database",
		"cnpg-databaserole", "cnpg-imagecatalog", "cnpg-pooler", "cnpg-publication",
		"cnpg-scheduledbackup", "cnpg-subscription",
	},
	barmanGroup:      {"cnpg-objectstore"},
	CertManagerGroup: {"certificate", "clusterissuer", "issuer"},
	CiliumGroup: {
		"cilium-bgpadvertisement", "cilium-bgpclusterconfig", "cilium-bgpnodeconfigoverride",
		"cilium-bgppeerconfig", "cilium-cidrgroup", "cilium-clusterwidenetworkpolicy",
		"cilium-egressgatewaypolicy", "cilium-loadbalancerippool", "cilium-localredirectpolicy",
		"cilium-networkpolicy", "cilium-nodeconfig",
	},
	ExternalSecretsGroup: {"clusterexternalsecret", "clustersecretstore", "externalsecret", "secretstore"},
	garageGroup:          {"garage-bucket", "garage-key"},
	GatewayAPIGroup: {
		"backendtlspolicy", "gateway", "gatewayclass", "grpcroute", "httproute",
		"listenerset", "referencegrant", "tcproute", "tlsroute", "udproute",
	},
	mariadbGroup: {"mariadb", "mariadb-backup", "mariadb-physicalbackup", "mariadb-restore", "mariadb-sqljob"},
	metallbGroup: {
		"metallb-bfdprofile", "metallb-bgpadvertisement", "metallb-bgppeer",
		"metallb-community", "metallb-ipaddresspool", "metallb-l2advertisement",
	},
	monitoringGroup: {
		"alertmanager", "podmonitor", "prometheus", "prometheus-probe", "prometheusrule",
		"servicemonitor", "thanosruler",
	},
	VictoriaMetricsGroup: {
		"vl-agent", "vl-cluster", "vl-distributed", "vl-single",
		"vm-agent", "vm-alert", "vm-alertmanager", "vm-alertmanager-config", "vm-anomaly",
		"vm-auth", "vm-cluster", "vm-distributed", "vm-estimator", "vm-single",
		"vt-agent", "vt-cluster", "vt-single",
	},
	VolsyncGroup: {"replicationdestination", "replicationsource"},
}

// platformNeedsByKind is kindsByNeededGroup turned to the group of each kind,
// keyed by type.
var platformNeedsByKind = func() map[string]string {
	byKind := map[string]string{}
	for group, kinds := range kindsByNeededGroup {
		for _, kind := range kinds {
			byKind[kind] = group
		}
	}
	return byKind
}()

// contract is the metadata of the built-in component type typ, a handler: a
// base type (oam.LevelBase), which its handler builds directly, composing
// no other component type.
func contract(typ string) oam.ContractMetadata {
	meta := oam.ContractMetadata{Family: typ, Version: builtin.ContractVersion, Level: oam.LevelBase}
	if group, ok := platformNeedsByKind[typ]; ok {
		meta.PlatformNeeds = []oam.PlatformNeed{{Capability: group}}
	}
	return meta
}

// composite marks the metadata of a built-in component type that is a lowering
// rule as a composite type, one that adds an opinion on a kind or builds
// several objects from one component (oam.LevelComposite).
func composite(meta oam.ContractMetadata) oam.ContractMetadata {
	meta.Level = oam.LevelComposite
	return meta
}

// ContractMetadata implements oam.ContractDescriber.
func (h *RoleDeploymentHandler) ContractMetadata() oam.ContractMetadata {
	return contract(roleDeploymentMember)
}

// ContractMetadata implements oam.ContractDescriber.
func (h *CronjobHandler) ContractMetadata() oam.ContractMetadata { return contract("cronjob") }

// ContractMetadata implements oam.ContractDescriber.
func (h *JobHandler) ContractMetadata() oam.ContractMetadata { return contract("job") }

// ContractMetadata implements oam.ContractDescriber.
func (h *DaemonsetHandler) ContractMetadata() oam.ContractMetadata { return contract("daemonset") }

// ContractMetadata implements oam.ContractDescriber.
func (h *StatefulsetHandler) ContractMetadata() oam.ContractMetadata { return contract("statefulset") }

// ContractMetadata implements oam.ContractDescriber.
func (h *ServiceHandler) ContractMetadata() oam.ContractMetadata { return contract("service") }

// ContractMetadata implements oam.ContractDescriber.
func (h *CnpgClusterHandler) ContractMetadata() oam.ContractMetadata {
	return contract("cnpg-cluster")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *CnpgPoolerHandler) ContractMetadata() oam.ContractMetadata { return contract("cnpg-pooler") }

// ContractMetadata implements oam.ContractDescriber.
func (h *CnpgDatabaseHandler) ContractMetadata() oam.ContractMetadata {
	return contract("cnpg-database")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *CnpgObjectStoreHandler) ContractMetadata() oam.ContractMetadata {
	return contract("cnpg-objectstore")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *HelmReleaseHandler) ContractMetadata() oam.ContractMetadata { return contract("helmrelease") }

// ContractMetadata implements oam.ContractDescriber.
func (h *HelmTemplateHandler) ContractMetadata() oam.ContractMetadata {
	return contract(helmTemplateType)
}

// ContractMetadata implements oam.ContractDescriber.
func (h *PassthroughHandler) ContractMetadata() oam.ContractMetadata { return contract("passthrough") }

// ContractMetadata implements oam.ContractDescriber.
func (h *CRDHandler) ContractMetadata() oam.ContractMetadata { return contract("crd") }

// ContractMetadata implements oam.ContractDescriber.
func (h *ManifestsHandler) ContractMetadata() oam.ContractMetadata { return contract("manifests") }

// ContractMetadata implements oam.ContractDescriber.
func (h *FluxcdKustomizationHandler) ContractMetadata() oam.ContractMetadata {
	return contract(fluxcdKustomizationType)
}

// ContractMetadata implements oam.ContractDescriber.
func (h *HelmRepositoryHandler) ContractMetadata() oam.ContractMetadata {
	return contract("helmrepository")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *OCIRepositoryHandler) ContractMetadata() oam.ContractMetadata {
	return contract("ocirepository")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *GitRepositoryHandler) ContractMetadata() oam.ContractMetadata {
	return contract("gitrepository")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *BucketHandler) ContractMetadata() oam.ContractMetadata { return contract("bucket") }

// ContractMetadata implements oam.ContractDescriber.
func (h *HelmChartHandler) ContractMetadata() oam.ContractMetadata { return contract("helmchart") }

// ContractMetadata implements oam.ContractDescriber.
func (h *ServiceAccountHandler) ContractMetadata() oam.ContractMetadata {
	return contract("serviceaccount")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *PersistentVolumeClaimHandler) ContractMetadata() oam.ContractMetadata {
	return contract("persistentvolumeclaim")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *ConfigMapHandler) ContractMetadata() oam.ContractMetadata { return contract("configmap") }

// ContractMetadata implements oam.ContractDescriber.
func (h *NamespaceHandler) ContractMetadata() oam.ContractMetadata { return contract("namespace") }

// ContractMetadata implements oam.ContractDescriber.
func (h *LimitRangeHandler) ContractMetadata() oam.ContractMetadata { return contract("limitrange") }

// ContractMetadata implements oam.ContractDescriber.
func (h *ResourceQuotaHandler) ContractMetadata() oam.ContractMetadata {
	return contract("resourcequota")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *PersistentVolumeHandler) ContractMetadata() oam.ContractMetadata {
	return contract("persistentvolume")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *PodHandler) ContractMetadata() oam.ContractMetadata { return contract("pod") }

// ContractMetadata implements oam.ContractDescriber.
func (h *DeploymentHandler) ContractMetadata() oam.ContractMetadata { return contract("deployment") }

// ContractMetadata implements oam.ContractDescriber.
func (h *ReplicaSetHandler) ContractMetadata() oam.ContractMetadata { return contract("replicaset") }

// ContractMetadata implements oam.ContractDescriber.
func (h *ReplicationControllerHandler) ContractMetadata() oam.ContractMetadata {
	return contract("replicationcontroller")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *PodTemplateHandler) ContractMetadata() oam.ContractMetadata { return contract("podtemplate") }

// ContractMetadata implements oam.ContractDescriber.
func (h *StorageClassHandler) ContractMetadata() oam.ContractMetadata {
	return contract("storageclass")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *VolumeAttributesClassHandler) ContractMetadata() oam.ContractMetadata {
	return contract("volumeattributesclass")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *PriorityClassHandler) ContractMetadata() oam.ContractMetadata {
	return contract("priorityclass")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *RuntimeClassHandler) ContractMetadata() oam.ContractMetadata {
	return contract("runtimeclass")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *IngressClassHandler) ContractMetadata() oam.ContractMetadata {
	return contract("ingressclass")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *CSIDriverHandler) ContractMetadata() oam.ContractMetadata { return contract("csidriver") }

// ContractMetadata implements oam.ContractDescriber.
func (h *IngressHandler) ContractMetadata() oam.ContractMetadata { return contract("ingress") }

// ContractMetadata implements oam.ContractDescriber.
func (h *HTTPRouteHandler) ContractMetadata() oam.ContractMetadata { return contract("httproute") }

// ContractMetadata implements oam.ContractDescriber.
func (h *GRPCRouteHandler) ContractMetadata() oam.ContractMetadata { return contract("grpcroute") }

// ContractMetadata implements oam.ContractDescriber.
func (h *NetworkPolicyHandler) ContractMetadata() oam.ContractMetadata {
	return contract("networkpolicy")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *CiliumNetworkPolicyHandler) ContractMetadata() oam.ContractMetadata {
	return contract("cilium-networkpolicy")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *HorizontalPodAutoscalerHandler) ContractMetadata() oam.ContractMetadata {
	return contract("horizontalpodautoscaler")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *PodDisruptionBudgetHandler) ContractMetadata() oam.ContractMetadata {
	return contract("poddisruptionbudget")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *ServiceCIDRHandler) ContractMetadata() oam.ContractMetadata {
	return contract("servicecidr")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *SecretHandler) ContractMetadata() oam.ContractMetadata { return contract(secretType) }

// ContractMetadata implements oam.ContractDescriber.
func (h *ServiceMonitorHandler) ContractMetadata() oam.ContractMetadata {
	return contract("servicemonitor")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *PodMonitorHandler) ContractMetadata() oam.ContractMetadata { return contract("podmonitor") }

// ContractMetadata implements oam.ContractDescriber.
func (h *PrometheusProbeHandler) ContractMetadata() oam.ContractMetadata {
	return contract("prometheus-probe")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *PrometheusRuleHandler) ContractMetadata() oam.ContractMetadata {
	return contract("prometheusrule")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *IssuerHandler) ContractMetadata() oam.ContractMetadata {
	return contract("issuer")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *ClusterIssuerHandler) ContractMetadata() oam.ContractMetadata {
	return contract("clusterissuer")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *CertificateHandler) ContractMetadata() oam.ContractMetadata {
	return contract("certificate")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *ReplicationSourceHandler) ContractMetadata() oam.ContractMetadata {
	return contract("replicationsource")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *ReplicationDestinationHandler) ContractMetadata() oam.ContractMetadata {
	return contract("replicationdestination")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *CiliumBGPAdvertisementHandler) ContractMetadata() oam.ContractMetadata {
	return contract("cilium-bgpadvertisement")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *CiliumBGPClusterConfigHandler) ContractMetadata() oam.ContractMetadata {
	return contract("cilium-bgpclusterconfig")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *CiliumBGPNodeConfigOverrideHandler) ContractMetadata() oam.ContractMetadata {
	return contract("cilium-bgpnodeconfigoverride")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *CiliumBGPPeerConfigHandler) ContractMetadata() oam.ContractMetadata {
	return contract("cilium-bgppeerconfig")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *CiliumCIDRGroupHandler) ContractMetadata() oam.ContractMetadata {
	return contract("cilium-cidrgroup")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *CiliumLoadBalancerIPPoolHandler) ContractMetadata() oam.ContractMetadata {
	return contract("cilium-loadbalancerippool")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *CiliumEgressGatewayPolicyHandler) ContractMetadata() oam.ContractMetadata {
	return contract("cilium-egressgatewaypolicy")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *CiliumLocalRedirectPolicyHandler) ContractMetadata() oam.ContractMetadata {
	return contract("cilium-localredirectpolicy")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *CiliumNodeConfigHandler) ContractMetadata() oam.ContractMetadata {
	return contract("cilium-nodeconfig")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *CiliumClusterwideNetworkPolicyHandler) ContractMetadata() oam.ContractMetadata {
	return contract("cilium-clusterwidenetworkpolicy")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *GatewayClassHandler) ContractMetadata() oam.ContractMetadata {
	return contract("gatewayclass")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *GatewayHandler) ContractMetadata() oam.ContractMetadata {
	return contract("gateway")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *ListenerSetHandler) ContractMetadata() oam.ContractMetadata {
	return contract("listenerset")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *ReferenceGrantHandler) ContractMetadata() oam.ContractMetadata {
	return contract("referencegrant")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *BackendTLSPolicyHandler) ContractMetadata() oam.ContractMetadata {
	return contract("backendtlspolicy")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *EndpointSliceHandler) ContractMetadata() oam.ContractMetadata {
	return contract("endpointslice")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *RoleHandler) ContractMetadata() oam.ContractMetadata { return contract("role") }

// ContractMetadata implements oam.ContractDescriber.
func (h *RoleBindingHandler) ContractMetadata() oam.ContractMetadata {
	return contract("rolebinding")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *ClusterRoleHandler) ContractMetadata() oam.ContractMetadata {
	return contract("clusterrole")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *ClusterRoleBindingHandler) ContractMetadata() oam.ContractMetadata {
	return contract("clusterrolebinding")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *SecretStoreHandler) ContractMetadata() oam.ContractMetadata {
	return contract("secretstore")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *ClusterSecretStoreHandler) ContractMetadata() oam.ContractMetadata {
	return contract("clustersecretstore")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *ExternalSecretHandler) ContractMetadata() oam.ContractMetadata {
	return contract("externalsecret")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *ClusterExternalSecretHandler) ContractMetadata() oam.ContractMetadata {
	return contract("clusterexternalsecret")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *TCPRouteHandler) ContractMetadata() oam.ContractMetadata {
	return contract("tcproute")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *UDPRouteHandler) ContractMetadata() oam.ContractMetadata {
	return contract("udproute")
}

// ContractMetadata implements oam.ContractDescriber.
func (h *TLSRouteHandler) ContractMetadata() oam.ContractMetadata {
	return contract("tlsroute")
}

// ContractMetadata implements oam.ContractDescriber.
func (WebserviceRule) ContractMetadata() oam.ContractMetadata {
	return composite(contract("webservice"))
}

// LoweringTargets implements oam.LoweringTargetDeclarer: the members under the
// component's name (a "role-deployment", a "service" and the component's own
// "serviceaccount"), the spread the rule adds to the "role-deployment" when the
// author set none, and the "pvc" trait of each claim a volume generates.
func (WebserviceRule) LoweringTargets() oam.LoweringTargets {
	return oam.LoweringTargets{
		ComponentTypes: []string{roleDeploymentMember, "service", "serviceaccount"},
		TraitTypes:     []string{"topology-spread", "pvc"},
	}
}

// ContractMetadata implements oam.ContractDescriber.
func (WorkerRule) ContractMetadata() oam.ContractMetadata { return composite(contract("worker")) }

// LoweringTargets implements oam.LoweringTargetDeclarer: the members under the
// component's name (a "role-deployment" and the component's own "serviceaccount"),
// the spread the rule adds to the "role-deployment" when the author set none, and
// the "pvc" trait of each claim a volume generates.
func (WorkerRule) LoweringTargets() oam.LoweringTargets {
	return oam.LoweringTargets{
		ComponentTypes: []string{roleDeploymentMember, "serviceaccount"},
		TraitTypes:     []string{"topology-spread", "pvc"},
	}
}

// ContractMetadata implements oam.ContractDescriber.
func (HelmRule) ContractMetadata() oam.ContractMetadata { return composite(contract(helmType)) }

// LoweringTargets implements oam.LoweringTargetDeclarer: the release
// ("helmrelease") or the rendered chart ("helmtemplate"), the Flux source the
// rule generates for an inline chart location, the "configmap" trait that
// carries a release's values and the "secret" trait that carries its
// secretValues.
func (HelmRule) LoweringTargets() oam.LoweringTargets {
	return oam.LoweringTargets{
		ComponentTypes: []string{
			"helmrelease", helmTemplateType,
			"helmrepository", "ocirepository", "gitrepository", "bucket",
		},
		TraitTypes: []string{"configmap", "secret"},
	}
}

// ContractMetadata implements oam.ContractDescriber.
func (OCIRule) ContractMetadata() oam.ContractMetadata { return composite(contract(ociType)) }

// LoweringTargets implements oam.LoweringTargetDeclarer: the source of the
// artifact ("ocirepository") and the Kustomization that reconciles it.
func (OCIRule) LoweringTargets() oam.LoweringTargets {
	return oam.LoweringTargets{
		ComponentTypes: []string{"ocirepository", fluxcdKustomizationType},
	}
}

// ContractMetadata implements oam.ContractDescriber. Its Prerequisites are those
// of backup and recovery, as docs/postgresql-backup-recovery.md lists them
// (go-kure/launcher#1027). cert-manager is left out: the plugin's install
// recommends it for its own TLS, and those certificates can be supplied by
// other means, so nothing launcher writes depends on it.
func (PostgresqlRule) ContractMetadata() oam.ContractMetadata {
	meta := composite(contract("postgresql"))
	meta.Prerequisites = postgresqlPrerequisites()
	meta.PlatformNeeds = []oam.PlatformNeed{
		{Capability: cnpgGroup},
		{Capability: barmanGroup, When: postgresqlBackupWhen},
	}
	meta.Readiness = postgresqlReadiness()
	return meta
}

// postgresqlReadiness is how a reader judges each kind postgresql lowers into,
// in the order LoweringTargets lists them (go-kure/launcher#1144). Each signal is
// read from the status type of the module version go.mod pins, and nothing
// checks it against a live resource. Each NamePattern gives the default name and
// the authored property that replaces it; a consumer's naming hook can answer
// another name for any of them:
//   - Cluster: the "Ready" condition, ClusterStatus.Conditions and
//     ConditionClusterReady in cloudnative-pg api/v1 cluster_types.go. A reader
//     that applies only the Ready rule judges it.
//   - ObjectStore: ObjectStoreStatus in plugin-barman-cloud api/v1
//     objectstore_types.go holds only ServerRecoveryWindow, a backup history, so
//     the kind has no readiness signal.
//   - Pooler: PoolerStatus.Phase, which is "active" when the pooler serves
//     traffic (PoolerPhaseActive; "paused" is up but holding connections). It has
//     no conditions.
//   - Database: DatabaseStatus.Applied, true when the database was reconciled
//     (api/v1 database_types.go). It has no conditions.
//   - ScheduledBackup: ScheduledBackupStatus holds schedule times and an error,
//     with no readiness signal (api/v1 scheduledbackup_types.go).
func postgresqlReadiness() []oam.ContractReadiness {
	return []oam.ContractReadiness{
		{Group: "postgresql.cnpg.io", Kind: "Cluster", NamePattern: "the component name, or clusterObjectName", Condition: "Ready", Generic: oam.GenericJudges},
		{Group: "barmancloud.cnpg.io", Kind: "ObjectStore", NamePattern: "the component name, or backup.objectStoreObjectName; <component>-recovery-source for an inline recovery.source.objectStore", Generic: oam.GenericCannotJudge},
		{Group: "postgresql.cnpg.io", Kind: "Pooler", NamePattern: "<component>-pooler, or poolerName", Field: "status.phase", Value: "active", Generic: oam.GenericCannotJudge},
		{Group: "postgresql.cnpg.io", Kind: "Database", NamePattern: "<component>-<database>, or databases[].objectName", Field: "status.applied", Value: "true", Generic: oam.GenericCannotJudge},
		{Group: "postgresql.cnpg.io", Kind: "ScheduledBackup", NamePattern: "<component>-<schedule>", Generic: oam.GenericCannotJudge},
	}
}

// postgresqlBackupWhen is the When of every prerequisite of postgresql's
// backup and recovery.
const postgresqlBackupWhen = "backup or recovery set" //nolint:gosec // G101: a condition for a reader, not a credential

// postgresqlPrerequisites is what postgresql needs in the cluster: for backup
// and recovery the CloudNativePG operator at the Barman Cloud plugin's minimum,
// the plugin, its ObjectStore CRD, and the objects the output names and never
// creates (the bucket and the object store's Secrets; the ObjectStore and the
// owner's Secret a recovery may name); and the Secret a credentialsSecret names.
func postgresqlPrerequisites() []oam.ContractPrerequisite {
	return []oam.ContractPrerequisite{
		{Name: "CloudNativePG operator", Version: "1.26 or later; the objects follow the 1.30.1 API", When: postgresqlBackupWhen},
		{Name: "Barman Cloud plugin barman-cloud.cloudnative-pg.io", Version: "v0.15.x", When: postgresqlBackupWhen},
		{Name: "CustomResourceDefinition objectstores.barmancloud.cnpg.io", Version: "v1", When: postgresqlBackupWhen},
		{Name: "the bucket, and the Secrets s3Credentials and endpointCA name", When: postgresqlBackupWhen},
		{Name: "the ObjectStore recovery.source.objectStoreName names", When: "recovery.source.objectStoreName set"},
		{Name: "the Secret recovery.secret.name names, with the owner's credentials", When: "recovery.secret.name set"},
		{Name: "the Secret credentialsSecret names, with the keys username (the owner: app, or bootstrap.initdb.owner) and password", When: "credentialsSecret set"},
	}
}

// LoweringTargets implements oam.LoweringTargetDeclarer: the CloudNativePG kinds,
// and the policies that order and place what the rule split the component into.
func (PostgresqlRule) LoweringTargets() oam.LoweringTargets {
	return oam.LoweringTargets{
		ComponentTypes: []string{"cnpg-cluster", "cnpg-objectstore", "cnpg-pooler", "cnpg-database", "cnpg-scheduledbackup"},
		PolicyTypes:    []string{"dependency", "placement"},
	}
}
