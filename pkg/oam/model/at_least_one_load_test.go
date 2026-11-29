package model

import (
	"errors"
	"strings"
	"testing"
)

// TestLoad_RefusesMalformedAtLeastOneGroups: an input's `atLeastOne` is held to the
// rules of pkg/oam at load, and spec has no key of that name (go-kure/launcher#1770).
func TestLoad_RefusesMalformedAtLeastOneGroups(t *testing.T) {
	for _, tc := range []struct{ name, block, path, want string }{
		{"undeclared key", groupInput("      atLeastOne:\n        - keys: [a, missing]\n"), "spec.inputs.cfg", "not a declared property"},
		{"fewer than two keys", groupInput("      atLeastOne:\n        - keys: [a]\n"), "spec.inputs.cfg", "a group needs at least two"},
		{"groups on a non-object node", "  inputs:\n    cfg:\n      type: string\n      atLeastOne:\n        - keys: [a, b]\n", "spec.inputs.cfg", "non-object node"},
		{"a null group", groupInput("      atLeastOne: [null]\n"), "spec.inputs.cfg.atLeastOne[0]", "is null"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := loadNoPanic(withInputs(t, tc.block))
			if !errors.Is(err, ErrInvalid) {
				t.Fatalf("error = %v, want it to wrap ErrInvalid", err)
			}
			for _, w := range []string{tc.path, tc.want} {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q does not contain %q", err, w)
				}
			}
		})
	}
	// The strict decode refuses the key at spec, as it refuses any unknown one.
	t.Run("a top-level group", func(t *testing.T) {
		_, err := loadNoPanic(withInputs(t, exclusiveTwoInputs+"  atLeastOne:\n    - keys: [a, b]\n"))
		if err == nil || !strings.Contains(err.Error(), "field atLeastOne not found in type model.Spec") {
			t.Fatalf("error = %v, want spec.atLeastOne refused as an unknown field", err)
		}
	})
}
