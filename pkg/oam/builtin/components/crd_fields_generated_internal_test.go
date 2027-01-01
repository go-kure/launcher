package components

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/format"
	"maps"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	fluxoperatorv1 "github.com/controlplaneio-fluxcd/flux-operator/api/v1"
	helmv2 "github.com/fluxcd/helm-controller/api/v2"
	autov1 "github.com/fluxcd/image-automation-controller/api/v1"
	imagev1 "github.com/fluxcd/image-reflector-controller/api/v1"
	kustv1 "github.com/fluxcd/kustomize-controller/api/v1"
	notificationv1 "github.com/fluxcd/notification-controller/api/v1"
	sourcev1 "github.com/fluxcd/source-controller/api/v1"
	swv1beta1 "github.com/fluxcd/source-watcher/api/v2/v1beta1"

	volsyncv1alpha1 "github.com/backube/volsync/api/v1alpha1"
	certv1 "github.com/cert-manager/cert-manager/pkg/apis/certmanager/v1"
	ciliumv2 "github.com/cilium/cilium/pkg/k8s/apis/cilium.io/v2"
	ciliumapi "github.com/cilium/cilium/pkg/policy/api"
	cnpgv1 "github.com/cloudnative-pg/cloudnative-pg/api/v1"
	barmanv1 "github.com/cloudnative-pg/plugin-barman-cloud/api/v1"
	esv1 "github.com/external-secrets/external-secrets/apis/externalsecrets/v1"
	vmv1 "github.com/go-kure/kure/pkg/kubernetes/victoriametrics/api/v1"
	vmv1alpha1 "github.com/go-kure/kure/pkg/kubernetes/victoriametrics/api/v1alpha1"
	vmv1beta1 "github.com/go-kure/kure/pkg/kubernetes/victoriametrics/api/v1beta1"
	mdbv1 "github.com/mariadb-operator/mariadb-operator/v26/api/v1alpha1"
	monitoringv1 "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1"
	garagev1beta1 "github.com/rajsinghtech/garage-operator/api/v1beta1"
	metallbv1beta1 "go.universe.tf/metallb/api/v1beta1"
	metallbv1beta2 "go.universe.tf/metallb/api/v1beta2"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"
	"sigs.k8s.io/yaml"

	"github.com/go-kure/launcher/pkg/oam"
)

// crdDescriptions and crdFieldSets are generated here from the CRDs of the
// component kinds, for the Go types that describe nothing themselves
// (go-kure/launcher#2069). A kind is added by a row of crdFieldRows.
const (
	crdFieldsFile   = "zz_generated_crd_fields.go"
	crdFieldsUpdate = "UPDATE_CRD_FIELDS"
)

// crdFieldRow is one schema of a CRD and the Go type it is of.
type crdFieldRow struct {
	// component is the kind whose CRD is read (generatedKindCRDOf).
	component string
	typ       reflect.Type
	// under is the json name of the spec field the type is of; "" is spec.
	under string
	// sets says the CRD's enums are published. The Helm action blocks state
	// their sets themselves (helmActionSchema).
	sets bool
	// file is the CRD of a row that is of no component here, in place of
	// component's.
	file string
}

// vmServiceScrapeCRD is the shipped CRD of a VMServiceScrape.
const vmServiceScrapeCRD = "../../shipped/content/definitions/crds/vmservicescrapes.yaml"

// rowCRD is the CRD row reads and the version of it.
func rowCRD(t *testing.T, row crdFieldRow) (*apiextensionsv1.CustomResourceDefinition, string) {
	t.Helper()
	if row.file == "" {
		return generatedKindCRDOf(t, row.component), generatedKindCRDVersion(row.component)
	}
	data, err := os.ReadFile(row.file)
	if err != nil {
		t.Fatalf("read the CRD of %s: %v", row.component, err)
	}
	crd := &apiextensionsv1.CustomResourceDefinition{}
	if err := yaml.Unmarshal(data, crd); err != nil {
		t.Fatalf("decode the CRD of %s: %v", row.component, err)
	}
	return crd, "v1beta1"
}

func crdFieldRows() []crdFieldRow {
	rows := []crdFieldRow{
		{component: "artifactgenerator", typ: reflect.TypeFor[swv1beta1.ArtifactGeneratorSpec](), sets: true},
		{component: "bucket", typ: reflect.TypeFor[sourcev1.BucketSpec](), sets: true},
		{component: "fluxcd-alert", typ: reflect.TypeFor[notificationv1.AlertSpec](), sets: true},
		{component: "fluxcd-kustomization", typ: reflect.TypeFor[kustv1.KustomizationSpec](), sets: true},
		{component: "fluxcd-provider", typ: reflect.TypeFor[notificationv1.ProviderSpec](), sets: true},
		{component: "fluxcd-receiver", typ: reflect.TypeFor[notificationv1.ReceiverSpec](), sets: true},
		{component: "gitrepository", typ: reflect.TypeFor[sourcev1.GitRepositorySpec](), sets: true},
		{component: "helmchart", typ: reflect.TypeFor[sourcev1.HelmChartSpec](), sets: true},
		{component: "helmrelease", typ: reflect.TypeFor[helmv2.HelmReleaseSpec](), sets: true},
		{component: "helmrepository", typ: reflect.TypeFor[sourcev1.HelmRepositorySpec](), sets: true},
		{component: "imagepolicy", typ: reflect.TypeFor[imagev1.ImagePolicySpec](), sets: true},
		{component: "imagerepository", typ: reflect.TypeFor[imagev1.ImageRepositorySpec](), sets: true},
		{component: "imageupdateautomation", typ: reflect.TypeFor[autov1.ImageUpdateAutomationSpec](), sets: true},
		{component: "ocirepository", typ: reflect.TypeFor[sourcev1.OCIRepositorySpec](), sets: true},
		{component: "resourcesetinputprovider", typ: reflect.TypeFor[fluxoperatorv1.ResourceSetInputProviderSpec](), sets: true},
		// The Prometheus operator kinds.
		{component: "alertmanager", typ: reflect.TypeFor[monitoringv1.AlertmanagerSpec](), sets: true},
		{component: "podmonitor", typ: reflect.TypeFor[monitoringv1.PodMonitorSpec](), sets: true},
		{component: "prometheus", typ: reflect.TypeFor[monitoringv1.PrometheusSpec](), sets: true},
		{component: "prometheus-probe", typ: reflect.TypeFor[monitoringv1.ProbeSpec](), sets: true},
		{component: "prometheusrule", typ: reflect.TypeFor[monitoringv1.PrometheusRuleSpec](), sets: true},
		{component: "servicemonitor", typ: reflect.TypeFor[monitoringv1.ServiceMonitorSpec](), sets: true},
		{component: "thanosruler", typ: reflect.TypeFor[monitoringv1.ThanosRulerSpec](), sets: true},

		{component: "mariadb", typ: reflect.TypeFor[mdbv1.MariaDBSpec](), sets: true},
		{component: "mariadb-backup", typ: reflect.TypeFor[mdbv1.BackupSpec](), sets: true},
		{component: "mariadb-physicalbackup", typ: reflect.TypeFor[mdbv1.PhysicalBackupSpec](), sets: true},
		{component: "mariadb-restore", typ: reflect.TypeFor[mdbv1.RestoreSpec](), sets: true},
		{component: "mariadb-sqljob", typ: reflect.TypeFor[mdbv1.SqlJobSpec](), sets: true},

		{component: "backendtlspolicy", typ: reflect.TypeFor[gatewayv1.BackendTLSPolicySpec](), sets: true},
		{component: "gateway", typ: reflect.TypeFor[gatewayv1.GatewaySpec](), sets: true},
		{component: "gatewayclass", typ: reflect.TypeFor[gatewayv1.GatewayClassSpec](), sets: true},
		{component: "grpcroute", typ: reflect.TypeFor[gatewayv1.GRPCRouteSpec](), sets: true},
		{component: "httproute", typ: reflect.TypeFor[gatewayv1.HTTPRouteSpec](), sets: true},
		{component: "listenerset", typ: reflect.TypeFor[gatewayv1.ListenerSetSpec](), sets: true},
		{component: "referencegrant", typ: reflect.TypeFor[gatewayv1.ReferenceGrantSpec](), sets: true},
		{component: "tcproute", typ: reflect.TypeFor[gatewayv1.TCPRouteSpec](), sets: true},
		{component: "tlsroute", typ: reflect.TypeFor[gatewayv1.TLSRouteSpec](), sets: true},
		{component: "udproute", typ: reflect.TypeFor[gatewayv1.UDPRouteSpec](), sets: true},
		{component: "clusterexternalsecret", typ: reflect.TypeFor[esv1.ClusterExternalSecretSpec](), sets: true},
		{component: "clustersecretstore", typ: reflect.TypeFor[esv1.SecretStoreSpec](), sets: true},
		{component: "externalsecret", typ: reflect.TypeFor[esv1.ExternalSecretSpec](), sets: true},
		{component: "secretstore", typ: reflect.TypeFor[esv1.SecretStoreSpec](), sets: true},
		{component: "cnpg-backup", typ: reflect.TypeFor[cnpgv1.BackupSpec](), sets: true},
		{component: "cnpg-cluster", typ: reflect.TypeFor[cnpgv1.ClusterSpec](), sets: true},
		{component: "cnpg-clusterimagecatalog", typ: reflect.TypeFor[cnpgv1.ImageCatalogSpec](), sets: true},
		{component: "cnpg-database", typ: reflect.TypeFor[cnpgv1.DatabaseSpec](), sets: true},
		{component: "cnpg-databaserole", typ: reflect.TypeFor[cnpgv1.DatabaseRoleSpec](), sets: true},
		{component: "cnpg-imagecatalog", typ: reflect.TypeFor[cnpgv1.ImageCatalogSpec](), sets: true},
		{component: "cnpg-objectstore", typ: reflect.TypeFor[barmanv1.ObjectStoreSpec](), sets: true},
		{component: "cnpg-pooler", typ: reflect.TypeFor[cnpgv1.PoolerSpec](), sets: true},
		{component: "cnpg-publication", typ: reflect.TypeFor[cnpgv1.PublicationSpec](), sets: true},
		{component: "cnpg-scheduledbackup", typ: reflect.TypeFor[cnpgv1.ScheduledBackupSpec](), sets: true},
		{component: "cnpg-subscription", typ: reflect.TypeFor[cnpgv1.SubscriptionSpec](), sets: true},
		{component: "certificate", typ: reflect.TypeFor[certv1.CertificateSpec](), sets: true},
		{component: "clusterissuer", typ: reflect.TypeFor[certv1.IssuerSpec](), sets: true},
		{component: "issuer", typ: reflect.TypeFor[certv1.IssuerSpec](), sets: true},
		// Cilium, MetalLB and Garage (go-kure/launcher#2069).
		{component: "cilium-bgpadvertisement", typ: reflect.TypeFor[ciliumv2.CiliumBGPAdvertisementSpec](), sets: true},
		{component: "cilium-bgpclusterconfig", typ: reflect.TypeFor[ciliumv2.CiliumBGPClusterConfigSpec](), sets: true},
		{component: "cilium-bgpnodeconfigoverride", typ: reflect.TypeFor[ciliumv2.CiliumBGPNodeConfigOverrideSpec](), sets: true},
		{component: "cilium-bgppeerconfig", typ: reflect.TypeFor[ciliumv2.CiliumBGPPeerConfigSpec](), sets: true},
		{component: "cilium-egressgatewaypolicy", typ: reflect.TypeFor[ciliumv2.CiliumEgressGatewayPolicySpec](), sets: true},
		{component: "cilium-loadbalancerippool", typ: reflect.TypeFor[ciliumv2.CiliumLoadBalancerIPPoolSpec](), sets: true},
		{component: "cilium-localredirectpolicy", typ: reflect.TypeFor[ciliumv2.CiliumLocalRedirectPolicySpec](), sets: true},
		{component: "cilium-nodeconfig", typ: reflect.TypeFor[ciliumv2.CiliumNodeConfigSpec](), sets: true},
		// A policy's `spec` is one Cilium rule, and so is each entry of `specs`.
		{component: "cilium-clusterwidenetworkpolicy", typ: reflect.TypeFor[ciliumapi.Rule](), sets: true},
		{component: "cilium-networkpolicy", typ: reflect.TypeFor[ciliumapi.Rule](), sets: true},
		{component: "garage-bucket", typ: reflect.TypeFor[garagev1beta1.GarageBucketSpec](), sets: true},
		{component: "garage-key", typ: reflect.TypeFor[garagev1beta1.GarageKeySpec](), sets: true},
		{component: "metallb-bgpadvertisement", typ: reflect.TypeFor[metallbv1beta1.BGPAdvertisementSpec](), sets: true},
		{component: "metallb-bgppeer", typ: reflect.TypeFor[metallbv1beta2.BGPPeerSpec](), sets: true},
		{component: "metallb-community", typ: reflect.TypeFor[metallbv1beta1.CommunitySpec](), sets: true},
		{component: "metallb-ipaddresspool", typ: reflect.TypeFor[metallbv1beta1.IPAddressPoolSpec](), sets: true},
		{component: "metallb-l2advertisement", typ: reflect.TypeFor[metallbv1beta1.L2AdvertisementSpec](), sets: true},
		// The VictoriaMetrics operator kinds.
		{component: "vm-agent", typ: reflect.TypeFor[vmv1beta1.VMAgentSpec](), sets: true},
		{component: "vm-alert", typ: reflect.TypeFor[vmv1beta1.VMAlertSpec](), sets: true},
		{component: "vm-alertmanager", typ: reflect.TypeFor[vmv1beta1.VMAlertmanagerSpec](), sets: true},
		{component: "vm-alertmanager-config", typ: reflect.TypeFor[vmv1beta1.VMAlertmanagerConfigSpec](), sets: true},
		{component: "vm-auth", typ: reflect.TypeFor[vmv1beta1.VMAuthSpec](), sets: true},
		{component: "vm-single", typ: reflect.TypeFor[vmv1beta1.VMSingleSpec](), sets: true},
		{component: "vl-single", typ: reflect.TypeFor[vmv1.VLSingleSpec](), sets: true},
		{component: "vl-agent", typ: reflect.TypeFor[vmv1.VLAgentSpec](), sets: true},
		{component: "vt-single", typ: reflect.TypeFor[vmv1.VTSingleSpec](), sets: true},
		{component: "vt-agent", typ: reflect.TypeFor[vmv1.VTAgentSpec](), sets: true},
		{component: "vm-anomaly", typ: reflect.TypeFor[vmv1.VMAnomalySpec](), sets: true},
		{component: "vm-cluster", typ: reflect.TypeFor[vmv1beta1.VMClusterSpec](), sets: true},
		{component: "vl-cluster", typ: reflect.TypeFor[vmv1.VLClusterSpec](), sets: true},
		{component: "vt-cluster", typ: reflect.TypeFor[vmv1.VTClusterSpec](), sets: true},
		{component: "vm-estimator", typ: reflect.TypeFor[vmv1.VMEstimatorSpec](), sets: true},
		// The CRD of a distributed kind has sets in the agent and load balancer
		// specs; the kind publishes none of them, since the build takes other
		// values there.
		{component: "vm-distributed", typ: reflect.TypeFor[vmv1alpha1.VMDistributedSpec]()},
		{component: "vl-distributed", typ: reflect.TypeFor[vmv1alpha1.VLDistributedSpec]()},
		// The serviceScrapeSpec of those kinds, which their CRDs leave open, is
		// described by the CRD of the scrape it makes.
		{component: "vm-service-scrape", typ: reflect.TypeFor[vmv1beta1.VMServiceScrapeSpec](), file: vmServiceScrapeCRD},
		// The VolSync replication kinds.
		{component: "replicationdestination", typ: reflect.TypeFor[volsyncv1alpha1.ReplicationDestinationSpec](), sets: true},
		{component: "replicationsource", typ: reflect.TypeFor[volsyncv1alpha1.ReplicationSourceSpec](), sets: true},
	}
	return rows
}

