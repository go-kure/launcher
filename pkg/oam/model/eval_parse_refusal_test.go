package model

import (
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/errors"
)

// A YAML text that holds something refused gives the error wherever it stands, so that
// .orValue never stands in for it. "No value" is only for a text that holds nothing refused.
func TestRefusedYAMLWherever(t *testing.T) {
	const anchor = "a: &k foo\n"
	for name, text := range map[string]string{
		"alias as a key":                anchor + "? *k\n: v",
		"alias in a complex key":        anchor + "? [*k]\n: v",
		"alias after a complex key":     anchor + "? [1]\n: v\nb: *k",
		"merge key as a key":            "<<: {z: 1}",
		"merge key in a complex key":    "? {<<: {z: 1}}\n: v",
		"merge key after a complex key": "? [1]\n: v\n<<: {z: 1}",
		"double key as a key":           "d: 1\nd: 2",
		"double key in a complex key":   "? {d: 1, d: 2}\n: v",
		"double key after complex key":  "? [1]\n: v\nd: 1\nd: 2",
		"double key in a later value":   "? [1]\n: v\nb: {d: 1, d: 2}",
		".inf as a key":                 "x: 1\n.inf: 2",
		".inf in a complex key":         "? [.inf]\n: v",
		".inf after a complex key":      "? [1]\n: v\nb: .inf",
		"!!binary as a key":             "!!binary /w==: 1",
		"!!binary in a complex key":     "? [!!binary /w==]\n: v",
		"!!binary after a complex key":  "? [1]\n: v\nb: !!binary /w==",
		".inf in a second document":     "a: 1\n---\nb: .inf",
		"alias in a second document":    "a: 1\n---\nb: &k 1\nc: *k",
	} {
		t.Run(name, func(t *testing.T) {
			got, err := evalText(t, "yaml.parse(inputs.image).orValue({}).size()", text)
			if err == nil || errors.Is(err, ErrCostLimit) {
				t.Errorf("%q: got %v, %v, want the refusal", text, got, err)
			}
		})
	}
	for _, text := range []string{"? [1]\n: v", "? {a: 1}\n: v\nb: 2", "a: 1\n---\nb: 2"} {
		got, err := evalText(t, "yaml.parse(inputs.image).hasValue()", text)
		if err != nil || got != false {
			t.Errorf("%q: got %v, %v, want no value", text, got, err)
		}
	}
}

// cel-go reads a null as an empty list or map where a type is given. A text that is null has no
// value of such a type. Below the top a null stays a null.
func TestTypedParseOfNull(t *testing.T) {
	for _, expr := range []string{
		"json.parse('null', list).hasValue()",
		"json.parse(' null ', map).hasValue()",
		"yaml.parse('null', list).hasValue()",
		"yaml.parse('~', map).hasValue()",
		"yaml.parse('--- null', list).hasValue()",
	} {
		got, err := evalText(t, expr, "")
		if err != nil || got != false {
			t.Errorf("%s: got %v, %v, want false", expr, got, err)
		}
	}
	// a YAML text with no document has no value, with a type and without one
	for _, text := range []string{"", " ", "# a comment", "\n\n"} {
		for _, expr := range []string{
			"yaml.parse(inputs.image, list).hasValue()",
			"yaml.parse(inputs.image, map).hasValue()",
			"yaml.parse(inputs.image).hasValue()",
		} {
			got, err := evalText(t, expr, text)
			if err != nil || got != false {
				t.Errorf("%s of %q: got %v, %v, want false", expr, text, got, err)
			}
		}
	}
	for _, expr := range []string{
		"json.parse('null').value() == null",
		"json.parse('[null]', list).value() == [null]",
		"yaml.parse('[null]', list).value() == [null]",
		"json.parse('{\"a\":null}', map).value().a == null",
		"yaml.parse('a: null', map).value().a == null",
		"json.parse('[]', list).value() == []",
		"yaml.parse('{}', map).value() == {}",
	} {
		got, err := evalText(t, expr, "")
		if err != nil || got != true {
			t.Errorf("%s: got %v, %v, want true", expr, got, err)
		}
	}
}

// A map with a key that is no string is refused with one error, also where the size limit is
// nearly spent and the keys are read in Go map order.
func TestMixedKeyMapNamesOneError(t *testing.T) {
	s := stdScope()
	s.Inputs["image"] = strings.Repeat("a", maxResultElements-3)
	p := mustCompile(t, oneValue(t, "${[bytes(inputs.image), {'s': 1, 1: 2}]}"))
	for range 40 {
		_, _, err := p.Eval("spec.locals[0].expr", s)
		if err == nil || !strings.Contains(err.Error(), "map keys must be strings") {
			t.Fatalf("got %v, want the key error", err)
		}
	}
}
