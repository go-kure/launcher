package model

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

// optionalProps compiles celBase with props as the properties of its one entry
// and evaluates them with the input nick set to nick.
func optionalProps(t *testing.T, props map[string]any, nick any) (map[string]any, error) {
	t.Helper()
	m := celBase(t)
	m.Spec.Components[0].Properties = props
	c, err := Compile(m)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	s := stdScope()
	s.Inputs["nick"] = nick
	return c.evalMap("spec.components[0].properties", props, s)
}

// A property that is one hole may give an optional value: none is what an unset
// input gives, null, and a value is itself.
func TestOptionalValueAsAProperty(t *testing.T) {
	const unset = "inputs.nick == null ? optional.none() : optional.of("
	cases := []struct {
		name, of string
		want     any
	}{
		{"a mapping", "{'source': {'serverName': inputs.nick}}", map[string]any{"source": map[string]any{"serverName": "db"}}},
		{"a list", "[inputs.nick]", []any{"db"}},
		{"a string", "inputs.nick + '-x'", "db-x"},
		{"a number", "size(inputs.nick)", int64(2)},
		{"a bool", "inputs.nick != ''", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			expr := "${ " + unset + tc.of + ") }"
			props := map[string]any{"p": expr, "deep": map[string]any{"p": expr}, "list": []any{expr}}
			for nick, want := range map[any]any{"db": tc.want, nil: nil} {
				got, err := optionalProps(t, props, nick)
				if err != nil {
					t.Fatalf("nick %v: %v", nick, err)
				}
				expect := map[string]any{"p": want, "deep": map[string]any{"p": want}, "list": []any{want}}
				if !reflect.DeepEqual(got, expect) {
					t.Errorf("nick %v: got %#v, want %#v", nick, got, expect)
				}
			}
		})
	}
}

// Where CEL types a hole as dyn, the value decides: an optional one is unwrapped
// as any other is.
func TestOptionalValueOfTypeDyn(t *testing.T) {
	got, err := optionalProps(t, map[string]any{
		"of":   "${ [0, optional.of(inputs.nick)][1] }",
		"none": "${ [0, optional.none()][1] }",
	}, "db")
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]any{"of": "db", "none": nil}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %#v, want %#v", got, want)
	}
}

// The entry of a forEach, a trait of an entry and a carrier trait of a trait
// document take an optional value as a property does.
func TestOptionalValueInTraitsAndLoops(t *testing.T) {
	const expr = "${ inputs.nick == null ? optional.none() : optional.of(inputs.nick) }"
	m := celBase(t)
	m.Spec.Components[0].ForEach = &ForEach{As: "item", In: "${ [1] }"}
	m.Spec.Components[0].Properties = map[string]any{"p": expr}
	m.Spec.Components[0].Traits = []ComponentTrait{{Type: "expose.launcher.gokure.dev@v1", Properties: map[string]any{"p": expr}}}
	m.Spec.carrierTraits = []CarrierTrait{{ID: "c", Type: "x@v1", Properties: map[string]any{"p": expr}}}
	c, err := Compile(m)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	s := stdScope()
	s.Inputs["nick"] = "db"
	s.Loop = int64(1)
	for _, path := range []string{
		"spec.components[0].properties.p",
		"spec.components[0].traits[0].properties.p",
		"spec.carrierTraits[0].properties.p",
	} {
		got, _, err := c.Eval(path, s)
		if err != nil || got != "db" {
			t.Errorf("%s: got %#v, %v", path, got, err)
		}
	}
}

// Everywhere else the refusal stays, and says what to write.
func TestOptionalValueRefusedOutsideAProperty(t *testing.T) {
	const opt = "${ optional.of('a') }"
	const result, nested = "the result is an optional value", "inside a list or a map"
	cases := []struct {
		name, cause string
		set         func(m *Model)
	}{
		{"when", result, func(m *Model) { m.Spec.Components[0].When = "${ optional.of(true) }" }},
		{"forEach", result, func(m *Model) {
			m.Spec.Components[0].ForEach = &ForEach{As: "item", In: "${ optional.of([1]) }"}
		}},
		{"a local", result, func(m *Model) { m.Spec.Locals = []Local{{Name: "v", Expr: opt}} }},
		{"a name", result, func(m *Model) { m.Spec.Components[0].Name = opt }},
		{"an annotation", result, func(m *Model) { m.Spec.Components[0].Annotations = map[string]string{"a": opt} }},
		{"a check", result, func(m *Model) { m.Spec.Checks = []Check{{Expr: "${ optional.of(true) }", Message: "no"}} }},
		{"a trait's when", result, func(m *Model) {
			m.Spec.Components[0].Traits = []ComponentTrait{{Type: "x@v1", When: "${ optional.of(true) }"}}
		}},
		{"part of a text", result, func(m *Model) { m.Spec.Components[0].Properties = map[string]any{"p": "a-" + opt} }},
		{"inside a list", nested, func(m *Model) {
			m.Spec.Components[0].Properties = map[string]any{"p": "${ [optional.of('a')] }"}
		}},
		{"inside a map", nested, func(m *Model) {
			m.Spec.Components[0].Properties = map[string]any{"p": "${ {'a': optional.none()} }"}
		}},
		{"an optional of an optional", result, func(m *Model) {
			m.Spec.Components[0].Properties = map[string]any{"p": "${ optional.of(optional.of('a')) }"}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := celBase(t)
			tc.set(m)
			_, err := Compile(m)
			if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), tc.cause) {
				t.Fatalf("got %v, want %q", err, tc.cause)
			}
			if !strings.Contains(err.Error(), ".orValue(x)") {
				t.Errorf("%v does not say what to write", err)
			}
		})
	}
}

