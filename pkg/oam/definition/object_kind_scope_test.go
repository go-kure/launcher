package definition_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/definition"
)

// The object kind check reads the scope a loaded definition's CRD pins
// (go-kure/launcher#1744).

// noClusterPolicy is an ObjectKindPolicy that allows every kind and no
// cluster-scoped object.
type noClusterPolicy struct{ oam.NoopPolicy }

func (*noClusterPolicy) AllowedObjectKinds() []schema.GroupKind   { return nil }
func (*noClusterPolicy) ForbiddenObjectKinds() []schema.GroupKind { return nil }
func (*noClusterPolicy) AllowClusterScopedObjects() bool          { return false }

var _ oam.ObjectKindPolicy = (*noClusterPolicy)(nil)

// generateBatchJob loads the definition at def, registers it on a transformer
// and generates one batch-job component under noClusterPolicy.
func generateBatchJob(t *testing.T, def string) error {
	t.Helper()
	h, err := definition.Load(def)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	tr := oam.NewTransformer(nil, nil)
	if err := definition.Register(tr, h); err != nil {
		t.Fatalf("Register: %v", err)
	}
	app := &oam.Application{
		APIVersion: oam.SupportedAPIVersion,
		Kind:       "Application",
		Metadata:   oam.Metadata{Name: "pkg", Namespace: "default"},
		Spec: oam.ApplicationSpec{Components: []oam.Component{{
			Name: "nightly", Type: "batch-job", Properties: map[string]any{"image": "registry.example/team/job:1.0.0", "mode": "batch"},
		}}},
	}
	cluster, err := tr.Transform(app, oam.TransformContext{Policy: &noClusterPolicy{}})
	if err != nil {
		return err
	}
	_, err = oam.GenerateApplications(cluster)
	return err
}

// A definition whose CRD is namespaced is built under a policy that does not
// allow cluster-scoped objects: the kind it describes is not of unknown scope.
func TestObjectKindPolicy_NamespacedDefinitionPasses(t *testing.T) {
	if err := generateBatchJob(t, copyExample(t)); err != nil {
		t.Errorf("a component of a definition with a namespaced CRD: %v", err)
	}
}

// A CRD whose spec.scope is neither Namespaced nor Cluster does not load: the
// object kind check would otherwise take the kind it describes as namespaced and
// pass it under a policy that does not allow cluster-scoped objects.
func TestLoad_RefusesACRDScopeThatIsNeitherNamespacedNorCluster(t *testing.T) {
	for _, scope := range []string{"scope: Clustr", "scope: namespaced", ""} {
		t.Run(scope, func(t *testing.T) {
			def := copyExample(t)
			crd, err := os.ReadFile(filepath.Join(filepath.Dir(def), "crds", "batchjob.yaml"))
			if err != nil {
				t.Fatal(err)
			}
			replacement := scope
			if replacement != "" {
				replacement = "  " + replacement + "\n"
			}
			writeCRD(t, def, strings.Replace(string(crd), "  scope: Namespaced\n", replacement, 1))
			_, err = definition.Load(def)
			if err == nil || !strings.Contains(err.Error(), "spec.scope") {
				t.Fatalf("Load = %v, want a refusal that names spec.scope", err)
			}
		})
	}
}

// A definition whose CRD is cluster-scoped is refused for that scope, not for an
// unknown one.
func TestObjectKindPolicy_ClusterScopedDefinitionIsRefused(t *testing.T) {
	def := copyExample(t)
	crdPath := filepath.Join(filepath.Dir(def), "crds", "batchjob.yaml")
	crd, err := os.ReadFile(crdPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(crd), "scope: Namespaced") {
		t.Fatalf("%s does not state scope: Namespaced", crdPath)
	}
	writeCRD(t, def, strings.Replace(string(crd), "scope: Namespaced", "scope: Cluster", 1))

	err = generateBatchJob(t, def)
	var v *oam.ViolationError
	if !errors.As(err, &v) || v.Class != oam.RefusalObjectKind {
		t.Fatalf("err = %v, want a violation of class %q", err, oam.RefusalObjectKind)
	}
	if !strings.Contains(err.Error(), "the kind is cluster-scoped") {
		t.Errorf("refusal %q does not say the kind is cluster-scoped", err)
	}
}
