package components_test

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	monitoringv1 "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

// The alertmanager kind (go-kure/launcher#790): the fixtures the shared tests
// of kind_policy_free_test.go build it from, and what the kind does beyond the
// shared helper: the three image fields it refuses, the environment policy on
// the pods the Prometheus operator runs for it, and the pods' metadata.

// alertmanagerUnfixtured names the fields of the spec the full fixture cannot
// set.
var alertmanagerUnfixtured = map[string]string{
	"baseImage":   "not in the schema; refused when not empty, and an empty one writes nothing (TestAlertmanager_DeprecatedImageFields)",
	"tag":         "not in the schema; refused when not empty, and an empty one writes nothing (TestAlertmanager_DeprecatedImageFields)",
	"sha":         "not in the schema; refused when not empty, and an empty one writes nothing (TestAlertmanager_DeprecatedImageFields)",
	"hostNetwork": "true is refused under the policy the fixture is built under, and the type omits false (TestAlertmanager_HostNetwork)",
}

// alertmanagerFull sets every other top-level field of the spec, inside
// ptStrictPolicy: images of registry.example with a tag, the two reloaders
// patched with one, three replicas, no more than 2 cpu, 1Gi of memory and 10Gi
// of storage, and nothing of the host.
func alertmanagerFull() map[string]any {
	webTLS := map[string]any{
		"keySecret": secretKey("alertmanager-tls", "tls.key"),
		"cert":      map[string]any{"secret": secretKey("alertmanager-tls", "tls.crt")},
	}
	return map[string]any{
		"podMetadata": map[string]any{
			"labels":      map[string]any{"team": "payments"},
			"annotations": map[string]any{"example.com/owner": "sre"},
		},
		// The version the operator reads every field below at, the latest
		// minimum being 0.35.0 (alertmanagerVersionGates).
		"image":            "registry.example/prometheus/alertmanager:v0.35.0",
		"imagePullPolicy":  "IfNotPresent",
		"version":          "v0.35.0",
		"autoGomemlimit":   map[string]any{"enabled": true, "ratio": "0.8", "refreshInterval": "1m"},
		"imagePullSecrets": []any{map[string]any{"name": "registry-credentials"}},
		"secrets":          []any{"alertmanager-tls"},
		"configMaps":       []any{"alertmanager-templates"},
		"configSecret":     "alertmanager-main",
		"logLevel":         "info",
		"logFormat":        "json",
		"replicas":         3,
		"retention":        "72h",
		"storage": map[string]any{"volumeClaimTemplate": map[string]any{
			"metadata": map[string]any{"labels": map[string]any{"tier": "monitoring"}},
			"spec": map[string]any{
				"accessModes": []any{"ReadWriteOnce"}, "storageClassName": "fast",
				"resources": map[string]any{"requests": map[string]any{"storage": "10Gi"}},
			},
		}},
		"volumes":                              []any{map[string]any{"name": "scratch", "emptyDir": map[string]any{"sizeLimit": "1Gi"}}},
		"volumeMounts":                         []any{map[string]any{"name": "scratch", "mountPath": "/scratch"}},
		"persistentVolumeClaimRetentionPolicy": map[string]any{"whenDeleted": "Delete", "whenScaled": "Retain"},
		// AllowAll is refused (TestAlertmanager_ConfigFileSystemModeAllowAllIsRefused).
		"alertmanagerConfigFileSystemMode": "DenyAll",
		"externalUrl":                      "https://alerts.example.com",
		"routePrefix":                      "/alerts",
		"paused":                           true,
		"nodeSelector":                     map[string]any{"kubernetes.io/os": "linux"},
		"schedulerName":                    "default-scheduler",
		"resources": map[string]any{
			"requests": map[string]any{"cpu": "100m", "memory": "128Mi"},
			"limits":   map[string]any{"cpu": 2, "memory": "1Gi"},
		},
		"affinity": map[string]any{"podAntiAffinity": map[string]any{
			"requiredDuringSchedulingIgnoredDuringExecution": []any{map[string]any{
				"topologyKey":   "kubernetes.io/hostname",
				"labelSelector": map[string]any{"matchLabels": map[string]any{"alertmanager": "main"}},
			}},
		}},
		"tolerations": []any{map[string]any{"key": "dedicated", "operator": "Equal", "value": "monitoring", "effect": "NoSchedule"}},
		"topologySpreadConstraints": []any{map[string]any{
			"maxSkew": 1, "topologyKey": "topology.kubernetes.io/zone", "whenUnsatisfiable": "ScheduleAnyway",
			"labelSelector": map[string]any{"matchLabels": map[string]any{"alertmanager": "main"}},
		}},
		"securityContext":     map[string]any{"runAsNonRoot": true, "runAsUser": 1000, "fsGroup": 2000},
		"dnsPolicy":           "None",
		"dnsConfig":           map[string]any{"nameservers": []any{"192.0.2.53"}, "searches": []any{"example.com"}, "options": []any{map[string]any{"name": "ndots", "value": "2"}}},
		"enableServiceLinks":  false,
		"serviceName":         "alertmanager",
		"serviceAccountName":  "alertmanager",
		"listenLocal":         true,
		"podManagementPolicy": "OrderedReady",
		"updateStrategy":      map[string]any{"type": "RollingUpdate", "rollingUpdate": map[string]any{"maxUnavailable": 1}},
		"containers": []any{
			// A patch of the container the operator generates: no image.
			map[string]any{"name": "alertmanager", "readinessProbe": map[string]any{"periodSeconds": 5}},
			map[string]any{
				"name": "proxy", "image": "registry.example/team/proxy:1.2.3",
				"resources":       map[string]any{"limits": map[string]any{"cpu": "500m", "memory": "64Mi"}},
				"securityContext": map[string]any{"capabilities": map[string]any{"drop": []any{"ALL"}}},
			},
			// The reloader's patch, with an image from the allowed registry.
			map[string]any{"name": "config-reloader", "image": amReloader},
		},
		"initContainers": []any{
			map[string]any{"name": "prepare", "image": "registry.example/team/prepare:1.0.0"},
			map[string]any{"name": "init-config-reloader", "image": amReloader},
		},
		"priorityClassName":                   "monitoring",
		"additionalPeers":                     []any{"alertmanager.other.example.com:9094"},
		"clusterAdvertiseAddress":             "192.0.2.10:9094",
		"clusterGossipInterval":               "200ms",
		"clusterLabel":                        "main",
		"clusterPushpullInterval":             "1m",
		"clusterPeerTimeout":                  "15s",
		"clusterPeerName":                     "$(POD_NAME)",
		"portName":                            "http-web",
		"forceEnableClusterMode":              true,
		"alertmanagerConfigSelector":          map[string]any{"matchLabels": map[string]any{"alertmanager": "main"}},
		"alertmanagerConfigNamespaceSelector": map[string]any{"matchExpressions": []any{map[string]any{"key": "team", "operator": "In", "values": []any{"payments"}}}},
		"alertmanagerConfigMatcherStrategy":   map[string]any{"type": "None"},
		"minReadySeconds":                     0,
		"hostAliases":                         []any{map[string]any{"ip": "192.0.2.20", "hostnames": []any{"smtp.internal"}}},
		"web": map[string]any{
			"tlsConfig": webTLS, "httpConfig": map[string]any{"http2": true},
			"getConcurrency": 0, "timeout": 30, "corsOrigin": "https://ui.example.com",
		},
		"limits": map[string]any{"maxSilences": 100, "maxPerSilenceBytes": "1MB"},
		"clusterTLS": map[string]any{
			"server": webTLS,
			"client": map[string]any{
				"ca":   map[string]any{"configMap": secretKey("alertmanager-ca", "ca.crt")},
				"cert": map[string]any{"secret": secretKey("alertmanager-client", "tls.crt")}, "keySecret": secretKey("alertmanager-client", "tls.key"),
				"serverName": "alertmanager",
			},
		},
		"alertmanagerConfiguration": map[string]any{
			"name": "main",
			"global": map[string]any{
				"resolveTimeout": "5m",
				"smtp": map[string]any{
					"from": "alerts@example.com", "smartHost": map[string]any{"host": "smtp.example.com", "port": "587"},
					"authUsername": "alerts", "authPassword": secretKey("smtp", "password"),
				},
			},
			"templates": []any{map[string]any{"configMap": secretKey("alertmanager-templates", "main.tmpl")}},
		},
		"automountServiceAccountToken":  false,
		"enableFeatures":                []any{"classic-mode"},
		"additionalArgs":                []any{map[string]any{"name": "log.level", "value": "debug"}},
		"terminationGracePeriodSeconds": 0,
		"hostUsers":                     false,
	}
}

// alertmanagerReaches names references of the full fixture's object that the
// copy test must find (TestPolicyFreeKinds_GenerateCopies).
var alertmanagerReaches = []string{
	".Spec.PodMetadata", ".Spec.PodMetadata.Labels", ".Spec.PodMetadata.Annotations", ".Spec.Image", ".Spec.Replicas",
	".Spec.Storage", ".Spec.Storage.VolumeClaimTemplate.EmbeddedObjectMetadata.Labels",
	".Spec.Storage.VolumeClaimTemplate.Spec.Resources.Requests", ".Spec.Volumes", ".Spec.Volumes[0].VolumeSource.EmptyDir",
	".Spec.NodeSelector", ".Spec.Resources.Limits", ".Spec.Affinity", ".Spec.SecurityContext", ".Spec.SecurityContext.RunAsUser",
	".Spec.DNSConfig", ".Spec.DNSConfig.Options", ".Spec.UpdateStrategy", ".Spec.UpdateStrategy.RollingUpdate.MaxUnavailable",
	".Spec.Containers", ".Spec.Containers[0].ReadinessProbe", ".Spec.Containers[1].SecurityContext.Capabilities.Drop",
	".Spec.InitContainers", ".Spec.AlertmanagerConfigSelector", ".Spec.AlertmanagerConfigNamespaceSelector.MatchExpressions[0].Values",
	".Spec.MinReadySeconds", ".Spec.HostAliases[0].Hostnames", ".Spec.Web", ".Spec.Web.Timeout", ".Spec.Limits.MaxSilences",
	".Spec.ClusterTLS", ".Spec.AlertmanagerConfiguration", ".Spec.AlertmanagerConfiguration.Global.SMTPConfig.SmartHost",
	".Spec.AlertmanagerConfiguration.Templates", ".Spec.AdditionalArgs", ".Spec.TerminationGracePeriodSeconds", ".Spec.HostUsers",
}

