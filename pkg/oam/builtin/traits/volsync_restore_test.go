package traits_test

import (
	"errors"
	"maps"
	"strings"
	"testing"

	volsyncv1alpha1 "github.com/backube/volsync/api/v1alpha1"
	"github.com/go-kure/kure/pkg/stack"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/traits"
)

// The volsync trait's `restore` option (go-kure/launcher#1809): an opt-in
// object that adds a ReplicationDestination beside the ReplicationSource, on
// the same restic repository Secret.

// restoreProps is a volsync trait with a restore of 10Gi; extra keys of the
// restore object and of the trait are merged over it.
func restoreProps(restore map[string]any, trait map[string]any) map[string]any {
	props := map[string]any{
		"sourcePVC": "data",
		"schedule":  "@daily",
		"restore":   map[string]any{"capacity": "10Gi"},
	}
	if restore != nil {
		r := props["restore"].(map[string]any)
		maps.Copy(r, restore)
	}
	maps.Copy(props, trait)
	return props
}

// applyVolsync applies the trait to component "db" in "default" and returns
// the objects of its sub-application.
func applyVolsync(t *testing.T, props map[string]any) []client.Object {
	t.Helper()
	bundle := newBundle()
	if err := (&traits.VolSyncHandler{}).Apply(&oam.Trait{Type: "volsync", Properties: props}, newApp("db", "default"), bundle); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if len(bundle.Applications) != 1 {
		t.Fatalf("expected one sub-application, got %d", len(bundle.Applications))
	}
	objs, err := bundle.Applications[0].Config.Generate(bundle.Applications[0])
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	out := make([]client.Object, 0, len(objs))
	for _, o := range objs {
		out = append(out, *o)
	}
	return out
}

// sourceAndDestination returns the two objects a restore makes, in order.
func sourceAndDestination(t *testing.T, objs []client.Object) (*volsyncv1alpha1.ReplicationSource, *volsyncv1alpha1.ReplicationDestination) {
	t.Helper()
	if len(objs) != 2 {
		t.Fatalf("expected a ReplicationSource and a ReplicationDestination, got %d objects", len(objs))
	}
	rs, ok := objs[0].(*volsyncv1alpha1.ReplicationSource)
	if !ok {
		t.Fatalf("first object is %T, want *ReplicationSource", objs[0])
	}
	rd, ok := objs[1].(*volsyncv1alpha1.ReplicationDestination)
	if !ok {
		t.Fatalf("second object is %T, want *ReplicationDestination", objs[1])
	}
	return rs, rd
}

// TestVolSyncRestore_Shape: the destination's name, namespace, trigger, mover
// and volume options when only the capacity is authored.
func TestVolSyncRestore_Shape(t *testing.T) {
	_, rd := sourceAndDestination(t, applyVolsync(t, restoreProps(nil, nil)))
	if rd.Name != "data-restore" || rd.Namespace != "default" {
		t.Errorf("destination = %s/%s, want default/data-restore", rd.Namespace, rd.Name)
	}
	if rd.APIVersion != "volsync.backube/v1alpha1" || rd.Kind != "ReplicationDestination" {
		t.Errorf("type = %s %s, want volsync.backube/v1alpha1 ReplicationDestination", rd.APIVersion, rd.Kind)
	}
	if rd.Spec.Trigger == nil || rd.Spec.Trigger.Manual != "restore-once" || rd.Spec.Trigger.Schedule != nil {
		t.Errorf("trigger = %+v, want manual restore-once and no schedule", rd.Spec.Trigger)
	}
	if rd.Spec.Rsync != nil || rd.Spec.RsyncTLS != nil || rd.Spec.Rclone != nil || rd.Spec.External != nil {
		t.Errorf("only the restic mover may be set: %+v", rd.Spec)
	}
	restic := rd.Spec.Restic
	if restic == nil {
		t.Fatal("restic mover missing")
	}
	if restic.CopyMethod != volsyncv1alpha1.CopyMethodSnapshot {
		t.Errorf("copyMethod = %q, want Snapshot", restic.CopyMethod)
	}
	if restic.Capacity == nil || restic.Capacity.Cmp(resource.MustParse("10Gi")) != 0 {
		t.Errorf("capacity = %v, want 10Gi", restic.Capacity)
	}
	if len(restic.AccessModes) != 1 || restic.AccessModes[0] != corev1.ReadWriteOnce {
		t.Errorf("accessModes = %v, want [ReadWriteOnce]", restic.AccessModes)
	}
	if restic.DestinationPVC != nil {
		t.Errorf("destinationPVC = %q: the trait never writes into a claim", *restic.DestinationPVC)
	}
	if restic.RestoreAsOf != nil || restic.Previous != nil {
		t.Errorf("restoreAsOf/previous must stay unset: %v %v", restic.RestoreAsOf, restic.Previous)
	}
}

