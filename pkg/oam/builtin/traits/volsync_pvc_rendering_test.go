package traits_test

import (
	"testing"

	volsyncv1alpha1 "github.com/backube/volsync/api/v1alpha1"
	"github.com/go-kure/kure/pkg/stack"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/traits"
)

// volsyncSourceFromProps applies a volsync trait with the given inline properties
// and returns the generated ReplicationSource.
func volsyncSourceFromProps(t *testing.T, props map[string]any) *volsyncv1alpha1.ReplicationSource {
	t.Helper()
	h := &traits.VolSyncHandler{}
	bundle := newBundle()
	if err := h.Apply(&oam.Trait{Type: "volsync", Properties: props}, newApp("db", "default"), bundle); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	objs, err := bundle.Applications[0].Config.Generate(bundle.Applications[0])
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if len(objs) != 1 {
		t.Fatalf("expected 1 object, got %d", len(objs))
	}
	rs, ok := (*objs[0]).(*volsyncv1alpha1.ReplicationSource)
	if !ok {
		t.Fatalf("expected *ReplicationSource, got %T", *objs[0])
	}
	return rs
}

// --- copyMethod-aware class injection in Generate ---

func TestVolsyncGenerate_Snapshot_InjectsBothClasses(t *testing.T) {
	rs := volsyncSourceFromProps(t, map[string]any{
		"sourcePVC":               "data",
		"schedule":                "@daily",
		"copyMethod":              "Snapshot",
		"storageClassName":        "fast",
		"volumeSnapshotClassName": "csi-snapclass",
	})
	if rs.Spec.Restic.StorageClassName == nil || *rs.Spec.Restic.StorageClassName != "fast" {
		t.Errorf("Snapshot: expected storageClassName=fast, got %v", rs.Spec.Restic.StorageClassName)
	}
	if rs.Spec.Restic.VolumeSnapshotClassName == nil || *rs.Spec.Restic.VolumeSnapshotClassName != "csi-snapclass" {
		t.Errorf("Snapshot: expected volumeSnapshotClassName=csi-snapclass, got %v", rs.Spec.Restic.VolumeSnapshotClassName)
	}
}

func TestVolsyncGenerate_Clone_InjectsStorageClassOnly(t *testing.T) {
	rs := volsyncSourceFromProps(t, map[string]any{
		"sourcePVC":               "data",
		"schedule":                "@daily",
		"copyMethod":              "Clone",
		"storageClassName":        "fast",
		"volumeSnapshotClassName": "csi-snapclass",
	})
	if rs.Spec.Restic.StorageClassName == nil || *rs.Spec.Restic.StorageClassName != "fast" {
		t.Errorf("Clone: expected storageClassName=fast, got %v", rs.Spec.Restic.StorageClassName)
	}
	if rs.Spec.Restic.VolumeSnapshotClassName != nil {
		t.Errorf("Clone: expected volumeSnapshotClassName dropped, got %v", *rs.Spec.Restic.VolumeSnapshotClassName)
	}
}

func TestVolsyncGenerate_Direct_DropsBothInlineClasses(t *testing.T) {
	rs := volsyncSourceFromProps(t, map[string]any{
		"sourcePVC":               "data",
		"schedule":                "@daily",
		"copyMethod":              "Direct",
		"storageClassName":        "fast",
		"volumeSnapshotClassName": "csi-snapclass",
	})
	if rs.Spec.Restic.StorageClassName != nil {
		t.Errorf("Direct: expected storageClassName dropped, got %v", *rs.Spec.Restic.StorageClassName)
	}
	if rs.Spec.Restic.VolumeSnapshotClassName != nil {
		t.Errorf("Direct: expected volumeSnapshotClassName dropped, got %v", *rs.Spec.Restic.VolumeSnapshotClassName)
	}
}

// --- End-to-end: the profile's classes deliver and drop the two names ---

// renderComponentHandler is a trivial component handler used to wire a component
// carrying a volsync trait through the full Transform pipeline.
type renderComponentHandler struct{ typ string }

func (h *renderComponentHandler) CanHandle(t string) bool { return t == h.typ }
func (h *renderComponentHandler) ToApplicationConfig(_ *oam.Component, _ string) (stack.ApplicationConfig, error) {
	return &emptyGenerateConfig{}, nil
}

