package registry_test

import "github.com/go-kure/launcher/pkg/oam"

// vmClusterRows are the tested bounds of a vm-cluster: each property that holds
// pods, one row for each class it declares, and the licence.
func vmClusterRows() []boundRow {
	var rows []boundRow
	for _, section := range []string{"vmstorage", "vmselect", "vminsert", "requestsLoadBalancer"} {
		base := section
		var with []set
		if section == "requestsLoadBalancer" {
			base = "requestsLoadBalancer.spec"
			with = []set{{at: "requestsLoadBalancer.enabled", value: true}}
		}
		// An image from the allowed registry, so that a registry allowlist
		// refuses nothing but what the row changes.
		with = append(with, set{at: base + ".image", value: vmImageObject(boundImage)})
		add := func(class oam.RefusalClass, relax knob, more []set, change ...set) {
			rows = append(rows, boundRow{typ: "vm-cluster", path: section, class: class, with: append(append([]set(nil), with...), more...), change: change, relax: relax})
		}
		add(oam.RefusalReplicaMaximum, anyReplicas, nil, set{at: base + ".replicaCount", value: 9})
		add(oam.RefusalHostNamespace, allowNetwork, nil, set{at: base + ".hostNetwork", value: true})
		add(oam.RefusalRegistry, anyRegistry, nil, set{at: base + ".image", value: vmImageObject(foreignImage)})
		add(oam.RefusalResourceMaximum, anyCPU, nil, set{at: base + ".resources.limits.cpu", value: "8"})
		add(oam.RefusalPrivileged, allowPrivileged, nil, set{at: base + ".securityContext.privileged", value: true})
		add(oam.RefusalContainerCapability, anyCapability, nil, set{at: base + ".securityContext.capabilities.add", value: []any{"NET_ADMIN"}})
		add(oam.RefusalHostPath, allowHostPath, []set{{at: base + ".volumes[].name", value: "host"}}, set{at: base + ".volumes[].hostPath.path", value: "/data"})
		if section == "vminsert" || section == "requestsLoadBalancer" {
			add(oam.RefusalStorageMaximum, anyStorage, []set{{at: base + ".volumes[].name", value: "scratch"}},
				set{at: base + ".volumes[].ephemeral.volumeClaimTemplate.spec.resources.requests.storage", value: "1Ti"})
		}
		rows = append(rows, boundRow{typ: "vm-cluster", path: section, class: oam.RefusalExplicitSecret, strict: forbidSecrets, relax: allowSecrets, with: with,
			change: []set{{at: base + ".serviceScrapeSpec.endpoints[].port", value: "http"}, {at: base + ".serviceScrapeSpec.endpoints[].proxyURL", value: vmCredentialURL}}})
		if section == "vmstorage" || section == "vmselect" {
			add(oam.RefusalStorageMaximum, anyStorage, nil, set{at: base + ".storage.volumeClaimTemplate.spec.resources.requests.storage", value: "1Ti"})
		}
	}
	return append(rows, boundRow{typ: "vm-cluster", path: "license", class: oam.RefusalExplicitSecret, strict: forbidSecrets, relax: allowSecrets,
		change: []set{{at: "license.key", value: "key"}}})
}
