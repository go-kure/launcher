package kurel

import (
	"reflect"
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

// Where no driver is stated, or the default snapshot class is of the volume's,
// every backup and restore is what it is without drivers.
func TestClass_VolsyncMatrixWhereTheDefaultFits(t *testing.T) {
	const filesSnapshotDefault = classProfileHead + driverClasses +
		"    - {name: block-snapshots, type: snapshot.storage.k8s.io/v1/VolumeSnapshotClass, driver: block.csi.example.com, copyStorageClass: block}\n" +
		"    - {name: files-snapshots, type: snapshot.storage.k8s.io/v1/VolumeSnapshotClass, default: true, driver: files.csi.example.com, copyStorageClass: files}\n"
	without := strings.NewReplacer(", driver: "+blockDriver, "", ", driver: "+filesDriver, "")
	claims := map[string]struct{ trait, profile string }{
		"the first driver":  {dataClaimTrait(""), twoDrivers},
		"the second driver": {dataClaimTrait("shared"), filesSnapshotDefault},
	}
	restores := map[string]string{
		"no restore":                 "",
		"a restore":                  volsyncRestoreProp,
		"a restore of its own class": ", restore: {capacity: 1Gi, storageClassName: own, volumeSnapshotClassName: own}",
	}
	for claimName, claim := range claims {
		for _, method := range []string{"", "Snapshot", "Clone", "Direct"} {
			for restoreName, restore := range restores {
				t.Run(claimName+"/"+method+"/"+restoreName, func(t *testing.T) {
					props := restore
					if method != "" {
						props += ", copyMethod: " + method
					}
					app := classApp(claim.trait + backupTrait("owner-data", props))
					source, destination, warnings := volsyncMovers(t, app, claim.profile)
					wantSource, wantDestination, wantWarnings := volsyncMovers(t, app, without.Replace(claim.profile))
					if !reflect.DeepEqual(source, wantSource) || !reflect.DeepEqual(destination, wantDestination) || warnings != wantWarnings {
						t.Errorf("with drivers:\n%v\n%v\n%s\nwithout:\n%v\n%v\n%s", source, destination, warnings, wantSource, wantDestination, wantWarnings)
					}
				})
			}
		}
	}
}

// A restore is no copy of the claim's volume: it keeps the StorageClass of its
// snapshot class where the backup's copy is left without one.
func TestClass_VolsyncRestoreKeepsItsPair(t *testing.T) {
	const onlyBlock = classProfileHead + driverClasses + blockSnapshots
	const driverless = classProfileHead + driverClasses +
		"    - {name: s, type: snapshot.storage.k8s.io/v1/VolumeSnapshotClass, default: true, copyStorageClass: block}\n"
	cases := []struct{ name, method, profile, snapshot string }{
		{"Clone, every driver stated", "Clone", onlyBlock, "block-snapshots"},
		{"Clone, a snapshot class with no driver", "Clone", driverless, "s"},
		{"Snapshot, a snapshot class with no driver", "Snapshot", driverless, "s"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app := sharedBackup(", copyMethod: " + tc.method + volsyncRestoreProp)
			source, destination, _ := volsyncMovers(t, app, tc.profile)
			if got, ok := source["storageClassName"]; ok {
				t.Errorf("source storageClassName = %v, want none", got)
			}
			if destination == nil {
				t.Fatal("no ReplicationDestination")
			}
			wantMoverClasses(t, destination, "block", tc.snapshot)
		})
	}
}

// With a restore and no default, writing `copyMethod: Direct` is not enough,
// and the refusal says what else to write.
func TestClass_VolsyncDirectAdviceWithARestore(t *testing.T) {
	const noDefault = classProfileHead + driverClasses +
		"    - {name: a, type: snapshot.storage.k8s.io/v1/VolumeSnapshotClass, driver: block.csi.example.com}\n"
	const also = "`restore.volumeSnapshotClassName`"
	for name, restore := range map[string]string{"with a restore": volsyncRestoreProp, "without": ""} {
		_, _, err := buildPVCDocsWithProfile(t, sharedBackup(restore), noDefault)
		if err == nil {
			t.Fatalf("%s: build succeeded, want a refusal", name)
		}
		if got := strings.Contains(err.Error(), also); got != (restore != "") {
			t.Errorf("%s: error %q, names %s: %v", name, err, also, got)
		}
	}
	// What it says builds.
	volsyncMovers(t, sharedBackup(", copyMethod: Direct, restore: {capacity: 1Gi, volumeSnapshotClassName: a}"), noDefault)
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
