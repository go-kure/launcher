package jsonschema_test

import (
	"encoding/json"
	"math"
	"reflect"
	"slices"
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

// bareTrait is a trait handler that declares no schema.
type bareTrait struct{ bare }

func (bareTrait) Apply(*oam.Trait, *stack.Application, *stack.Bundle) error { return nil }

// TestOpenTraitTakesAnyScope pins the other side of `scope`: a trait with no
// declared schema is an open object, and launcher still reads `scope` as a string.
func TestOpenTraitTakesAnyScope(t *testing.T) {
	written := map[string]any{"scope": 3}
	if _, err := oam.ValidateTraitProperties(bareTrait{}, written); err == nil {
		t.Fatal("validator accepts a scope that is no string")
	}
	tr := oam.NewTransformer(nil, nil)
	tr.RegisterTrait("open", bareTrait{})
	all, err := jsonschema.Types(tr)
	if err != nil {
		t.Fatal(err)
	}
	if err := compile(t, all.Traits["open"]).Validate(asRead(t, written)); err != nil {
		t.Errorf("schema refuses it: %v", err)
	}
	// A string, or null, passes both: the difference is in neither.
	for _, scope := range []any{"public", nil} {
		written := map[string]any{"scope": scope}
		if _, err := oam.ValidateTraitProperties(bareTrait{}, written); err != nil {
			t.Errorf("validator refuses scope %v: %v", scope, err)
		}
		if err := compile(t, all.Traits["open"]).Validate(asRead(t, written)); err != nil {
			t.Errorf("schema refuses scope %v: %v", scope, err)
		}
	}
}

// TestComponentRefIsPublished pins the key of a string that names a component,
// on the items of an array as on any node (go-kure/launcher#2167).
func TestComponentRefIsPublished(t *testing.T) {
	got, err := jsonschema.Property(oam.PropertySchema{
		Type:  oam.PropertyTypeArray,
		Items: &oam.PropertySchema{Type: oam.PropertyTypeString, ComponentRef: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"type": "array", "items": map[string]any{"type": "string", jsonschema.KeyComponentRef: true}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// TestClassProperty pins how a class property is published: a string, the
// aliases of its kinds as enum, and the kinds under KeyOf. The enum is held to
// the vocabulary table, so an alias added there and missing here fails.
func TestClassProperty(t *testing.T) {
	const kind = "storage.k8s.io/v1/StorageClass"
	got, err := jsonschema.Property(oam.PropertySchema{Type: oam.PropertyTypeClass, Of: []string{kind}})
	if err != nil {
		t.Fatal(err)
	}
	var aliases []any
	for _, a := range oam.ClassAliases() {
		if slices.Contains(a.APIKinds, kind) {
			aliases = append(aliases, a.Name)
		}
	}
	if len(aliases) == 0 {
		t.Fatal("the vocabulary names no StorageClass alias")
	}
	want := map[string]any{"type": "string", "enum": aliases, jsonschema.KeyOf: []any{kind}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// TestClassPropertyRefusesAWrongOf: a class property the engine takes no value
// for is not published as one with no aliases, or with those of a part of it.
func TestClassPropertyRefusesAWrongOf(t *testing.T) {
	const storage = "storage.k8s.io/v1/StorageClass"
	for name, of := range map[string][]string{
		"without `of`":  nil,
		"no class type": {storage, "apps/v1/Deployment"},
		"property set":  {storage, "gateway.networking.k8s.io/v1/Gateway"},
	} {
		_, err := jsonschema.Property(oam.PropertySchema{Type: oam.PropertyTypeClass, Of: of})
		if err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("of %v: err = %v, want a refusal that says %q", of, err, name)
		}
	}
}

// TestTypeAndTypesTogether pins the refusal of a declaration that holds both:
// writing one of them would drop the other.
func TestTypeAndTypesTogether(t *testing.T) {
	_, err := jsonschema.Property(oam.PropertySchema{
		Type:  oam.PropertyTypeString,
		Types: []oam.PropertyType{oam.PropertyTypeInteger, oam.PropertyTypeBoolean},
	})
	if err == nil || !strings.Contains(err.Error(), "both type") {
		t.Errorf("error = %v, want a refusal of both type and types", err)
	}
}

// TestValueWithNoJSONForm pins a value a handler declares that JSON cannot hold,
// named by where it stands.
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
