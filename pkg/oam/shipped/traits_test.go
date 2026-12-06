package shipped

import (
	"testing"
	"testing/fstest"

	"github.com/go-kure/launcher/pkg/oam/model"
)

// These tests pin the route a shipped `kind: Trait` document takes (go-kure/launcher#1923).
// No trait ships yet, so the route is exercised with a trait of the test's own.

const shippedTrait = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Trait
metadata:
  name: stamp.acme.example
  version: v1
spec:
  celEnv: "1"
  supports: ["*"]
  carrierTraits:
    - id: stamp
      type: metadata.launcher.gokure.dev@v1
      properties:
        labels:
          tier: web
`

const shippedTraitIdentity = "stamp.acme.example@v1"

func TestLoadFS_Traits(t *testing.T) {
	tr := builtinTransformer(t)
	set, err := LoadFS(tr, fstest.MapFS{}, fstest.MapFS{}, fstest.MapFS{"stamp.yaml": {Data: []byte(shippedTrait)}})
	if err != nil {
		t.Fatalf("LoadFS: %v", err)
	}
	if _, err := tr.ResolveTraitType(shippedTraitIdentity); err != nil {
		t.Errorf("the shipped trait is not declared: %v", err)
	}
	loaded, err := model.LoadTrait([]byte(shippedTrait))
	if err != nil {
		t.Fatal(err)
	}
	wantError(t, set.Clash("", loaded.Identity()), "is shipped by launcher", "trait stamp.yaml")
}

// A trait that does not load, and one that names a type nobody declares, each refuse the load
// whole, naming the file.
func TestLoadFS_TraitRefusals(t *testing.T) {
	t.Run("bad trait", func(t *testing.T) {
		_, err := LoadFS(builtinTransformer(t), fstest.MapFS{}, fstest.MapFS{}, fstest.MapFS{"bad.yaml": {Data: []byte("kind: Trait\n")}})
		wantError(t, err, `shipped trait "bad.yaml"`)
	})
	t.Run("trait naming an undeclared type", func(t *testing.T) {
		_, err := LoadFS(registeredTransformer(), fstest.MapFS{}, fstest.MapFS{}, fstest.MapFS{"stamp.yaml": {Data: []byte(shippedTrait)}})
		wantError(t, err, `shipped trait "stamp.yaml"`, "metadata.launcher.gokure.dev@v1")
	})
}

// No trait ships: Load registers none, and Traits lists none.
func TestTraits_NoneShippedAndLoadIsUnchanged(t *testing.T) {
	traits, err := Traits()
	if err != nil {
		t.Fatalf("Traits: %v", err)
	}
	if len(traits) != 0 {
		t.Errorf("Traits lists %d traits, want none", len(traits))
	}
	if _, err := Load(builtinTransformer(t)); err != nil {
		t.Fatalf("Load: %v", err)
	}
}
