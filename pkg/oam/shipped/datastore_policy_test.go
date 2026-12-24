package shipped

import (
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// limitPolicy is a policy that sets the three limits a data store is held to. The model cannot
// declare `boundedBy` on an input, so the refusal is the part's, at build.
type limitPolicy struct {
	oam.NoopPolicy
	replicas   *int32
	storage    string
	registries []string
}

func (p *limitPolicy) MaxReplicas() *int32         { return p.replicas }
func (p *limitPolicy) MaxStorageSize() string      { return p.storage }
func (p *limitPolicy) AllowedRegistries() []string { return p.registries }

func int32Ptr(v int32) *int32 { return &v }

// buildDatastore builds one datastore@v1 component under policy, on the shipped set.
func buildDatastore(t *testing.T, policy oam.EnvironmentPolicy, props map[string]any) error {
	t.Helper()
	tr := builtinTransformer(t)
	if _, err := Load(tr); err != nil {
		t.Fatal(err)
	}
	app := &oam.Application{
		APIVersion: oam.SupportedAPIVersion, Kind: "Application",
		Metadata: oam.Metadata{Name: "shop", Namespace: "demo"},
		Spec: oam.ApplicationSpec{Components: []oam.Component{
			{Name: "orders", Type: "datastore@v1", Properties: props},
		}},
	}
	_, _, err := tr.TransformWithPolicy(app, oam.TransformContext{Namespace: "demo", Policy: policy})
	return err
}

func datastoreProps(image, size string, replicas int) map[string]any {
	return map[string]any{
		"image":    image,
		"replicas": replicas,
		"ports":    []any{map[string]any{"name": "db", "port": 3306}},
		"storage":  map[string]any{"enabled": true, "size": size},
	}
}

// A volume written without its switch is refused by the build itself, for a caller that
// runs no document check: it is never left out in silence.
func TestDatastoreRefusesStorageNobodySwitched(t *testing.T) {
	props := datastoreProps("reg.example/db:1", "10Gi", 1)
	props["storage"] = map[string]any{"size": "10Gi"}
	wantError(t, buildDatastore(t, &oam.NoopPolicy{}, props), "properties.storage", "enabled: true", "enabled: false")
}

// TestDatastorePolicyRefusals: a replica count, a storage size and an image over the environment
// policy are refused at build by the StatefulSet part, naming the value, and the same document
// within the limits builds, so each refusal is the limit and not the document.
func TestDatastorePolicyRefusals(t *testing.T) {
	policy := &limitPolicy{replicas: int32Ptr(3), storage: "10Gi", registries: []string{"reg.example"}}

	if err := buildDatastore(t, policy, datastoreProps("reg.example/db:1", "10Gi", 3)); err != nil {
		t.Fatalf("a document within every limit is refused: %v", err)
	}
	if err := buildDatastore(t, &oam.NoopPolicy{}, datastoreProps("evil.example/db:1", "100Gi", 50)); err != nil {
		t.Fatalf("with no policy the over-limit document is refused: %v", err)
	}

	t.Run("replicas", func(t *testing.T) {
		wantError(t, buildDatastore(t, policy, datastoreProps("reg.example/db:1", "10Gi", 4)), "replicas", "4", "3")
	})
	t.Run("storage", func(t *testing.T) {
		wantError(t, buildDatastore(t, policy, datastoreProps("reg.example/db:1", "20Gi", 3)), "20Gi", "10Gi")
	})
	t.Run("image", func(t *testing.T) {
		wantError(t, buildDatastore(t, policy, datastoreProps("evil.example/db:1", "10Gi", 3)), "evil.example")
	})
}