// TestVolSyncRestore_SharesTheBackupSecret: the destination reads the Secret
// the ReplicationSource reads, whether the repository is authored or the
// default <component>-volsync-secret.
func TestVolSyncRestore_SharesTheBackupSecret(t *testing.T) {
	for name, tc := range map[string]struct {
		trait map[string]any
		want  string
	}{
		"default":  {nil, "db-volsync-secret"},
		"authored": {map[string]any{"repository": "offsite-restic"}, "offsite-restic"},
	} {
		t.Run(name, func(t *testing.T) {
			rs, rd := sourceAndDestination(t, applyVolsync(t, restoreProps(nil, tc.trait)))
			if rs.Spec.Restic.Repository != tc.want || rd.Spec.Restic.Repository != tc.want {
				t.Errorf("source reads %q, destination reads %q, want both %q", rs.Spec.Restic.Repository, rd.Spec.Restic.Repository, tc.want)
			}
		})
	}
}

// TestVolSyncRestore_AbsentLeavesTheBackupAlone: no `restore`, one object, the
// ReplicationSource, as before.
func TestVolSyncRestore_AbsentLeavesTheBackupAlone(t *testing.T) {
	objs := applyVolsync(t, map[string]any{"sourcePVC": "data", "schedule": "@daily"})
	if len(objs) != 1 {
		t.Fatalf("got %d objects, want the ReplicationSource alone", len(objs))
	}
	if _, ok := objs[0].(*volsyncv1alpha1.ReplicationSource); !ok {
		t.Errorf("object is %T, want *ReplicationSource", objs[0])
	}
}

// TestVolSyncRestore_Options: every authored key reaches the destination.
func TestVolSyncRestore_Options(t *testing.T) {
	_, rd := sourceAndDestination(t, applyVolsync(t, restoreProps(map[string]any{
		"name":                    "data-from-offsite",
		"capacity":                "20Gi",
		"accessModes":             []any{"ReadWriteOnce", "ReadOnlyMany"},
		"copyMethod":              "Direct",
		"storageClassName":        "fast",
		"volumeSnapshotClassName": "csi-snapclass",
		"restoreAsOf":             "2026-12-01T03:00:00Z",
		"previous":                2,
		"trigger":                 "restore-2",
	}, nil)))
	if rd.Name != "data-from-offsite" {
		t.Errorf("name = %q, want the authored name", rd.Name)
	}
	r := rd.Spec.Restic
	if r.Capacity.Cmp(resource.MustParse("20Gi")) != 0 {
		t.Errorf("capacity = %v, want 20Gi", r.Capacity)
	}
	if len(r.AccessModes) != 2 || r.AccessModes[1] != corev1.ReadOnlyMany {
		t.Errorf("accessModes = %v", r.AccessModes)
	}
	if r.CopyMethod != volsyncv1alpha1.CopyMethodDirect {
		t.Errorf("copyMethod = %q, want Direct", r.CopyMethod)
	}
	// The storage class names the volume the data is received into, so Direct
	// keeps it; only the snapshot class means nothing without a snapshot.
	if r.StorageClassName == nil || *r.StorageClassName != "fast" {
		t.Errorf("Direct must keep storageClassName fast, got %v", r.StorageClassName)
	}
	if r.VolumeSnapshotClassName != nil {
		t.Errorf("Direct must drop volumeSnapshotClassName, got %v", *r.VolumeSnapshotClassName)
	}
	if r.RestoreAsOf == nil || *r.RestoreAsOf != "2026-12-01T03:00:00Z" {
		t.Errorf("restoreAsOf = %v", r.RestoreAsOf)
	}
	if r.Previous == nil || *r.Previous != 2 {
		t.Errorf("previous = %v, want 2", r.Previous)
	}
	if rd.Spec.Trigger.Manual != "restore-2" {
		t.Errorf("trigger = %q, want restore-2", rd.Spec.Trigger.Manual)
	}
}

