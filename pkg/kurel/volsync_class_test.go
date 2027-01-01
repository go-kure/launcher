package kurel

import (
	"slices"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// These tests pin how the `volsync` trait takes its snapshot class, and the
// StorageClass of its copy, from the Cluster Profile's VolumeSnapshotClass
// classes (go-kure/launcher#2074).

const (
	snapshotClassType = "snapshot.storage.k8s.io/v1/VolumeSnapshotClass"
	storageClassType  = "storage.k8s.io/v1/StorageClass"
)

// snapshotProfile has a default snapshot class whose copy takes copies, a second
// one with its own copy class, and one that names none.
const snapshotProfile = classProfileHead + `  classes:
    - {name: standard, type: storage.k8s.io/v1/StorageClass, default: true}
    - {name: copies, type: storage.k8s.io/v1/StorageClass}
    - {name: team-copies, type: storage.k8s.io/v1/StorageClass}
    - {name: csi-snapshots, type: snapshot.storage.k8s.io/v1/VolumeSnapshotClass, default: true, copyStorageClass: copies}
    - {name: team-snapshots, type: snapshot.storage.k8s.io/v1/VolumeSnapshotClass, copyStorageClass: team-copies}
    - {name: bare-snapshots, type: snapshot.storage.k8s.io/v1/VolumeSnapshotClass}
`

// noDefaultSnapshotProfile has a snapshot class and no default one.
const noDefaultSnapshotProfile = classProfileHead + `  classes:
    - {name: csi-snapshots, type: snapshot.storage.k8s.io/v1/VolumeSnapshotClass}
`

const volsyncRestoreProp = ", restore: {capacity: 1Gi}"

func volsyncApp(props string) string {
	return classApp("        - type: volsync\n          properties: {sourcePVC: data, schedule: \"@daily\"" + props + "}\n")
}

// volsyncMovers builds app and returns the restic section of the
// ReplicationSource and of the ReplicationDestination (nil where there is none),
// with the warnings the build wrote.
func volsyncMovers(t *testing.T, app, profile string) (source, destination map[string]any, warnings string) {
	t.Helper()
	docs, warnings, err := buildPVCDocsWithProfile(t, app, profile)
	if err != nil {
		t.Fatalf("build: %v\n%s", err, warnings)
	}
	source, destination = moversOf(t, docs)
	return source, destination, warnings
}

// moversOf is the two restic sections among a build's documents. A build without a
// ReplicationSource fails the test.
func moversOf(t *testing.T, docs []map[string]any) (source, destination map[string]any) {
	t.Helper()
	for _, d := range docs {
		switch d["kind"] {
		case "ReplicationSource":
			source = d["spec"].(map[string]any)["restic"].(map[string]any)
		case "ReplicationDestination":
			destination = d["spec"].(map[string]any)["restic"].(map[string]any)
		}
	}
	if source == nil {
		t.Fatalf("no ReplicationSource among %d documents", len(docs))
	}
	return source, destination
}

func wantMoverClasses(t *testing.T, mover map[string]any, storage, snapshot string) {
	t.Helper()
	for key, want := range map[string]string{"storageClassName": storage, "volumeSnapshotClassName": snapshot} {
		got, present := mover[key]
		if want == "" {
			if present {
				t.Errorf("%s = %v, want none", key, got)
			}
			continue
		}
		if got != want {
			t.Errorf("%s = %v (present %v), want %q", key, got, present, want)
		}
	}
}

func TestClass_VolsyncTraitResolution(t *testing.T) {
	cases := []struct {
		name     string
		props    string
		profile  string
		storage  string
		snapshot string
		warns    bool
	}{
		{name: "the default entry says both", profile: snapshotProfile, storage: "copies", snapshot: "csi-snapshots"},
		{name: "null", props: ", volumeSnapshotClassName: null", profile: snapshotProfile, storage: "copies", snapshot: "csi-snapshots"},
		{name: "a written entry and its copy class", props: ", volumeSnapshotClassName: team-snapshots", profile: snapshotProfile, storage: "team-copies", snapshot: "team-snapshots"},
		{name: "a written storage class wins", props: ", storageClassName: mine", profile: snapshotProfile, storage: "mine", snapshot: "csi-snapshots"},
		{name: "an entry with no copy class", props: ", volumeSnapshotClassName: bare-snapshots", profile: snapshotProfile, snapshot: "bare-snapshots"},
		{name: "Clone copies and takes no snapshot", props: ", copyMethod: Clone", profile: snapshotProfile, storage: "copies"},
		{name: "no classes", profile: classlessProfile, warns: true},
		{name: "no classes, a written storage class", props: ", storageClassName: mine", profile: classlessProfile, storage: "mine", warns: true},
		{name: "no classes, Clone", props: ", copyMethod: Clone", profile: classlessProfile},
		{name: "no classes, Direct", props: ", copyMethod: Direct", profile: classlessProfile},
		{name: "no classes, Clone with a restore", props: ", copyMethod: Clone" + volsyncRestoreProp, profile: classlessProfile, warns: true},
		{name: "no classes, Direct with a restore", props: ", copyMethod: Direct" + volsyncRestoreProp, profile: classlessProfile, warns: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			source, _, warnings := volsyncMovers(t, volsyncApp(tc.props), tc.profile)
			wantMoverClasses(t, source, tc.storage, tc.snapshot)
			switch {
			case !tc.warns && warnings != "":
				t.Errorf("unexpected warning: %s", warnings)
			case tc.warns && (strings.Count(warnings, "\n") != 1 || !strings.Contains(warnings, "VolumeSnapshotClass")):
				t.Errorf("warnings = %q, want one line about the VolumeSnapshotClass", warnings)
			}
		})
	}
}

