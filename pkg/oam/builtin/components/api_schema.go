package components

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"unicode"

	cnpgv1 "github.com/cloudnative-pg/cloudnative-pg/api/v1"
	barmanv1 "github.com/cloudnative-pg/plugin-barman-cloud/api/v1"
	fluxoperatorv1 "github.com/controlplaneio-fluxcd/flux-operator/api/v1"
	esv1 "github.com/external-secrets/external-secrets/apis/externalsecrets/v1"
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
	vmv1 "github.com/go-kure/kure/pkg/kubernetes/victoriametrics/api/v1"
	vmv1alpha1 "github.com/go-kure/kure/pkg/kubernetes/victoriametrics/api/v1alpha1"
	vmv1beta1 "github.com/go-kure/kure/pkg/kubernetes/victoriametrics/api/v1beta1"
	mdbv1 "github.com/mariadb-operator/mariadb-operator/v26/api/v1alpha1"
	monitoringv1 "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1"
	garagev1beta1 "github.com/rajsinghtech/garage-operator/api/v1beta1"
	metallbv1beta1 "go.universe.tf/metallb/api/v1beta1"
	metallbv1beta2 "go.universe.tf/metallb/api/v1beta2"
	admissionregistrationv1 "k8s.io/api/admissionregistration/v1"
	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	networkingv1 "k8s.io/api/networking/v1"
	nodev1 "k8s.io/api/node/v1"
	policyv1 "k8s.io/api/policy/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	schedulingv1 "k8s.io/api/scheduling/v1"
	storagev1 "k8s.io/api/storage/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"
	apiregistrationv1 "k8s.io/kube-aggregator/pkg/apis/apiregistration/v1"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/go-kure/launcher/pkg/oam"
)

// This file derives the property schema of a Kubernetes API type from the type
// itself (go-kure/launcher#1946): the field names and value types from its json
// tags, the descriptions from its SwaggerDoc. A type with no SwaggerDoc, as a
// Gateway API or a Flux type, takes its descriptions, and where they are
// published its fixed sets, from its CRD (crdDescriptions, crdFieldSets). What
// launcher adds to a type is stated here (the fixed value sets) or by the schema
// that holds the fields (the fields a kind refuses, the feature gates).
//
// Every object is open: the strict decode stays the one check on which keys a
// document may write, in any spelling it reads. The derivation requires no
// field; withAPIDepth marks those a kind's API requires (apiRequired,
// nestedRequiredPaths).
//
// The types of the VictoriaMetrics operator are the base library's: their CRDs
// leave many nodes open, so a kind of theirs publishes no set but its CRD's
// beyond those it declares (crdSetPaths), and no required mark but those of
// nestedRequiredPaths.

// vmTypesPrefix starts the package path of each VictoriaMetrics API type.
const vmTypesPrefix = "github.com/go-kure/kure/pkg/kubernetes/victoriametrics/"

// descriptionCap is the most bytes a published description holds.
const descriptionCap = 400

// apiFieldsCalls counts the calls of apiFields, so that a test can tell that a
// cached schema is not derived again.
var apiFieldsCalls atomic.Uint64

// apiSchema is the schema of a value of the API type typ, described by desc.
func apiSchema(typ reflect.Type, desc string) oam.PropertySchema {
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	s := oam.PropertySchema{Description: desc, GoValue: true}
	switch typ {
	case reflect.TypeFor[resource.Quantity]():
		s.Types = []oam.PropertyType{oam.PropertyTypeString, oam.PropertyTypeNumber}
		return s
	case reflect.TypeFor[intstr.IntOrString]():
		s.Types = []oam.PropertyType{oam.PropertyTypeInteger, oam.PropertyTypeString}
		return s
	case reflect.TypeFor[metav1.Time](), reflect.TypeFor[metav1.Duration]():
		s.Type = oam.PropertyTypeString
		return s
	case reflect.TypeFor[metav1.ObjectMeta]():
		return apiMetadata(desc)
	// The VictoriaMetrics types that read more forms than their kind says
	// (TestVMKinds_SelfDecodedTypesAreStated holds the list to the types).
	case reflect.TypeFor[vmv1beta1.BytesString]():
		s.Types = []oam.PropertyType{oam.PropertyTypeString, oam.PropertyTypeInteger}
		return s
	case reflect.TypeFor[vmv1beta1.StringOrArray]():
		s.Types = []oam.PropertyType{oam.PropertyTypeString, oam.PropertyTypeArray}
		s.Items = &oam.PropertySchema{Type: oam.PropertyTypeString, Description: "One entry of the list.", GoValue: true}
		return s
	// The decode takes a string only where its content is a JSON list of
	// strings, which the operator's words for these fields do not say.
	case reflect.TypeFor[vmv1.FieldsListString]():
		s.Type = oam.PropertyTypeString
		s.Description = strings.TrimSpace("A JSON list of strings, written as a string. " + desc)
		return s
	}
	switch typ.Kind() {
	case reflect.Struct:
		s.Type, s.AdditionalProperties = oam.PropertyTypeObject, true
		s.Properties = apiFields(typ)
	case reflect.Slice:
		// Bytes are written as a base64 string, and the decode takes a list of
		// numbers as well (encoding/json).
		if typ.Elem().Kind() == reflect.Uint8 {
			s.Types = []oam.PropertyType{oam.PropertyTypeString, oam.PropertyTypeArray}
			s.Items = &oam.PropertySchema{Type: oam.PropertyTypeInteger, Description: "One byte.", GoValue: true}
			return s
		}
		s.Type = oam.PropertyTypeArray
		items := apiSchema(typ.Elem(), apiElementDoc(typ.Elem(), "One entry of the list."))
		s.Items = &items
	case reflect.Map:
		s.Type = oam.PropertyTypeObject
		value := apiSchema(typ.Elem(), apiElementDoc(typ.Elem(), "The value of one key."))
		s.AdditionalPropertiesSchema = &value
	case reflect.String:
		s.Type = oam.PropertyTypeString
	case reflect.Bool:
		s.Type = oam.PropertyTypeBoolean
	case reflect.Int, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Uint8, reflect.Uint32, reflect.Uint64:
		s.Type = oam.PropertyTypeInteger
	default:
		// No field of a published type is of another kind: the node declares no
		// type, and TestComponentSchemas_FullDepth fails on it.
	}
	return s
}

// apiFields are the schemas of the fields of the struct type typ, by json name,
// an embedded struct's fields among them.
func apiFields(typ reflect.Type) map[string]oam.PropertySchema {
	apiFieldsCalls.Add(1)
	docs := swaggerDoc(typ)
	fields := map[string]oam.PropertySchema{}
	for f := range typ.Fields() {
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		switch {
		case name == "" && f.Anonymous:
			// Cilium's endpoint selector embeds a pointer.
			maps.Copy(fields, apiFields(baseType(f.Type)))
		// The cluster writes a claim's status: what a claim template authors
		// there is carried into the object and not checked, so no field of it
		// is published.
		case f.Type == reflect.TypeFor[corev1.PersistentVolumeClaimStatus]():
		// The VictoriaMetrics operator's vpa is held as the JSON written, and its
		// CRDs say object: an open object, with nothing below it checked.
		case name == "vpa" && f.Type == reflect.TypeFor[*vmv1beta1.EmbeddedVPA]():
			fields[name] = oam.PropertySchema{Type: oam.PropertyTypeObject, AdditionalProperties: true, Description: shortDescription(docs[name])}
		// Any JSON value (an ACME webhook solver's config): a node of one type
		// would refuse the others, so none is published, and the object that
		// holds it stays open.
		case freeJSON(f.Type):
		case name != "" && name != "-":
			field := apiSchema(f.Type, shortDescription(docs[name]))
			set, ok := apiFieldEnums[typ.Name()+"."+name]
			if !ok {
				set = crdFieldSet(typ, name, f.Type)
			}
			if set != nil {
				set = slices.Clone(set) // the table's slice is not a caller's to write
				if field.Items != nil {
					field.Items.Enum = set
				} else {
					field.Enum = set
				}
			}
			fields[name] = field
		}
	}
	if typ == reflect.TypeFor[corev1.NodeSelectorTerm]() {
		narrowMatchFields(fields)
	}
	return fields
}