// TestVolSyncRestore_Snapshot_KeepsBothClasses: copyMethod Snapshot carries the
// storage class and the snapshot class.
func TestVolSyncRestore_Snapshot_KeepsBothClasses(t *testing.T) {
	_, rd := sourceAndDestination(t, applyVolsync(t, restoreProps(map[string]any{
		"storageClassName": "fast", "volumeSnapshotClassName": "csi-snapclass",
	}, nil)))
	r := rd.Spec.Restic
	if r.StorageClassName == nil || *r.StorageClassName != "fast" {
		t.Errorf("storageClassName = %v, want fast", r.StorageClassName)
	}
	if r.VolumeSnapshotClassName == nil || *r.VolumeSnapshotClassName != "csi-snapclass" {
		t.Errorf("volumeSnapshotClassName = %v, want csi-snapclass", r.VolumeSnapshotClassName)
	}
}

// TestVolSyncRestore_Refusals: what the trait refuses, each naming the
// property, and the existing refusals of the backup side that now guard the
// restore too.
func TestVolSyncRestore_Refusals(t *testing.T) {
	for name, tc := range map[string]struct {
		props map[string]any
		want  string
	}{
		"restore not an object":                       {map[string]any{"sourcePVC": "data", "schedule": "@daily", "restore": "yes"}, "restore: must be an object"},
		"capacity missing":                            {restoreProps(nil, nil), ""}, // replaced below
		"capacity not a quantity":                     {restoreProps(map[string]any{"capacity": "ten"}, nil), "restore.capacity"},
		"capacity not a string":                       {restoreProps(map[string]any{"capacity": 10}, nil), "restore.capacity"},
		"capacity zero":                               {restoreProps(map[string]any{"capacity": "0"}, nil), "restore.capacity must be positive"},
		"copyMethod Clone":                            {restoreProps(map[string]any{"copyMethod": "Clone"}, nil), `unsupported restore.copyMethod "Clone"; supported: Snapshot, Direct`},
		"restoreAsOf not a date":                      {restoreProps(map[string]any{"restoreAsOf": "yesterday"}, nil), "restore.restoreAsOf"},
		"previous negative":                           {restoreProps(map[string]any{"previous": -1}, nil), "restore.previous"},
		"trigger empty":                               {restoreProps(map[string]any{"trigger": ""}, nil), "restore.trigger"},
		"accessModes empty":                           {restoreProps(map[string]any{"accessModes": []any{}}, nil), "restore.accessModes"},
		"accessModes ReadWriteOncePod beside another": {restoreProps(map[string]any{"accessModes": []any{"ReadWriteOncePod", "ReadWriteOnce"}}, nil), "restore.accessModes: ReadWriteOncePod must be the only mode"},
		"accessModes unknown":                         {restoreProps(map[string]any{"accessModes": []any{"ReadWriteSometimes"}}, nil), "restore.accessModes"},
		"name empty":                                  {restoreProps(map[string]any{"name": ""}, nil), "restore.name is empty"},
		"name not a subdomain":                        {restoreProps(map[string]any{"name": "Data_Restore"}, nil), `restore.name "Data_Restore" cannot name the ReplicationDestination`},
		"repository empty":                            {restoreProps(nil, map[string]any{"repository": ""}), "repository is empty"},
		"restore with no schedule":                    {map[string]any{"sourcePVC": "data", "restore": map[string]any{"capacity": "1Gi"}}, "required property 'schedule'"},
		"restore with no sourcePVC":                   {map[string]any{"schedule": "@daily", "restore": map[string]any{"capacity": "1Gi"}}, "required property 'sourcePVC'"},
	} {
		t.Run(name, func(t *testing.T) {
			props := tc.props
			want := tc.want
			if name == "capacity missing" {
				props = map[string]any{"sourcePVC": "data", "schedule": "@daily", "restore": map[string]any{}}
				want = "restore.capacity: required"
			}
			err := (&traits.VolSyncHandler{}).Apply(&oam.Trait{Type: "volsync", Properties: props}, newApp("db", "default"), newBundle())
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("err = %v, want one containing %q", err, want)
			}
		})
	}
}

