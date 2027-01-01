package kurel

import (
	"slices"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// These tests pin how the `volsync` trait takes the snapshot class of the
// storage driver of the volume it backs up (go-kure/launcher#2295).

const (
	blockDriver = "block.csi.example.com"
	filesDriver = "files.csi.example.com"
)

// driverClasses are two StorageClasses of two drivers, the block one default.
const driverClasses = `  classes:
    - {name: block, type: storage.k8s.io/v1/StorageClass, default: true, driver: block.csi.example.com}
    - {name: files, type: storage.k8s.io/v1/StorageClass, serves: [shared], driver: files.csi.example.com}
`

const (
	blockSnapshots = "    - {name: block-snapshots, type: snapshot.storage.k8s.io/v1/VolumeSnapshotClass, default: true, driver: block.csi.example.com, copyStorageClass: block}\n"
	filesSnapshots = "    - {name: files-snapshots, type: snapshot.storage.k8s.io/v1/VolumeSnapshotClass, driver: files.csi.example.com, copyStorageClass: files}\n"
)

// twoDrivers has a snapshot class for each driver, the block one default.
const twoDrivers = classProfileHead + driverClasses + blockSnapshots + filesSnapshots

// dataClaimTrait is a pvc trait whose claim, owner-data, takes class alias, the
// default StorageClass for "".
func dataClaimTrait(alias string) string {
	class := ""
	if alias != "" {
		class = ", class: " + alias
	}
	return "        - type: pvc\n          properties: {name: data, size: 1Gi" + class + "}\n"
}

// backupTrait is a volsync trait that backs up claim.
func backupTrait(claim, props string) string {
	return "        - type: volsync\n          properties: {sourcePVC: " + claim + ", schedule: \"@daily\"" + props + "}\n"
}

// sharedBackup backs up a claim of the files driver, the second one.
func sharedBackup(props string) string {
	return classApp(dataClaimTrait("shared") + backupTrait("owner-data", props))
}

// componentClaim is an app whose claim is a persistentvolumeclaim component
// named data, with storage its properties beside size.
func componentClaim(storage string) string {
	return classApp(backupTrait("data", "")) +
		"    - name: data\n      type: persistentvolumeclaim\n      properties: {size: 1Gi" + storage + "}\n"
}

// volumeClaim is a webservice whose workload volume becomes the claim web-data.
const volumeClaim = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: my-app
  namespace: default
spec:
  components:
    - name: web
      type: webservice
      properties:
        image: ghcr.io/example/web:v1.0.0
        volumes: [{name: data, type: pvc, mountPath: /data, size: 1Gi, storageClass: files}]
      traits:
        - type: volsync
          properties: {sourcePVC: web-data, schedule: "@daily"}
`

func TestClass_VolsyncTakesTheSnapshotClassOfTheDriver(t *testing.T) {
	cases := []struct {
		name     string
		app      string
		profile  string
		storage  string
		snapshot string
	}{
		{name: "a pvc trait on the second driver", app: sharedBackup(""), profile: twoDrivers, storage: "files", snapshot: "files-snapshots"},
		{name: "the backup written before the claim", app: classApp(backupTrait("owner-data", "") + dataClaimTrait("shared")), profile: twoDrivers, storage: "files", snapshot: "files-snapshots"},
		{name: "a claim component", app: componentClaim(", storageClassName: files"), profile: twoDrivers, storage: "files", snapshot: "files-snapshots"},
		{name: "a claim of a workload volume", app: volumeClaim, profile: twoDrivers, storage: "files", snapshot: "files-snapshots"},
		{name: "an unwritten class is the default one", app: componentClaim(""), profile: twoDrivers, storage: "block", snapshot: "block-snapshots"},
		{name: "a Clone copy takes the copy class of the driver", app: sharedBackup(", copyMethod: Clone"), profile: twoDrivers, storage: "files"},
		{name: "the only one of the driver, no default", app: sharedBackup(""), profile: classProfileHead + driverClasses + filesSnapshots, storage: "files", snapshot: "files-snapshots"},
		{
			name: "the default one of the driver", app: sharedBackup(""),
			profile: classProfileHead + driverClasses +
				"    - {name: a, type: snapshot.storage.k8s.io/v1/VolumeSnapshotClass, driver: files.csi.example.com}\n" +
				"    - {name: b, type: snapshot.storage.k8s.io/v1/VolumeSnapshotClass, driver: files.csi.example.com, default: true}\n",
			snapshot: "b",
		},
		// The class of the volume is not known: the default stands.
		{name: "a claim the package only names", app: classApp(backupTrait("elsewhere", "")), profile: twoDrivers, storage: "block", snapshot: "block-snapshots"},
		{name: "a class the file does not list", app: componentClaim(", storageClassName: hand-picked"), profile: twoDrivers, storage: "block", snapshot: "block-snapshots"},
		{name: "a claim that asks for no class", app: componentClaim(`, storageClassName: ""`), profile: twoDrivers, storage: "block", snapshot: "block-snapshots"},
		{
			name: "an in-tree provisioner names no snapshot driver", app: sharedBackup(""),
			profile: classProfileHead + strings.Replace(driverClasses, filesDriver+"}", "kubernetes.io/aws-ebs}", 1) + blockSnapshots,
			storage: "block", snapshot: "block-snapshots",
		},
		{
			name: "a written class stays", app: sharedBackup(", volumeSnapshotClassName: block-snapshots"),
			profile: twoDrivers, storage: "block", snapshot: "block-snapshots",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			source, _, warnings := volsyncMovers(t, tc.app, tc.profile)
			wantMoverClasses(t, source, tc.storage, tc.snapshot)
			if named := strings.HasPrefix(tc.name, "a written class"); named != strings.Contains(warnings, "the backup fails on the cluster") {
				t.Errorf("warnings = %q", warnings)
			}
		})
	}
}

// The restore takes the classes of the trait, those of the driver.
func TestClass_VolsyncRestoreTakesTheDriversClasses(t *testing.T) {
	_, destination, _ := volsyncMovers(t, sharedBackup(", copyMethod: Direct"+volsyncRestoreProp), twoDrivers)
	if destination == nil {
		t.Fatal("no ReplicationDestination")
	}
	wantMoverClasses(t, destination, "files", "files-snapshots")
}

// unstatedDrivers has a default snapshot class of the block driver and one that
// states none.
const unstatedDrivers = classProfileHead + driverClasses + blockSnapshots +
	"    - {name: other, type: snapshot.storage.k8s.io/v1/VolumeSnapshotClass}\n"

func TestClass_VolsyncWhereNoSnapshotClassFits(t *testing.T) {
	const onlyBlock = classProfileHead + driverClasses + blockSnapshots

	t.Run("every driver stated: refused", func(t *testing.T) {
		_, _, err := buildPVCDocsWithProfile(t, sharedBackup(""), onlyBlock)
		if err == nil {
			t.Fatal("build succeeded, want a refusal")
		}
		for _, want := range []string{filesDriver, blockDriver, `"owner-data"`, `"files"`, "block-snapshots", "driver: " + filesDriver, "`copyMethod: Direct`"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error %q does not name %s", err, want)
			}
		}
	})
	t.Run("one states none: the default stands with a warning", func(t *testing.T) {
		source, _, warnings := volsyncMovers(t, sharedBackup(""), unstatedDrivers)
		wantMoverClasses(t, source, "block", "block-snapshots")
		for _, want := range []string{blockDriver, filesDriver, "the backup fails on the cluster, not the build"} {
			if !strings.Contains(warnings, want) {
				t.Errorf("warnings %q do not name %s", warnings, want)
			}
		}
		if strings.Count(warnings, "\n") != 1 {
			t.Errorf("warnings = %q, want one line", warnings)
		}
	})
	t.Run("no snapshot class listed: built with none", func(t *testing.T) {
		source, _, warnings := volsyncMovers(t, sharedBackup(""), classProfileHead+driverClasses)
		wantMoverClasses(t, source, "", "")
		if strings.Contains(warnings, "driver") || !strings.Contains(warnings, "cluster's default VolumeSnapshotClass") {
			t.Errorf("warnings = %q, want only the one about the cluster's default", warnings)
		}
	})
	for _, method := range []string{"Direct", "Clone"} {
		t.Run(method+" takes no snapshot: built with no copy class of another driver", func(t *testing.T) {
			source, _, warnings := volsyncMovers(t, sharedBackup(", copyMethod: "+method), onlyBlock)
			wantMoverClasses(t, source, "", "")
			if warnings != "" {
				t.Errorf("unexpected warning: %s", warnings)
			}
		})
	}
}

func TestClass_VolsyncSeveralSnapshotClassesOfTheDriver(t *testing.T) {
	profile := twoDrivers +
		"    - {name: more-files-snapshots, type: snapshot.storage.k8s.io/v1/VolumeSnapshotClass, driver: files.csi.example.com}\n"
	_, _, err := buildPVCDocsWithProfile(t, sharedBackup(""), profile)
	if err == nil {
		t.Fatal("build succeeded, want a refusal")
	}
	for _, want := range []string{"files-snapshots, more-files-snapshots", "`volumeSnapshotClassName`", filesDriver} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not name %s", err, want)
		}
	}
}

// A class taken for the driver is reported as such, and one the default rule
// takes anyway is not.
func TestClass_VolsyncReportsTheDriverChoice(t *testing.T) {
	classes := []oam.ClusterClass{
		{Name: "block", Type: storageClassType, Default: true, Driver: blockDriver},
		{Name: "files", Type: storageClassType, Serves: []string{"shared"}, Driver: filesDriver},
		{Name: "block-snapshots", Type: snapshotClassType, Default: true, Driver: blockDriver},
		{Name: "files-snapshots", Type: snapshotClassType, Driver: filesDriver},
	}
	for alias, how := range map[string]oam.ClassHow{"shared": oam.ClassByDriver, "": oam.ClassDefaulted} {
		result, err := transformClass(t, classApp(dataClaimTrait(alias)+backupTrait("owner-data", "")), oam.TransformContext{Classes: classes})
		if err != nil {
			t.Fatal(err)
		}
		i := slices.IndexFunc(result.Classes, func(c oam.ClassResolution) bool { return c.Path == "volumeSnapshotClassName" })
		if i < 0 || result.Classes[i].How != how {
			t.Errorf("alias %q: Classes = %+v, want How %s", alias, result.Classes, how)
		}
	}
}

func TestClass_DriverRefusedInThePlatformFile(t *testing.T) {
	cases := []struct{ name, classes, want string }{
		{"on another type", "    - {name: a, type: networking.k8s.io/v1/IngressClass, driver: x.example.com}\n", "takes no driver"},
		{"written empty", "    - {name: a, type: storage.k8s.io/v1/StorageClass, driver: \"\"}\n", "empty"},
		{"no driver name", "    - {name: a, type: storage.k8s.io/v1/StorageClass, driver: \"not a name\"}\n", "not the name of a storage driver"},
		{
			"a copy class of another driver", driverClassLines + "    - {name: s, type: snapshot.storage.k8s.io/v1/VolumeSnapshotClass, driver: block.csi.example.com, copyStorageClass: files}\n",
			"spec.classes[2].copyStorageClass",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := oam.ParseClusterProfile([]byte(classProfileHead + "  classes:\n" + tc.classes))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want one naming %q", err, tc.want)
			}
		})
	}
}

// driverClassLines are the class lines of driverClasses.
var driverClassLines = strings.TrimPrefix(driverClasses, "  classes:\n")