// CEL gives `c ? null : optional.of(x)` the type null, so the load would pass and
// only the build of whoever sets the input would fail.
func TestNullBesideAnOptionalValueIsRefused(t *testing.T) {
	const branch = "one branch of a condition gives null and the other an optional value"
	const words = "write optional.none() to leave the property out and optional.of({...}) for the value"
	exprs := map[string]string{
		"null first":          "inputs.nick == null ? null : optional.of(inputs.nick)",
		"null last":           "inputs.nick != null ? optional.of(inputs.nick) : null",
		"null and none":       "inputs.nick == null ? null : optional.none()",
		"none and null":       "inputs.nick == null ? optional.none() : null",
		"nested condition":    "inputs.nick == null ? null : (inputs.replicas > 1 ? optional.none() : optional.of('a'))",
		"nested null":         "inputs.nick == null ? (inputs.replicas > 1 ? null : optional.of('a')) : optional.of('b')",
		"through a bind":      "cel.bind(o, optional.of('a'), inputs.nick == null ? null : o)",
		"inside a map":        "{'k': inputs.nick == null ? null : optional.of('a')}",
		"a null by its type":  "inputs.nick == null ? [null][0] : optional.of('a')",
		"inside an of":        "optional.of(inputs.nick == null ? null : optional.of('a'))",
		"mapping in a branch": "inputs.nick == null ? null : optional.of({'a': inputs.nick})",
	}
	for name, expr := range exprs {
		t.Run(name, func(t *testing.T) {
			m := celBase(t)
			m.Spec.Components[0].Properties = map[string]any{"p": "${ " + expr + " }"}
			_, err := Compile(m)
			if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), branch+": "+words) {
				t.Fatalf("got %v", err)
			}
		})
	}
	t.Run("outside a property", func(t *testing.T) {
		m := oneValue(t, "${ inputs.nick == null ? null : optional.of('a') }")
		_, err := Compile(m)
		if err == nil || !strings.Contains(err.Error(), branch) || !strings.Contains(err.Error(), ".orValue(x)") {
			t.Fatalf("got %v", err)
		}
	})
}

// A value beside null has no type in CEL. In a property the refusal says how to
// leave the property out; elsewhere it is CEL's alone.
func TestNullBesideAValueSaysHowToLeaveOut(t *testing.T) {
	const hint = "to leave the property out, write optional.none() in place of null, and optional.of(x) for the value, as in optional.of({...}) for a mapping"
	for name, expr := range map[string]string{
		"null first": "inputs.nick == null ? null : {'source': {'serverName': inputs.nick}}",
		"null last":  "inputs.nick != null ? 'a' : null",
		"nested":     "inputs.nick == null ? null : (inputs.replicas > 1 ? {'a': 'b'} : {'a': 'c'})",
	} {
		t.Run(name, func(t *testing.T) {
			m := celBase(t)
			m.Spec.Components[0].Properties = map[string]any{"p": "${ " + expr + " }"}
			_, err := Compile(m)
			if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "_?_:_") || !strings.Contains(err.Error(), hint) {
				t.Fatalf("got %v", err)
			}
			_, err = Compile(oneValue(t, "${ "+expr+" }"))
			if err == nil || strings.Contains(err.Error(), "optional.none") {
				t.Fatalf("a local: got %v", err)
			}
		})
	}
	// A mismatch with no null in it keeps CEL's words alone.
	m := celBase(t)
	m.Spec.Components[0].Properties = map[string]any{"p": "${ inputs.nick == null ? 1 : 'a' }"}
	if _, err := Compile(m); err == nil || strings.Contains(err.Error(), "optional.none") {
		t.Fatalf("got %v", err)
	}
}

// What is inside an optional value counts for the size of a result.
func TestOptionalValueIsHeldToTheResultSize(t *testing.T) {
	const big = "lists.range(1000).map(i, lists.range(2000))"
	plain := map[string]any{"p": "${ " + big + " }"}
	wrapped := map[string]any{"p": "${ optional.of(" + big + ") }"}
	_, want := optionalProps(t, plain, nil)
	_, got := optionalProps(t, wrapped, nil)
	if !errors.Is(want, ErrCostLimit) || got == nil || got.Error() != want.Error() {
		t.Fatalf("got %v, want %v", got, want)
	}
}