// alertmanagerRefusals are the kind's refusal cases with or without an
// environment policy (TestPolicyFreeKinds_Refusals). The kind requires no
// top-level field.
func alertmanagerRefusals(notA string) []struct {
	name  string
	props map[string]any
	want  string
} {
	const deprecated = ": not authorable: the Prometheus operator deprecates the field, and composes the image it yields outside what the object states; use image"
	container := func(c map[string]any) map[string]any { return map[string]any{"containers": []any{c}} }
	smtp := func(smartHost map[string]any) map[string]any {
		return map[string]any{"alertmanagerConfiguration": map[string]any{"global": map[string]any{"smtp": map[string]any{"smartHost": smartHost}}}}
	}
	return []struct {
		name  string
		props map[string]any
		want  string
	}{
		{"unknown key", map[string]any{"replicaCount": 3}, notA + "monitoring.coreos.com/v1 AlertmanagerSpec"},
		{"the object's spec", map[string]any{"spec": map[string]any{"replicas": 3}}, notA},
		{"replicas a string", map[string]any{"replicas": "three"}, notA},
		{"storage sub-key", map[string]any{"storage": map[string]any{"size": "10Gi"}}, notA},
		{"container sub-key", container(map[string]any{"name": "proxy", "registry": "registry.example"}), notA},
		{"bad quantity", map[string]any{"resources": map[string]any{"limits": map[string]any{"cpu": "lots"}}}, notA},
		{"null container", map[string]any{"containers": []any{map[string]any{"name": "proxy"}, nil}}, "containers[1]"},
		{"two spellings", map[string]any{"replicas": 1, "Replicas": 2}, "sets the same field as"},

		{"baseImage", map[string]any{"baseImage": "registry.example/prometheus/alertmanager"}, "baseImage" + deprecated},
		{"tag", map[string]any{"image": "registry.example/prometheus/alertmanager:v0.28.1", "tag": "v0.28.1"}, "tag" + deprecated},
		{"sha", map[string]any{"sha": "0123456789abcdef"}, "sha" + deprecated},

		{"argument without a name", map[string]any{"additionalArgs": []any{map[string]any{"value": "debug"}}}, "additionalArgs[0].name: required"},
		// A server or a client left out is written empty, and the operator's
		// check of the TLS blocks refuses it before the required list does.
		{"cluster TLS without a server", map[string]any{"clusterTLS": map[string]any{"client": amTLS}}, "clusterTLS.server: TLS private key must be defined"},
		{"cluster TLS without a client", map[string]any{"clusterTLS": map[string]any{"server": amTLS}}, "clusterTLS.client.cert: required"},
		{"DNS option without a name", map[string]any{"dnsConfig": map[string]any{"options": []any{map[string]any{"value": "2"}}}}, "dnsConfig.options[0].name: required"},
		{"host alias without an address", map[string]any{"hostAliases": []any{map[string]any{"hostnames": []any{"smtp.internal"}}}}, "hostAliases[0].ip: required"},
		{"a later host alias without host names", map[string]any{"hostAliases": []any{
			map[string]any{"ip": "192.0.2.20", "hostnames": []any{"smtp.internal"}}, map[string]any{"ip": "192.0.2.21"},
		}}, "hostAliases[1].hostnames: required"},
		{"update strategy without a type", map[string]any{"updateStrategy": map[string]any{"rollingUpdate": map[string]any{"maxUnavailable": 1}}}, "updateStrategy.type: required"},
		{"smart host without a host", smtp(map[string]any{"port": "587"}), "alertmanagerConfiguration.global.smtp.smartHost.host: required"},
		{"smart host without a port", smtp(map[string]any{"host": "smtp.example.com"}), "alertmanagerConfiguration.global.smtp.smartHost.port: required"},

		{"image without a tag", map[string]any{"image": "registry.example/prometheus/alertmanager"},
			`image: image "registry.example/prometheus/alertmanager" rejected: no tag or digest specified`},
		{"image tagged latest", map[string]any{"image": "registry.example/prometheus/alertmanager:latest"},
			`image: image "registry.example/prometheus/alertmanager:latest" rejected: :latest tag not allowed`},
		{"container image tagged latest", container(map[string]any{"name": "proxy", "image": "registry.example/team/proxy:latest"}),
			`containers[0] "proxy": image "registry.example/team/proxy:latest" rejected: :latest tag not allowed`},
		{"init container image without a tag", map[string]any{"initContainers": []any{map[string]any{"name": "prepare", "image": "registry.example/team/prepare"}}},
			`initContainers[0] "prepare": image "registry.example/team/prepare" rejected: no tag or digest specified`},
		{"image volume tagged latest", map[string]any{"volumes": []any{map[string]any{"name": "data", "image": map[string]any{"reference": "registry.example/team/data:latest"}}}},
			`"registry.example/team/data:latest" rejected: :latest tag not allowed`},
		{"request over its limit", map[string]any{"resources": map[string]any{
			"requests": map[string]any{"cpu": "2"}, "limits": map[string]any{"cpu": "1"},
		}}, "resources: cpu: request 2 must not exceed limit 1"},
		// An unnamed entry merges into no generated container, so its block is
		// checked alone, as is any added container's.
		{"request over its limit in an unnamed container", container(map[string]any{"name": "", "image": "registry.example/team/proxy:v1", "resources": map[string]any{
			"requests": map[string]any{"cpu": "2"}, "limits": map[string]any{"cpu": "1"},
		}}), `containers[0] "": resources: cpu: request 2 must not exceed limit 1`},
		{"request over its limit in an unnamed init container beside a merged patch", map[string]any{
			"containers":     []any{map[string]any{"name": "alertmanager", "resources": map[string]any{"limits": map[string]any{"cpu": "1"}}}},
			"initContainers": []any{map[string]any{"name": "", "image": "registry.example/team/prepare:v1", "resources": map[string]any{"requests": map[string]any{"cpu": "2"}, "limits": map[string]any{"cpu": "1"}}}},
		}, `initContainers[0] "": resources: cpu: request 2 must not exceed limit 1`},
		// An image without its version: the operator chooses the flags for
		// its own default version (pkg/alertmanager/statefulset.go:272 and
		// :383-392 at v0.94.1), so a v0.28.1 image would be passed a flag of
		// v0.30.0.
		{"image without a version", map[string]any{"image": "quay.io/prometheus/alertmanager:v0.28.1"},
			"version: required where image, or an entry of containers named alertmanager, names the image"},
		{"image of a patch without a version", container(map[string]any{"name": "alertmanager", "image": "quay.io/prometheus/alertmanager:v0.28.1"}),
			"version: required where image, or an entry of containers named alertmanager, names the image"},
		// The operator mounts the data volume under the claim template's name
		// whatever arm is in use, and creates it under its own for emptyDir
		// and ephemeral (statefulset.go:174-198 and :531-535).
		{"a named claim template beside emptyDir", map[string]any{"storage": map[string]any{
			"emptyDir":            map[string]any{},
			"volumeClaimTemplate": map[string]any{"metadata": map[string]any{"name": "data"}, "spec": amClaim},
		}}, `storage.volumeClaimTemplate.metadata.name: "data" beside storage.emptyDir or storage.ephemeral`},
		{"a named claim template beside ephemeral", map[string]any{"storage": map[string]any{
			"ephemeral": map[string]any{"volumeClaimTemplate": map[string]any{"spec": map[string]any{
				"accessModes": []any{"ReadWriteOnce"}, "resources": amClaim["resources"],
			}}},
			"volumeClaimTemplate": map[string]any{"metadata": map[string]any{"name": "data"}, "spec": amClaim},
		}}, `storage.volumeClaimTemplate.metadata.name: "data" beside storage.emptyDir or storage.ephemeral`},
		// A volume named as one the operator adds to the pods
		// (statefulset.go:215, :510-529, :617-690, :698-738).
		{"a volume named as the configuration's", amVolume("config-volume"),
			`volumes[0] "config-volume": the name is a volume the Prometheus operator adds to every Alertmanager's pods`},
		{"a volume named as the web configuration's", amVolume("web-config"),
			`volumes[0] "web-config": the name is a volume the Prometheus operator adds`},
		{"a volume named as a listed Secret's", withAmVolume(map[string]any{"secrets": []any{"Alert.TLS"}}, "secret-alert-tls"),
			`volumes[0] "secret-alert-tls": the name is the volume the Prometheus operator adds for secrets[0]`},
		{"a volume named as a listed ConfigMap's", withAmVolume(map[string]any{"configMaps": []any{"templates"}}, "configmap-templates"),
			`volumes[0] "configmap-templates": the name is the volume the Prometheus operator adds for configMaps[0]`},
		{"a volume named as the templates'", withAmVolume(map[string]any{"alertmanagerConfiguration": map[string]any{
			"name": "global", "templates": []any{map[string]any{"configMap": map[string]any{"name": "templates", "key": "slack.tmpl"}}},
		}}, "notification-templates"),
			`volumes[0] "notification-templates": the name is the volume the Prometheus operator adds for alertmanagerConfiguration.templates`},
		{"a volume named as the data volume", amVolume("alertmanager-fast-db"),
			`volumes[0] "alertmanager-fast-db": the name is the data volume's, which the Prometheus operator adds to the pods, and the API refuses a pod with two volumes of one name`},
		{"a volume named as the claim template's", withAmVolume(map[string]any{"storage": map[string]any{
			"volumeClaimTemplate": map[string]any{"metadata": map[string]any{"name": "data"}, "spec": amClaim},
		}}, "data"), `volumes[0] "data": the name is the data volume's claim template's, and the StatefulSet controller replaces a volume of that name with the claim`},
		// A version the operator fails the reconcile on (operator.go:902-909,
		// statefulset.go:284).
		{"a version that does not parse", map[string]any{"version": "banana"},
			`version: "banana" is not a version the Prometheus operator can parse`},
		{"a version under 0.15.0", map[string]any{"version": "v0.14.0"},
			`version: "v0.14.0" is not supported by the Prometheus operator`},
		{"a version of major version 1", map[string]any{"version": "v1.0.0"},
			`version: "v1.0.0" is not supported by the Prometheus operator`},
		// An external URL Alertmanager exits on at startup, though the operator
		// passes it on unchanged (go-kure/launcher#948): one of a scheme other
		// than http or https from v0.19.0, and of the operator's default where
		// version is unset, and one net/url cannot parse at any version.
		{"an externalUrl of another scheme", map[string]any{"externalUrl": "ftp://alerts.example.com"},
			"externalUrl: not a URL of scheme http or https: the Prometheus operator passes it to Alertmanager, which exits at startup on any other; name such a URL, or leave it unset"},
		{"an externalUrl without a scheme", map[string]any{"externalUrl": "alerts.example.com"},
			"externalUrl: not a URL of scheme http or https"},
		{"an externalUrl of another scheme at v0.19.0", map[string]any{"version": "v0.19.0", "externalUrl": "ftp://alerts.example.com"},
			"externalUrl: not a URL of scheme http or https"},
		// Its prerelease refuses the scheme already (main.go:542-543 at v0.19.0-rc.0).
		{"an externalUrl of another scheme at v0.19.0-rc.0", map[string]any{"version": "v0.19.0-rc.0", "externalUrl": "ftp://alerts.example.com"},
			"externalUrl: not a URL of scheme http or https"},
		{"an externalUrl that does not parse", map[string]any{"externalUrl": "http://[::1"},
			"externalUrl: not a URL Go's net/url can parse: the Prometheus operator passes it to Alertmanager, which then exits at startup; name a valid URL, or leave it unset"},
		{"an externalUrl that does not parse before v0.19.0", map[string]any{"version": "v0.18.0", "externalUrl": "http://[::1"},
			"externalUrl: not a URL Go's net/url can parse"},
		// A cluster advertise address Alertmanager exits on where the cluster
		// runs (go-kure/launcher#950): one net.SplitHostPort refuses, a port
		// strconv.Atoi refuses, and a host memberlist's net.ParseIP refuses;
		// at replicas other than 1, 0 included, and with forceEnableClusterMode.
		{"a cluster advertise address without a port", map[string]any{"replicas": 3, "clusterAdvertiseAddress": "10.0.0.1"},
			"clusterAdvertiseAddress: not an IP address and a numeric port, written as host:port: the Prometheus operator passes it to Alertmanager, which exits at startup on any other where its cluster runs, as it does at replicas other than 1 or with forceEnableClusterMode; name such an address, or leave it unset"},
		{"a cluster advertise address of a named port", map[string]any{"replicas": 3, "clusterAdvertiseAddress": "10.0.0.1:mesh"},
			"clusterAdvertiseAddress: not an IP address and a numeric port"},
		// Atoi on the 32-bit armv7 image refuses a port above 2147483647.
		{"a cluster advertise address of a port over 32 bits", map[string]any{"replicas": 3, "clusterAdvertiseAddress": "10.0.0.1:2147483648"},
			"clusterAdvertiseAddress: not an IP address and a numeric port"},
		{"a cluster advertise address of a host name", map[string]any{"replicas": 3, "clusterAdvertiseAddress": "alerts.example.com:9094"},
			"clusterAdvertiseAddress: not an IP address and a numeric port"},
		{"a cluster advertise address of an IPv6 address unbracketed", map[string]any{"replicas": 3, "clusterAdvertiseAddress": "fd00::1:9094"},
			"clusterAdvertiseAddress: not an IP address and a numeric port"},
		{"a cluster advertise address at zero replicas", map[string]any{"replicas": 0, "clusterAdvertiseAddress": "10.0.0.1"},
			"clusterAdvertiseAddress: not an IP address and a numeric port"},
		{"a cluster advertise address with the cluster forced on", map[string]any{"forceEnableClusterMode": true, "clusterAdvertiseAddress": "10.0.0.1"},
			"clusterAdvertiseAddress: not an IP address and a numeric port"},
		// Releases from v0.28.0 on, its rc.0 included, are built with Go 1.23
		// or later, whose net.ParseIP refuses leading zeros in an IPv4 number
		// and in an IPv6 group of more than four digits; so is the operator's
		// default, where version is unset. Before v0.28.0 only host:port and a
		// numeric port are held.
		{"a cluster advertise address with leading zeros", map[string]any{"replicas": 3, "clusterAdvertiseAddress": "010.0.0.1:9094"},
			"clusterAdvertiseAddress: not an IP address and a numeric port"},
		{"a cluster advertise address of a long IPv6 group", map[string]any{"replicas": 3, "clusterAdvertiseAddress": "[fd00::00001]:9094"},
			"clusterAdvertiseAddress: not an IP address and a numeric port"},
		{"a cluster advertise address of a long IPv6 group at v0.28.0-rc.0", map[string]any{"version": "v0.28.0-rc.0", "replicas": 3, "clusterAdvertiseAddress": "[fd00::00001]:9094"},
			"clusterAdvertiseAddress: not an IP address and a numeric port"},
		{"a cluster advertise address of a host name at v0.34.0", map[string]any{"version": "v0.34.0", "replicas": 3, "clusterAdvertiseAddress": "alerts.example.com:9094"},
			"clusterAdvertiseAddress: not an IP address and a numeric port"},
		{"a cluster advertise address without a port before v0.28.0", map[string]any{"version": "v0.27.0", "replicas": 3, "clusterAdvertiseAddress": "10.0.0.1"},
			"clusterAdvertiseAddress: not an IP address and a numeric port"},
		// No Go's net.ParseIP takes a character outside hex digits, '.' and
		// ':', so a host name is refused at every version.
		{"a cluster advertise address of a host name before v0.28.0", map[string]any{"version": "v0.23.0", "replicas": 3, "clusterAdvertiseAddress": "alerts.example.com:9094"},
			"clusterAdvertiseAddress: not an IP address and a numeric port"},
		// The kubelet passes $$ as $ and $( without its closing parenthesis as
		// written, so neither is a reference it expands.
		{"a cluster advertise address of an escaped reference", map[string]any{"replicas": 3, "clusterAdvertiseAddress": "[$$(POD_IP)]:9094"},
			"clusterAdvertiseAddress: not an IP address and a numeric port"},
		{"a cluster advertise address of an unclosed reference", map[string]any{"replicas": 3, "clusterAdvertiseAddress": "[$(POD_IP]:9094"},
			"clusterAdvertiseAddress: not an IP address and a numeric port"},
		// No variable has an empty name or one with '=', so the kubelet passes
		// such a reference as written; a reference ends at the first ')'.
		{"a cluster advertise address of an empty reference", map[string]any{"replicas": 3, "clusterAdvertiseAddress": "[$()]:9094"},
			"clusterAdvertiseAddress: not an IP address and a numeric port"},
		{"a cluster advertise address of a reference of a name with =", map[string]any{"replicas": 3, "clusterAdvertiseAddress": "[$(a=b)]:9094"},
			"clusterAdvertiseAddress: not an IP address and a numeric port"},
		{"a cluster advertise address of a reference of a name beyond ASCII", map[string]any{"replicas": 3, "clusterAdvertiseAddress": "[$(é)]:9094"},
			"clusterAdvertiseAddress: not an IP address and a numeric port"},
		{"a cluster advertise address of an opener before the closer of a later reference", map[string]any{"replicas": 3, "clusterAdvertiseAddress": "[$(a=]:$(PORT)"},
			"clusterAdvertiseAddress: not an IP address and a numeric port"},
		// A web port name the API refuses on the container (statefulset.go:483-500).
		{"a port name over 15 characters", map[string]any{"portName": "alertmanager-web"},
			`portName: "alertmanager-web" is not a valid port name`},
		{"a port name of the mesh", map[string]any{"portName": "mesh-tcp"},
			`portName: "mesh-tcp" is the name of a port the Prometheus operator adds`},
		{"a port name of the governing Service", map[string]any{"portName": "tcp-mesh"},
			`portName: "tcp-mesh" is the name of a port of the governing Service the Prometheus operator creates`},
		// The operator rewrites a negative count to 0 (statefulset.go:137-139).
		{"negative replicas", map[string]any{"replicas": -1}, "replicas: -1 is below 0"},
		// A claim the API refuses (statefulset.go:191-212).
		{"a claim template without a storage request", map[string]any{"storage": map[string]any{
			"volumeClaimTemplate": map[string]any{"spec": map[string]any{"accessModes": []any{"ReadWriteOnce"}}},
		}}, "storage.volumeClaimTemplate.spec.resources.requests.storage: required where neither storage.emptyDir nor storage.ephemeral is set"},
		{"an empty storage", map[string]any{"storage": map[string]any{}},
			"storage.volumeClaimTemplate.spec.resources.requests.storage: required"},
		{"an ephemeral arm without a claim template", map[string]any{"storage": map[string]any{"ephemeral": map[string]any{}}},
			"storage.ephemeral.volumeClaimTemplate: required"},
		{"an ephemeral claim without access modes", map[string]any{"storage": map[string]any{"ephemeral": map[string]any{
			"volumeClaimTemplate": map[string]any{"spec": amClaim},
		}}}, "storage.ephemeral.volumeClaimTemplate.spec.accessModes: required"},
		{"an ephemeral claim without a storage request", map[string]any{"storage": map[string]any{"ephemeral": map[string]any{
			"volumeClaimTemplate": map[string]any{"spec": map[string]any{"accessModes": []any{"ReadWriteOnce"}}},
		}}}, "storage.ephemeral.volumeClaimTemplate.spec.resources.requests.storage: required"},
		// The API requires a positive storage request
		// (ValidatePersistentVolumeClaimSpec), which the operator passes on.
		{"a claim template requesting 0", map[string]any{"storage": map[string]any{
			"volumeClaimTemplate": map[string]any{"spec": map[string]any{"resources": map[string]any{"requests": map[string]any{"storage": "0"}}}},
		}}, "storage.volumeClaimTemplate.spec.resources.requests.storage: 0 is not above 0"},
		{"an ephemeral claim requesting 0", map[string]any{"storage": map[string]any{"ephemeral": map[string]any{
			"volumeClaimTemplate": map[string]any{"spec": map[string]any{"accessModes": []any{"ReadWriteOnce"}, "resources": map[string]any{"requests": map[string]any{"storage": "0"}}}},
		}}}, "storage.ephemeral.volumeClaimTemplate.spec.resources.requests.storage: 0 is not above 0"},
		// The operator names the data volume with the claim template's name on
		// that arm (statefulset.go:531-535); the StatefulSet controller
		// replaces the pod's volume of that name with the claim.
		{"a claim template name that is not a DNS-1123 label", map[string]any{"storage": map[string]any{
			"volumeClaimTemplate": map[string]any{"metadata": map[string]any{"name": "data.disk"}, "spec": amClaim},
		}}, `storage.volumeClaimTemplate.metadata.name: "data.disk" is not a DNS-1123 label`},
		{"a claim template named as the configuration's volume", map[string]any{"storage": map[string]any{
			"volumeClaimTemplate": map[string]any{"metadata": map[string]any{"name": "config-volume"}, "spec": amClaim},
		}}, `storage.volumeClaimTemplate.metadata.name: "config-volume" is a volume the Prometheus operator adds to every Alertmanager's pods, and the StatefulSet controller replaces`},
		{"a claim template named as a listed Secret's volume", map[string]any{"secrets": []any{"alerts"}, "storage": map[string]any{
			"volumeClaimTemplate": map[string]any{"metadata": map[string]any{"name": "secret-alerts"}, "spec": amClaim},
		}}, `storage.volumeClaimTemplate.metadata.name: "secret-alerts" is the volume the Prometheus operator adds for secrets[0]`},
		// The operator adds a volume for each entry, named by its own
		// ResourceNamer (statefulset.go:638-690).
		{"two Secrets the operator gives one volume name", map[string]any{"secrets": []any{"alerts.config", "alerts-config"}},
			`secrets[1] "alerts-config": the Prometheus operator names its volume "secret-alerts-config", which is the volume the Prometheus operator adds for secrets[0], and the API refuses a pod with two volumes of one name`},
		{"a ConfigMap listed twice", map[string]any{"configMaps": []any{"templates", "templates"}},
			`configMaps[1] "templates": the Prometheus operator names its volume "configmap-templates", which is the volume the Prometheus operator adds for configMaps[0]`},
		// The operator cuts the volume name to 63 characters, then checks it
		// (ResourceNamer.DNS1123Label): a cut after a - fails the reconcile.
		{"a Secret whose volume name is cut after a -", map[string]any{"secrets": []any{strings.Repeat("a", 55) + "-b"}},
			`secrets[0] "` + strings.Repeat("a", 55) + `-b": the Prometheus operator names its volume "secret-` + strings.Repeat("a", 55) + `-", which is not a DNS-1123 label`},
		{"a ConfigMap whose volume name is cut after a -", map[string]any{"configMaps": []any{strings.Repeat("c", 52) + "-d"}},
			`configMaps[0] "` + strings.Repeat("c", 52) + `-d": the Prometheus operator names its volume "configmap-` + strings.Repeat("c", 52) + `-", which is not a DNS-1123 label`},
		// The operator appends volumeMounts to its own (statefulset.go:692),
		// and the API refuses two mounts at one path.
		{"a mount at the data volume's path", map[string]any{"volumeMounts": []any{map[string]any{"name": "alertmanager-fast-db", "mountPath": "/alertmanager"}}},
			`volumeMounts[0] "/alertmanager": the mount path is a path the Prometheus operator mounts a volume at in every alertmanager container, and the API refuses a container with two mounts at one path`},
		{"a mount at the web configuration file", map[string]any{"volumeMounts": []any{map[string]any{"name": "extra", "mountPath": "/etc/alertmanager/web_config/web-config.yaml"}}},
			`volumeMounts[0] "/etc/alertmanager/web_config/web-config.yaml": the mount path is a path the Prometheus operator mounts a volume at`},
		{"a mount at a listed Secret's path", map[string]any{"secrets": []any{"alerts"}, "volumeMounts": []any{map[string]any{"name": "extra", "mountPath": "/etc/alertmanager/secrets/alerts"}}},
			`volumeMounts[0] "/etc/alertmanager/secrets/alerts": the mount path is the path the Prometheus operator mounts secrets[0] at`},
		{"a mount at the templates' path", map[string]any{
			"alertmanagerConfiguration": map[string]any{"name": "global", "templates": []any{map[string]any{"configMap": map[string]any{"name": "templates", "key": "slack.tmpl"}}}},
			"volumeMounts":              []any{map[string]any{"name": "extra", "mountPath": "/etc/alertmanager/templates"}},
		}, `volumeMounts[0] "/etc/alertmanager/templates": the mount path is the path the Prometheus operator mounts alertmanagerConfiguration.templates at`},
		// The API refuses two mounts at one path written alike.
		{"two mounts at one path", map[string]any{"volumeMounts": []any{
			map[string]any{"name": "extra", "mountPath": "/scratch"}, map[string]any{"name": "other", "mountPath": "/scratch"},
		}}, `volumeMounts[1] "/scratch": the mount path is that of volumeMounts[0] "/scratch", and the API refuses a container with two mounts at one path`},
		// The operator skips a template whose key it has projected
		// (statefulset.go:575-620), configMap or secret.
		{"two templates of one key", map[string]any{
			"alertmanagerConfiguration": map[string]any{"name": "global", "templates": []any{
				map[string]any{"configMap": map[string]any{"name": "templates", "key": "slack.tmpl"}},
				map[string]any{"secret": map[string]any{"name": "private", "key": "slack.tmpl"}},
			}},
		}, `alertmanagerConfiguration.templates[1].secret.key: "slack.tmpl" is the key alertmanagerConfiguration.templates[0].configMap.key names already, and the Prometheus operator skips a template whose key it has already loaded`},
		// BuildArgs fails the reconcile on an additional argument that names a
		// generated flag, or its negation (pkg/operator/argument.go:26-79).
		{"an argument naming a flag generated for every spec", map[string]any{"additionalArgs": []any{map[string]any{"name": "web.route-prefix", "value": "/am"}}},
			`additionalArgs[0] "web.route-prefix": the Prometheus operator generates the flag "web.route-prefix" for this spec, and fails to build the pods`},
		{"an argument negating a generated flag", map[string]any{"additionalArgs": []any{map[string]any{"name": "no-cluster.label"}}},
			`additionalArgs[0] "no-cluster.label": the Prometheus operator generates the flag "cluster.label" for this spec`},
		{"an argument naming the flag of a set field", map[string]any{"logLevel": "debug", "additionalArgs": []any{map[string]any{"name": "log.level", "value": "warn"}}},
			`additionalArgs[0] "log.level": the Prometheus operator generates the flag "log.level" for this spec`},
		{"an argument naming the peers of a replica", map[string]any{"additionalArgs": []any{map[string]any{"name": "cluster.peer", "value": "other:9094"}}},
			`additionalArgs[0] "cluster.peer": the Prometheus operator generates the flag "cluster.peer" for this spec`},
		// Below 0.27.0 the operator generates no enable-feature, so the
		// argument passes; the field it would come from is refused below
		// that version (alertmanagerVersionGates).
		{"an argument of the features with features before 0.27", map[string]any{"version": "v0.26.0", "enableFeatures": []any{"x"}, "additionalArgs": []any{map[string]any{"name": "enable-feature", "value": "y"}}},
			`enableFeatures: read by the Prometheus operator only for Alertmanager 0.27.0 and later`},
		// A feature flag Alertmanager exits on (go-kure/launcher#950): a name
		// its version does not take, an empty element of the list the operator
		// joins with ",", one empty element, which it passes as a flag without
		// a value, and classic-mode with utf8-strict-mode.
		{"one empty feature flag", map[string]any{"enableFeatures": []any{""}},
			`enableFeatures: one empty element: the Prometheus operator passes it as --enable-feature without a value, and Alertmanager exits at startup on a flag without its value; leave enableFeatures unset to enable no feature`},
		{"one empty feature flag after the table's versions", map[string]any{"version": "v0.36.0", "enableFeatures": []any{""}},
			`enableFeatures: one empty element`},
		// Below 0.27.0 the operator drops the list, the empty element too: the
		// version gate refuses it, and its refusal alone is returned.
		{"one empty feature flag before the operator passes them", map[string]any{"version": "v0.26.0", "enableFeatures": []any{""}},
			`enableFeatures: read by the Prometheus operator only for Alertmanager 0.27.0 and later; at version v0.26.0`},
		{"a feature flag no version takes", map[string]any{"enableFeatures": []any{"no-such-feature"}},
			`enableFeatures: not a feature flag of Alertmanager 0.35, at the operator's default version v0.35.1: the Prometheus operator passes the list joined with "," as --enable-feature, and Alertmanager exits at startup on an element it does not take, an empty one included; it takes alert-names-in-metrics, auto-gomemlimit, classic-mode, event-recorder, group-key-in-metrics, muted-alerts-in-nflog, receiver-name-in-metrics, utf8-strict-mode`},
		{"a feature flag dropped at 0.33", map[string]any{"version": "v0.33.0", "enableFeatures": []any{"auto-gomaxprocs"}},
			`enableFeatures: not a feature flag of Alertmanager 0.33, at version v0.33.0`},
		{"a feature flag added after the version", map[string]any{"version": "v0.32.3", "enableFeatures": []any{"event-recorder"}},
			`enableFeatures: not a feature flag of Alertmanager 0.32, at version v0.32.3`},
		{"a feature flag added after a prerelease's minor", map[string]any{"version": "v0.28.0-rc.0", "enableFeatures": []any{"alert-names-in-metrics"}},
			`enableFeatures: not a feature flag of Alertmanager 0.28, at version v0.28.0-rc.0`},
		{"an empty feature flag beside one", map[string]any{"enableFeatures": []any{"classic-mode", ""}},
			`enableFeatures: not a feature flag of Alertmanager 0.35`},
		{"two empty feature flags", map[string]any{"enableFeatures": []any{"", ""}},
			`enableFeatures: not a feature flag of Alertmanager 0.35`},
		{"an unknown feature flag after a comma", map[string]any{"enableFeatures": []any{"classic-mode,no-such-feature"}},
			`enableFeatures: not a feature flag of Alertmanager 0.35`},
		{"both matcher modes", map[string]any{"enableFeatures": []any{"classic-mode", "utf8-strict-mode"}},
			`enableFeatures: classic-mode with utf8-strict-mode: Alertmanager exits at startup on both; name one of them`},
		{"both matcher modes in one element at 0.27", map[string]any{"version": "v0.27.0", "enableFeatures": []any{"utf8-strict-mode,classic-mode"}},
			`enableFeatures: classic-mode with utf8-strict-mode`},
		// The kubelet passes $$ as $, so an escaped reference is a name as
		// written, which no version takes.
		{"a feature flag of an escaped reference", map[string]any{"enableFeatures": []any{"$$(AM_FEATURE)"}},
			`enableFeatures: not a feature flag of Alertmanager 0.35`},
		{"an escaped reference beside a feature flag", map[string]any{"enableFeatures": []any{"$$(AM_FEATURE)", "classic-mode"}},
			`enableFeatures: not a feature flag of Alertmanager 0.35`},
		// Alertmanager exits on an element no reference lies in whatever the
		// kubelet expands a reference in another element to.
		{"an unknown feature flag beside a reference", map[string]any{"enableFeatures": []any{"no-such-feature", "$(AM_FEATURE)"}},
			`enableFeatures: not a feature flag of Alertmanager 0.35, at the operator's default version v0.35.1`},
		{"an unknown feature flag after a reference of a name with a comma", map[string]any{"enableFeatures": []any{"$(A,B)", "no-such-feature"}},
			`enableFeatures: not a feature flag of Alertmanager 0.35`},
		{"an empty feature flag beside a reference", map[string]any{"enableFeatures": []any{"", "$(AM_FEATURE)"}},
			`enableFeatures: not a feature flag of Alertmanager 0.35`},
		{"an empty feature flag in an element before a reference", map[string]any{"enableFeatures": []any{"classic-mode,,$(X)"}},
			`enableFeatures: not a feature flag of Alertmanager 0.35`},
		{"an empty feature flag after a reference", map[string]any{"enableFeatures": []any{"$(X)", ""}},
			`enableFeatures: not a feature flag of Alertmanager 0.35`},
		{"both matcher modes beside a reference", map[string]any{"enableFeatures": []any{"classic-mode", "utf8-strict-mode", "$(X)"}},
			`enableFeatures: classic-mode with utf8-strict-mode`},
		// No variable has an empty name or one with '=', so the kubelet passes
		// such a reference as written.
		{"an empty reference", map[string]any{"enableFeatures": []any{"$()"}},
			`enableFeatures: not a feature flag of Alertmanager 0.35`},
		{"an empty reference beside a feature flag", map[string]any{"enableFeatures": []any{"$()", "classic-mode"}},
			`enableFeatures: not a feature flag of Alertmanager 0.35`},
		{"a reference of a name with =", map[string]any{"enableFeatures": []any{"$(a=b)"}},
			`enableFeatures: not a feature flag of Alertmanager 0.35`},
		// The first ')' closes the name "a=b,$(X", which no variable has.
		{"a reference in a reference of a name with =", map[string]any{"enableFeatures": []any{"$(a=b,$(X))"}},
			`enableFeatures: not a feature flag of Alertmanager 0.35`},
		{"an escaped reference beside a reference", map[string]any{"enableFeatures": []any{"$$(X),$(Y)"}},
			`enableFeatures: not a feature flag of Alertmanager 0.35`},
		// The API requires the names of a pod's init containers and containers
		// to be unique together.
		{"a container named as the generated init container", container(map[string]any{"name": "init-config-reloader", "image": "registry.example/team/proxy:1.2.3"}),
			`containers[0] "init-config-reloader": the name is also that of the init container the Prometheus operator generates, and the API refuses a pod whose init containers and containers share a name`},
		{"an init container named as a generated container", map[string]any{"initContainers": []any{map[string]any{"name": "config-reloader", "image": "registry.example/team/proxy:1.2.3"}}},
			`initContainers[0] "config-reloader": the name is that of a container the Prometheus operator generates, and the API refuses a pod whose init containers and containers share a name`},
		{"a name listed in both lists", map[string]any{
			"initContainers": []any{map[string]any{"name": "setup", "image": "registry.example/team/proxy:1.2.3"}},
			"containers":     []any{map[string]any{"name": "setup", "image": "registry.example/team/proxy:1.2.3"}},
		}, `containers[0] "setup": the name is also that of initContainers[0]`},
		// The API's pod rules across fields; the operator copies both fields
		// into the pod template.
		{"dnsPolicy None without a nameserver", map[string]any{"dnsPolicy": "None"},
			"dnsPolicy: None requires dnsConfig.nameservers with at least one entry; the API refuses the pods the Prometheus operator builds without one"},
		{"a pod-level HostProcess without the host network", map[string]any{"securityContext": map[string]any{"windowsOptions": map[string]any{"hostProcess": true}}},
			"securityContext.windowsOptions.hostProcess: hostNetwork must be true when hostProcess is true"},
		// The operator validates the TLS blocks before it builds the pods
		// (webconfig.New, clustertlsconfig.New).
		{"web TLS without a key", map[string]any{"web": map[string]any{"tlsConfig": map[string]any{"cert": amTLS["cert"]}}},
			"web.tlsConfig: TLS private key must be defined; the Prometheus operator refuses it and builds no pods"},
		{"cluster TLS whose server names no certificate", map[string]any{"clusterTLS": map[string]any{
			"server": map[string]any{"keySecret": amTLS["keySecret"]}, "client": amTLS,
		}}, "clusterTLS.server: TLS certificate must be defined"},
		{"cluster TLS whose client names no certificate", map[string]any{"clusterTLS": map[string]any{
			"server": amTLS, "client": map[string]any{"ca": amTLS["cert"]},
		}}, "clusterTLS.client.cert: required: the Prometheus operator refuses a client without a certificate"},
		// A patch's ports are merged by number (MergePatchContainers, a
		// strategic merge), so a port of a generated name at another number
		// is added beside the generated one.
		{"a patched port of the web port's name at another number", container(map[string]any{"name": "alertmanager", "ports": []any{map[string]any{"name": "web", "containerPort": 8080}}}),
			`containers[0] "alertmanager": ports[0] "web" at 8080/TCP: the Prometheus operator merges the patch's ports into the container's by number, which leaves another port of that name, the Prometheus operator's port at 9093/TCP, and the API refuses a container with two ports of one name`},
		{"a patched port of the authored web port name", map[string]any{"portName": "http", "containers": []any{map[string]any{"name": "alertmanager", "ports": []any{map[string]any{"name": "http", "containerPort": 8080}}}}},
			`containers[0] "alertmanager": ports[0] "http" at 8080/TCP: the Prometheus operator merges the patch's ports into the container's by number, which leaves another port of that name, the Prometheus operator's port at 9093/TCP`},
		{"a patched port of the reloader's name", container(map[string]any{"name": "config-reloader", "ports": []any{map[string]any{"name": "reloader-web", "containerPort": 9000}}}),
			`containers[0] "config-reloader": ports[0] "reloader-web" at 9000/TCP: the Prometheus operator merges the patch's ports into the container's by number, which leaves another port of that name, the Prometheus operator's port at 8080/TCP`},
		{"a patched port of the init reloader's name", map[string]any{"initContainers": []any{map[string]any{"name": "init-config-reloader", "ports": []any{map[string]any{"name": "reloader-init", "containerPort": 9000}}}}},
			`initContainers[0] "init-config-reloader": ports[0] "reloader-init" at 9000/TCP: the Prometheus operator merges the patch's ports into the container's by number, which leaves another port of that name, the Prometheus operator's port at 8081/TCP`},
		// A port at 9094 is merged into mesh-tcp, the first of that number,
		// and renames it, so mesh-udp at 9094/UDP stays beside the patch's
		// mesh-udp at 9000 (go-kure/launcher#947).
		{"a patch that renames mesh-tcp and adds a port of the mesh's UDP name", container(map[string]any{"name": "alertmanager", "ports": []any{
			map[string]any{"name": "gossip", "containerPort": 9094, "protocol": "TCP"},
			map[string]any{"name": "mesh-udp", "containerPort": 9000, "protocol": "UDP"},
		}}), `containers[0] "alertmanager": ports[1] "mesh-udp" at 9000/UDP: the Prometheus operator merges the patch's ports into the container's by number, which leaves another port of that name, the Prometheus operator's port at 9094/UDP`},
		// The patch renames the web port to a name the operator gives a port
		// listed after it; the patch's port is named.
		{"a patch that renames the web port to the mesh's UDP name", container(map[string]any{"name": "alertmanager", "ports": []any{map[string]any{"name": "mesh-udp", "containerPort": 9093}}}),
			`containers[0] "alertmanager": ports[0] "mesh-udp" at 9093/TCP: the Prometheus operator merges the patch's ports into the container's by number, which leaves another port of that name, the Prometheus operator's port at 9094/UDP`},
		// A patch port at the web port's number renames it, and a probe the
		// operator writes still names portName (statefulset.go:409-444): the
		// probe names a port the container does not have (go-kure/launcher#963).
		{"a patch that renames the web port", container(map[string]any{"name": "alertmanager", "ports": []any{httpPortAt(9093)}}),
			`containers[0] "alertmanager": ports[0] "http" at 9093/TCP renames the web port, whose name portName "web" the Prometheus operator's liveness and readiness probes name; those probes then name a port the container does not have and fail, which restarts the container and keeps the pod unready; keep the name portName gives the port, set portName to it, or give the patch those probes`},
		{"a patch that renames the authored web port", map[string]any{"portName": "alerts", "containers": []any{map[string]any{"name": "alertmanager", "ports": []any{httpPortAt(9093)}}}},
			`ports[0] "http" at 9093/TCP renames the web port, whose name portName "alerts" the Prometheus operator's liveness and readiness probes name`},
		// The invalid name is refused first.
		{"an invalid port name with a patch that renames the web port", map[string]any{"portName": "alertmanager-web", "containers": []any{map[string]any{"name": "alertmanager", "ports": []any{httpPortAt(9093)}}}},
			`portName: "alertmanager-web" is not a valid port name`},
		// A probe of the patch that sets a handler type replaces the
		// operator's handler; one that sets none keeps it (MergePatchContainers
		// and sanitizeProbeHandlers, pkg/k8s/merge.go:27-121).
		{"a patch that renames the web port and re-points the liveness probe only", container(map[string]any{"name": "alertmanager", "ports": []any{httpPortAt(9093)},
			"livenessProbe": probeOn("httpGet", "http")}),
			`containers[0] "alertmanager": ports[0] "http" at 9093/TCP renames the web port, whose name portName "web" the Prometheus operator's readiness probe names; that probe then names a port the container does not have and fails, which keeps the pod unready; keep the name portName gives the port, set portName to it, or give the patch that probe`},
		{"a patch that renames the web port and times the liveness probe only", container(map[string]any{"name": "alertmanager", "ports": []any{httpPortAt(9093)},
			"livenessProbe": map[string]any{"periodSeconds": 10}, "readinessProbe": probeOn("httpGet", 9093)}),
			`the Prometheus operator's liveness probe names; that probe then names a port the container does not have and fails, which restarts the container;`},
		{"a patch that renames the web port and points a probe at portName", container(map[string]any{"name": "alertmanager", "ports": []any{httpPortAt(9093)},
			"livenessProbe": probeOn("tcpSocket", 9093), "readinessProbe": probeOn("httpGet", "web")}),
			`the Prometheus operator's readiness probe names;`},
		{"a patch that renames the web port and gives a probe two handler types", container(map[string]any{"name": "alertmanager", "ports": []any{httpPortAt(9093)},
			"livenessProbe":  map[string]any{"exec": map[string]any{"command": []any{"true"}}, "httpGet": map[string]any{"port": "web"}},
			"readinessProbe": probeOn("httpGet", 9093)}),
			`the Prometheus operator's liveness probe names;`},
		{"two patched ports of one name", container(map[string]any{"name": "config-reloader", "ports": []any{
			map[string]any{"name": "metrics", "containerPort": 9000},
			map[string]any{"name": "metrics", "containerPort": 9001},
		}}), `containers[0] "config-reloader": ports[1] "metrics" at 9001/TCP: the Prometheus operator merges the patch's ports into the container's by number, which leaves another port of that name, ports[0] at 9000/TCP`},
		// Under listenLocal the operator gives config-reloader no port, and
		// the merge takes the patch's ports whole, two of one number
		// included.
		{"a patch of a portless container with two ports of one name", map[string]any{"listenLocal": true, "containers": []any{map[string]any{"name": "config-reloader", "ports": []any{
			map[string]any{"name": "metrics", "containerPort": 9000, "protocol": "TCP"},
			map[string]any{"name": "metrics", "containerPort": 9000, "protocol": "UDP"},
		}}}}, `containers[0] "config-reloader": ports[1] "metrics": the name is that of ports[0] already, and the API refuses a container with two ports of one name`},
		// The operator adds a container it does not generate as listed.
		{"a sidecar with two ports of one name", container(map[string]any{"name": "proxy", "image": "registry.example/team/proxy:1.2.3", "ports": []any{
			map[string]any{"name": "http", "containerPort": 8080},
			map[string]any{"name": "http", "containerPort": 8081},
		}}), `containers[0] "proxy": ports[1] "http": the name is that of ports[0] already, and the API refuses a container with two ports of one name`},
		{"two volumes of one name", map[string]any{"volumes": []any{
			map[string]any{"name": "scratch", "emptyDir": map[string]any{}},
			map[string]any{"name": "scratch", "emptyDir": map[string]any{}},
		}}, `volumes[1] "scratch": the name is listed already at volumes[0], and the API refuses a pod with two volumes of one name`},
		// The operator gets the governing Service by this name and fails the
		// reconcile where there is none (pkg/k8s/network.go:135-140). The
		// name is held to the package's Service-name rule, a DNS-1123 label
		// (go-kure/launcher#959); a leading digit is admitted (below).
		{"a serviceName that is not a DNS-1123 label", map[string]any{"serviceName": "Bad_Name"},
			`serviceName: "Bad_Name" is not a valid Service name, which must be a DNS-1123 label`},
		{"a dotted serviceName", map[string]any{"serviceName": "alerts.v1"},
			`serviceName: "alerts.v1" is not a valid Service name, which must be a DNS-1123 label`},
		// The CRD's quantity pattern admits a sign; the API refuses the
		// container the operator builds with it.
		{"a negative cpu request", map[string]any{"resources": map[string]any{"requests": map[string]any{"cpu": "-1"}}},
			"resources: cpu: request -1 is below 0"},
		{"a negative memory limit of a patch", container(map[string]any{"name": "alertmanager", "resources": map[string]any{"limits": map[string]any{"memory": "-1Gi"}}}),
			`resources with containers[0] "alertmanager" merged over it: resources: memory: limit -1Gi is below 0`},
		{"a negative limit of a sidecar", container(map[string]any{"name": "proxy", "image": "registry.example/team/proxy:1.2.3", "resources": map[string]any{"limits": map[string]any{"cpu": "-500m"}}}),
			`containers[0] "proxy": resources: cpu: limit -500m is below 0`},
		// The operator fills an unset memory request as 200Mi whatever the
		// limit (pkg/alertmanager/statefulset.go:144-149 at v0.94.1).
		{"memory limit under the operator's request", map[string]any{"resources": map[string]any{
			"limits": map[string]any{"memory": "100Mi"},
		}}, "resources: memory: the unset request the Prometheus operator fills as 200Mi must not exceed limit 100Mi; name a request no larger than the limit"},
		// The operator merges a patch of the alertmanager container over the
		// block it builds it with (statefulset.go:762 and :817), so the two are
		// held as one.
		{"memory limit of a patch under the operator's request", container(map[string]any{"name": "alertmanager", "resources": map[string]any{
			"limits": map[string]any{"memory": "64Mi"},
		}}), `resources with containers[0] "alertmanager" merged over it: memory: the unset request the Prometheus operator fills as 200Mi must not exceed limit 64Mi`},
		{"request of a patch over the spec's limit", map[string]any{
			"resources":  map[string]any{"limits": map[string]any{"memory": "100Mi"}},
			"containers": []any{map[string]any{"name": "alertmanager", "resources": map[string]any{"requests": map[string]any{"memory": "256Mi"}}}},
		}, `resources with containers[0] "alertmanager" merged over it: resources: memory: request 256Mi must not exceed limit 100Mi`},
		// Where both blocks name a key, the patch's value wins (mergedResources).
		{"request of a patch over the spec's request of one key", map[string]any{
			"resources":  map[string]any{"requests": map[string]any{"memory": "64Mi"}, "limits": map[string]any{"memory": "100Mi"}},
			"containers": []any{map[string]any{"name": "alertmanager", "resources": map[string]any{"requests": map[string]any{"memory": "256Mi"}}}},
		}, `resources with containers[0] "alertmanager" merged over it: resources: memory: request 256Mi must not exceed limit 100Mi`},
		{"limit of a patch over the spec's limit of one key", map[string]any{
			"resources":  map[string]any{"requests": map[string]any{"memory": "128Mi"}, "limits": map[string]any{"memory": "256Mi"}},
			"containers": []any{map[string]any{"name": "alertmanager", "resources": map[string]any{"limits": map[string]any{"memory": "64Mi"}}}},
		}, `resources with containers[0] "alertmanager" merged over it: resources: memory: request 128Mi must not exceed limit 64Mi`},
		{"extended resource of a patch with no limit in either block", container(map[string]any{"name": "alertmanager", "resources": map[string]any{
			"requests": map[string]any{"example.com/device": "1"},
		}}), `resources with containers[0] "alertmanager" merged over it: resources: example.com/device: limit must be set when request is set`},
		// The operator keeps the last entry of a name (MergePatchContainers,
		// pkg/k8s/merge.go at v0.94.1), so an earlier one would be held and not
		// run.
		{"a reloader listed twice", map[string]any{"containers": []any{
			map[string]any{"name": "config-reloader", "image": "registry.example/prometheus-operator/prometheus-config-reloader:v0.94.1"},
			map[string]any{"name": "config-reloader"},
		}}, `containers[1] "config-reloader": the name is listed already at containers[0], and the Prometheus operator keeps only the last entry of a name; list each container once`},
		{"the init reloader listed twice", map[string]any{"initContainers": []any{
			map[string]any{"name": "init-config-reloader", "image": "registry.example/prometheus-operator/prometheus-config-reloader:v0.94.1"},
			map[string]any{"name": "init-config-reloader"},
		}}, `initContainers[1] "init-config-reloader": the name is listed already at initContainers[0]`},
		{"alertmanager listed twice", map[string]any{"containers": []any{
			map[string]any{"name": "alertmanager", "image": "registry.example/prometheus/alertmanager:v0.28.1"},
			map[string]any{"name": "alertmanager"},
		}}, `containers[1] "alertmanager": the name is listed already at containers[0]`},
		{"a sidecar listed twice", map[string]any{"containers": []any{
			map[string]any{"name": "proxy", "image": "registry.example/team/proxy:1.2.3"},
			map[string]any{"name": "proxy", "image": "registry.example/team/proxy:1.2.3"},
		}}, `containers[1] "proxy": the name is listed already at containers[0]`},
		{"container request over its limit", container(map[string]any{"name": "proxy", "image": "registry.example/team/proxy:1.2.3", "resources": map[string]any{
			"requests": map[string]any{"memory": "2Gi"}, "limits": map[string]any{"memory": "1Gi"},
		}}), `containers[0] "proxy": resources: memory: request 2Gi must not exceed limit 1Gi`},
		// A listed container that patches none the operator generates is added
		// as written, and a pod cannot run one without an image.
		{"container without an image", container(map[string]any{"name": "proxy"}),
			`containers[0] "proxy": names no image, and the Prometheus operator generates no container of that name to merge it into; name an image, or the container it patches (alertmanager, config-reloader)`},
		{"init container without an image", map[string]any{"initContainers": []any{map[string]any{"name": "prepare"}}},
			`initContainers[0] "prepare": names no image, and the Prometheus operator generates no container of that name to merge it into; name an image, or the container it patches (init-config-reloader)`},
		{"init reloader's name in containers", container(map[string]any{"name": "init-config-reloader"}),
			`containers[0] "init-config-reloader": names no image`},
		{"the sidecar of a Prometheus", container(map[string]any{"name": "thanos-sidecar"}),
			`containers[0] "thanos-sidecar": names no image`},
		// A duration the operator discards (0 or less) is refused, naming the field.
		{"retention of 0", map[string]any{"retention": "0h"},
			`retention: "0h" is not a positive duration: the Prometheus operator ignores it and runs the pods as if the field were unset; name a positive one, or leave it unset`},
		{"gossip interval of 0", map[string]any{"clusterGossipInterval": "0s"}, `clusterGossipInterval: "0s" is not a positive duration`},
		{"push-pull interval of 0", map[string]any{"clusterPushpullInterval": "0"}, `clusterPushpullInterval: "0" is not a positive duration`},
		{"negative peer timeout", map[string]any{"clusterPeerTimeout": "-15s"}, `clusterPeerTimeout: "-15s" is not a positive duration`},
		// An authored 0 the type omits, on a container that patches one of the
		// operator's own as on any other.
		{"probe period of 0 on a patch", container(map[string]any{"name": "alertmanager", "readinessProbe": map[string]any{"periodSeconds": 0}}),
			"containers[0].readinessProbe.periodSeconds: 0 cannot be carried by the "},
		// An authored "" on a string of the operator's own types that the CRD defaults.
		{"empty portName", map[string]any{"portName": ""},
			`portName: "" cannot be carried by the Prometheus operator API types (the field is omitted when zero, so the API server would apply its default "web")`},
	}
}

