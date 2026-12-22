package shipped_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/shipped"
)

// The two snapshot kinds of external-snapshotter v8.7.1 ship as definitions (go-kure/launcher#1821).
// A VolumeSnapshot has a closed spec. A VolumeSnapshotClass has no spec, so its properties are the
// fields of the object itself, and it is cluster-scoped.

// buildShipped runs one component of a shipped type through the transform and generates what comes
// out, under policy.
func buildShipped(t *testing.T, typ string, props map[string]any, policy oam.EnvironmentPolicy) error {
	t.Helper()
	tr := scopeTransformer(t)
	if _, err := shipped.Load(tr); err != nil {
		t.Fatalf("shipped.Load: %v", err)
	}
	app := &oam.Application{
		APIVersion: oam.SupportedAPIVersion,
		Kind:       "Application",
		Metadata:   oam.Metadata{Name: "pkg", Namespace: "default"},
		Spec:       oam.ApplicationSpec{Components: []oam.Component{{Name: "snap", Type: typ, Properties: props}}},
	}
	cluster, err := tr.Transform(app, oam.TransformContext{Policy: policy})
	if err != nil {
		return err
	}
	_, err = oam.GenerateApplications(cluster)
	return err
}

func validSnapshot() map[string]any {
	return map[string]any{
		"source":                  map[string]any{"persistentVolumeClaimName": "data"},
		"volumeSnapshotClassName": "fast",
	}
}

func validSnapshotClass() map[string]any {
	return map[string]any{
		"driver":         "csi.example.gokure.dev",
		"deletionPolicy": "Retain",
		"parameters":     map[string]any{"tier": "fast"},
	}
}

func TestShippedSnapshotDefinitionsBuildOneValidDocument(t *testing.T) {
	for _, c := range []struct {
		typ   string
		props map[string]any
	}{
		{"volume-snapshot", validSnapshot()},
		{"volume-snapshot-class", validSnapshotClass()},
	} {
		t.Run(c.typ, func(t *testing.T) {
			if err := buildShipped(t, c.typ, c.props, &oam.NoopPolicy{}); err != nil {
				t.Errorf("a valid %s: %v", c.typ, err)
			}
		})
	}
}

// Each kind refuses a document the CRD refuses, naming the field.
func TestShippedSnapshotDefinitionsRefuseADocumentTheCRDRefuses(t *testing.T) {
	for _, c := range []struct {
		name, typ string
		props     map[string]any
		want      string
	}{
		{"snapshot with an unknown field", "volume-snapshot",
			map[string]any{"source": map[string]any{"persistentVolumeClaimName": "data"}, "bogus": "x"}, "bogus"},
		{"snapshot with an unknown source key", "volume-snapshot",
			map[string]any{"source": map[string]any{"bogus": "x"}}, "bogus"},
		{"snapshot with no source", "volume-snapshot",
			map[string]any{"volumeSnapshotClassName": "fast"}, "source"},
		{"class with an unknown field", "volume-snapshot-class",
			map[string]any{"driver": "d", "deletionPolicy": "Delete", "bogus": "x"}, "bogus"},
		{"class with a deletionPolicy outside its enum", "volume-snapshot-class",
			map[string]any{"driver": "d", "deletionPolicy": "Keep"}, "deletionPolicy"},
		{"class with no driver", "volume-snapshot-class",
			map[string]any{"deletionPolicy": "Delete"}, "driver"},
		{"class with a parameter that is no string", "volume-snapshot-class",
			map[string]any{"driver": "d", "deletionPolicy": "Delete", "parameters": map[string]any{"n": 1}}, "parameters"},
		{"class with a spec", "volume-snapshot-class",
			map[string]any{"driver": "d", "deletionPolicy": "Delete", "spec": map[string]any{}}, "spec"},
		{"class naming its apiVersion", "volume-snapshot-class",
			map[string]any{"driver": "d", "deletionPolicy": "Delete", "apiVersion": "v1"}, "not authorable"},
	} {
		t.Run(c.name, func(t *testing.T) {
			err := buildShipped(t, c.typ, c.props, &oam.NoopPolicy{})
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v, want a refusal naming %q", err, c.want)
			}
		})
	}
}

// A VolumeSnapshotClass is cluster-scoped, so a policy that allows no cluster-scoped object refuses
// it, and the namespaced VolumeSnapshot passes. Where cluster-scoped objects are allowed, both build.
func TestShippedSnapshotKindsFollowTheirScope(t *testing.T) {
	if err := buildShipped(t, "volume-snapshot", validSnapshot(), &noClusterPolicy{}); err != nil {
		t.Errorf("a VolumeSnapshot, namespaced, under a policy with no cluster-scoped objects: %v", err)
	}
	err := buildShipped(t, "volume-snapshot-class", validSnapshotClass(), &noClusterPolicy{})
	if err == nil {
		t.Fatal("a VolumeSnapshotClass, cluster-scoped, was accepted under a policy with no cluster-scoped objects")
	}
	var v *oam.ViolationError
	if !errors.As(err, &v) || v.Class != oam.RefusalObjectKind {
		t.Errorf("err = %v, want an object-kind refusal", err)
	}
	if err := buildShipped(t, "volume-snapshot-class", validSnapshotClass(), &oam.NoopPolicy{}); err != nil {
		t.Errorf("a VolumeSnapshotClass where cluster-scoped objects are allowed: %v", err)
	}
}
