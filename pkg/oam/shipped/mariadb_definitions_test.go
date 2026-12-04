package shipped_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/shipped"
)

// The six shipped definitions of the mariadb-operator kinds that start no pod
// (go-kure/launcher#1819), each with a document its CRD accepts.
var mariadbDefinitions = []struct {
	typ      string
	identity string
	props    map[string]any
}{
	{"mariadb-database", "database.k8s.mariadb.com@v1alpha1", map[string]any{"mariaDbRef": map[string]any{"name": "mdb"}}},
	{"mariadb-user", "user.k8s.mariadb.com@v1alpha1", map[string]any{"mariaDbRef": map[string]any{"name": "mdb"}}},
	{"mariadb-grant", "grant.k8s.mariadb.com@v1alpha1", map[string]any{
		"mariaDbRef": map[string]any{"name": "mdb"}, "privileges": []any{"SELECT"}, "username": "app",
	}},
	{"mariadb-connection", "connection.k8s.mariadb.com@v1alpha1", map[string]any{"username": "app"}},
	{"mariadb-pointintimerecovery", "pointintimerecovery.k8s.mariadb.com@v1alpha1", map[string]any{
		"physicalBackupRef": map[string]any{"name": "pb"},
		"storage":           map[string]any{"s3": map[string]any{"bucket": "b", "endpoint": "s3.example"}},
	}},
	{"mariadb-externalmariadb", "externalmariadb.k8s.mariadb.com@v1alpha1", map[string]any{"host": "db.example", "username": "app"}},
}

// Each definition builds its document, and refuses a field its CRD does not declare: the spec of
// each is closed, so a misspelt field is an error and never a silent drop.
func TestMariadbDefinitionsBuildAndRefuseAnUnknownField(t *testing.T) {
	for _, d := range mariadbDefinitions {
		t.Run(d.typ, func(t *testing.T) {
			if err := buildShipped(t, d.typ, d.props, &oam.NoopPolicy{}); err != nil {
				t.Fatalf("a document the CRD accepts: %v", err)
			}
			bad := map[string]any{"notAField": true}
			for k, v := range d.props {
				bad[k] = v
			}
			err := buildShipped(t, d.typ, bad, &oam.NoopPolicy{})
			if err == nil || !strings.Contains(err.Error(), "notAField") {
				t.Errorf("a field the CRD does not declare: err = %v, want a refusal naming notAField", err)
			}
		})
	}
}

// The one image of the six, spec.image of an ExternalMariaDB, is marked image: a registry the policy
// does not allow is refused, one it allows builds, and a document that leaves it out has nothing to check.
func TestMariadbExternalHoldsItsImageToThePolicy(t *testing.T) {
	doc := func(image string) map[string]any {
		props := map[string]any{"host": "db.example", "username": "app"}
		if image != "" {
			props["image"] = image
		}
		return props
	}
	var v *oam.ViolationError
	err := buildShipped(t, "mariadb-externalmariadb", doc("docker.io/mariadb:11.4.5"), &everyClassPolicy{})
	if !errors.As(err, &v) || v.Class != oam.RefusalRegistry || !strings.Contains(err.Error(), "spec.image") {
		t.Errorf("an image of a registry the policy does not allow: err = %v, want a registry refusal naming spec.image", err)
	}
	if err := buildShipped(t, "mariadb-externalmariadb", doc("registry.example/mariadb:11.4.5"), &everyClassPolicy{}); err != nil {
		t.Errorf("an image of an allowed registry: %v", err)
	}
	if err := buildShipped(t, "mariadb-externalmariadb", doc(""), &everyClassPolicy{}); err != nil {
		t.Errorf("an image left out: %v", err)
	}
}

// The CRDs of the six pin the namespaced scope, so a policy that allows no cluster-scoped object builds each
// (the object kind check reads the scope the CRD pins, go-kure/launcher#1744).
func TestObjectKindPolicy_ShippedMariadbKindsAreNamespaced(t *testing.T) {
	for _, d := range mariadbDefinitions {
		t.Run(d.typ, func(t *testing.T) {
			if err := buildShipped(t, d.typ, d.props, &noClusterPolicy{}); err != nil {
				t.Errorf("under a policy that does not allow cluster-scoped objects: %v", err)
			}
		})
	}
}

// A model names each definition by its identity, and each is a shipped type by name and by identity.
func TestMariadbDefinitionsResolveByIdentity(t *testing.T) {
	tr := scopeTransformer(t)
	set, err := shipped.Load(tr)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range mariadbDefinitions {
		id, err := tr.ResolveComponentType(d.identity)
		if err != nil {
			t.Errorf("%s: %v", d.identity, err)
			continue
		}
		if err := set.Clash(d.typ, oam.TypeID{}); err == nil || !strings.Contains(err.Error(), "shipped by launcher") {
			t.Errorf("Clash(%q) = %v, want a refusal that the type is shipped by launcher", d.typ, err)
		}
		if err := set.Clash("", id); err == nil || !strings.Contains(err.Error(), "shipped by launcher") {
			t.Errorf("Clash by identity %q = %v, want a refusal that the type is shipped by launcher", d.identity, err)
		}
	}
}