// freeJSON says a value of typ is any JSON value, or a list or a map of them.
func freeJSON(typ reflect.Type) bool {
	for typ.Kind() == reflect.Pointer || typ.Kind() == reflect.Slice || typ.Kind() == reflect.Map {
		typ = typ.Elem()
	}
	return typ == reflect.TypeFor[apiextensionsv1.JSON]() || typ == reflect.TypeFor[runtime.RawExtension]()
}

// keepSets returns node, found at path, with no fixed set on it or below it but
// at the paths of keep, dotted json names with "[]" after a list and ".*" after
// a map; a path of a list keeps the set of its items. node is not modified.
func keepSets(node oam.PropertySchema, path string, keep []string) oam.PropertySchema {
	if !slices.Contains(keep, path) && !slices.Contains(keep, strings.TrimSuffix(path, "[]")) {
		node.Enum = nil
	}
	if node.Properties != nil {
		fields := make(map[string]oam.PropertySchema, len(node.Properties))
		for name, field := range node.Properties {
			fields[name] = keepSets(field, path+"."+name, keep)
		}
		node.Properties = fields
	}
	if node.Items != nil {
		item := keepSets(*node.Items, path+"[]", keep)
		node.Items = &item
	}
	if node.AdditionalPropertiesSchema != nil {
		value := keepSets(*node.AdditionalPropertiesSchema, path+".*", keep)
		node.AdditionalPropertiesSchema = &value
	}
	return node
}

// crdFieldSet is the fixed set the CRD puts on the field name of owner, whose
// type is typ; a set launcher states itself (fieldSet) wins over it. "" is
// listed with it, once, where the object leaves an empty string out.
func crdFieldSet(owner reflect.Type, name string, typ reflect.Type) []any {
	set := crdFieldSets[crdTypeKey(owner)][name]
	if set == nil {
		return nil
	}
	typ = baseType(typ)
	if typ.Kind() == reflect.Slice {
		typ = baseType(typ.Elem())
	}
	if stated := fieldSet(owner, name, typ); stated != nil {
		return stated
	}
	if dropsEmpty(owner, name) && !slices.Contains(set, any("")) {
		return append(slices.Clone(set), "")
	}
	return set
}

// refusedEmpty says the API server would refuse a "" at the field name of owner:
// the object carries it there, and the CRD's fixed set lacks it
// (go-kure/launcher#2131).
func refusedEmpty(owner reflect.Type, name string) bool {
	set := crdFieldSets[crdTypeKey(owner)][name]
	return set != nil && !slices.Contains(set, any("")) && !dropsEmpty(owner, name)
}

// dropsEmpty says an object leaves the field name of owner out where it is "":
// a string, not a pointer to one, with omitempty or omitzero.
func dropsEmpty(owner reflect.Type, name string) bool {
	for _, f := range reflect.VisibleFields(baseType(owner)) {
		tag, options, _ := strings.Cut(f.Tag.Get("json"), ",")
		if tag == name {
			return f.Type.Kind() == reflect.String && (strings.Contains(options, "omitempty") || strings.Contains(options, "omitzero"))
		}
	}
	return false
}

// crdTypeKey is the key of typ in crdDescriptions and crdFieldSets.
func crdTypeKey(typ reflect.Type) string {
	return typ.PkgPath() + "." + typ.Name()
}

// narrowMatchFields holds the operator of a node field selector to the two the
// API server takes there, of the set a label expression takes.
func narrowMatchFields(term map[string]oam.PropertySchema) {
	list := term["matchFields"]
	item := *list.Items
	item.Properties = maps.Clone(item.Properties)
	operator := item.Properties["operator"]
	// "" is listed as the strict decode takes it.
	operator.Enum = enumValues(orEmpty([]corev1.NodeSelectorOperator{corev1.NodeSelectorOpIn, corev1.NodeSelectorOpNotIn}))
	// The type's own text names the operators of a label expression.
	operator.Description = "How the field is compared with the values: In or NotIn."
	item.Properties["operator"] = operator
	list.Items = &item
	term["matchFields"] = list
}

// apiMetadata is the schema of an ObjectMeta a template holds: the two maps an
// author writes there. Its other fields stay open.
func apiMetadata(desc string) oam.PropertySchema {
	docs := swaggerDoc(reflect.TypeFor[metav1.ObjectMeta]())
	stringMap := reflect.TypeFor[map[string]string]()
	return oam.PropertySchema{
		Type: oam.PropertyTypeObject, AdditionalProperties: true, GoValue: true,
		Description: desc,
		Properties: map[string]oam.PropertySchema{
			"labels":      apiSchema(stringMap, shortDescription(docs["labels"])),
			"annotations": apiSchema(stringMap, shortDescription(docs["annotations"])),
		},
	}
}

// withAPIFields declares on prop what derived, the schema of the same field of
// the API type, has and prop lacks, at every depth: the fields of an object, the
// items of a list, the value schema of a map. What prop declares stays: its
// description, enum, required keys, gates and bounds; a node with no enum takes
// the derived one, and a node described only as one of its set takes the derived
// text where there is one. A node derived from a type already is left as it is:
// a field it lacks is one the kind refuses. prop is not modified.
func withAPIFields(prop, derived oam.PropertySchema) oam.PropertySchema {
	if prop.GoValue || prop.Type != derived.Type {
		return prop
	}
	if (prop.Description == listedValueText || prop.Description == listedValuesText) && derived.Description != "" {
		prop.Description = derived.Description
	}
	if prop.Enum == nil {
		prop.Enum = derived.Enum
	}
	switch {
	case derived.Properties != nil:
		fields := maps.Clone(derived.Properties)
		for name, field := range prop.Properties {
			if d, ok := fields[name]; ok {
				field = withAPIFields(field, d)
			}
			fields[name] = field
		}
		prop.Properties, prop.GoValue = fields, true
	case derived.AdditionalPropertiesSchema != nil:
		value := *derived.AdditionalPropertiesSchema
		if prop.AdditionalPropertiesSchema != nil {
			value = withAPIFields(*prop.AdditionalPropertiesSchema, value)
		}
		prop.AdditionalPropertiesSchema, prop.GoValue = &value, true
	case derived.Items != nil:
		item := *derived.Items
		if prop.Items != nil {
			item = withAPIFields(*prop.Items, item)
		}
		prop.Items, prop.GoValue = &item, true
	}
	return prop
}

