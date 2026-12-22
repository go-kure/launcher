package shipped_test

import (
	"errors"
	"maps"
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
		{"vm-node-scrape", map[string]any{"vm_scrape_params": map[string]any{"headers": header}}, "spec.vm_scrape_params.headers[0]"},
		{"vm-probe", map[string]any{"vmProberSpec": map[string]any{"url": "prober:9115"},
			"vm_scrape_params": map[string]any{"headers": header}}, "spec.vm_scrape_params.headers[0]"},
		{"vm-static-scrape", map[string]any{"targetEndpoints": []any{map[string]any{
			"targets": []any{"host:9100"}, "vm_scrape_params": map[string]any{"headers": header},
		}}}, "spec.targetEndpoints[0].vm_scrape_params.headers[0]"},
		{"vm-scrape-config", map[string]any{"vm_scrape_params": map[string]any{"headers": header}}, "spec.vm_scrape_params.headers[0]"},
		// A VMUser also takes its own credential in two fields, and headers on
		// itself and on each target.
		{"vm-user", vmUser(map[string]any{"password": "abc"}, nil), "spec.password"},
		{"vm-user", vmUser(map[string]any{"bearerToken": "abc"}, nil), "spec.bearerToken"},
		{"vm-user", vmUser(map[string]any{"headers": header}, nil), "spec.headers[0]"},
		{"vm-user", vmUser(map[string]any{"response_headers": header}, nil), "spec.response_headers[0]"},
		{"vm-user", vmUser(nil, map[string]any{"headers": header}), "spec.targetRefs[0].headers[0]"},
		{"vm-user", vmUser(nil, map[string]any{"response_headers": header}), "spec.targetRefs[0].response_headers[0]"},
		{"vm-user", vmUser(nil, map[string]any{"src_headers": header}), "spec.targetRefs[0].src_headers[0]"},
		// A header written with no value only removes one, and is refused too:
		// a marker holds the field, not what it says.
		{"vm-user", vmUser(map[string]any{"headers": []any{"Authorization:"}}, nil), "spec.headers[0]"},
	} {
		t.Run(c.path, func(t *testing.T) {
			build := func(policy oam.EnvironmentPolicy) error {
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

// vmUser is a vm-user's properties with one target, spec's and the target's
// extra fields set.
func vmUser(spec, target map[string]any) map[string]any {
	ref := map[string]any{"static": map[string]any{"url": "http://backend:8428"}}
	maps.Copy(ref, target)
	out := map[string]any{"targetRefs": []any{ref}}
	maps.Copy(out, spec)
	return out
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
		{"vm-node-scrape", map[string]any{"port": "9100"}},
		{"vm-probe", map[string]any{"vmProberSpec": map[string]any{"url": "prober:9115"},
			"targets": map[string]any{"static": map[string]any{"targets": []any{"example.org"}}}}},
		{"vm-static-scrape", map[string]any{"targetEndpoints": []any{map[string]any{"targets": []any{"host:9100"}}}}},
		{"vm-scrape-config", map[string]any{"staticConfigs": []any{map[string]any{"targets": []any{"host:9100"}}}}},
		// A VMUser that names its secrets by reference builds under any policy.
		{"vm-user", vmUser(map[string]any{"username": "reader", "passwordRef": map[string]any{"name": "u", "key": "password"}}, nil)},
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
