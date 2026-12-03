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

// vmNamespacedOnly is a policy that allows the VictoriaMetrics operator's group
// and no cluster-scoped object.
type vmNamespacedOnly struct{ oam.NoopPolicy }

func (*vmNamespacedOnly) AllowedObjectKinds() []schema.GroupKind {
	return []schema.GroupKind{{Group: "operator.victoriametrics.com", Kind: "*"}}
}
func (*vmNamespacedOnly) ForbiddenObjectKinds() []schema.GroupKind { return nil }
func (*vmNamespacedOnly) AllowClusterScopedObjects() bool          { return false }

var _ oam.ObjectKindPolicy = (*vmNamespacedOnly)(nil)

// vmApplication is an application of one vm-single component.
func vmApplication() *oam.Application {
	return &oam.Application{
		APIVersion: oam.SupportedAPIVersion,
		Kind:       "Application",
		Metadata:   oam.Metadata{Name: "metrics", Namespace: "demo"},
		Spec: oam.ApplicationSpec{Components: []oam.Component{{
			Name: "db", Type: "vm-single", Properties: vmPassing("vm-single"),
		}}},
	}
}

// TestVMKinds_BuildUnderANamespacedOnlyPolicy: kure's scope table does not know
// the VictoriaMetrics operator's kinds, so the object kind check takes a kind's
// scope from a trusted declaration of the handler. Without one the kind, namespaced
// and allowlisted, is refused as of unknown scope wherever the policy forbids
// cluster-scoped objects.
func TestVMKinds_BuildUnderANamespacedOnlyPolicy(t *testing.T) {
	tr := newTransformer()
	if err := registry.DeclareTypes(tr); err != nil {
		t.Fatalf("DeclareTypes: %v", err)
	}
	cluster, err := tr.Transform(vmApplication(), oam.TransformContext{Namespace: "demo", Policy: &vmNamespacedOnly{}})
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	if _, err := oam.GenerateApplications(cluster); err != nil {
		t.Errorf("GenerateApplications = %v, want the namespaced, allowlisted vm-single generated", err)
	}
}

// vmForeignSingle is a consumer's handler registered under the built-in name that
// declares a scope of its own.
type vmForeignSingle struct{ *components.VMSingleHandler }

func (vmForeignSingle) DeclaredKindScope() (schema.GroupKind, apiextv1.ResourceScope) {
	return schema.GroupKind{Group: "operator.victoriametrics.com", Kind: "VMSingle"}, apiextv1.NamespaceScoped
}

// TestDeclareTypes_VMReplacementIsNotTrusted: the scope trust the registry gives
// is for the built-in handler, so a consumer's handler under the same name keeps
// the rule of any other handler, a declaration counted only for a kind the
// policy trusts (go-kure/launcher#1758).
func TestDeclareTypes_VMReplacementIsNotTrusted(t *testing.T) {
	handlers := registry.ComponentHandlers()
	handlers["vm-single"] = vmForeignSingle{&components.VMSingleHandler{}}
	tr := oam.NewTransformer(handlers, nil)
	for _, r := range registry.ComponentLoweringRules() {
		tr.RegisterBuiltinComponentLowering(r)
	}
	for name, h := range registry.TraitHandlers() {
		tr.RegisterBuiltinTrait(name, h)
	}
	for name, h := range registry.PolicyHandlers() {
		tr.RegisterPolicy(name, h)
	}
	for _, r := range registry.TraitLoweringRules() {
		tr.RegisterBuiltinTraitLowering(r)
	}
	if err := registry.DeclareTypes(tr); err != nil {
		t.Fatalf("DeclareTypes: %v", err)
	}
	cluster, err := tr.Transform(vmApplication(), oam.TransformContext{Namespace: "demo", Policy: &vmNamespacedOnly{}})
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	if _, err := oam.GenerateApplications(cluster); err == nil || !strings.Contains(err.Error(), "does not know the kind's scope") {
		t.Fatalf("GenerateApplications = %v, want the refusal of a kind of unknown scope: a replacement's declaration is not trusted", err)
	}
}
