package shipped_test

import (
	"testing"

	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/shipped"
)

// The object kind check reads the scope a shipped definition's CRD pins
// (go-kure/launcher#1744): the VictoriaMetrics kinds are not built in and kure
// does not register them, and their pinned CRDs are namespaced.

// noClusterPolicy is an ObjectKindPolicy that allows every kind and no
// cluster-scoped object.
type noClusterPolicy struct{ oam.NoopPolicy }

func (*noClusterPolicy) AllowedObjectKinds() []schema.GroupKind   { return nil }
func (*noClusterPolicy) ForbiddenObjectKinds() []schema.GroupKind { return nil }
func (*noClusterPolicy) AllowClusterScopedObjects() bool          { return false }

var _ oam.ObjectKindPolicy = (*noClusterPolicy)(nil)

func TestObjectKindPolicy_ShippedVictoriaMetricsKindsAreNamespaced(t *testing.T) {
	rule := map[string]any{"groups": []any{map[string]any{
		"name": "g", "rules": []any{map[string]any{"alert": "Down", "expr": "up == 0"}},
	}}}
	scrape := map[string]any{"selector": map[string]any{"matchLabels": map[string]any{"app": "web"}},
		"endpoints": []any{map[string]any{"port": "http"}}}
	podScrape := map[string]any{"selector": map[string]any{"matchLabels": map[string]any{"app": "web"}},
		"podMetricsEndpoints": []any{map[string]any{"port": "http"}}}

	for _, c := range []struct {
		typ   string
		props map[string]any
	}{
		{"vm-rule", rule},
		{"vm-service-scrape", scrape},
		{"vm-pod-scrape", podScrape},
	} {
		t.Run(c.typ, func(t *testing.T) {
			tr := oam.NewTransformer(nil, nil)
			if _, err := shipped.Load(tr); err != nil {
				t.Fatalf("shipped.Load: %v", err)
			}
			app := &oam.Application{
				APIVersion: oam.SupportedAPIVersion,
				Kind:       "Application",
				Metadata:   oam.Metadata{Name: "pkg", Namespace: "default"},
				Spec:       oam.ApplicationSpec{Components: []oam.Component{{Name: "mon", Type: c.typ, Properties: c.props}}},
			}
			cluster, err := tr.Transform(app, oam.TransformContext{Policy: &noClusterPolicy{}})
			if err != nil {
				t.Fatalf("Transform: %v", err)
			}
			if _, err := oam.GenerateApplications(cluster); err != nil {
				t.Errorf("GenerateApplications under a policy that does not allow cluster-scoped objects: %v", err)
			}
		})
	}
}
