package traits_test

import (
	"errors"
	"maps"
	"math"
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
	if r.StorageClassName == nil || *r.StorageClassName != "fast" ||
		r.VolumeSnapshotClassName == nil || *r.VolumeSnapshotClassName != "csi-snapclass" {
		t.Errorf("classes = %v %v, want fast and csi-snapclass", r.StorageClassName, r.VolumeSnapshotClassName)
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

// TestVolSyncRestore_AlwaysASnapshot: VolSync v0.16.0's volume populator fills
// a claim only from a VolumeSnapshot, so a restore has no copy method to
// choose, whatever the backup's is, and the trait's classes reach it by default.
func TestVolSyncRestore_AlwaysASnapshot(t *testing.T) {
	_, rd := sourceAndDestination(t, applyVolsync(t, restoreProps(nil, map[string]any{
		"copyMethod": "Direct", "storageClassName": "fast", "volumeSnapshotClassName": "csi-snapclass",
	})))
	r := rd.Spec.Restic
	if r.CopyMethod != volsyncv1alpha1.CopyMethodSnapshot {
		t.Errorf("copyMethod = %q, want Snapshot beside a Direct backup", r.CopyMethod)
	}
	if r.StorageClassName == nil || *r.StorageClassName != "fast" || r.VolumeSnapshotClassName == nil || *r.VolumeSnapshotClassName != "csi-snapclass" {
		t.Errorf("classes = %v %v, want the trait's fast and csi-snapclass", r.StorageClassName, r.VolumeSnapshotClassName)
	}
}

// TestVolSyncRestore_NullIsAbsent: a restore written as null, typed or not, is
// no restore, and a null key of it takes its default, as one left out does.
func TestVolSyncRestore_NullIsAbsent(t *testing.T) {
	for name, v := range map[string]any{"untyped": nil, "typed": map[string]any(nil)} {
		t.Run("restore "+name, func(t *testing.T) {
			objs := applyVolsync(t, map[string]any{"sourcePVC": "data", "schedule": "@daily", "restore": v})
			if len(objs) != 1 {
				t.Fatalf("got %d objects, want the ReplicationSource alone", len(objs))
			}
		})
	}
	_, rd := sourceAndDestination(t, applyVolsync(t, restoreProps(map[string]any{
		"trigger": nil, "accessModes": []any(nil), "name": nil, "restoreAsOf": nil, "previous": nil,
		"storageClassName": nil, "volumeSnapshotClassName": nil,
	}, nil)))
	if rd.Spec.Trigger.Manual != "restore-once" || rd.Name != "data-restore" ||
		len(rd.Spec.Restic.AccessModes) != 1 || rd.Spec.Restic.RestoreAsOf != nil || rd.Spec.Restic.Previous != nil {
		t.Errorf("null keys did not take their defaults: %+v", rd)
	}
	// A null capacity is no capacity.
	err := (&traits.VolSyncHandler{}).Apply(&oam.Trait{Type: "volsync", Properties: restoreProps(map[string]any{"capacity": nil}, nil)}, newApp("db", "default"), newBundle())
	if err == nil || !strings.Contains(err.Error(), "restore.capacity: required") {
		t.Errorf("null capacity: err = %v", err)
	}
}

// TestVolSyncRestore_EmptyTriggerStillRunsOnce: a config built directly with no
// trigger would restore continuously (an object with no trigger does), so
// Generate writes the default.
func TestVolSyncRestore_EmptyTriggerStillRunsOnce(t *testing.T) {
	cfg := &traits.VolsyncConfig{
		SourcePVC: "data", Schedule: "@daily", Repository: "db-volsync-secret",
		Restore: &traits.VolsyncRestore{Capacity: resource.MustParse("1Gi")},
	}
	objs, err := cfg.Generate(newApp("db", "default"))
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	_, rd := sourceAndDestination(t, []client.Object{*objs[0], *objs[1]})
	if rd.Spec.Trigger == nil || rd.Spec.Trigger.Manual != "restore-once" {
		t.Errorf("trigger = %+v, want manual restore-once", rd.Spec.Trigger)
	}
}

// TestVolSyncRestore_DirectConfigIsHeldToTheParsersRules: a config built
// directly is not parsed, so Generate holds it to what parseRestore guarantees:
// an offset that would wrap to another backup in the int32 field is refused,
// and no access modes default to ReadWriteOnce, as VolSync refuses a staging
// claim with none.
func TestVolSyncRestore_DirectConfigIsHeldToTheParsersRules(t *testing.T) {
	cfg := func(restore *traits.VolsyncRestore) *traits.VolsyncConfig {
		restore.Capacity = resource.MustParse("1Gi")
		return &traits.VolsyncConfig{SourcePVC: "data", Schedule: "@daily", Repository: "db-volsync-secret", Restore: restore}
	}
	for name, previous := range map[string]int{"wraps to zero": 1 << 32, "negative": -1, "past int32": math.MaxInt32 + 1} {
		t.Run("previous "+name, func(t *testing.T) {
			_, err := cfg(&traits.VolsyncRestore{Previous: &previous}).Generate(newApp("db", "default"))
			if err == nil || !strings.Contains(err.Error(), "restore.previous") {
				t.Fatalf("Previous %d: err = %v, want restore.previous refused", previous, err)
			}
		})
	}
	previous := math.MaxInt32
	objs, err := cfg(&traits.VolsyncRestore{Previous: &previous}).Generate(newApp("db", "default"))
	if err != nil {
		t.Fatalf("Previous %d, the most it can be: %v", previous, err)
	}
	if _, rd := sourceAndDestination(t, []client.Object{*objs[0], *objs[1]}); rd.Spec.Restic.Previous == nil || *rd.Spec.Restic.Previous != math.MaxInt32 {
		t.Errorf("previous = %v, want %d", rd.Spec.Restic.Previous, math.MaxInt32)
	}

	objs, err = cfg(&traits.VolsyncRestore{}).Generate(newApp("db", "default"))
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	_, rd := sourceAndDestination(t, []client.Object{*objs[0], *objs[1]})
	if modes := rd.Spec.Restic.AccessModes; len(modes) != 1 || modes[0] != corev1.ReadWriteOnce {
		t.Errorf("accessModes = %v, want [ReadWriteOnce] for a config with none", modes)
	}
}

// TestVolSyncRestore_DirectConfigValuesAreRefused: Generate is exported, so a
// config built directly reaches it with values parseRestore would have refused:
// a capacity that is no size, access modes the API server refuses, a date that
// is not RFC 3339, and a name that cannot name the object. Each is refused,
// naming the property.
func TestVolSyncRestore_DirectConfigValuesAreRefused(t *testing.T) {
	for name, tc := range map[string]struct {
		restore traits.VolsyncRestore
		want    string
	}{
		"capacity zero":              {traits.VolsyncRestore{Capacity: resource.MustParse("0")}, "restore.capacity"},
		"capacity negative":          {traits.VolsyncRestore{Capacity: resource.MustParse("-1Gi")}, "restore.capacity"},
		"access mode unknown":        {traits.VolsyncRestore{AccessModes: []corev1.PersistentVolumeAccessMode{"ReadWriteSometimes"}}, "restore.accessModes"},
		"ReadWriteOncePod and other": {traits.VolsyncRestore{AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOncePod, corev1.ReadWriteOnce}}, "ReadWriteOncePod must be the only mode"},
		"restoreAsOf not a date":     {traits.VolsyncRestore{RestoreAsOf: "yesterday"}, "restore.restoreAsOf"},
		"name not a subdomain":       {traits.VolsyncRestore{Name: "Data_Restore"}, `restore.name "Data_Restore"`},
		"name too long":              {traits.VolsyncRestore{Name: strings.Repeat("b", 226)}, "226 characters, over the 225"},
	} {
		t.Run(name, func(t *testing.T) {
			restore := tc.restore
			if restore.Capacity.IsZero() && name != "capacity zero" {
				restore.Capacity = resource.MustParse("1Gi")
			}
			cfg := &traits.VolsyncConfig{SourcePVC: "data", Schedule: "@daily", Repository: "db-volsync-secret", Restore: &restore}
			_, err := cfg.Generate(newApp("db", "default"))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want one containing %q", err, tc.want)
			}
		})
	}
}

