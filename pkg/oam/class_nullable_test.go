package oam

import "testing"

// nullableClassRule is a trait rule whose class properties take a null.
type nullableClassRule struct{ seen *map[string]any }

func (nullableClassRule) TraitType() string { return "snapshot" }
func (nullableClassRule) PropertySchema() map[string]PropertySchema {
	return map[string]PropertySchema{
		"ingress":          {Type: PropertyTypeClass, Of: []string{ingressClassKind}, Nullable: true},
		"snapshot":         {Type: PropertyTypeString, Of: []string{"snapshot.storage.k8s.io/v1/VolumeSnapshotClass"}},
		"storageClassName": {Type: PropertyTypeString, Nullable: true},
	}
}

func (r nullableClassRule) LowerTrait(trait *Trait, _ LoweringContext) (LoweringResult, error) {
	*r.seen = trait.Properties
	return LoweringResult{Components: []Component{{Name: "extra", Type: "claim", Properties: map[string]any{"who": "extra"}}}}, nil
}

// A null written at a Nullable property stays: neither the default class nor the
// storage class a snapshot class copies replaces it (go-kure/launcher#2069).
func TestClass_AWrittenNullIsNotFilled(t *testing.T) {
	var seen map[string]any
	tr := NewTransformer(map[string]ComponentHandler{"claim": claimFillerHandler{map[string]claimSeen{}}}, map[string]TraitHandler{})
	tr.RegisterTraitLowering(nullableClassRule{seen: &seen})
	w := makeComponent("w", "claim")
	w.Properties = map[string]any{"who": "w"}
	w.Traits = []Trait{{Type: "snapshot", Properties: map[string]any{"ingress": nil, "storageClassName": nil}}}
	app := makeApp("myapp", w)
	app.APIVersion, app.Kind = SupportedAPIVersion, terminalDocumentKind
	classes := []ClusterClass{
		{Name: "edge", Type: ingressClassKind, Default: true},
		{Name: "fast", Type: storageClassKind},
		{Name: "snap", Type: "snapshot.storage.k8s.io/v1/VolumeSnapshotClass", Default: true, CopyStorageClass: "fast"},
	}
	if _, _, err := tr.TransformWithPolicy(app, TransformContext{Classes: classes}); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"ingress", "storageClassName"} {
		if v, present := seen[key]; !present || v != nil {
			t.Errorf("%s = %v (present %v), want the written null", key, v, present)
		}
	}
	if seen["snapshot"] != "snap" {
		t.Errorf("snapshot = %v, want the default class", seen["snapshot"])
	}
}