// apiDepthKinds is the API type whose fields each component kind publishes to
// the full depth: the kinds of the Kubernetes API, of the Gateway API, of
// cert-manager, of External Secrets, of Flux, of the Flux Operator, of
// CloudNativePG and of its Barman Cloud plugin, of the mariadb-operator, of
// Cilium, of MetalLB and of the Garage operator, the scrape, rule and server
// kinds of the Prometheus operator, kinds of the VictoriaMetrics operator and
// the replication kinds of VolSync (go-kure/launcher#2069).
var apiDepthKinds = map[string]reflect.Type{
	// A policy has no spec type: its two properties are rules.
	"cilium-clusterwidenetworkpolicy": reflect.TypeFor[ciliumNetworkPolicyProperties](),
	"cilium-networkpolicy":            reflect.TypeFor[ciliumNetworkPolicyProperties](),

	"cilium-bgpadvertisement":      reflect.TypeFor[ciliumv2.CiliumBGPAdvertisementSpec](),
	"cilium-bgpclusterconfig":      reflect.TypeFor[ciliumv2.CiliumBGPClusterConfigSpec](),
	"cilium-bgpnodeconfigoverride": reflect.TypeFor[ciliumv2.CiliumBGPNodeConfigOverrideSpec](),
	"cilium-bgppeerconfig":         reflect.TypeFor[ciliumv2.CiliumBGPPeerConfigSpec](),
	"cilium-egressgatewaypolicy":   reflect.TypeFor[ciliumv2.CiliumEgressGatewayPolicySpec](),
	"cilium-loadbalancerippool":    reflect.TypeFor[ciliumv2.CiliumLoadBalancerIPPoolSpec](),
	"cilium-localredirectpolicy":   reflect.TypeFor[ciliumv2.CiliumLocalRedirectPolicySpec](),
	"cilium-nodeconfig":            reflect.TypeFor[ciliumv2.CiliumNodeConfigSpec](),

	"garage-bucket": reflect.TypeFor[garagev1beta1.GarageBucketSpec](),
	"garage-key":    reflect.TypeFor[garagev1beta1.GarageKeySpec](),

	"metallb-bgpadvertisement": reflect.TypeFor[metallbv1beta1.BGPAdvertisementSpec](),
	"metallb-bgppeer":          reflect.TypeFor[metallbv1beta2.BGPPeerSpec](),
	"metallb-community":        reflect.TypeFor[metallbv1beta1.CommunitySpec](),
	"metallb-ipaddresspool":    reflect.TypeFor[metallbv1beta1.IPAddressPoolSpec](),
	"metallb-l2advertisement":  reflect.TypeFor[metallbv1beta1.L2AdvertisementSpec](),

	"backendtlspolicy": reflect.TypeFor[gatewayv1.BackendTLSPolicySpec](),
	"gateway":          reflect.TypeFor[gatewayv1.GatewaySpec](),
	"gatewayclass":     reflect.TypeFor[gatewayv1.GatewayClassSpec](),
	"grpcroute":        reflect.TypeFor[gatewayv1.GRPCRouteSpec](),
	"httproute":        reflect.TypeFor[gatewayv1.HTTPRouteSpec](),
	"listenerset":      reflect.TypeFor[gatewayv1.ListenerSetSpec](),
	"referencegrant":   reflect.TypeFor[gatewayv1.ReferenceGrantSpec](),
	"tcproute":         reflect.TypeFor[gatewayv1.TCPRouteSpec](),
	"tlsroute":         reflect.TypeFor[gatewayv1.TLSRouteSpec](),
	"udproute":         reflect.TypeFor[gatewayv1.UDPRouteSpec](),

	"cnpg-backup":              reflect.TypeFor[cnpgv1.BackupSpec](),
	"cnpg-cluster":             reflect.TypeFor[cnpgv1.ClusterSpec](),
	"cnpg-clusterimagecatalog": reflect.TypeFor[cnpgv1.ImageCatalogSpec](),
	"cnpg-database":            reflect.TypeFor[cnpgv1.DatabaseSpec](),
	"cnpg-databaserole":        reflect.TypeFor[cnpgv1.DatabaseRoleSpec](),
	"cnpg-imagecatalog":        reflect.TypeFor[cnpgv1.ImageCatalogSpec](),
	"cnpg-objectstore":         reflect.TypeFor[barmanv1.ObjectStoreSpec](),
	"cnpg-pooler":              reflect.TypeFor[cnpgv1.PoolerSpec](),
	"cnpg-publication":         reflect.TypeFor[cnpgv1.PublicationSpec](),
	"cnpg-scheduledbackup":     reflect.TypeFor[cnpgv1.ScheduledBackupSpec](),
	"cnpg-subscription":        reflect.TypeFor[cnpgv1.SubscriptionSpec](),

	"certificate":   reflect.TypeFor[certv1.CertificateSpec](),
	"clusterissuer": reflect.TypeFor[certv1.IssuerSpec](),
	"issuer":        reflect.TypeFor[certv1.IssuerSpec](),

	"alertmanager":     reflect.TypeFor[monitoringv1.AlertmanagerSpec](),
	"podmonitor":       reflect.TypeFor[monitoringv1.PodMonitorSpec](),
	"prometheus":       reflect.TypeFor[monitoringv1.PrometheusSpec](),
	"prometheus-probe": reflect.TypeFor[monitoringv1.ProbeSpec](),
	"prometheusrule":   reflect.TypeFor[monitoringv1.PrometheusRuleSpec](),
	"servicemonitor":   reflect.TypeFor[monitoringv1.ServiceMonitorSpec](),
	"thanosruler":      reflect.TypeFor[monitoringv1.ThanosRulerSpec](),

	"clusterexternalsecret": reflect.TypeFor[esv1.ClusterExternalSecretSpec](),
	"clustersecretstore":    reflect.TypeFor[esv1.SecretStoreSpec](),
	"externalsecret":        reflect.TypeFor[esv1.ExternalSecretSpec](),
	"secretstore":           reflect.TypeFor[esv1.SecretStoreSpec](),

	"artifactgenerator":        reflect.TypeFor[swv1beta1.ArtifactGeneratorSpec](),
	"bucket":                   reflect.TypeFor[sourcev1.BucketSpec](),
	"fluxcd-alert":             reflect.TypeFor[notificationv1.AlertSpec](),
	"fluxcd-kustomization":     reflect.TypeFor[kustv1.KustomizationSpec](),
	"fluxcd-provider":          reflect.TypeFor[notificationv1.ProviderSpec](),
	"fluxcd-receiver":          reflect.TypeFor[notificationv1.ReceiverSpec](),
	"gitrepository":            reflect.TypeFor[sourcev1.GitRepositorySpec](),
	"helmchart":                reflect.TypeFor[sourcev1.HelmChartSpec](),
	"helmrelease":              reflect.TypeFor[helmv2.HelmReleaseSpec](),
	"helmrepository":           reflect.TypeFor[sourcev1.HelmRepositorySpec](),
	"imagepolicy":              reflect.TypeFor[imagev1.ImagePolicySpec](),
	"imagerepository":          reflect.TypeFor[imagev1.ImageRepositorySpec](),
	"imageupdateautomation":    reflect.TypeFor[autov1.ImageUpdateAutomationSpec](),
	"ocirepository":            reflect.TypeFor[sourcev1.OCIRepositorySpec](),
	"resourcesetinputprovider": reflect.TypeFor[fluxoperatorv1.ResourceSetInputProviderSpec](),

	// The VictoriaMetrics operator kinds.
	"vm-agent":               reflect.TypeFor[vmv1beta1.VMAgentSpec](),
	"vm-alert":               reflect.TypeFor[vmv1beta1.VMAlertSpec](),
	"vm-alertmanager":        reflect.TypeFor[vmv1beta1.VMAlertmanagerSpec](),
	"vm-alertmanager-config": reflect.TypeFor[vmv1beta1.VMAlertmanagerConfigSpec](),
	"vm-auth":                reflect.TypeFor[vmv1beta1.VMAuthSpec](),
	"vm-single":              reflect.TypeFor[vmv1beta1.VMSingleSpec](),

	"vl-single":  reflect.TypeFor[vmv1.VLSingleSpec](),
	"vl-agent":   reflect.TypeFor[vmv1.VLAgentSpec](),
	"vt-single":  reflect.TypeFor[vmv1.VTSingleSpec](),
	"vt-agent":   reflect.TypeFor[vmv1.VTAgentSpec](),
	"vm-anomaly": reflect.TypeFor[vmv1.VMAnomalySpec](),

	"vm-cluster":     reflect.TypeFor[vmv1beta1.VMClusterSpec](),
	"vl-cluster":     reflect.TypeFor[vmv1.VLClusterSpec](),
	"vt-cluster":     reflect.TypeFor[vmv1.VTClusterSpec](),
	"vm-estimator":   reflect.TypeFor[vmv1.VMEstimatorSpec](),
	"vm-distributed": reflect.TypeFor[vmv1alpha1.VMDistributedSpec](),
	"vl-distributed": reflect.TypeFor[vmv1alpha1.VLDistributedSpec](),

	// The VolSync replication kinds.
	"replicationdestination": reflect.TypeFor[volsyncv1alpha1.ReplicationDestinationSpec](),
	"replicationsource":      reflect.TypeFor[volsyncv1alpha1.ReplicationSourceSpec](),

	// The mariadb-operator kinds.
	"mariadb":                reflect.TypeFor[mdbv1.MariaDBSpec](),
	"mariadb-backup":         reflect.TypeFor[mdbv1.BackupSpec](),
	"mariadb-physicalbackup": reflect.TypeFor[mdbv1.PhysicalBackupSpec](),
	"mariadb-restore":        reflect.TypeFor[mdbv1.RestoreSpec](),
	"mariadb-sqljob":         reflect.TypeFor[mdbv1.SqlJobSpec](),

	"apiservice":                       reflect.TypeFor[apiregistrationv1.APIServiceSpec](),
	"clusterrole":                      reflect.TypeFor[rbacv1.ClusterRole](),
	"clusterrolebinding":               reflect.TypeFor[rbacv1.ClusterRoleBinding](),
	"configmap":                        reflect.TypeFor[corev1.ConfigMap](),
	"cronjob":                          reflect.TypeFor[batchv1.CronJobSpec](),
	"csidriver":                        reflect.TypeFor[storagev1.CSIDriverSpec](),
	"daemonset":                        reflect.TypeFor[appsv1.DaemonSetSpec](),
	"deployment":                       reflect.TypeFor[appsv1.DeploymentSpec](),
	"endpointslice":                    reflect.TypeFor[discoveryv1.EndpointSlice](),
	"horizontalpodautoscaler":          reflect.TypeFor[autoscalingv2.HorizontalPodAutoscalerSpec](),
	"ingress":                          reflect.TypeFor[networkingv1.IngressSpec](),
	"ingressclass":                     reflect.TypeFor[networkingv1.IngressClassSpec](),
	"job":                              reflect.TypeFor[batchv1.JobSpec](),
	"limitrange":                       reflect.TypeFor[corev1.LimitRangeSpec](),
	"mutatingadmissionpolicy":          reflect.TypeFor[admissionregistrationv1.MutatingAdmissionPolicySpec](),
	"mutatingadmissionpolicybinding":   reflect.TypeFor[admissionregistrationv1.MutatingAdmissionPolicyBindingSpec](),
	"mutatingwebhookconfiguration":     reflect.TypeFor[admissionregistrationv1.MutatingWebhookConfiguration](),
	"namespace":                        reflect.TypeFor[corev1.NamespaceSpec](),
	"networkpolicy":                    reflect.TypeFor[networkingv1.NetworkPolicySpec](),
	"persistentvolume":                 reflect.TypeFor[corev1.PersistentVolumeSpec](),
	"persistentvolumeclaim":            reflect.TypeFor[corev1.PersistentVolumeClaimSpec](),
	"pod":                              reflect.TypeFor[corev1.PodSpec](),
	"poddisruptionbudget":              reflect.TypeFor[policyv1.PodDisruptionBudgetSpec](),
	"podtemplate":                      reflect.TypeFor[corev1.PodTemplate](),
	"priorityclass":                    reflect.TypeFor[schedulingv1.PriorityClass](),
	"replicaset":                       reflect.TypeFor[appsv1.ReplicaSetSpec](),
	"replicationcontroller":            reflect.TypeFor[corev1.ReplicationControllerSpec](),
	"resourcequota":                    reflect.TypeFor[corev1.ResourceQuotaSpec](),
	"role":                             reflect.TypeFor[rbacv1.Role](),
	"rolebinding":                      reflect.TypeFor[rbacv1.RoleBinding](),
	"runtimeclass":                     reflect.TypeFor[nodev1.RuntimeClass](),
	"secret":                           reflect.TypeFor[corev1.Secret](),
	"service":                          reflect.TypeFor[corev1.ServiceSpec](),
	"serviceaccount":                   reflect.TypeFor[corev1.ServiceAccount](),
	"servicecidr":                      reflect.TypeFor[networkingv1.ServiceCIDRSpec](),
	"statefulset":                      reflect.TypeFor[appsv1.StatefulSetSpec](),
	"storageclass":                     reflect.TypeFor[storagev1.StorageClass](),
	"validatingadmissionpolicy":        reflect.TypeFor[admissionregistrationv1.ValidatingAdmissionPolicySpec](),
	"validatingadmissionpolicybinding": reflect.TypeFor[admissionregistrationv1.ValidatingAdmissionPolicyBindingSpec](),
	"validatingwebhookconfiguration":   reflect.TypeFor[admissionregistrationv1.ValidatingWebhookConfiguration](),
	"volumeattributesclass":            reflect.TypeFor[storagev1.VolumeAttributesClass](),
}