// amImage is an image from the one registry ptStrictPolicy allows: under it an
// unset image is refused (TestAlertmanager_UnsetImage).
const amImage = "registry.example/prometheus/alertmanager:v0.28.1"

// amVersion is the version amImage runs.
const amVersion = "v0.28.1"

// amClaim is the spec of a claim template that claims storage, as the claim
// template arm in use must.
var amClaim = map[string]any{"resources": map[string]any{"requests": map[string]any{"storage": "1Gi"}}}

// amTLS is a server TLS configuration, of the web or of the cluster.
var amTLS = map[string]any{
	"keySecret": map[string]any{"name": "alerts-tls", "key": "tls.key"},
	"cert":      map[string]any{"secret": map[string]any{"name": "alerts-tls", "key": "tls.crt"}},
}

// httpPortAt is a patch port named http at number, which renames a web port
// the operator gives that number (go-kure/launcher#963).
func httpPortAt(number int) map[string]any {
	return map[string]any{"name": "http", "containerPort": number}
}

// renamedWebPortPatch is a containers list of one patch of container that
// renames its web port, at number, to http (httpPortAt), and sets each probe
// it names (startup, liveness, readiness) to probe.
func renamedWebPortPatch(container string, number int, probe map[string]any, probes ...string) []any {
	c := map[string]any{"name": container, "ports": []any{httpPortAt(number)}}
	for _, p := range probes {
		c[p+"Probe"] = probe
	}
	return []any{c}
}

