package kurel

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/go-kure/launcher/pkg/oam/shipped"
)

// These tests pin the definitions and models that launcher ships in the binary
// (go-kure/launcher#1735): known with nothing in the application's directory, and
// refused when an application names a shipped type.

// shippedCRDs is where the shipped CRD files live, read here to build an application
// definition over the same kind.
const shippedCRDs = "../../oam/shipped/content/definitions/crds"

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
			dir := modelPackage(t, modelApp(tt.typ, tt.props), nil)
			out, err := buildModelPackage(t, dir)
			requireBuilt(t, out, err, tt.kind, "apiVersion: "+tt.apiVersion)
		})
	}
}

// TestShippedVolumeSnapshotClassWritesItsFieldsAtTheTopLevel: the kind has no spec, so the
// built object holds the authored fields beside kind and metadata, and no spec
// (go-kure/launcher#1821).
func TestShippedVolumeSnapshotClassWritesItsFieldsAtTheTopLevel(t *testing.T) {
	dir := modelPackage(t, modelApp("volume-snapshot-class", "{driver: csi.example, deletionPolicy: Retain, parameters: {tier: fast}}"), nil)
	out, err := buildModelPackage(t, dir)
	requireBuilt(t, out, err, "kind: VolumeSnapshotClass", "deletionPolicy: Retain", "driver: csi.example", "tier: fast")
	if strings.Contains(out, "spec:") {
		t.Errorf("a VolumeSnapshotClass has no spec, and the output holds one:\n%s", out)
	}
}

// TestShippedMariadbTypeNamedByAModel: a model part names a shipped mariadb definition by its
// identity, as it names a built-in kind such as backup.k8s.mariadb.com@v1alpha1.
func TestShippedMariadbTypeNamedByAModel(t *testing.T) {
	model := `apiVersion: launcher.gokure.dev/v1alpha1
kind: Model
metadata:
  name: db.acme.example
  version: v1
spec:
  celEnv: "1"
  outputs: {}
  parts:
    - id: db
      type: database.k8s.mariadb.com@v1alpha1
      properties:
        mariaDbRef: {name: mdb}
`
	dir := modelPackage(t, modelApp("db.acme.example@v1", "{}"), map[string]string{"models/db.yaml": model})
	out, err := buildModelPackage(t, dir)
	requireBuilt(t, out, err, "kind: Database", "apiVersion: k8s.mariadb.com/v1alpha1")
}

// TestShippedTypeNamedByAModel builds a model whose part names a shipped kind by its
// identity, with no definitions directory: shipped definitions load before models.
func TestShippedTypeNamedByAModel(t *testing.T) {
	model := `apiVersion: launcher.gokure.dev/v1alpha1
kind: Model
metadata:
  name: alerts.acme.example
  version: v1
spec:
  celEnv: "1"
  outputs: {}
  parts:
    - id: rule
      type: vmrule.operator.victoriametrics.com@v1beta1
      properties:
        groups:
          - name: g
            rules:
              - {alert: A, expr: "up == 0"}
`
	dir := modelPackage(t, modelApp("alerts.acme.example@v1", "{}"), map[string]string{"models/alerts.yaml": model})
	out, err := buildModelPackage(t, dir)
	requireBuilt(t, out, err, "kind: VMRule")
}