// apiOpenMaps are the properties, as kind.property, that stay as declared. The
// parser of configmap and secret refuses a null entry of these maps by name,
// and the schema check drops the null entry of a typed map before the parser
// reads it. An input of a resourcesetinputprovider takes any JSON value. A
// Pooler's template declares its own fields (podTemplateFields), and its
// Deployment takes a template that names no container, which the pod type
// requires.
var apiOpenMaps = map[string]bool{
	"cnpg-pooler.template":                   true,
	"configmap.binaryData":                   true,
	"configmap.data":                         true,
	"resourcesetinputprovider.defaultValues": true,
	"secret.data":                            true,
	"secret.stringData":                      true,
}

// apiUntypedMaps are the maps of strings below a property, by kind, that take
// no value type: the build writes "" for a null entry, and the schema check
// would drop the entry of a typed map, which in a selector selects every
// namespace.
var apiUntypedMaps = map[string][]string{
	"fluxcd-kustomization": {"commonMetadata.annotations", "commonMetadata.labels", "postBuild.substitute"},
	"helmrelease":          {"chart.metadata.annotations", "chart.metadata.labels", "commonMetadata.annotations", "commonMetadata.labels"},
	"helmrepository":       {"accessFrom.namespaceSelectors[].matchLabels"},
}

