package components

import (
	"testing"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam/builtin"
)

// TestRefuseUncarriedSpecValues_PathBelowAnEmptyKey: an empty map key is a step
// like any other, so two spellings of one field below one print with that step
// (".x"), never as the pair at the top ("x"), and a key that holds a dot keeps
// the dot the empty step leaves, below a field as well. The first four rows
// are the pair compareCarriedIn finds in what the encoding kept. The next is a
// control, whose pair compareCarriedIn finds itself among the keys the encoding
// lacks. The rest are the pair foldedDuplicateIn finds in an authored value of
// which nothing is encoded, the one named control being right before the change
// too (go-kure/launcher#1984).
func TestRefuseUncarriedSpecValues_PathBelowAnEmptyKey(t *testing.T) {
	type x struct {
		X int `json:"x"`
	}
	type dotted struct {
		AB int `json:"a.b"`
	}
	for _, tc := range []struct {
		name           string
		authored       map[string]any
		spec           any
		later, earlier string
	}{
		{"a pair of an encoded field at the top", map[string]any{"x": 1, "X": 2}, x{X: 1}, "x", "X"},
		{"the same pair below an empty key", map[string]any{"": map[string]any{"x": 1, "X": 2}}, map[string]x{"": {X: 1}}, ".x", ".X"},
		{"a pair of keys with a dot below an empty key", map[string]any{"": map[string]any{"a.b": 1, "A.B": 2}}, map[string]dotted{"": {AB: 1}}, `.["a.b"]`, `.["A.B"]`},
		{"a pair of keys with a dot below an empty key below a key", map[string]any{"o": map[string]any{"": map[string]any{"a.b": 1, "A.B": 2}}}, map[string]map[string]dotted{"o": {"": {AB: 1}}}, `o..["a.b"]`, `o..["A.B"]`},

		{"a pair with nothing encoded, at the top", map[string]any{"Value": 1, "value": 2}, struct{}{}, "value", "Value"},
		{"control, found by foldedDuplicateIn: the pair below a key", map[string]any{"o": map[string]any{"Value": 1, "value": 2}}, struct{}{}, "o.value", "o.Value"},
		{"the same pair below an empty key", map[string]any{"": map[string]any{"Value": 1, "value": 2}}, struct{}{}, ".value", ".Value"},
		{"a pair of keys with a dot below an empty key", map[string]any{"": map[string]any{"A.b": 1, "a.b": 2}}, struct{}{}, `.["a.b"]`, `.["A.b"]`},
		{"a pair of keys with a dot below an empty key below a key", map[string]any{"o": map[string]any{"": map[string]any{"A.b": 1, "a.b": 2}}}, struct{}{}, `o..["a.b"]`, `o..["A.b"]`},
		{"a pair below a key below an empty key", map[string]any{"": map[string]any{"o": map[string]any{"Value": 1, "value": 2}}}, struct{}{}, ".o.value", ".o.Value"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := refuseUncarriedSpecValues(tc.authored, tc.spec, defaultedZeroFields{})
			var pair *builtin.FoldedFieldError
			if !errors.As(err, &pair) {
				t.Fatalf("got %v, want two spellings of one field refused", err)
			}
			if pair.Later != tc.later || pair.Earlier != tc.earlier {
				t.Errorf("pair = (%q, %q), want (%q, %q)", pair.Later, pair.Earlier, tc.later, tc.earlier)
			}
		})
	}
}
