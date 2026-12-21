package kurel

import (
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam/shipped"
)

// These tests pin the definitions and models that launcher ships in the binary
// (go-kure/launcher#1735): known with nothing in the application directory.

// TestShippedDefinitionsKnownWithEmptyAppDir builds an application whose directory holds
// app.yaml only, one component of each shipped type.
func TestShippedDefinitionsKnownWithEmptyAppDir(t *testing.T) {
	tests := []struct {
		typ, props, kind, apiVersion string
	}{
		{"vm-rule", "{groups: [{name: g, rules: [{alert: A, expr: up == 0}]}]}", "kind: VMRule", "operator.victoriametrics.com/v1beta1"},
		{"vm-service-scrape", "{selector: {matchLabels: {app: shop}}, endpoints: [{port: metrics}]}", "kind: VMServiceScrape", "operator.victoriametrics.com/v1beta1"},
		{"vm-pod-scrape", "{selector: {matchLabels: {app: shop}}, podMetricsEndpoints: [{port: metrics}]}", "kind: VMPodScrape", "operator.victoriametrics.com/v1beta1"},
		{"volume-snapshot", "{source: {persistentVolumeClaimName: data}}", "kind: VolumeSnapshot", "snapshot.storage.k8s.io/v1"},
		{"volume-snapshot-class", "{driver: csi.example, deletionPolicy: Retain}", "kind: VolumeSnapshotClass", "snapshot.storage.k8s.io/v1"},
		{"nfd-node-feature-rule", "{rules: [{name: avx2, labels: {example.com/avx2: \"true\"}}]}", "kind: NodeFeatureRule", "nfd.k8s-sigs.io/v1alpha1"},
		{"mariadb-database", "{mariaDbRef: {name: mdb}}", "kind: Database", "k8s.mariadb.com/v1alpha1"},
		{"mariadb-user", "{mariaDbRef: {name: mdb}}", "kind: User", "k8s.mariadb.com/v1alpha1"},
		{"mariadb-grant", "{mariaDbRef: {name: mdb}, privileges: [SELECT], username: app}", "kind: Grant", "k8s.mariadb.com/v1alpha1"},
		{"mariadb-connection", "{username: app}", "kind: Connection", "k8s.mariadb.com/v1alpha1"},
		{"mariadb-pointintimerecovery", "{physicalBackupRef: {name: pb}, storage: {s3: {bucket: b, endpoint: s3.example}}}", "kind: PointInTimeRecovery", "k8s.mariadb.com/v1alpha1"},
		{"mariadb-externalmariadb", "{host: db.example, username: app}", "kind: ExternalMariaDB", "k8s.mariadb.com/v1alpha1"},
	}
	for _, tt := range tests {
		t.Run(tt.typ, func(t *testing.T) {
			out, err := buildModelApp(t, modelApp(tt.typ, tt.props))
			requireBuilt(t, out, err, tt.kind, "apiVersion: "+tt.apiVersion)
		})
	}
}

// TestShippedVolumeSnapshotClassWritesItsFieldsAtTheTopLevel: the kind has no spec, so the
// built object holds the authored fields beside kind and metadata, and no spec
// (go-kure/launcher#1821).
func TestShippedVolumeSnapshotClassWritesItsFieldsAtTheTopLevel(t *testing.T) {
	out, err := buildModelApp(t, modelApp("volume-snapshot-class", "{driver: csi.example, deletionPolicy: Retain, parameters: {tier: fast}}"))
	requireBuilt(t, out, err, "kind: VolumeSnapshotClass", "deletionPolicy: Retain", "driver: csi.example", "tier: fast")
	if strings.Contains(out, "spec:") {
		t.Errorf("a VolumeSnapshotClass has no spec, and the output holds one:\n%s", out)
	}
}

// TestEmbeddedWorkloadModel: the whole embedded set registers on the built-in registry, the
// workload model (go-kure/launcher#1737) answers to its short name and to its identity, and
// both are a shipped type that an application's model cannot replace.
func TestEmbeddedWorkloadModel(t *testing.T) {
	tr := NewBuiltinTransformer()
	set, err := shipped.Load(tr)
	if err != nil {
		t.Fatal(err)
	}
	for _, ref := range []string{"workload@v1", "workload.launcher.gokure.dev@v1"} {
		id, err := tr.ResolveComponentType(ref)
		if err != nil {
			t.Errorf("%s: %v", ref, err)
			continue
		}
		requireRefused(t, set.Clash("", id), `"workload.launcher.gokure.dev@v1.0.0"`, "model workload.yaml")
	}
}