// setsRefusedMembers are, by published path, the member of the CRD's set that
// the published one leaves out because no component can author it.
var setsRefusedMembers = map[string]string{
	"alertmanager.alertmanagerConfigFileSystemMode": `"AllowAll"`, // the kind refuses it
	"alertmanager.imagePullPolicy":                  `""`,         // the kind refuses it
	"cnpg-databaserole.ensure":                      `"absent"`,   // a rule of the CRD
	"prometheus.imagePullPolicy":                    `""`,         // the kind refuses it
	"thanosruler.imagePullPolicy":                   `""`,         // the kind refuses it
}

// setsWithoutCRD are, per component, the paths that publish a set although the
// CRD of the kind has none there: the sets published before the kind published
// its fields to the full depth. A set newly derived from a reused type is taken
// off instead, so the list only shrinks. TestCRDSchemas_SetsTakeWhatTheCRDTakes
// holds it both ways.
var setsWithoutCRD = map[string][]string{
	"alertmanager": {
		"containers[].imagePullPolicy",
		"containers[].restartPolicy",
		"containers[].terminationMessagePolicy",
		"initContainers[].imagePullPolicy",
		"initContainers[].restartPolicy",
		"initContainers[].terminationMessagePolicy",
		"persistentVolumeClaimRetentionPolicy.whenDeleted",
		"persistentVolumeClaimRetentionPolicy.whenScaled",
		"securityContext.fsGroupChangePolicy",
		"securityContext.seLinuxChangePolicy",
		"securityContext.supplementalGroupsPolicy",
		"tolerations[].effect",
		"tolerations[].operator",
		"topologySpreadConstraints[].nodeAffinityPolicy",
		"topologySpreadConstraints[].nodeTaintsPolicy",
		"topologySpreadConstraints[].whenUnsatisfiable",
		"volumeMounts[].mountPropagation",
		"volumeMounts[].recursiveReadOnly",
	},
	"prometheus": {
		"containers[].imagePullPolicy",
		"containers[].restartPolicy",
		"containers[].terminationMessagePolicy",
		"initContainers[].imagePullPolicy",
		"initContainers[].restartPolicy",
		"initContainers[].terminationMessagePolicy",
		"persistentVolumeClaimRetentionPolicy.whenDeleted",
		"persistentVolumeClaimRetentionPolicy.whenScaled",
		"securityContext.fsGroupChangePolicy",
		"securityContext.seLinuxChangePolicy",
		"securityContext.supplementalGroupsPolicy",
		"tolerations[].effect",
		"tolerations[].operator",
		"topologySpreadConstraints[].nodeAffinityPolicy",
		"topologySpreadConstraints[].nodeTaintsPolicy",
		"topologySpreadConstraints[].whenUnsatisfiable",
		"volumeMounts[].mountPropagation",
		"volumeMounts[].recursiveReadOnly",
	},
	"thanosruler": {
		"containers[].imagePullPolicy",
		"containers[].restartPolicy",
		"containers[].terminationMessagePolicy",
		"initContainers[].imagePullPolicy",
		"initContainers[].restartPolicy",
		"initContainers[].terminationMessagePolicy",
		"securityContext.fsGroupChangePolicy",
		"securityContext.seLinuxChangePolicy",
		"securityContext.supplementalGroupsPolicy",
		"tolerations[].effect",
		"tolerations[].operator",
		"topologySpreadConstraints[].nodeAffinityPolicy",
		"topologySpreadConstraints[].nodeTaintsPolicy",
		"topologySpreadConstraints[].whenUnsatisfiable",
		"volumeMounts[].mountPropagation",
		"volumeMounts[].recursiveReadOnly",
	},
	"cnpg-cluster": {
		"imagePullPolicy",
		"podSecurityContext.fsGroupChangePolicy",
		"podSecurityContext.seLinuxChangePolicy",
		"podSecurityContext.supplementalGroupsPolicy",
		"seccompProfile.type",
		"securityContext.procMount",
		"topologySpreadConstraints[].nodeAffinityPolicy",
		"topologySpreadConstraints[].nodeTaintsPolicy",
		"topologySpreadConstraints[].whenUnsatisfiable",
	},
	"cnpg-pooler": {
		"deploymentStrategy.type",
		"template.spec.affinity.nodeAffinity.preferredDuringSchedulingIgnoredDuringExecution[].preference.matchExpressions[].operator",
		"template.spec.affinity.nodeAffinity.preferredDuringSchedulingIgnoredDuringExecution[].preference.matchFields[].operator",
		"template.spec.affinity.nodeAffinity.requiredDuringSchedulingIgnoredDuringExecution.nodeSelectorTerms[].matchExpressions[].operator",
		"template.spec.affinity.nodeAffinity.requiredDuringSchedulingIgnoredDuringExecution.nodeSelectorTerms[].matchFields[].operator",
		"template.spec.affinity.podAffinity.preferredDuringSchedulingIgnoredDuringExecution[].podAffinityTerm.labelSelector.matchExpressions[].operator",
		"template.spec.affinity.podAffinity.preferredDuringSchedulingIgnoredDuringExecution[].podAffinityTerm.namespaceSelector.matchExpressions[].operator",
		"template.spec.affinity.podAffinity.requiredDuringSchedulingIgnoredDuringExecution[].labelSelector.matchExpressions[].operator",
		"template.spec.affinity.podAffinity.requiredDuringSchedulingIgnoredDuringExecution[].namespaceSelector.matchExpressions[].operator",
		"template.spec.affinity.podAntiAffinity.preferredDuringSchedulingIgnoredDuringExecution[].podAffinityTerm.labelSelector.matchExpressions[].operator",
		"template.spec.affinity.podAntiAffinity.preferredDuringSchedulingIgnoredDuringExecution[].podAffinityTerm.namespaceSelector.matchExpressions[].operator",
		"template.spec.affinity.podAntiAffinity.requiredDuringSchedulingIgnoredDuringExecution[].labelSelector.matchExpressions[].operator",
		"template.spec.affinity.podAntiAffinity.requiredDuringSchedulingIgnoredDuringExecution[].namespaceSelector.matchExpressions[].operator",
		"template.spec.containers[].imagePullPolicy",
		"template.spec.containers[].lifecycle.postStart.httpGet.protocol",
		"template.spec.containers[].lifecycle.postStart.httpGet.scheme",
		"template.spec.containers[].lifecycle.preStop.httpGet.protocol",
		"template.spec.containers[].lifecycle.preStop.httpGet.scheme",
		"template.spec.containers[].lifecycle.stopSignal",
		"template.spec.containers[].livenessProbe.grpc.mode",
		"template.spec.containers[].livenessProbe.httpGet.protocol",
		"template.spec.containers[].livenessProbe.httpGet.scheme",
		"template.spec.containers[].ports[].protocol",
		"template.spec.containers[].readinessProbe.grpc.mode",
		"template.spec.containers[].readinessProbe.httpGet.protocol",
		"template.spec.containers[].readinessProbe.httpGet.scheme",
		"template.spec.containers[].resizePolicy[].resourceName",
		"template.spec.containers[].resizePolicy[].restartPolicy",
		"template.spec.containers[].restartPolicy",
		"template.spec.containers[].restartPolicyRules[].action",
		"template.spec.containers[].restartPolicyRules[].exitCodes.operator",
		"template.spec.containers[].securityContext.appArmorProfile.type",
		"template.spec.containers[].securityContext.procMount",
		"template.spec.containers[].securityContext.seccompProfile.type",
		"template.spec.containers[].startupProbe.grpc.mode",
		"template.spec.containers[].startupProbe.httpGet.protocol",
		"template.spec.containers[].startupProbe.httpGet.scheme",
		"template.spec.containers[].terminationMessagePolicy",
		"template.spec.containers[].volumeMounts[].mountPropagation",
		"template.spec.containers[].volumeMounts[].recursiveReadOnly",
		"template.spec.dnsPolicy",
		"template.spec.initContainers[].imagePullPolicy",
		"template.spec.initContainers[].lifecycle.postStart.httpGet.protocol",
		"template.spec.initContainers[].lifecycle.postStart.httpGet.scheme",
		"template.spec.initContainers[].lifecycle.preStop.httpGet.protocol",
		"template.spec.initContainers[].lifecycle.preStop.httpGet.scheme",
		"template.spec.initContainers[].lifecycle.stopSignal",
		"template.spec.initContainers[].livenessProbe.grpc.mode",
		"template.spec.initContainers[].livenessProbe.httpGet.protocol",
		"template.spec.initContainers[].livenessProbe.httpGet.scheme",
		"template.spec.initContainers[].ports[].protocol",
		"template.spec.initContainers[].readinessProbe.grpc.mode",
		"template.spec.initContainers[].readinessProbe.httpGet.protocol",
		"template.spec.initContainers[].readinessProbe.httpGet.scheme",
		"template.spec.initContainers[].resizePolicy[].resourceName",
		"template.spec.initContainers[].resizePolicy[].restartPolicy",
		"template.spec.initContainers[].restartPolicy",
		"template.spec.initContainers[].restartPolicyRules[].action",
		"template.spec.initContainers[].restartPolicyRules[].exitCodes.operator",
		"template.spec.initContainers[].securityContext.appArmorProfile.type",
		"template.spec.initContainers[].securityContext.procMount",
		"template.spec.initContainers[].securityContext.seccompProfile.type",
		"template.spec.initContainers[].startupProbe.grpc.mode",
		"template.spec.initContainers[].startupProbe.httpGet.protocol",
		"template.spec.initContainers[].startupProbe.httpGet.scheme",
		"template.spec.initContainers[].terminationMessagePolicy",
		"template.spec.initContainers[].volumeMounts[].mountPropagation",
		"template.spec.initContainers[].volumeMounts[].recursiveReadOnly",
		"template.spec.os.name",
		"template.spec.preemptionPolicy",
		"template.spec.restartPolicy",
		"template.spec.securityContext.appArmorProfile.type",
		"template.spec.securityContext.fsGroupChangePolicy",
		"template.spec.securityContext.seLinuxChangePolicy",
		"template.spec.securityContext.seccompProfile.type",
		"template.spec.securityContext.supplementalGroupsPolicy",
		"template.spec.tolerations[].effect",
		"template.spec.tolerations[].operator",
		"template.spec.topologySpreadConstraints[].labelSelector.matchExpressions[].operator",
		"template.spec.topologySpreadConstraints[].nodeAffinityPolicy",
		"template.spec.topologySpreadConstraints[].nodeTaintsPolicy",
		"template.spec.topologySpreadConstraints[].whenUnsatisfiable",
		"template.spec.volumes[].azureDisk.cachingMode",
		"template.spec.volumes[].azureDisk.kind",
		"template.spec.volumes[].ephemeral.volumeClaimTemplate.spec.accessModes[]",
		"template.spec.volumes[].ephemeral.volumeClaimTemplate.spec.selector.matchExpressions[].operator",
		"template.spec.volumes[].ephemeral.volumeClaimTemplate.spec.volumeMode",
		"template.spec.volumes[].hostPath.type",
		"template.spec.volumes[].image.pullPolicy",
		"template.spec.volumes[].projected.sources[].clusterTrustBundle.labelSelector.matchExpressions[].operator",
	},
	"mariadb": {
		"podSecurityContext.fsGroupChangePolicy",
		"primaryService.externalTrafficPolicy",
		"primaryService.sessionAffinity",
		"secondaryService.externalTrafficPolicy",
		"secondaryService.sessionAffinity",
		"service.externalTrafficPolicy",
		"service.sessionAffinity",
		"tolerations[].effect",
		"tolerations[].operator",
		"topologySpreadConstraints[].nodeAffinityPolicy",
		"topologySpreadConstraints[].nodeTaintsPolicy",
		"topologySpreadConstraints[].whenUnsatisfiable",
	},
	"mariadb-backup": {
		"podSecurityContext.fsGroupChangePolicy",
		"tolerations[].effect",
		"tolerations[].operator",
	},
	"mariadb-physicalbackup": {
		"podSecurityContext.fsGroupChangePolicy",
		"tolerations[].effect",
		"tolerations[].operator",
	},
	"mariadb-restore": {
		"podSecurityContext.fsGroupChangePolicy",
		"tolerations[].effect",
		"tolerations[].operator",
	},
	"mariadb-sqljob": {
		"podSecurityContext.fsGroupChangePolicy",
		"tolerations[].effect",
		"tolerations[].operator",
	},
	"vl-single": {
		"dnsPolicy",
		"image.pullPolicy",
		"storage.accessModes[]",
		"storage.volumeMode",
		"tolerations[].effect",
		"tolerations[].operator",
		"volumeMounts[].mountPropagation",
		"volumeMounts[].recursiveReadOnly",
	},
	"vl-agent": {
		"dnsPolicy",
		"image.pullPolicy",
		"persistentVolumeClaimRetentionPolicy.whenDeleted",
		"persistentVolumeClaimRetentionPolicy.whenScaled",
		"rollingUpdateStrategy",
		"tolerations[].effect",
		"tolerations[].operator",
		"volumeMounts[].mountPropagation",
		"volumeMounts[].recursiveReadOnly",
	},
	"vt-single": {
		"dnsPolicy",
		"image.pullPolicy",
		"storage.accessModes[]",
		"storage.volumeMode",
		"tolerations[].effect",
		"tolerations[].operator",
		"volumeMounts[].mountPropagation",
		"volumeMounts[].recursiveReadOnly",
	},
	"vt-agent": {
		"dnsPolicy",
		"image.pullPolicy",
		"persistentVolumeClaimRetentionPolicy.whenDeleted",
		"persistentVolumeClaimRetentionPolicy.whenScaled",
		"rollingUpdateStrategy",
		"tolerations[].effect",
		"tolerations[].operator",
		"volumeMounts[].mountPropagation",
		"volumeMounts[].recursiveReadOnly",
	},
	"vl-cluster": {
		"vlinsert.dnsPolicy",
		"vlselect.dnsPolicy",
		"vlstorage.dnsPolicy",
		"vlstorage.rollingUpdateStrategy",
	},
	"vm-cluster": {
		"vminsert.dnsPolicy",
		"vmselect.dnsPolicy",
		"vmselect.rollingUpdateStrategy",
		"vmstorage.dnsPolicy",
		"vmstorage.rollingUpdateStrategy",
	},
	"vm-estimator": {
		"select.dnsPolicy",
		"storage.dnsPolicy",
		"storage.rollingUpdateStrategy",
	},
	"vt-cluster": {
		"insert.dnsPolicy",
		"select.dnsPolicy",
		"storage.dnsPolicy",
		"storage.rollingUpdateStrategy",
	},
	"vm-anomaly": {
		"dnsPolicy",
		"image.pullPolicy",
		"persistentVolumeClaimRetentionPolicy.whenDeleted",
		"persistentVolumeClaimRetentionPolicy.whenScaled",
		"rollingUpdateStrategy",
		"tolerations[].effect",
		"tolerations[].operator",
		"volumeMounts[].mountPropagation",
		"volumeMounts[].recursiveReadOnly",
	},
	"vm-agent": {
		"daemonSetUpdateStrategy",
		"dnsPolicy",
		"image.pullPolicy",
		"persistentVolumeClaimRetentionPolicy.whenDeleted",
		"persistentVolumeClaimRetentionPolicy.whenScaled",
		"statefulRollingUpdateStrategy",
		"tolerations[].effect",
		"tolerations[].operator",
		"volumeMounts[].mountPropagation",
		"volumeMounts[].recursiveReadOnly",
	},
	"vm-alert": {
		"dnsPolicy",
		"image.pullPolicy",
		"tolerations[].effect",
		"tolerations[].operator",
		"volumeMounts[].mountPropagation",
		"volumeMounts[].recursiveReadOnly",
	},
	"vm-alertmanager": {
		"dnsPolicy",
		"image.pullPolicy",
		"persistentVolumeClaimRetentionPolicy.whenDeleted",
		"persistentVolumeClaimRetentionPolicy.whenScaled",
		"rollingUpdateStrategy",
		"tolerations[].effect",
		"tolerations[].operator",
		"volumeMounts[].mountPropagation",
		"volumeMounts[].recursiveReadOnly",
	},
	"vm-auth": {
		"dnsPolicy",
		"image.pullPolicy",
		"tolerations[].effect",
		"tolerations[].operator",
		"volumeMounts[].mountPropagation",
		"volumeMounts[].recursiveReadOnly",
	},
	"vm-single": {
		"dnsPolicy",
		"image.pullPolicy",
		"storage.accessModes[]",
		"storage.volumeMode",
		"tolerations[].effect",
		"tolerations[].operator",
		"volumeMounts[].mountPropagation",
		"volumeMounts[].recursiveReadOnly",
	},
}

