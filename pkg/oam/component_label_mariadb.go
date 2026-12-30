package oam

// mariadbGroup is the API group of the mariadb-operator's kinds
// (go-kure/launcher#1819).
const mariadbGroup = "k8s.mariadb.com"

// mariadbHolders returns the rows of the mariadb-operator kinds whose metadata
// reaches pods, which are held to both checks:
//
//   - a MariaDB's spec.inheritMetadata goes onto every object the operator
//     creates for it, its pods among them, and spec.podMetadata and
//     spec.metrics.exporter.podMetadata are the metadata of its instance pods
//     and of the exporter's;
//   - spec.podMetadata of a Backup, a PhysicalBackup, a Restore and a SqlJob is
//     the metadata of the pods of its Job.
//
// The metadata of the Jobs a MariaDB's bootstrap, Galera init and Galera
// recovery run reaches their pods, and is held to both checks. The metadata the
// operator puts on objects that are no pods is held to the consumer's reserved
// keys alone, as for the kinds above: the template of each Service and of each
// connection's Secret, and of each volume claim.
func mariadbHolders() []operatorMetadataKind {
	rows := []operatorMetadataKind{
		{mariadbGroup, "MariaDB", metadataHolder{path: []string{"spec", "inheritMetadata"}, in: ReservedKeyInInheritedMetadata, allPods: true}},
		{mariadbGroup, "MariaDB", metadataHolder{path: []string{"spec", "podMetadata"}, in: ReservedKeyInPodMetadata}},
		{mariadbGroup, "MariaDB", metadataHolder{path: []string{"spec", "metrics", "exporter", "podMetadata"}, in: ReservedKeyInPodMetadata}},
		{mariadbGroup, "PhysicalBackup", metadataHolder{path: []string{"spec", "storage", "volumeSnapshot", "metadata"}, in: ReservedKeyInVolumeSnapshot, noPods: true}},
	}
	for _, kind := range []string{"Backup", "PhysicalBackup", "Restore", "SqlJob"} {
		var noPodsWhere [][]string
		// A backup of volume snapshots runs no Job (operator 26.10.2).
		if kind == "PhysicalBackup" {
			noPodsWhere = [][]string{{"spec", "storage", "volumeSnapshot"}}
		}
		rows = append(rows,
			operatorMetadataKind{mariadbGroup, kind, metadataHolder{path: []string{"spec", "podMetadata"}, in: ReservedKeyInPodMetadata, allPods: true, noPodsWhere: noPodsWhere}},
			operatorMetadataKind{mariadbGroup, kind, metadataHolder{path: []string{"spec", "inheritMetadata"}, in: ReservedKeyInInheritedMetadata, allPods: true, noPodsWhere: noPodsWhere}})
	}
	noPods := func(in ReservedKeyHolder, path ...string) {
		rows = append(rows, operatorMetadataKind{mariadbGroup, "MariaDB", metadataHolder{path: path, in: in, noPods: true}})
	}
	for _, service := range []string{"service", "primaryService", "secondaryService"} {
		noPods(ReservedKeyInServiceTemplate, "spec", service, "metadata")
	}
	for _, connection := range []string{"connection", "primaryConnection", "secondaryConnection"} {
		noPods(ReservedKeyInSecretTemplate, "spec", connection, "secretTemplate", "metadata")
	}
	noPods(ReservedKeyInVolumeClaimTemplate, "spec", "storage", "volumeClaimTemplate", "metadata")
	noPods(ReservedKeyInVolumeClaimTemplate, "spec", "galera", "config", "volumeClaimTemplate", "metadata")
	noPods(ReservedKeyInVolumeClaimTemplate, "spec", "volumes", listStep, "ephemeral", "volumeClaimTemplate", "metadata")
	// The metadata of those Jobs goes onto their pods (the operator merges it
	// into the pod template's metadata), so it is held to both checks.
	for _, path := range [][]string{
		{"spec", "bootstrapFrom", "restoreJob", "metadata"},
		{"spec", "galera", "initJob", "metadata"},
		{"spec", "galera", "recovery", "job", "metadata"},
	} {
		rows = append(rows, operatorMetadataKind{mariadbGroup, "MariaDB", metadataHolder{path: path, in: reservedKeyInMariadbJob}})
	}
	// The restore Job of a replica's bootstrap is built from a physical backup,
	// and its pod metadata comes from spec.inheritMetadata and spec.podMetadata
	// alone (BuildPhysicalBackupRestoreJob, operator 26.10.2): its own metadata
	// reaches no pod, so the reserved keys are all that hold it.
	noPods(reservedKeyInMariadbReplicaJob, "spec", "replication", "replica", "bootstrapFrom", "restoreJob", "metadata")
	return rows
}

// reservedKeyInMariadbJob is the metadata of a Job a MariaDB's bootstrap,
// Galera init or Galera recovery runs.
const reservedKeyInMariadbJob ReservedKeyHolder = "job metadata"

// reservedKeyInMariadbReplicaJob is the metadata of the restore Job of a
// replica's bootstrap, which reaches no pod.
const reservedKeyInMariadbReplicaJob ReservedKeyHolder = "replica restore job metadata"
