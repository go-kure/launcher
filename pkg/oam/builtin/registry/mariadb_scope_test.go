package registry_test

import (
	"testing"

	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/registry"
)

// namespacedOnly is a policy that allows the mariadb-operator group and no
// cluster-scoped object.
type namespacedOnly struct{ oam.NoopPolicy }

func (*namespacedOnly) AllowedObjectKinds() []schema.GroupKind {
	return []schema.GroupKind{{Group: "k8s.mariadb.com", Kind: "*"}}
}
func (*namespacedOnly) ForbiddenObjectKinds() []schema.GroupKind { return nil }
func (*namespacedOnly) AllowClusterScopedObjects() bool          { return false }

var _ oam.ObjectKindPolicy = (*namespacedOnly)(nil)

// TestComponentHandlers_DeclareNoKindScope: DeclareTypes marks no handler's
// declared kind scope trusted, so the object kind check would ignore the scope a
// built-in declared (oam.KindScopeDeclarer) unless the policy names the kind.
func TestComponentHandlers_DeclareNoKindScope(t *testing.T) {
	for name, h := range registry.ComponentHandlers() {
		if _, ok := h.(oam.KindScopeDeclarer); ok {
			t.Errorf("built-in %q declares a kind scope (oam.KindScopeDeclarer), which DeclareTypes does not mark trusted: "+
				"it must mark it with Transformer.MarkScopeTrusted again (go-kure/launcher#1868)", name)
		}
	}
}

// TestMariadbKinds_BuildUnderANamespacedOnlyPolicy: the five kinds, all
// namespaced and allowlisted, build where the policy forbids cluster-scoped
// objects: kure's scope table gives their scope.
func TestMariadbKinds_BuildUnderANamespacedOnlyPolicy(t *testing.T) {
	for _, typ := range []string{"mariadb", "mariadb-backup", "mariadb-physicalbackup", "mariadb-restore", "mariadb-sqljob"} {
		t.Run(typ, func(t *testing.T) {
			tr := newTransformer()
			if err := registry.DeclareTypes(tr); err != nil {
				t.Fatalf("DeclareTypes: %v", err)
			}
			app := &oam.Application{
				APIVersion: oam.SupportedAPIVersion,
				Kind:       "Application",
				Metadata:   oam.Metadata{Name: "shop", Namespace: "demo"},
				Spec: oam.ApplicationSpec{Components: []oam.Component{{
					Name: "db", Type: typ, Properties: mariadbPassing(typ),
				}}},
			}
			cluster, err := tr.Transform(app, oam.TransformContext{Namespace: "demo", Policy: &namespacedOnly{}})
			if err != nil {
				t.Fatalf("Transform: %v", err)
			}
			if _, err := oam.GenerateApplications(cluster); err != nil {
				t.Errorf("GenerateApplications = %v, want the namespaced, allowlisted %s generated", err, typ)
			}
		})
	}
}
