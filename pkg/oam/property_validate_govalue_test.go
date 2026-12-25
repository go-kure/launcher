package oam

import (
	"encoding/json"
	"math"
	"reflect"
	"strings"
	"testing"
)

// Go bytes are left to the decode, which writes them as base64 text, under a
// string with no fixed set, and so under a union that lists string.
func TestValidatePropertyValue_GoValueBytes(t *testing.T) {
	union := []PropertyType{PropertyTypeInteger, PropertyTypeString}
	for name, tc := range map[string]struct {
		node    PropertySchema
		refused bool
	}{
		"a string":                     {PropertySchema{Type: PropertyTypeString, GoValue: true}, false},
		"a union with string":          {PropertySchema{Types: union, GoValue: true}, false},
		"a union without string":       {PropertySchema{Types: []PropertyType{PropertyTypeInteger, PropertyTypeBoolean}, GoValue: true}, true},
		"a union with a fixed set":     {PropertySchema{Types: union, Enum: []any{"web"}, GoValue: true}, true},
		"a union read from a document": {PropertySchema{Types: union}, true},
	} {
		t.Run(name, func(t *testing.T) {
			value := []byte("web")
			got, err := validatePropertyValue(tc.node, value, "p")
			switch {
			case tc.refused && err == nil:
				t.Error("accepted")
			case !tc.refused && err != nil:
				t.Errorf("refused: %v", err)
			case !tc.refused && !reflect.DeepEqual(got, value):
				t.Errorf("got %#v, want it as written", got)
			}
		})
	}
}

// An unsigned value above the largest int is left to the decode on a GoValue
// integer node, and refused on any other.
func TestValidatePropertyValue_GoValueUnsigned(t *testing.T) {
	big := uint64(math.MaxInt64) + 1
	got, err := validatePropertyValue(PropertySchema{Type: PropertyTypeInteger, GoValue: true}, big, "p")
	if err != nil || got != any(big) {
		t.Errorf("a GoValue node: got %#v, %v, want it as written", got, err)
	}
	if _, err := validatePropertyValue(PropertySchema{Type: PropertyTypeInteger}, big, "p"); err == nil {
		t.Error("another node accepts it")
	}
}

// A GoValue node takes a Go struct or pointer as written and holds a value read
// from a document to its schema as any other node does (go-kure/launcher#1946).
func TestValidatePropertyValue_GoValue(t *testing.T) {
	type spec struct{ Name string }
	node := PropertySchema{
		Type: PropertyTypeObject, AdditionalProperties: true, GoValue: true,
		Properties: map[string]PropertySchema{"name": {Type: PropertyTypeString, GoValue: true}},
	}
	text := "web"
	for name, value := range map[string]any{
		"a struct":                spec{Name: "web"},
		"a pointer to a struct":   &spec{Name: "web"},
		"a pointer below a map":   map[string]any{"name": &text},
		"a raw message":           json.RawMessage(`{"name": "web"}`),
		"a number below a map":    map[string]any{"name": json.Number("1")},
		"a document value":        map[string]any{"name": "web"},
		"an undeclared key stays": map[string]any{"other": 1},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := validatePropertyValue(node, value, "p")
			if err != nil {
				t.Fatalf("refused: %v", err)
			}
			if !reflect.DeepEqual(got, value) {
				t.Errorf("got %#v, want it as written", got)
			}
		})
	}
	for name, value := range map[string]any{"a wrong scalar": 1, "a wrong field": map[string]any{"name": 1}} {
		t.Run(name, func(t *testing.T) {
			if _, err := validatePropertyValue(node, value, "p"); err == nil {
				t.Error("accepted")
			}
		})
	}
	// A declared key in another letter case is held to that key's schema
	// (go-kure/launcher#2044).
	t.Run("a wrong field in another case", func(t *testing.T) {
		_, err := validatePropertyValue(node, map[string]any{"Name": 1}, "p")
		if err == nil || !strings.Contains(err.Error(), "p.Name: expected string") {
			t.Errorf("got %v, want p.Name refused as no string", err)
		}
	})
	node.GoValue = false
	if _, err := validatePropertyValue(node, spec{}, "p"); err == nil {
		t.Error("a node without GoValue took a struct")
	}
}