// withAPIDepth declares below each property of the component kind the fields of
// the API type it lacks (withAPIFields), with their fixed sets; apiOpenMaps stay
// as declared. A kind that is not in apiDepthKinds keeps its schema, and no
// property is added at the top: a top-level field the schema lacks is one the
// kind refuses.
func withAPIDepth(kind string, schema map[string]oam.PropertySchema) map[string]oam.PropertySchema {
	typ, ok := apiDepthKinds[kind]
	if !ok {
		return schema
	}
	derived := apiFields(typ)
	vm := strings.HasPrefix(typ.PkgPath(), vmTypesPrefix)
	out := maps.Clone(schema)
	eachJSONField(typ, func(owner reflect.Type, name string, f reflect.StructField) {
		if prop, ok := out[name]; ok && !apiOpenMaps[kind+"."+name] {
			// The top level is what the kind declares: it fills some of it.
			field := withFixedSets(owner, name, f.Type, derived[name])
			if vm {
				out[name] = withAPIFields(prop, keepSets(field, name, crdSetPaths[kind]))
				return
			}
			out[name] = withAPIRequired(f.Type, withAPIFields(prop, field))
		}
	})
	switch kind {
	case "horizontalpodautoscaler":
		metricSelectorsTakeEmpty(out["metrics"])
	case "role":
		// A Role takes no non-resource URL (validatePolicyRules).
		delete(out["rules"].Items.Properties, "nonResourceURLs")
	case "gateway":
		selectorTakesAnyOperator(out["allowedListeners"].Properties["namespaces"].Properties["selector"])
		selectorTakesAnyOperator(out["listeners"].Items.Properties["allowedRoutes"].Properties["namespaces"].Properties["selector"])
	case "listenerset":
		selectorTakesAnyOperator(out["listeners"].Items.Properties["allowedRoutes"].Properties["namespaces"].Properties["selector"])
	case "imageupdateautomation":
		selectorTakesAnyOperator(out["policySelector"])
	case "resourcesetinputprovider":
		selector := *out["selectors"].Items
		selectorTakesAnyOperator(selector)
		selectorTakesAnyOperator(selector.Properties["namespaceSelector"])
	case "imagepolicy":
		// The CRD's set of each order has no "".
		out = withoutRefusedEmpty(out, defaultedZeroFields{fields: map[string]string{
			"policy.alphabetical.order": `"asc"`,
			"policy.numerical.order":    `"asc"`,
		}})
	case "clusterissuer", "issuer":
		out = withoutSetsAt(out, issuerUnsetPaths)
	case "mariadb":
		// The build refuses "" at these places whatever else the document holds.
		out = withoutRefusedEmpty(withoutSetsAt(out, mariadbUnsetPaths[kind]), mariadbInstanceZeros)
	case "mariadb-backup", "mariadb-physicalbackup", "mariadb-restore", "mariadb-sqljob":
		out = withoutSetsAt(out, mariadbUnsetPaths[kind])
	// The Prometheus operator's CRDs put no set on a match expression's
	// operator.
	case "podmonitor", "servicemonitor":
		selectorTakesAnyOperator(out["selector"])
	case "prometheus-probe":
		selectorTakesAnyOperator(out["targets"].Properties["ingress"].Properties["selector"])
	// The type of a claim template's metadata and spec documents neither.
	case "alertmanager", "prometheus", "thanosruler":
		for path, desc := range monitoringClaimTemplateTexts {
			out = changedAt(out, path, func(node oam.PropertySchema) oam.PropertySchema {
				node.Description = desc
				return node
			})
		}
		out = withoutFieldsAt(out, monitoringServerUnpublished[kind])
		for _, path := range monitoringServerUnmarked {
			out = changedAt(out, path, func(node oam.PropertySchema) oam.PropertySchema {
				node.Required = false
				return node
			})
		}
	// The External Secrets kinds refuse "" where the API server would replace it.
	case "clustersecretstore", "secretstore":
		selectorTakesAnyOperator(out["conditions"].Items.Properties["namespaceSelector"])
		out = withoutRefusedEmpty(out, secretStoreDefaultedZeros)
	case "externalsecret":
		out = withoutRefusedEmpty(out, externalSecretDefaultedZeros(""))
	case "clusterexternalsecret":
		selectorTakesAnyOperator(out["namespaceSelector"])
		selectorTakesAnyOperator(*out["namespaceSelectors"].Items)
		out = withoutRefusedEmpty(out, externalSecretDefaultedZeros("externalSecretSpec."))
	case "cnpg-objectstore":
		// The shared Barman type carries a server name, which an ObjectStore's
		// CRD forbids (CnpgObjectStoreConfig.validate).
		delete(out["configuration"].Properties, "serverName")
	// The Garage kinds refuse "" where the API server would replace it.
	case "garage-bucket":
		out = withoutRefusedEmpty(out, garageBucketDefaultedZeros)
	case "garage-key":
		out = withoutRefusedEmpty(out, garageKeyDefaultedZeros)
	case "replicationsource", "replicationdestination":
		out = withoutFieldsAt(withCopyMethodSetAlone(out), volsyncUnpublished(out))
	// A rule label is an object or a short string, and a union holds no object
	// member: no node is published, and the strict decode holds what is authored.
	case "cilium-networkpolicy", "cilium-clusterwidenetworkpolicy":
		delete(out["spec"].Properties, "labels")
		delete(out["specs"].Items.Properties, "labels")
		// The namespaced kind refuses every nodeSelector at build.
		if kind == "cilium-networkpolicy" {
			delete(out["spec"].Properties, "nodeSelector")
			delete(out["specs"].Items.Properties, "nodeSelector")
		}
	// The CRDs of MetalLB and of a CiliumNodeConfig put no set on a
	// selector's operator.
	case "cilium-nodeconfig":
		selectorTakesAnyOperator(out["nodeSelector"])
	case "metallb-bgppeer":
		selectorTakesAnyOperator(*out["nodeSelectors"].Items)
	case "metallb-bgpadvertisement", "metallb-l2advertisement":
		for _, name := range []string{"ipAddressPoolSelectors", "nodeSelectors", "serviceSelectors"} {
			selectorTakesAnyOperator(*out[name].Items)
		}
		if preferred, ok := out["preferredNodeSelectors"]; ok {
			selectorTakesAnyOperator(preferred.Items.Properties["preference"])
		}
	case "metallb-ipaddresspool":
		allocation := out["serviceAllocation"].Properties
		selectorTakesAnyOperator(*allocation["namespaceSelectors"].Items)
		selectorTakesAnyOperator(*allocation["serviceSelectors"].Items)
	}
	out = withoutSetsAt(out, cnpgUnsetPaths[kind])
	out = withoutSetsAt(out, monitoringServerUnsetPaths[kind])
	// A CloudNativePG kind refuses "" where the operator would replace it.
	if zeros, ok := cnpgRefusedZeros[kind]; ok {
		// The Pooler's template is declared by the kind, with its own sets.
		derived := maps.Clone(zeros)
		maps.DeleteFunc(derived, func(path, _ string) bool { return strings.HasPrefix(path, "template.") })
		out = withoutRefusedEmpty(out, cnpgDefaultedZeros(derived))
	}
	for _, path := range apiUntypedMaps[kind] {
		out = changedAt(out, path, func(node oam.PropertySchema) oam.PropertySchema {
			node.AdditionalPropertiesSchema, node.AdditionalProperties = nil, true
			return node
		})
	}
	// The fields the kind's build refuses unauthored, under an optional parent
	// too: the node is declared now, so there is no leaf to add.
	for _, path := range slices.Sorted(maps.Keys(nestedRequiredPaths(kind))) {
		out = requireAt(out, strings.Split(path, "."), nil)
	}
	for _, path := range refusedWholeRequired[kind] {
		out = requireAt(out, strings.Split(path, "."), nil)
	}
	return out
}

