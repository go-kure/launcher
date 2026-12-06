package registry_test

import (
	"strings"

	"github.com/go-kure/launcher/pkg/oam"
)

// The bounds of the VictoriaMetrics operator's kinds (go-kure/launcher#1820).
// Each is held by one walk of the decoded type (the components package,
// vm_common.go), and each row here is one place of it, below the top-level
// property that declares the class.

// vmImageObject is an image reference written as the operator's image object.
func vmImageObject(ref string) map[string]any {
	at := strings.LastIndex(ref, ":")
	return map[string]any{"repository": ref[:at], "tag": ref[at+1:]}
}

// vmPassing is the properties a kind starts from: every image a field names,
// since the strict policy refuses one the operator would choose, and the
// operator's default resources switched off, since its cpu and memory maxima
// refuse those (go-kure/launcher#1883).
// A VMAgent also needs the remote write, a VMAlert the datasource and a
// VMAnomaly the reader and writer its CRD requires.
func vmPassing(typ string) map[string]any {
	props := map[string]any{"image": vmImageObject(boundImage), "useDefaultResources": false}
	if vmReloaderKinds[typ] {
		props["configReloaderImage"] = boundImage
	}
	switch typ {
	case "vm-anomaly":
		props["reader"] = map[string]any{"datasourceURL": "http://vm.example:8428", "samplingPeriod": "1m"}
		props["writer"] = map[string]any{"datasourceURL": "http://vm.example:8428"}
	case "vl-agent", "vt-agent":
		props["remoteWrite"] = []any{map[string]any{"url": "http://vl.example:9428/insert"}}
	case "vm-agent":
		props["remoteWrite"] = []any{map[string]any{"url": "http://vm.example:8428/api/v1/write"}}
	case "vm-alert":
		props["datasource"] = map[string]any{"url": "http://vm.example:8428"}
	}
	return props
}

// vmReloaderKinds are the instance kinds with a config reloader of their own
// at the top of the spec. A VMAnomaly and the kinds of operator/v1 have none
// (a VMEstimator's sits in its storage section: vmEstimatorRows).
var vmReloaderKinds = map[string]bool{"vm-agent": true, "vm-alert": true, "vm-alertmanager": true, "vm-auth": true, "vm-single": true}

// vmCredentialURL is a URL with a password in its user info.
const vmCredentialURL = "http://user:password@vm.example:8428"

// vmCredentialHeader is a header list naming a credential header.
var vmCredentialHeader = []any{"Authorization: Bearer token"}

// anyResources lifts both the cpu and the memory maximum.
var anyResources knob = func(p *boundsPolicy) { p.maxCPU, p.maxMemory = "", "" }

