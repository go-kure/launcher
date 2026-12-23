package jsonschema_test

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"

	santhosh "github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/registry"
	"github.com/go-kure/launcher/pkg/oam/jsonschema"
	"github.com/go-kure/launcher/pkg/oam/shipped"
)

// registered returns a transformer with every builtin and shipped type on it.
func registered(t *testing.T) *oam.Transformer {
	t.Helper()
	tr := oam.NewTransformer(nil, nil)
	for name, h := range registry.ComponentHandlers() {
		tr.RegisterComponent(name, h)
	}
	for _, rule := range registry.ComponentLoweringRules() {
		tr.RegisterComponentLowering(rule)
	}
	for name, h := range registry.TraitHandlers() {
		tr.RegisterTrait(name, h)
	}
	for _, rule := range registry.TraitLoweringRules() {
		tr.RegisterTraitLowering(rule)
	}
	for name, h := range registry.PolicyHandlers() {
		tr.RegisterPolicy(name, h)
	}
	if err := registry.DeclareTypes(tr); err != nil {
		t.Fatal(err)
	}
	models, err := shipped.Models()
	if err != nil {
		t.Fatal(err)
	}
	if len(models) == 0 {
		t.Fatal("no shipped model")
	}
	if _, err := shipped.Load(tr); err != nil {
		t.Fatal(err)
	}
	return tr
}

// compile compiles a schema, which also checks it against the 2020-12 meta-schema.
func compile(t *testing.T, document map[string]any) *santhosh.Schema {
	t.Helper()
	compiler := santhosh.NewCompiler()
	if err := compiler.AddResource("mem:///schema.json", document); err != nil {
		t.Fatal(err)
	}
	schema, err := compiler.Compile("mem:///schema.json")
	if err != nil {
		t.Fatal(err)
	}
	return schema
}