// TestMariadbServerUnsetPaths_EachTakesASetOff fails an entry of mariadb's list
// of dropped sets at whose path the kind would publish none anyway.
func TestMariadbServerUnsetPaths_EachTakesASetOff(t *testing.T) {
	dropped := mariadbUnsetPaths["mariadb"]
	mariadbUnsetPaths["mariadb"] = nil
	t.Cleanup(func() { mariadbUnsetPaths["mariadb"] = dropped })
	schema := (&MariadbHandler{}).schema()
	for _, path := range dropped {
		changedAt(schema, path, func(node oam.PropertySchema) oam.PropertySchema {
			if len(node.Enum) == 0 {
				t.Errorf("%s publishes no set to take off", path)
			}
			return node
		})
	}
}

// TestCRDSchemas_SetsTakeWhatTheCRDTakes holds each set a kind of a row with
// sets publishes to the CRD: a set refuses every other value, so it stands only
// where the CRD has one, and lists every member of it. A set of a Kubernetes
// type, or of one of the same name, would otherwise narrow a field the API leaves
// open. A set launcher states by hand may list more than the CRD.
func TestCRDSchemas_SetsTakeWhatTheCRDTakes(t *testing.T) {
	t.Parallel()
	handlers := map[string]oam.PropertySchemaProvider{
		"artifactgenerator":        &ArtifactGeneratorHandler{},
		"bucket":                   &BucketHandler{},
		"fluxcd-alert":             &FluxcdAlertHandler{},
		"fluxcd-kustomization":     &FluxcdKustomizationHandler{},
		"fluxcd-provider":          &FluxcdProviderHandler{},
		"fluxcd-receiver":          &FluxcdReceiverHandler{},
		"gitrepository":            &GitRepositoryHandler{},
		"helmchart":                &HelmChartHandler{},
		"helmrelease":              &HelmReleaseHandler{},
		"helmrepository":           &HelmRepositoryHandler{},
		"imagepolicy":              &ImagePolicyHandler{},
		"imagerepository":          &ImageRepositoryHandler{},
		"imageupdateautomation":    &ImageUpdateAutomationHandler{},
		"ocirepository":            &OCIRepositoryHandler{},
		"resourcesetinputprovider": &ResourceSetInputProviderHandler{},
		"alertmanager":             &AlertmanagerHandler{},
		"prometheus":               &PrometheusHandler{},
		"thanosruler":              &ThanosRulerHandler{},
		"podmonitor":               &PodMonitorHandler{},
		"prometheus-probe":         &PrometheusProbeHandler{},
		"prometheusrule":           &PrometheusRuleHandler{},
		"servicemonitor":           &ServiceMonitorHandler{},
		"mariadb":                  &MariadbHandler{},
		"mariadb-backup":           &MariadbBackupHandler{},
		"mariadb-physicalbackup":   &MariadbPhysicalBackupHandler{},
		"mariadb-restore":          &MariadbRestoreHandler{},
		"mariadb-sqljob":           &MariadbSqlJobHandler{},
		"vm-agent":                 &VMAgentHandler{},
		"vm-alert":                 &VMAlertHandler{},
		"vm-alertmanager":          &VMAlertmanagerHandler{},
		"vm-alertmanager-config":   &VMAlertmanagerConfigHandler{},
		"vm-auth":                  &VMAuthHandler{},
		"vm-single":                &VMSingleHandler{},
		"vl-single":                &VLSingleHandler{},
		"vl-agent":                 &VLAgentHandler{},
		"vt-single":                &VTSingleHandler{},
		"vt-agent":                 &VTAgentHandler{},
		"vm-anomaly":               &VMAnomalyHandler{},
		"vm-cluster":               &VMClusterHandler{},
		"vl-cluster":               &VLClusterHandler{},
		"vt-cluster":               &VTClusterHandler{},
		"vm-estimator":             &VMEstimatorHandler{},
		"clusterexternalsecret":    &ClusterExternalSecretHandler{},
		"clustersecretstore":       &ClusterSecretStoreHandler{},
		"externalsecret":           &ExternalSecretHandler{},
		"secretstore":              &SecretStoreHandler{},
		"cnpg-backup":              &CnpgBackupHandler{},
		"cnpg-cluster":             &CnpgClusterHandler{},
		"cnpg-clusterimagecatalog": &CnpgClusterImageCatalogHandler{},
		"cnpg-database":            &CnpgDatabaseHandler{},
		"cnpg-databaserole":        &CnpgDatabaseRoleHandler{},
		"cnpg-imagecatalog":        &CnpgImageCatalogHandler{},
		"cnpg-objectstore":         &CnpgObjectStoreHandler{},
		"cnpg-pooler":              &CnpgPoolerHandler{},
		"cnpg-publication":         &CnpgPublicationHandler{},
		"cnpg-scheduledbackup":     &CnpgScheduledBackupHandler{},
		"cnpg-subscription":        &CnpgSubscriptionHandler{},
		"certificate":              &CertificateHandler{},
		"clusterissuer":            &ClusterIssuerHandler{},
		"issuer":                   &IssuerHandler{},
		"backendtlspolicy":         &BackendTLSPolicyHandler{},
		"gateway":                  &GatewayHandler{},
		"gatewayclass":             &GatewayClassHandler{},
		"grpcroute":                &GRPCRouteHandler{},
		"httproute":                &HTTPRouteHandler{},
		"listenerset":              &ListenerSetHandler{},
		"referencegrant":           &ReferenceGrantHandler{},
		"tcproute":                 &TCPRouteHandler{},
		"tlsroute":                 &TLSRouteHandler{},
		"udproute":                 &UDPRouteHandler{},

		"cilium-bgpadvertisement":      &CiliumBGPAdvertisementHandler{},
		"cilium-bgpclusterconfig":      &CiliumBGPClusterConfigHandler{},
		"cilium-bgpnodeconfigoverride": &CiliumBGPNodeConfigOverrideHandler{},
		"cilium-bgppeerconfig":         &CiliumBGPPeerConfigHandler{},
		"cilium-egressgatewaypolicy":   &CiliumEgressGatewayPolicyHandler{},
		"cilium-loadbalancerippool":    &CiliumLoadBalancerIPPoolHandler{},
		"cilium-localredirectpolicy":   &CiliumLocalRedirectPolicyHandler{},
		"cilium-nodeconfig":            &CiliumNodeConfigHandler{},

		"cilium-clusterwidenetworkpolicy": &CiliumClusterwideNetworkPolicyHandler{},
		"cilium-networkpolicy":            &CiliumNetworkPolicyHandler{},
		"garage-bucket":                   &GarageBucketHandler{},
		"garage-key":                      &GarageKeyHandler{},
		"metallb-bgpadvertisement":        &MetalLBBGPAdvertisementHandler{},
		"metallb-bgppeer":                 &MetalLBBGPPeerHandler{},
		"metallb-community":               &MetalLBCommunityHandler{},
		"metallb-ipaddresspool":           &MetalLBIPAddressPoolHandler{},
		"metallb-l2advertisement":         &MetalLBL2AdvertisementHandler{},
		"replicationdestination":          &ReplicationDestinationHandler{},
		"replicationsource":               &ReplicationSourceHandler{},
	}
	sets := 0
	unused := map[string]bool{}
	for component, paths := range setsWithoutCRD {
		for _, path := range paths {
			unused[component+"."+path] = true
		}
	}
	var walk func(published oam.PropertySchema, node apiextensionsv1.JSONSchemaProps, path string)
	walk = func(published oam.PropertySchema, node apiextensionsv1.JSONSchemaProps, path string) {
		if len(published.Enum) > 0 {
			sets++
			var listed []string
			// Members are compared as JSON, so that the string "301" is not
			// taken for the number 301.
			for _, member := range published.Enum {
				encoded, err := json.Marshal(member)
				if err != nil {
					t.Fatalf("%s: %v", path, err)
				}
				listed = append(listed, string(encoded))
			}
			if len(node.Enum) == 0 {
				component, at, _ := strings.Cut(path, ".")
				if !slices.Contains(setsWithoutCRD[component], at) {
					t.Errorf("%s publishes the set %q, and the CRD takes any value", path, listed)
				}
				delete(unused, path)
			}
			for _, raw := range node.Enum {
				member := string(raw.Raw)
				refused := setsRefusedMembers[path] == member
				if listed := slices.Contains(listed, member); listed == refused {
					t.Errorf("%s lists %s: %v, and the CRD takes it: %v", path, member, listed, !refused)
				}
			}
		}
		for name, field := range published.Properties {
			if child, ok := node.Properties[name]; ok {
				walk(field, child, path+"."+name)
			}
		}
		if published.Items != nil && node.Items != nil && node.Items.Schema != nil {
			walk(*published.Items, *node.Items.Schema, path+"[]")
		}
		if published.AdditionalPropertiesSchema != nil && node.AdditionalProperties != nil && node.AdditionalProperties.Schema != nil {
			walk(*published.AdditionalPropertiesSchema, *node.AdditionalProperties.Schema, path+".*")
		}
	}
	for _, row := range crdFieldRows() {
		if !row.sets {
			continue
		}
		handler, ok := handlers[row.component]
		if !ok {
			t.Errorf("%s has a row and no handler here", row.component)
			continue
		}
		crd, version := generatedKindCRDOf(t, row.component), generatedKindCRDVersion(row.component)
		at := slices.IndexFunc(crd.Spec.Versions, func(v apiextensionsv1.CustomResourceDefinitionVersion) bool { return v.Name == version })
		if at < 0 {
			t.Fatalf("the CRD of %s serves no %s", row.component, version)
		}
		node := crd.Spec.Versions[at].Schema.OpenAPIV3Schema.Properties["spec"]
		// A policy kind publishes `spec` and `specs` themselves.
		if row.typ == reflect.TypeFor[ciliumapi.Rule]() {
			node = *crd.Spec.Versions[at].Schema.OpenAPIV3Schema
		}
		walk(oam.PropertySchema{Properties: handler.PropertySchema()}, node, row.component)
	}
	for _, path := range slices.Sorted(maps.Keys(unused)) {
		t.Errorf("setsWithoutCRD lists %s, which publishes no set the CRD lacks", path)
	}
	if sets == 0 {
		t.Error("no published set was read")
	}
}

