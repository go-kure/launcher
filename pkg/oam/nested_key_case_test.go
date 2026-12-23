package oam

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

// On a node derived from a Go API type (GoValue, open) a declared key written in
// another letter case is held to that key's schema, as the decode reads it
// (go-kure/launcher#2044).

// apiNode is an object node as one derived from an API type is published.
func apiNode(props map[string]PropertySchema) PropertySchema {
	return PropertySchema{Type: PropertyTypeObject, AdditionalProperties: true, GoValue: true, Properties: props}
}

func nestedCaseSchema() map[string]PropertySchema {
	str := PropertySchema{Type: PropertyTypeString}
	mode := PropertySchema{Type: PropertyTypeString, Enum: []any{"on", "off"}}
	reserved := PropertySchema{Type: PropertyTypeString, PlatformReserved: true}

	o := apiNode(map[string]PropertySchema{
		"name":     {Type: PropertyTypeString, Required: true},
		"type":     {Type: PropertyTypeString, Enum: []any{"csi", "emptyDir"}},
		"csi":      {Type: PropertyTypeString, RequiredWhen: &RequiredWhen{Key: "type", Equals: "csi"}},
		"a":        str,
		"b":        str,
		"in":       apiNode(map[string]PropertySchema{"mode": mode}),
		"gated":    {Type: PropertyTypeString, Gate: "ContainerRestartRules"},
		"reserved": reserved,
	})
	o.Exclusive = []ExclusiveGroup{{Keys: []string{"a", "b"}}}
	q := apiNode(map[string]PropertySchema{"c": str, "d": str})
	q.AtLeastOne = []AtLeastOneGroup{{Keys: []string{"c", "d"}}}
	item := apiNode(map[string]PropertySchema{"mode": mode})

	limits := apiNode(map[string]PropertySchema{"cpu": {Type: PropertyTypeInteger}})
	limits.AdditionalPropertiesSchema = &str
	closed := apiNode(map[string]PropertySchema{"mode": mode})
	closed.AdditionalProperties = false
	plain := apiNode(map[string]PropertySchema{"mode": mode, "reserved": reserved})
	plain.GoValue = false

	return map[string]PropertySchema{
		"o": o, "q": q, "list": {Type: PropertyTypeArray, Items: &item},
		"limits": limits, "closed": closed, "plain": plain,
	}
}

func TestNestedKeyCase_HeldToTheDeclaredKey(t *testing.T) {
	for name, tc := range map[string]struct {
		props map[string]any
		want  string
	}{
		"a value outside the fixed set": {
			map[string]any{"o": map[string]any{"name": "x", "Type": "nope"}},
			"properties.o.Type: value nope not in allowed set",
		},
		"a value of another type": {
			map[string]any{"o": map[string]any{"name": "x", "TYPE": true}},
			"properties.o.TYPE: expected string",
		},
		"under a list": {
			map[string]any{"list": []any{map[string]any{"Mode": "nope"}}},
			"properties.list[0].Mode: value nope",
		},
		"under a key in another case": {
			map[string]any{"o": map[string]any{"name": "x", "In": map[string]any{"Mode": "nope"}}},
			"properties.o.In.Mode: value nope",
		},
		"a conditional key": {
			map[string]any{"o": map[string]any{"name": "x", "Type": "csi"}},
			`"csi" is required when "type" is "csi"`,
		},
		"two members of an exclusive group": {
			map[string]any{"o": map[string]any{"name": "x", "A": "1", "b": "2"}},
			`"a" and "b" are mutually exclusive`,
		},
		"no member of an at-least-one group": {
			map[string]any{"q": map[string]any{"e": "1"}},
			`at least one of "c" and "d" is required`,
		},
		"a required key that is null": {
			map[string]any{"o": map[string]any{"Name": nil}},
			`"name" is required`,
		},
		"a wrong value beside the exact spelling": {
			map[string]any{"o": map[string]any{"name": "x", "type": "emptyDir", "Type": "nope"}},
			"properties.o.Type: value nope",
		},
		"the top level": {
			map[string]any{"O": map[string]any{}},
			`unsupported field "O"`,
		},
		"a closed node": {
			map[string]any{"closed": map[string]any{"Mode": "on"}},
			`unsupported field "Mode"`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			err := validateProperties(nestedCaseSchema(), tc.props, "properties")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got %v, want an error holding %q", err, tc.want)
			}
		})
	}
}

