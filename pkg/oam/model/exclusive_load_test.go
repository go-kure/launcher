package model

import (
	"errors"
	"strings"
	"testing"
)

// These tests pin the load of `spec.exclusive` (go-kure/launcher#1759). The groups follow the
// rules of pkg/oam for a group of an input's properties, applied to the top-level inputs: at
// least two keys, every key a declared input, no key twice, no key Required. A group's own
// `required` is refused, because the engine enforces only at-most-one at a top level.

const exclusiveTwoInputs = "  inputs:\n    a: {type: string}\n    b: {type: string}\n    c: {type: string}\n"

func TestLoad_RefusesMalformedModelExclusiveGroups(t *testing.T) {
	cases := []struct {
		name  string
		block string
		path  string // the path the error must name
		want  string // the rule the error must state
	}{
		{"undeclared key", exclusiveTwoInputs + "  exclusive:\n    - keys: [a, missing]\n", "spec.exclusive", "not a declared property"},
		{"fewer than two keys", exclusiveTwoInputs + "  exclusive:\n    - keys: [a]\n", "spec.exclusive", "a group needs at least two"},
		{"no keys", exclusiveTwoInputs + "  exclusive:\n    - {}\n", "spec.exclusive", "a group needs at least two"},
		{"key listed twice across groups", exclusiveTwoInputs + "  exclusive:\n    - keys: [a, b]\n    - keys: [b, c]\n", "spec.exclusive", "twice"},
		{"key listed twice in one group", exclusiveTwoInputs + "  exclusive:\n    - keys: [a, a]\n", "spec.exclusive", "twice"},
		{"required input", "  inputs:\n    a: {type: string, required: true}\n    b: {type: string}\n  exclusive:\n    - keys: [a, b]\n", "spec.exclusive", "Required"},
		{"group is required", exclusiveTwoInputs + "  exclusive:\n    - keys: [a, b]\n      required: true\n", "spec.exclusive[0].required", "at most one"},
		{"a second group is required", exclusiveTwoInputs + "  exclusive:\n    - keys: [a, b]\n    - keys: [c, a]\n      required: true\n", "spec.exclusive[1].required", "at most one"},
		{"null group", exclusiveTwoInputs + "  exclusive:\n    - null\n", "spec.exclusive", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m, err := loadNoPanic(withInputs(t, tc.block))
			if err == nil {
				t.Fatalf("Load accepted the document: %+v", m)
			}
			if !errors.Is(err, ErrInvalid) {
				t.Fatalf("error %q does not wrap ErrInvalid", err)
			}
			if !strings.Contains(err.Error(), tc.path) {
				t.Fatalf("error %q does not name the path %q", err, tc.path)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not state %q", err, tc.want)
			}
		})
	}
}

func TestLoad_AcceptsWellFormedModelExclusiveGroups(t *testing.T) {
	block := exclusiveTwoInputs + "  exclusive:\n    - keys: [a, b]\n"
	m, err := loadNoPanic(withInputs(t, block))
	if err != nil {
		t.Fatalf("Load refused a well-formed group: %v", err)
	}
	if len(m.Spec.Exclusive) != 1 || len(m.Spec.Exclusive[0].Keys) != 2 {
		t.Fatalf("spec.exclusive = %+v, want one group of two keys", m.Spec.Exclusive)
	}
}