// esTypes is the package of the External Secrets types in crdFieldOverrides.
const esTypes = "github.com/external-secrets/external-secrets/apis/externalsecrets/v1."

// cnpgTypes is the package of the CloudNativePG types in crdFieldOverrides.
const cnpgTypes = "github.com/cloudnative-pg/cloudnative-pg/api/v1."

// readCRDs holds, by component, the CRD CRDHoldsNoSet has decoded.
var readCRDs sync.Map

// vmTypes is the package of the VictoriaMetrics v1beta1 types in
// crdFieldOverrides.
const vmTypes = vmTypesPrefix + "api/v1beta1."

// CRDHoldsNoSet reports whether the CRD of component has the field at path,
// below spec, and puts no fixed set on it: dotted json names, "[]" after a list.
func CRDHoldsNoSet(t *testing.T, component, path string) bool {
	t.Helper()
	// Decoded once per component: a walk asks for every field without a set,
	// and a server kind's CRD is large.
	cached, ok := readCRDs.Load(component)
	if !ok {
		cached, _ = readCRDs.LoadOrStore(component, generatedKindCRDOf(t, component))
	}
	crd, version := cached.(*apiextensionsv1.CustomResourceDefinition), generatedKindCRDVersion(component)
	at := slices.IndexFunc(crd.Spec.Versions, func(v apiextensionsv1.CustomResourceDefinitionVersion) bool { return v.Name == version })
	if at < 0 {
		t.Fatalf("the CRD of %s serves no %s", component, version)
	}
	node := crd.Spec.Versions[at].Schema.OpenAPIV3Schema.Properties["spec"]
	for _, step := range strings.Split(path, ".") {
		name, list := strings.CutSuffix(step, "[]")
		child, ok := node.Properties[name]
		if !ok || list && (child.Items == nil || child.Items.Schema == nil) {
			return false
		}
		if list {
			child = *child.Items.Schema
		}
		node = child
	}
	if node.Items != nil && node.Items.Schema != nil {
		node = *node.Items.Schema
	}
	return len(node.Enum) == 0
}

// VMCRDPutsNoSet reports whether component is a VictoriaMetrics kind whose CRD
// puts no fixed set at path (crdSetPaths).
func VMCRDPutsNoSet(component, path string) bool {
	typ, ok := apiDepthKinds[component]
	return ok && strings.HasPrefix(typ.PkgPath(), vmTypesPrefix) &&
		!slices.Contains(crdSetPaths[component], path) &&
		!slices.Contains(crdSetPaths[component], strings.TrimSuffix(path, "[]"))
}

// mdbTypes is the package of the mariadb-operator types in crdFieldOverrides.
const mdbTypes = "github.com/mariadb-operator/mariadb-operator/v26/api/v1alpha1."

// promTypes is the package of the Prometheus operator types in
// crdFieldCorrections.
const promTypes = "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1."

// volsyncTypes is the package of the VolSync types in crdFieldCorrections.
const volsyncTypes = "github.com/backube/volsync/api/v1alpha1."

// The CRD text of a monitor endpoint's scrapeTimeout and launcher's.
const (
	endpointScrapeTimeoutWas = "scrapeTimeout defines the timeout after which Prometheus considers the scrape to be failed. If empty, Prometheus uses the global scrape timeout unless it is less than the target's scrape interval value in which the latter is used. The value cannot be greater than the scrape interval otherwise the operator will reject the resource."
	endpointScrapeTimeoutIs  = "scrapeTimeout defines the timeout after which Prometheus considers the scrape to be failed. If empty, Prometheus uses the smaller of the global scrape timeout and the target's scrape interval. The value cannot be greater than the scrape interval otherwise the operator will reject the resource."
)

// crdFieldBorrowed names, for a type that no CRD gives a text for, the type
// whose fields of the same name state it: a zone's remote write is what the zone
// sets on its agent's.
var crdFieldBorrowed = map[string]string{
	vmTypesPrefix + "api/v1alpha1.VLDistributedZoneRemoteWriteSpec": vmTypesPrefix + "api/v1.VLAgentRemoteWriteSpec",
	vmTypesPrefix + "api/v1alpha1.VMDistributedZoneRemoteWriteSpec": vmTypesPrefix + "api/v1beta1.VMAgentRemoteWriteSpec",
}

