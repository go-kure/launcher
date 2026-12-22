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

// trustingPolicy is a noClusterPolicy that trusts the declared scope of the
// kinds it lists (oam.TrustedScopePolicy, go-kure/launcher#1758).
type trustingPolicy struct {
	noClusterPolicy
	trusted []schema.GroupKind
}

func (p *trustingPolicy) TrustedScopeKinds() []schema.GroupKind { return p.trusted }

var _ oam.TrustedScopePolicy = (*trustingPolicy)(nil)

// batchJob is the kind the example definition emits.
var batchJob = schema.GroupKind{Group: "example.gokure.dev", Kind: "BatchJob"}

// generateBatchJob loads the definition at def, registers it on a transformer
// and generates one batch-job component under noClusterPolicy, which trusts no
// kind.
func generateBatchJob(t *testing.T, def string) error {
	t.Helper()
	return generateBatchJobUnder(t, def, &noClusterPolicy{})
}

// generateBatchJobUnder is generateBatchJob under policy.
func generateBatchJobUnder(t *testing.T, def string, policy oam.EnvironmentPolicy) error {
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
	cluster, err := tr.Transform(app, oam.TransformContext{Policy: policy})
	if err != nil {
		return err
	}
	_, err = oam.GenerateApplications(cluster)
	return err
}

// A definition whose CRD is namespaced is built under a policy that does not
// allow cluster-scoped objects once the policy trusts the kind it describes, by
// kind or by group: the kind is not of unknown scope.
func TestObjectKindPolicy_NamespacedDefinitionPasses(t *testing.T) {
	for name, trusted := range map[string][]schema.GroupKind{
		"the kind":  {batchJob},
		"the group": {{Group: batchJob.Group, Kind: "*"}},
	} {
		t.Run(name, func(t *testing.T) {
			if err := generateBatchJobUnder(t, copyExample(t), &trustingPolicy{trusted: trusted}); err != nil {
				t.Errorf("a component of a definition with a namespaced CRD, its %s trusted: %v", name, err)
			}
		})
	}
}

// A policy that trusts another kind, another group or nothing leaves the kind of
// an author's definition of unknown scope.
func TestObjectKindPolicy_DefinitionOfAnotherKindIsNotTrusted(t *testing.T) {
	for name, trusted := range map[string][]schema.GroupKind{
		"nothing":       nil,
		"another kind":  {{Group: batchJob.Group, Kind: "CronJob"}},
		"another group": {{Group: "other.gokure.dev", Kind: "*"}},
	} {
		t.Run(name, func(t *testing.T) {
			err := generateBatchJobUnder(t, copyExample(t), &trustingPolicy{trusted: trusted})
			var v *oam.ViolationError
			if !errors.As(err, &v) || v.Class != oam.RefusalObjectKind || !strings.Contains(err.Error(), "does not know the kind's scope") {
				t.Errorf("err = %v, want a refusal that says the kind's scope is unknown", err)
			}
		})
	}
}

// A definition an author supplies does not relax the check, whatever its CRD
// says: a policy that does not name the kind in TrustedScopeKinds takes the kind
// as of unknown scope (go-kure/launcher#1758).
func TestObjectKindPolicy_AuthorDefinitionDoesNotRelaxTheCheck(t *testing.T) {
	err := generateBatchJob(t, copyExample(t))
	var v *oam.ViolationError
	if !errors.As(err, &v) || v.Class != oam.RefusalObjectKind {
		t.Fatalf("err = %v, want a violation of class %q", err, oam.RefusalObjectKind)
	}
	if !strings.Contains(err.Error(), "does not know the kind's scope") {
		t.Errorf("refusal %q does not say the kind's scope is unknown", err)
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
// unknown one, where the policy trusts its kind: opting in trusts the scope, it
// allows no cluster-scoped object.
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

	err = generateBatchJobUnder(t, def, &trustingPolicy{trusted: []schema.GroupKind{batchJob}})
	var v *oam.ViolationError
	if !errors.As(err, &v) || v.Class != oam.RefusalObjectKind {
		t.Fatalf("err = %v, want a violation of class %q", err, oam.RefusalObjectKind)
	}
	if !strings.Contains(err.Error(), "the kind is cluster-scoped") {
		t.Errorf("refusal %q does not say the kind is cluster-scoped", err)
	}
}
