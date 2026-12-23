package oam

import (
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/errors"
)

// Under a map derived from an API type a refusal writes an author's key only
// where it is Readable or a qualified name: such a key is any text and can be a
// URL with a password. A map declared by hand writes its key as it is
// (TestAuthoredPropertyRefusalMessages).
func TestRefusals_WriteNoSecretKeyOfADerivedMap(t *testing.T) {
	const secret = "https://user:hunter2@example.com"
	const hidden = "[a key that could not be read]"
	typedMap := func(value PropertySchema) PropertySchema {
		value.GoValue = true
		return PropertySchema{Type: PropertyTypeObject, AdditionalPropertiesSchema: &value, GoValue: true}
	}
	strs := typedMap(PropertySchema{Type: PropertyTypeString})
	list := PropertySchema{Type: PropertyTypeArray, Items: &PropertySchema{Type: PropertyTypeString, GoValue: true}}
	for name, tc := range map[string]struct {
		schema PropertySchema
		value  any
		want   string // the path that names the key
	}{
		"a map of strings":   {strs, map[string]any{secret: true}, "p." + hidden},
		"a map of integers":  {typedMap(PropertySchema{Type: PropertyTypeInteger}), map[string]any{secret: "x"}, "p." + hidden},
		"one level deeper":   {typedMap(strs), map[string]any{"a": map[string]any{secret: true}}, "p.a." + hidden},
		"a list under a map": {typedMap(list), map[string]any{secret: []any{nil}}, "p." + hidden + "[0]"},
		"a label key":        {strs, map[string]any{"app.kubernetes.io/name": true}, "p.app.kubernetes.io/name"},
		"a dotted name":      {strs, map[string]any{"tls.crt": true}, "p.tls.crt"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := validatePropertyValue(tc.schema, tc.value, "p")
			if err == nil {
				t.Fatal("accepted, want a refusal")
			}
			located := locate(err, "p", PropertyError{})
			if !strings.Contains(located.Error(), tc.want) {
				t.Errorf("got %q, want it to hold %q", located, tc.want)
			}
			var pe *PropertyError
			inField := errors.As(located, &pe) && strings.Contains(pe.Field, "hunter2")
			if inField || strings.Contains(located.Error(), "hunter2") {
				t.Errorf("the refusal writes the key: %q", located)
			}
		})
	}
}