// TestVolSyncRestore_DefaultNameIsStable: the default name is
// <sourcePVC>-restore, shortened the way the backup's <sourcePVC>-backup is,
// so an author can write it into a claim's dataSourceRef without running the
// build.
func TestVolSyncRestore_DefaultNameIsStable(t *testing.T) {
	_, rd := sourceAndDestination(t, applyVolsync(t, restoreProps(nil, map[string]any{"sourcePVC": "pgdata"})))
	if rd.Name != "pgdata-restore" {
		t.Errorf("name = %q, want pgdata-restore", rd.Name)
	}
	long := strings.Repeat("a", 250)
	_, rd = sourceAndDestination(t, applyVolsync(t, restoreProps(nil, map[string]any{"sourcePVC": long})))
	if len(rd.Name) > 253 || !strings.HasSuffix(rd.Name, "-restore") {
		t.Errorf("long default name = %q (%d chars), want at most 253 and the -restore suffix kept", rd.Name, len(rd.Name))
	}
}

// storageMaxPolicy is a policy with a storage maximum.
type storageMaxPolicy struct {
	oam.Policy
	max string
}

func (p storageMaxPolicy) MaxStorageSize() string { return p.max }

// TestVolSyncRestore_CapacityHeldToStorageMaximum: the capacity sizes a volume
// the operator provisions, so it is held to the policy's storage maximum, and
// the refusal carries that class.
func TestVolSyncRestore_CapacityHeldToStorageMaximum(t *testing.T) {
	bundle := newBundle()
	props := restoreProps(map[string]any{"capacity": "50Gi"}, nil)
	if err := (&traits.VolSyncHandler{}).Apply(&oam.Trait{Type: "volsync", Properties: props}, newApp("db", "default"), bundle); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	enforceable, ok := bundle.Applications[0].Config.(oam.Enforceable)
	if !ok {
		t.Fatalf("config %T has no ApplyPolicy", bundle.Applications[0].Config)
	}
	if err := enforceable.ApplyPolicy(storageMaxPolicy{&oam.NoopPolicy{}, "100Gi"}); err != nil {
		t.Errorf("50Gi under a 100Gi maximum: %v", err)
	}
	err := enforceable.ApplyPolicy(storageMaxPolicy{&oam.NoopPolicy{}, "10Gi"})
	if err == nil || !strings.Contains(err.Error(), "restore.capacity") || !strings.Contains(err.Error(), "exceeds enforced maximum") {
		t.Fatalf("50Gi over a 10Gi maximum: err = %v", err)
	}
	var refusal *oam.PolicyRefusal
	if !errors.As(err, &refusal) || refusal.Class != oam.RefusalStorageMaximum {
		t.Errorf("refusal = %#v, want class %q", refusal, oam.RefusalStorageMaximum)
	}
	if err := enforceable.ApplyPolicy(nil); err != nil {
		t.Errorf("nil policy: %v", err)
	}
}

// --- through the whole transform: class defaults, claim of the data ---

