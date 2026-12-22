package shipped_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/shipped"
)

// The shipped nfd-node-feature-rule definition (go-kure/launcher#1822) emits a NodeFeatureRule of
// node-feature-discovery v0.20.1: cluster-scoped, a closed spec with one required property, rules.

// buildNodeFeatureRule builds one nfd-node-feature-rule component under policy and returns what
// the transform or the generation refused with, nil when the object builds.
func buildNodeFeatureRule(t *testing.T, props map[string]any, policy oam.EnvironmentPolicy) error {
	t.Helper()
	tr := scopeTransformer(t)
	if _, err := shipped.Load(tr); err != nil {
		t.Fatalf("shipped.Load: %v", err)
	}
	app := &oam.Application{
		APIVersion: oam.SupportedAPIVersion,
		Kind:       "Application",
		Metadata:   oam.Metadata{Name: "pkg", Namespace: "default"},
		Spec:       oam.ApplicationSpec{Components: []oam.Component{{Name: "gpu", Type: "nfd-node-feature-rule", Properties: props}}},
	}
	cluster, err := tr.Transform(app, oam.TransformContext{Policy: policy})
	if err != nil {
		return err
	}
	_, err = oam.GenerateApplications(cluster)
	return err
}

// validRule is one rule with a label and one matcher, the shape of the NFD documentation.
func validRule() map[string]any {
	return map[string]any{"rules": []any{map[string]any{
		"name":   "avx2",
		"labels": map[string]any{"example.com/avx2": "true"},
		"matchFeatures": []any{map[string]any{
			"feature":          "cpu.cpuid",
			"matchExpressions": map[string]any{"AVX2": map[string]any{"op": "Exists"}},
		}},
	}}}
}

func TestNodeFeatureRuleBuilds(t *testing.T) {
	if err := buildNodeFeatureRule(t, validRule(), &oam.NoopPolicy{}); err != nil {
		t.Errorf("a valid rule: %v", err)
	}
}

// The CRD closes the spec, a rule and a matcher term, so an unknown field there is refused with its
// path. Its typed maps (labels, annotations, vars, extendedResources, matchExpressions) take any key,
// and a value of the wrong type is refused with its path.
func TestNodeFeatureRuleRefusesWhatTheCRDRefuses(t *testing.T) {
	rule := func(key string, value any) map[string]any {
		return map[string]any{"rules": []any{map[string]any{"name": "r", key: value}}}
	}
	for _, c := range []struct {
		name  string
		props map[string]any
		want  string
	}{
		{"unknown field on the spec", map[string]any{"rules": []any{}, "bogus": true}, "fields the CRD does not declare: spec.bogus"},
		{"unknown field on a rule", rule("bogus", "x"), "fields the CRD does not declare: spec.rules[0].bogus"},
		{"unknown field on a matcher", rule("matchFeatures", []any{map[string]any{"feature": "f", "bogus": 1}}),
			"fields the CRD does not declare: spec.rules[0].matchFeatures[0].bogus"},
		{"name of the wrong type", map[string]any{"rules": []any{map[string]any{"name": 5}}},
			"spec.rules[0].name in body must be of type string"},
		{"labels of the wrong type", rule("labels", "x"), "spec.rules[0].labels in body must be of type object"},
		{"a label value of the wrong type", rule("labels", map[string]any{"a": 5}),
			"spec.rules[0].labels.a in body must be of type string"},
		{"operator outside the enum", rule("matchFeatures", []any{map[string]any{
			"feature": "f", "matchExpressions": map[string]any{"k": map[string]any{"op": "Maybe"}},
		}}), "spec.rules[0].matchFeatures[0].matchExpressions.k.op: Unsupported value: \"Maybe\""},
		{"rule without a name", map[string]any{"rules": []any{map[string]any{"labels": map[string]any{"a": "b"}}}},
			"spec.rules[0].name: Required value"},
		{"spec without rules", map[string]any{}, "spec.rules: Required value"},
	} {
		t.Run(c.name, func(t *testing.T) {
			err := buildNodeFeatureRule(t, c.props, &oam.NoopPolicy{})
			if err == nil {
				t.Fatal("the object was accepted")
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Errorf("the refusal does not name %q: %v", c.want, err)
			}
		})
	}
}

// The kind is cluster-scoped: a policy that does not allow cluster-scoped objects refuses it, as an
// object-kind refusal, while the namespaced VictoriaMetrics kinds pass the same policy
// (TestObjectKindPolicy_ShippedVictoriaMetricsKindsAreNamespaced).
func TestNodeFeatureRuleIsRefusedWhereClusterScopedObjectsAreNot(t *testing.T) {
	err := buildNodeFeatureRule(t, validRule(), &noClusterPolicy{})
	var v *oam.ViolationError
	if !errors.As(err, &v) || v.Class != oam.RefusalObjectKind {
		t.Fatalf("under a policy that forbids cluster-scoped objects: err = %v, want an object-kind refusal", err)
	}
	if !strings.Contains(err.Error(), "NodeFeatureRule") {
		t.Errorf("the refusal does not name the kind: %v", err)
	}
}
