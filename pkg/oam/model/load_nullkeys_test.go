package model

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

const nullKey = "a mapping key is null: quote it to keep it as text, or remove the entry"

// yaml.v3 drops a null key of a map with string keys together with its value, so a model that
// holds one is refused with its path and line (go-kure/launcher#2131).
func TestLoad_RefusesNullKeys(t *testing.T) {
	cases := []struct {
		name, keys, key string
	}{
		{"a null beside the empty string", "        \"\": kept\n        null: lost\n", "null: lost"},
		{"a tilde", "        ~: lost\n", "~: lost"},
		{"capitalised", "        Null: lost\n", "Null: lost"},
		{"a null tag", "        !!null \"\": lost\n", "!!null"},
		{"a tilde beside a null", "        ~: a\n        null: b\n", "~: a"},
		// refused before the decode, so the YAML decoder does not answer for the pair
		{"null twice", "        null: a\n        null: b\n", "null: a"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc := replace(t, "        owner: acme\n", "        owner: acme\n"+tc.keys)
			line := strings.Count(string(doc[:strings.Index(string(doc), tc.key)]), "\n") + 1
			m, err := loadNoPanic(doc)
			if !errors.Is(err, ErrInvalid) {
				t.Fatalf("model %+v, err = %v, want ErrInvalid", m, err)
			}
			if want := fmt.Sprintf(": line %d: %s", line, nullKey); !strings.Contains(err.Error(), want) {
				t.Errorf("error %q, want %q", err, want)
			}
		})
	}
}

// The refusal reaches every mapping of a model and of a trait.
func TestLoad_RefusesNullKeysAnywhere(t *testing.T) {
	trait := traitWith(t, "  inputs:\n", "  inputs:\n    null: {type: string}\n")
	cases := map[string]struct {
		load func() error
		want string
	}{
		"an input": {func() error {
			_, err := loadNoPanic(withInputs(t, "  inputs:\n    null: {type: string}\n    image:\n      type: string\n"))
			return err
		}, "spec.inputs: line "},
		"the top": {func() error { _, err := loadNoPanic([]byte(validModel + "null: lost\n")); return err }, "line "},
		"a trait": {func() error { _, err := LoadTrait(trait); return err }, "spec.inputs: line "},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			err := tc.load()
			if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), nullKey) {
				t.Errorf("err = %v, want %q and %q", err, tc.want, nullKey)
			}
		})
	}
}

// Two keys with the same spelling are a duplicate to the YAML decoder.
func TestLoad_RefusesSameSpellingKeys(t *testing.T) {
	doc := replace(t, "        owner: acme\n", "        owner: acme\n        owner: other\n")
	if m, err := loadNoPanic(doc); err == nil || !strings.Contains(err.Error(), "duplicate mapping key") {
		t.Fatalf("model %+v, err = %v, want a duplicate key", m, err)
	}
}

// The refusal of anchors, aliases and merge keys reads the whole document before the keys are
// read. So it answers first under a null key too.
func TestLoad_RefusesIndirectionUnderNullKey(t *testing.T) {
	cases := []struct {
		name   string
		block  string
		marker string // the text whose line the error must name
	}{
		{"anchor under a null key", "  inputs:\n    null: &a {type: string}\n    image:\n      type: string\n", "&a"},
		{"anchor under a tilde key", "  inputs:\n    ~: &a {type: string}\n    image:\n      type: string\n", "&a"},
		{"merge key under a null key", "  inputs:\n    null:\n      <<: {}\n    image:\n      type: string\n", "<<"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc := withInputs(t, tc.block)
			i := strings.Index(string(doc), tc.marker)
			if i < 0 {
				t.Fatalf("test bug: %q is not in the document", tc.marker)
			}
			wantLine := fmt.Sprintf("line %d:", strings.Count(string(doc[:i]), "\n")+1)
			m, err := loadNoPanic(doc)
			if err == nil {
				t.Fatalf("Load accepted the document: %+v", m)
			}
			if !strings.Contains(err.Error(), "anchors, aliases and merge keys") {
				t.Fatalf("error %q does not say that anchors, aliases and merge keys are refused", err)
			}
			if !strings.Contains(err.Error(), wantLine) {
				t.Fatalf("error %q does not name %s", err, wantLine)
			}
		})
	}
}