// TestVolSyncRestore_DirectConfigComputedNameIsChecked: the name a config built
// directly gets from sourcePVC (<sourcePVC>-restore) is held to the same syntax
// as an authored one, so a sourcePVC that cannot be part of a name is refused
// and not written into an object the API server would refuse.
func TestVolSyncRestore_DirectConfigComputedNameIsChecked(t *testing.T) {
	cfg := &traits.VolsyncConfig{
		SourcePVC: "Data_Invalid", Schedule: "@daily", Repository: "db-volsync-secret",
		Restore: &traits.VolsyncRestore{Capacity: resource.MustParse("1Gi")},
	}
	_, err := cfg.Generate(newApp("db", "default"))
	if err == nil || !strings.Contains(err.Error(), `restore.name "Data_Invalid-restore"`) {
		t.Fatalf("err = %v, want the computed name refused", err)
	}
}

// TestVolSyncRestore_DirectConfigName: the destination of a config built
// directly is named as Apply would name it, not after the application: the
// restore's own Name, else <sourcePVC>-restore, so a claim's dataSourceRef finds it.
func TestVolSyncRestore_DirectConfigName(t *testing.T) {
	for name, tc := range map[string]struct{ name, want string }{
		"named":   {"my-restore", "my-restore"},
		"default": {"", "data-restore"},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := &traits.VolsyncConfig{
				SourcePVC: "data", Schedule: "@daily", Repository: "db-volsync-secret",
				Restore: &traits.VolsyncRestore{Name: tc.name, Capacity: resource.MustParse("1Gi")},
			}
			objs, err := cfg.Generate(newApp("db", "default"))
			if err != nil {
				t.Fatalf("Generate: %v", err)
			}
			if _, rd := sourceAndDestination(t, []client.Object{*objs[0], *objs[1]}); rd.Name != tc.want {
				t.Errorf("destination name = %q, want %q", rd.Name, tc.want)
			}
		})
	}
}

