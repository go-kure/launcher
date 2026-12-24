package model_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"

	"github.com/go-kure/launcher/pkg/oam"
)

// A trait a model writes on a part is resolved like an authored one: the capability
// binding is merged, a missing binding and a platform-reserved value are refused, and the
// consumed capability is recorded (go-kure/launcher#1562). Each case has an authored control
// that must behave the same.
//
// No built-in trait requires a binding, so the cases bring their own, boundTrait.

// boundType is the name boundTrait is registered under, and boundIdentity the type
// identity a model writes for it.
const (
	boundType     = "bound"
	boundIdentity = "bound.acme.example@v1"
)

// boundTrait is a custom trait that requires a capability binding and holds one field for
// the platform. applied is the properties the last Apply received.
type boundTrait struct{ applied map[string]any }

func (*boundTrait) CanHandle(traitType string) bool { return traitType == boundType }

func (h *boundTrait) Apply(trait *oam.Trait, _ *stack.Application, _ *stack.Bundle) error {
	h.applied = trait.Properties
	return nil
}

func (*boundTrait) CapabilityRequired() bool { return true }

func (*boundTrait) ValidateAndApplyDefaults(rendering map[string]any) (map[string]any, error) {
	return rendering, nil
}

func (*boundTrait) PropertySchema() map[string]oam.PropertySchema {
	return map[string]oam.PropertySchema{
		"scope": {Type: oam.PropertyTypeString, Description: "Selects the capability binding."},
		"owner": {Type: oam.PropertyTypeString, PlatformReserved: true, Description: "Set by the platform."},
	}
}

// boundTransformer is expandTransformer with boundTrait registered.
func boundTransformer(t *testing.T) (*oam.Transformer, *boundTrait) {
	t.Helper()
	tr := expandTransformer(t)
	h := &boundTrait{}
	tr.RegisterTrait(boundType, h)
	if err := tr.DeclareTraitTypes(map[string]oam.TypeID{boundType: {Name: "bound.acme.example", Version: "v1"}}); err != nil {
		t.Fatal(err)
	}
	return tr, h
}

const boundModelParts = `
    - id: app
      name: app
      type: ` + webType + `
      properties:
        image: registry.example/app:1
        port: 8080
      traits:
        - type: ` + boundIdentity + `
          properties:
            scope: internal
`

const boundModelReservedParts = `
    - id: app
      name: app
      type: ` + webType + `
      properties:
        image: registry.example/app:1
        port: 8080
      traits:
        - type: ` + boundIdentity + `
          properties:
            scope: internal
            owner: author
`

func boundCapabilities() map[string]oam.CapabilityBinding {
	return map[string]oam.CapabilityBinding{
		boundType + ".internal": {Rendering: map[string]any{"owner": "platform"}},
	}
}

// ingressClasses is a profile that lists one IngressClass, for expose.
func ingressClasses() []oam.ClusterClass {
	return []oam.ClusterClass{{
		Name: "internal", Type: "networking.k8s.io/v1/IngressClass",
		Serves: []string{"internal"}, Default: true,
	}}
}

func transformModelApp(t *testing.T, tr *oam.Transformer, comps []oam.Component, caps map[string]oam.CapabilityBinding) (*oam.PolicyResult, error) {
	t.Helper()
	app := &oam.Application{
		APIVersion: oam.SupportedAPIVersion, Kind: "Application",
		Metadata: oam.Metadata{Name: "shop", Namespace: "demo"},
		Spec:     oam.ApplicationSpec{Components: comps},
	}
	_, result, err := tr.TransformWithPolicy(app, oam.TransformContext{Namespace: "demo", Capabilities: caps, Classes: ingressClasses()})
	return result, err
}

func authoredBoundControl(props map[string]any) []oam.Component {
	return []oam.Component{{
		Name: "app", Type: webType,
		Properties: map[string]any{"image": "registry.example/app:1", "port": 8080},
		Traits:     []oam.Trait{{Type: boundType, Properties: props}},
	}}
}

// T1 and T2: the model's trait takes the binding's rendering and the capability is
// recorded as consumed, exactly as for the authored control.
func TestRule_ModelTraitResolvesItsCapability(t *testing.T) {
	trc, authored := boundTransformer(t)
	control, err := transformModelApp(t, trc, authoredBoundControl(map[string]any{"scope": "internal"}), boundCapabilities())
	if err != nil {
		t.Fatalf("authored control: %v", err)
	}

	tr, modelled := boundTransformer(t)
	registerModel(t, tr, modelHeader+boundModelParts)
	got, err := transformModelApp(t, tr, orders(), boundCapabilities())
	if err != nil {
		t.Fatalf("model trait: %v", err)
	}
	if authored.applied["owner"] != "platform" || modelled.applied["owner"] != "platform" {
		t.Fatalf("binding not merged: authored control got %v, model trait got %v", authored.applied, modelled.applied)
	}
	if want := []string{boundType + ".internal"}; !reflect.DeepEqual(control.ConsumedCapabilities, want) {
		t.Fatalf("authored control consumed %v, want %v", control.ConsumedCapabilities, want)
	}
	if !reflect.DeepEqual(got.ConsumedCapabilities, control.ConsumedCapabilities) {
		t.Fatalf("model trait consumed %v, want the authored control's %v", got.ConsumedCapabilities, control.ConsumedCapabilities)
	}
}

// T1b: with no binding in the profile the model's trait is refused, naming the component
// and the trait, as the authored control is.
func TestRule_ModelTraitWithoutBindingIsRefused(t *testing.T) {
	trc, _ := boundTransformer(t)
	_, err := transformModelApp(t, trc, authoredBoundControl(map[string]any{"scope": "internal"}), nil)
	if !errors.Is(err, oam.ErrMissingCapability) {
		t.Fatalf("authored control: want ErrMissingCapability, got %v", err)
	}

	tr, _ := boundTransformer(t)
	registerModel(t, tr, modelHeader+boundModelParts)
	_, err = transformModelApp(t, tr, orders(), nil)
	if !errors.Is(err, oam.ErrMissingCapability) {
		t.Fatalf("model trait: want ErrMissingCapability, got %v", err)
	}
	if !strings.Contains(err.Error(), boundType) {
		t.Errorf("refusal must name the trait, got: %v", err)
	}
}

// T3: a model that sets a platform-reserved field is refused, as the authored control is.
func TestRule_ModelTraitReservedValueIsRefused(t *testing.T) {
	trc, _ := boundTransformer(t)
	_, err := transformModelApp(t, trc, authoredBoundControl(map[string]any{"scope": "internal", "owner": "author"}), boundCapabilities())
	if !errors.Is(err, oam.ErrPlatformReserved) {
		t.Fatalf("authored control: want ErrPlatformReserved, got %v", err)
	}

	tr, _ := boundTransformer(t)
	registerModel(t, tr, modelHeader+boundModelReservedParts)
	_, err = transformModelApp(t, tr, orders(), boundCapabilities())
	if !errors.Is(err, oam.ErrPlatformReserved) {
		t.Fatalf("model trait: want ErrPlatformReserved, got %v", err)
	}
}
