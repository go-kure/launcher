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
// since the strict policy refuses one the operator would choose.
func vmPassing(typ string) map[string]any {
	switch typ {
	default:
		return map[string]any{"image": vmImageObject(boundImage), "configReloaderImage": boundImage}
	}
}

// anyResources lifts both the cpu and the memory maximum.
var anyResources knob = func(p *boundsPolicy) { p.maxCPU, p.maxMemory = "", "" }

// vmRows are the tested bounds of the kinds.
func vmRows() []boundRow {
	var rows []boundRow
	for _, typ := range []string{"vm-single"} {
		add := func(path string, class oam.RefusalClass, relax knob, change ...set) {
			rows = append(rows, boundRow{typ: typ, path: path, class: class, change: change, relax: relax})
		}
		addWith := func(path string, class oam.RefusalClass, relax knob, with []set, change ...set) {
			rows = append(rows, boundRow{typ: typ, path: path, class: class, with: with, change: change, relax: relax})
		}
		add("replicaCount", oam.RefusalReplicaMaximum, anyReplicas, set{at: "replicaCount", value: 9})
		add("hostNetwork", oam.RefusalHostNamespace, allowNetwork, set{at: "hostNetwork", value: true})
		add("image", oam.RefusalRegistry, anyRegistry, set{at: "image", value: vmImageObject(foreignImage)})
		add("configReloaderImage", oam.RefusalRegistry, anyRegistry, set{at: "configReloaderImage", value: foreignImage})
		// The tag field is the whole image when the image field is empty.
		addWith("configReloaderImageTag", oam.RefusalRegistry, anyRegistry,
			[]set{{at: "configReloaderImage", drop: true}, {at: "configReloaderImageTag", value: boundImage}},
			set{at: "configReloaderImageTag", value: foreignImage})
		add("configReloaderResources", oam.RefusalResourceMaximum, anyCPU, set{at: "configReloaderResources.limits.cpu", value: "8"})
		add("resources", oam.RefusalResourceMaximum, anyCPU, set{at: "resources.limits.cpu", value: "8"})
		add("securityContext", oam.RefusalPrivileged, allowPrivileged, set{at: "securityContext.privileged", value: true})
		add("securityContext", oam.RefusalContainerCapability, anyCapability,
			set{at: "securityContext.capabilities.add", value: []any{"NET_ADMIN"}})
		add("storage", oam.RefusalStorageMaximum, anyStorage, set{at: "storage.resources.requests.storage", value: "1Ti"})
		add("vpa", oam.RefusalResourceMaximum, anyResources, set{at: "vpa", value: map[string]any{}})
		// A credential written in the clear: refused where the policy forbids
		// explicit secrets.
		rows = append(rows,
			boundRow{typ: typ, path: "apiServerConfig", class: oam.RefusalExplicitSecret, strict: forbidSecrets, relax: allowSecrets,
				change: []set{{at: "apiServerConfig.host", value: "https://kube.example"}, {at: "apiServerConfig.bearerToken", value: "token"}}},
			boundRow{typ: typ, path: "license", class: oam.RefusalExplicitSecret, strict: forbidSecrets, relax: allowSecrets,
				change: []set{{at: "license.key", value: "key"}}})
		backup := []set{{at: "vmBackup.image", value: vmImageObject(boundImage)}}
		addWith("vmBackup", oam.RefusalResourceMaximum, anyCPU, backup, set{at: "vmBackup.resources.limits.cpu", value: "8"})
		addWith("vmBackup", oam.RefusalRegistry, anyRegistry, backup, set{at: "vmBackup.image", value: vmImageObject(foreignImage)})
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