// withCopyMethodSetAlone returns schema with no fixed set below a mover but the
// one of its copyMethod: the VolSync CRDs put no set on any other field, those
// of the Kubernetes types the movers embed included. schema is not modified.
func withCopyMethodSetAlone(schema map[string]oam.PropertySchema) map[string]oam.PropertySchema {
	out := maps.Clone(schema)
	for _, name := range []string{"rclone", "restic", "rsync", "rsyncTLS", "syncthing"} {
		mover, ok := schema[name]
		if !ok {
			continue
		}
		stripped := withoutSets(mover)
		// Syncthing copies no volume.
		if copyMethod, ok := mover.Properties["copyMethod"]; ok {
			stripped.Properties["copyMethod"] = copyMethod
		}
		out[name] = stripped
	}
	return out
}

// volsyncUnpublished are the fields below the movers of schema that the VolSync
// CRD does not declare: the user of a secret volume's files, which the linked
// Kubernetes type has. The API server refuses them under strict field
// validation and drops them otherwise, and the kinds refuse them.
func volsyncUnpublished(schema map[string]oam.PropertySchema) []string {
	var paths []string
	for _, mover := range []string{"rclone", "restic", "rsyncTLS", "syncthing"} {
		if _, ok := schema[mover]; !ok {
			continue
		}
		secret := mover + ".moverVolumes[].volumeSource.secret."
		paths = append(paths, secret+"defaultUser", secret+"items[].user")
	}
	return paths
}

// refusedWholeRequired are the fields the CRD requires of a generator in a data
// entry. The handler asks for them by name and then refuses the block however
// it is written, so they are in no list nestedRequiredPaths reads, and no build
// could hold a mark of them.
var refusedWholeRequired = map[string][]string{
	"externalsecret": {
		"data[].sourceRef.generatorRef.kind",
		"data[].sourceRef.generatorRef.name",
	},
	"clusterexternalsecret": {
		"externalSecretSpec.data[].sourceRef.generatorRef.kind",
		"externalSecretSpec.data[].sourceRef.generatorRef.name",
	},
}

// selectorTakesAnyOperator takes the operator set of the label selector type off
// selector, which it writes into: the CRD of its kind puts none there, so the
// value is the API server's to take.
func selectorTakesAnyOperator(selector oam.PropertySchema) {
	fields := selector.Properties["matchExpressions"].Items.Properties
	operator := fields["operator"]
	operator.Enum = nil
	fields["operator"] = operator
}

// issuerUnsetPaths are the nodes of an issuer below which the cert-manager CRDs
// put no fixed set, dotted json names with "[]" after a list. A solver's pod
// template is made of the types of Kubernetes, whose sets the other kinds
// publish. TestCRDSchemas_SetsTakeWhatTheCRDTakes holds the list to the CRDs.
var issuerUnsetPaths = []string{
	"acme.solvers[].http01.gatewayHTTPRoute.podTemplate",
	"acme.solvers[].http01.gatewayHTTPRoute.serviceType",
	"acme.solvers[].http01.ingress.podTemplate",
	"acme.solvers[].http01.ingress.serviceType",
}

// cnpgRefusedZeros are the fields of each CloudNativePG kind whose authored
// zero value the kind refuses.
var cnpgRefusedZeros = map[string]map[string]string{
	"cnpg-backup":          cnpgBackupDefaultedZeroFields,
	"cnpg-cluster":         cnpgClusterDefaultedZeroFields,
	"cnpg-database":        cnpgDatabaseDefaultedZeroFields,
	"cnpg-databaserole":    cnpgDatabaseRoleDefaultedZeroFields,
	"cnpg-objectstore":     cnpgObjectStoreDefaultedZeroFields,
	"cnpg-pooler":          cnpgPoolerDefaultedZeroFields,
	"cnpg-publication":     cnpgPublicationDefaultedZeroFields,
	"cnpg-scheduledbackup": cnpgScheduledBackupDefaultedZeroFields,
	"cnpg-subscription":    cnpgSubscriptionDefaultedZeroFields,
}

// cnpgUnsetPaths are the nodes of a CloudNativePG kind below which its CRD puts
// no fixed set and the reused Kubernetes type has one, as issuerUnsetPaths.
// TestCRDSchemas_SetsTakeWhatTheCRDTakes holds the list to the CRDs.
var cnpgUnsetPaths = map[string][]string{
	"cnpg-cluster": {
		"affinity",
		"ephemeralVolumeSource",
		"managed.services.additional[].serviceTemplate.spec",
		"podSecurityContext.appArmorProfile",
		"podSecurityContext.seccompProfile",
		"podSelectorRefs[].selector",
		"postgresql.extensions[].image",
		"projectedVolumeTemplate",
		"securityContext.appArmorProfile",
		"securityContext.seccompProfile",
		"storage.pvcTemplate",
		"tablespaces[].storage.pvcTemplate",
		"topologySpreadConstraints[].labelSelector",
		"walStorage.pvcTemplate",
	},
	"cnpg-clusterimagecatalog": {"images[].extensions[].image"},
	"cnpg-imagecatalog":        {"images[].extensions[].image"},
	"cnpg-pooler":              {"serviceTemplate.spec"},
}

