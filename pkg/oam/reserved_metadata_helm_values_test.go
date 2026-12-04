package oam_test

import (
	"errors"
	"testing"

	"github.com/go-kure/kure/pkg/stack"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/oam"
)

// valuesReleaseConfig generates one HelmRelease whose spec.values are values: a
// consumer's own config, which no built-in component writes.
type valuesReleaseConfig struct{ values map[string]any }

func (c *valuesReleaseConfig) Generate(*stack.Application) ([]*client.Object, error) {
	var obj client.Object = &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "helm.toolkit.fluxcd.io/v2",
		"kind":       "HelmRelease",
		"metadata":   map[string]any{"name": "release"},
		"spec":       map[string]any{"values": c.values},
	}}
	return []*client.Object{&obj}, nil
}

type valuesReleaseHandler struct{}

func (valuesReleaseHandler) CanHandle(string) bool { return true }

func (valuesReleaseHandler) ToApplicationConfig(component *oam.Component, _ string) (stack.ApplicationConfig, error) {
	values, _ := component.Properties["values"].(map[string]any)
	return &valuesReleaseConfig{values: values}, nil
}

// TestReservedMetadataKeys_AConsumerConfigsHelmValues: a HelmRelease a
// consumer's own handler generates is held to the reserved keys in its values
// (go-kure/launcher#1857), as one a built-in component generates is.
func TestReservedMetadataKeys_AConsumerConfigsHelmValues(t *testing.T) {
	generate := func(key string) error {
		tr := oam.NewTransformer(map[string]oam.ComponentHandler{"release": valuesReleaseHandler{}}, nil)
		cluster, err := tr.Transform(&oam.Application{
			APIVersion: oam.SupportedAPIVersion,
			Kind:       "Application",
			Metadata:   oam.Metadata{Name: "shop"},
			Spec: oam.ApplicationSpec{Components: []oam.Component{{
				Name: "web", Type: "release",
				Properties: map[string]any{"values": map[string]any{"podLabels": map[string]any{key: "a"}}},
			}}},
		}, oam.TransformContext{ReservedMetadataKeys: []string{"platform.example/"}})
		if err != nil {
			t.Fatalf("Transform: %v", err)
		}
		_, err = oam.GenerateApplications(cluster)
		return err
	}
	if err := generate("example.com/owner"); err != nil {
		t.Fatalf("with a key that is not reserved: %v", err)
	}
	err := generate("platform.example/zone")
	var got *oam.ReservedMetadataKeyError
	if !errors.As(err, &got) {
		t.Fatalf("err = %v, want a *oam.ReservedMetadataKeyError", err)
	}
	const want = `component "web": HelmRelease "release": Helm values key "platform.example/zone" (spec.values.podLabels) may not be set: ` +
		`the prefix "platform.example/" is reserved for the platform: oam: metadata key is reserved`
	if got.Error() != want {
		t.Errorf("refusal = %s\nwant      %s", got, want)
	}
}