// probeOn is a probe of a patch whose one handler, of type handler (httpGet,
// tcpSocket, grpc or exec), names port; exec names none.
func probeOn(handler string, port any) map[string]any {
	switch handler {
	case "exec":
		return map[string]any{"exec": map[string]any{"command": []any{"true"}}}
	case "httpGet":
		return map[string]any{"httpGet": map[string]any{"path": "/-/healthy", "port": port}}
	}
	return map[string]any{handler: map[string]any{"port": port}}
}

// amReloader is an image from that registry for the two config-reloader
// containers the operator generates: under ptStrictPolicy each is refused
// unless a listed entry patches it with an allowed image
// (TestAlertmanager_ReloaderImages).
const amReloader = "registry.example/prometheus-operator/prometheus-config-reloader:v0.94.1"

// amReloaders returns props with both reloaders patched with amReloader, so
// that a document built under ptStrictPolicy is not refused for them: an
// entry of a reloader's name that names no image takes it, and one is
// appended where the list has none. It names the version of amImage where
// props names none, as an authored image needs one. props is not changed.
func amReloaders(props map[string]any) map[string]any {
	out := maps.Clone(props)
	if _, named := out["version"]; !named {
		out["version"] = amVersion
	}
	for list, name := range map[string]string{"containers": "config-reloader", "initContainers": "init-config-reloader"} {
		entries, _ := out[list].([]any)
		entries = slices.Clone(entries)
		patched := false
		for i, entry := range entries {
			if c, ok := entry.(map[string]any); ok && c["name"] == name {
				patched = true
				if _, named := c["image"]; !named {
					c = maps.Clone(c)
					c["image"] = amReloader
					entries[i] = c
				}
			}
		}
		if !patched {
			entries = append(entries, map[string]any{"name": name, "image": amReloader})
		}
		out[list] = entries
	}
	return out
}