// asRead returns v as the test library reads it from JSON.
func asRead(t *testing.T, v any) any {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	out, err := santhosh.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestEveryRegisteredType(t *testing.T) {
	tr := registered(t)
	all, err := jsonschema.Types(tr)
	if err != nil {
		t.Fatal(err)
	}
	of := map[oam.Position]map[string]map[string]any{
		oam.PositionComponent: all.Components,
		oam.PositionTrait:     all.Traits,
		oam.PositionPolicy:    all.Policies,
	}
	catalog := tr.TypeCatalog()
	if got := len(all.Components) + len(all.Traits) + len(all.Policies); got != len(catalog) {
		t.Errorf("got %d schemas for %d registered types", got, len(catalog))
	}
	for _, entry := range catalog {
		document, ok := of[entry.Position][entry.Key]
		if !ok {
			t.Errorf("%s %q has no schema", entry.Position, entry.Key)
			continue
		}
		t.Run(string(entry.Position)+"/"+entry.Key, func(t *testing.T) {
			compile(t, document)
			named, _ := document[jsonschema.KeyType].(map[string]any)
			if named["name"] != entry.QualifiedName {
				t.Errorf("%s = %v, want name %q", jsonschema.KeyType, named, entry.QualifiedName)
			}
		})
	}
}

// TestEveryDefaultPassesItsProperty holds each declared Default against the
// schema written for the property that declares it.
func TestEveryDefaultPassesItsProperty(t *testing.T) {
	declared := registered(t).HandlerSchemas()
	checked := 0
	var walk func(t *testing.T, path string, s oam.PropertySchema)
	walk = func(t *testing.T, path string, s oam.PropertySchema) {
		if s.Default != nil {
			checked++
			document, err := jsonschema.Property(s)
			if err != nil {
				t.Fatalf("%s: %v", path, err)
			}
			written, ok := document["default"]
			if !ok {
				t.Fatalf("%s: the schema has no default", path)
			}
			if want, got := asRead(t, s.Default), asRead(t, written); !reflect.DeepEqual(want, got) {
				t.Errorf("%s: default = %v, want %v", path, got, want)
			}
			if err := compile(t, document).Validate(asRead(t, written)); err != nil {
				t.Errorf("%s: default %v: %v", path, s.Default, err)
			}
		}
		for key, field := range s.Properties {
			walk(t, path+"."+key, field)
		}
		if s.Items != nil {
			walk(t, path+"[]", *s.Items)
		}
		if s.AdditionalPropertiesSchema != nil {
			walk(t, path+".*", *s.AdditionalPropertiesSchema)
		}
	}
	for position, types := range map[string]map[string]map[string]oam.PropertySchema{
		"component": declared.Components, "trait": declared.Traits, "policy": declared.Policies,
	} {
		for name, properties := range types {
			for key, property := range properties {
				walk(t, position+" "+name+": "+key, property)
			}
		}
	}
	if checked == 0 {
		t.Fatal("no Default was checked")
	}
}

// scribble changes every map and list under v.
func scribble(v any) {
	switch v := v.(type) {
	case map[string]any:
		for _, child := range v {
			scribble(child)
		}
		v["scribbled"] = true
	case []any:
		for i, child := range v {
			scribble(child)
			v[i] = "scribbled"
		}
	case map[string]map[string]any:
		for _, child := range v {
			scribble(child)
		}
		v["scribbled"] = map[string]any{}
	}
}

// plainOnly fails on any map or list a caller could not change as map[string]any
// or []any.
func plainOnly(t *testing.T, path string, v any) {
	t.Helper()
	switch v := v.(type) {
	case map[string]any:
		for key, child := range v {
			plainOnly(t, path+"."+key, child)
		}
	case []any:
		for _, child := range v {
			plainOnly(t, path+"[]", child)
		}
	case nil, bool, string, int, json.Number:
	default:
		t.Errorf("%s holds a %s", path, reflect.TypeOf(v))
	}
}

// TestDeclarationIsNotShared changes a result and reads the declaration it came
// from: a handler that builds its declaration on each call would hide the sharing
// from a comparison of two results.
func TestDeclarationIsNotShared(t *testing.T) {
	list, object := []any{"a"}, map[string]any{"k": []any{"v"}}
	paths := map[string]string{"p": "gate"}
	values := map[string]map[string]string{"p": {"v": "gate"}}
	bounded := []oam.RefusalClass{"other"}
	enum := []any{list}
	tr := oam.NewTransformer(nil, nil)
	tr.RegisterComponent("probe", probe{properties: map[string]oam.PropertySchema{
		"l": {Type: oam.PropertyTypeArray, Default: list, Enum: enum},
		"o": {
			Type: oam.PropertyTypeObject, Default: object, GatedPaths: paths,
			ValueGatedPaths: values, ValueGates: paths, BoundedBy: bounded,
		},
	}})
	all, err := jsonschema.Types(tr)
	if err != nil {
		t.Fatal(err)
	}
	// A map or list of the declaration's own type is one scribble passes over.
	for key, document := range all.Components {
		plainOnly(t, key, document)
	}
	scribble(all.Components)
	for name, pair := range map[string][2]any{
		"enum":              {enum, []any{[]any{"a"}}},
		"default list":      {list, []any{"a"}},
		"default object":    {object, map[string]any{"k": []any{"v"}}},
		"gated paths":       {paths, map[string]string{"p": "gate"}},
		"value gated paths": {values, map[string]map[string]string{"p": {"v": "gate"}}},
		"bounded by":        {bounded, []oam.RefusalClass{"other"}},
	} {
		if !reflect.DeepEqual(pair[0], pair[1]) {
			t.Errorf("changing a result changed the declared %s: %v", name, pair[0])
		}
	}
}

// TestResultIsTheCallers changes a whole result and converts again: nothing in it
// is shared with another result.
func TestResultIsTheCallers(t *testing.T) {
	tr := registered(t)
	convert := func() jsonschema.TypeSchemas {
		out, err := jsonschema.Types(tr)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	// Compared as bytes taken before the change: a map two results share would
	// change in both and still compare equal.
	text := func(result jsonschema.TypeSchemas) string {
		data, err := json.Marshal(result)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	earlier, got := convert(), convert()
	want := text(earlier)
	for _, types := range []map[string]map[string]any{got.Components, got.Traits, got.Policies} {
		for name, document := range types {
			plainOnly(t, name, document)
		}
		scribble(types)
	}
	if text(earlier) != want {
		t.Error("changing a result changed an earlier one")
	}
	if text(convert()) != want {
		t.Error("changing a result changed a later one")
	}
}
