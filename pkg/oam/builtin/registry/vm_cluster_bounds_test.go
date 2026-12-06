package registry_test

import (
	"slices"

	"github.com/go-kure/launcher/pkg/oam"
)

// vmClusterRows are the tested bounds of the cluster kinds: each property that
// holds pods, one row for each class it declares, and the licence.
func vmClusterRows() []boundRow {
	return slices.Concat(
		clusterRows("vm-cluster", []string{"vmstorage", "vmselect", "vminsert"}, []string{"vmstorage", "vmselect"}, true),
		clusterRows("vl-cluster", []string{"vlstorage", "vlselect", "vlinsert"}, []string{"vlstorage"}, true),
		clusterRows("vt-cluster", []string{"storage", "select", "insert"}, []string{"storage"}, false),
		vmEstimatorRows())
}

// vmEstimatorPassing is the properties a vm-estimator starts from: the storage
// section the operator always runs, with its image and its config reloader's
// image named, since the strict policy refuses one the operator would choose,
// and the operator's default resources switched off, since its cpu and memory
// maxima refuse those (go-kure/launcher#1883).
func vmEstimatorPassing() map[string]any {
	return map[string]any{"storage": map[string]any{"image": vmImageObject(boundImage), "configReloaderImage": boundImage, "useDefaultResources": false}}
}

// vmEstimatorRows are the rows of a vm-estimator: its two pod sections, the
// config reloader of the storage pods, and the autoscaler of select.
func vmEstimatorRows() []boundRow {
	rows := sectionRows("vm-estimator", []string{"storage", "select"}, nil)
	add := func(path string, class oam.RefusalClass, relax knob, with []set, change ...set) {
		rows = append(rows, boundRow{typ: "vm-estimator", path: path, class: class, with: with, change: change, relax: relax})
	}
	add("storage", oam.RefusalRegistry, anyRegistry, nil, set{at: "storage.configReloaderImage", value: foreignImage})
	// The tag field is the whole image when the image field is empty.
	add("storage", oam.RefusalRegistry, anyRegistry,
		[]set{{at: "storage.configReloaderImage", drop: true}, {at: "storage.configReloaderImageTag", value: boundImage}},
		set{at: "storage.configReloaderImageTag", value: foreignImage})
	add("storage", oam.RefusalResourceMaximum, anyCPU, nil, set{at: "storage.configReloaderResources.limits.cpu", value: "8"})
	add("select", oam.RefusalReplicaMaximum, anyReplicas, []set{{at: "select.image", value: vmImageObject(boundImage)}, {at: "select.useDefaultResources", value: false}},
		set{at: "select.hpa.maxReplicas", value: 9})
	return rows
}

// clusterRows are the rows of one cluster kind: its component sections, those
// among them with a storage claim, and whether it takes a licence.
func clusterRows(typ string, components, claiming []string, licensed bool) []boundRow {
	rows := sectionRows(typ, append(slices.Clone(components), "requestsLoadBalancer"), claiming)
	if !licensed {
		return rows
	}
	return append(rows, boundRow{typ: typ, path: "license", class: oam.RefusalExplicitSecret, strict: forbidSecrets, relax: allowSecrets,
		change: []set{{at: "license.key", value: "key"}}})
}

// sectionRows are the rows of each pod section of a kind, given those among them
// with a storage claim: one row for each class a section declares. A section
// named requestsLoadBalancer is a cluster's load balancer, its pods under spec
// where enabled.
func sectionRows(typ string, sections, claiming []string) []boundRow {
	var rows []boundRow
	for _, section := range sections {
		base := section
		var with []set
		if section == "requestsLoadBalancer" {
			base = "requestsLoadBalancer.spec"
			with = []set{{at: "requestsLoadBalancer.enabled", value: true}}
		}
		// An image from the allowed registry, so that a registry allowlist
		// refuses nothing but what the row changes, and the operator's default
		// resources switched off, which the cpu and memory maxima refuse
		// (go-kure/launcher#1883).
		with = append(with, set{at: base + ".image", value: vmImageObject(boundImage)}, set{at: base + ".useDefaultResources", value: false})
		add := func(class oam.RefusalClass, relax knob, more []set, change ...set) {
			rows = append(rows, boundRow{typ: typ, path: section, class: class, with: append(append([]set(nil), with...), more...), change: change, relax: relax})
		}
		add(oam.RefusalReplicaMaximum, anyReplicas, nil, set{at: base + ".replicaCount", value: 9})
		add(oam.RefusalHostNamespace, allowNetwork, nil, set{at: base + ".hostNetwork", value: true})
		add(oam.RefusalRegistry, anyRegistry, nil, set{at: base + ".image", value: vmImageObject(foreignImage)})
		add(oam.RefusalResourceMaximum, anyCPU, nil, set{at: base + ".resources.limits.cpu", value: "8"})
		add(oam.RefusalPrivileged, allowPrivileged, nil, set{at: base + ".securityContext.privileged", value: true})
		add(oam.RefusalContainerCapability, anyCapability, nil, set{at: base + ".securityContext.capabilities.add", value: []any{"NET_ADMIN"}})
		add(oam.RefusalHostPath, allowHostPath, []set{{at: base + ".volumes[].name", value: "host"}}, set{at: base + ".volumes[].hostPath.path", value: "/data"})
		if !slices.Contains(claiming, section) {
			add(oam.RefusalStorageMaximum, anyStorage, []set{{at: base + ".volumes[].name", value: "scratch"}},
				set{at: base + ".volumes[].ephemeral.volumeClaimTemplate.spec.resources.requests.storage", value: "1Ti"})
		}
		rows = append(rows, boundRow{typ: typ, path: section, class: oam.RefusalExplicitSecret, strict: forbidSecrets, relax: allowSecrets, with: with,
			change: []set{{at: base + ".serviceScrapeSpec.endpoints[].port", value: "http"}, {at: base + ".serviceScrapeSpec.endpoints[].proxyURL", value: vmCredentialURL}}})
		if slices.Contains(claiming, section) {
			add(oam.RefusalStorageMaximum, anyStorage, nil, set{at: base + ".storage.volumeClaimTemplate.spec.resources.requests.storage", value: "1Ti"})
		}
	}
	return rows
}
