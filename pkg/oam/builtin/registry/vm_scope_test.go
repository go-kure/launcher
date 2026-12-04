package registry_test

import (
	"testing"

	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/go-kure/launcher/pkg/oam"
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

// TestVMKinds_BuildUnderANamespacedOnlyPolicy: a VictoriaMetrics operator kind,
// namespaced and allowlisted, builds where the policy forbids cluster-scoped
// objects: kure's scope table gives its scope.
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
