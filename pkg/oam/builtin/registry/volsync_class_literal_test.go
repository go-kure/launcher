package registry_test

import (
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/registry"
)

// literalVolsyncRule gives a volsync trait literal Secret values, which only a
// secret trait writes, and names a snapshot class no profile lists.
type literalVolsyncRule struct{}

func (literalVolsyncRule) ComponentType() string { return "literalvolsync" }

func (literalVolsyncRule) LowerComponent(comp *oam.Component, _ oam.LoweringContext) (oam.LoweringResult, error) {
	volsync := oam.Trait{Type: "volsync", Properties: map[string]any{
		"sourcePVC": "data", "schedule": "@daily", "volumeSnapshotClassName": "unlisted",
	}}
	volsync.SetLiteralSecretData(map[string]any{"token": "v"})
	return oam.LoweringResult{Components: []oam.Component{{
		Name: comp.Name, Type: "webservice",
		Properties: map[string]any{"image": "nginx:1.27", "port": 80},
		Traits:     []oam.Trait{volsync},
	}}}, nil
}

// Literal Secret values on a volsync trait do not spare it its class
// (go-kure/launcher#2074).
func TestVolsyncClass_LiteralSecretDataTakesAClassToo(t *testing.T) {
	tr := oam.NewTransformer(registry.ComponentHandlers(), nil)
	for _, r := range registry.ComponentLoweringRules() {
		tr.RegisterBuiltinComponentLowering(r)
	}
	for name, h := range registry.TraitHandlers() {
		tr.RegisterBuiltinTrait(name, h)
	}
	for name, h := range registry.PolicyHandlers() {
		tr.RegisterPolicy(name, h)
	}
	tr.RegisterBuiltinComponentLowering(literalVolsyncRule{})
	app := &oam.Application{
		APIVersion: oam.SupportedAPIVersion, Kind: "Application",
		Metadata: oam.Metadata{Name: "shop", Namespace: "demo"},
		Spec:     oam.ApplicationSpec{Components: []oam.Component{{Name: "web", Type: "literalvolsync"}}},
	}
	_, err := tr.Transform(app, oam.TransformContext{Namespace: "demo"})
	if err == nil || !strings.Contains(err.Error(), "lists no VolumeSnapshotClass") {
		t.Fatalf("error = %v, want the refusal for a class the profile does not list", err)
	}
}