// crdFieldCorrections are launcher's texts for a field whose CRD text misleads,
// each with that text, so that a changed CRD is read again.
var crdFieldCorrections = map[string]struct{ was, is string }{
	// Offers the empty string, which cnpg-cluster refuses.
	cnpgTypes + "BackupConfiguration.target": {
		"The policy to decide which instance should perform backups. Available options are empty string, which will default to `prefer-standby` policy, `primary` to have backups run always on primary instances, `prefer-standby` to have backups run preferably on the most updated standby, if available.",
		"Which instance performs backups: `primary` runs them on the primary, `prefer-standby` (the operator's default) on the most updated standby where one is available. An empty string is refused.",
	},
	// Names two kinds of mover volume, and the type has a third, an NFS export;
	// and a job pod, though the Syncthing mover is a Deployment.
	volsyncTypes + "MoverConfig.moverVolumes": {
		"MoverVolumes are PVCs or Secrets that should additionally be mounted to the mover job pod. This should only be used by advanced users.",
		"MoverVolumes are PVCs, Secrets or NFS exports that should additionally be mounted to the mover pod. This should only be used by advanced users.",
	},
	volsyncTypes + "MoverVolume.volumeSource": {
		"volumeSource represents the secret or PersistentVolumeClaim that should be mounted to the mover pod.",
		"volumeSource represents the Secret, PersistentVolumeClaim or NFS export that should be mounted to the mover pod.",
	},
	// Upstream states the default wrongly: Prometheus uses the smaller of the
	// global scrape timeout and the scrape interval (config/config.go).
	promTypes + "Endpoint.scrapeTimeout":           {endpointScrapeTimeoutWas, endpointScrapeTimeoutIs},
	promTypes + "PodMetricsEndpoint.scrapeTimeout": {endpointScrapeTimeoutWas, endpointScrapeTimeoutIs},
	promTypes + "ProbeSpec.scrapeTimeout": {
		"scrapeTimeout defines the timeout for scraping metrics from the Prometheus exporter. If not specified, the Prometheus global scrape timeout is used. The value cannot be greater than the scrape interval otherwise the operator will reject the resource.",
		"scrapeTimeout defines the timeout for scraping metrics from the Prometheus exporter. If not specified, Prometheus uses the smaller of the global scrape timeout and the scrape interval. The value cannot be greater than the scrape interval otherwise the operator will reject the resource.",
	},
	// Names a value or a field otherwise than it is written, or gives another field's text.
	promTypes + "Exemplars.maxSize": {
		"maxSize defines the maximum number of exemplars stored in memory for all series. exemplar-storage itself must be enabled using the `spec.enableFeature` option for exemplars to be scraped in the first place. If not set, Prometheus uses its default value. A value of zero or less than zero disables the storage.",
		"maxSize defines the maximum number of exemplars stored in memory for all series. exemplar-storage itself must be enabled using the `spec.enableFeatures` option for exemplars to be scraped in the first place. If not set, Prometheus uses its default value. A value of zero or less than zero disables the storage.",
	},
	promTypes + "RemoteReadSpec.requiredMatchers": {
		"requiredMatchers defines an optional list of equality matchers which have to be present in a selector to query the remote read endpoint.",
		"requiredMatchers defines an optional map, label name to value, of equality matchers which have to be present in a selector to query the remote read endpoint.",
	},
	promTypes + "RemoteWriteSpec.messageVersion": {
		"messageVersion defines the Remote Write message's version to use when writing to the endpoint. `Version1.0` corresponds to the `prometheus.WriteRequest` protobuf message introduced in Remote Write 1.0. `Version2.0` corresponds to the `io.prometheus.write.v2.Request` protobuf message introduced in Remote Write 2.0.",
		"messageVersion defines the Remote Write message's version to use when writing to the endpoint. `V1.0` corresponds to the `prometheus.WriteRequest` protobuf message introduced in Remote Write 1.0. `V2.0` corresponds to the `io.prometheus.write.v2.Request` protobuf message introduced in Remote Write 2.0.",
	},
	promTypes + "Sigv4.roleArn": {
		"roleArn defines the named AWS profile used to authenticate.",
		"roleArn defines the ARN of the AWS role to assume.",
	},
	promTypes + "WebHTTPHeaders.xContentTypeOptions": {
		"xContentTypeOptions defines the X-Content-Type-Options header to HTTP responses. Unset if blank. Accepted value is nosniff. https://developer.mozilla.org/en-US/docs/Web/HTTP/Headers/X-Content-Type-Options",
		"xContentTypeOptions defines the X-Content-Type-Options header to HTTP responses. Unset if blank. Accepted value is NoSniff. https://developer.mozilla.org/en-US/docs/Web/HTTP/Headers/X-Content-Type-Options",
	},
	promTypes + "WebHTTPHeaders.xFrameOptions": {
		"xFrameOptions defines the X-Frame-Options header to HTTP responses. Unset if blank. Accepted values are deny and sameorigin. https://developer.mozilla.org/en-US/docs/Web/HTTP/Headers/X-Frame-Options",
		"xFrameOptions defines the X-Frame-Options header to HTTP responses. Unset if blank. Accepted values are Deny and SameOrigin. https://developer.mozilla.org/en-US/docs/Web/HTTP/Headers/X-Frame-Options",
	},
	// Each names another source or partner than the operator takes (operator
	// v0.76.0 api/operator/v1/common.go: OAuth2 and TLSConfig.Validate): a
	// client id comes from a Secret key only, and each file field excludes only
	// the secret of the same part.
	vmTypesPrefix + "api/v1.OAuth2.clientIDSecret": {
		"ClientIDSecret defines secret or configmap containing the OAuth2 client id",
		"ClientIDSecret defines the Secret key containing the OAuth2 client id",
	},
	vmTypesPrefix + "api/v1.TLSConfig.certSecretKeyRef": {
		"CertSecret defines secret reference with TLS cert by given key mutually exclusive with CASecret",
		"CertSecret defines secret reference with TLS cert by given key mutually exclusive with CertFile",
	},
	vmTypesPrefix + "api/v1.TLSConfig.keyFile": {
		"KeyFile defines path to the pre-mounted file with TLS cert key mutually exclusive with CertSecret",
		"KeyFile defines path to the pre-mounted file with TLS cert key mutually exclusive with KeySecret",
	},
	// Offers claims on vmselect, which vm-cluster refuses (validateVMCluster).
	vmTypesPrefix + "api/v1beta1.VMSelect.claimTemplates": {
		"ClaimTemplates allows adding additional VolumeClaimTemplates for StatefulSet",
		"Refused: the operator's CRD keeps nothing of a claim set here, so the API server drops it; use storage.",
	},
	// Says the Service is an additional one, and with useAsDefault the settings
	// apply to the main Service.
	vmTypesPrefix + "api/v1beta1.VMStorage.serviceSpec": {
		"ServiceSpec that will be create additional service for vmstorage",
		"ServiceSpec of an additional Service for vmstorage, or of its main Service where useAsDefault is true",
	},
	// Each names vlselect, and the settings apply to the section they are
	// written in.
	vmTypesPrefix + "api/v1.VLInsert.logFormat": {
		"LogFormat for VLSelect to be configured with. default or json",
		"LogFormat for VLInsert to be configured with. default or json",
	},
	vmTypesPrefix + "api/v1.VLInsert.logLevel": {
		"LogLevel for VLSelect to be configured with.",
		"LogLevel for VLInsert to be configured with.",
	},
	vmTypesPrefix + "api/v1.VLInsert.podMetadata": {
		"PodMetadata configures Labels and Annotations which are propagated to the VLSelect pods.",
		"PodMetadata configures Labels and Annotations which are propagated to the VLInsert pods.",
	},
	vmTypesPrefix + "api/v1.VLInsert.serviceScrapeSpec": {
		"ServiceScrapeSpec that will be added to vlselect VMServiceScrape spec",
		"ServiceScrapeSpec that will be added to vlinsert VMServiceScrape spec",
	},
	vmTypesPrefix + "api/v1.VLInsert.serviceSpec": {
		"ServiceSpec that will be added to vlselect service spec",
		"ServiceSpec that will be added to vlinsert service spec",
	},
	vmTypesPrefix + "api/v1.VLStorage.serviceScrapeSpec": {
		"ServiceScrapeSpec that will be added to vlselect VMServiceScrape spec",
		"ServiceScrapeSpec that will be added to vlstorage VMServiceScrape spec",
	},
	vmTypesPrefix + "api/v1.VLStorage.serviceSpec": {
		"ServiceSpec that will be added to vlselect service spec",
		"ServiceSpec that will be added to vlstorage service spec",
	},
	// Each calls one node, an item of a list, a slice of nodes.
	vmTypesPrefix + "api/v1.VLStorageNode.": {
		"VLStorageNode defines slice of additional vlstorage nodes",
		"VLStorageNode is one additional vlstorage node",
	},
	vmTypesPrefix + "api/v1.VTStorageNode.": {
		"VTStorageNode defines slice of additional vtstorage nodes",
		"VTStorageNode is one additional vtstorage node",
	},
	// Each names one owner of a type that several share, or one of the cases it
	// covers (operator v0.76.0 factory/build and factory/vmcluster). Each also
	// states what the operator does besides: a request load balancer's
	// serviceSpec adds its metadata to the main Service with useAsDefault unset
	// too (factory/build/defaults.go, addRequestsLoadBalancerDefaults), three
	// reloader arguments are dropped (factory/build/container.go), and the
	// storage volume is added to the StatefulSet alone, never to a DaemonSet
	// (factory/vlagent/vlagent.go).
	vmTypesPrefix + "api/v1beta1.AdditionalServiceSpec.metadata": {
		"EmbeddedObjectMetadata defines objectMeta for additional service.",
		"Metadata of the additional Service. Where useAsDefault is true, and always in a request load balancer's serviceSpec, labels and annotations added to the main Service.",
	},
	vmTypesPrefix + "api/v1beta1.CommonConfigReloaderParams.configReloaderExtraArgs": {
		"ConfigReloaderExtraArgs that will be passed to VMAuths config-reloader container for example resync-interval: \"30s\"",
		"ConfigReloaderExtraArgs that will be passed to the config-reloader container for example resync-interval: \"30s\". watched-dir, target-dir and rules-dir are skipped: the operator sets the reloader's directories itself.",
	},
	vmTypesPrefix + "api/v1beta1.StorageSpec.emptyDir": {
		"EmptyDirVolumeSource to be used by the Prometheus StatefulSets. If specified, used in place of any volumeClaimTemplate. More info: https://kubernetes.io/docs/concepts/storage/volumes/#emptydir",
		"EmptyDirVolumeSource to be used by the StatefulSet. If specified, used in place of any volumeClaimTemplate. Not used where the workload is a DaemonSet (a vl-agent with k8sCollector.enabled). More info: https://kubernetes.io/docs/concepts/storage/volumes/#emptydir",
	},
	vmTypesPrefix + "api/v1beta1.VMAuthLoadBalancer.spec": {
		"VMAuthLoadBalancerSpec defines configuration spec for VMAuth used as load-balancer for VMCluster component",
		"VMAuthLoadBalancerSpec defines configuration spec for the VMAuth used as the cluster's load balancer",
	},
	vmTypesPrefix + "api/v1beta1.VMBackup.extraEnvsFrom": {
		"ExtraEnvsFrom defines source of env variables for the application container could either be secret or configmap",
		"Sources of environment variables, a Secret or ConfigMap, for the restore container only: the backup container gets none of them.",
	},
	vmTypesPrefix + "api/v1beta1.VMBackup.volumeMounts": {
		"VolumeMounts allows configuration of additional VolumeMounts on the output Deployment definition. VolumeMounts specified will be appended to other VolumeMounts in the vmbackupmanager container, that are generated as a result of StorageSpec objects.",
		"VolumeMounts allows configuration of additional VolumeMounts of the vmbackupmanager container, appended to those generated for the storage.",
	},
	// Cut off upstream.
	esTypes + "FindName.regexp": {"Finds secrets base", "The regular expression a secret's name must match to be found."},
	// Upstream copied the access key's sentence.
	esTypes + "ScalewayProvider.secretKey": {
		"SecretKey is the non-secret part of the api key.",
		"The secret part of the API key: value holds it inline, which an environment policy that forbids explicit secrets refuses, and secretRef names a key of a Secret.",
	},
}