// amVolume is an Alertmanager that lists one emptyDir volume, named name.
func amVolume(name string) map[string]any {
	return withAmVolume(map[string]any{}, name)
}

// withAmVolume returns props with one emptyDir volume, named name, listed.
// props is not changed.
func withAmVolume(props map[string]any, name string) map[string]any {
	out := maps.Clone(props)
	out["volumes"] = []any{map[string]any{"name": name, "emptyDir": map[string]any{}}}
	return out
}

// amPatch is a listed entry that patches the alertmanager container with the
// resource block resources, and names no image.
func amPatch(resources map[string]any) map[string]any {
	return map[string]any{"name": "alertmanager", "resources": resources}
}

// alertmanagerOf builds the Alertmanager of props under the given policies, in
// turn (generateCoreKindUnder).
func alertmanagerOf(t *testing.T, props map[string]any, policies ...oam.EnvironmentPolicy) *monitoringv1.Alertmanager {
	t.Helper()
	obj := generateCoreKindUnder(t, &components.AlertmanagerHandler{}, "alertmanager", "main", props, policies...)
	am, ok := obj.(*monitoringv1.Alertmanager)
	if !ok {
		t.Fatalf("the kind built a %T, want an Alertmanager", obj)
	}
	return am
}

// TestAlertmanager_DeprecatedImageFields: baseImage, tag and sha are refused
// when not empty, whatever else is authored, without a policy, and are
// no property of the kind's schema. The check of the authored properties
// against that schema, which kurel build runs first, refuses each as an
// unsupported field, an empty one included; converted without that check, an
// empty one is the object an absent one is, and builds.
func TestAlertmanager_DeprecatedImageFields(t *testing.T) {
	h := &components.AlertmanagerHandler{}
	schema := h.PropertySchema()
	authoredErr := func(props map[string]any) error {
		app := &oam.Application{Spec: oam.ApplicationSpec{Components: []oam.Component{{Name: "main", Type: "alertmanager", Properties: props}}}}
		_, err := oam.NewTransformer(map[string]oam.ComponentHandler{"alertmanager": h}, nil).ValidateAuthoredProperties(app)
		return err
	}
	if err := authoredErr(map[string]any{"image": amImage}); err != nil {
		t.Fatalf("the authored check refuses a document with an image alone: %v", err)
	}
	for _, field := range []string{"baseImage", "tag", "sha"} {
		t.Run(field, func(t *testing.T) {
			if _, published := schema[field]; published {
				t.Errorf("the schema publishes %q, which the kind refuses", field)
			}
			want := field + ": not authorable: the Prometheus operator deprecates the field"
			for name, props := range map[string]map[string]any{
				"alone":         {field: "v0.28.1"},
				"beside image":  {field: "v0.28.1", "image": "registry.example/prometheus/alertmanager:v0.28.1"},
				"another value": {field: "registry.example/prometheus/alertmanager"},
			} {
				if err := coreKindErr(h, "alertmanager", "main", props); err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "use image") {
					t.Errorf("%s: err = %v, want one mentioning %q and \"use image\"", name, err, want)
				}
			}
			am := alertmanagerOf(t, map[string]any{field: ""})
			if am.Spec.BaseImage != "" || am.Spec.Tag != "" || am.Spec.SHA != "" {
				t.Errorf("an empty %s built baseImage %q, tag %q, sha %q; want none", field, am.Spec.BaseImage, am.Spec.Tag, am.Spec.SHA)
			}
			if err := authoredErr(map[string]any{field: ""}); err == nil || !strings.Contains(err.Error(), `unsupported field "`+field+`"`) {
				t.Errorf("an empty %s through the authored check: err = %v, want it refused as an unsupported field", field, err)
			}
		})
	}
}

// TestAlertmanager_ResourceRefusalNamesItsPathOnce: the checks on a resource
// block name it `resources` themselves, and the block of the alertmanager
// container is the property of that name, so its refusal carries the word once.
func TestAlertmanager_ResourceRefusalNamesItsPathOnce(t *testing.T) {
	for name, block := range map[string]map[string]any{
		"request over its limit":                {"requests": map[string]any{"cpu": "2"}, "limits": map[string]any{"cpu": "1"}},
		"extended request without a limit":      {"requests": map[string]any{"example.com/device": "1"}},
		"memory limit under the filled request": {"limits": map[string]any{"memory": "100Mi"}},
	} {
		err := coreKindErr(&components.AlertmanagerHandler{}, "alertmanager", "main", map[string]any{"resources": block})
		if err == nil || strings.Count(err.Error(), "resources: ") != 1 {
			t.Errorf("%s: err = %v, want one that names resources once", name, err)
		}
	}
}

// TestAlertmanager_Unauthored: a component that authors nothing builds an
// Alertmanager whose spec holds no image, no replica count and no storage, so
// the operator's own defaults apply and no policy default is written; and the
// two fields the type always encodes, empty.
func TestAlertmanager_Unauthored(t *testing.T) {
	two := int32(2)
	defaulting := &stubPolicy{
		defaultReplicas: &two, defaultCPURequest: "100m", defaultMemoryRequest: "64Mi",
		defaultCPULimit: "1", defaultMemoryLimit: "128Mi", defaultStorageSize: "1Gi",
	}
	am := alertmanagerOf(t, map[string]any{}, defaulting, nil)
	if am.Spec.Image != nil || am.Spec.Replicas != nil || am.Spec.Storage != nil {
		t.Errorf("image = %v, replicas = %v, storage = %v; want none of them written", am.Spec.Image, am.Spec.Replicas, am.Spec.Storage)
	}
	if len(am.Spec.Resources.Requests) != 0 || len(am.Spec.Resources.Limits) != 0 {
		t.Errorf("resources = %+v, want no default of the policy filled", am.Spec.Resources)
	}
	spec, _ := policyFreeJSON(t, am)["spec"].(map[string]any)
	want := map[string]any{"resources": map[string]any{}, "alertmanagerConfigMatcherStrategy": map[string]any{}}
	if !maps.EqualFunc(spec, want, func(a, b any) bool {
		am, aok := a.(map[string]any)
		bm, bok := b.(map[string]any)
		return aok && bok && len(am) == 0 && len(bm) == 0
	}) {
		t.Errorf("spec = %v, want %v: the two fields the type encodes whether or not they were authored", spec, want)
	}
}

// TestAlertmanager_AuthoredStorageWritesAClaimSkeleton: an authored storage
// block that names no claim template still encodes one, empty: the type holds
// it by value. The operator reads an emptyDir before it.
func TestAlertmanager_AuthoredStorageWritesAClaimSkeleton(t *testing.T) {
	am := alertmanagerOf(t, amReloaders(map[string]any{"image": amImage, "storage": map[string]any{"emptyDir": map[string]any{"sizeLimit": "1Ti"}}}), ptStrictPolicy())
	if am.Spec.Storage == nil || am.Spec.Storage.EmptyDir == nil {
		t.Fatalf("storage = %+v, want the authored emptyDir", am.Spec.Storage)
	}
	storage, _ := policyFreeJSON(t, am)["spec"].(map[string]any)["storage"].(map[string]any)
	if _, ok := storage["volumeClaimTemplate"]; !ok {
		t.Errorf("storage = %v, want the claim template the type always encodes", storage)
	}
}