// What is accepted is accepted as written: the check reads a key in another case on
// a copy, so no key is renamed and no null is removed under it.
func TestNestedKeyCase_AcceptedAndLeftAsWritten(t *testing.T) {
	for name, props := range map[string]func() map[string]any{
		"a required key": func() map[string]any {
			return map[string]any{"o": map[string]any{"Name": "x"}}
		},
		"a required key beside its null": func() map[string]any {
			return map[string]any{"o": map[string]any{"Name": "x", "NAME": nil}}
		},
		"a conditional key and a group member": func() map[string]any {
			return map[string]any{"o": map[string]any{"name": "x", "Type": "csi", "CSI": "d"}, "q": map[string]any{"C": "1"}}
		},
		"a null": func() map[string]any {
			return map[string]any{"o": map[string]any{"name": "x", "Type": nil, "In": map[string]any{"mode": nil}}}
		},
		"a map key that only resembles a declared one": func() map[string]any {
			return map[string]any{"limits": map[string]any{"CPU": "many"}}
		},
		"an open node not derived from an API type": func() map[string]any {
			return map[string]any{"plain": map[string]any{"Mode": "nope"}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			got := props()
			if err := validateProperties(nestedCaseSchema(), got, "properties"); err != nil {
				t.Fatalf("refused: %v", err)
			}
			if want := props(); !reflect.DeepEqual(got, want) {
				t.Errorf("got %#v, want it as written: %#v", got, want)
			}
		})
	}
}

// Of several spellings a non-null value under the declared one sets the key, and
// else the first non-null one in sorted order.
func TestNestedKeyCase_WhichSpellingSetsTheKey(t *testing.T) {
	// The declared spelling's null is stripped as before; the other value sets
	// the required key.
	props := map[string]any{"o": map[string]any{"name": nil, "Name": "x"}}
	if err := validateProperties(nestedCaseSchema(), props, "properties"); err != nil {
		t.Fatalf("refused: %v", err)
	}
	if want := map[string]any{"o": map[string]any{"Name": "x"}}; !reflect.DeepEqual(props, want) {
		t.Errorf("got %#v, want %#v", props, want)
	}
	merged := map[string]any{"o": map[string]any{"name": nil, "Name": "x"}}
	if err := checkNestedRequired(nestedCaseSchema(), keyGroups{}, merged, "properties", ""); err != nil {
		t.Errorf("after a merge: %v", err)
	}
	// A value under the declared spelling wins: "csi" is not required.
	props = map[string]any{"o": map[string]any{"name": "x", "type": "emptyDir", "TYPE": "csi"}}
	if err := validateProperties(nestedCaseSchema(), props, "properties"); err != nil {
		t.Errorf("refused: %v", err)
	}
	// "TYPE" is null, so "Type" is the first that sets the key.
	props = map[string]any{"o": map[string]any{"name": "x", "TYPE": nil, "Type": "csi", "tYpe": "emptyDir"}}
	err := validateProperties(nestedCaseSchema(), props, "properties")
	if err == nil || !strings.Contains(err.Error(), `"csi" is required`) {
		t.Errorf("got %v, want the conditional key required", err)
	}
}

// A key that two declared names match is held to neither: the decode picks by the
// type's field order.
func TestNestedKeyCase_TwoNamesMatch(t *testing.T) {
	schema := map[string]PropertySchema{"o": apiNode(map[string]PropertySchema{
		"foo": {Type: PropertyTypeString},
		"Foo": {Type: PropertyTypeInteger},
	})}
	props := map[string]any{"o": map[string]any{"FOO": "x"}}
	if err := validateProperties(schema, props, "properties"); err != nil {
		t.Errorf("refused: %v", err)
	}
}

// Required is read the same way after a capability merge.
func TestNestedKeyCase_RequiredAfterAMerge(t *testing.T) {
	schema := nestedCaseSchema()
	if err := checkNestedRequired(schema, keyGroups{}, map[string]any{"o": map[string]any{"Name": "x"}}, "properties", ""); err != nil {
		t.Errorf("refused: %v", err)
	}
	err := checkNestedRequired(schema, keyGroups{}, map[string]any{"o": map[string]any{"name": "x", "Type": "csi"}}, "properties", "")
	if err == nil || !strings.Contains(err.Error(), `"csi" is required`) {
		t.Errorf("got %v, want the conditional key required", err)
	}
}

// A reservation holds on every open object, derived from an API type or not.
func TestNestedKeyCase_PlatformReserved(t *testing.T) {
	for _, node := range []string{"o", "plain"} {
		props := map[string]any{node: map[string]any{"Reserved": "v"}}
		err := enforcePlatformReserved(nestedCaseSchema(), props, nil, "properties", PropertyError{})
		if !errors.Is(err, ErrPlatformReserved) {
			t.Errorf("%s: got %v, want ErrPlatformReserved", node, err)
		}
	}
}

func TestNestedKeyCase_Gated(t *testing.T) {
	below := gateTarget{version: KubernetesVersion{Major: 1, Minor: 34}}
	props := map[string]any{"o": map[string]any{"Gated": "v"}}
	err := checkGatedProperties(nestedCaseSchema(), nil, false, props, "properties", below)
	if err == nil || !strings.Contains(err.Error(), "properties.o.Gated") {
		t.Errorf("got %v, want the gated field refused at its authored path", err)
	}
}
