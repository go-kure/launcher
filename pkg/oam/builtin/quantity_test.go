package builtin_test

import (
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/api/resource"

	"github.com/go-kure/launcher/pkg/oam/builtin"
)

type quantityHolder struct {
	Size   resource.Quantity            `json:"size,omitempty"`
	List   []*resource.Quantity         `json:"list,omitempty"`
	ByName map[string]resource.Quantity `json:"byName,omitempty"`
}

// TestParseQuantity_ExponentBeyondBound: the parser keeps the low 32 bits of a
// decimal exponent, so 1e4294967296 is read as 1, and comparing 1e2147483647
// would build a number of that many digits.
func TestParseQuantity_ExponentBeyondBound(t *testing.T) {
	// The parser reads an exponent with no number before it as a quantity too.
	for _, text := range []string{"1e4294967296", "1E-4294967296", "1e2147483647", "1e1001", "e1001"} {
		if q, err := builtin.ParseQuantity(text); err == nil || !strings.Contains(err.Error(), "exponent beyond 1000") {
			t.Errorf("%s: got %s, %v, want the exponent refused", text, q.String(), err)
		}
	}
}

// TestParseQuantity_NotAnExponent: an "e" after a letter or after another "e"
// is no exponent, so such text keeps the parser's own refusal.
func TestParseQuantity_NotAnExponent(t *testing.T) {
	for _, text := range []string{"coffee1001", "1e5e1001"} {
		if _, err := builtin.ParseQuantity(text); err == nil || strings.Contains(err.Error(), "exponent beyond") {
			t.Errorf("%s: got %v, want the parser's refusal", text, err)
		}
		_, _, err := builtin.DecodeStrictJSON[quantityHolder](map[string]any{"size": text})
		if err == nil || strings.Contains(err.Error(), "exponent beyond") {
			t.Errorf("decode of %s: got %v, want the parser's refusal", text, err)
		}
	}
}

// TestParseQuantity_FractionBeyondBound: the upstream parser rounds a fraction
// with an int32 shift, which one of more than 2^31 digits wraps
// (go-kure/launcher#1967).
func TestParseQuantity_FractionBeyondBound(t *testing.T) {
	for _, suffix := range []string{"", "Gi", "m", "e3"} {
		text := "0." + strings.Repeat("1", 1001) + suffix
		if q, err := builtin.ParseQuantity(text); err == nil || !strings.Contains(err.Error(), "more than 1000 digits after the decimal point") {
			t.Errorf("1001 digits, suffix %q: got %s, %v, want the fraction refused", suffix, q.String(), err)
		}
		if _, err := builtin.ParseQuantity("0." + strings.Repeat("1", 1000) + suffix); err != nil {
			t.Errorf("1000 digits, suffix %q: refused: %v", suffix, err)
		}
	}
	_, _, err := builtin.DecodeStrictJSON[quantityHolder](map[string]any{"size": "1." + strings.Repeat("0", 1001)})
	if err == nil || !strings.HasPrefix(err.Error(), "size: ") || !strings.Contains(err.Error(), "digits after the decimal point") {
		t.Errorf("got %v, want the fraction refused at size", err)
	}
}