// TestAlertmanager_PolicyRefusals: under an environment policy, what the spec
// says of the pods is refused as a workload kind's own fields are, with the
// class of the refusal and the path of the property. Without a policy the same
// component builds.
func TestAlertmanager_PolicyRefusals(t *testing.T) {
	const image = amImage
	container := func(list string, c map[string]any) map[string]any { return map[string]any{list: []any{c}} }
	claim := func(size string) map[string]any {
		return map[string]any{"volumeClaimTemplate": map[string]any{"spec": map[string]any{
			"accessModes": []any{"ReadWriteOnce"},
			"resources":   map[string]any{"requests": map[string]any{"storage": size}},
		}}}
	}
	cases := []struct {
		name  string
		props map[string]any
		class oam.RefusalClass
		want  string
	}{
		{"image outside the allowed registries", map[string]any{"image": "other.example/prometheus/alertmanager:v0.28.1"}, oam.RefusalRegistry, "image: "},
		{"replicas over the maximum", map[string]any{"replicas": 4}, oam.RefusalReplicaMaximum, "replicas 4 exceeds enforced maximum 3"},
		{"claim over the storage maximum", map[string]any{"storage": claim("1Ti")}, oam.RefusalStorageMaximum, "storage.volumeClaimTemplate.spec.resources.requests.storage"},
		{"ephemeral claim over the storage maximum", map[string]any{"storage": map[string]any{"ephemeral": claim("1Ti")}}, oam.RefusalStorageMaximum, "storage.ephemeral.volumeClaimTemplate.spec.resources.requests.storage"},
		{"cpu over the maximum", map[string]any{"resources": map[string]any{"limits": map[string]any{"cpu": "4"}}}, oam.RefusalResourceMaximum, "resources: "},
		{"memory request over the maximum", map[string]any{"resources": map[string]any{"requests": map[string]any{"memory": "2Gi"}}}, oam.RefusalResourceMaximum, "resources: "},
		{"host network", map[string]any{"hostNetwork": true}, oam.RefusalHostNamespace, "hostNetwork"},
		{"hostPath volume", map[string]any{"volumes": []any{map[string]any{"name": "host", "hostPath": map[string]any{"path": "/etc"}}}}, oam.RefusalHostPath, "hostPath"},
		{"volume claim over the storage maximum", map[string]any{"volumes": []any{map[string]any{"name": "big", "ephemeral": claim("1Ti")}}}, oam.RefusalStorageMaximum, "big"},
		{"image volume outside the allowed registries", map[string]any{"volumes": []any{map[string]any{"name": "data", "image": map[string]any{"reference": "other.example/team/data:1.0.0"}}}}, oam.RefusalRegistry, "other.example"},
		{"container image outside the allowed registries", container("containers", map[string]any{"name": "proxy", "image": "other.example/team/proxy:1.2.3"}), oam.RefusalRegistry, "proxy"},
		{"init container image outside the allowed registries", container("initContainers", map[string]any{"name": "prepare", "image": "other.example/team/prepare:1.0.0"}), oam.RefusalRegistry, "prepare"},
		{"container cpu over the maximum", container("containers", map[string]any{"name": "proxy", "image": "registry.example/team/proxy:1.2.3", "resources": map[string]any{"limits": map[string]any{"cpu": "4"}}}), oam.RefusalResourceMaximum, "proxy"},
		// A patch of a container the operator generates is held like any other.
		{"patch over the memory maximum", container("containers", map[string]any{"name": "config-reloader", "resources": map[string]any{"limits": map[string]any{"memory": "2Gi"}}}), oam.RefusalResourceMaximum, "config-reloader"},
		{"privileged patch", container("containers", map[string]any{"name": "alertmanager", "securityContext": map[string]any{"privileged": true}}), oam.RefusalPrivileged, "alertmanager"},
		{"privileged init container", container("initContainers", map[string]any{"name": "init-config-reloader", "securityContext": map[string]any{"privileged": true}}), oam.RefusalPrivileged, "init-config-reloader"},
		{"forbidden capability", container("containers", map[string]any{"name": "proxy", "image": "registry.example/team/proxy:1.2.3", "securityContext": map[string]any{"capabilities": map[string]any{"add": []any{"NET_ADMIN"}}}}), oam.RefusalContainerCapability, "NET_ADMIN"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			props := map[string]any{"image": image}
			maps.Copy(props, tc.props)
			props = amReloaders(props)
			_, err := pvTransform("alertmanager", &components.AlertmanagerHandler{}, props, ptStrictPolicy())
			rcWantClass(t, err, tc.class)
			if err != nil && !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want one mentioning %q", err, tc.want)
			}
			// Without a policy applied, the same component builds.
			alertmanagerOf(t, props)
		})
	}
}

// TestAlertmanager_HostNetwork: an authored true is carried under a policy that
// allows the host network and refused under one that does not
// (TestAlertmanager_PolicyRefusals); an authored false is the object an absent
// one is, since the type omits it.
func TestAlertmanager_HostNetwork(t *testing.T) {
	am := alertmanagerOf(t, amReloaders(map[string]any{"image": amImage, "hostNetwork": true}), hostNetworkOK{ptStrictPolicy()})
	if !am.Spec.HostNetwork {
		t.Error("hostNetwork = false, want the authored true under a policy that allows the host network")
	}
	off := alertmanagerOf(t, amReloaders(map[string]any{"image": amImage, "hostNetwork": false}), ptStrictPolicy())
	if spec, _ := policyFreeJSON(t, off)["spec"].(map[string]any); spec["hostNetwork"] != nil {
		t.Errorf("hostNetwork = %v, want it omitted: the API reads an absent one as false", spec["hostNetwork"])
	}
}

// TestAlertmanager_HostProcess: a pod-level securityContext that asks for a
// Windows HostProcess pod is refused under a policy that does not allow
// privileged containers, as on a workload kind.
func TestAlertmanager_HostProcess(t *testing.T) {
	props := amReloaders(map[string]any{
		"image":           amImage,
		"hostNetwork":     true,
		"securityContext": map[string]any{"windowsOptions": map[string]any{"hostProcess": true}},
	})
	h := &components.AlertmanagerHandler{}
	_, err := pvTransform("alertmanager", h, props, hostNetworkOK{ptStrictPolicy()})
	rcWantClass(t, err, oam.RefusalPrivileged)
	allowing := ptStrictPolicy()
	allowing.allowPrivileged = true
	if _, err := pvTransform("alertmanager", h, props, hostNetworkOK{allowing}); err != nil {
		t.Errorf("under a policy that allows privileged containers: %v, want it built", err)
	}
}

// TestAlertmanager_UnsetImage: a spec that names no image, a null one or an
// empty one leaves the image to the operator, which no registry allowlist
// reaches: it is refused with the registry class under a policy with allowed
// registries, and builds under one without and under none, where an unset or
// null image writes none. A listed container named for one the operator
// generates, as here, is merged into it and may name no image.
func TestAlertmanager_UnsetImage(t *testing.T) {
	patch := []any{amPatch(map[string]any{"requests": map[string]any{"memory": "64Mi"}, "limits": map[string]any{"memory": "64Mi"}})}
	h := &components.AlertmanagerHandler{}
	for name, props := range map[string]map[string]any{
		"unset": amReloaders(map[string]any{"version": "v0.28.1"}),
		"null":  amReloaders(map[string]any{"version": "v0.28.1", "image": nil}),
		"empty": amReloaders(map[string]any{"version": "v0.28.1", "image": ""}),
	} {
		t.Run(name, func(t *testing.T) {
			if name != "empty" {
				if am := alertmanagerOf(t, props); am.Spec.Image != nil {
					t.Errorf("image = %q under no policy, want none written", *am.Spec.Image)
				}
			}
			_, err := pvTransform("alertmanager", h, props, ptStrictPolicy())
			rcWantClass(t, err, oam.RefusalRegistry)
			if err != nil && !strings.Contains(err.Error(), "image: unset") {
				t.Errorf("err = %v, want one naming the unset image", err)
			}
			open := ptStrictPolicy()
			open.allowedRegistries = nil
			if _, err := pvTransform("alertmanager", h, props, open); err != nil {
				t.Errorf("under a policy without allowed registries: %v, want it built", err)
			}
		})
	}
	am := alertmanagerOf(t, amReloaders(map[string]any{
		"image":      amImage,
		"containers": patch,
	}), ptStrictPolicy())
	if am.Spec.Containers[0].Image != "" {
		t.Errorf("container image = %q, want none written", am.Spec.Containers[0].Image)
	}
}

// TestAlertmanager_PatchedImage: the operator merges an entry of containers
// named alertmanager into the container it generates, so an image named there
// is the one that runs. With image unset it answers for it: held to the
// allowed registries as any listed container's image is, and not refused as
// unset.
func TestAlertmanager_PatchedImage(t *testing.T) {
	h := &components.AlertmanagerHandler{}
	patched := func(image string) map[string]any {
		return amReloaders(map[string]any{"containers": []any{map[string]any{"name": "alertmanager", "image": image}}})
	}
	am := alertmanagerOf(t, patched(amImage), ptStrictPolicy())
	if am.Spec.Image != nil || am.Spec.Containers[0].Image != amImage {
		t.Errorf("image = %v, patch image = %q; want none and the authored one", am.Spec.Image, am.Spec.Containers[0].Image)
	}
	_, err := pvTransform("alertmanager", h, patched("other.example/prometheus/alertmanager:v0.28.1"), ptStrictPolicy())
	rcWantClass(t, err, oam.RefusalRegistry)
	if err != nil && !strings.Contains(err.Error(), "other.example") {
		t.Errorf("err = %v, want one naming the patch's image", err)
	}
	// The patch's image replaces image, which then never runs and is not
	// held, to the registries or to the tag rule.
	for _, image := range []string{"other.example/prometheus/alertmanager:v0.28.1", "registry.example/prometheus/alertmanager:latest"} {
		props := patched(amImage)
		props["image"] = image
		if _, err := pvTransform("alertmanager", h, props, ptStrictPolicy()); err != nil {
			t.Errorf("image %q replaced by a patch: %v, want it built", image, err)
		}
		alertmanagerOf(t, props)
	}
}

// TestAlertmanager_Name: the operator names the data volume
// alertmanager-<name>-db, unless a claim template's name names it, and each
// pod alertmanager-<name>-<ordinal>, labelled controller-revision-hash
// alertmanager-<name>-<hash>; the API refuses a pod whose volume name or
// hostname is not a DNS-1123 label, or whose label is over 63 characters with
// a hash of up to 10. A name any breaks is refused, naming the component or
// the objectName it came from; the longest the StatefulSet's name allows, 39
// characters, builds, and 47 where no replica runs.
func TestAlertmanager_Name(t *testing.T) {
	h := &components.AlertmanagerHandler{}
	long := strings.Repeat("a", 48)
	named := map[string]any{"storage": map[string]any{"volumeClaimTemplate": map[string]any{"metadata": map[string]any{"name": "data"}, "spec": amClaim}}}
	for name, tc := range map[string]struct {
		component string
		props     map[string]any
		want      string
	}{
		"a component name over 47 characters": {long, nil,
			`alertmanager "` + long + `": the component name is the Alertmanager's name, and the Prometheus operator names the data volume "alertmanager-` + long + `-db", which must be a DNS-1123 label`},
		"a dotted objectName": {"web", map[string]any{oam.ObjectNameProperty: "alerts.example"},
			`"alerts.example" is not a valid name for this Alertmanager: the Prometheus operator names the data volume "alertmanager-alerts.example-db"`},
		"a named claim template and a long name": {strings.Repeat("a", 50), named,
			`the pod of the last replica takes the hostname "alertmanager-` + strings.Repeat("a", 50) + `-0", which must be a DNS-1123 label`},
		"eleven replicas and 48 characters": {strings.Repeat("a", 48), map[string]any{"replicas": 11, "storage": named["storage"]},
			`the pod of the last replica takes the hostname "alertmanager-` + strings.Repeat("a", 48) + `-10"`},
		// alertmanager-<40> is 53 characters, and its pods' label 64 with a
		// hash of 10, which the volume and the hostname both allow.
		"a component name over 39 characters": {strings.Repeat("a", 40), nil,
			`the Prometheus operator names the StatefulSet "alertmanager-` + strings.Repeat("a", 40) + `", of 53 characters, and the StatefulSet controller labels each of its pods controller-revision-hash with that name, a - and a hash of up to 10 characters, which the API refuses beyond 63 characters; the StatefulSet's name must be at most 52`},
		"48 characters and a named template": {strings.Repeat("a", 48), named,
			`the Prometheus operator names the StatefulSet "alertmanager-` + strings.Repeat("a", 48) + `", of 61 characters`},
		"64 characters, no replica's pod and a named template": {"web", map[string]any{oam.ObjectNameProperty: strings.Repeat("a", 64), "replicas": 0, "storage": named["storage"]},
			`the Prometheus operator puts that name, of 64 characters, in a label its StatefulSet selects by`},
	} {
		t.Run(name, func(t *testing.T) {
			err := alertmanagerNamed(h, tc.component, tc.props)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want one mentioning %q", err, tc.want)
			}
		})
	}
	for name, tc := range map[string]struct {
		component string
		props     map[string]any
	}{
		"39 characters":                                        {strings.Repeat("a", 39), nil},
		"39 characters and a named template":                   {strings.Repeat("a", 39), named},
		"47 characters of no replica's pod":                    {strings.Repeat("a", 47), map[string]any{"replicas": 0}},
		"63 characters, no replica's pod and a named template": {"web", map[string]any{oam.ObjectNameProperty: strings.Repeat("a", 63), "replicas": 0, "storage": named["storage"]}},
		"a dotted name of no replica's pod":                    {"web", map[string]any{oam.ObjectNameProperty: "alerts.example", "replicas": 0, "storage": named["storage"]}},
	} {
		t.Run(name, func(t *testing.T) {
			if err := alertmanagerNamed(h, tc.component, tc.props); err != nil {
				t.Fatalf("err = %v, want it built", err)
			}
		})
	}
}

