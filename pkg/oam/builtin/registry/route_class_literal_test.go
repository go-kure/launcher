package registry_test

import (
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/registry"
)

// literalRouteRule gives an ingress trait literal Secret values, which only a
// secret trait writes.
type literalRouteRule struct{}

func (literalRouteRule) ComponentType() string { return "literalroute" }

func (literalRouteRule) LowerComponent(comp *oam.Component, _ oam.LoweringContext) (oam.LoweringResult, error) {
	ingress := oam.Trait{Type: "ingress", Properties: map[string]any{
		"rules": []any{map[string]any{"host": "app.example.com", "paths": []any{map[string]any{}}}},
	}}
	ingress.SetLiteralSecretData(map[string]any{"token": "v"})
	return oam.LoweringResult{Components: []oam.Component{{
		Name: comp.Name, Type: "webservice",
		Properties: map[string]any{"image": "nginx:1.27", "port": 80},
		Traits:     []oam.Trait{ingress},
	}}}, nil
}

// Literal Secret values on a route trait do not spare it its class
// (go-kure/launcher#2076).
func TestRouteClass_LiteralSecretDataTakesAClassToo(t *testing.T) {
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
	tr.RegisterBuiltinComponentLowering(literalRouteRule{})
	app := &oam.Application{
		APIVersion: oam.SupportedAPIVersion, Kind: "Application",
		Metadata: oam.Metadata{Name: "shop", Namespace: "demo"},
		Spec:     oam.ApplicationSpec{Components: []oam.Component{{Name: "web", Type: "literalroute"}}},
	}
	_, err := tr.Transform(app, oam.TransformContext{Namespace: "demo"})
	if err == nil || !strings.Contains(err.Error(), "no IngressClass class to take") {
		t.Fatalf("error = %v, want the refusal for no class", err)
	}
}