// TestDecodeStrictJSON_QuantityBeyondInt64: a quantity field of the decoded type
// outside the signed 64-bit range is refused by its path, wherever it sits, so
// that the upstream parser's cap is never taken for what was written
// (go-kure/launcher#1958).
func TestDecodeStrictJSON_QuantityBeyondInt64(t *testing.T) {
	for _, tc := range []struct {
		src  map[string]any
		path string // "" for an accepted document
	}{
		{map[string]any{"size": "16Ei"}, "size"},
		{map[string]any{"size": "-16Ei"}, "size"},
		{map[string]any{"size": 1e19}, "size"},
		{map[string]any{"list": []any{"1Gi", "8Ei"}}, "list[1]"},
		{map[string]any{"byName": map[string]any{"a": "10E"}}, "byName.a"},
		{map[string]any{"byName": map[string]any{"a.b": "10E"}}, `byName["a.b"]`},
		{map[string]any{"byName": map[string]any{"https://user:x@h/": "10E"}}, "byName.[a key that could not be read]"},
		{map[string]any{"size": "7Ei", "list": []any{"9223372036854775807", nil}}, ""},
		// Exactly the largest and the smallest integer, which the parser keeps.
		{map[string]any{"size": "9007199254740991.9990234375Ki", "list": []any{"-9223372036854775808"}}, ""},
		{map[string]any{"size": "-9223372036854775809"}, "size"},
		// The parser caps this at -9223372036854775807.
		{map[string]any{"size": "-8Ei"}, "size"},
	} {
		_, _, err := builtin.DecodeStrictJSON[quantityHolder](tc.src)
		switch {
		case tc.path == "" && err != nil:
			t.Errorf("%v: refused: %v", tc.src, err)
		case tc.path != "" && (err == nil || !strings.HasPrefix(err.Error(), tc.path+": ") ||
			!strings.Contains(err.Error(), "outside the signed 64-bit range")):
			t.Errorf("%v: got %v, want the range refusal at %s", tc.src, err, tc.path)
		}
	}
}

// quantityNested holds a map of maps, so a key sits two levels below a field.
type quantityNested struct {
	Outer map[string]map[string]resource.Quantity `json:"outer"`
}

// TestDecodeStrictJSON_QuantityBeyondInt64BelowAnEmptyKey: an empty map key is a
// step like any other, so the refusal of a quantity below one names ".size",
// never "size", which is the same quantity at the top; a key that holds a dot
// keeps the dot the empty step leaves, below a field as well
// (go-kure/launcher#1984). The rows named control passed before the change too,
// and keep a path that was right.
func TestDecodeStrictJSON_QuantityBeyondInt64BelowAnEmptyKey(t *testing.T) {
	decode := map[string]func(src map[string]any) error{
		"a holder": func(src map[string]any) error {
			_, _, err := builtin.DecodeStrictJSON[quantityHolder](src)
			return err
		},
		"holders": func(src map[string]any) error {
			_, _, err := builtin.DecodeStrictJSON[map[string]quantityHolder](src)
			return err
		},
		"quantities": func(src map[string]any) error {
			_, _, err := builtin.DecodeStrictJSON[map[string]resource.Quantity](src)
			return err
		},
		"maps of quantities": func(src map[string]any) error {
			_, _, err := builtin.DecodeStrictJSON[map[string]map[string]resource.Quantity](src)
			return err
		},
		"a field of maps of quantities": func(src map[string]any) error {
			_, _, err := builtin.DecodeStrictJSON[quantityNested](src)
			return err
		},
	}
	for _, tc := range []struct {
		name, kind string
		src        map[string]any
		path       string
	}{
		{"a key at the root", "a holder", map[string]any{"size": "16Ei"}, "size"},
		{"control: a key below a map key", "holders", map[string]any{"a": map[string]any{"size": "16Ei"}}, "a.size"},
		{"the same key below an empty map key", "holders", map[string]any{"": map[string]any{"size": "16Ei"}}, ".size"},
		{"a key with a dot at the top", "quantities", map[string]any{"a.b": "10E"}, `["a.b"]`},
		{"a key with a dot below an empty one", "maps of quantities", map[string]any{"": map[string]any{"a.b": "10E"}}, `.["a.b"]`},
		{"a key with a dot below an empty one that is below a field", "a field of maps of quantities",
			map[string]any{"outer": map[string]any{"": map[string]any{"a.b": "10E"}}}, `outer..["a.b"]`},
		{"control: a key below an empty one that is below a field", "a field of maps of quantities",
			map[string]any{"outer": map[string]any{"": map[string]any{"a": "10E"}}}, "outer..a"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := decode[tc.kind](tc.src)
			if err == nil || !strings.HasPrefix(err.Error(), tc.path+": ") ||
				!strings.Contains(err.Error(), "outside the signed 64-bit range") {
				t.Errorf("got %v, want the range refusal at %s", err, tc.path)
			}
		})
	}
}
