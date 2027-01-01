package kurel

import (
	"strings"
	"testing"
)

// A platform file that states no storage driver builds what it built before a
// class could state one (go-kure/launcher#2295).
func TestClass_NoDriverKeepsTheBytes(t *testing.T) {
	const profile = classProfileHead + `  classes:
    - {name: block, type: storage.k8s.io/v1/StorageClass, default: true}
    - {name: files, type: storage.k8s.io/v1/StorageClass, serves: [shared]}
    - {name: block-snapshots, type: snapshot.storage.k8s.io/v1/VolumeSnapshotClass, default: true, copyStorageClass: block}
    - {name: files-snapshots, type: snapshot.storage.k8s.io/v1/VolumeSnapshotClass, copyStorageClass: files}
`
	app := classApp("        - type: pvc\n          properties: {name: data, size: 1Gi, class: shared}\n" +
		"        - type: volsync\n          properties: {sourcePVC: owner-data, schedule: \"@daily\"}\n")
	var out, errOut strings.Builder
	dir := t.TempDir()
	if err := buildInto(&out, &errOut, writeTempFile(t, dir, "app.yaml", app), writeTempFile(t, dir, "cluster.yaml", profile)); err != nil {
		t.Fatal(err)
	}
	if out.String() != noDriverOutput || errOut.String() != "" {
		t.Errorf("stderr %q, output:\n%s", errOut.String(), out.String())
	}
}

// noDriverOutput is what the build prints for it.
const noDriverOutput = `apiVersion: batch/v1
kind: Job
metadata:
  labels:
    launcher.gokure.dev/application: my-app
    launcher.gokure.dev/component: owner
    launcher.gokure.dev/part: owner
  name: owner
  namespace: default
spec:
  template:
    metadata:
      labels:
        launcher.gokure.dev/application: my-app
        launcher.gokure.dev/component: owner
        launcher.gokure.dev/part: owner
    spec:
      containers:
      - image: ghcr.io/example/job:v1.0.0
        name: app
        resources: {}
      restartPolicy: Never
---
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  labels:
    launcher.gokure.dev/application: my-app
    launcher.gokure.dev/component: owner
    launcher.gokure.dev/part: owner
  name: owner-data
  namespace: default
spec:
  accessModes:
  - ReadWriteMany
  resources:
    requests:
      storage: 1Gi
  storageClassName: files
---
apiVersion: volsync.backube/v1alpha1
kind: ReplicationSource
metadata:
  labels:
    launcher.gokure.dev/application: my-app
    launcher.gokure.dev/component: owner
    launcher.gokure.dev/part: owner
  name: owner-data-backup
  namespace: default
spec:
  restic:
    copyMethod: Snapshot
    customCA: {}
    pruneIntervalDays: 14
    repository: owner-volsync-secret
    retain:
      daily: 7
      monthly: 3
      weekly: 4
    storageClassName: block
    volumeSnapshotClassName: block-snapshots
  sourcePVC: owner-data
  trigger:
    schedule: '@daily'
`
