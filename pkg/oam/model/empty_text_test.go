package model

import (
	"errors"
	"strings"
	"testing"
)

// modelWith returns validModel with the first occurrence of old replaced by repl, as traitWith
// does for validTrait.
func modelWith(t *testing.T, old, repl string) []byte {
	t.Helper()
	if !strings.Contains(validModel, old) {
		t.Fatalf("validModel holds no %q", old)
	}
	return []byte(strings.Replace(validModel, old, repl, 1))
}

// TestLoadRefusesEmptyText holds that an optional text written as "" is refused, not read as not
// written (go-kure/launcher#2131).
func TestLoadRefusesEmptyText(t *testing.T) {
	load := func(doc []byte) error { _, err := Load(doc); return err }
	loadTrait := func(doc []byte) error { _, err := LoadTrait(doc); return err }
	carrier := func(when string) []byte {
		return traitWith(t, "  inputs:\n", "  carrierTraits:\n    - {id: extra, type: metadata.launcher.gokure.dev@v1"+when+"}\n  inputs:\n")
	}
	cases := []struct {
		name string
		read func([]byte) error
		doc  []byte
		want string // empty for a document that loads
	}{
		{"component name", load, modelWith(t, `name: "${self.name}"`, `name: ""`), "spec.components[0].name: is empty"},
		{"component when", load, modelWith(t, `when: "${inputs.replicas > 1}"`, `when: ''`), "spec.components[1].when: is empty"},
		{"trait when", load, modelWith(t, "          properties:\n            port: 80", "          when: \"\"\n          properties:\n            port: 80"), "spec.components[0].traits[0].when: is empty"},
		{"component when empty under a tag", load, modelWith(t, `when: "${inputs.replicas > 1}"`, `when: !!binary ""`), "spec.components[1].when: is empty"},
		{"component name empty under a tag", load, modelWith(t, `name: "${self.name}"`, `name: !!binary ""`), "spec.components[0].name: is empty"},
		{"when left empty is null", load, modelWith(t, `when: "${inputs.replicas > 1}"`, `when:`), ""},
		{"when null", load, modelWith(t, `when: "${inputs.replicas > 1}"`, `when: null`), ""},
		{"trait document name", loadTrait, traitWith(t, `name: "${self.name}"`, `name: ""`), "spec.components[0].name: is empty"},
		{"carrier trait when", loadTrait, carrier(`, when: ""`), "spec.carrierTraits[0].when: is empty"},
		{"carrier trait without when", loadTrait, carrier(""), ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.read(tc.doc)
			if tc.want == "" {
				if err != nil {
					t.Fatalf("refused: %v", err)
				}
				return
			}
			want := "invalid model: " + tc.want + ": give it a value or leave the key out"
			if !errors.Is(err, ErrInvalid) || err.Error() != want {
				t.Errorf("err = %v, want %q", err, want)
			}
		})
	}
}
