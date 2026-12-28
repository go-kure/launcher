package model_test

import (
	"reflect"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/go-kure/launcher/pkg/oam/model"
)

// RefuseNullElements takes a node that nothing read before it, so it compares the keys of a
// string map by what they decode to.
func TestRefuseNullElementsRefusesTwoKeysOfOneString(t *testing.T) {
	var n yaml.Node
	if err := yaml.Unmarshal([]byte("{image: first, !!binary aW1hZ2U=: second}"), &n); err != nil {
		t.Fatal(err)
	}
	if err := model.RefuseNullElements(n.Content[0], reflect.TypeFor[map[string]string]()); err == nil {
		t.Error("two keys that decode to one string were accepted")
	}
}