// transformObjects runs the document through the transformer with the real
// volsync and pvc handlers and returns every object its sub-applications build.
func transformObjects(t *testing.T, comp oam.Component, capabilities map[string]oam.CapabilityBinding) []client.Object {
	t.Helper()
	tr := oam.NewTransformer(
		map[string]oam.ComponentHandler{"webservice": &renderComponentHandler{typ: "webservice"}},
		map[string]oam.TraitHandler{"volsync": &traits.VolSyncHandler{}, "pvc": &traits.PVCHandler{}},
	)
	app := &oam.Application{
		Metadata: oam.Metadata{Name: "myapp", Namespace: "default"},
		Spec:     oam.ApplicationSpec{Components: []oam.Component{comp}},
	}
	cluster, err := tr.Transform(app, oam.TransformContext{Capabilities: capabilities})
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	var out []client.Object
	var walk func(n *stack.Node)
	walk = func(n *stack.Node) {
		if n == nil {
			return
		}
		if n.Bundle != nil {
			for _, a := range n.Bundle.Applications {
				objs, err := a.Config.Generate(a)
				if err != nil {
					t.Fatalf("Generate %s: %v", a.Name, err)
				}
				for _, o := range objs {
					out = append(out, *o)
				}
			}
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(cluster.Node)
	return out
}

// TestVolSyncRestore_CapabilityRenderingClasses: the storage class and the
// snapshot class a ClusterProfile supplies reach the destination as they reach
// the source. Direct keeps the storage class (it classes the volume the data is
// received into) and drops the snapshot class.
func TestVolSyncRestore_CapabilityRenderingClasses(t *testing.T) {
	caps := map[string]oam.CapabilityBinding{"volsync": {Rendering: map[string]any{
		"storageClassName": "fast", "volumeSnapshotClassName": "csi-snapclass",
	}}}
	comp := func(copyMethod string) oam.Component {
		return oam.Component{Name: "web", Type: "webservice", Traits: []oam.Trait{{
			Type:       "volsync",
			Properties: restoreProps(map[string]any{"copyMethod": copyMethod}, map[string]any{"copyMethod": copyMethod}),
		}}}
	}
	_, rd := sourceAndDestination(t, transformObjects(t, comp("Snapshot"), caps))
	r := rd.Spec.Restic
	if r.StorageClassName == nil || *r.StorageClassName != "fast" || r.VolumeSnapshotClassName == nil || *r.VolumeSnapshotClassName != "csi-snapclass" {
		t.Errorf("Snapshot: classes = %v %v, want fast and csi-snapclass", r.StorageClassName, r.VolumeSnapshotClassName)
	}
	_, rd = sourceAndDestination(t, transformObjects(t, comp("Direct"), caps))
	r = rd.Spec.Restic
	if r.StorageClassName == nil || *r.StorageClassName != "fast" || r.VolumeSnapshotClassName != nil {
		t.Errorf("Direct: classes = %v %v, want storageClassName fast kept and the snapshot class dropped", r.StorageClassName, r.VolumeSnapshotClassName)
	}
}

// TestVolSyncRestore_ClaimFilledFromTheDestination: the claim of the data is
// filled from the destination whose name the docs state as
// <sourcePVC>-restore. A component carries the volsync trait with a restore
// and a pvc trait whose dataSourceRef names that destination; both objects are
// built, and the claim's reference resolves to the destination's own name,
// group and kind.
func TestVolSyncRestore_ClaimFilledFromTheDestination(t *testing.T) {
	comp := oam.Component{Name: "web", Type: "webservice", Traits: []oam.Trait{
		{Type: "pvc", Properties: map[string]any{
			"name": "data", "size": "10Gi",
			"dataSourceRef": map[string]any{
				"apiGroup": "volsync.backube", "kind": "ReplicationDestination", "name": "data-restore",
			},
		}},
		{Type: "volsync", Properties: restoreProps(nil, nil)},
	}}
	objs := transformObjects(t, comp, nil)

	var claim *corev1.PersistentVolumeClaim
	var rd *volsyncv1alpha1.ReplicationDestination
	var rs *volsyncv1alpha1.ReplicationSource
	for _, o := range objs {
		switch v := o.(type) {
		case *corev1.PersistentVolumeClaim:
			claim = v
		case *volsyncv1alpha1.ReplicationDestination:
			rd = v
		case *volsyncv1alpha1.ReplicationSource:
			rs = v
		}
	}
	if claim == nil || rd == nil || rs == nil {
		t.Fatalf("want a claim, a ReplicationSource and a ReplicationDestination, got %d objects: claim=%v source=%v destination=%v", len(objs), claim != nil, rs != nil, rd != nil)
	}
	ref := claim.Spec.DataSourceRef
	if ref == nil || ref.Name != rd.Name || ref.Kind != "ReplicationDestination" || ref.APIGroup == nil || *ref.APIGroup != "volsync.backube" {
		t.Errorf("claim dataSourceRef = %+v, want the destination %s", ref, rd.Name)
	}
	if rs.Spec.SourcePVC != claim.Name {
		t.Errorf("the source backs up %q, the claim is %q", rs.Spec.SourcePVC, claim.Name)
	}
	if rd.Namespace != claim.Namespace {
		t.Errorf("destination in %q, claim in %q: a populator reads its own namespace", rd.Namespace, claim.Namespace)
	}
}
