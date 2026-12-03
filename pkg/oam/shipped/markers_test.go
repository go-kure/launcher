package shipped_test

import (
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/shipped"
)

// A shipped definition states the marker classes it was checked for (go-kure/launcher#1818), so
// that no policy refuses it: the three VictoriaMetrics kinds hold no inline secret, image, URL
// the build fetches from, replica count, storage size or volume, and each is built here under a
// policy that bounds every class.

// everyClassPolicy bounds all six classes: no explicit secrets, an allowed registry, a replica
// and a storage maximum, and (as NoopPolicy does) no hostPath volume.
type everyClassPolicy struct{ oam.NoopPolicy }

func (*everyClassPolicy) AllowExplicitSecrets() bool  { return false }
func (*everyClassPolicy) AllowedRegistries() []string { return []string{"registry.example"} }
func (*everyClassPolicy) MaxReplicas() *int32         { n := int32(3); return &n }
func (*everyClassPolicy) MaxStorageSize() string      { return "10Gi" }

func TestShippedDefinitionsStateEveryMarkerClass(t *testing.T) {
	selector := map[string]any{"matchLabels": map[string]any{"app": "web"}}
	for _, c := range []struct {
		typ   string
		props map[string]any
	}{
		{"vm-rule", map[string]any{"groups": []any{map[string]any{
			"name": "g", "rules": []any{map[string]any{"alert": "Down", "expr": "up == 0"}},
		}}}},
		{"vm-service-scrape", map[string]any{"selector": selector, "endpoints": []any{map[string]any{"port": "http"}}}},
		{"vm-pod-scrape", map[string]any{"selector": selector, "podMetricsEndpoints": []any{map[string]any{"port": "http"}}}},
	} {
		t.Run(c.typ, func(t *testing.T) {
			tr := scopeTransformer(t)
			if _, err := shipped.Load(tr); err != nil {
				t.Fatalf("shipped.Load: %v", err)
			}
			app := &oam.Application{
				APIVersion: oam.SupportedAPIVersion,
				Kind:       "Application",
				Metadata:   oam.Metadata{Name: "pkg", Namespace: "default"},
				Spec:       oam.ApplicationSpec{Components: []oam.Component{{Name: "mon", Type: c.typ, Properties: c.props}}},
			}
			cluster, err := tr.Transform(app, oam.TransformContext{Policy: &everyClassPolicy{}})
			if err != nil {
				t.Fatalf("Transform under a policy that bounds every class: %v", err)
			}
			if _, err := oam.GenerateApplications(cluster); err != nil {
				t.Errorf("GenerateApplications under a policy that bounds every class: %v", err)
			}
		})
	}
}
