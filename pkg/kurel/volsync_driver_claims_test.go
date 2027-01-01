package kurel

import (
	"slices"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// These tests pin which claim a backup's driver is read from, and what a backup
// that takes no snapshot of it gets (go-kure/launcher#2295).

// filesDefault has the files StorageClass as the default and a block default
// snapshot class.
const filesDefault = classProfileHead + `  classes:
    - {name: block, type: storage.k8s.io/v1/StorageClass, driver: block.csi.example.com}
    - {name: files, type: storage.k8s.io/v1/StorageClass, default: true, driver: files.csi.example.com}
` + blockSnapshots + filesSnapshots

// A claim is found by the name its object gets, not by its component's, and
// with the class the build gives it.
func TestClass_VolsyncClaimAsBuilt(t *testing.T) {
	renamed := func(claim string) string {
		return classApp(backupTrait(claim, "")) +
			"    - name: data\n      type: persistentvolumeclaim\n      properties: {size: 1Gi, objectName: real, storageClassName: files}\n"
	}
	cases := []struct{ name, app, profile, snapshot string }{
		{"a renamed claim", renamed("real"), twoDrivers, "files-snapshots"},
		{"the component's name is no claim", renamed("data"), twoDrivers, "block-snapshots"},
		{"a claim component given the default class", componentClaim(""), filesDefault, "files-snapshots"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			source, _, _ := volsyncMovers(t, tc.app, tc.profile)
			if got := source["volumeSnapshotClassName"]; got != tc.snapshot {
				t.Errorf("volumeSnapshotClassName = %v, want %q", got, tc.snapshot)
			}
		})
	}
}

// A Go caller may write a pvc trait's class as a string type of its own.
func TestClass_VolsyncClaimWithANamedStringClass(t *testing.T) {
	type text string
	classes := []oam.ClusterClass{
		{Name: "block", Type: storageClassType, Default: true, Driver: blockDriver},
		{Name: "files", Type: storageClassType, Serves: []string{"shared"}, Driver: filesDriver},
		{Name: "block-snapshots", Type: snapshotClassType, Default: true, Driver: blockDriver},
		{Name: "files-snapshots", Type: snapshotClassType, Driver: filesDriver},
	}
	tr := NewBuiltinTransformer()
	app, err := oam.ParseWithExtraTypes([]byte(classApp(dataClaimTrait("")+backupTrait("owner-data", ""))), nil, tr.LowerableTypes())
	if err != nil {
		t.Fatal(err)
	}
	app.Spec.Components[0].Traits[0].Properties["class"] = text("shared")
	_, result, err := tr.TransformWithPolicy(app, oam.TransformContext{Classes: classes})
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(result.Classes, func(c oam.ClassResolution) bool { return c.Path == "volumeSnapshotClassName" })
	if i < 0 || result.Classes[i].Class != "files-snapshots" {
		t.Errorf("Classes = %+v, want files-snapshots", result.Classes)
	}
}

// A backup that takes no snapshot of the claim is not refused or warned about
// for the snapshot class, and its restore keeps a pair that fits each other.
func TestClass_VolsyncWithoutASnapshotOfTheClaim(t *testing.T) {
	const onlyBlock = classProfileHead + driverClasses + blockSnapshots
	const noDefault = classProfileHead + driverClasses +
		"    - {name: a, type: snapshot.storage.k8s.io/v1/VolumeSnapshotClass, driver: block.csi.example.com}\n" +
		"    - {name: b, type: snapshot.storage.k8s.io/v1/VolumeSnapshotClass}\n"

	for _, method := range []string{"Direct", "Clone"} {
		t.Run(method+" with no default snapshot class", func(t *testing.T) {
			source, _, _ := volsyncMovers(t, sharedBackup(", copyMethod: "+method), noDefault)
			wantMoverClasses(t, source, "", "")
		})
	}
	t.Run("Direct with a restore keeps the default pair, without a warning", func(t *testing.T) {
		for _, profile := range []string{onlyBlock, unstatedDrivers} {
			_, destination, warnings := volsyncMovers(t, sharedBackup(", copyMethod: Direct"+volsyncRestoreProp), profile)
			wantMoverClasses(t, destination, "block", "block-snapshots")
			if strings.Contains(warnings, "the backup fails") {
				t.Errorf("unexpected warning: %s", warnings)
			}
		}
	})
	t.Run("Clone copies into no class of another driver", func(t *testing.T) {
		source, _, _ := volsyncMovers(t, sharedBackup(", copyMethod: Clone"), classProfileHead+driverClasses+
			"    - {name: s, type: snapshot.storage.k8s.io/v1/VolumeSnapshotClass, default: true, copyStorageClass: block}\n")
		wantMoverClasses(t, source, "", "")
	})
}

// An in-tree provisioner has a snapshot driver of another name.
func TestClass_CopyClassOfAnInTreeProvisioner(t *testing.T) {
	profile := classProfileHead + "  classes:\n" +
		"    - {name: legacy, type: storage.k8s.io/v1/StorageClass, driver: kubernetes.io/aws-ebs}\n" +
		"    - {name: s, type: snapshot.storage.k8s.io/v1/VolumeSnapshotClass, driver: ebs.csi.aws.com, copyStorageClass: legacy}\n"
	if _, err := oam.ParseClusterProfile([]byte(profile)); err != nil {
		t.Error(err)
	}
}
