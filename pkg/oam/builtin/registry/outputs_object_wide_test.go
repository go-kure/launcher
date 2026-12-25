package registry_test

import (
	"fmt"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/registry"
)

// A package's component is asked for its outputs before its own traits are built,
// where those traits read them, and again with them (go-kure/launcher#2073). So no
// built-in type may answer otherwise for a trait that covers every object, which a
// lowering rule hands to each member it emits.
func TestOutputs_ObjectWideTraitsChangeNoOutput(t *testing.T) {
	traits := []oam.Trait{
		{Type: "metadata", Properties: map[string]any{"labels": map[string]any{"team": "a"}, "annotations": map[string]any{"note.example.com/a": "b"}}},
		{Type: "prune-protection", Properties: map[string]any{}},
		{Type: "force-replace", Properties: map[string]any{}},
	}
	for _, trait := range traits {
		if !oam.IsObjectWideTrait(trait.Type) {
			t.Fatalf("%q is no object-wide trait", trait.Type)
		}
	}
	// The types with more than their own object, with the properties that give
	// every output they declare.
	image := "ghcr.io/example/app:1"
	claim := []any{map[string]any{"name": "data", "type": "pvc", "size": "1Gi", "mountPath": "/data"}}
	full := map[string]struct {
		properties map[string]any
		outputs    int
	}{
		"webservice": {map[string]any{"image": image, "port": 8080, "volumes": claim}, 4},
		"worker":     {map[string]any{"image": image, "volumes": claim}, 3},
		"postgresql": {map[string]any{"version": "17", "storageSize": "1Gi", "backup": map[string]any{"objectStore": map[string]any{"destinationPath": "s3://bucket/path", "s3Credentials": map[string]any{"inheritFromIAMRole": true}}}}, 4},
	}
	answer := func(typ string, properties map[string]any, with []oam.Trait) (string, int, error) {
		outs, err := newTransformer().ComponentOutputs(&oam.Component{Name: "web", Type: typ, Properties: properties, Traits: with})
		return fmt.Sprintf("%+v %v", outs, err), len(outs), err
	}
	for typ := range registry.ComponentTypeIDs() {
		properties := full[typ].properties
		if properties == nil {
			properties = map[string]any{}
		}
		bare, n, err := answer(typ, properties, nil)
		if err != nil {
			// Two refusals that match show nothing about the outputs.
			t.Errorf("%s: %v; give it its smallest valid properties above", typ, err)
			continue
		}
		if want := full[typ].outputs; want != 0 && n != want {
			t.Errorf("%s: %d outputs, want %d: %s", typ, n, want, bare)
		}
		for _, trait := range traits {
			if got, _, _ := answer(typ, properties, []oam.Trait{trait}); got != bare {
				t.Errorf("%s with %s: %s, without: %s", typ, trait.Type, got, bare)
			}
		}
	}
}