// TestVolSyncRestore_DerivedClaimsAreNotTheSource: VolSync adopts a claim of the
// name it derives for the destination's staging or cache claim, so a name that
// derives the claim sourcePVC names would let a restore write into the volume
// being backed up. It is refused when authored, and for a config built directly.
func TestVolSyncRestore_DerivedClaimsAreNotTheSource(t *testing.T) {
	for _, tc := range []struct{ source, name string }{
		{"volsync-x-dest", "x"},
		{"volsync-dst-x-cache", "x"},
	} {
		t.Run(tc.source, func(t *testing.T) {
			want := "the claim sourcePVC names"
			err := (&traits.VolSyncHandler{}).Apply(&oam.Trait{Type: "volsync", Properties: restoreProps(map[string]any{"name": tc.name}, map[string]any{"sourcePVC": tc.source})}, newApp("db", "default"), newBundle())
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("Apply: err = %v, want one containing %q", err, want)
			}
			cfg := &traits.VolsyncConfig{
				SourcePVC: tc.source, Schedule: "@daily", Repository: "db-volsync-secret",
				Restore: &traits.VolsyncRestore{Name: tc.name, Capacity: resource.MustParse("1Gi")},
			}
			if _, err := cfg.Generate(newApp("db", "default")); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("Generate: err = %v, want one containing %q", err, want)
			}
		})
	}
}

// TestVolSyncRestore_StagingClaimNamesAreClaimed: VolSync provisions the claims
// volsync-<name>-dest and volsync-dst-<name>-cache for the destination and
// adopts one of that name that has no controller owner, so a claim of the
// document with either name is refused with both producers named.
func TestVolSyncRestore_StagingClaimNamesAreClaimed(t *testing.T) {
	// A pvc trait's claim is named after its component, so the component
	// is "volsync" here.
	for _, name := range []string{"data-restore-dest", "dst-data-restore-cache"} {
		claim := "volsync-" + name
		t.Run(claim, func(t *testing.T) {
			tr := oam.NewTransformer(
				map[string]oam.ComponentHandler{"webservice": &renderComponentHandler{typ: "webservice"}},
				map[string]oam.TraitHandler{"volsync": &traits.VolSyncHandler{}, "pvc": &traits.PVCHandler{}},
			)
			app := &oam.Application{
				Metadata: oam.Metadata{Name: "myapp", Namespace: "default"},
				Spec: oam.ApplicationSpec{Components: []oam.Component{{Name: "volsync", Type: "webservice", Traits: []oam.Trait{
					{Type: "pvc", Properties: map[string]any{"name": name, "size": "1Gi"}},
					{Type: "volsync", Properties: restoreProps(nil, nil)},
				}}}},
			}
			_, err := tr.Transform(app, oam.TransformContext{})
			if err == nil || !strings.Contains(err.Error(), claim) {
				t.Fatalf("a claim named %q beside the restore: err = %v, want it refused naming the claim", claim, err)
			}
		})
	}
}

