package model_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"

	"github.com/go-kure/kure/pkg/stack"

	"github.com/go-kure/launcher/pkg/oam"
)

// A trait a model writes on a part is resolved like an authored one: its class property
// takes the Cluster Profile's class, a missing class and a platform-reserved value are
// refused, and the resolution is recorded (go-kure/launcher#1562, go-kure/launcher#2074).
// Each case on boundTrait has an authored control that must behave the same.
//
// boundTrait cannot do without its class, so a profile that lists none refuses it.

// boundType is the name boundTrait is registered under, and boundIdentity the type
// identity a model writes for it.
const (
	boundType     = "bound"
	boundIdentity = "bound.acme.example@v1"

	storageKind = "storage.k8s.io/v1/StorageClass"
)

// boundTrait is a custom trait that requires a StorageClass class and holds one field for
// the platform. applied is the properties the last Apply received.
type boundTrait struct{ applied map[string]any }

func (*boundTrait) CanHandle(traitType string) bool { return traitType == boundType }

func (h *boundTrait) Apply(trait *oam.Trait, _ *stack.Application, _ *stack.Bundle) error {
	h.applied = trait.Properties
	return nil
}

func (*boundTrait) RequiredClass(map[string]any) string { return "class" }

func (*boundTrait) PropertySchema() map[string]oam.PropertySchema {
	return map[string]oam.PropertySchema{
		"class": {Type: oam.PropertyTypeClass, Of: []string{storageKind}, Description: "The StorageClass."},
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
            class: fast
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
            class: fast
            owner: author
`

// boundClasses is a profile's StorageClass classes, one that serves fast.
func boundClasses() []oam.ClusterClass {
	return []oam.ClusterClass{{Name: "platform-ssd", Type: storageKind, Serves: []string{"fast"}}}
}

// ingressClasses is a profile that lists one IngressClass, for expose.
func ingressClasses() []oam.ClusterClass {
	return []oam.ClusterClass{{
		Name: "internal", Type: "networking.k8s.io/v1/IngressClass",
		Serves: []string{"internal"}, Default: true,
	}}
}

// transformModelApp builds comps under ingressClasses and the classes given.
func transformModelApp(t *testing.T, tr *oam.Transformer, comps []oam.Component, classes []oam.ClusterClass) (*oam.PolicyResult, error) {
	t.Helper()
	app := &oam.Application{
		APIVersion: oam.SupportedAPIVersion, Kind: "Application",
		Metadata: oam.Metadata{Name: "shop", Namespace: "demo"},
		Spec:     oam.ApplicationSpec{Components: comps},
	}
	_, result, err := tr.TransformWithPolicy(app, oam.TransformContext{Namespace: "demo", Classes: append(ingressClasses(), classes...)})
	return result, err
}

func authoredBoundControl(props map[string]any) []oam.Component {
	return []oam.Component{{
		Name: "app", Type: webType,
		Properties: map[string]any{"image": "registry.example/app:1", "port": 8080},
		Traits:     []oam.Trait{{Type: boundType, Properties: props}},
	}}
}

// boundClass is the one class resolution of boundTrait in result.
func boundClass(t *testing.T, result *oam.PolicyResult) oam.ClassResolution {
	t.Helper()
	if len(result.Classes) != 1 {
		t.Fatalf("Classes = %+v, want one", result.Classes)
	}
	got := result.Classes[0]
	if got.Trait != boundType || got.Path != "class" || got.Alias != "fast" || got.Class != "platform-ssd" || got.Kind != storageKind {
		t.Fatalf("Classes = %+v, want the bound trait's fast resolved to platform-ssd", got)
	}
	return got
}

// T1 and T2: the model's trait takes the profile's class and the resolution is
// recorded, exactly as for the authored control.
func TestRule_ModelTraitResolvesItsClass(t *testing.T) {
	trc, authored := boundTransformer(t)
	control, err := transformModelApp(t, trc, authoredBoundControl(map[string]any{"class": "fast"}), boundClasses())
	if err != nil {
		t.Fatalf("authored control: %v", err)
	}

	tr, modelled := boundTransformer(t)
	registerModel(t, tr, modelHeader+boundModelParts)
	got, err := transformModelApp(t, tr, orders(), boundClasses())
	if err != nil {
		t.Fatalf("model trait: %v", err)
	}
	if authored.applied["class"] != "platform-ssd" || modelled.applied["class"] != "platform-ssd" {
		t.Fatalf("class not resolved: authored control got %v, model trait got %v", authored.applied, modelled.applied)
	}
	if want, have := boundClass(t, control).How, boundClass(t, got).How; have != want {
		t.Fatalf("model trait resolved %s, the authored control %s", have, want)
	}
}

// T1b: with no class in the profile the model's trait is refused, naming the component
// and the trait, as the authored control is.
func TestRule_ModelTraitWithoutClassIsRefused(t *testing.T) {
	trc, _ := boundTransformer(t)
	_, err := transformModelApp(t, trc, authoredBoundControl(map[string]any{"class": "fast"}), nil)
	if !errors.Is(err, oam.ErrMissingClass) {
		t.Fatalf("authored control: want ErrMissingClass, got %v", err)
	}

	tr, _ := boundTransformer(t)
	registerModel(t, tr, modelHeader+boundModelParts)
	_, err = transformModelApp(t, tr, orders(), nil)
	if !errors.Is(err, oam.ErrMissingClass) {
		t.Fatalf("model trait: want ErrMissingClass, got %v", err)
	}
	if !strings.Contains(err.Error(), boundType) {
		t.Errorf("refusal must name the trait, got: %v", err)
	}
}

// T3: a model that sets a platform-reserved field is refused, as the authored control is.
func TestRule_ModelTraitReservedValueIsRefused(t *testing.T) {
	trc, _ := boundTransformer(t)
	_, err := transformModelApp(t, trc, authoredBoundControl(map[string]any{"class": "fast", "owner": "author"}), boundClasses())
	if !errors.Is(err, oam.ErrPlatformReserved) {
		t.Fatalf("authored control: want ErrPlatformReserved, got %v", err)
	}

	tr, _ := boundTransformer(t)
	registerModel(t, tr, modelHeader+boundModelReservedParts)
	_, err = transformModelApp(t, tr, orders(), boundClasses())
	if !errors.Is(err, oam.ErrPlatformReserved) {
		t.Fatalf("model trait: want ErrPlatformReserved, got %v", err)
	}
}

// A built-in trait on a model's part takes a class end to end: the class's name is in
// the object the build writes and the resolution is in PolicyResult.Classes.
func TestRule_ModelPartTraitClassReachesTheObject(t *testing.T) {
	tr := expandTransformer(t)
	registerModel(t, tr, modelHeader+`
    - id: app
      name: app
      type: `+webType+`
      properties:
        image: registry.example/app:1
        port: 8080
      traits:
        - type: pvc.launcher.gokure.dev@v1
          properties:
            name: data
            size: 1Gi
            class: fast
`)
	cluster, result, err := tr.TransformWithPolicy(&oam.Application{
		APIVersion: oam.SupportedAPIVersion, Kind: "Application",
		Metadata: oam.Metadata{Name: "shop", Namespace: "demo"},
		Spec:     oam.ApplicationSpec{Components: orders()},
	}, oam.TransformContext{Namespace: "demo", Classes: boundClasses()})
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	apps, err := oam.GenerateApplications(cluster)
	if err != nil {
		t.Fatalf("GenerateApplications: %v", err)
	}
	var claimed []string
	for _, a := range apps {
		for _, o := range a.Objects {
			if claim, ok := (*o).(*corev1.PersistentVolumeClaim); ok && claim.Spec.StorageClassName != nil {
				claimed = append(claimed, *claim.Spec.StorageClassName)
			}
		}
	}
	if !slices.Equal(claimed, []string{"platform-ssd"}) {
		t.Errorf("claims take the StorageClasses %v, want platform-ssd", claimed)
	}
	if !slices.ContainsFunc(result.Classes, func(c oam.ClassResolution) bool {
		return c.Trait == "pvc" && c.Alias == "fast" && c.Class == "platform-ssd" && c.Kind == storageKind
	}) {
		t.Errorf("Classes = %+v, want the pvc trait's fast resolved to platform-ssd", result.Classes)
	}
}
