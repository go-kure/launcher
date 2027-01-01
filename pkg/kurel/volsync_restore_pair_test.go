package kurel

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/shipped"
)

// transformVolsync builds app through the library, on a cluster of classes.
func transformVolsync(t *testing.T, app string, classes []oam.ClusterClass) *oam.PolicyResult {
	t.Helper()
	tr := NewBuiltinTransformer()
	parsed, err := oam.ParseWithExtraTypes([]byte(app), nil, tr.LowerableTypes())
	if err != nil {
		t.Fatal(err)
	}
	_, result, err := tr.TransformWithPolicy(parsed, oam.TransformContext{Classes: classes})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

// The report names the property that was set, and with no default class a
// restore that cannot take the chosen one is refused with what to write.
func TestClass_VolsyncRestoreReportAndRefusal(t *testing.T) {
	const blockOnly = classProfileHead + driverClasses + blockSnapshots
	result := transformVolsync(t, sharedBackup(", copyMethod: Clone, restore: {capacity: 1Gi}"), []oam.ClusterClass{
		{Name: "block", Type: storageClassType, Default: true, Driver: blockDriver},
		{Name: "files", Type: storageClassType, Serves: []string{"shared"}, Driver: filesDriver},
		{Name: "block-snapshots", Type: snapshotClassType, Default: true, Driver: blockDriver, CopyStorageClass: "block"},
	})
	var paths []string
	for _, c := range result.Classes {
		if c.Class == "block" {
			paths = append(paths, c.Path)
		}
	}
	if !slices.Equal(paths, []string{"restore.storageClassName"}) {
		t.Errorf("the copy class is reported at %q, want restore.storageClassName alone", paths)
	}
	// The same build through the platform file.
	volsyncMovers(t, sharedBackup(", copyMethod: Clone, restore: {capacity: 1Gi}"), blockOnly)

	const noDefault = classProfileHead + driverClasses +
		"    - {name: block-snapshots, type: snapshot.storage.k8s.io/v1/VolumeSnapshotClass, driver: block.csi.example.com}\n" +
		"    - {name: files-snapshots, type: snapshot.storage.k8s.io/v1/VolumeSnapshotClass, driver: files.csi.example.com}\n"
	_, _, err := buildPVCDocsWithProfile(t, sharedBackup(", restore: {capacity: 1Gi, storageClassName: block}"), noDefault)
	if err == nil || !strings.Contains(err.Error(), "write `restore.volumeSnapshotClassName`") {
		t.Errorf("error = %v, want one that says to write restore.volumeSnapshotClassName", err)
	}
	_, destination, _ := volsyncMovers(t, sharedBackup(", restore: {capacity: 1Gi, storageClassName: block, volumeSnapshotClassName: block-snapshots}"), noDefault)
	wantMoverClasses(t, destination, "block", "block-snapshots")
}

// restorePairBuilds gives the ReplicationDestination of one build after another:
// one transformer with the shipped types, and each profile text read once.
// buildInto loads both anew for every build, which is most of its cost, and
// writes the same bytes (go-kure/launcher#2161).
func restorePairBuilds(t *testing.T) func(app, profile string) map[string]any {
	t.Helper()
	tr := NewBuiltinTransformer()
	if _, err := shipped.Load(tr); err != nil {
		t.Fatal(err)
	}
	profiles := map[string]*oam.ClusterProfile{}
	return func(app, profile string) map[string]any {
		t.Helper()
		parsed, ok := profiles[profile]
		if !ok {
			p, err := oam.ParseClusterProfile([]byte(profile))
			if err != nil {
				t.Fatalf("profile: %v", err)
			}
			parsed, profiles[profile] = p, p
		}
		application, err := oam.ParseWithExtraTypes([]byte(app), nil, tr.LowerableTypes())
		if err != nil {
			t.Fatalf("application: %v", err)
		}
		res, err := Render(tr, RenderInput{Application: application, ApplicationSource: "app.yaml", Profile: parsed, ClusterID: "local"})
		if err != nil {
			t.Fatalf("build: %v", err)
		}
		_, destination := moversOf(t, decodeDocs(t, string(res.YAML)))
		return destination
	}
}

// A restore takes the chosen snapshot class only where its own volume is of
// that class's driver. Over every input, its volume and snapshot class are of
// one driver, or what the same platform file without `driver` gives.
func TestClass_VolsyncRestorePairOverAllInputs(t *testing.T) {
	const snapshotType = "snapshot.storage.k8s.io/v1/VolumeSnapshotClass"
	class := func(name, driver string, isDefault, copies bool) string {
		line := "    - {name: " + name + "-snapshots, type: " + snapshotType + ", default: " + fmt.Sprint(isDefault)
		if driver != "" {
			line += ", driver: " + driver
		}
		if copies {
			line += ", copyStorageClass: " + name
		}
		return line + "}\n"
	}
	// The class written with no driver, "" for none.
	driverless := []string{"", "block-snapshots", "files-snapshots", "files"}

	// A StorageClass and a snapshot class, written on the trait or the restore.
	written := func(key, block, files string) map[string][2]string {
		return map[string][2]string{
			"on neither":         {"", ""},
			"block on the trait": {", " + key + ": " + block, ""},
			"files on the trait": {", " + key + ": " + files, ""},
			"block on restore":   {"", ", " + key + ": " + block},
			"files on restore":   {"", ", " + key + ": " + files},
		}
	}
	storage := written("storageClassName", "block", "files")
	snapshot := written("volumeSnapshotClassName", "block-snapshots", "files-snapshots")

	without := strings.NewReplacer(", driver: "+blockDriver, "", ", driver: "+filesDriver, "")
	build := restorePairBuilds(t)
	before := map[string]string{}
	failures := 0
	for _, filesDefault := range []bool{false, true} {
		for _, copies := range [][2]bool{{true, true}, {true, false}, {false, true}, {false, false}} {
			for _, missing := range driverless {
				drivers := map[string]string{"block": blockDriver, "files": filesDriver, "block-snapshots": blockDriver, "files-snapshots": filesDriver}
				delete(drivers, missing)
				classes := driverClasses +
					class("block", drivers["block-snapshots"], !filesDefault, copies[0]) +
					class("files", drivers["files-snapshots"], filesDefault, copies[1])
				if missing == "files" {
					classes = strings.Replace(classes, ", driver: "+filesDriver+"}", "}", 1)
				}
				profile := classProfileHead + classes
				for sc, scAt := range storage {
					for vsc, vscAt := range snapshot {
						for _, method := range []string{"", "Snapshot", "Clone", "Direct"} {
							props := scAt[0] + vscAt[0] + ", restore: {capacity: 1Gi" + scAt[1] + vscAt[1] + "}"
							if method != "" {
								props += ", copyMethod: " + method
							}
							app := sharedBackup(props)
							destination := build(app, profile)
							volume, _ := destination["storageClassName"].(string)
							taken, _ := destination["volumeSnapshotClassName"].(string)
							// An unwritten volume takes the default StorageClass.
							driver := drivers[volume]
							if volume == "" {
								driver = drivers["block"]
							}
							if driver != "" && driver == drivers[taken] {
								continue
							}
							plain := without.Replace(profile)
							want, ok := before[plain+app]
							if !ok {
								d := build(app, plain)
								want = fmt.Sprintf("(%v, %v)", d["storageClassName"], d["volumeSnapshotClassName"])
								before[plain+app] = want
							}
							got := fmt.Sprintf("(%v, %v)", destination["storageClassName"], destination["volumeSnapshotClassName"])
							if got == want {
								continue
							}
							if failures++; failures <= 12 {
								t.Errorf("files default %v, copy classes %v, no driver on %q, StorageClass %s, snapshot class %s, copyMethod %q: restore %s, without drivers %s",
									filesDefault, copies, missing, sc, vsc, method, got, want)
							}
						}
					}
				}
			}
		}
	}
	if failures > 0 {
		t.Errorf("%d restores are of two drivers and not what they were", failures)
	}
}