// crdFieldOverrides are launcher's own texts, by type and json name, for a field
// the CRD leaves without one, or that two CRD schemas describe in different
// words. An entry neither of the two needs fails the generator.
var crdFieldOverrides = map[string]string{
	vmTypes + "ArbitraryFSAccessThroughSMsConfig.deny":            "Whether scrape objects are refused access to files of the pod, such as a token or a TLS key.",
	vmTypes + "ContainerSecurityContext.allowPrivilegeEscalation": "Whether a process may gain more privileges than its parent.",
	vmTypes + "ContainerSecurityContext.capabilities":             "The Linux capabilities added to or dropped from the containers.",
	vmTypes + "ContainerSecurityContext.privileged":               "Whether the containers run privileged.",
	vmTypes + "ContainerSecurityContext.procMount":                "How /proc is mounted in the containers.",
	vmTypes + "ContainerSecurityContext.readOnlyRootFilesystem":   "Whether the root filesystem of the containers is read-only.",
	vmTypes + "EmbeddedHPA.maxReplicas":                           "The most replicas the autoscaler scales to.",
	vmTypes + "EmbeddedHPA.metrics":                               "The metrics the autoscaler scales on.",
	vmTypes + "EmbeddedHPA.minReplicas":                           "The fewest replicas the autoscaler scales to.",
	vmTypes + "ImageConfig.alt":                                   "The alternative text of the image.",
	vmTypes + "ImageConfig.href":                                  "The URL the image links to.",
	vmTypes + "ImageConfig.source":                                "The URL of the image.",
	vmTypes + "IncidentioConfig.http_config":                      "Settings of the HTTP client that sends the notification.",
	vmTypes + "LinkConfig.href":                                   "The URL of the link.",
	vmTypes + "LinkConfig.text":                                   "The text shown for the link.",
	vmTypes + "MSTeamsV2Config.http_config":                       "Settings of the HTTP client that sends the notification.",
	vmTypes + "MattermostAttachment.author_icon":                  "The URL of the icon beside the author name.",
	vmTypes + "MattermostAttachment.author_link":                  "The URL the author name links to.",
	vmTypes + "MattermostAttachment.author_name":                  "The author name shown in the attachment.",
	vmTypes + "MattermostAttachment.color":                        "The colour of the bar beside the attachment.",
	vmTypes + "MattermostAttachment.fallback":                     "The plain text shown where the attachment cannot be rendered.",
	vmTypes + "MattermostAttachment.fields":                       "Titled values shown in the attachment.",
	vmTypes + "MattermostAttachment.footer":                       "The text of the footer.",
	vmTypes + "MattermostAttachment.footer_icon":                  "The URL of the icon beside the footer.",
	vmTypes + "MattermostAttachment.image_url":                    "The URL of an image shown in the attachment.",
	vmTypes + "MattermostAttachment.pretext":                      "The text shown above the attachment.",
	vmTypes + "MattermostAttachment.text":                         "The text of the attachment.",
	vmTypes + "MattermostAttachment.thumb_url":                    "The URL of a thumbnail shown beside the text.",
	vmTypes + "MattermostAttachment.title":                        "The title of the attachment.",
	vmTypes + "MattermostAttachment.title_link":                   "The URL the title links to.",
	vmTypes + "MattermostConfig.http_config":                      "Settings of the HTTP client that sends the notification.",
	vmTypes + "MattermostConfig.priority":                         "The priority of the posted message.",
	vmTypes + "MattermostConfig.props":                            "Further properties of the posted message.",
	vmTypes + "MattermostField.short":                             "Whether the value is short enough to stand beside another.",
	vmTypes + "MattermostField.title":                             "The title of the value.",
	vmTypes + "MattermostField.value":                             "The value shown.",
	vmTypes + "MattermostPriority.persistent_notifications":       "Whether the mentioned users are notified again until they react.",
	vmTypes + "MattermostPriority.priority":                       "The priority level of the message.",
	vmTypes + "MattermostPriority.requested_ack":                  "Whether readers are asked to acknowledge the message.",
	vmTypes + "MattermostProps.card":                              "The text of the card shown with the message.",
	vmTypes + "Receiver.discord_configs":                          "Notifications sent to Discord.",
	vmTypes + "Receiver.incidentio_configs":                       "Notifications sent to incident.io.",
	vmTypes + "Receiver.jira_configs":                             "Issues opened in Jira.",
	vmTypes + "Receiver.msteams_configs":                          "Notifications sent to Microsoft Teams.",
	vmTypes + "Receiver.msteamsv2_configs":                        "Notifications sent to Microsoft Teams through a workflow webhook.",
	vmTypes + "Receiver.rocketchat_configs":                       "Notifications sent to Rocket.Chat.",
	vmTypes + "Receiver.sns_configs":                              "Notifications sent to Amazon SNS.",
	vmTypes + "Receiver.telegram_configs":                         "Notifications sent to Telegram.",
	vmTypes + "Receiver.webex_configs":                            "Notifications sent to Webex.",
	vmTypes + "RocketchatAttachmentAction.msg":                    "The message the button posts.",
	vmTypes + "RocketchatAttachmentAction.text":                   "The label of the button.",
	vmTypes + "RocketchatAttachmentAction.type":                   "The type of the action, such as button.",
	vmTypes + "RocketchatAttachmentAction.url":                    "The URL the button opens.",
	vmTypes + "RocketchatAttachmentField.short":                   "Whether the value is short enough to stand beside another.",
	vmTypes + "RocketchatAttachmentField.title":                   "The title of the value.",
	vmTypes + "RocketchatAttachmentField.value":                   "The value shown.",
	vmTypes + "RocketchatConfig.actions":                          "Buttons shown in the message.",
	vmTypes + "RocketchatConfig.api_url":                          "The URL of the Rocket.Chat server.",
	vmTypes + "RocketchatConfig.color":                            "The colour of the bar beside the message.",
	vmTypes + "RocketchatConfig.emoji":                            "The emoji used as the avatar of the sender.",
	vmTypes + "RocketchatConfig.fields":                           "Titled values shown in the message.",
	vmTypes + "RocketchatConfig.http_config":                      "Settings of the HTTP client that sends the notification.",
	vmTypes + "RocketchatConfig.icon_url":                         "The URL of the image used as the avatar of the sender.",
	vmTypes + "RocketchatConfig.image_url":                        "The URL of an image shown in the message.",
	vmTypes + "RocketchatConfig.link_names":                       "Whether names written in the message are turned into mentions.",
	vmTypes + "RocketchatConfig.short_fields":                     "Whether the values are short enough to stand beside each other.",
	vmTypes + "RocketchatConfig.text":                             "The text of the message.",
	vmTypes + "RocketchatConfig.thumb_url":                        "The URL of a thumbnail shown in the message.",
	vmTypes + "RocketchatConfig.title":                            "The title of the message.",
	vmTypes + "RocketchatConfig.title_link":                       "The URL the title links to.",
	vmTypes + "SlackAction.name":                                  "The name sent back when the action is used.",
	vmTypes + "SlackAction.style":                                 "The style of the button, such as primary or danger.",
	vmTypes + "SlackAction.text":                                  "The label of the button.",
	vmTypes + "SlackAction.type":                                  "The type of the action, such as button.",
	vmTypes + "SlackAction.url":                                   "The URL the button opens.",
	vmTypes + "SlackAction.value":                                 "The value sent back when the action is used.",
	vmTypes + "SlackConfig.callback_id":                           "The identifier sent back when an action of the message is used.",
	vmTypes + "SlackConfig.color":                                 "The colour of the bar beside the message.",
	vmTypes + "SlackConfig.fallback":                              "The plain text shown where the message cannot be rendered.",
	vmTypes + "SlackConfig.footer":                                "The text of the footer.",
	vmTypes + "SlackConfig.icon_emoji":                            "The emoji used as the icon of the sender.",
	vmTypes + "SlackConfig.icon_url":                              "The URL of the image used as the icon of the sender.",
	vmTypes + "SlackConfig.image_url":                             "The URL of an image shown in the message.",
	vmTypes + "SlackConfig.link_names":                            "Whether names written in the message are turned into mentions.",
	vmTypes + "SlackConfig.mrkdwn_in":                             "The parts of the message that are read as Slack markup.",
	vmTypes + "SlackConfig.pretext":                               "The text shown above the message.",
	vmTypes + "SlackConfig.short_fields":                          "Whether the values are short enough to stand beside each other.",
	vmTypes + "SlackConfig.text":                                  "The text of the message.",
	vmTypes + "SlackConfig.thumb_url":                             "The URL of a thumbnail shown beside the text.",
	vmTypes + "SlackConfig.title":                                 "The title of the message.",
	vmTypes + "SlackConfig.title_link":                            "The URL the title links to.",
	vmTypes + "SlackConfig.username":                              "The name the message is posted under.",
	vmTypes + "SlackConfirmationField.dismiss_text":               "The label of the button that cancels.",
	vmTypes + "SlackConfirmationField.ok_text":                    "The label of the button that confirms.",
	vmTypes + "SlackConfirmationField.text":                       "The question asked before the action runs.",
	vmTypes + "SlackConfirmationField.title":                      "The title of the confirmation dialog.",
	vmTypes + "SlackField.short":                                  "Whether the value is short enough to stand beside another.",
	vmTypes + "SlackField.title":                                  "The title of the value.",
	vmTypes + "SlackField.value":                                  "The value shown.",
	vmTypes + "StreamAggrRule.ignore_first_intervals":             "The number of intervals after a start whose output is left out.",
	vmTypes + "TargetRef.hosts":                                   "The host names routed to this target.",
	vmTypes + "VMAuthLoadBalancer.disableInsertBalancing":         "Whether the load balancer is left out of the path of insert requests.",
	vmTypes + "VMAuthLoadBalancer.disableSelectBalancing":         "Whether the load balancer is left out of the path of select requests.",
	vmTypes + "VMAuthLoadBalancer.enabled":                        "Whether the operator runs a VMAuth that balances requests over the pods of the cluster.",
	vmTypes + "VMAuthLoadBalancerSpec.componentVersion":           "The version of the load balancer's image, where the image names no tag.",
	vmTypes + "VMAuthLoadBalancerSpec.hpa":                        "Horizontal pod autoscaling of the load balancer.",
	vmTypes + "VMAuthLoadBalancerSpec.license":                    "The license of the load balancer, for enterprise features.",
	vmTypes + "VMAuthLoadBalancerSpec.logFormat":                  "The format of the load balancer's log: default or json.",
	vmTypes + "VMAuthLoadBalancerSpec.logLevel":                   "The lowest level of message the load balancer logs.",
	vmTypes + "VMAuthLoadBalancerSpec.networkPolicy":              "Network access rules of the load balancer's pods.",
	vmTypes + "VMAuthLoadBalancerSpec.podDisruptionBudget":        "The PodDisruptionBudget the operator creates for the load balancer's pods.",
	vmTypes + "VMAuthLoadBalancerSpec.podMetadata":                "Labels and annotations added to the load balancer's pods.",
	vmTypes + "VMAuthLoadBalancerSpec.rollingUpdate":              "Settings of a rolling update of the load balancer's pods.",
	vmTypes + "VMAuthLoadBalancerSpec.serviceScrapeSpec":          "Settings of the VMServiceScrape the operator creates for the load balancer.",
	vmTypes + "VMAuthLoadBalancerSpec.serviceSpec":                "Settings of the load balancer's Service; the operator applies them to its main Service whether or not useAsDefault is true.",
	vmTypes + "VMAuthLoadBalancerSpec.updateStrategy":             "How the load balancer's pods are replaced on an update.",
	vmTypes + "VMBackup.extraEnvs":                                "Further environment variables of the backup container.",
	vmTypes + "VMClusterSpec.vminsert":                            "The vminsert nodes, which take written data and spread it over the storage nodes.",
	vmTypes + "VMClusterSpec.vmstorage":                           "The vmstorage nodes, which store the data.",
	vmTypes + "VMScrapeParams.no_stale_markers":                   "Whether no staleness marker is written when a series disappears.",
	vmTypes + "VMScrapeParams.scrape_align_interval":              "The interval the scrape times of the target are aligned to.",
	vmTypes + "VMScrapeParams.scrape_offset":                      "The offset of the scrape time within each interval.",
	vmTypes + "VMScrapeParams.stream_parse":                       "Whether a response is parsed while it is read, which saves memory for a large target.",
	vmTypes + "VMUserIPFilters.allow_list":                        "The addresses and ranges allowed to send requests.",
	vmTypes + "VMUserIPFilters.deny_list":                         "The addresses and ranges refused.",
	vmTypes + "WechatConfig.agent_id":                             "The ID of the WeChat Work application that sends the message.",
	vmTypes + "WechatConfig.message_type":                         "The type of the message, such as text or markdown.",
	vmTypes + "WechatConfig.to_party":                             "The departments that receive the message.",
	vmTypes + "WechatConfig.to_tag":                               "The tags whose members receive the message.",
	vmTypes + "WechatConfig.to_user":                              "The users that receive the message.",

	"github.com/cert-manager/cert-manager/pkg/apis/acme/v1.ACMEIssuerDNS01ProviderAcmeDNS.host":                 "The address of the ACME-DNS server.",
	"github.com/cert-manager/cert-manager/pkg/apis/acme/v1.ACMEIssuerDNS01ProviderAkamai.serviceConsumerDomain": "The host of the Akamai API client.",
	"github.com/cert-manager/cert-manager/pkg/apis/acme/v1.ACMEIssuerDNS01ProviderCloudDNS.project":             "The Google Cloud project the DNS zone is in.",

	"github.com/cilium/cilium/pkg/labels.Label.key":                                 "The key of the label.",
	"github.com/cilium/cilium/pkg/labels.Label.value":                               "The value of the label.",
	"github.com/cilium/cilium/pkg/policy/api.K8sServiceNamespace.namespace":         "The namespace of the Service.",
	"github.com/cilium/cilium/pkg/policy/api.K8sServiceNamespace.serviceName":       "The name of the Service.",
	"github.com/cilium/cilium/pkg/policy/api.K8sServiceSelectorNamespace.namespace": "The namespace of the selected Services.",

	"github.com/cilium/cilium/pkg/k8s/apis/cilium.io/v2.CiliumLoadBalancerIPPoolIPBlock.cidr":  "The block as a CIDR, written instead of start and stop.",
	"github.com/cilium/cilium/pkg/k8s/apis/cilium.io/v2.CiliumLoadBalancerIPPoolIPBlock.start": "The first address of the block, written instead of cidr.",
	"github.com/cilium/cilium/pkg/k8s/apis/cilium.io/v2.CiliumLoadBalancerIPPoolIPBlock.stop":  "The last address of the range that starts at start.",
	"go.universe.tf/metallb/api/v1beta1.CommunitySpec.communities":                             "The aliases this object defines, each a name for one BGP community value.",

	esTypes + "BarbicanProvider.authURL":                              "The URL of the OpenStack Identity (Keystone) service that authenticates the store.",
	esTypes + "BarbicanProvider.domainName":                           "The OpenStack domain of the project.",
	esTypes + "BarbicanProvider.region":                               "The OpenStack region of the Barbican service.",
	esTypes + "BarbicanProvider.tenantName":                           "The OpenStack project (tenant) the secrets belong to.",
	esTypes + "BarbicanProviderAppCredIDRef.value":                    "The application credential ID, written here instead of read from a Secret.",
	esTypes + "BarbicanProviderUsernameRef.value":                     "The username, written here instead of read from a Secret.",
	esTypes + "BeyondtrustServer.apiUrl":                              "The URL of the BeyondTrust Password Safe API, such as https://example.com:443/beyondtrust/api/public/V3.",
	esTypes + "BeyondtrustServer.apiVersion":                          "The version of the BeyondTrust API; 3.1 is recommended, and 3.0 is used when unset.",
	esTypes + "BeyondtrustServer.verifyCA":                            "Whether to verify the certificate authority of the server; false is insecure.",
	esTypes + "BitwardenSecretsManagerProvider.apiURL":                "The URL of the Bitwarden API.",
	esTypes + "BitwardenSecretsManagerProvider.bitwardenServerSDKURL": "The URL of the Bitwarden SDK server the operator calls.",
	esTypes + "BitwardenSecretsManagerProvider.identityURL":           "The URL of the Bitwarden identity service.",
	esTypes + "ExternalSecretMetadata.annotations":                    "Annotations set on the ExternalSecret created in each namespace.",
	esTypes + "ExternalSecretMetadata.labels":                         "Labels set on the ExternalSecret created in each namespace.",
	esTypes + "ExternalSecretTemplate.data":                           "The keys of the written Secret, each with the template of its value.",
	esTypes + "ExternalSecretTemplate.templateFrom":                   "Further templates of the written Secret, from a ConfigMap, a Secret or the text given here.",
	esTypes + "ExternalSecretTemplate.type":                           "The type of the written Secret.",
	esTypes + "ExternalSecretTemplateMetadata.annotations":            "Annotations set on the written object.",
	esTypes + "ExternalSecretTemplateMetadata.finalizers":             "Finalizers set on the written object.",
	esTypes + "ExternalSecretTemplateMetadata.labels":                 "Labels set on the written object.",
	esTypes + "FakeProvider.data":                                     "The values the fake provider serves.",
	esTypes + "FakeProviderData.key":                                  "The key the value is read under.",
	esTypes + "FakeProviderData.value":                                "The value the fake provider returns, written here as it is.",
	esTypes + "FakeProviderData.version":                              "The version of the value.",
	esTypes + "IBMAuthContainerAuth.iamEndpoint":                      "The URL of the IBM Cloud IAM service a token is obtained from.",
	esTypes + "KeeperSecurityProvider.folderID":                       "The ID of the Keeper folder of the records.",
	esTypes + "KeeperSecurityProvider.getByTitleFallback":             "Whether a record may also be looked up by its title.",
	esTypes + "OvhClientMTLS.caBundle":                                "A base64-encoded PEM bundle of certificate authorities the server certificate is verified against.",
	esTypes + "PreviderProvider.baseUri":                              "The base URL of the Previder API.",
	esTypes + "SecretStoreRetrySettings.maxRetries":                   "How many times a failed request to the provider is retried.",
	esTypes + "SecretStoreRetrySettings.retryInterval":                "How long to wait between retries, a duration such as 10s.",
	esTypes + "SenhaseguraAuth.clientId":                              "The client ID the store authenticates to senhasegura with.",
	esTypes + "Tag.key":                                               "The key of the session tag.",
	esTypes + "Tag.value":                                             "The value of the session tag.",
	esTypes + "TemplateFrom.literal":                                  "Template text written here.",

	cnpgTypes + "DatabaseRoleRef.name":               "The name of the PostgreSQL role that owns the tablespace.",
	cnpgTypes + "EmbeddedObjectMetadata.annotations": "Annotations set on every object the operator creates for the Cluster.",
	cnpgTypes + "EmbeddedObjectMetadata.labels":      "Labels set on every object the operator creates for the Cluster.",

	// The CRDs of the mariadb-operator leave its copies of the pod types bare.
	mdbTypes + "CSIVolumeSource.driver":                                          "The name of the CSI driver that handles the volume.",
	mdbTypes + "CSIVolumeSource.fsType":                                          "The type of the filesystem to mount, such as ext4.",
	mdbTypes + "CSIVolumeSource.readOnly":                                        "Whether the volume is mounted read-only.",
	mdbTypes + "CSIVolumeSource.volumeAttributes":                                "Properties of the volume passed to the CSI driver.",
	mdbTypes + "ConfigMapKeySelector.key":                                        "The key of the ConfigMap to read.",
	mdbTypes + "EmptyDirVolumeSource.sizeLimit":                                  "The most local storage the emptyDir volume may use.",
	mdbTypes + "HostPathVolumeSource.path":                                       "The path of the file or directory on the host.",
	mdbTypes + "HostPathVolumeSource.type":                                       "The kind of entry expected at the path, such as Directory; when empty, nothing is checked.",
	mdbTypes + "LabelSelector.matchExpressions":                                  "Requirements on labels; all of them have to hold.",
	mdbTypes + "LabelSelector.matchLabels":                                       "Labels an object has to carry, each with this value.",
	mdbTypes + "LabelSelectorRequirement.key":                                    "The label key the requirement is about.",
	mdbTypes + "LabelSelectorRequirement.values":                                 "The values the operator compares with: one or more for In and NotIn, none for Exists and DoesNotExist.",
	mdbTypes + "LocalObjectReference.name":                                       "The name of the referenced object, in the same namespace.",
	mdbTypes + "NFSVolumeSource.path":                                            "The path the NFS server exports.",
	mdbTypes + "NFSVolumeSource.readOnly":                                        "Whether the export is mounted read-only.",
	mdbTypes + "NFSVolumeSource.server":                                          "The host name or IP address of the NFS server.",
	mdbTypes + "NodeAffinity.preferredDuringSchedulingIgnoredDuringExecution":    "Node requirements the scheduler tries to meet, each with a weight.",
	mdbTypes + "NodeSelector.nodeSelectorTerms":                                  "Node selector terms; a node has to match one of them.",
	mdbTypes + "NodeSelectorRequirement.key":                                     "The label or field key the requirement is about.",
	mdbTypes + "NodeSelectorRequirement.values":                                  "The values the operator compares with. In matchExpressions: one or more for In and NotIn, none for Exists and DoesNotExist, one integer for Gt and Lt. In matchFields: exactly one, for In and NotIn.",
	mdbTypes + "NodeSelectorTerm.matchExpressions":                               "Requirements on the labels of a node.",
	mdbTypes + "NodeSelectorTerm.matchFields":                                    "Requirements on the fields of a node.",
	mdbTypes + "ObjectReference.name":                                            "The name of the referenced object.",
	mdbTypes + "ObjectReference.namespace":                                       "The namespace of the referenced object.",
	mdbTypes + "PersistentVolumeClaimSpec.accessModes":                           "The access modes the claim asks of its volume.",
	mdbTypes + "PersistentVolumeClaimSpec.storageClassName":                      "The name of the StorageClass the claim asks for.",
	mdbTypes + "PersistentVolumeClaimVolumeSource.claimName":                     "The name of a PersistentVolumeClaim in the same namespace.",
	mdbTypes + "PersistentVolumeClaimVolumeSource.readOnly":                      "Whether the claim is mounted read-only.",
	mdbTypes + "PodAffinityTerm.topologyKey":                                     "The node label that defines the domain the term applies within.",
	mdbTypes + "PodAntiAffinity.preferredDuringSchedulingIgnoredDuringExecution": "Anti-affinity terms the scheduler tries to meet, each with a weight.",
	mdbTypes + "PodAntiAffinity.requiredDuringSchedulingIgnoredDuringExecution":  "Anti-affinity terms a node has to meet for the pod to be scheduled on it.",
	mdbTypes + "PodSecurityContext.fsGroup":                                      "A group ID added to the processes of the containers; volumes of a type that supports it are owned by it too.",
	mdbTypes + "PodSecurityContext.runAsGroup":                                   "The default group ID of the container processes; a container's securityContext overrides it.",
	mdbTypes + "PodSecurityContext.runAsNonRoot":                                 "Whether containers have to run as a user other than root by default; a container's securityContext overrides it.",
	mdbTypes + "PodSecurityContext.runAsUser":                                    "The default user ID of the container processes; a container's securityContext overrides it.",
	mdbTypes + "PodSecurityContext.supplementalGroups":                           "Further group IDs added to the processes of the containers.",
	mdbTypes + "PreferredSchedulingTerm.weight":                                  "The weight of the term, from 1 to 100.",
	mdbTypes + "SecretKeySelector.key":                                           "The key of the Secret to read.",
	mdbTypes + "SecurityContext.allowPrivilegeEscalation":                        "Whether a process may gain more privileges than its parent.",
	mdbTypes + "SecurityContext.privileged":                                      "Whether the container runs privileged.",
	mdbTypes + "SecurityContext.readOnlyRootFilesystem":                          "Whether the root filesystem of the container is read-only.",
	mdbTypes + "SecurityContext.runAsGroup":                                      "The group ID the process of the container runs as.",
	mdbTypes + "SecurityContext.runAsNonRoot":                                    "Whether the container has to run as a user other than root.",
	mdbTypes + "SecurityContext.runAsUser":                                       "The user ID the process of the container runs as.",
	mdbTypes + "WeightedPodAffinityTerm.weight":                                  "The weight of the term, from 1 to 100.",
	mdbTypes + "ConfigMapVolumeSource.defaultMode":                               "The permission bits of the files in the volume.",
	mdbTypes + "EnvFromSource.prefix":                                            "A prefix added to the name of each variable taken from the source.",
	mdbTypes + "EnvVar.value":                                                    "The value of the variable, written here instead of read through valueFrom.",
	mdbTypes + "ExecAction.command":                                              "The command run in the container, not through a shell; exit status 0 is success.",
	mdbTypes + "HTTPGetAction.host":                                              "The host name to connect to; the pod's IP address when unset.",
	mdbTypes + "HTTPGetAction.path":                                              "The path of the HTTP request.",
	mdbTypes + "HTTPGetAction.port":                                              "The port to connect to, as a number or the name of a container port.",
	mdbTypes + "MariaDBVolume.name":                                              "The name of the volume, which a volume mount refers to.",
	mdbTypes + "ObjectFieldSelector.apiVersion":                                  "The API version fieldPath is written in.",
	mdbTypes + "ObjectFieldSelector.fieldPath":                                   "The field of the pod to read, such as metadata.name.",
	mdbTypes + "Probe.failureThreshold":                                          "How many times in a row the probe has to fail to count as failed.",
	mdbTypes + "Probe.initialDelaySeconds":                                       "Seconds after the container starts before the first probe.",
	mdbTypes + "Probe.periodSeconds":                                             "Seconds between two probes.",
	mdbTypes + "Probe.successThreshold":                                          "How many times in a row the probe has to succeed to count as successful.",
	mdbTypes + "Probe.timeoutSeconds":                                            "Seconds after which a probe that has not answered counts as failed.",
	mdbTypes + "SecretVolumeSource.defaultMode":                                  "The permission bits of the files in the volume.",
	mdbTypes + "SecretVolumeSource.secretName":                                   "The name of the Secret, in the same namespace, whose keys become the files.",
	mdbTypes + "ServicePort.name":                                                "The name of the additional port.",
	mdbTypes + "ServicePort.port":                                                "The number of the additional port.",
	mdbTypes + "SleepAction.seconds":                                             "How long the hook sleeps, in seconds.",
	mdbTypes + "TCPSocketAction.host":                                            "The host name to connect to; the pod's IP address when unset.",
	mdbTypes + "TCPSocketAction.port":                                            "The port to connect to, as a number or the name of a container port.",
	mdbTypes + "TopologySpreadConstraint.matchLabelKeys":                         "Keys of pod labels whose values, read from the new pod, narrow the pods counted.",
	mdbTypes + "TopologySpreadConstraint.maxSkew":                                "How far the count of matching pods in a domain may exceed the lowest count of any eligible domain.",
	mdbTypes + "TopologySpreadConstraint.minDomains":                             "With fewer eligible domains than this, the lowest count is taken as 0; only with DoNotSchedule.",
	mdbTypes + "TopologySpreadConstraint.topologyKey":                            "The node label whose values are the domains the pods are spread over.",
	mdbTypes + "TopologySpreadConstraint.whenUnsatisfiable":                      "What maxSkew does: DoNotSchedule bars a node that would exceed it, ScheduleAnyway only ranks nodes.",
	mdbTypes + "VolumeMount.mountPath":                                           "The path in the container the volume is mounted at.",
	mdbTypes + "VolumeMount.readOnly":                                            "Whether the volume is mounted read-only.",
	mdbTypes + "VolumeMount.subPath":                                             "A path within the volume to mount instead of its root.",

	"sigs.k8s.io/gateway-api/apis/v1.Fraction.numerator":   "The numerator of the fraction: 0 or more, and no greater than the denominator.",
	"sigs.k8s.io/gateway-api/apis/v1.Fraction.denominator": "The denominator of the fraction: 1 or more, 100 when unset.",
}

