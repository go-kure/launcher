package traits_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/traits"
)

// stubWorkload is a component that takes any trait.
type stubWorkload struct{}

func (stubWorkload) CanHandle(t string) bool { return t == "stub" }
func (stubWorkload) ToApplicationConfig(_ *oam.Component, _ string) (stack.ApplicationConfig, error) {
	return stubConfig{}, nil
}

type stubConfig struct{}

func (stubConfig) Generate(_ *stack.Application) ([]*client.Object, error) { return nil, nil }

// A direct caller can hand Apply a trait that holds a StorageClass name and no
// property; that is a refusal for the missing name, never a panic.
func TestPVC_ApplyWithOnlyAClassName(t *testing.T) {
	trait := &oam.Trait{Type: "pvc"}
	trait.SetStorageClassName("hand-picked")
	err := (&traits.PVCHandler{}).Apply(trait, stack.NewApplication("shop", "demo", stubConfig{}), &stack.Bundle{})
	if err == nil || !strings.Contains(err.Error(), "name") {
		t.Fatalf("err = %v, want a refusal for the missing name", err)
	}
}

// A nil of a pointer type is no class: a direct caller's claim keeps the name the
// rule set.
func TestPVC_ApplyWithATypedNilClassKeepsTheRuleName(t *testing.T) {
	trait := &oam.Trait{Type: "pvc", Properties: map[string]any{"name": "data", "size": "1Gi", "class": (*string)(nil)}}
	trait.SetStorageClassName("hand-picked")
	bundle := &stack.Bundle{}
	if err := (&traits.PVCHandler{}).Apply(trait, stack.NewApplication("shop", "demo", stubConfig{}), bundle); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	objects, err := bundle.Applications[0].Config.Generate(bundle.Applications[0])
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	data, err := json.Marshal(*objects[0])
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(data), `"storageClassName":"hand-picked"`) {
		t.Errorf("the rule's name is gone: %s", data)
	}
}

// namedAndAliasedRule emits a pvc trait that holds both a real StorageClass name
// and a class alias.
type namedAndAliasedRule struct{}

func (namedAndAliasedRule) ComponentType() string { return "both" }
func (namedAndAliasedRule) LowerComponent(_ *oam.Component, _ oam.LoweringContext) (oam.LoweringResult, error) {
	trait := oam.Trait{Type: "pvc", Properties: map[string]any{"name": "data", "size": "1Gi", "class": "bulk"}}
	trait.SetStorageClassName("hand-picked")
	return oam.LoweringResult{Components: []oam.Component{{Name: "web", Type: "stub", Traits: []oam.Trait{trait}}}}, nil
}

// A written class takes precedence over the name a rule set, also where the
// alias resolves to no class: the claim then names none.
func TestPVC_ClassWithNoServingClassDropsTheRuleName(t *testing.T) {
	tr := oam.NewTransformer(
		map[string]oam.ComponentHandler{"stub": stubWorkload{}},
		map[string]oam.TraitHandler{"pvc": &traits.PVCHandler{}},
	)
	tr.RegisterComponentLowering(namedAndAliasedRule{})
	app := &oam.Application{
		APIVersion: oam.SupportedAPIVersion, Kind: "Application",
		Metadata: oam.Metadata{Name: "shop", Namespace: "demo"},
		Spec:     oam.ApplicationSpec{Components: []oam.Component{{Name: "c", Type: "both"}}},
	}
	cluster, err := tr.Transform(app, oam.TransformContext{Namespace: "demo"})
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	apps, err := oam.GenerateApplications(cluster)
	if err != nil {
		t.Fatalf("GenerateApplications: %v", err)
	}
	var out strings.Builder
	for _, a := range apps {
		for _, o := range a.Objects {
			data, err := json.Marshal(*o)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			out.Write(data)
		}
	}
	if !strings.Contains(out.String(), `"PersistentVolumeClaim"`) {
		t.Fatalf("no claim in the output: %s", out.String())
	}
	if strings.Contains(out.String(), "storageClassName") {
		t.Errorf("the claim names a StorageClass:\n%s", out.String())
	}
}