// The nodes of the MariaDB kinds where the operator's copies of the pod types
// would publish a fixed set and the CRD has none, dotted json names with "[]"
// after a list. TestCRDSchemas_SetsTakeWhatTheCRDTakes holds them to the
// CRDs. The sets the kinds published before full depth are not listed.
var (
	mariadbAffinityUnset = []string{
		"affinity.nodeAffinity.preferredDuringSchedulingIgnoredDuringExecution[].preference.matchExpressions[].operator",
		"affinity.nodeAffinity.preferredDuringSchedulingIgnoredDuringExecution[].preference.matchFields[].operator",
		"affinity.nodeAffinity.requiredDuringSchedulingIgnoredDuringExecution.nodeSelectorTerms[].matchExpressions[].operator",
		"affinity.nodeAffinity.requiredDuringSchedulingIgnoredDuringExecution.nodeSelectorTerms[].matchFields[].operator",
		"affinity.podAntiAffinity.preferredDuringSchedulingIgnoredDuringExecution[].podAffinityTerm.labelSelector.matchExpressions[].operator",
		"affinity.podAntiAffinity.requiredDuringSchedulingIgnoredDuringExecution[].labelSelector.matchExpressions[].operator",
	}
	mariadbPodSecurityUnset = []string{
		"podSecurityContext.appArmorProfile.type",
		"podSecurityContext.seccompProfile.type",
	}
	mariadbStagingUnset = []string{
		"stagingStorage.persistentVolumeClaim.accessModes[]",
		"stagingStorage.persistentVolumeClaim.selector.matchExpressions[].operator",
		"stagingStorage.volume.hostPath.type",
	}
	mariadbStorageUnset = []string{
		"storage.persistentVolumeClaim.accessModes[]",
		"storage.persistentVolumeClaim.selector.matchExpressions[].operator",
		"storage.volume.hostPath.type",
	}
	mariadbTolerationUnset = []string{
		"tolerations[].effect",
		"tolerations[].operator",
	}
	// The URL scheme of each hook and probe of a container.
	mariadbSchemeUnset = vmClusterUnder(
		[]string{"lifecycle.postStart", "lifecycle.preStop", "livenessProbe", "readinessProbe", "startupProbe"},
		"httpGet.scheme")
	// The server's own, its job and its exporter under it.
	mariadbServerUnset = slices.Concat(
		mariadbAffinityUnset,
		mariadbPodSecurityUnset,
		mariadbSchemeUnset,
		vmClusterUnder([]string{"galera.agent", "galera.initContainer", "replication.agent", "replication.initContainer"}, mariadbSchemeUnset...),
		vmClusterUnder([]string{"bootstrapFrom"}, slices.Concat(mariadbStagingUnset, []string{"volume.hostPath.type"})...),
		vmClusterUnder([]string{"bootstrapFrom.restoreJob", "replication.replica.bootstrapFrom.restoreJob"},
			slices.Concat(mariadbAffinityUnset, mariadbTolerationUnset)...),
		vmClusterUnder([]string{"metrics.exporter"}, slices.Concat(mariadbAffinityUnset, mariadbPodSecurityUnset,
			mariadbTolerationUnset, []string{"podSecurityContext.fsGroupChangePolicy"})...),
		[]string{
			"galera.config.volumeClaimTemplate.accessModes[]",
			"galera.config.volumeClaimTemplate.selector.matchExpressions[].operator",
			"storage.volumeClaimTemplate.accessModes[]",
			"storage.volumeClaimTemplate.selector.matchExpressions[].operator",
			"topologySpreadConstraints[].labelSelector.matchExpressions[].operator",
			"volumes[].ephemeral.volumeClaimTemplate.accessModes[]",
			"volumes[].ephemeral.volumeClaimTemplate.selector.matchExpressions[].operator",
			"volumes[].hostPath.type",
		},
	)
	mariadbUnsetPaths = map[string][]string{
		"mariadb":                mariadbServerUnset,
		"mariadb-backup":         slices.Concat(mariadbAffinityUnset, mariadbPodSecurityUnset, mariadbStagingUnset, mariadbStorageUnset),
		"mariadb-physicalbackup": slices.Concat(mariadbPodSecurityUnset, mariadbStagingUnset, mariadbStorageUnset),
		"mariadb-restore":        slices.Concat(mariadbAffinityUnset, mariadbPodSecurityUnset, mariadbStagingUnset, []string{"volume.hostPath.type"}),
		"mariadb-sqljob":         slices.Concat(mariadbAffinityUnset, mariadbPodSecurityUnset),
	}
)

// monitoringPodUnset are the nodes of the pod fields of a Prometheus,
// Alertmanager or ThanosRuler below which their CRDs put no fixed set and the
// reused Kubernetes type has one, as cnpgUnsetPaths.
var monitoringPodUnset = []string{
	"affinity",
	"containers[].lifecycle",
	"containers[].livenessProbe",
	"containers[].ports",
	"containers[].readinessProbe",
	"containers[].resizePolicy",
	"containers[].restartPolicyRules",
	"containers[].securityContext",
	"containers[].startupProbe",
	"containers[].volumeMounts",
	"initContainers[].lifecycle",
	"initContainers[].livenessProbe",
	"initContainers[].ports",
	"initContainers[].readinessProbe",
	"initContainers[].resizePolicy",
	"initContainers[].restartPolicyRules",
	"initContainers[].securityContext",
	"initContainers[].startupProbe",
	"initContainers[].volumeMounts",
	"securityContext.appArmorProfile",
	"securityContext.seccompProfile",
	"storage",
	"topologySpreadConstraints[].labelSelector",
	"volumes",
}

// monitoringServerUnsetPaths are monitoringPodUnset and the label selectors and
// further containers of each of the three kinds.
// TestCRDSchemas_SetsTakeWhatTheCRDTakes holds the lists to the CRDs.
var monitoringServerUnsetPaths = map[string][]string{
	"alertmanager": slices.Concat(monitoringPodUnset, []string{
		"alertmanagerConfigNamespaceSelector",
		"alertmanagerConfigSelector",
	}),
	"prometheus": slices.Concat(monitoringPodUnset, []string{
		"podMonitorNamespaceSelector",
		"podMonitorSelector",
		"probeNamespaceSelector",
		"probeSelector",
		"ruleNamespaceSelector",
		"ruleSelector",
		"scrapeConfigNamespaceSelector",
		"scrapeConfigSelector",
		"serviceMonitorNamespaceSelector",
		"serviceMonitorSelector",
		"thanos.volumeMounts",
	}),
	"thanosruler": slices.Concat(monitoringPodUnset, []string{
		"ruleNamespaceSelector",
		"ruleSelector",
	}),
}

// withoutSetsAt returns schema with no fixed set at or below the node each of
// paths names. Neither schema nor any node of it is modified.
func withoutSetsAt(schema map[string]oam.PropertySchema, paths []string) map[string]oam.PropertySchema {
	for _, path := range paths {
		schema = changedAt(schema, path, withoutSets)
	}
	return schema
}

// monitoringServerUnpublished are, by kind, the fields below the top level of
// which the kind refuses every value that asks for something, so none is
// published: at most false, "", [] or 0 builds. The objects that hold them stay
// open, so a document writing one of those builds as before.
var monitoringServerUnpublished = map[string][]string{
	// Of a sidecar mount the operator copies the name and the mount path alone.
	"prometheus": {
		"thanos.baseImage",
		"thanos.sha",
		"thanos.tag",
		"thanos.volumeMounts[].bindMountOptions",
		"thanos.volumeMounts[].mountPropagation",
		"thanos.volumeMounts[].readOnly",
		"thanos.volumeMounts[].recursiveReadOnly",
		"thanos.volumeMounts[].subPath",
		"thanos.volumeMounts[].subPathExpr",
	},
	// The operator passes these to Thanos at no version
	// (thanosRulerNeverReadFields), and the kind refuses them at every version
	// it can parse; on another it leaves the object to the operator.
	"thanosruler": {
		"remoteWrite[].azureAd.scope",
		"remoteWrite[].azureAd.workloadIdentity",
		"remoteWrite[].mode",
		"remoteWrite[].queueConfig.maxRetries",
		"remoteWrite[].queueConfig.shardByLabels",
		// The API refuses it without hostNetwork, which a ruler does not have.
		"securityContext.windowsOptions.hostProcess",
	},
}

// monitoringServerUnmarked are the fields of the server kinds' containers and
// volumes that the API requires and these kinds pass through unchecked: a
// document without one builds, so none is published Required.
var monitoringServerUnmarked = []string{
	"containers[].restartPolicyRules[].action",
	"containers[].restartPolicyRules[].exitCodes.operator",
	"initContainers[].restartPolicyRules[].action",
	"initContainers[].restartPolicyRules[].exitCodes.operator",
	"volumes[].projected.sources[].podCertificate.keyType",
	"volumes[].projected.sources[].podCertificate.signerName",
}