// crdFieldReading is what the CRDs say of one field, each distinct answer with
// the first path that gave it.
type crdFieldReading struct {
	docs, sets map[string]string
}

type crdFieldReader struct {
	t *testing.T
	// found is by type and then json name, "" being the type as a list item.
	found map[string]map[string]*crdFieldReading
	// setPaths, for a VictoriaMetrics row, gathers the paths of the row's CRD
	// that have a fixed set; nil for another row.
	setPaths map[string]bool
	// component is the row's, which starts each path walk is given.
	component string
}

// isVMType says typ, or what it is a pointer, list or map of, is a type of the
// VictoriaMetrics operator.
func isVMType(typ reflect.Type) bool {
	for typ.Kind() == reflect.Pointer || typ.Kind() == reflect.Slice || typ.Kind() == reflect.Map {
		typ = typ.Elem()
	}
	return strings.HasPrefix(typ.PkgPath(), vmTypesPrefix)
}

// unread records the fields of the VictoriaMetrics type typ, and of those below
// it, that sit at a node the CRD leaves open: they have no text from there, so
// one the CRD gives nowhere else comes from crdFieldOverrides.
func (r crdFieldReader) unread(typ reflect.Type) {
	for typ.Kind() == reflect.Pointer || typ.Kind() == reflect.Slice || typ.Kind() == reflect.Map {
		typ = typ.Elem()
	}
	if typ.Kind() != reflect.Struct {
		return
	}
	eachJSONField(typ, func(owner reflect.Type, name string, f reflect.StructField) {
		if !describesItself(owner) {
			r.at(owner, name)
		}
		if isVMType(f.Type) {
			r.unread(f.Type)
		}
	})
}

