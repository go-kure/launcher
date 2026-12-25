package components

import (
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/blang/semver/v4"
	"github.com/go-kure/kure/pkg/kubernetes/prometheus"
	"github.com/go-kure/kure/pkg/stack"
	monitoringv1 "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// AlertmanagerHandler handles OAM alertmanager components: the kind-named
// projection of a monitoring.coreos.com/v1 Alertmanager
// (go-kure/launcher#790).
//
// Its properties are the top-level fields of monitoringv1.AlertmanagerSpec,
// under their json names, decoded strictly (decodeKindSpec), less the three
// deprecated ones that name the image in parts. alertmanagerConfigFileSystemMode
// is refused at AllowAll (go-kure/launcher#1300). It emits the Alertmanager,
// named after the component unless `objectName` names it, in the build
// namespace, and nothing else: the Prometheus operator runs the pods, from a
// StatefulSet it builds. What the spec says of those pods is held to the
// environment policy as a workload kind's own fields are (alertmanagerWorkload,
// monitoring_workload.go).
// TestCoreKindSchemas_CoverSpec keeps the published key set equal to the
// upstream json tags.
type AlertmanagerHandler struct{}

// CanHandle returns true for the alertmanager component type.
func (h *AlertmanagerHandler) CanHandle(componentType string) bool {
	return componentType == "alertmanager"
}

// ContractMetadata implements oam.ContractDescriber.
func (h *AlertmanagerHandler) ContractMetadata() oam.ContractMetadata {
	return contract("alertmanager")
}

// ComponentObject declares the alertmanager kind's Alertmanager.
func (h *AlertmanagerHandler) ComponentObject() (schema.GroupKind, oam.ObjectScope) {
	return monitoringKind(monitoringv1.AlertmanagersKind), oam.ObjectScopeNamespaced
}

// PropertySchema publishes the fields of monitoringv1.AlertmanagerSpec to their
// full depth, less the ones the kind refuses.
func (h *AlertmanagerHandler) PropertySchema() map[string]oam.PropertySchema {
	return derivedSchema("alertmanager", h.schema)
}

// schema derives what PropertySchema publishes.
func (h *AlertmanagerHandler) schema() map[string]oam.PropertySchema {
	return withAPIDepth("alertmanager", h.declaredSchema())
}

// declaredSchema is what the kind says of each of its fields by hand: the
// top-level fields by their json names, less baseImage, tag and sha, which the
// kind refuses (validateAlertmanager).
func (h *AlertmanagerHandler) declaredSchema() map[string]oam.PropertySchema {
	const spec = "Alertmanager spec."
	const decoded = " Decoded strictly into the Prometheus operator's API type: see "
	const core = " Decoded strictly into the Kubernetes API type: see "
	text := func(description string) oam.PropertySchema {
		return oam.PropertySchema{Type: oam.PropertyTypeString, Description: spec + description}
	}
	flag := func(description string) oam.PropertySchema {
		return oam.PropertySchema{Type: oam.PropertyTypeBoolean, Description: spec + description}
	}
	number := func(description string) oam.PropertySchema {
		return oam.PropertySchema{Type: oam.PropertyTypeInteger, Description: spec + description}
	}
	object := func(description string) oam.PropertySchema {
		return oam.PropertySchema{Type: oam.PropertyTypeObject, AdditionalProperties: true, Description: spec + description}
	}
	texts := func(description, item string) oam.PropertySchema {
		return oam.PropertySchema{
			Type: oam.PropertyTypeArray, Description: spec + description,
			Items: &oam.PropertySchema{Type: oam.PropertyTypeString, Description: item},
		}
	}
	objects := func(description, item string) oam.PropertySchema {
		return oam.PropertySchema{
			Type: oam.PropertyTypeArray, Description: spec + description,
			Items: &oam.PropertySchema{Type: oam.PropertyTypeObject, AdditionalProperties: true, Description: item},
		}
	}
	return oam.DeclareBounds(withNestedEnums("alertmanager", map[string]oam.PropertySchema{
		"podMetadata":     object("podMetadata: the labels and annotations the operator copies onto the Alertmanager pods. A key the consumer reserves is refused here as on a workload's pod template. Nothing is added: the pods carry the component label only if it is written here with the component's own value, and without it the NetworkPolicies generated for the component do not select them. The operator sets five labels and one annotation of its own; a value authored here replaces its app.kubernetes.io/version label, and not the other four labels or the annotation." + decoded + "EmbeddedObjectMetadata in its API reference."),
		"image":           text("image: the full image reference of the alertmanager container, with a tag other than latest or a digest. Held to the EnvironmentPolicy's allowed registries. An image an entry of containers named alertmanager names replaces it: that one runs and is held, and this one is not. Unset or empty, the image is the one an entry of containers named alertmanager names, and where none does the operator chooses the one that runs: refused under a policy with allowed registries, which cannot hold that choice, and built under one without. Where this or an entry of containers named alertmanager names the image, version is required: the operator chooses the container's flags by it."),
		"imagePullPolicy": withEnum(text("imagePullPolicy: when the images of the alertmanager, config-reloader and init-config-reloader containers are pulled: Always, Never or IfNotPresent."), pullPolicies...),
		"version":         text("version: the Alertmanager version the operator configures for, such as v0.28.1: it chooses the alertmanager container's flags by it, and by its own default where it is unset. Required where image, or an entry of containers named alertmanager, names the image; name the version that image runs. A version the operator cannot parse, one under 0.15.0 and one of a major version above 0 are refused: the operator fails to build the pods for them. A field the operator reads only from a later version than this one, or than its default v0.35.1 where this is unset, is refused, naming the version it needs: below it the operator drops the field, or refuses the object. Several such fields are refused together, each named with its version, and no consequence is claimed; the components README lists them."),
		"imagePullSecrets": objects("imagePullSecrets: the Secrets of the Alertmanager's namespace that hold the credentials the images are pulled with.",
			"One reference: name."),
		"secrets": texts("secrets: the Secrets of the Alertmanager's namespace mounted into the alertmanager container, each under /etc/alertmanager/secrets/<name>. An entry whose volume name, secret-<name> cut to 63 characters, ends in - is refused: the operator fails to build the pods.",
			"The name of a Secret."),
		"configMaps": texts("configMaps: the ConfigMaps of the Alertmanager's namespace mounted into the alertmanager container, each under /etc/alertmanager/configmaps/<name>. An entry whose volume name, configmap-<name> cut to 63 characters, ends in - is refused: the operator fails to build the pods.",
			"The name of a ConfigMap."),
		"configSecret": text("configSecret: the name of the Secret, in the Alertmanager's namespace, that holds the Alertmanager configuration under the key alertmanager.yaml. Unset, alertmanager-<name of the Alertmanager>. Where the Secret or the key is missing the operator provisions a configuration that drops every notification."),
		"logLevel":     withEnum(text("logLevel: the log level of Alertmanager: debug, info, warn or error."), orEmpty(monitoringLogLevels)...),
		"logFormat":    withEnum(text("logFormat: the log format of Alertmanager: logfmt or json."), orEmpty(monitoringLogFormats)...),
		"replicas":     number("replicas: the number of Alertmanager pods; two or more run in high-availability mode. A negative one is refused: the operator runs 0 for it. Held to the EnvironmentPolicy's replica maximum. Unset, the operator runs 1, which is held to that maximum; nothing is written, and no replica default of the policy is applied."),
		"retention":    text("retention: how long Alertmanager keeps its data, as whole hours, minutes, seconds and milliseconds in that order, such as 120h or 1h30m. Unset, the API fills 120h; an empty one is refused, since the API server would replace it, and so is one of 0 or less, which the operator ignores. The kind leaves to the API what the CRD's own schema refuses when the Alertmanager is applied, such as a retention of 1.5h or 1d, which shows at once; it refuses what the CRD admits but the operator or the API then refuses on the StatefulSet or the pods, which would fail late and out of sight."),
		"storage":      object("storage: where the Alertmanager pods keep their data: emptyDir, ephemeral or volumeClaimTemplate, in that order of precedence; the operator uses the first that is set. A claim template's name beside emptyDir or ephemeral is refused unless it is alertmanager-<name>-db: the operator mounts the data volume under it and creates it under that name. On the volumeClaimTemplate arm, a claim template's name must be a DNS-1123 label, which the operator names the data volume with, and not the name of a volume the operator adds. A claim of the arm in use, ephemeral or volumeClaimTemplate, must request storage above 0 (spec.resources.requests.storage), and an ephemeral one name its access modes; unset or empty access modes of volumeClaimTemplate are ReadWriteOnce. An emptyDir claims nothing. Unset, the storage is the operator's to decide: no storage default of the policy is applied. The storage the claim template of the arm in use requests is held to the EnvironmentPolicy's storage maximum; a claim template of an arm after it is not, nor the size limit of an emptyDir. A key the consumer reserves is refused in the labels and annotations of volumeClaimTemplate where it is the arm in use, which the operator copies onto its StatefulSet's volume claim template; beside emptyDir or ephemeral they are not read, nor those of the ephemeral arm's claim template. No claim template takes a component label." + decoded + "StorageSpec in its API reference."),
		"volumes": objects("volumes: further volumes of the Alertmanager pods, beside the ones the operator generates. A volume named as one of those (config-volume, tls-assets, config-out, web-config, cluster-tls-config, the secrets, configMaps and templates volumes, the data volume) is refused; web-config and cluster-tls-config whatever version names. Two entries of secrets, or of configMaps, whose volumes the operator gives one name are refused as well, and so are two entries of one name. The TLS credentials' volumes, whose names the operator hashes, are left to the API. Held to the EnvironmentPolicy as a pod's volumes are: hostPath, the storage a generic ephemeral volume's claim requests, the registry of an image volume.",
			"One volume."+core+"Volume in the Kubernetes API reference."),
		// The rule for mount paths the kubelet reads as equal is
		// go-kure/launcher#1050, and the subPath rule is go-kure/launcher#1211.
		// Neither number belongs in the description, which consumers publish.
		"volumeMounts": objects("volumeMounts: further volume mounts of the alertmanager container. A mount path the operator mounts a volume at is refused: /alertmanager, /etc/alertmanager/config, config_out and certs, the web and cluster TLS configuration files whatever version names, /etc/alertmanager/templates where alertmanagerConfiguration.templates is set, and /etc/alertmanager/secrets/<name> and configmaps/<name> of each entry of secrets and configMaps; so is the path of an earlier entry written alike, as the API refuses a container with two mounts at one path. A path written otherwise than another entry's, or than a path the operator mounts at, as /alertmanager/, or data beside /data, is admitted: both mounts are made, and one may hide the other, the operator's included; where the kubelet makes the two paths equal (a relative path and its absolute form), CRI-O makes only one of them. The mounts of the TLS credentials are left to the API. A subPath or subPathExpr of an entry must be relative with no '..' element.",
			"One volume mount."+core+"VolumeMount in the Kubernetes API reference."),
		"persistentVolumeClaimRetentionPolicy": object("persistentVolumeClaimRetentionPolicy: whether the claims of the StatefulSet are deleted when it is deleted (whenDeleted) or scaled down (whenScaled): Retain, the default, or Delete." + core + "StatefulSetPersistentVolumeClaimRetentionPolicy in the Kubernetes API reference."),
		"externalUrl":                          text("externalUrl: the URL under which the Alertmanager web service is reached from outside, which the links in its notifications are built from. The Prometheus operator passes it to Alertmanager unchanged, which exits at startup on one it cannot parse, and from v0.19.0 on one not of scheme http or https: both are refused, the second where version is unset or v0.19.0 or later, its prereleases included."),
		"routePrefix":                          text("routePrefix: the path prefix Alertmanager registers its HTTP handlers under."),
		"paused":                               flag("paused: true stops the operator from acting on the objects it manages for this Alertmanager, deletion excepted."),
		"nodeSelector":                         object("nodeSelector: the node labels a node must carry for the pods to be scheduled on it."),
		"schedulerName":                        text("schedulerName: the scheduler that places the pods. Unset, the default scheduler. Not empty."),
		"resources":                            object("resources: the resource requests and limits of the alertmanager container. Its cpu and memory are held to the EnvironmentPolicy's maxima, and a request may not exceed its limit. Without a memory request the operator requests 200Mi, whatever the limit, which is held to the memory maximum, and a memory limit under it is refused; nothing is written, and no resource default of the policy is applied. A containers entry named alertmanager is merged over this block key by key, and the checks hold the merged block, so a memory request it names replaces the 200Mi. A negative request or limit is refused, here and in a listed container." + core + "ResourceRequirements in the Kubernetes API reference."),
		"affinity":                             object("affinity: the scheduling constraints of the pods." + core + "Affinity in the Kubernetes API reference."),
		"tolerations": objects("tolerations: the taints the pods tolerate.",
			"One toleration."+core+"Toleration in the Kubernetes API reference."),
		"topologySpreadConstraints": objects("topologySpreadConstraints: how the pods are spread over topology domains.",
			"One constraint."+core+"TopologySpreadConstraint in the Kubernetes API reference."),
		"securityContext":     object("securityContext: the pod-level security attributes of the pods. Its windowsOptions.hostProcess is refused under an EnvironmentPolicy that does not allow privileged containers, and without hostNetwork: true, which the API requires of a HostProcess pod." + core + "PodSecurityContext in the Kubernetes API reference."),
		"dnsPolicy":           withEnum(text("dnsPolicy: the DNS policy of the pods: ClusterFirstWithHostNet, ClusterFirst, Default or None. None is refused without dnsConfig.nameservers, which the API then requires."), orEmpty(monitoringDNSPolicies)...),
		"dnsConfig":           object("dnsConfig: the DNS configuration of the pods: nameservers, searches and options." + decoded + "PodDNSConfig in its API reference."),
		"enableServiceLinks":  flag("enableServiceLinks: whether the Services of the namespace are injected into the pods' environment variables."),
		"serviceName":         text("serviceName: the name of the governing Service of the StatefulSet, which must exist in the namespace and select the pods. Unset, the operator creates and manages a headless Service named alertmanager-operated. Not empty, and a DNS-1123 label, the rule of every Service name here (one starting with a digit needs RelaxedServiceNameValidation on the cluster, the default from Kubernetes 1.36): the API refuses a Service of another name, and the operator fails to reconcile where it finds no Service of the name."),
		"serviceAccountName":  text("serviceAccountName: the ServiceAccount the pods run as. Launcher creates none for it and does not check that it exists."),
		"listenLocal":         flag("listenLocal: true makes the Alertmanager web server listen on loopback only, not on the pod's address; the gossip port is not affected."),
		"podManagementPolicy": withEnum(text("podManagementPolicy: how the StatefulSet creates and deletes pods when it scales: Parallel, the operator's default, or OrderedReady. Changing it recreates the StatefulSet."), orEmpty(monitoringPodManagement)...),
		"updateStrategy":      withTypeEnum(object("updateStrategy: how the StatefulSet replaces its pods on a change: type (RollingUpdate, the default, or OnDelete) and rollingUpdate with maxUnavailable. The API refuses rollingUpdate with another type than RollingUpdate; launcher does not check that rule."+decoded+"StatefulSetUpdateStrategy in its API reference."), orEmpty(monitoringStatefulSetUpdates)...),
		"containers": objects("containers: further containers of the pods, and patches of the ones the operator generates: an entry that shares its name with a container the operator generates (alertmanager, config-reloader) is merged into it. Each is held to the EnvironmentPolicy as a pod's containers are: the registry of an authored image, cpu and memory maxima, privilege and capabilities. A patch may name no image; any other entry must name one. A name may be listed once: the operator runs only the last entry of a name. A name of an init container, generated (init-config-reloader) or listed, is refused. The operator merges a patch's ports into those it gives that container (the web port under portName at 9093, mesh-tcp at 9094/TCP, mesh-udp at 9094/UDP, reloader-web at 8080) by number: in the patch's order, a port is merged into the first port of its number, the operator's or one the patch added before it, and takes the name and protocol it names; a port of another number is added. Where the operator gives the container no port (config-reloader under listenLocal), the patch's ports are taken as listed. A container whose ports, merged so or as an added entry lists them, name two ports alike is refused, since the API refuses it. The volumeMounts of an entry follow the rules of a mount: subPath and subPathExpr are exclusive, relative and hold no '..' element; mountPropagation and recursiveReadOnly take their API values; recursiveReadOnly Enabled or IfPossible needs readOnly: true and a propagation of None or none; Bidirectional needs the entry's own securityContext.privileged: true. A patch of a container the operator generates may leave readOnly to the operator's own mount at the path. Under a policy with allowed registries, config-reloader must be patched with an image from one of them: unpatched, it runs the image of the operator's own configuration, which the allowlist cannot hold.",
			"One container."+core+"Container in the Kubernetes API reference."),
		"initContainers": objects("initContainers: further init containers of the pods, and patches of the one the operator generates (init-config-reloader). Held to the EnvironmentPolicy as containers are, a name listed once as there and never a container's (alertmanager, config-reloader or a listed one), its ports as there (a patch's merged into reloader-init at 8081), its volumeMounts under the rules of a mount as there, and, under a policy with allowed registries, init-config-reloader must be patched with an image from one of them, as config-reloader must.",
			"One container."+core+"Container in the Kubernetes API reference."),
		"priorityClassName": text("priorityClassName: the priority class of the pods."),
		"additionalPeers": texts("additionalPeers: further Alertmanager instances to form a high-availability cluster with, outside this object.",
			"The address of one peer."),
		"clusterAdvertiseAddress":             text("clusterAdvertiseAddress: the address advertised to the cluster's peers; needed where the pod's address is not a private one. Where the cluster runs, at replicas other than 1 (0 included) or with forceEnableClusterMode, Alertmanager exits at startup on one that is not an IP address and a numeric port written as host:port, such as 10.0.0.1:9094 or [fd00::1]:9094; such a one is refused there. An empty host, as in :9094, is not refused: Alertmanager then works the address out itself. The host is judged an IP address in full only from v0.28.0 on and where version is unset, by the rules of the Go 1.23 Alertmanager is built with there; older Alertmanager versions parse IP addresses with older Go rules, which this check does not model, so before v0.28.0 only host:port, a numeric port and a host of the characters an IP address has (hex digits, '.' and ':') are held: a host name such as alerts.example.com is still refused there. The port is read as on a 32-bit image, so one above 2147483647 is refused. A value that refers to an environment variable, as [$(POD_IP)]:9094, is left alone, as the kubelet expands it first. A reference runs from $( to the first ) after it, and one whose name no variable can have, an empty one or one with =, a character beyond ASCII or one not printable, as $() or $(a=b), is read as written, as are $( without its closing parenthesis and $$, read as $, as the kubelet passes them."),
		"clusterGossipInterval":               text("clusterGossipInterval: the interval between gossip attempts, as a Go duration. Not 0 or less, which the operator ignores."),
		"clusterLabel":                        text("clusterLabel: the identifier of the Alertmanager cluster; set only when the cluster includes instances outside this object."),
		"clusterPushpullInterval":             text("clusterPushpullInterval: the interval between push-pull attempts, as a Go duration. Not 0 or less, which the operator ignores."),
		"clusterPeerTimeout":                  text("clusterPeerTimeout: the timeout of cluster peering, as a Go duration. Not 0 or less, which the operator ignores."),
		"clusterPeerName":                     text("clusterPeerName: the name this instance advertises to its peers; may refer to environment variables of the alertmanager container, as $(POD_NAME). Unset, the pod's name. Refused where version is under v0.30.0, which the operator does not pass it to. Not empty."),
		"portName":                            text("portName: the name of the web port on the pods and the governing Service. Unset, the API fills web; an empty one is refused, since the API server would replace it. A name the API refuses for a port (not an IANA service name: at most 15 characters, lower-case letters, digits and -) is refused where the operator writes it; so are mesh-tcp and mesh-udp, the container ports the operator adds beside it, unless listenLocal is set, and tcp-mesh and udp-mesh, the ports of the governing Service, unless serviceName is set. A containers patch of alertmanager that renames the web port at 9093 is refused while a probe the operator writes there still names portName, and so is one that leaves that name on a port of another number, which the probe then reaches in place of the web port. Unless serviceName is set, the Service the operator creates targets portName (unless listenLocal is set, which gives the pods no web port), mesh-tcp and mesh-udp by name: a patch that leaves one of those names on no port of the pod of the Service port's protocol, or on a port of another number than the operator's, is refused."),
		"forceEnableClusterMode":              flag("forceEnableClusterMode: true keeps the cluster mode on with a single replica, for a cluster that spans several Kubernetes clusters."),
		"alertmanagerConfigSelector":          object("alertmanagerConfigSelector: the AlertmanagerConfig objects merged into this Alertmanager's configuration, by their labels. A Kubernetes label selector: matchLabels and matchExpressions."),
		"alertmanagerConfigNamespaceSelector": object("alertmanagerConfigNamespaceSelector: the namespaces AlertmanagerConfig objects are read from, by their labels. Unset, the Alertmanager's own namespace only. A Kubernetes label selector: matchLabels and matchExpressions."),
		"alertmanagerConfigMatcherStrategy":   withTypeEnum(object("alertmanagerConfigMatcherStrategy: which alerts the routes and inhibition rules of an AlertmanagerConfig object process, as type: OnNamespace (the default: the alerts whose namespace label is the object's namespace), OnNamespaceExceptForAlertmanagerNamespace or None (all alerts); an empty type is refused, since the API server would replace it."+decoded+"AlertmanagerConfigMatcherStrategy in its API reference."), monitoringMatcherStrategies...),
		"minReadySeconds":                     number("minReadySeconds: how many seconds a new pod must be ready before it counts as available. At least 0."),
		"hostAliases": objects("hostAliases: further entries of the pods' hosts file.",
			"One entry: ip and hostnames, both required."),
		"hostNetwork":               flag("hostNetwork: true runs the pods in the node's network namespace. Refused under an EnvironmentPolicy that does not allow the host network."),
		"web":                       object("web: the web server's settings: tlsConfig and httpConfig, getConcurrency, timeout and corsOrigin. A tlsConfig the operator refuses is refused: one without a certificate or a key, or naming one twice. corsOrigin is a regular expression, anchored at both ends, of the origins a browser may call the API from, so .* admits every origin; refused where version is under v0.34.2, which the operator does not pass it to." + decoded + "AlertmanagerWebSpec in its API reference."),
		"autoGomemlimit":            object("autoGomemlimit: sets the GOMEMLIMIT of Alertmanager from the memory limit of its container: enabled, and with it ratio and refreshInterval. ratio and refreshInterval are refused unless enabled is true, since the operator passes neither otherwise. enabled, true or false, is refused where version is under v0.35.0, which the operator does not pass it to." + decoded + "AutoGomemlimitSpec in its API reference."),
		"limits":                    object("limits: the limits Alertmanager is started with: maxSilences and maxPerSilenceBytes. Refused where version is under v0.28.0, which the operator does not pass them to." + decoded + "AlertmanagerLimitsSpec in its API reference."),
		"clusterTLS":                object("clusterTLS: the mutual TLS configuration of the gossip protocol: server and client, both required. Refused where version is under v0.24.0, for which the operator mounts no cluster TLS configuration. A server or client the operator refuses is refused: a server without a certificate or a key, a client without a certificate, or either naming one twice." + decoded + "ClusterTLSConfig in its API reference."),
		"alertmanagerConfiguration": object("alertmanagerConfiguration: the Alertmanager configuration, taken from the AlertmanagerConfig object `name` names in the same namespace, with global parameters and notification templates; it takes precedence over configSecret. A template whose key an earlier one names is refused: the operator skips it. Experimental upstream. Every credential in it is the key of a Secret." + decoded + "AlertmanagerConfiguration in its API reference."),
		// AllowAll is not authorable (go-kure/launcher#1300): the build refuses
		// it, as the description says, and the set leaves it out.
		"alertmanagerConfigFileSystemMode": withEnum(text("alertmanagerConfigFileSystemMode: whether an AlertmanagerConfig object may reference files of the alertmanager container's filesystem, such as the botTokenFile of the Telegram receiver, which would let its author read the files of the container. DenyAll refuses every such object; FromAlertmanagerConfigMatcherStrategy, the operator's default, decides by alertmanagerConfigMatcherStrategy. AllowAll is refused: it lets every AlertmanagerConfig read the container's files, which loosens the operator's default."), orEmpty(monitoringConfigFileSystemModes)...),
		"automountServiceAccountToken":     flag("automountServiceAccountToken: whether a service account token is mounted into the pods."),
		"enableFeatures": texts("enableFeatures: the Alertmanager feature flags to enable. Refused where version is under v0.27.0, which the operator does not pass them to. The operator joins them with \",\" and Alertmanager exits on an element it does not take, an empty one included, and on classic-mode with utf8-strict-mode: such a list is refused at version, unset the operator's default v0.35.1; above 0.35 no name is refused. A list of one empty element, which the operator passes as a flag without a value, is refused at any version. An element that refers to an environment variable, as $(AM_FEATURE), is left alone, as the kubelet expands it first; the other elements are judged, and classic-mode with utf8-strict-mode is refused where neither refers to one. A reference runs from $( to the first ) after it, and one whose name no variable can have, an empty one or one with =, a character beyond ASCII or one not printable, as $(), is read as written, as are $( without its closing parenthesis and $$, read as $, as the kubelet passes them.",
			"The name of one feature flag."),
		"additionalArgs": objects("additionalArgs: further command-line arguments of the alertmanager container, passed as they are. An argument naming a flag the operator generates for the spec and version, or its negation with no-, is refused: the operator then fails to build the pods. Without a version, the flags of the operator's default version are held, which is every such flag. Beyond that name launcher does not read them: an argument can change what the fields above configure.",
			"One argument: name (required) and value."),
		"terminationGracePeriodSeconds": number("terminationGracePeriodSeconds: how many seconds the pods are given to stop. Unset, the operator's default of 120. At least 0."),
		"hostUsers":                     flag("hostUsers: false runs the pods in a user namespace of their own, not the host's."),
	}), alertmanagerBounds())
}

// alertmanagerKind is the alertmanager kind: see policyHeldKind. The API
// requires no top-level field of the spec, and of what is authored below it
// the fields alertmanagerRequired lists; the type would write each one empty.
// The API's value rules are left to it, the expression rule on updateStrategy
// included (alertmanagerRulesLeft): neither is checked at build, since the
// build reads no CRD (the linked module ships none; the CRD vendored for the
// tests, go-kure/launcher#883, is test data).
//
// The fields on which an authored 0 or "" cannot be carried are the ones of a
// pod spec's containers and volumes (podSpecDefaultedZeros): the spec lists
// containers, init containers and volumes of the Kubernetes types, and copies
// hostNetwork to the pods, so a listed container port's hostPort is among them
// when it is true. Five strings of the operator's own types cannot be carried
// empty either (alertmanagerDefaultedZeroFields).
// TestMonitoringWorkloadKinds_DefaultedZeros derives the list
// (monitoringWorkloadDefaultedZeros). The refusal holds for an entry that
// patches a container the operator generates too: the zero is omitted there as
// anywhere, and the operator's value stays.
var alertmanagerKind = &policyHeldKind[monitoringv1.AlertmanagerSpec]{
	policyFreeKind: policyFreeKind[monitoringv1.AlertmanagerSpec]{
		upstream:          "monitoring.coreos.com/v1 AlertmanagerSpec",
		generatedRequired: alertmanagerRequired,
		defaultedZerosFor: func(spec *monitoringv1.AlertmanagerSpec) defaultedZeroFields {
			return monitoringWorkloadDefaultedZeros(&corev1.PodSpec{HostNetwork: spec.HostNetwork}, alertmanagerDefaultedZeroFields)
		},
		validate:   validateAlertmanager,
		validateAt: validateAlertmanagerAt,
		images: func(spec *monitoringv1.AlertmanagerSpec) []oam.ImageReference {
			return monitoringImageReferences(alertmanagerWorkload(spec))
		},
		validateName: validateAlertmanagerName,
		build: func(name, namespace string, spec *monitoringv1.AlertmanagerSpec) client.Object {
			alertmanager := prometheus.CreateAlertmanager(name, namespace)
			spec.DeepCopyInto(&alertmanager.Spec)
			return alertmanager
		},
	},
	enforce: func(spec *monitoringv1.AlertmanagerSpec, p oam.EnvironmentPolicy) error {
		return enforceMonitoringWorkloadPolicy(alertmanagerWorkload(spec), p)
	},
}

// alertmanagerDefaultedZeroFields are the fields of the operator's own types
// in the alertmanager kind's defaulted-zero list
// (monitoringWorkloadDefaultedZeros): three to which the CRD gives another
// default, and two the operator copies to a pod field the API server defaults
// (alertmanager/statefulset.go at prometheus-operator v0.94.1): schedulerName
// to the pod's (:866), and imagePullPolicy to its alertmanager container's
// (:757) and to both config reloaders' (:813, :834).
var alertmanagerDefaultedZeroFields = map[string]string{
	"portName":                               `"web"`,
	"retention":                              `"120h"`,
	"alertmanagerConfigMatcherStrategy.type": `"OnNamespace"`,
	"schedulerName":                          `"default-scheduler"`,
	"imagePullPolicy":                        imagePullPolicyDefault,
}

// alertmanagerRequired is the required list of the alertmanager kind,
// generated (kind_required.go) from the markers of the linked module's source:
// every field the API requires and the type writes unauthored, whatever type
// declares it (a field of the pod spec's Kubernetes types, a Secret key
// reference's key), refused where its parent is authored and it is not, after
// the kind's own checks; and the username and the password of the global
// basic auth (kindRequiredParents).
var alertmanagerRequired = generatedKindRequired("alertmanager")

// alertmanagerRequiredText is what the generated required paths of the
// alertmanager kind say of themselves (requiredText): the sentences of the
// list the kind kept by hand before its list was generated, each kept byte for
// byte, the key and the operator of each label selector's match expression
// included: those of the pod spec's fields, of the storage's claim templates
// and of the two selectors of AlertmanagerConfig objects
// (labelSelectorRequired).
var alertmanagerRequiredText = requiredFields(map[string]string{ //nolint:gosec // G101: the keys are field paths (clientSecret is a field's name) and the values their descriptions
	"additionalArgs[].name":    "the name of the command-line argument",
	"clusterTLS.server":        "the TLS configuration of the gossip protocol's server side",
	"clusterTLS.client":        "the TLS configuration of the gossip protocol's client side",
	"dnsConfig.options[].name": "the name of the DNS resolver option",
	"hostAliases[].ip":         "the IP address of the hosts-file entry",
	"hostAliases[].hostnames":  "the host names of the hosts-file entry",
	"updateStrategy.type":      "RollingUpdate or OnDelete",
	"alertmanagerConfiguration.global.smtp.smartHost.host":            "the host of the SMTP server",
	"alertmanagerConfiguration.global.smtp.smartHost.port":            "the port of the SMTP server",
	"alertmanagerConfiguration.global.httpConfig.oauth2.clientId":     "the Secret or ConfigMap key that holds the OAuth2 client id",
	"alertmanagerConfiguration.global.httpConfig.oauth2.clientSecret": "the Secret key that holds the OAuth2 client secret",
	"alertmanagerConfiguration.global.httpConfig.oauth2.tokenUrl":     "the URL tokens are fetched from",
}, labelSelectorRequired(append(podSpecLabelSelectors(""),
	"storage.volumeClaimTemplate.spec.selector",
	"storage.ephemeral.volumeClaimTemplate.spec.selector",
	"alertmanagerConfigSelector",
	"alertmanagerConfigNamespaceSelector",
)...))

// alertmanagerRulesLeft lists, by the property that reaches it, each
// expression rule the API states on a type the spec reaches, as its
// expression and its message. None is checked at build: the build reads no
// CRD (the linked module ships none; the CRD vendored for the tests,
// go-kure/launcher#883, is test data), so each is left to the API server.
// TestMonitoringWorkloadKinds_RulesListed derives the list from the markers of
// the module's source.
var alertmanagerRulesLeft = map[string]string{
	"updateStrategy": "!(self.type != 'RollingUpdate' && has(self.rollingUpdate)) (rollingUpdate requires type to be RollingUpdate)",

	"autoGomemlimit": "!has(self.ratio) || (quantity(string(self.ratio)).compareTo(quantity('0')) > 0 && quantity(string(self.ratio)).compareTo(quantity('1')) <= 0) (ratio must be greater than 0 and less than or equal to 1)",
	"web.corsOrigin": "''.matches('^(?:'+self+')$') || !''.matches('^(?:'+self+')$') (corsOrigin must be a valid regular expression)",

	"alertmanagerConfiguration.global.telegram": "!has(self.botToken) || !has(self.botTokenFile) (botToken and botTokenFile are mutually exclusive.)",
}

// refuseUnreadAutoGomemlimit refuses a ratio or a refreshInterval of
// autoGomemlimit without enabled: true: the operator passes each flag only
// beside --auto-gomemlimit, at every version
// (pkg/alertmanager/statefulset.go).
func refuseUnreadAutoGomemlimit(a *monitoringv1.AutoGomemlimitSpec) error {
	if a == nil || (a.Enabled != nil && *a.Enabled) {
		return nil
	}
	var field string
	switch {
	case a.Ratio != nil:
		field = "ratio"
	case a.RefreshInterval != nil:
		field = "refreshInterval"
	default:
		return nil
	}
	return errors.Errorf("autoGomemlimit.%s: the Prometheus operator passes it to Alertmanager only where autoGomemlimit.enabled is true; set enabled to true, which needs version v0.35.0 or later, or leave autoGomemlimit unset", field)
}

// validateAlertmanager refuses, with or without an environment policy, the
// three deprecated fields that name the image in parts, a duration the
// operator discards, an externalUrl Alertmanager exits on at startup
// (alertmanagerURLSchemes), a clusterAdvertiseAddress it exits on
// (refuseUnusableAdvertiseAddress), and what validateMonitoringWorkload
// refuses of the workload.
//
// baseImage, tag and sha are refused when not empty: the operator composes
// the image from them, and from version, in code that is not in the linked
// module, so the kind cannot say which image runs and has nothing to hold to
// the allowed registries or the tag rule. An authored empty string is the same
// object as none, and is left out as the type leaves it out.
//
// retention and the three durations of the cluster are refused where they
// parse as a Go duration of 0 or less: the operator empties such a value
// before it builds the StatefulSet and reports the field as ignored, so the
// pods run with the value an unset one gets, not the authored one
// (discardZeroDurations, pkg/alertmanager/statefulset.go:81-115 at
// prometheus-operator v0.94.1). A value that does not parse is left to the
// API's own pattern, as the operator leaves it.
func validateAlertmanager(spec *monitoringv1.AlertmanagerSpec) error {
	return validateAlertmanagerAt(spec, oam.ImageLevelTagged)
}

// validateAlertmanagerAt is validateAlertmanager holding every image to the
// given level (go-kure/launcher#1644).
func validateAlertmanagerAt(spec *monitoringv1.AlertmanagerSpec, level oam.ImageReferenceLevel) error {
	for _, field := range []fieldValue{{"baseImage", spec.BaseImage}, {"sha", spec.SHA}, {"tag", spec.Tag}} {
		if field.value != "" {
			return errors.Errorf("%s: not authorable: the Prometheus operator deprecates the field, and composes the image it yields outside what the object states; use image", field.path)
		}
	}
	if err := refuseUnreadAutoGomemlimit(spec.AutoGomemlimit); err != nil {
		return err
	}
	if mode := spec.AlertmanagerConfigFileSystemMode; mode != nil && *mode == monitoringv1.AllowAllAlertmanagerConfigFileSystemMode {
		return errors.New("alertmanagerConfigFileSystemMode: AllowAll is not authorable: it lets every AlertmanagerConfig object read the files of the alertmanager container, which loosens the operator's default (FromAlertmanagerConfigMatcherStrategy); use DenyAll or FromAlertmanagerConfigMatcherStrategy, or leave it unset (go-kure/launcher#1300)")
	}
	for _, field := range []fieldValue{
		{"retention", string(spec.Retention)},
		{"clusterGossipInterval", string(spec.ClusterGossipInterval)},
		{"clusterPushpullInterval", string(spec.ClusterPushpullInterval)},
		{"clusterPeerTimeout", string(spec.ClusterPeerTimeout)},
	} {
		if d, err := time.ParseDuration(field.value); field.value != "" && err == nil && d <= 0 {
			return errors.Errorf("%s: %q is not a positive duration: the Prometheus operator ignores it and runs the pods as if the field were unset; name a positive one, or leave it unset", field.path, field.value)
		}
	}
	if err := refuseNegativeReplicas(spec.Replicas, "the Prometheus operator runs 0 replicas for it; write 0"); err != nil {
		return err
	}
	if err := refuseUnservableExternalURL("Alertmanager", spec.ExternalURL, alertmanagerURLSchemes(spec)); err != nil {
		return err
	}
	if err := refuseUnusableAdvertiseAddress(spec); err != nil {
		return err
	}
	if err := validateAlertmanagerPortName(spec); err != nil {
		return err
	}
	// The operator uses the first arm set (pkg/alertmanager/statefulset.go:
	// 174-212 at prometheus-operator v0.94.1).
	if err := validateOperatorStorage(spec.Storage); err != nil {
		return err
	}
	if err := refuseGeneratedAlertmanagerVolumes(spec); err != nil {
		return err
	}
	if err := refuseGeneratedAlertmanagerMounts(spec); err != nil {
		return err
	}
	if err := refuseGeneratedAlertmanagerArgs(spec); err != nil {
		return err
	}
	if err := refuseDuplicateAlertmanagerTemplateKeys(spec); err != nil {
		return err
	}
	if err := validateAlertmanagerTLS(spec); err != nil {
		return err
	}
	workload := alertmanagerWorkload(spec)
	if err := validateMonitoringWorkloadAt(workload, level); err != nil {
		return err
	}
	// The operator writes a liveness and a readiness probe on the
	// alertmanager container, both naming portName, only where listenLocal is
	// unset (pkg/alertmanager/statefulset.go:409-444 at prometheus-operator
	// v0.94.1), as it gives the web port only then (alertmanagerGeneratedPorts).
	probed := []string{"liveness", "readiness"}
	ports := alertmanagerGeneratedPorts(spec)["alertmanager"]
	if err := refuseRenamedProbedPort(spec.Containers, "alertmanager", 9093, spec.PortName, ports, probed); err != nil {
		return err
	}
	if err := refuseProbedPortAtOtherNumber(spec.Containers, "alertmanager", 9093, spec.PortName, ports, probed); err != nil {
		return err
	}
	if err := refuseUnresolvedServicePorts(workload, alertmanagerServicePorts(spec)); err != nil {
		return err
	}
	return validateAlertmanagerVersion(spec)
}

// alertmanagerURLSchemes returns the schemes of an externalUrl Alertmanager
// starts with: http and https from v0.19.0, which refuses any other and exits
// (cmd/alertmanager/main.go:386-389 and 621-622 at v0.28.1, app/url.go:46-47
// at v0.34.0), and its prerelease v0.19.0-rc.0 already does
// (cmd/alertmanager/main.go:542-543 there), so the bound is the least
// prerelease of v0.19.0, alertmanagerURLSchemeVersion; any before it, which
// only parses the URL (cmd/alertmanager/main.go:292-296 and 440-443 at
// v0.15.0). Where version is unset it is judged at the operator's default,
// alertmanagerDefaultVersion, as the version gates are. Where it does not
// parse validateAlertmanagerVersion refuses it, and it is held to the two
// schemes, as refuseGeneratedAlertmanagerArgs holds its flags.
func alertmanagerURLSchemes(spec *monitoringv1.AlertmanagerSpec) []string {
	judged := spec.Version
	if judged == "" {
		judged = alertmanagerDefaultVersion
	}
	if version, err := semver.ParseTolerant(judged); err == nil && version.LT(semver.MustParse(alertmanagerURLSchemeVersion)) {
		return nil
	}
	return []string{"http", "https"}
}

// validateAlertmanagerVersion refuses a version the operator cannot build the
// pods for, and an image named without one. The operator parses version, or
// its own default where it is unset, with semver.ParseTolerant, fails the
// reconcile where that fails, and refuses a version under 0.15.0 or of a
// major version above 0 (pkg/alertmanager/statefulset.go:284 and
// operator.go:902-909 at v0.94.1). It chooses the alertmanager container's
// flags by that version, and by its own default where it is unset. That default
// is the deployed operator's, which a build cannot know, so an image named without
// a version may be run with the flags of another.
//
// It then refuses a field the operator reads only from a later version than
// the one it compares (alertmanagerVersionGates). That is version where set.
// Unset, which version may be where no image is named, it is judged against
// the default of the operator release launcher vendors, as the deployed
// operator's is unknown at build time; at that default (v0.35.1) no gate
// refuses. At the same version it refuses an enableFeatures Alertmanager exits
// on (refuseUnusableAlertmanagerFeatures).
func validateAlertmanagerVersion(spec *monitoringv1.AlertmanagerSpec) error {
	if spec.Version == "" {
		if (spec.Image != nil && *spec.Image != "") || patchedImage(spec.Containers, "alertmanager") != "" {
			return errors.New("version: required where image, or an entry of containers named alertmanager, names the image: the Prometheus operator chooses the flags of the alertmanager container by the version named here, and by the deployed operator's default where none is, which need not be the version the image runs; name the version of the image")
		}
		version, at := semver.MustParse(strings.TrimPrefix(alertmanagerDefaultVersion, "v")), "the operator's default version "+alertmanagerDefaultVersion
		if err := refuseVersionGates(spec, version, at, "Alertmanager", alertmanagerVersionGates); err != nil {
			return err
		}
		return refuseUnusableAlertmanagerFeatures(spec, version, at)
	}
	version, err := semver.ParseTolerant(spec.Version)
	if err != nil {
		return errors.Errorf("version: %q is not a version the Prometheus operator can parse (%v), and it fails to build the pods; name one such as v0.28.1", spec.Version, err)
	}
	if version.LT(semver.MustParse(alertmanagerMinimumVersion)) || version.Major > 0 {
		return errors.Errorf("version: %q is not supported by the Prometheus operator, which runs Alertmanager %s and later of major version 0; name one such as v0.28.1", spec.Version, alertmanagerMinimumVersion)
	}
	if err := refuseVersionGates(spec, version, "version "+spec.Version, "Alertmanager", alertmanagerVersionGates); err != nil {
		return err
	}
	return refuseUnusableAlertmanagerFeatures(spec, version, "version "+spec.Version)
}

// validateAlertmanagerPortName refuses a portName the API refuses where the
// operator writes it (pkg/alertmanager/statefulset.go at v0.94.1): unless
// listenLocal is set, as the name of the alertmanager container's web port,
// beside the ports mesh-tcp and mesh-udp (:483-502); unless serviceName names
// a Service of the author's, as the name and target port of the governing
// Service's web port, beside the ports tcp-mesh and udp-mesh (:223-250,
// operator.go:660). A container port's name and a target port name must be an
// IANA service name, and port names are unique within a container and within a
// Service. Empty, the CRD defaults it to web.
func validateAlertmanagerPortName(spec *monitoringv1.AlertmanagerSpec) error {
	containerPort, servicePort := !spec.ListenLocal, spec.ServiceName == nil
	reserved := map[string]string{}
	if containerPort {
		reserved["mesh-tcp"] = "a port the Prometheus operator adds to the alertmanager container"
		reserved["mesh-udp"] = reserved["mesh-tcp"]
	}
	if servicePort {
		reserved["tcp-mesh"] = "a port of the governing Service the Prometheus operator creates where serviceName is unset"
		reserved["udp-mesh"] = reserved["tcp-mesh"]
	}
	return validateOperatorPortName(spec.PortName, containerPort || servicePort, reserved)
}

// alertmanagerGeneratedVolumes are the volumes the Prometheus operator adds to
// an Alertmanager's pods under a fixed name: its configuration, its TLS
// assets, the configuration its reloader writes, the web configuration and the
// cluster TLS configuration (makeStatefulSetSpec,
// pkg/alertmanager/statefulset.go:510-529, :698-738; volumeName in
// pkg/webconfig/config.go and pkg/alertmanager/clustertlsconfig/config.go at
// prometheus-operator v0.94.1). The operator adds web-config only for
// Alertmanager 0.22.0 and later, and cluster-tls-config only for 0.24.0 and
// later; both are reserved whatever version names, so that raising version
// does not turn a volume of the author's into a clash.
var alertmanagerGeneratedVolumes = []string{"config-volume", "tls-assets", "config-out", "web-config", "cluster-tls-config"}

// refuseGeneratedAlertmanagerVolumes refuses an entry of volumes named as a
// volume the operator adds to the pods (refuseGeneratedVolumes): it appends
// volumes after its own (statefulset.go:215 at v0.94.1). The data volume,
// named after the Alertmanager, is held by validateAlertmanagerName. The
// volumes of the web and cluster TLS credentials are not: the operator names
// each after the credential's source with a hash appended
// (pkg/webconfig/tls_credentials.go, pkg/k8s/resource_namer.go at v0.94.1),
// which is not derived here, so an entry under one of those names is left to
// the API to refuse. The operator adds a volume for each entry of secrets and
// configMaps (:638-690), and checks its name after the cut (:640-643).
func refuseGeneratedAlertmanagerVolumes(spec *monitoringv1.AlertmanagerSpec) error {
	generated := map[string]string{}
	for _, name := range alertmanagerGeneratedVolumes {
		generated[name] = "a volume the Prometheus operator adds to every Alertmanager's pods"
	}
	if c := spec.AlertmanagerConfiguration; c != nil && len(c.Templates) > 0 {
		generated["notification-templates"] = "the volume the Prometheus operator adds for alertmanagerConfiguration.templates"
	}
	return refuseGeneratedVolumes(operatorPodVolumes{
		generated:  generated,
		secrets:    spec.Secrets,
		configMaps: spec.ConfigMaps,
		storage:    spec.Storage,
		volumes:    spec.Volumes,
	})
}

// alertmanagerGeneratedMounts are the paths the Prometheus operator mounts a
// volume at in the alertmanager container whatever the spec says: its
// configuration, the configuration its reloader writes, its TLS assets, the
// data volume, the web configuration file and the cluster TLS configuration
// file (makeStatefulSetSpec, pkg/alertmanager/statefulset.go:49-71, :531-556;
// GetMountParameters in pkg/webconfig/config.go and
// pkg/alertmanager/clustertlsconfig/config.go at prometheus-operator v0.94.1).
// The operator mounts the last two only for Alertmanager 0.22.0 and 0.24.0 on;
// both are reserved whatever version names, as the volumes are.
var alertmanagerGeneratedMounts = []string{
	"/etc/alertmanager/config",
	"/etc/alertmanager/config_out",
	"/etc/alertmanager/certs",
	"/alertmanager",
	"/etc/alertmanager/web_config/web-config.yaml",
	"/etc/alertmanager/cluster_tls_config/cluster-tls-config.yaml",
}

// refuseGeneratedAlertmanagerMounts refuses an entry of volumeMounts at a path
// the operator mounts a volume at in the alertmanager container
// (refuseGeneratedMounts): it appends volumeMounts to its own mounts
// (statefulset.go:692). Beside the fixed paths, those are
// /etc/alertmanager/templates where alertmanagerConfiguration.templates is set,
// and /etc/alertmanager/secrets/<name> and /etc/alertmanager/configmaps/<name>
// for each entry of secrets and configMaps (:575-690). The mounts of the web
// and cluster TLS credentials, whose paths the operator derives from each
// credential's source, are left to the API, as their volumes are.
func refuseGeneratedAlertmanagerMounts(spec *monitoringv1.AlertmanagerSpec) error {
	generated := map[string]string{}
	for _, p := range alertmanagerGeneratedMounts {
		generated[p] = "a path the Prometheus operator mounts a volume at in every alertmanager container"
	}
	if c := spec.AlertmanagerConfiguration; c != nil && len(c.Templates) > 0 {
		generated["/etc/alertmanager/templates"] = "the path the Prometheus operator mounts alertmanagerConfiguration.templates at"
	}
	patchMounts, privileged := mainContainerPatch(spec.Containers, "alertmanager")
	return refuseGeneratedMounts(operatorContainerMounts{
		field:       "volumeMounts",
		container:   "alertmanager",
		generated:   generated,
		root:        "/etc/alertmanager",
		secrets:     spec.Secrets,
		configMaps:  spec.ConfigMaps,
		mounts:      spec.VolumeMounts,
		patchMounts: patchMounts,
		privileged:  privileged,
	})
}

// validateAlertmanagerName refuses an Alertmanager name the operator's objects
// cannot be named after, and a data volume the pods would not get
// (validateOperatorObjectName). The operator names the StatefulSet
// alertmanager-<name>, whose pods take the hostname
// alertmanager-<name>-<ordinal> and a controller-revision-hash label of the
// StatefulSet's name (maxRevisedStatefulSetName), and the data volume
// alertmanager-<name>-db
// (volumeName and prefixedName, pkg/alertmanager/statefulset.go:909-915 at
// v0.94.1). It mounts the data volume under the claim template's name where
// that is set, whatever arm is in use (:531-535), and beside emptyDir or
// ephemeral creates the volume as alertmanager-<name>-db (:174-198).
func validateAlertmanagerName(name, componentName string, spec *monitoringv1.AlertmanagerSpec) error {
	n := operatorObjectName{
		kind:          "Alertmanager",
		label:         "alertmanager",
		name:          name,
		componentName: componentName,
		dataVolume:    "alertmanager-" + name + "-db",
		storage:       spec.Storage,
		volumes:       spec.Volumes,
	}
	replicas := int32(alertmanagerOperatorReplicas)
	if spec.Replicas != nil {
		replicas = *spec.Replicas
	}
	if replicas > 0 {
		n.derived = []derivedName{{"the pod of the last replica takes the hostname", "alertmanager-" + name + "-" + strconv.Itoa(int(replicas)-1)}}
		n.statefulSet = "alertmanager-" + name
	}
	return validateOperatorObjectName(n)
}

// What the Prometheus operator fills into an Alertmanager whose spec leaves
// the field unset, before it builds the StatefulSet (makeStatefulSet,
// pkg/alertmanager/statefulset.go:133-135 and :144-149 at prometheus-operator
// v0.94.1). Held to the environment policy, never written.
const (
	alertmanagerOperatorReplicas      = 1
	alertmanagerOperatorMemoryRequest = "200Mi"
)

// alertmanagerGenerated names the containers the operator generates for the
// pods, by the property that lists patches of them (makeStatefulSetSpec,
// pkg/alertmanager/statefulset.go:793-838 at prometheus-operator v0.94.1). Of
// them only alertmanager takes its image from the spec; the two reloaders run
// the image of the operator's own configuration unless a listed entry patches
// one.
var alertmanagerGenerated = map[string][]string{
	"containers":     {"alertmanager", "config-reloader"},
	"initContainers": {"init-config-reloader"},
}

// alertmanagerGeneratedPorts are the ports the operator gives the containers
// it generates, in its order: the alertmanager container's web port under
// portName (web where it is unset) at 9093/TCP unless listenLocal is set, then
// its mesh-tcp at 9094/TCP and mesh-udp at 9094/UDP; the config-reloader
// container's reloader-web at 8080/TCP unless listenLocal is set; and the
// init-config-reloader container's reloader-init at 8081/TCP, whatever
// listenLocal says (pkg/alertmanager/statefulset.go:483-502 and :793-833, and
// CreateConfigReloader, pkg/operator/config_reloader.go:226-282 at
// prometheus-operator v0.94.1).
func alertmanagerGeneratedPorts(spec *monitoringv1.AlertmanagerSpec) map[string][]corev1.ContainerPort {
	port := func(name string, number int32, protocol corev1.Protocol) corev1.ContainerPort {
		return corev1.ContainerPort{Name: name, ContainerPort: number, Protocol: protocol}
	}
	ports := map[string][]corev1.ContainerPort{
		"alertmanager": {
			port("mesh-tcp", 9094, corev1.ProtocolTCP),
			port("mesh-udp", 9094, corev1.ProtocolUDP),
		},
		"init-config-reloader": {port("reloader-init", 8081, corev1.ProtocolTCP)},
	}
	if !spec.ListenLocal {
		web := spec.PortName
		if web == "" {
			web = "web"
		}
		ports["alertmanager"] = append([]corev1.ContainerPort{port(web, 9093, corev1.ProtocolTCP)}, ports["alertmanager"]...)
		ports["config-reloader"] = []corev1.ContainerPort{port("reloader-web", 8080, corev1.ProtocolTCP)}
	}
	return ports
}

// alertmanagerServicePorts are the ports of the governing Service the operator
// creates unless serviceName names one of the author's, each a target port by
// name (makeStatefulSetService, pkg/alertmanager/statefulset.go:223-256, and
// operator.go:700-711 at prometheus-operator v0.96.0): portName at 9093/TCP,
// tcp-mesh at 9094/TCP targeting mesh-tcp and udp-mesh at 9094/UDP targeting
// mesh-udp. The Service has the mesh ports whatever listenLocal says; its web
// port is the author's setting under listenLocal, which gives the pods no web
// port, and is not judged.
func alertmanagerServicePorts(spec *monitoringv1.AlertmanagerSpec) []servicePort {
	ports := []servicePort{
		{"mesh-tcp", corev1.ProtocolTCP, 9094, "alertmanager"},
		{"mesh-udp", corev1.ProtocolUDP, 9094, "alertmanager"},
	}
	if !spec.ListenLocal {
		web := spec.PortName
		if web == "" {
			web = "web"
		}
		ports = append([]servicePort{{web, corev1.ProtocolTCP, 9093, "alertmanager"}}, ports...)
	}
	return ports
}

// alertmanagerClusterRuns reports whether the operator starts Alertmanager
// with its cluster on: it passes an empty --cluster.listen-address, which turns
// the cluster off, only for one replica without forceEnableClusterMode, an
// unset count being one (pkg/alertmanager/statefulset.go:133-139 and :295-299
// at prometheus-operator v0.94.1). At 0 replicas no pod runs, but the object
// configures the cluster for the pods a scale-up starts.
func alertmanagerClusterRuns(spec *monitoringv1.AlertmanagerSpec) bool {
	return spec.ForceEnableClusterMode || (spec.Replicas != nil && *spec.Replicas != alertmanagerOperatorReplicas)
}

// refuseUnusableAdvertiseAddress refuses a clusterAdvertiseAddress Alertmanager
// exits on at startup where its cluster runs (alertmanagerClusterRuns). The
// operator passes a nonempty one unchanged as --cluster.advertise-address
// (pkg/alertmanager/statefulset.go:367-369 at prometheus-operator v0.94.1).
// Alertmanager splits it with net.SplitHostPort and reads the port with
// strconv.Atoi (cluster/cluster.go:162-171 at v0.34.0, :127-136 at v0.15.0),
// and hands a nonempty host unchanged to memberlist, whose transport and
// Alertmanager's TLS one take only what net.ParseIP parses
// (net_transport.go:140-147 at memberlist v0.6.0, cluster/tls_transport.go:142-149
// at v0.34.0); any failure fails the cluster's creation, and Alertmanager
// exits (app/app.go:214-234 at v0.34.0). Every minor version from v0.15.0 to
// v0.34.0 reads it so. The port is read as Atoi reads it on a 32-bit image,
// so one above 2147483647 is refused at any int size here. A port Atoi takes
// but no socket has, such as 99999, is not refused: memberlist truncates it
// and starts. An empty host, as in :9094, is not refused either: Alertmanager
// then works the address out itself. The
// host is held to net.ParseIP only where Alertmanager is built with the Go
// whose net.ParseIP this is (alertmanagerParsesIPAsGo123); at any version, one
// with a character no IP address has, as a host name, is refused
// (ipAddressCharacters). The
// value is read as the kubelet passes it (kubeletArgument); one that refers to
// an environment variable, as [$(POD_IP)]:9094, is not refused, as the kind
// cannot see what the kubelet expands it to (the operator itself gives the
// container POD_IP, statefulset.go:770-780). A reference no variable can have,
// as [$()]:9094, is passed as written, and the value is judged as a literal
// one. No message names the value, as refuseUnservableExternalURL names none.
func refuseUnusableAdvertiseAddress(spec *monitoringv1.AlertmanagerSpec) error {
	if spec.ClusterAdvertiseAddress == "" || !alertmanagerClusterRuns(spec) {
		return nil
	}
	value, refers := kubeletArgument(spec.ClusterAdvertiseAddress)
	if refers {
		return nil
	}
	host, port, err := net.SplitHostPort(value)
	if err == nil {
		// Atoi at 32 bits, as on the armv7 image (Makefile:15 DOCKER_ARCHS at
		// v0.34.0), whatever the int size here.
		_, err = strconv.ParseInt(port, 10, 32)
	}
	if err != nil || (host != "" && (!ipAddressCharacters(host) || (alertmanagerParsesIPAsGo123(spec) && net.ParseIP(host) == nil))) {
		return errors.New("clusterAdvertiseAddress: not an IP address and a numeric port, written as host:port: the Prometheus operator passes it to Alertmanager, which exits at startup on any other where its cluster runs, as it does at replicas other than 1 or with forceEnableClusterMode; name such an address, or leave it unset")
	}
	return nil
}

// kubeletPart is a run of an argument of a container as the kubelet passes it
// to the process: text the process sees as it is, or, where ref is set, a
// reference to an environment variable, whose value the kind cannot see, with
// text the reference as written.
type kubeletPart struct {
	text string
	ref  bool
}

// kubeletArgumentParts returns an argument of a container as the kubelet
// passes it to the process, in order, each reference a part of its own and the
// text between them one part: the kubelet reads $( to the first ) after it as
// a reference and expands it, reads $$ as $, and leaves $( without a closing
// parenthesis, and $ before any other rune, as written (Expand and
// tryReadVariableName, third_party/forked/golang/expansion/expand.go:39-105 at
// Kubernetes v1.37.1), and it does not read what it expands a reference to
// again. A reference to a variable the container does not have is left as
// written too (MappingFuncFor, expand.go:23-34 there). The kind cannot tell
// which names the container has, as envFrom and the Services' variables add
// names it does not see, so a reference counts unless no variable can have its
// name (envVariableNameCanExist); that one is kept as written text.
func kubeletArgumentParts(value string) []kubeletPart {
	var parts []kubeletPart
	var b strings.Builder
	flush := func() {
		if b.Len() > 0 {
			parts = append(parts, kubeletPart{text: b.String()})
			b.Reset()
		}
	}
	// unclosed is set once a $( has no ) after it: no later one has either,
	// so the rest is not scanned again for each.
	unclosed := false
	for i := 0; i < len(value); i++ {
		if value[i] != '$' || i+1 == len(value) {
			b.WriteByte(value[i])
			continue
		}
		r, size := utf8.DecodeRuneInString(value[i+1:])
		switch r {
		case '$':
			b.WriteByte('$')
		case '(':
			end := -1
			if !unclosed {
				end = strings.IndexByte(value[i+2:], ')')
			}
			if end < 0 {
				unclosed = true
				b.WriteString("$(")
				break
			}
			if envVariableNameCanExist(value[i+2 : i+2+end]) {
				flush()
				parts = append(parts, kubeletPart{text: value[i : i+3+end], ref: true})
			} else {
				b.WriteString(value[i : i+3+end])
			}
			size = end + 2
		default:
			// An invalid byte is decoded as utf8.RuneError, which the kubelet
			// writes as U+FFFD.
			b.WriteByte('$')
			b.WriteRune(r)
		}
		i += size
	}
	flush()
	return parts
}

// kubeletArgument returns an argument of a container as the kubelet passes it
// to the process (kubeletArgumentParts), and whether it refers to an
// environment variable; where it does, the argument is returned as "".
func kubeletArgument(value string) (string, bool) {
	var b strings.Builder
	for _, p := range kubeletArgumentParts(value) {
		if p.ref {
			return "", true
		}
		b.WriteString(p.text)
	}
	return b.String(), false
}

// envVariableNameCanExist reports whether a container can have an environment
// variable of name: the API refuses an empty name and one with a character
// beyond ASCII, one that is not printable, or '=' (IsRelaxedEnvVarName,
// staging/src/k8s.io/apimachinery/pkg/util/validation/validation.go:388-402 at
// Kubernetes v1.37.1).
func envVariableNameCanExist(name string) bool {
	if name == "" {
		return false
	}
	for _, r := range name {
		if r > unicode.MaxASCII || !unicode.IsPrint(r) || r == '=' {
			return false
		}
	}
	return true
}

// ipAddressCharacters reports whether host has only characters an IP address
// may have: hex digits, '.' and ':'. The net.ParseIP of no Go version
// Alertmanager is built with takes any other, a zone's '%' included, so a host
// with one is not an IP address for any version, whatever older parse rules
// alertmanagerParsesIPAsGo123 leaves unmodelled.
func ipAddressCharacters(host string) bool {
	return strings.Trim(host, "0123456789abcdefABCDEF.:") == ""
}

// alertmanagerParsesIPAsGo123 reports whether the Alertmanager of the spec's
// version is built with Go 1.23 or later, whose net.ParseIP this is: from
// v0.28.0 on, its prerelease v0.28.0-rc.0 included (.promu.yml:4 at
// v0.28.0-rc.0; v0.27.0 is built with Go 1.21), alertmanagerGo123Version.
// Where version is unset it is judged at the operator's default,
// alertmanagerDefaultVersion, as the version gates are. Where it does not
// parse validateAlertmanagerVersion refuses it, and its host is held to
// net.ParseIP. An older Go parses IP addresses by older rules, taking some
// that Go 1.23 refuses (leading zeros, as 010.0.0.1 or fd00::00001); those
// are not modelled, so an older version's host is not held to net.ParseIP,
// only to ipAddressCharacters.
func alertmanagerParsesIPAsGo123(spec *monitoringv1.AlertmanagerSpec) bool {
	judged := spec.Version
	if judged == "" {
		judged = alertmanagerDefaultVersion
	}
	version, err := semver.ParseTolerant(judged)
	return err != nil || version.GTE(semver.MustParse(alertmanagerGo123Version))
}

// refuseGeneratedAlertmanagerArgs refuses an entry of additionalArgs that
// names a flag the operator generates for the spec: it fails to build the pods
// where an additional argument's name, or that name with no- added or taken
// away, is the name of one (BuildArgs and ArgumentsIntersection,
// pkg/operator/argument.go:26-79 at prometheus-operator v0.94.1). The flags
// are those of makeStatefulSetSpec (pkg/alertmanager/statefulset.go:289-508,
// :700-748). A flag the operator generates only from some Alertmanager
// version on is reserved from that version on. Where version is unset it is
// judged at the operator's default, alertmanagerDefaultVersion, as the
// version gates are; that default is at or above every such version, as no
// flag is generated only up to a version, so every such flag is reserved. So
// is every one where version does not parse, which
// validateAlertmanagerVersion refuses. dispatch.start-delay is not: the
// operator leaves it out where an additional argument names it.
func refuseGeneratedAlertmanagerArgs(spec *monitoringv1.AlertmanagerSpec) error {
	judged := spec.Version
	if judged == "" {
		judged = alertmanagerDefaultVersion
	}
	version, err := semver.ParseTolerant(judged)
	from := func(v string) bool { return err != nil || version.GTE(semver.MustParse(v)) }
	generated := map[string]bool{}
	for _, name := range []string{"config.file", "storage.path", "data.retention", "web.listen-address", "web.route-prefix", "cluster.reconnect-timeout"} {
		generated[name] = true
	}
	replicas := int32(alertmanagerOperatorReplicas)
	if spec.Replicas != nil {
		replicas = *spec.Replicas
	}
	if alertmanagerClusterRuns(spec) {
		generated["cluster.listen-address"] = true
	} else {
		generated["cluster.listen-address="] = true
	}
	web, limits := spec.Web, spec.Limits
	for name, set := range map[string]bool{
		"cluster.peer":                   replicas > 0 || len(spec.AdditionalPeers) > 0,
		"web.external-url":               spec.ExternalURL != "",
		"enable-feature":                 from("0.27.0") && len(spec.EnableFeatures) > 0,
		"web.get-concurrency":            from("0.17.0") && web != nil && web.GetConcurrency != nil,
		"web.timeout":                    from("0.17.0") && web != nil && web.Timeout != nil,
		"silences.max-silences":          from("0.28.0") && limits != nil && limits.MaxSilences != nil,
		"silences.max-per-silence-bytes": from("0.28.0") && limits != nil && !limits.MaxPerSilenceBytes.IsEmpty(),
		"log.level":                      spec.LogLevel != "" && spec.LogLevel != "info",
		"log.format":                     from("0.16.0") && spec.LogFormat != "" && spec.LogFormat != "logfmt",
		"cluster.advertise-address":      spec.ClusterAdvertiseAddress != "",
		"cluster.gossip-interval":        spec.ClusterGossipInterval != "",
		"cluster.pushpull-interval":      spec.ClusterPushpullInterval != "",
		"cluster.peer-timeout":           spec.ClusterPeerTimeout != "",
		"cluster.peer-name":              from("0.30.0"),
		"cluster.label":                  from("0.26.0"),
		"web.config.file":                from("0.22.0"),
		"cluster.tls-config":             from("0.24.0") && spec.ClusterTLS != nil,
	} {
		if set {
			generated[name] = true
		}
	}
	for i, arg := range spec.AdditionalArgs {
		negated, found := strings.CutPrefix(arg.Name, "no-")
		if !found {
			negated = "no-" + arg.Name
		}
		for _, name := range []string{arg.Name, negated} {
			if generated[name] {
				return errors.Errorf("additionalArgs[%d] %q: the Prometheus operator generates the flag %q for this spec, and fails to build the pods where an additional argument names it; set the field that configures it, or leave the argument out", i, arg.Name, name)
			}
		}
	}
	return nil
}

// refuseDuplicateAlertmanagerTemplateKeys refuses an entry of
// alertmanagerConfiguration.templates whose key an earlier entry names: the
// operator projects each key into one volume at the path of its name and
// skips a later entry of a key it has projected, configMap or secret
// (pkg/alertmanager/statefulset.go:575-620 at prometheus-operator v0.94.1), so
// that template would not be loaded.
func refuseDuplicateAlertmanagerTemplateKeys(spec *monitoringv1.AlertmanagerSpec) error {
	c := spec.AlertmanagerConfiguration
	if c == nil {
		return nil
	}
	first := map[string]string{}
	for i, t := range c.Templates {
		for _, source := range []struct {
			field string
			key   *string
		}{{"configMap", configMapKey(t.ConfigMap)}, {"secret", secretKey(t.Secret)}} {
			if source.key == nil {
				continue
			}
			where := fmt.Sprintf("alertmanagerConfiguration.templates[%d].%s.key", i, source.field)
			if earlier, seen := first[*source.key]; seen {
				return errors.Errorf("%s: %q is the key %s names already, and the Prometheus operator skips a template whose key it has already loaded; give each template a key of its own", where, *source.key, earlier)
			}
			first[*source.key] = where
		}
	}
	return nil
}

// validateAlertmanagerTLS refuses a web or cluster TLS configuration the
// operator refuses when it builds the pods, by the API module's own Validate:
// web.tlsConfig (webconfig.New, pkg/webconfig/config.go:50-55), and
// clusterTLS's server and client, the client with a certificate
// (clustertlsconfig.New, pkg/alertmanager/clustertlsconfig/config.go:78-90 at
// prometheus-operator v0.94.1). The reconcile builds both configuration
// Secrets whatever version names (pkg/alertmanager/operator.go:648-656), so
// both are held whatever version names.
func validateAlertmanagerTLS(spec *monitoringv1.AlertmanagerSpec) error {
	if spec.Web != nil {
		if err := spec.Web.TLSConfig.Validate(); err != nil {
			return errors.Errorf("web.tlsConfig: %v; the Prometheus operator refuses it and builds no pods", err)
		}
	}
	if c := spec.ClusterTLS; c != nil {
		if err := c.ServerTLS.Validate(); err != nil {
			return errors.Errorf("clusterTLS.server: %v; the Prometheus operator refuses it and builds no pods", err)
		}
		if err := c.ClientTLS.Validate(); err != nil {
			return errors.Errorf("clusterTLS.client: %v; the Prometheus operator refuses it and builds no pods", err)
		}
		if c.ClientTLS.Cert == (monitoringv1.SecretOrConfigMap{}) {
			return errors.New("clusterTLS.client.cert: required: the Prometheus operator refuses a client without a certificate and builds no pods")
		}
	}
	return nil
}

func configMapKey(s *corev1.ConfigMapKeySelector) *string {
	if s == nil {
		return nil
	}
	return &s.Key
}

func secretKey(s *corev1.SecretKeySelector) *string {
	if s == nil {
		return nil
	}
	return &s.Key
}

// alertmanagerWorkload maps an Alertmanager spec into the workload the two
// shared functions read. It only reads spec.
//
// Held through it: image, where no patch of the alertmanager container names
// one in its place; replicas, an unset one as the operator's 1;
// storage; resources, the alertmanager container's as the operator runs it:
// an unset memory request filled as its 200Mi, then the requests and limits
// of a listed alertmanager entry merged over it, key by key, so a request the
// entry names replaces the 200Mi, and the entry's block is not checked alone (makeStatefulSet and makeStatefulSetSpec,
// pkg/alertmanager/statefulset.go:144-149, :762 and :817 at
// prometheus-operator v0.94.1); the images of the three containers the operator
// generates, where the spec leaves them to it; and, as pod fields, containers,
// initContainers, volumes, securityContext and hostNetwork. The spec has no
// hostPID or hostIPC field, and no credential in the clear: every one is the
// key of a Secret. TestMonitoringWorkloadKinds_PodFieldsHeldOrListed and
// TestMonitoringWorkloadKinds_CredentialsHeldOrListed derive both claims from
// the type.
func alertmanagerWorkload(spec *monitoringv1.AlertmanagerSpec) monitoringWorkload {
	replicas := int64(alertmanagerOperatorReplicas)
	if spec.Replicas != nil {
		replicas = int64(*spec.Replicas)
	}
	resources := fieldResources{"resources", spec.Resources}
	var merged map[string][]string
	if i := patchOf(spec.Containers, "alertmanager"); i >= 0 {
		patch := spec.Containers[i].Resources
		if len(patch.Requests) > 0 || len(patch.Limits) > 0 {
			resources = fieldResources{
				fmt.Sprintf("resources with containers[%d] %q merged over it", i, "alertmanager"),
				mergedResources(spec.Resources, patch),
			}
			merged = map[string][]string{"containers": {"alertmanager"}}
		}
	}
	w := monitoringWorkload{
		pod: corev1.PodSpec{
			InitContainers:  spec.InitContainers,
			Containers:      spec.Containers,
			Volumes:         spec.Volumes,
			SecurityContext: spec.SecurityContext,
			HostNetwork:     spec.HostNetwork,
		},
		generated:      alertmanagerGenerated,
		generatedPorts: alertmanagerGeneratedPorts(spec),
		serviceName:    spec.ServiceName,
		replicas:       &replicas,
		replicasPath:   "replicas",
		storage:        spec.Storage,
		resources:      []fieldResources{resources},
		mergedPatches:  merged,
		memoryRequests: map[string]string{resources.path: alertmanagerOperatorMemoryRequest},
	}
	if spec.DNSPolicy != nil {
		w.pod.DNSPolicy = corev1.DNSPolicy(*spec.DNSPolicy)
	}
	if spec.DNSConfig != nil {
		w.pod.DNSConfig = &corev1.PodDNSConfig{Nameservers: spec.DNSConfig.Nameservers}
	}
	// The image a patch names replaces image in the container the operator
	// builds from it, so image is then not run, and not held: the patch's own
	// is, as a listed container's image.
	switch {
	case patchedImage(spec.Containers, "alertmanager") != "":
	case spec.Image != nil && *spec.Image != "":
		w.images = []fieldValue{{"image", *spec.Image}}
	default:
		w.unsetImages = []string{"image"}
	}
	for _, reloader := range []struct {
		list       string
		containers []corev1.Container
		name       string
	}{{"containers", spec.Containers, "config-reloader"}, {"initContainers", spec.InitContainers, "init-config-reloader"}} {
		if patchedImage(reloader.containers, reloader.name) == "" {
			w.unsetImages = append(w.unsetImages, fmt.Sprintf("the image of the %s container (%s)", reloader.name, reloader.list))
		}
	}
	return w
}

// ToApplicationConfig decodes an OAM alertmanager component into its config.
// The object takes the namespace of the application it is generated in.
func (h *AlertmanagerHandler) ToApplicationConfig(component *oam.Component, _ string) (stack.ApplicationConfig, error) {
	return alertmanagerKind.config(component)
}
