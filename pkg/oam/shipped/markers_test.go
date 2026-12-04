package shipped_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/shipped"
)

// A shipped definition states the marker classes it was checked for (go-kure/launcher#1818), so
// that no policy refuses it: the three VictoriaMetrics kinds hold no image, URL the build fetches
// from, replica count, storage size or volume, and the one field that carries credentials, the
// HTTP header lists, is marked secret; the six mariadb kinds hold one image (the external
// database's) and no other node of a class. Each is built here under a policy that bounds every class.

// everyClassPolicy bounds all eight classes (with a cpu and a memory maximum, go-kure/launcher#1833): no explicit secrets, an allowed registry, a replica
// and a storage maximum, and (as NoopPolicy does) no hostPath volume.
type everyClassPolicy struct{ oam.NoopPolicy }

func (*everyClassPolicy) AllowExplicitSecrets() bool  { return false }
func (*everyClassPolicy) AllowedRegistries() []string { return []string{"registry.example"} }
func (*everyClassPolicy) MaxReplicas() *int32         { n := int32(3); return &n }
func (*everyClassPolicy) MaxStorageSize() string      { return "10Gi" }
func (*everyClassPolicy) MaxCPU() string              { return "2" }
func (*everyClassPolicy) MaxMemory() string           { return "4Gi" }

// The free-form HTTP header lists of the shipped kinds carry credentials by their documented use
// (Authorization: Bearer ...), so each is marked secret: a header is refused under a policy that
// forbids explicit secrets, and the same object builds where secrets are allowed.
func TestShippedDefinitionsRefuseACredentialInAHeaderList(t *testing.T) {
	selector := map[string]any{"matchLabels": map[string]any{"app": "web"}}
	header := []any{"Authorization: Bearer abc"}
	for _, c := range []struct {
		typ   string
		props map[string]any
		path  string
	}{
		{"vm-rule", map[string]any{"groups": []any{map[string]any{
			"name": "g", "headers": header, "rules": []any{map[string]any{"alert": "Down", "expr": "up == 0"}},
		}}}, "spec.groups[0].headers[0]"},
		{"vm-rule", map[string]any{"groups": []any{map[string]any{
			"name": "g", "notifier_headers": header, "rules": []any{map[string]any{"alert": "Down", "expr": "up == 0"}},
		}}}, "spec.groups[0].notifier_headers[0]"},
		{"vm-service-scrape", map[string]any{"selector": selector, "endpoints": []any{map[string]any{
			"port": "http", "vm_scrape_params": map[string]any{"headers": header},
		}}}, "spec.endpoints[0].vm_scrape_params.headers[0]"},
		{"vm-pod-scrape", map[string]any{"selector": selector, "podMetricsEndpoints": []any{map[string]any{
			"port": "http", "vm_scrape_params": map[string]any{"headers": header},
		}}}, "spec.podMetricsEndpoints[0].vm_scrape_params.headers[0]"},
	} {
		t.Run(c.path, func(t *testing.T) {
			build := func(policy oam.Policy) error {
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
				cluster, err := tr.Transform(app, oam.TransformContext{Policy: policy})
				if err != nil {
					return err
				}
				_, err = oam.GenerateApplications(cluster)
				return err
			}
			err := build(&everyClassPolicy{})
			var v *oam.ViolationError
			if !errors.As(err, &v) || v.Class != oam.RefusalExplicitSecret || !strings.Contains(err.Error(), c.path) {
				t.Errorf("under a policy that forbids explicit secrets: err = %v, want an explicit-secret refusal naming %s", err, c.path)
			}
			if err := build(&oam.NoopPolicy{}); err != nil {
				t.Errorf("where explicit secrets are allowed: %v", err)
			}
		})
	}
}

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
		// The snapshot kinds (go-kure/launcher#1821) hold none of the classes either.
		{"volume-snapshot", validSnapshot()},
		{"volume-snapshot-class", validSnapshotClass()},
		{"nfd-node-feature-rule", validRule()},
		{"mariadb-database", map[string]any{"mariaDbRef": map[string]any{"name": "mdb"}}},
		{"mariadb-user", map[string]any{"mariaDbRef": map[string]any{"name": "mdb"}}},
		{"mariadb-grant", map[string]any{"mariaDbRef": map[string]any{"name": "mdb"}, "privileges": []any{"SELECT"}, "username": "app"}},
		{"mariadb-connection", map[string]any{"username": "app"}},
		{"mariadb-pointintimerecovery", map[string]any{
			"physicalBackupRef": map[string]any{"name": "pb"},
			"storage":           map[string]any{"s3": map[string]any{"bucket": "b", "endpoint": "s3.example"}},
		}},
		{"mariadb-externalmariadb", map[string]any{"host": "db.example", "username": "app", "image": "registry.example/mariadb:11.4.5"}},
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