func (r crdFieldReader) at(typ reflect.Type, name string) *crdFieldReading {
	key := crdTypeKey(typ)
	if r.found[key] == nil {
		r.found[key] = map[string]*crdFieldReading{}
	}
	if r.found[key][name] == nil {
		r.found[key][name] = &crdFieldReading{docs: map[string]string{}, sets: map[string]string{}}
	}
	return r.found[key][name]
}

func record(seen map[string]string, value, path string) {
	if _, ok := seen[value]; !ok {
		seen[value] = path
	}
}

// walk reads node, the CRD schema of a value of the type typ found at path, at
// every depth. A type with a SwaggerDoc is not recorded: it describes itself.
func (r crdFieldReader) walk(typ reflect.Type, node apiextensionsv1.JSONSchemaProps, path string, sets bool) {
	typ = baseType(typ)
	switch {
	case freeJSON(typ):
	case isVMType(typ) && len(node.Properties) == 0 && node.Items == nil && node.AdditionalProperties == nil:
		r.unread(typ)
	case typ.Kind() == reflect.Slice && node.Items != nil && node.Items.Schema != nil:
		elem, item := baseType(typ.Elem()), *node.Items.Schema
		if elem.Kind() == reflect.Struct && !describesItself(elem) && item.Description != "" {
			record(r.at(elem, "").docs, crdText(item.Description), path+"[]")
		}
		r.walk(elem, item, path+"[]", sets)
	case typ.Kind() == reflect.Map && node.AdditionalProperties != nil && node.AdditionalProperties.Schema != nil:
		r.walk(typ.Elem(), *node.AdditionalProperties.Schema, path+".*", sets)
	// A type the CRD describes is compared even where the CRD names no field of
	// it; one that describes itself is read only where there is something below.
	case typ.Kind() == reflect.Struct && (len(node.Properties) > 0 || !describesItself(typ)):
		named := map[string]bool{}
		eachJSONField(typ, func(owner reflect.Type, name string, f reflect.StructField) {
			child, ok := node.Properties[name]
			at := path + "." + name
			if !ok {
				// A VictoriaMetrics CRD leaves a node open to fields it does
				// not name; such a field is one of those without a text.
				if isVMType(owner) && node.XPreserveUnknownFields != nil && *node.XPreserveUnknownFields {
					r.at(owner, name)
					r.unread(f.Type)
					return
				}
				if !describesItself(owner) {
					r.t.Errorf("the CRD does not name %s", at)
				}
				return
			}
			named[name] = true
			if r.setPaths != nil && r.set(child) != "" {
				r.setPaths[strings.TrimPrefix(at, r.component+".")] = true
			}
			if !describesItself(owner) {
				reading := r.at(owner, name)
				record(reading.docs, crdText(child.Description), at)
				if sets {
					record(reading.sets, r.set(child), at)
				}
			}
			r.walk(f.Type, child, at, sets)
		})
		// The CRD is the list of fields that does not come from the type the
		// schema is derived from.
		for name := range node.Properties {
			if !named[name] {
				r.t.Errorf("the type %s has no field for %s.%s", typ, path, name)
			}
		}
	}
}

// set is the enum of node, or of its items, as a Go list of literals; "" where
// there is none.
func (r crdFieldReader) set(node apiextensionsv1.JSONSchemaProps) string {
	if len(node.Enum) == 0 && node.Items != nil && node.Items.Schema != nil {
		node = *node.Items.Schema
	}
	var literals []string
	for _, raw := range node.Enum {
		var value any
		if err := json.Unmarshal(raw.Raw, &value); err != nil {
			r.t.Fatalf("read the enum member %s: %v", raw.Raw, err)
		}
		switch v := value.(type) {
		case string:
			literals = append(literals, strconv.Quote(v))
		case float64:
			literals = append(literals, strconv.Itoa(int(v)))
		default:
			r.t.Fatalf("an enum member that is neither a string nor a number: %s", raw.Raw)
		}
	}
	return strings.Join(literals, ", ")
}

func describesItself(typ reflect.Type) bool {
	_, ok := reflect.Zero(typ).Interface().(interface{ SwaggerDoc() map[string]string })
	return ok && !promotedSwaggerDoc[typ]
}

// crdText is a CRD description as a schema states it. "PKCS#12", and that term (allow-ref)
// alone, loses its "#": TestBuiltinDescriptionsCarryNoIssueNumber (registry
// package) refuses a number behind one, which reads as an issue.
func crdText(doc string) string {
	doc = strings.ReplaceAll(doc, "PKCS#12", "PKCS12") // allow-ref: a format's name
	return shortDescription(strings.Join(strings.Fields(doc), " "))
}

// crdTables is the generated file for what the CRDs of rows say.
func crdTables(t *testing.T) []byte {
	t.Helper()
	reader := crdFieldReader{t: t, found: map[string]map[string]*crdFieldReading{}}
	var paths strings.Builder
	for _, row := range crdFieldRows() {
		crd, version := rowCRD(t, row)
		at := slices.IndexFunc(crd.Spec.Versions, func(v apiextensionsv1.CustomResourceDefinitionVersion) bool { return v.Name == version })
		if at < 0 {
			t.Fatalf("the CRD of %s serves no %s", row.component, version)
		}
		node, path := crd.Spec.Versions[at].Schema.OpenAPIV3Schema.Properties["spec"], row.component
		if row.under != "" {
			node, path = node.Properties[row.under], path+"."+row.under
		}
		reader.component, reader.setPaths = row.component, nil
		if row.sets && isVMType(row.typ) {
			reader.setPaths = map[string]bool{}
		}
		reader.walk(row.typ, node, path, row.sets)
		if len(reader.setPaths) > 0 {
			fmt.Fprintf(&paths, "%q: {\n", row.component)
			for _, at := range slices.Sorted(maps.Keys(reader.setPaths)) {
				fmt.Fprintf(&paths, "%q,\n", at)
			}
			paths.WriteString("},\n")
		}
	}

	used, borrowed := map[string]bool{}, map[string]bool{}
	var docs, sets strings.Builder
	for _, key := range slices.Sorted(maps.Keys(reader.found)) {
		var typeDocs, typeSets []string
		for _, name := range slices.Sorted(maps.Keys(reader.found[key])) {
			reading := reader.found[key][name]
			field := key + "." + name
			doc, ok := oneReading(reading.docs)
			if donor, has := crdFieldBorrowed[key]; has && len(reading.docs) == 0 {
				borrowed[key] = true
				if from := reader.found[donor][name]; from != nil {
					doc, ok = oneReading(from.docs)
					if c, has := crdFieldCorrections[donor+"."+name]; has {
						doc = c.is
					}
				}
			}
			if c, has := crdFieldCorrections[field]; has {
				used[field] = true
				if doc != c.was {
					t.Errorf("crdFieldCorrections corrects %q of %s, and the CRDs say %s", c.was, field, readings(reading.docs))
				}
				doc = c.is
			}
			if override, has := crdFieldOverrides[field]; has {
				used[field] = true
				if ok && doc != "" {
					t.Errorf("crdFieldOverrides names %s, which the CRDs describe in one text: remove it", field)
				}
				doc, ok = override, true
			}
			if !ok || doc == "" {
				t.Errorf("%s has no one description, add it to crdFieldOverrides; the CRDs say %s", field, readings(reading.docs))
			}
			typeDocs = append(typeDocs, strconv.Quote(name)+": "+strconv.Quote(doc)+",\n")
			set, ok := oneReading(reading.sets)
			switch {
			case len(reading.sets) > 0 && !ok:
				t.Errorf("%s has two fixed sets: %s", field, readings(reading.sets))
			case set != "":
				entry := strconv.Quote(name) + ": {" + set + "},\n"
				if strings.Contains(set, `"harbor"`) { // allow-term:harbor
					entry = "// allow-term:harbor, a value the API takes.\n" + entry
				}
				typeSets = append(typeSets, entry)
			}
		}
		fmt.Fprintf(&docs, "%q: {\n%s},\n", key, strings.Join(typeDocs, ""))
		if len(typeSets) > 0 {
			fmt.Fprintf(&sets, "%q: {\n%s},\n", key, strings.Join(typeSets, ""))
		}
	}
	for _, key := range slices.Sorted(maps.Keys(crdFieldBorrowed)) {
		if !borrowed[key] {
			t.Errorf("crdFieldBorrowed names %s, which has no field without a text", key)
		}
	}
	for _, field := range slices.Sorted(maps.Keys(crdFieldOverrides)) {
		if !used[field] {
			t.Errorf("crdFieldOverrides names %s, which no row reaches", field)
		}
	}
	for _, field := range slices.Sorted(maps.Keys(crdFieldCorrections)) {
		if !used[field] {
			t.Errorf("crdFieldCorrections names %s, which no row reaches", field)
		}
	}

	source := "// Code generated by TestCRDFields_AreGenerated with " + crdFieldsUpdate + "=1. DO NOT EDIT.\n\n" +
		"package components\n\n" +
		"// crdDescriptions are the CRDs' descriptions of the fields of the Go types that\n" +
		"// describe nothing themselves, by import path and type name, then json name; \"\"\n" +
		"// describes the type as the item of a list.\n" +
		"var crdDescriptions = map[string]map[string]string{\n" + docs.String() + "}\n\n" +
		"// crdFieldSets are the CRDs' enums of those fields, keyed the same way.\n" +
		"var crdFieldSets = map[string]map[string][]any{\n" + sets.String() + "}\n\n" +
		"// crdSetPaths are, by VictoriaMetrics kind, the paths below its spec at which\n" +
		"// its CRD has an enum, dotted json names with \"[]\" after a list and \".*\" after\n" +
		"// a map.\n" +
		"var crdSetPaths = map[string][]string{\n" + paths.String() + "}\n"
	formatted, err := format.Source([]byte(source))
	if err != nil {
		t.Fatalf("format %s: %v", crdFieldsFile, err)
	}
	return formatted
}

func oneReading(seen map[string]string) (string, bool) {
	for value := range seen {
		return value, len(seen) == 1
	}
	return "", false
}

func readings(seen map[string]string) string {
	var out []string
	for _, value := range slices.Sorted(maps.Keys(seen)) {
		out = append(out, fmt.Sprintf("%q at %s", value, seen[value]))
	}
	return strings.Join(out, "; ")
}

func TestCRDFields_AreGenerated(t *testing.T) {
	t.Parallel()
	update := os.Getenv(crdFieldsUpdate) == "1"
	if update && os.Getenv("CI") != "" {
		t.Fatalf("%s=1 rewrites %s and compares nothing; it is refused where CI is set", crdFieldsUpdate, crdFieldsFile)
	}
	want := crdTables(t)
	if t.Failed() {
		return
	}
	if update {
		if err := os.WriteFile(crdFieldsFile, want, 0o644); err != nil {
			t.Fatalf("write %s: %v", crdFieldsFile, err)
		}
		return
	}
	got, err := os.ReadFile(crdFieldsFile)
	if err != nil {
		t.Fatalf("read %s: %v", crdFieldsFile, err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s is not what the CRDs give; regenerate with %s=1", crdFieldsFile, crdFieldsUpdate)
	}
}

// helmActionSchema publishes every field the HelmRelease CRD names below an
// action, with its description.
func TestHelmActionSchema_DescribesEveryField(t *testing.T) {
	var walk func(path string, node oam.PropertySchema)
	walk = func(path string, node oam.PropertySchema) {
		for name, field := range node.Properties {
			if field.Description == "" {
				t.Errorf("%s.%s has no description", path, name)
			}
			walk(path+"."+name, field)
		}
		if node.Items != nil {
			walk(path+"[]", *node.Items)
		}
	}
	for key := range helmActionTypes {
		walk(key, helmActionSchema(key, ""))
	}
}
