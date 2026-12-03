package registry_test

import (
	"strings"
	"testing"

	apiextv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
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

// transformerWith registers the built-ins the way newTransformer does, from a
// component handler map the caller has changed.
func transformerWith(handlers map[string]oam.ComponentHandler) *oam.Transformer {
	t := oam.NewTransformer(handlers, nil)
	for _, r := range registry.ComponentLoweringRules() {
		t.RegisterBuiltinComponentLowering(r)
	}
	for name, h := range registry.TraitHandlers() {
		t.RegisterBuiltinTrait(name, h)
	}
	for name, h := range registry.PolicyHandlers() {
		t.RegisterPolicy(name, h)
	}
	for _, r := range registry.TraitLoweringRules() {
		t.RegisterBuiltinTraitLowering(r)
	}
	return t
}

// mariadbRule is a lowering rule a consumer registers in place of the handler.
type mariadbRule struct{}

func (mariadbRule) ComponentType() string { return "mariadb" }
func (mariadbRule) LowerComponent(*oam.Component, oam.LoweringContext) (oam.LoweringResult, error) {
	return oam.LoweringResult{}, nil
}

// TestDeclareTypes_ARuleInPlaceOfAScopeDeclaringHandler: a consumer that swaps a
// built-in handler for a lowering rule of the same name holds no handler there,
// and DeclareTypes must declare what it kept and not panic marking a scope.
func TestDeclareTypes_ARuleInPlaceOfAScopeDeclaringHandler(t *testing.T) {
	handlers := registry.ComponentHandlers()
	delete(handlers, "mariadb")
	tr := transformerWith(handlers)
	tr.RegisterBuiltinComponentLowering(mariadbRule{})
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("DeclareTypes panicked: %v", r)
		}
	}()
	if err := registry.DeclareTypes(tr); err != nil {
		t.Fatalf("DeclareTypes: %v", err)
	}
}

// foreignMariadb is a consumer's handler registered under the built-in name that
// declares a scope of its own, for the MariaDB kind.
type foreignMariadb struct{ *components.MariadbHandler }

func (foreignMariadb) DeclaredKindScope() (schema.GroupKind, apiextv1.ResourceScope) {
	return schema.GroupKind{Group: "k8s.mariadb.com", Kind: "MariaDB"}, apiextv1.NamespaceScoped
}

// TestDeclareTypes_ADeclarationOfAReplacementIsNotTrusted: the scope trust the
// registry gives is for the built-in handler, so a consumer's handler under the
// same name keeps the rule of any other handler, a declaration counted only for a
// kind the policy trusts (go-kure/launcher#1758).
func TestDeclareTypes_ADeclarationOfAReplacementIsNotTrusted(t *testing.T) {
	handlers := registry.ComponentHandlers()
	handlers["mariadb"] = foreignMariadb{&components.MariadbHandler{}}
	tr := transformerWith(handlers)
	if err := registry.DeclareTypes(tr); err != nil {
		t.Fatalf("DeclareTypes: %v", err)
	}
	app := &oam.Application{
		APIVersion: oam.SupportedAPIVersion,
		Kind:       "Application",
		Metadata:   oam.Metadata{Name: "shop", Namespace: "demo"},
		Spec: oam.ApplicationSpec{Components: []oam.Component{{
			Name: "db", Type: "mariadb", Properties: mariadbPassing("mariadb"),
		}}},
	}
	cluster, err := tr.Transform(app, oam.TransformContext{Namespace: "demo", Policy: &namespacedOnly{}})
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	if _, err := oam.GenerateApplications(cluster); err == nil || !strings.Contains(err.Error(), "does not know the kind's scope") {
		t.Fatalf("GenerateApplications = %v, want the refusal of a kind of unknown scope: a replacement's declaration is not trusted", err)
	}
}

// TestMariadbKinds_BuildUnderANamespacedOnlyPolicy: kure's scope table does not
// know the mariadb-operator kinds, so the object kind check takes a kind's scope
// from a trusted declaration of the handler. Without one the five kinds, all
// namespaced and allowlisted, were refused as of unknown scope wherever the policy
// forbids cluster-scoped objects (Copilot's review of go-kure/launcher#1826).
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
