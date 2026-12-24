package model

import (
	"errors"
	"strings"
	"testing"
)

// yaml.v3 decodes each struct key into a string, and a key tagged !!binary through base64,
// so `!!binary dHlwZXM=` would name the field `types`. Load refuses the tag, so a tagged
// spelling of a field of the format never reaches the checks of that field.
func TestLoad_RefusesTaggedSpellingOfAField(t *testing.T) {
	doc := withInputs(t, "  inputs:\n    image:\n      !!binary dHlwZXM=: [string, null]\n")
	m, err := loadNoPanic(doc)
	if err == nil {
		t.Fatalf("Load accepted the document: %+v", m)
	}
	const why = `mapping key "dHlwZXM=" has a tag: write the key as plain or quoted text`
	if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "spec.inputs.image: line ") || !strings.Contains(err.Error(), why) {
		t.Fatalf("error %q must wrap ErrInvalid, name spec.inputs.image and say %q", err, why)
	}
}

// Go treats the numbers 0.0 and -0.0 as one map key. As map keys they are the text written,
// so both entries stay.
func TestLoad_KeepsZeroAndNegativeZeroKeys(t *testing.T) {
	doc := withInputs(t, "  inputs:\n    image:\n      type: object\n      default: {0.0: first, -0.0: second}\n")
	m, err := loadNoPanic(doc)
	if err != nil {
		t.Fatal(err)
	}
	def, ok := m.Spec.Inputs["image"].Default.(map[string]any)
	if !ok || len(def) != 2 || def["0.0"] != "first" || def["-0.0"] != "second" {
		t.Fatalf("default = %#v, want both keys as written", m.Spec.Inputs["image"].Default)
	}
}

// Go keeps two NaN keys apart, so the mapping {.nan: first, .NaN: second} loses
// nothing and Load accepts it. The check once refused it because both keys print the
// same. This test fails on that code and passes on the map-equality check.
//
// The second case holds keys with a null value. A null value is legal in free-form
// content and the keys differ. It passes before and after the change, so it
// discriminates nothing against the unfixed code.
func TestLoad_KeepsNaNKeysAndNullValues(t *testing.T) {
	for _, def := range []string{"{.nan: first, .NaN: second}", "{1: , 2: }"} {
		if _, err := loadNoPanic(withInputs(t, "  inputs:\n    image:\n      type: object\n      default: "+def+"\n")); err != nil {
			t.Fatalf("default: %s was refused: %v", def, err)
		}
	}
}