// The restore takes the classes of the trait, and its own two are plain strings:
// a name the profile does not list passes there.
func TestClass_VolsyncRestoreClasses(t *testing.T) {
	cases := []struct {
		name     string
		props    string
		storage  string
		snapshot string
	}{
		{name: "the trait's", props: volsyncRestoreProp, storage: "copies", snapshot: "csi-snapshots"},
		{name: "beside a Direct backup", props: ", copyMethod: Direct" + volsyncRestoreProp, storage: "copies", snapshot: "csi-snapshots"},
		{name: "its own, listed nowhere", props: ", restore: {capacity: 1Gi, storageClassName: elsewhere, volumeSnapshotClassName: unlisted}", storage: "elsewhere", snapshot: "unlisted"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, destination, warnings := volsyncMovers(t, volsyncApp(tc.props), snapshotProfile)
			if destination == nil {
				t.Fatal("no ReplicationDestination")
			}
			wantMoverClasses(t, destination, tc.storage, tc.snapshot)
			if warnings != "" {
				t.Errorf("unexpected warning: %s", warnings)
			}
		})
	}
}

func TestClass_VolsyncTraitRefusals(t *testing.T) {
	cases := []struct {
		name    string
		props   string
		profile string
		want    []string
	}{
		{name: "a name the profile does not list", props: ", volumeSnapshotClassName: gold", profile: snapshotProfile, want: []string{`"gold"`, "VolumeSnapshotClass", "csi-snapshots"}},
		{name: "a written name and no classes", props: ", volumeSnapshotClassName: gold", profile: classlessProfile, want: []string{`"gold"`, "lists no VolumeSnapshotClass"}},
		{name: "classes and no default", profile: noDefaultSnapshotProfile, want: []string{"no default VolumeSnapshotClass", "`volumeSnapshotClassName`"}},
		// No object takes a snapshot class here, and the profile is still asked.
		{name: "Direct and no default", props: ", copyMethod: Direct", profile: noDefaultSnapshotProfile, want: []string{"no default VolumeSnapshotClass"}},
		{name: "a scope is no property", props: ", scope: team", profile: snapshotProfile, want: []string{`"scope"`, "`volumeSnapshotClassName`"}},
		{name: "the restore's name on the trait", props: ", volumeSnapshotClassName: unlisted, restore: {capacity: 1Gi, volumeSnapshotClassName: unlisted}", profile: snapshotProfile, want: []string{`"unlisted"`}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := buildPVCDocsWithProfile(t, volsyncApp(tc.props), tc.profile)
			if err == nil {
				t.Fatal("build succeeded, want a refusal")
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not name %s", err, want)
				}
			}
		})
	}
}

func snapshotClasses() []oam.ClusterClass {
	return []oam.ClusterClass{
		{Name: "copies", Type: storageClassType},
		{Name: "csi-snapshots", Type: snapshotClassType, Default: true, CopyStorageClass: "copies"},
	}
}

// The report lists a class only where an object takes it (go-kure/launcher#2131).
func TestClass_VolsyncReportsTheClassesItUses(t *testing.T) {
	const snapshot, storage = "volumeSnapshotClassName", "storageClassName"
	cases := []struct {
		name  string
		props string
		want  []string
	}{
		{name: "Clone leaves the default snapshot class unused", props: ", copyMethod: Clone", want: []string{storage}},
		{name: "Direct takes neither", props: ", copyMethod: Direct"},
		{name: "only the restore takes the two", props: ", copyMethod: Direct" + volsyncRestoreProp, want: []string{snapshot, storage}},
		{name: "only the restore takes the snapshot class", props: ", copyMethod: Clone" + volsyncRestoreProp, want: []string{snapshot, storage}},
		{name: "a restore with its own storage class", props: ", copyMethod: Direct, restore: {capacity: 1Gi, storageClassName: mine}", want: []string{snapshot}},
		{name: "a restore with its own two", props: ", copyMethod: Direct, restore: {capacity: 1Gi, storageClassName: mine, volumeSnapshotClassName: theirs}"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result, err := transformClass(t, volsyncApp(tc.props), oam.TransformContext{Classes: snapshotClasses()})
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, c := range result.Classes {
				got = append(got, c.Path)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("Classes = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestClass_VolsyncTransformContextBuiltInGo(t *testing.T) {
	t.Run("the result lists both resolutions", func(t *testing.T) {
		result, err := transformClass(t, volsyncApp(""), oam.TransformContext{Classes: snapshotClasses()})
		if err != nil {
			t.Fatal(err)
		}
		want := []oam.ClassResolution{
			{Component: "owner", Trait: "volsync", Path: "volumeSnapshotClassName", Kind: snapshotClassType, Class: "csi-snapshots", How: oam.ClassDefaulted},
			{Component: "owner", Trait: "volsync", Path: "storageClassName", Kind: storageClassType, Class: "copies", How: oam.ClassCopy},
		}
		if !slices.Equal(result.Classes, want) {
			t.Errorf("Classes = %+v, want %+v", result.Classes, want)
		}
	})
	t.Run("a written storage class is no resolution", func(t *testing.T) {
		result, err := transformClass(t, volsyncApp(", storageClassName: mine"), oam.TransformContext{Classes: snapshotClasses()})
		if err != nil {
			t.Fatal(err)
		}
		if len(result.Classes) != 1 {
			t.Errorf("Classes = %+v, want the snapshot class alone", result.Classes)
		}
	})
}
