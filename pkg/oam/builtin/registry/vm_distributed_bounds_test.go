package registry_test

import (
	"github.com/go-kure/launcher/pkg/oam"
)

// vmDistributedPassing is the properties a vm-distributed or vl-distributed
// starts from: a zone that sets nothing, and zoneCommon with each database
// section and the agent naming an image of the allowed registry, since the strict
// policy refuses one the operator would choose, and the operator's default
// resources switched off, since its cpu and memory maxima refuse those
// (go-kure/launcher#1883). The VMAuth names its config reloader's image too.
func vmDistributedPassing(typ string) map[string]any {
	section := func(name string) map[string]any {
		return map[string]any{"image": vmImageObject(boundImage), "useDefaultResources": false}
	}
	database, agent, sections := "vmcluster", "vmagent", []string{"vmstorage", "vmselect", "vminsert"}
	if typ == "vl-distributed" {
		database, agent, sections = "vlcluster", "vlagent", []string{"vlstorage", "vlselect", "vlinsert"}
	}
	cluster := map[string]any{}
	for _, name := range sections {
		cluster[name] = section(name)
	}
	return map[string]any{
		"vmauth": map[string]any{"spec": vmPassing("vm-auth")},
		"zoneCommon": map[string]any{
			database: map[string]any{"spec": cluster},
			agent:    map[string]any{"spec": section(agent)},
		},
		"zones": []any{map[string]any{"name": "east"}},
	}
}

// vmDistributedRows are the tested bounds of the distributed kinds: for each part
// that holds pods, zoneCommon, a zone and the VMAuth, one row for each class it
// declares, written in the agent spec of that place (the database sections are
// the same walk and the same checks), the remote write's credentials, and the
// licence.
func vmDistributedRows() []boundRow {
	var rows []boundRow
	for _, typ := range []string{"vm-distributed", "vl-distributed"} {
		agent := "vmagent"
		if typ == "vl-distributed" {
			agent = "vlagent"
		}
		for _, place := range []struct{ path, spec string }{
			{"zoneCommon", "zoneCommon." + agent + ".spec"},
			{"zones", "zones[]." + agent + ".spec"},
			{"vmauth", "vmauth.spec"},
		} {
			add := func(class oam.RefusalClass, relax knob, with []set, change ...set) {
				rows = append(rows, boundRow{typ: typ, path: place.path, class: class, with: with, change: change, relax: relax})
			}
			base := place.spec
			add(oam.RefusalReplicaMaximum, anyReplicas, nil, set{at: base + ".replicaCount", value: 9})
			add(oam.RefusalHostNamespace, allowNetwork, nil, set{at: base + ".hostNetwork", value: true})
			add(oam.RefusalRegistry, anyRegistry, nil, set{at: base + ".image", value: vmImageObject(foreignImage)})
			add(oam.RefusalResourceMaximum, anyCPU, nil, set{at: base + ".resources.limits.cpu", value: "8"})
			add(oam.RefusalPrivileged, allowPrivileged, nil, set{at: base + ".securityContext.privileged", value: true})
			add(oam.RefusalContainerCapability, anyCapability, nil, set{at: base + ".securityContext.capabilities.add", value: []any{"NET_ADMIN"}})
			add(oam.RefusalHostPath, allowHostPath, []set{{at: base + ".volumes[].name", value: "host"}}, set{at: base + ".volumes[].hostPath.path", value: "/data"})
			add(oam.RefusalStorageMaximum, anyStorage, []set{{at: base + ".volumes[].name", value: "scratch"}},
				set{at: base + ".volumes[].ephemeral.volumeClaimTemplate.spec.resources.requests.storage", value: "1Ti"})
			secret := set{at: "zoneCommon.remoteWrite.proxyURL", value: vmCredentialURL}
			switch place.path {
			case "zones":
				secret = set{at: "zones[].remoteWrite.proxyURL", value: vmCredentialURL}
			case "vmauth":
				secret = set{at: "vmauth.spec.headers", value: vmCredentialHeader}
			}
			rows = append(rows, boundRow{typ: typ, path: place.path, class: oam.RefusalExplicitSecret, strict: forbidSecrets, relax: allowSecrets, change: []set{secret}})
		}
		rows = append(rows, boundRow{typ: typ, path: "license", class: oam.RefusalExplicitSecret, strict: forbidSecrets, relax: allowSecrets,
			change: []set{{at: "license.key", value: "key"}}})
	}
	return rows
}