type emptyGenerateConfig struct{}

func (emptyGenerateConfig) Generate(_ *stack.Application) ([]*client.Object, error) { return nil, nil }

// volsyncSourceFromCluster walks the transformed cluster, finds the volsync
// sub-app, and returns its generated ReplicationSource.
func volsyncSourceFromCluster(t *testing.T, cluster *stack.Cluster) *volsyncv1alpha1.ReplicationSource {
	t.Helper()
	var apps []*stack.Application
	var walk func(n *stack.Node)
	walk = func(n *stack.Node) {
		if n == nil {
			return
		}
		if n.Bundle != nil {
			apps = append(apps, n.Bundle.Applications...)
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(cluster.Node)

	for _, a := range apps {
		if _, ok := oam.UnwrapConfig(a.Config).(*traits.VolsyncConfig); !ok {
			continue
		}
		objs, err := a.Config.Generate(a)
		if err != nil {
			t.Fatalf("Generate: %v", err)
		}
		if len(objs) != 1 {
			t.Fatalf("expected 1 object, got %d", len(objs))
		}
		rs, ok := (*objs[0]).(*volsyncv1alpha1.ReplicationSource)
		if !ok {
			t.Fatalf("expected *ReplicationSource, got %T", *objs[0])
		}
		return rs
	}
	t.Fatal("no volsync sub-app found in cluster")
	return nil
}

// volsyncClasses is a default VolumeSnapshotClass whose copies take the named
// StorageClass.
func volsyncClasses(snapshot, storage string) []oam.ClusterClass {
	return []oam.ClusterClass{
		{Name: storage, Type: "storage.k8s.io/v1/StorageClass"},
		{Name: snapshot, Type: "snapshot.storage.k8s.io/v1/VolumeSnapshotClass", Default: true, CopyStorageClass: storage},
	}
}

func transformVolsyncWithClasses(t *testing.T, copyMethod string) *volsyncv1alpha1.ReplicationSource {
	t.Helper()
	tr := oam.NewTransformer(
		map[string]oam.ComponentHandler{"webservice": &renderComponentHandler{typ: "webservice"}},
		map[string]oam.TraitHandler{"volsync": &traits.VolSyncHandler{}},
	)
	app := &oam.Application{
		Metadata: oam.Metadata{Name: "myapp", Namespace: "default"},
		Spec: oam.ApplicationSpec{Components: []oam.Component{{
			Name: "web",
			Type: "webservice",
			Traits: []oam.Trait{{
				Type: "volsync",
				Properties: map[string]any{
					"sourcePVC":  "data",
					"schedule":   "@daily",
					"copyMethod": copyMethod,
				},
			}},
		}}},
	}
	// Neither name is written: both come from the profile's classes.
	ctx := oam.TransformContext{Classes: volsyncClasses("csi-snapclass", "fast")}
	cluster, err := tr.Transform(app, ctx)
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	return volsyncSourceFromCluster(t, cluster)
}

func TestVolSync_Classes_Clone_InjectsCopyStorageClass(t *testing.T) {
	rs := transformVolsyncWithClasses(t, "Clone")
	if rs.Spec.Restic.StorageClassName == nil || *rs.Spec.Restic.StorageClassName != "fast" {
		t.Errorf("Clone: expected storageClassName=fast, got %v", rs.Spec.Restic.StorageClassName)
	}
	if rs.Spec.Restic.VolumeSnapshotClassName != nil {
		t.Errorf("Clone: expected volumeSnapshotClassName dropped, got %v", *rs.Spec.Restic.VolumeSnapshotClassName)
	}
}

func TestVolSync_Classes_Direct_DropsBothNames(t *testing.T) {
	rs := transformVolsyncWithClasses(t, "Direct")
	if rs.Spec.Restic.StorageClassName != nil {
		t.Errorf("Direct: expected storageClassName dropped, got %v", *rs.Spec.Restic.StorageClassName)
	}
	if rs.Spec.Restic.VolumeSnapshotClassName != nil {
		t.Errorf("Direct: expected volumeSnapshotClassName dropped, got %v", *rs.Spec.Restic.VolumeSnapshotClassName)
	}
}
