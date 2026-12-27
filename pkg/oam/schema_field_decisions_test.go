package oam

import (
	"reflect"
	"strings"
	"testing"
)

// TestPropertySchemaFields_OneKeyInBothForms: every field of PropertySchema that a
// document writes has one key, the same in YAML and in JSON, since the two forms
// publish one vocabulary. Whether an input accepts a key is recorded in
// pkg/oam/model (TestLoad_InputSchemaFieldDecisions).
func TestPropertySchemaFields_OneKeyInBothForms(t *testing.T) {
	typ := reflect.TypeOf(PropertySchema{})
	for i := range typ.NumField() {
		f := typ.Field(i)
		yamlKey, _, _ := strings.Cut(f.Tag.Get("yaml"), ",")
		jsonKey, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if yamlKey == "-" && jsonKey == "-" {
			continue // no document writes it
		}
		if yamlKey == "" || yamlKey != jsonKey {
			t.Errorf("PropertySchema.%s: yaml key %q and json key %q, want one non-empty key for both", f.Name, yamlKey, jsonKey)
		}
	}
}
