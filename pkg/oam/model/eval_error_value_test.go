package model

import (
	"strings"
	"testing"
)

// The failure of an evaluation names its reason and never a value of an input: a credential
// written in the wrong place would reach a log.
func TestEvaluationErrorQuotesNoInput(t *testing.T) {
	for _, tc := range []struct {
		name, expr, input, reason string
	}{
		{"a map key", "inputs.labels[inputs.image]", "sentinel", "no such key"},
		{"an index", "inputs.tags[int(inputs.image)]", "87654321", "index out of bounds"},
		{"a number", "int(inputs.image)", "sentinel", "invalid type conversion"},
		{"a time", "timestamp(inputs.image)", "sentinel", "invalid type conversion"},
		{"a pattern", "'a'.matches(inputs.image)", "sentinel(", "invalid regular expression"},
		{"an unknown failure", "math.bitShiftLeft(1, int(inputs.image)) == 0", "-87654321", "evaluation failed"},
		{"a quantity with no int form", "quantity(inputs.image).asInteger()", "1234567m", "asInteger: the quantity has no int form"},
		{"a time zone", "timestamp('2026-01-01T00:00:00Z').getHours(inputs.image)", "Sentinel/Zone", "a time zone name is not read"},
		{"a JSON name twice", "json.parse(inputs.image).hasValue()", `{"sentinel":1,"sentinel":2}`, "two members of one object have the same name"},
		{"a YAML key twice", "yaml.parse(inputs.image).hasValue()", "sentinel: 1\nsentinel: 2", "two map keys have the same text"},
		{"a YAML alias", "yaml.parse(inputs.image).hasValue()", "a: &sentinel 1\nb: *sentinel", "an alias is not allowed"},
		{"a YAML key with an anchor", "yaml.parse(inputs.image).hasValue()", "&a sentinel: 1", "has an anchor"},
		{"a YAML key with a tag", "yaml.parse(inputs.image).hasValue()", "!!str sentinel: 1", "has a tag"},
		{"a YAML null key", "yaml.parse(inputs.image).hasValue()", "null: sentinel", "a mapping key is null"},
		{"a YAML alias as a key", "yaml.parse(inputs.image).hasValue()", "a: &sentinel b\n*sentinel : 1", "is an alias"},
		{"a YAML number that is none", "yaml.parse(inputs.image).hasValue()", "a: !!float .inf", "is no number of a document"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := evalText(t, tc.expr, tc.input)
			if err == nil {
				t.Fatalf("%s gave %v, want a failure", tc.expr, got)
			}
			secret := "sentinel"
			switch tc.name {
			case "an index", "a quantity with no int form", "an unknown failure":
				secret = tc.input[:7]
			case "a time zone":
				secret = "Sentinel/Zone"
			case "a YAML number that is none":
				secret = ".inf"
			}
			if strings.Contains(err.Error(), secret) {
				t.Errorf("error = %q, want the input value left out", err)
			}
			for _, want := range []string{"spec.locals[0].expr", tc.reason} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error = %q, want %q in it", err, want)
				}
			}
		})
	}
}