// exampleDefinition returns the example's definition document renamed to typeName.
func exampleDefinition(t *testing.T, typeName string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(componentDefinitionExample, "definitions", "batchjob.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Replace(string(data), "name: batch-job", "name: "+typeName, 1)
}

func exampleCRD(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(componentDefinitionExample, "definitions", "crds", "batchjob.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// TestApplicationDefinitionNamingAShippedTypeIsRefused: the refusal names the
// application's file and the shipped one.
func TestApplicationDefinitionNamingAShippedTypeIsRefused(t *testing.T) {
	dir := modelPackage(t, modelApp("vm-rule", "{}"), map[string]string{
		"definitions/vm-rule.yaml":       exampleDefinition(t, "vm-rule"),
		"definitions/crds/batchjob.yaml": exampleCRD(t),
	})
	_, err := buildModelPackage(t, dir)
	requireRefused(t, err, filepath.Join("definitions", "vm-rule.yaml"), `"vm-rule"`, "shipped", "vmrule.yaml")
}

// TestApplicationDefinitionNamingAShippedMariadbTypeIsRefused: the same refusal for one of the shipped
// mariadb definitions, naming the shipped file.
func TestApplicationDefinitionNamingAShippedMariadbTypeIsRefused(t *testing.T) {
	dir := modelPackage(t, modelApp("mariadb-database", "{}"), map[string]string{
		"definitions/mariadb-database.yaml": exampleDefinition(t, "mariadb-database"),
		"definitions/crds/batchjob.yaml":    exampleCRD(t),
	})
	_, err := buildModelPackage(t, dir)
	requireRefused(t, err, filepath.Join("definitions", "mariadb-database.yaml"), `"mariadb-database"`, "shipped", "mariadbdatabase.yaml")
}

// TestApplicationDefinitionOfAShippedIdentityIsRefused: another type name over the same
// kind and version is the same identity.
func TestApplicationDefinitionOfAShippedIdentityIsRefused(t *testing.T) {
	crd, err := os.ReadFile(filepath.Join(shippedCRDs, "vmrules.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(crd)
	def := `apiVersion: launcher.gokure.dev/v1alpha1
kind: ComponentDefinition
metadata:
  name: my-rule
spec:
  emits:
    apiVersion: operator.victoriametrics.com/v1beta1
    kind: VMRule
  schema:
    crd: crds/vmrules.yaml
    sha256: ` + hex.EncodeToString(sum[:]) + "\n"
	dir := modelPackage(t, modelApp("my-rule", "{}"), map[string]string{
		"definitions/my-rule.yaml":      def,
		"definitions/crds/vmrules.yaml": string(crd),
	})
	_, err = buildModelPackage(t, dir)
	requireRefused(t, err, filepath.Join("definitions", "my-rule.yaml"), "vmrule.operator.victoriametrics.com@v1beta1", "shipped", "vmrule.yaml")
}

// TestApplicationModelOfAShippedShortNameIsRefused: a model that answers to a shipped
// definition's type name would be built in that type's place. The refusal says the type is
// shipped and names both files, not only the registry's plain-name refusal.
func TestApplicationModelOfAShippedShortNameIsRefused(t *testing.T) {
	model := `apiVersion: launcher.gokure.dev/v1alpha1
kind: Model
metadata:
  name: vm-rule.acme.example
  version: v1
spec:
  celEnv: "1"
  outputs: {}
  parts:
    - id: cm
      type: configmap@v1
      properties:
        data: {k: v}
`
	dir := modelPackage(t, modelApp("vm-rule.acme.example@v1", "{}"), map[string]string{"models/rule.yaml": model})
	_, err := buildModelPackage(t, dir)
	requireRefused(t, err, filepath.Join("models", "rule.yaml"), `"vm-rule"`, "shipped", "vmrule.yaml")
}

// TestEmbeddedWorkloadModel: the whole embedded set registers on the built-in registry, the
// workload model (go-kure/launcher#1737) answers to its short name and to its identity, and
// both are a shipped type that an application's model cannot replace.
func TestEmbeddedWorkloadModel(t *testing.T) {
	tr := newBuiltinTransformer()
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

// TestApplicationModelNamingAShippedModelIsRefused: the shipped set is built over an in-memory
// model, so the test does not depend on what ships. The application's model file is a model of
// the same identity, and the refusal names both files.
func TestApplicationModelNamingAShippedModelIsRefused(t *testing.T) {
	transformer := newBuiltinTransformer()
	ships, err := shipped.LoadFS(transformer, fstest.MapFS{}, fstest.MapFS{"settings.yaml": {Data: []byte(testBaseModel)}}, fstest.MapFS{})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	writeTempFile(t, dir, "mine.yaml", testBaseModel)
	err = loadModels(transformer, dir, []string{filepath.Join(dir, "mine.yaml")}, ships)
	requireRefused(t, err, "mine.yaml", "settings.acme.example@v1.0.0", "shipped", "model settings.yaml")
}