// monitoringClaimTemplateTexts are the descriptions of the nodes of a server
// kind's claim template whose type has none.
var monitoringClaimTemplateTexts = map[string]string{
	"storage.volumeClaimTemplate.metadata": "The name, labels and annotations of the claim template.",
	"storage.volumeClaimTemplate.spec":     "What each claim asks for, a PersistentVolumeClaim's spec: access modes, resources, storage class and data source.",
}

// withoutFieldsAt returns schema without the field each path names, a path of at
// least two names as changedAt takes it. Neither schema nor any node on the way
// is modified.
func withoutFieldsAt(schema map[string]oam.PropertySchema, paths []string) map[string]oam.PropertySchema {
	for _, path := range paths {
		i := strings.LastIndex(path, ".")
		schema = changedAt(schema, path[:i], func(node oam.PropertySchema) oam.PropertySchema {
			node.Properties = maps.Clone(node.Properties)
			delete(node.Properties, path[i+1:])
			return node
		})
	}
	return schema
}

// changedAt returns schema with change applied to the node path names, dotted
// json names with "[]" after a list. Neither schema nor any node on the way is
// modified.
func changedAt(schema map[string]oam.PropertySchema, path string, change func(oam.PropertySchema) oam.PropertySchema) map[string]oam.PropertySchema {
	return changedNode(oam.PropertySchema{Properties: schema}, strings.Split(path, "."), change).Properties
}

func changedNode(node oam.PropertySchema, path []string, change func(oam.PropertySchema) oam.PropertySchema) oam.PropertySchema {
	if len(path) == 0 {
		return change(node)
	}
	name, list := strings.CutSuffix(path[0], "[]")
	child := node.Properties[name]
	if list {
		item := changedNode(*child.Items, path[1:], change)
		child.Items = &item
	} else {
		child = changedNode(child, path[1:], change)
	}
	node.Properties = maps.Clone(node.Properties)
	node.Properties[name] = child
	return node
}

// withoutSets returns node with no fixed set on it or below it, in new nodes:
// node is not modified.
func withoutSets(node oam.PropertySchema) oam.PropertySchema {
	node.Enum = nil
	if node.Properties != nil {
		fields := make(map[string]oam.PropertySchema, len(node.Properties))
		for name, field := range node.Properties {
			fields[name] = withoutSets(field)
		}
		node.Properties = fields
	}
	if node.Items != nil {
		item := withoutSets(*node.Items)
		node.Items = &item
	}
	if node.AdditionalPropertiesSchema != nil {
		value := withoutSets(*node.AdditionalPropertiesSchema)
		node.AdditionalPropertiesSchema = &value
	}
	return node
}

// metricSelectorsTakeEmpty adds "" to the operator set of each metric's label
// selector in metrics, which it writes into: the handler reads no metric
// selector, so a document with "" there builds.
func metricSelectorsTakeEmpty(metrics oam.PropertySchema) {
	for _, source := range []string{"external", "object", "pods"} {
		selector := metrics.Items.Properties[source].Properties["metric"].Properties["selector"]
		fields := selector.Properties["matchExpressions"].Items.Properties
		operator := fields["operator"]
		operator.Enum = append(operator.Enum, "")
		fields["operator"] = operator
	}
}

// withFixedSets declares on node, derived from the field name of owner whose
// type is typ, the fixed set of that field and of every field below it
// (fieldSet). A set node holds already stays.
func withFixedSets(owner reflect.Type, name string, typ reflect.Type, node oam.PropertySchema) oam.PropertySchema {
	typ = baseType(typ)
	switch {
	case node.Items != nil:
		item := withFixedSets(owner, name, typ.Elem(), *node.Items)
		node.Items = &item
	case node.AdditionalPropertiesSchema != nil:
		value := withFixedSets(owner, name, typ.Elem(), *node.AdditionalPropertiesSchema)
		node.AdditionalPropertiesSchema = &value
	case node.Properties != nil && typ.Kind() == reflect.Struct:
		fields := maps.Clone(node.Properties)
		eachJSONField(typ, func(owner reflect.Type, name string, f reflect.StructField) {
			if field, ok := fields[name]; ok {
				fields[name] = withFixedSets(owner, name, f.Type, field)
			}
		})
		node.Properties = fields
	case node.Type == oam.PropertyTypeString && node.Enum == nil:
		node.Enum = fieldSet(owner, name, typ)
	}
	return node
}

// apiFieldDoc is the description of the field of typ whose json name is name.
func apiFieldDoc(typ reflect.Type, name string) string {
	return shortDescription(swaggerDoc(typ)[name])
}

// withoutRefusedEmpty takes "" out of the set at each path of zeros, dotted json
// names with "[]" after a list: the kind refuses "" there. schema is not
// modified.
func withoutRefusedEmpty(schema map[string]oam.PropertySchema, zeros defaultedZeroFields) map[string]oam.PropertySchema {
	for path := range zeros.fields {
		schema = changedAt(schema, path, func(node oam.PropertySchema) oam.PropertySchema {
			node.Enum = slices.DeleteFunc(slices.Clone(node.Enum), func(v any) bool { return v == "" })
			return node
		})
	}
	return schema
}

// swaggerDoc is what typ says of its fields, "" holding what it says of itself:
// its SwaggerDoc, else what its CRD says (crdDescriptions).
func swaggerDoc(typ reflect.Type) map[string]string {
	if doc, ok := reflect.Zero(typ).Interface().(interface{ SwaggerDoc() map[string]string }); ok && !promotedSwaggerDoc[typ] {
		return doc.SwaggerDoc()
	}
	return crdDescriptions[crdTypeKey(typ)]
}

// promotedSwaggerDoc are the types whose SwaggerDoc is that of the type they
// embed: it says nothing of their own fields, so their CRD describes them.
var promotedSwaggerDoc = map[reflect.Type]bool{
	reflect.TypeFor[cnpgv1.ImageCatalogComponentRef]():         true,
	reflect.TypeFor[cnpgv1.ImageCatalogRef]():                  true,
	reflect.TypeFor[vmv1beta1.ConfigMapKeyReference]():         true,
	reflect.TypeFor[vmv1beta1.EmbeddedPersistentVolumeClaim](): true,
	reflect.TypeFor[vmv1beta1.SecurityContext]():               true,
}

// apiElementDoc describes an element of the type typ: what a struct says of
// itself, else fallback.
func apiElementDoc(typ reflect.Type, fallback string) string {
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	if typ.Kind() == reflect.Struct {
		if d := shortDescription(swaggerDoc(typ)[""]); d != "" {
			return d
		}
	}
	return fallback
}

// shortDescription is doc cut to descriptionCap: whole sentences where one ends
// within it, else whole words and an ellipsis.
func shortDescription(doc string) string {
	if len(doc) <= descriptionCap {
		return doc
	}
	head := doc[:descriptionCap]
	for end := strings.LastIndex(head, ". "); end > 0; end = strings.LastIndex(head[:end], ". ") {
		if next := []rune(doc[end+2:]); len(next) > 0 && unicode.IsUpper(next[0]) {
			return doc[:end+1]
		}
	}
	const ellipsis = "..."
	head = head[:descriptionCap-len(ellipsis)]
	return head[:strings.LastIndex(head, " ")] + ellipsis
}