// TestAlertmanager_OperatorRunsIt: the specs beside each refusal of what the
// operator or the API would refuse or rewrite, that both run as written, build.
func TestAlertmanager_OperatorRunsIt(t *testing.T) {
	h := &components.AlertmanagerHandler{}
	for name, props := range map[string]map[string]any{
		"the least version supported":            {"version": "v0.15.0"},
		"an externalUrl of http with a path":     {"externalUrl": "http://alerts.example.com/am"},
		"an externalUrl of an upper-case scheme": {"externalUrl": "HTTPS://alerts.example.com"},
		// Alertmanager refuses another scheme only from v0.19.0 on.
		"an externalUrl of another scheme before v0.19.0": {"version": "v0.18.0", "externalUrl": "ftp://alerts.example.com"},
		"a version without its patch":                     {"version": "0.28"},
		"zero replicas":                                   {"replicas": 0},
		"a port name of 15 characters":                    {"portName": "alertmanagerweb"},
		"emptyDir alone":                                  {"storage": map[string]any{"emptyDir": map[string]any{}}},
		"two Secrets whose volumes differ":                {"secrets": []any{"alerts", "alerts-tls"}},
		"a Secret whose volume name is cut":               {"secrets": []any{strings.Repeat("a", 60)}},
		"a mount beside the operator's":                   {"secrets": []any{"alerts"}, "volumeMounts": []any{map[string]any{"name": "extra", "mountPath": "/etc/alertmanager/secrets/extra"}}, "volumes": []any{map[string]any{"name": "extra", "emptyDir": map[string]any{}}}},
		"the templates' path without templates":           {"volumeMounts": []any{map[string]any{"name": "extra", "mountPath": "/etc/alertmanager/templates"}}, "volumes": []any{map[string]any{"name": "extra", "emptyDir": map[string]any{}}}},
		"two mounts at different paths": {"volumeMounts": []any{map[string]any{"name": "extra", "mountPath": "/scratch"}, map[string]any{"name": "other", "mountPath": "/scratch/other"}},
			"volumes": []any{map[string]any{"name": "extra", "emptyDir": map[string]any{}}, map[string]any{"name": "other", "emptyDir": map[string]any{}}}},
		// The API compares mount paths as written; the runtime makes both
		// mounts, one of which may hide the other, the operator's included,
		// and on CRI-O only one of two the kubelet made equal, as data and
		// /data (go-kure/launcher#1050).
		"two mounts at one path written otherwise": {"volumeMounts": []any{map[string]any{"name": "extra", "mountPath": "/scratch/"}, map[string]any{"name": "other", "mountPath": "/scratch//"}},
			"volumes": []any{map[string]any{"name": "extra", "emptyDir": map[string]any{}}, map[string]any{"name": "other", "emptyDir": map[string]any{}}}},
		"two mounts at one path, one written relative": {"volumeMounts": []any{map[string]any{"name": "extra", "mountPath": "data"}, map[string]any{"name": "other", "mountPath": "/data"}},
			"volumes": []any{map[string]any{"name": "extra", "emptyDir": map[string]any{}}, map[string]any{"name": "other", "emptyDir": map[string]any{}}}},
		"a mount at the data volume's path with a trailing slash": {"volumeMounts": []any{map[string]any{"name": "extra", "mountPath": "/alertmanager/"}},
			"volumes": []any{map[string]any{"name": "extra", "emptyDir": map[string]any{}}}},
		"a claim template of its own name":      {"storage": map[string]any{"volumeClaimTemplate": map[string]any{"metadata": map[string]any{"name": "data"}, "spec": amClaim}}},
		"a request and a limit of 0":            {"resources": map[string]any{"requests": map[string]any{"cpu": "0"}, "limits": map[string]any{"cpu": "0"}}},
		"a claim template without access modes": {"storage": map[string]any{"volumeClaimTemplate": map[string]any{"spec": amClaim}}},
		"a claim template with access modes written empty": {"storage": map[string]any{"volumeClaimTemplate": map[string]any{"spec": map[string]any{
			"accessModes": []any{}, "resources": amClaim["resources"],
		}}}},
		// Where the cluster runs, Alertmanager takes an IP address and a
		// numeric port, an empty host, and a port Atoi takes that no socket has.
		"a cluster advertise address of IPv4":                    {"replicas": 3, "clusterAdvertiseAddress": "10.0.0.1:9094"},
		"a cluster advertise address of IPv6":                    {"replicas": 3, "clusterAdvertiseAddress": "[fd00::1]:9094"},
		"a cluster advertise address without its host":           {"replicas": 3, "clusterAdvertiseAddress": ":9094"},
		"a cluster advertise address of a signed port":           {"replicas": 3, "clusterAdvertiseAddress": "10.0.0.1:+80"},
		"a cluster advertise address of a large port":            {"replicas": 3, "clusterAdvertiseAddress": "10.0.0.1:99999"},
		"a cluster advertise address of the largest 32-bit port": {"replicas": 3, "clusterAdvertiseAddress": "10.0.0.1:2147483647"},
		// With the cluster off Alertmanager does not read it.
		"a cluster advertise address at one replica":    {"replicas": 1, "clusterAdvertiseAddress": "alerts.example.com"},
		"a cluster advertise address at unset replicas": {"clusterAdvertiseAddress": "alerts.example.com"},
		// The kubelet expands an environment variable's reference first: the
		// operator gives the container POD_IP.
		"a cluster advertise address of the pod's IP":                     {"replicas": 3, "clusterAdvertiseAddress": "[$(POD_IP)]:9094"},
		"a cluster advertise address of a reference after an escaped one": {"replicas": 3, "clusterAdvertiseAddress": "$$[$(AM_ADVERTISE)"},
		"a cluster advertise address of a reference after an empty one":   {"replicas": 3, "clusterAdvertiseAddress": "$()$(AM_ADVERTISE)"},
		// Before v0.28.0 Alertmanager is built with an older Go, whose rules
		// for an IP address the check does not model: the host is not judged.
		"a cluster advertise address of a long IPv6 group before v0.28.0":   {"version": "v0.27.0", "replicas": 3, "clusterAdvertiseAddress": "[fd00::00001]:9094"},
		"a cluster advertise address with leading zeros before v0.28.0":     {"version": "v0.23.0", "replicas": 3, "clusterAdvertiseAddress": "010.0.0.1:9094"},
		"a cluster advertise address of hex digits and dots before v0.28.0": {"version": "v0.23.0", "replicas": 3, "clusterAdvertiseAddress": "cafe.dead:9094"},
		"the operator's name for the data volume beside emptyDir": {"storage": map[string]any{
			"emptyDir":            map[string]any{},
			"volumeClaimTemplate": map[string]any{"metadata": map[string]any{"name": "alertmanager-fast-db"}},
		}},
		"a TLS credential's prefix without TLS": {"volumes": []any{map[string]any{"name": "web-config-tls-x", "emptyDir": map[string]any{}}}},
		"a TLS credential's prefix beside web TLS": {
			"web":     map[string]any{"tlsConfig": amTLS},
			"volumes": []any{map[string]any{"name": "web-config-tls-secret-key-web", "emptyDir": map[string]any{}}},
		},
		"a TLS credential's prefix beside cluster TLS": {
			"clusterTLS": map[string]any{"server": amTLS, "client": amTLS},
			"volumes":    []any{map[string]any{"name": "cluster-tls-server-config-x", "emptyDir": map[string]any{}}},
		},
		"two templates of distinct keys": {"alertmanagerConfiguration": map[string]any{"name": "global", "templates": []any{
			map[string]any{"configMap": map[string]any{"name": "templates", "key": "slack.tmpl"}},
			map[string]any{"secret": map[string]any{"name": "templates", "key": "email.tmpl"}},
		}}},
		"an argument of a flag the operator does not generate":       {"additionalArgs": []any{map[string]any{"name": "log.level", "value": "warn"}}},
		"an argument of the start delay":                             {"minReadySeconds": 30, "additionalArgs": []any{map[string]any{"name": "dispatch.start-delay", "value": "1m"}}},
		"an argument of the clustered listen address on one replica": {"additionalArgs": []any{map[string]any{"name": "cluster.listen-address", "value": "[$(POD_IP)]:9094"}}},
		"a patched port of the web port's name and number":           {"containers": []any{map[string]any{"name": "alertmanager", "ports": []any{map[string]any{"name": "web", "containerPort": 9093}}}}},
		// A web port renamed where no probe the operator writes names it
		// still: none is written under listenLocal, the name is portName's,
		// or the patch gives each probe a handler of its own
		// (go-kure/launcher#963).
		"a patch that renames the web port on a pod listening locally":   {"listenLocal": true, "containers": renamedWebPortPatch("alertmanager", 9093, nil)},
		"a patch that names the web port as portName does":               {"portName": "http", "containers": renamedWebPortPatch("alertmanager", 9093, nil)},
		"a patch that renames the web port and probes it by number":      {"serviceName": "metrics", "containers": renamedWebPortPatch("alertmanager", 9093, probeOn("httpGet", 9093), "liveness", "readiness")},
		"a patch that renames the web port and probes it by its name":    {"serviceName": "metrics", "containers": renamedWebPortPatch("alertmanager", 9093, probeOn("httpGet", "http"), "liveness", "readiness")},
		"a patch that renames the web port and probes it over TCP":       {"serviceName": "metrics", "containers": renamedWebPortPatch("alertmanager", 9093, probeOn("tcpSocket", 9093), "liveness", "readiness")},
		"a patch that renames the web port and probes it with a command": {"serviceName": "metrics", "containers": renamedWebPortPatch("alertmanager", 9093, probeOn("exec", nil), "liveness", "readiness")},
		"a patch that renames the web port and probes it over gRPC":      {"serviceName": "metrics", "containers": renamedWebPortPatch("alertmanager", 9093, probeOn("grpc", 9093), "liveness", "readiness")},
		"a patched port of the web port's name on a pod listening locally": {"listenLocal": true, "containers": []any{map[string]any{
			"name": "alertmanager", "ports": []any{map[string]any{"name": "web", "containerPort": 8080}},
		}}},
		// The merge by number renames the generated port at 8080 to metrics,
		// so reloader-web at 9000 is the only port of that name.
		"a patch that renames a generated port and reuses its name": {"containers": []any{map[string]any{"name": "config-reloader", "ports": []any{
			map[string]any{"name": "metrics", "containerPort": 8080},
			map[string]any{"name": "reloader-web", "containerPort": 9000},
		}}}},
		// reloader-web at 9000 is added, and metrics at 9000 is merged into
		// it, the first port of that number, and renames it
		// (go-kure/launcher#947).
		"a patch whose later port renames one it added": {"containers": []any{map[string]any{"name": "config-reloader", "ports": []any{
			map[string]any{"name": "reloader-web", "containerPort": 9000, "protocol": "TCP"},
			map[string]any{"name": "metrics", "containerPort": 9000, "protocol": "UDP"},
		}}}},
		// A port that names nothing keeps the name of the port it is merged
		// into.
		"a patched port without a name at the mesh's number": {"containers": []any{map[string]any{"name": "alertmanager", "ports": []any{map[string]any{"containerPort": 9094}}}}},
		// The operator generates cluster.peer-name from 0.30.0 and
		// cluster.label from 0.26.0 on; unversioned, the operator's default
		// v0.34.0 generates each.
		"an argument of the peer name before 0.30.0":     {"version": amVersion, "additionalArgs": []any{map[string]any{"name": "cluster.peer-name", "value": "custom"}}},
		"an argument of the cluster label before 0.26.0": {"version": "v0.25.0", "additionalArgs": []any{map[string]any{"name": "cluster.label", "value": "custom"}}},
		// The StatefulSet takes minReadySeconds at every version; only the
		// dispatch.start-delay flag waits for 0.30.0.
		"minReadySeconds before 0.30.0":                     {"version": "v0.29.0", "minReadySeconds": 10},
		"dnsPolicy None with a nameserver":                  {"dnsPolicy": "None", "dnsConfig": map[string]any{"nameservers": []any{"10.0.0.10"}}},
		"a pod-level HostProcess on the host network":       {"hostNetwork": true, "securityContext": map[string]any{"windowsOptions": map[string]any{"hostProcess": true}}},
		"a sidecar port of a generated port's name":         {"containers": []any{map[string]any{"name": "proxy", "image": "registry.example/team/proxy:1.2.3", "ports": []any{map[string]any{"name": "web", "containerPort": 8080}}}}},
		"the mesh's port name on a pod listening locally":   {"portName": "mesh-tcp", "listenLocal": true},
		"the Service's port name with a Service of its own": {"portName": "tcp-mesh", "serviceName": "alerts"},
		"an invalid port name written nowhere":              {"portName": "alertmanager-web", "listenLocal": true, "serviceName": "alerts"},
		// Feature flags of the version Alertmanager runs (go-kure/launcher#950),
		// unversioned the operator's default v0.35.1; the operator joins the
		// list with "," and Alertmanager splits it. Above the table's last
		// minor no name is refused.
		"feature flags of the operator's default":   {"enableFeatures": []any{"event-recorder", "group-key-in-metrics"}},
		"a feature flag dropped later, before it":   {"version": "v0.32.3", "enableFeatures": []any{"auto-gomaxprocs"}},
		"the feature flags of 0.27":                 {"version": "v0.27.0", "enableFeatures": []any{"classic-mode", "receiver-name-in-metrics"}},
		"two feature flags in one element":          {"enableFeatures": []any{"classic-mode,receiver-name-in-metrics"}},
		"no feature flag":                           {"enableFeatures": []any{}},
		"a feature flag after the table's versions": {"version": "v0.36.0", "enableFeatures": []any{"a-later-feature"}},
		// The kubelet expands a reference to a variable before Alertmanager
		// reads the list; the kind cannot see the value.
		"a feature flag of an environment variable": {"enableFeatures": []any{"$(AM_FEATURE)"}},
		"a reference beside a feature flag":         {"enableFeatures": []any{"classic-mode", "$(AM_FEATURE)"}},
		"a reference after a prefix":                {"enableFeatures": []any{"x$(AM_FEATURE)"}},
		"a reference before a suffix":               {"enableFeatures": []any{"$(AM_FEATURE)x"}},
		// The kubelet reads a reference to the first ')', a ',' in its name
		// included, here across the list's entries.
		"a reference of a name with a comma": {"enableFeatures": []any{"$(A,no-such-feature)"}},
		"a reference across two entries":     {"enableFeatures": []any{"$(A", "B)"}},
		// A DNS-1123 label, the package's Service-name rule
		// (go-kure/launcher#959).
		"a serviceName starting with a digit": {"serviceName": "1alerts"},
		"an ephemeral claim beside a dormant template": {"storage": map[string]any{
			"ephemeral": map[string]any{"volumeClaimTemplate": map[string]any{"spec": map[string]any{
				"accessModes": []any{"ReadWriteOnce"}, "resources": amClaim["resources"],
			}}},
			"volumeClaimTemplate": map[string]any{"spec": map[string]any{}},
		}},
	} {
		t.Run(name, func(t *testing.T) {
			if err := coreKindErr(h, "alertmanager", "fast", props); err != nil {
				t.Fatalf("err = %v, want it built", err)
			}
		})
	}
}

// TestAlertmanager_ExternalURLRefusalNamesNoValue: a refused externalUrl is
// not quoted, nor its scheme, as it is authored text that can carry a
// credential, and url.Parse's error, which repeats it, is not passed on.
func TestAlertmanager_ExternalURLRefusalNamesNoValue(t *testing.T) {
	h := &components.AlertmanagerHandler{}
	for name, value := range map[string]string{
		"another scheme":         "smtp://bot:s3cret@alerts.example.com",
		"a URL that won't parse": "http://bot:s3cret@[::1",
	} {
		t.Run(name, func(t *testing.T) {
			err := coreKindErr(h, "alertmanager", "fast", map[string]any{"externalUrl": value})
			if err == nil {
				t.Fatal("err = nil, want the externalUrl refused")
			}
			for _, part := range []string{"s3cret", "bot", "smtp", "[::1"} {
				if strings.Contains(err.Error(), part) {
					t.Errorf("err = %v, names %q of the value", err, part)
				}
			}
		})
	}
}