// TestVolSyncRestore_NameLength: VolSync derives its staging claim, cache claim
// and snapshot names from the destination's, up to 28 characters over it, so a
// name over 225 characters is refused when authored or given by the hook, and
// the default is shortened to fit.
func TestVolSyncRestore_NameLength(t *testing.T) {
	_, rd := sourceAndDestination(t, applyVolsync(t, restoreProps(nil, map[string]any{"sourcePVC": strings.Repeat("a", 240)})))
	if len(rd.Name) > 225 || !strings.HasSuffix(rd.Name, "-restore") {
		t.Errorf("long default name is %d characters (%q), want at most 225 and the -restore suffix kept", len(rd.Name), rd.Name)
	}
	apply := func(name string) error {
		return (&traits.VolSyncHandler{}).Apply(&oam.Trait{Type: "volsync", Properties: restoreProps(map[string]any{"name": name}, nil)}, newApp("db", "default"), newBundle())
	}
	if err := apply(strings.Repeat("b", 225)); err != nil {
		t.Errorf("a 225-character name: %v", err)
	}
	if err := apply(strings.Repeat("b", 226)); err == nil || !strings.Contains(err.Error(), "226 characters, over the 225") {
		t.Errorf("a 226-character name: err = %v, want the length refused", err)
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
		"capacity above 64 bits":                      {restoreProps(map[string]any{"capacity": "16Ei"}, nil), "outside the signed 64-bit range"},
		"copyMethod Direct":                           {restoreProps(map[string]any{"copyMethod": "Direct"}, nil), "restore.copyMethod: not a property of restore, which is always a Snapshot"},
		"copyMethod null":                             {restoreProps(map[string]any{"copyMethod": nil}, nil), "restore.copyMethod: not a property of restore"},
		"copyMethod typed nil":                        {restoreProps(map[string]any{"copyMethod": (*string)(nil)}, nil), "restore.copyMethod: not a property of restore"},
		"staging claim is the source":                 {restoreProps(map[string]any{"name": "x"}, map[string]any{"sourcePVC": "volsync-x-dest"}), "the claim sourcePVC names"},
		"cache claim is the source":                   {restoreProps(map[string]any{"name": "x"}, map[string]any{"sourcePVC": "volsync-dst-x-cache"}), "the claim sourcePVC names"},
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
}

// storageMaxPolicy is a policy with a storage maximum.
type storageMaxPolicy struct {
	oam.EnvironmentPolicy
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
// the source, beside a Direct backup too: the restore is always a Snapshot.
func TestVolSyncRestore_CapabilityRenderingClasses(t *testing.T) {
	caps := map[string]oam.CapabilityBinding{"volsync": {Rendering: map[string]any{
		"storageClassName": "fast", "volumeSnapshotClassName": "csi-snapclass",
	}}}
	for _, backup := range []string{"Snapshot", "Direct"} {
		t.Run(backup, func(t *testing.T) {
			comp := oam.Component{Name: "web", Type: "webservice", Traits: []oam.Trait{{
				Type: "volsync", Properties: restoreProps(nil, map[string]any{"copyMethod": backup}),
			}}}
			_, rd := sourceAndDestination(t, transformObjects(t, comp, caps))
			r := rd.Spec.Restic
			if r.StorageClassName == nil || *r.StorageClassName != "fast" || r.VolumeSnapshotClassName == nil || *r.VolumeSnapshotClassName != "csi-snapclass" {
				t.Errorf("classes = %v %v, want fast and csi-snapclass", r.StorageClassName, r.VolumeSnapshotClassName)
			}
		})
	}
}

// TestVolSyncRestore_ClaimFilledFromTheDestination: the claim of the data is
// filled from the destination whose name the docs state as
// <sourcePVC>-restore. A component carries the volsync trait with a restore
// and a pvc trait whose dataSourceRef names that destination; both objects are
// built, and the claim's reference resolves to the destination's own name,
// group and kind.
func TestVolSyncRestore_ClaimFilledFromTheDestination(t *testing.T) {
	source := restoreProps(nil, nil)
	source["sourcePVC"] = "web-data"
	comp := oam.Component{Name: "web", Type: "webservice", Traits: []oam.Trait{
		{Type: "pvc", Properties: map[string]any{
			"name": "data", "size": "10Gi",
			"dataSourceRef": map[string]any{
				"apiGroup": "volsync.backube", "kind": "ReplicationDestination", "name": "web-data-restore",
			},
		}},
		{Type: "volsync", Properties: source},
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
