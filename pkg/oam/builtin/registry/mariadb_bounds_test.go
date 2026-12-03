package registry_test

import (
	"github.com/go-kure/launcher/pkg/oam"
)

// The bounds of the mariadb-operator kinds (go-kure/launcher#1819): mariadb,
// mariadb-backup, mariadb-physicalbackup, mariadb-restore and mariadb-sqljob.
// Each is held by one walk of the decoded type (the components package,
// mariadb_common.go), and each row here is one place of it, below the top-level
// property that declares the class.

// mariadbPassing is the properties each kind starts from: the fields the
// operator requires, within the strict policy.
func mariadbPassing(typ string) map[string]any {
	claim := map[string]any{"accessModes": []any{"ReadWriteOnce"}, "resources": map[string]any{"requests": map[string]any{"storage": "1Gi"}}}
	db := map[string]any{"name": "db"}
	switch typ {
	case "mariadb":
		return map[string]any{"image": boundImage, "storage": map[string]any{"size": "1Gi"}}
	case "mariadb-backup", "mariadb-physicalbackup":
		return map[string]any{"mariaDbRef": db, "storage": map[string]any{"persistentVolumeClaim": claim}}
	case "mariadb-restore":
		return map[string]any{"mariaDbRef": db, "backupRef": map[string]any{"name": "backup"}}
	default:
		return map[string]any{"mariaDbRef": db, "username": "app", "passwordSecretKeyRef": map[string]any{"name": "sql-credentials", "key": "password"}, "sql": "SELECT 1"}
	}
}

// mariadbRows are the tested bounds of the five kinds.
func mariadbRows() []boundRow {
	var rows []boundRow
	add := func(typ, path string, class oam.RefusalClass, relax knob, change ...set) {
		rows = append(rows, boundRow{typ: typ, path: path, class: class, change: change, relax: relax})
	}
	// podFields are the places every kind that runs a pod holds: resources and
	// the two checks of a security context.
	for _, typ := range []string{"mariadb", "mariadb-backup", "mariadb-physicalbackup", "mariadb-restore", "mariadb-sqljob"} {
		add(typ, "resources", oam.RefusalResourceMaximum, anyCPU, set{at: "resources.limits.cpu", value: "8"})
		add(typ, "securityContext", oam.RefusalPrivileged, allowPrivileged, set{at: "securityContext.privileged", value: true})
		add(typ, "securityContext", oam.RefusalContainerCapability, anyCapability,
			set{at: "securityContext.capabilities.add", value: []any{"NET_ADMIN"}})
	}
	// The job kinds' claims and host paths.
	for _, typ := range []string{"mariadb-backup", "mariadb-physicalbackup"} {
		add(typ, "storage", oam.RefusalStorageMaximum, anyStorage, set{at: "storage.persistentVolumeClaim.resources.requests.storage", value: "1Ti"})
		add(typ, "storage", oam.RefusalHostPath, allowHostPath, set{at: "storage.volume.hostPath.path", value: "/data"})
	}
	for _, typ := range []string{"mariadb-backup", "mariadb-physicalbackup", "mariadb-restore"} {
		add(typ, "stagingStorage", oam.RefusalStorageMaximum, anyStorage, set{at: "stagingStorage.persistentVolumeClaim.resources.requests.storage", value: "1Ti"})
		add(typ, "stagingStorage", oam.RefusalHostPath, allowHostPath, set{at: "stagingStorage.volume.hostPath.path", value: "/data"})
	}
	add("mariadb-restore", "volume", oam.RefusalHostPath, allowHostPath, set{at: "volume.hostPath.path", value: "/data"})

	// MariaDB: the instance count, the images, the storage and the nested
	// sub-objects that run a pod or a Job of their own.
	m := func(path string, class oam.RefusalClass, relax knob, change ...set) {
		add("mariadb", path, class, relax, change...)
	}
	m("replicas", oam.RefusalReplicaMaximum, anyReplicas, set{at: "replicas", value: 9})
	m("image", oam.RefusalRegistry, anyRegistry, set{at: "image", value: foreignImage})
	m("storage", oam.RefusalStorageMaximum, anyStorage, set{at: "storage.size", value: "1Ti"})
	m("volumes", oam.RefusalHostPath, allowHostPath,
		set{at: "volumes[].name", value: "host"}, set{at: "volumes[].hostPath.path", value: "/data"})
	m("volumes", oam.RefusalStorageMaximum, anyStorage,
		set{at: "volumes[].name", value: "scratch"}, set{at: "volumes[].ephemeral.volumeClaimTemplate.resources.requests.storage", value: "1Ti"})
	for _, list := range []string{"initContainers", "sidecarContainers"} {
		with := []set{{at: list + "[].name", value: "extra"}, {at: list + "[].image", value: boundImage}}
		rows = append(rows,
			boundRow{typ: "mariadb", path: list, class: oam.RefusalRegistry, relax: anyRegistry, with: with,
				change: []set{{at: list + "[].image", value: foreignImage}}},
			boundRow{typ: "mariadb", path: list, class: oam.RefusalResourceMaximum, relax: anyCPU, with: with,
				change: []set{{at: list + "[].resources.limits.cpu", value: "8"}}})
	}
	m("bootstrapFrom", oam.RefusalHostPath, allowHostPath, set{at: "bootstrapFrom.volume.hostPath.path", value: "/data"})
	m("bootstrapFrom", oam.RefusalResourceMaximum, anyCPU, set{at: "bootstrapFrom.restoreJob.resources.limits.cpu", value: "8"})
	m("bootstrapFrom", oam.RefusalStorageMaximum, anyStorage,
		set{at: "bootstrapFrom.stagingStorage.persistentVolumeClaim.resources.requests.storage", value: "1Ti"})
	// Each of the three sections that run a container of their own: the image,
	// the cpu of its resources, and its security context.
	for _, section := range []struct {
		path   string
		parts  []string
		resRef string
	}{
		{"metrics", []string{"exporter"}, "metrics.exporter.resources.limits.cpu"},
		{"galera", []string{"agent", "initContainer"}, "galera.agent.resources.limits.cpu"},
		{"replication", []string{"agent", "initContainer"}, "replication.agent.resources.limits.cpu"},
	} {
		part := section.parts[0]
		m(section.path, oam.RefusalRegistry, anyRegistry, set{at: section.path + "." + part + ".image", value: foreignImage})
		m(section.path, oam.RefusalResourceMaximum, anyCPU, set{at: section.resRef, value: "8"})
		m(section.path, oam.RefusalPrivileged, allowPrivileged, set{at: section.path + "." + part + ".securityContext.privileged", value: true})
		m(section.path, oam.RefusalContainerCapability, anyCapability,
			set{at: section.path + "." + part + ".securityContext.capabilities.add", value: []any{"NET_ADMIN"}})
	}
	m("galera", oam.RefusalStorageMaximum, anyStorage,
		set{at: "galera.config.volumeClaimTemplate.resources.requests.storage", value: "1Ti"})
	return rows
}