// TestAlertmanager_AdvertiseAddressRefusalNamesNoValue: a refused
// clusterAdvertiseAddress is not quoted, nor its host, as the externalUrl
// refusal names no value, and net.SplitHostPort's error, which repeats it, is
// not passed on.
func TestAlertmanager_AdvertiseAddressRefusalNamesNoValue(t *testing.T) {
	h := &components.AlertmanagerHandler{}
	for name, value := range map[string]string{
		"a host name":    "secret-host.example.com:9094",
		"a named port":   "10.9.8.7:secret-port",
		"no port at all": "10.9.8.7",
	} {
		t.Run(name, func(t *testing.T) {
			err := coreKindErr(h, "alertmanager", "fast", map[string]any{"replicas": 3, "clusterAdvertiseAddress": value})
			if err == nil {
				t.Fatal("err = nil, want the clusterAdvertiseAddress refused")
			}
			for _, part := range []string{"secret", "10.9.8.7"} {
				if strings.Contains(err.Error(), part) {
					t.Errorf("err = %v, names %q of the value", err, part)
				}
			}
		})
	}
}

// alertmanagerNamed builds an alertmanager component of the given name through
// the transform, which resolves objectName, and returns its error.
func alertmanagerNamed(h oam.ComponentHandler, component string, props map[string]any) error {
	_, err := policyFreeTransform("alertmanager", h, nil, oam.Component{Name: component, Properties: props})
	return err
}

// TestAlertmanager_ReloaderImages: the operator generates config-reloader and
// init-config-reloader from the image of its own configuration, which no
// allowlist reaches. Under a policy with allowed registries each is refused
// with the registry class unless a listed entry of its name patches it with an
// image, which is then held to the registries; under a policy without allowed
// registries, and under none, neither needs a patch.
func TestAlertmanager_ReloaderImages(t *testing.T) {
	h := &components.AlertmanagerHandler{}
	open := ptStrictPolicy()
	open.allowedRegistries = nil
	for name, tc := range map[string]struct {
		props map[string]any
		want  string
	}{
		"config-reloader unpatched": {
			map[string]any{"image": amImage, "initContainers": []any{map[string]any{"name": "init-config-reloader", "image": amReloader}}},
			"the image of the config-reloader container (containers): unset, so the Prometheus operator chooses the image the pods run, which the allowed registries [registry.example] cannot hold; name an image from one of them",
		},
		"init-config-reloader unpatched": {
			map[string]any{"image": amImage, "containers": []any{map[string]any{"name": "config-reloader", "image": amReloader}}},
			"the image of the init-config-reloader container (initContainers): unset",
		},
		"config-reloader patched without an image": {
			map[string]any{"image": amImage,
				"containers":     []any{map[string]any{"name": "config-reloader", "resources": map[string]any{"limits": map[string]any{"memory": "64Mi"}}}},
				"initContainers": []any{map[string]any{"name": "init-config-reloader", "image": amReloader}}},
			"the image of the config-reloader container (containers): unset",
		},
		"config-reloader patched outside the allowed registries": {
			amReloaders(map[string]any{"image": amImage, "containers": []any{map[string]any{"name": "config-reloader", "image": "other.example/prometheus-config-reloader:v0.94.1"}}}),
			`containers[0] "config-reloader"`,
		},
	} {
		// image needs the version it runs.
		tc.props = maps.Clone(tc.props)
		tc.props["version"] = amVersion
		t.Run(name, func(t *testing.T) {
			_, err := pvTransform("alertmanager", h, tc.props, ptStrictPolicy())
			rcWantClass(t, err, oam.RefusalRegistry)
			if err != nil && !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want one mentioning %q", err, tc.want)
			}
			if _, err := pvTransform("alertmanager", h, tc.props, open); err != nil {
				t.Errorf("under a policy without allowed registries: %v, want it built", err)
			}
			alertmanagerOf(t, tc.props)
		})
	}
	if _, err := pvTransform("alertmanager", h, amReloaders(map[string]any{"image": amImage}), ptStrictPolicy()); err != nil {
		t.Errorf("both reloaders patched with an allowed image: %v, want it built", err)
	}
}

// TestAlertmanager_StoragePrecedence: the operator uses the first storage arm
// that is set, emptyDir, then ephemeral, then volumeClaimTemplate, so the
// storage maximum holds the claim of that arm and none after it.
func TestAlertmanager_StoragePrecedence(t *testing.T) {
	h := &components.AlertmanagerHandler{}
	claim := func(size string) map[string]any {
		return map[string]any{"spec": map[string]any{
			"accessModes": []any{"ReadWriteOnce"},
			"resources":   map[string]any{"requests": map[string]any{"storage": size}},
		}}
	}
	for name, tc := range map[string]struct {
		storage map[string]any
		want    string // "" when the component builds
	}{
		"an emptyDir before an oversized claim template":        {map[string]any{"emptyDir": map[string]any{}, "volumeClaimTemplate": claim("1Ti")}, ""},
		"an emptyDir before an oversized ephemeral claim":       {map[string]any{"emptyDir": map[string]any{}, "ephemeral": map[string]any{"volumeClaimTemplate": claim("1Ti")}}, ""},
		"an ephemeral claim before an oversized claim template": {map[string]any{"ephemeral": map[string]any{"volumeClaimTemplate": claim("1Gi")}, "volumeClaimTemplate": claim("1Ti")}, ""},
		"an oversized ephemeral claim before a claim template":  {map[string]any{"ephemeral": map[string]any{"volumeClaimTemplate": claim("1Ti")}, "volumeClaimTemplate": claim("1Gi")}, "storage.ephemeral.volumeClaimTemplate.spec.resources.requests.storage"},
		"an oversized claim template, the only arm":             {map[string]any{"volumeClaimTemplate": claim("1Ti")}, "storage.volumeClaimTemplate.spec.resources.requests.storage"},
		"a claim template within the maximum, the only arm":     {map[string]any{"volumeClaimTemplate": claim("10Gi")}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := pvTransform("alertmanager", h, amReloaders(map[string]any{"image": amImage, "storage": tc.storage}), ptStrictPolicy())
			if tc.want == "" {
				if err != nil {
					t.Errorf("err = %v, want it built", err)
				}
				return
			}
			rcWantClass(t, err, oam.RefusalStorageMaximum)
			if err != nil && !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want one mentioning %q", err, tc.want)
			}
		})
	}
}

// TestAlertmanager_OperatorDefaultsHeld: where the spec leaves the replica
// count or the memory request unset, the Prometheus operator fills 1 and 200Mi
// (pkg/alertmanager/statefulset.go:133-135 and :144-149 at prometheus-operator
// v0.94.1), and those values are held to the policy's maxima; neither is
// written into the object.
func TestAlertmanager_OperatorDefaultsHeld(t *testing.T) {
	h := &components.AlertmanagerHandler{}
	zero := ptStrictPolicy()
	zero.maxReplicas = int32ptr(0)
	small := ptStrictPolicy()
	small.maxMemory = "128Mi"
	exact := ptStrictPolicy()
	exact.maxMemory = "200Mi"
	for name, tc := range map[string]struct {
		props  map[string]any
		policy *stubPolicy
		class  oam.RefusalClass
		want   string // "" when the component builds
	}{
		"replicas unset under a maximum of 0":    {map[string]any{}, zero, oam.RefusalReplicaMaximum, "replicas 1 exceeds enforced maximum 0"},
		"replicas 0 under a maximum of 0":        {map[string]any{"replicas": 0}, zero, "", ""},
		"memory request unset under 128Mi":       {map[string]any{}, small, oam.RefusalResourceMaximum, `resources, whose unset memory request the Prometheus operator fills as 200Mi: memory request "200Mi" exceeds enforced maximum "128Mi"`},
		"memory request unset, a limit of 200Mi": {map[string]any{"resources": map[string]any{"limits": map[string]any{"memory": "200Mi"}}}, exact, "", ""},
		"memory request unset under 200Mi":       {map[string]any{}, exact, "", ""},
		"memory request authored under 128Mi":    {map[string]any{"resources": map[string]any{"requests": map[string]any{"memory": "64Mi"}}}, small, "", ""},
		"memory request authored over 128Mi":     {map[string]any{"resources": map[string]any{"requests": map[string]any{"memory": "256Mi"}}}, small, oam.RefusalResourceMaximum, `resources: memory request "256Mi" exceeds enforced maximum "128Mi"`},
		// A request a patch of the alertmanager container names replaces the
		// one the operator fills, and is held with the spec's limit.
		"memory request of a patch under 128Mi": {map[string]any{"containers": []any{amPatch(map[string]any{"requests": map[string]any{"memory": "64Mi"}})}}, small, "", ""},
		"memory request of a patch under the spec's limit": {map[string]any{
			"resources":  map[string]any{"limits": map[string]any{"memory": "100Mi"}},
			"containers": []any{amPatch(map[string]any{"requests": map[string]any{"memory": "64Mi"}})},
		}, small, "", ""},
		"memory request of a patch over 128Mi": {map[string]any{"containers": []any{amPatch(map[string]any{"requests": map[string]any{"memory": "256Mi"}})}}, small, oam.RefusalResourceMaximum, `resources with containers[0] "alertmanager" merged over it: memory request "256Mi" exceeds enforced maximum "128Mi"`},
		// The block is checked as the pods run it: the filled request names
		// memory beside hugepages, and a patch's extended request meets the
		// limit of resources it is merged with.
		"hugepages alone, the filled request naming memory": {map[string]any{"resources": map[string]any{
			"requests": map[string]any{"hugepages-2Mi": "64Mi"}, "limits": map[string]any{"hugepages-2Mi": "64Mi"},
		}}, exact, "", ""},
		"an extended request of a patch, its limit in resources": {map[string]any{
			"resources":  map[string]any{"limits": map[string]any{"example.com/device": "1"}},
			"containers": []any{amPatch(map[string]any{"requests": map[string]any{"example.com/device": "1"}})},
		}, exact, "", ""},
		"a patch that names no memory request, under 128Mi": {map[string]any{"containers": []any{amPatch(map[string]any{"limits": map[string]any{"cpu": "1"}})}}, small, oam.RefusalResourceMaximum, `resources with containers[0] "alertmanager" merged over it, whose unset memory request the Prometheus operator fills as 200Mi`},
	} {
		t.Run(name, func(t *testing.T) {
			props := map[string]any{"image": amImage}
			maps.Copy(props, tc.props)
			props = amReloaders(props)
			_, err := pvTransform("alertmanager", h, props, tc.policy)
			if tc.want == "" {
				if err != nil {
					t.Errorf("err = %v, want it built", err)
				}
				alertmanagerOf(t, props)
				return
			}
			rcWantClass(t, err, tc.class)
			if err != nil && !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want one mentioning %q", err, tc.want)
			}
		})
	}
	am := alertmanagerOf(t, amReloaders(map[string]any{"image": amImage}), exact)
	if am.Spec.Replicas != nil || len(am.Spec.Resources.Requests) != 0 {
		t.Errorf("replicas = %v, requests = %v; want neither written", am.Spec.Replicas, am.Spec.Resources.Requests)
	}
}

// alertmanagerThrough is the one Alertmanager the transform builds for
// component web from props, under no policy.
func alertmanagerThrough(t *testing.T, props map[string]any) (*monitoringv1.Alertmanager, error) {
	t.Helper()
	objs, err := policyFreeTransform("alertmanager", &components.AlertmanagerHandler{}, nil, oam.Component{Name: "web", Properties: props})
	if err != nil {
		return nil, err
	}
	var found []client.Object
	for _, obj := range objs {
		if _, ok := obj.(*monitoringv1.Alertmanager); ok {
			found = append(found, obj)
		}
	}
	if len(objs) != 1 || len(found) != 1 {
		t.Fatalf("built %d objects, %d of them an Alertmanager; want the one Alertmanager", len(objs), len(found))
	}
	return found[0].(*monitoringv1.Alertmanager), nil
}

// TestAlertmanager_PodMetadata: through the transform, the metadata the
// operator copies onto the pods is the author's and nothing else. The object
// itself takes the component label; podMetadata takes none, so the pods carry
// it only where the author writes it. The metadata of a claim template is left
// as authored too.
func TestAlertmanager_PodMetadata(t *testing.T) {
	key := oam.ComponentLabelKeyForDomain("")
	for name, tc := range map[string]struct {
		props map[string]any
		want  *monitoringv1.EmbeddedObjectMetadata
	}{
		"unauthored": {map[string]any{}, nil},
		"annotations alone": {
			map[string]any{"podMetadata": map[string]any{"annotations": map[string]any{"example.com/owner": "sre"}}},
			&monitoringv1.EmbeddedObjectMetadata{Annotations: map[string]string{"example.com/owner": "sre"}},
		},
		"labels": {
			map[string]any{"podMetadata": map[string]any{"labels": map[string]any{"team": "payments"}}},
			&monitoringv1.EmbeddedObjectMetadata{Labels: map[string]string{"team": "payments"}},
		},
		"the component label with the component's own value": {
			map[string]any{"podMetadata": map[string]any{"labels": map[string]any{key: "web"}}},
			&monitoringv1.EmbeddedObjectMetadata{Labels: map[string]string{key: "web"}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			am, err := alertmanagerThrough(t, tc.props)
			if err != nil {
				t.Fatalf("transform: %v", err)
			}
			if !reflect.DeepEqual(am.Spec.PodMetadata, tc.want) {
				t.Errorf("podMetadata = %+v, want it as authored: %+v", am.Spec.PodMetadata, tc.want)
			}
			if got := am.GetLabels(); !maps.Equal(got, map[string]string{oam.ApplicationLabelKeyForDomain(""): "shop", key: "web", oam.PartLabelKeyForDomain(""): "web"}) {
				t.Errorf("the object's labels = %v, want the component label alone", got)
			}
		})
	}

	claimed, err := alertmanagerThrough(t, map[string]any{"storage": map[string]any{"volumeClaimTemplate": map[string]any{
		"metadata": map[string]any{"labels": map[string]any{"tier": "monitoring"}},
		"spec":     map[string]any{"resources": map[string]any{"requests": map[string]any{"storage": "1Gi"}}},
	}}})
	if err != nil {
		t.Fatalf("transform: %v", err)
	}
	if got, want := claimed.Spec.Storage.VolumeClaimTemplate.Labels, map[string]string{"tier": "monitoring"}; !maps.Equal(got, want) {
		t.Errorf("the claim template's labels = %v, want the authored %v and no component label, as on a statefulset", got, want)
	}
}