// vmRows are the tested bounds of the kinds.
func vmRows() []boundRow {
	var rows []boundRow
	for _, path := range []string{"receivers", "route"} {
		change := []set{{at: "receivers[].name", value: "team"}, {at: "receivers[].discord_configs[].webhook_url", value: "https://hooks.example/token"}}
		if path == "route" {
			change = []set{{at: "route.receiver", value: "team"}, {at: "route.routes[].receiver", value: vmCredentialURL}}
		}
		rows = append(rows, boundRow{typ: "vm-alertmanager-config", path: path, class: oam.RefusalExplicitSecret, strict: forbidSecrets, relax: allowSecrets, change: change})
	}
	rows = append(rows, vmClusterRows()...)
	rows = append(rows, vmDistributedRows()...)
	for _, typ := range []string{"vl-agent", "vl-single", "vm-agent", "vm-alert", "vm-alertmanager", "vm-anomaly", "vm-auth", "vm-single", "vt-agent", "vt-single"} {
		add := func(path string, class oam.RefusalClass, relax knob, change ...set) {
			rows = append(rows, boundRow{typ: typ, path: path, class: class, change: change, relax: relax})
		}
		addWith := func(path string, class oam.RefusalClass, relax knob, with []set, change ...set) {
			rows = append(rows, boundRow{typ: typ, path: path, class: class, with: with, change: change, relax: relax})
		}
		secret := func(path string, change ...set) {
			rows = append(rows, boundRow{typ: typ, path: path, class: oam.RefusalExplicitSecret, strict: forbidSecrets, relax: allowSecrets, change: change})
		}
		add("replicaCount", oam.RefusalReplicaMaximum, anyReplicas, set{at: "replicaCount", value: 9})
		add("hostNetwork", oam.RefusalHostNamespace, allowNetwork, set{at: "hostNetwork", value: true})
		add("image", oam.RefusalRegistry, anyRegistry, set{at: "image", value: vmImageObject(foreignImage)})
		if vmReloaderKinds[typ] {
			add("configReloaderImage", oam.RefusalRegistry, anyRegistry, set{at: "configReloaderImage", value: foreignImage})
			// The tag field is the whole image when the image field is empty.
			addWith("configReloaderImageTag", oam.RefusalRegistry, anyRegistry,
				[]set{{at: "configReloaderImage", drop: true}, {at: "configReloaderImageTag", value: boundImage}},
				set{at: "configReloaderImageTag", value: foreignImage})
			add("configReloaderResources", oam.RefusalResourceMaximum, anyCPU, set{at: "configReloaderResources.limits.cpu", value: "8"})
		}
		add("resources", oam.RefusalResourceMaximum, anyCPU, set{at: "resources.limits.cpu", value: "8"})
		add("securityContext", oam.RefusalPrivileged, allowPrivileged, set{at: "securityContext.privileged", value: true})
		add("securityContext", oam.RefusalContainerCapability, anyCapability,
			set{at: "securityContext.capabilities.add", value: []any{"NET_ADMIN"}})
		add("vpa", oam.RefusalResourceMaximum, anyResources, set{at: "vpa", value: map[string]any{}})
		// A credential written in the clear: refused where the policy forbids
		// explicit secrets.
		if typ != "vm-alertmanager" && !strings.HasPrefix(typ, "vt-") {
			secret("license", set{at: "license.key", value: "key"})
		}
		secret("serviceScrapeSpec", set{at: "serviceScrapeSpec.endpoints[].port", value: "http"},
			set{at: "serviceScrapeSpec.endpoints[].proxyURL", value: vmCredentialURL})
		// A URL with a password in a literal environment value (go-kure/launcher#1877).
		secret("extraEnvs", set{at: "extraEnvs[].name", value: "HTTPS_PROXY"}, set{at: "extraEnvs[].value", value: vmCredentialURL})
		if typ == "vm-agent" || typ == "vm-single" {
			secret("apiServerConfig", set{at: "apiServerConfig.host", value: "https://kube.example"}, set{at: "apiServerConfig.bearerToken", value: "token"})
			secret("scrapeClasses", set{at: "scrapeClasses[].name", value: "default"},
				set{at: "scrapeClasses[].oauth2.client_id.secret", value: map[string]any{"name": "o", "key": "id"}},
				set{at: "scrapeClasses[].oauth2.token_url", value: vmCredentialURL})
		}
		switch typ {
		case "vl-single", "vt-single":
			add("storage", oam.RefusalStorageMaximum, anyStorage, set{at: "storage.resources.requests.storage", value: "1Ti"})
		case "vl-agent", "vt-agent":
			add("claimTemplates", oam.RefusalStorageMaximum, anyStorage,
				set{at: "claimTemplates[].metadata.name", value: "data"}, set{at: "claimTemplates[].spec.resources.requests.storage", value: "1Ti"})
			add("storage", oam.RefusalStorageMaximum, anyStorage,
				set{at: "storage.volumeClaimTemplate.spec.resources.requests.storage", value: "1Ti"})
			secret("remoteWrite", set{at: "remoteWrite[].headers", value: vmCredentialHeader})
			if typ == "vl-agent" {
				addWith("k8sCollector", oam.RefusalHostPath, allowHostPath,
					[]set{{at: "serviceAccountName", value: "collector"}}, set{at: "k8sCollector.enabled", value: true})
			}
		case "vm-auth":
			add("hpa", oam.RefusalReplicaMaximum, anyReplicas, set{at: "hpa.maxReplicas", value: 9})
			secret("default_url", set{at: "default_url", value: []any{vmCredentialURL}})
			secret("headers", set{at: "headers", value: vmCredentialHeader})
			secret("defaultTargetRefs", set{at: "defaultTargetRefs[].static.url", value: vmCredentialURL})
			secret("unauthorizedAccessConfig", set{at: "unauthorizedAccessConfig[].url_prefix", value: vmCredentialURL})
			secret("unauthorizedUserAccessSpec", set{at: "unauthorizedUserAccessSpec.url_prefix", value: vmCredentialURL})
			secret("response_headers", set{at: "response_headers", value: vmCredentialHeader})
			secret("ingress", set{at: "ingress.host", value: vmCredentialURL})
			secret("httpRoute", set{at: "httpRoute.extraRules", value: []any{map[string]any{"name": vmCredentialURL}}})
		case "vm-anomaly":
			add("claimTemplates", oam.RefusalStorageMaximum, anyStorage,
				set{at: "claimTemplates[].metadata.name", value: "data"}, set{at: "claimTemplates[].spec.resources.requests.storage", value: "1Ti"})
			add("storage", oam.RefusalStorageMaximum, anyStorage,
				set{at: "storage.volumeClaimTemplate.spec.resources.requests.storage", value: "1Ti"})
			secret("configRawYaml", set{at: "configRawYaml", value: "schedulers: {}"})
			secret("reader", set{at: "reader.datasourceURL", value: vmCredentialURL})
			secret("writer", set{at: "writer.datasourceURL", value: vmCredentialURL})
			secret("monitoring", set{at: "monitoring.push.url", value: vmCredentialURL})
		case "vm-alertmanager":
			add("claimTemplates", oam.RefusalStorageMaximum, anyStorage,
				set{at: "claimTemplates[].metadata.name", value: "data"}, set{at: "claimTemplates[].spec.resources.requests.storage", value: "1Ti"})
			add("storage", oam.RefusalStorageMaximum, anyStorage,
				set{at: "storage.volumeClaimTemplate.spec.resources.requests.storage", value: "1Ti"})
			secret("configRawYaml", set{at: "configRawYaml", value: "route: {}"})
			secret("webConfig", set{at: "webConfig.basic_auth_users", value: map[string]any{"admin": "password"}})
			secret("tracingConfig", set{at: "tracingConfig.endpoint", value: "otel:4317"},
				set{at: "tracingConfig.headers", value: map[string]any{"Authorization": "token"}})
			secret("eventRecorder", set{at: "eventRecorder.webhookOutputs[].url", value: vmCredentialURL})
		case "vm-single":
			add("storage", oam.RefusalStorageMaximum, anyStorage, set{at: "storage.resources.requests.storage", value: "1Ti"})
			backup := []set{{at: "vmBackup.image", value: vmImageObject(boundImage)}}
			addWith("vmBackup", oam.RefusalResourceMaximum, anyCPU, backup, set{at: "vmBackup.resources.limits.cpu", value: "8"})
			addWith("vmBackup", oam.RefusalRegistry, anyRegistry, backup, set{at: "vmBackup.image", value: vmImageObject(foreignImage)})
			secret("vmBackup", set{at: "vmBackup.image", value: vmImageObject(boundImage)}, set{at: "vmBackup.snapshotCreateURL", value: vmCredentialURL})
		case "vm-agent":
			add("hpa", oam.RefusalReplicaMaximum, anyReplicas, set{at: "hpa.maxReplicas", value: 9})
			add("claimTemplates", oam.RefusalStorageMaximum, anyStorage,
				set{at: "claimTemplates[].metadata.name", value: "data"}, set{at: "claimTemplates[].spec.resources.requests.storage", value: "1Ti"})
			add("statefulStorage", oam.RefusalStorageMaximum, anyStorage,
				set{at: "statefulStorage.volumeClaimTemplate.spec.resources.requests.storage", value: "1Ti"})
			secret("remoteWrite", set{at: "remoteWrite[].headers", value: vmCredentialHeader})
		case "vm-alert":
			secret("datasource", set{at: "datasource.headers", value: vmCredentialHeader})
			secret("notifier", set{at: "notifier.url", value: vmCredentialURL})
			secret("notifiers", set{at: "notifiers[].url", value: vmCredentialURL})
			secret("remoteRead", set{at: "remoteRead.url", value: vmCredentialURL})
			secret("remoteWrite", set{at: "remoteWrite.url", value: "http://vm.example:8428"}, set{at: "remoteWrite.headers", value: vmCredentialHeader})
		}
		add("volumes", oam.RefusalHostPath, allowHostPath,
			set{at: "volumes[].name", value: "host"}, set{at: "volumes[].hostPath.path", value: "/data"})
		add("volumes", oam.RefusalStorageMaximum, anyStorage,
			set{at: "volumes[].name", value: "scratch"}, set{at: "volumes[].ephemeral.volumeClaimTemplate.spec.resources.requests.storage", value: "1Ti"})
		add("volumes", oam.RefusalRegistry, anyRegistry,
			set{at: "volumes[].name", value: "img"}, set{at: "volumes[].image.reference", value: foreignImage})
		for _, list := range []string{"containers", "initContainers"} {
			with := []set{{at: list + "[].name", value: "extra"}, {at: list + "[].image", value: boundImage}}
			addWith(list, oam.RefusalRegistry, anyRegistry, with, set{at: list + "[].image", value: foreignImage})
			addWith(list, oam.RefusalResourceMaximum, anyCPU, with, set{at: list + "[].resources.limits.cpu", value: "8"})
			addWith(list, oam.RefusalPrivileged, allowPrivileged, with, set{at: list + "[].securityContext.privileged", value: true})
			addWith(list, oam.RefusalContainerCapability, anyCapability, with,
				set{at: list + "[].securityContext.capabilities.add", value: []any{"NET_ADMIN"}})
			// A credential header in a probe of a listed container
			// (go-kure/launcher#1860).
			probe := credentialProbeRow(typ, list, list+"[].livenessProbe")
			probe.with = with
			rows = append(rows, probe)
		}
		// The probes the operator sets on the container it builds.
		for _, probe := range []string{"livenessProbe", "readinessProbe", "startupProbe"} {
			rows = append(rows, credentialProbeRow(typ, probe, probe))
		}
	}
	return rows
}
