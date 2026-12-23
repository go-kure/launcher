package jsonschema_test

import (
	"encoding/json"
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/jsonschema"
)

// bare is a handler that declares no schema.
type bare struct{}

func (bare) CanHandle(string) bool { return true }
func (bare) ToApplicationConfig(*oam.Component, string) (stack.ApplicationConfig, error) {
	return nil, nil
}

func TestTypeWithAndWithoutSchema(t *testing.T) {
	tr := oam.NewTransformer(nil, nil)
	tr.RegisterComponent("none", bare{})
	tr.RegisterComponent("empty", probe{})
	all, err := jsonschema.Types(tr)
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]map[string]any{
		// No declared schema: any key.
		"none": {"$schema": jsonschema.Dialect, "type": "object", jsonschema.KeyType: map[string]any{"name": "none"}},
		// A declared schema with no property: no key.
		"empty": {"$schema": jsonschema.Dialect, "type": "object", "additionalProperties": false, jsonschema.KeyType: map[string]any{"name": "empty"}},
	} {
		if got := all.Components[key]; !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %v, want %v", key, got, want)
		}
	}
}

func TestNumberKeepsItsText(t *testing.T) {
	out, err := jsonschema.Property(oam.PropertySchema{Type: oam.PropertyTypeInteger, Default: int64(math.MaxInt64)})
	if err != nil {
		t.Fatal(err)
	}
	if want := json.Number("9223372036854775807"); out["default"] != want {
		t.Errorf("default = %#v, want %#v", out["default"], want)
	}
}

// TestValueWithNoJSONForm pins the one error: a value a handler declares that
// JSON cannot hold, named by where it stands.
func TestValueWithNoJSONForm(t *testing.T) {
	cycle := map[string]any{}
	cycle["self"] = cycle
	for _, tc := range []struct {
		name, at string
		property oam.PropertySchema
	}{
		{"not a number", `property "p": default`, oam.PropertySchema{Default: math.NaN()}},
		{"a channel", `property "p": enum[0]`, oam.PropertySchema{Enum: []any{make(chan int)}}},
		{"a cycle, in an item", `property "p": items: default`, oam.PropertySchema{Items: &oam.PropertySchema{Default: cycle}}},
		{"in a condition", `property "p": requiredWhen`, oam.PropertySchema{RequiredWhen: &oam.RequiredWhen{Key: "q", Equals: math.Inf(1)}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := oam.NewTransformer(nil, nil)
			tr.RegisterComponent("broken", probe{properties: map[string]oam.PropertySchema{"p": tc.property}})
			_, err := jsonschema.Types(tr)
			if err == nil {
				t.Fatal("no error")
			}
			for _, part := range []string{`component "broken"`, tc.at} {
				if !strings.Contains(err.Error(), part) {
					t.Errorf("error %q does not name %q", err, part)
				}
			}
		})
	}
}
