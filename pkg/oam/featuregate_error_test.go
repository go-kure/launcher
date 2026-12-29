package oam

import (
	"errors"
	"strings"
	"testing"
)

// TestGateRefusalsAreTyped: a feature-gate refusal is a *PropertyError that says
// where the refused property is, for a component, a trait and a policy
// (go-kure/launcher#2131).
func TestGateRefusalsAreTyped(t *testing.T) {
	schema := perrSchema{props: map[string]PropertySchema{
		"flag": {Type: PropertyTypeString, Gate: "EnvFiles"},
		"pods": {Type: PropertyTypeArray, Items: &PropertySchema{Type: PropertyTypeObject, Properties: map[string]PropertySchema{
			"restart": {Type: PropertyTypeString, ValueGates: map[string]string{"Never": "ContainerRestartRules"}},
		}}},
	}}
	tr := NewTransformer(
		map[string]ComponentHandler{"gated": perrComp{typ: "gated", perrSchema: schema}},
		map[string]TraitHandler{"gated-trait": perrTrait{typ: "gated-trait", perrSchema: schema}},
	)
	tr.RegisterPolicy("gated-pol", perrPolicy{typ: "gated-pol", perrSchema: schema})

	policy := &Application{Spec: ApplicationSpec{Policies: []ApplicationPolicy{
		{Name: "order", Type: "gated-pol", Properties: map[string]any{"flag": "on"}},
	}}}
	cases := []struct {
		name  string
		app   *Application
		gates map[string]bool
		at    PropertyError
		want  string
	}{
		{"component", perrNamedApp("web", "gated", map[string]any{"flag": "on"}), nil,
			PropertyError{Position: "component", Component: "web", Field: "flag"},
			`component "web" (type "gated"): properties.flag: requires the Kubernetes feature gate EnvFiles, which is on by default from 1.35, ` +
				`and the ClusterProfile's kubernetesVersion is 1.34; remove the field or raise spec.kubernetesVersion`},
		{"trait", perrNamedApp("web", "gated", nil, Trait{Type: "gated-trait",
			Properties: map[string]any{"pods": []any{map[string]any{"restart": "Never"}}}}), nil,
			PropertyError{Position: "trait", Component: "web", Trait: "gated-trait", Field: "pods[0].restart"},
			`component "web": trait "gated-trait": properties.pods[0].restart: value "Never" requires the Kubernetes feature gate ContainerRestartRules`},
		{"policy, set off by the profile", policy, map[string]bool{"EnvFiles": false},
			PropertyError{Position: "policy", Policy: "order", Field: "flag"},
			`policy "order" (type "gated-pol"): properties.flag: requires the Kubernetes feature gate EnvFiles, ` +
				`and the ClusterProfile's spec.featureGates sets it to false`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := tr.ValidateAuthoredPropertiesForTargetWithGates(c.app, &KubernetesVersion{1, 34}, c.gates)
			var pe *PropertyError
			if !errors.As(err, &pe) {
				t.Fatalf("error %T %v is not a *PropertyError", err, err)
			}
			got := [5]string{string(pe.Kind), pe.Position, pe.Component, pe.Trait, pe.Policy + "/" + pe.Field}
			want := [5]string{"feature-gate", c.at.Position, c.at.Component, c.at.Trait, c.at.Policy + "/" + c.at.Field}
			if got != want {
				t.Errorf("kind, position, component, trait, policy/field\n got: %q\nwant: %q", got, want)
			}
			if !strings.HasPrefix(err.Error(), c.want) {
				t.Errorf("error\n got: %s\nwant: %s", err, c.want)
			}
		})
	}
}
