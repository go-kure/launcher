package oam_test

import (
	stderrors "errors"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// TestOneDocumentIsRead holds every reader of one document to the same rule: a second document
// is refused, an empty or null one passes, and one that does not parse is an error
// (go-kure/launcher#2131).
func TestOneDocumentIsRead(t *testing.T) {
	const (
		app = "apiVersion: launcher.gokure.dev/v1alpha1\nkind: Application\nmetadata: {name: a}\n" +
			"spec:\n  components:\n    - {name: web, type: webservice, properties: {image: \"nginx:1.27\"}}\n"
		profile = "apiVersion: launcher.gokure.dev/v1alpha1\nkind: ClusterProfile\nmetadata: {name: p}\nspec: {}\n"
	)
	readers := []struct {
		name, doc string
		read      func([]byte) error
	}{
		{"Parse", app, func(b []byte) error { _, err := oam.Parse(b); return err }},
		{"ParseWithExtraTraitTypes", app, func(b []byte) error { _, err := oam.ParseWithExtraTraitTypes(b, nil); return err }},
		{"ParseWithExtraTypes", app, func(b []byte) error {
			_, err := oam.ParseWithExtraTypes(b, nil, oam.LowerableTypes{})
			return err
		}},
		{"ParseClusterProfile", profile, func(b []byte) error { _, err := oam.ParseClusterProfile(b); return err }},
		{"DecodeAuthored", app, func(b []byte) error { var v any; return oam.DecodeAuthored(b, &v) }},
	}
	cases := []struct {
		name, rest string
		refused    bool // the refusal is of the second document
		broken     bool // the rest does not parse
	}{
		{name: "nothing", rest: ""},
		{name: "an empty document", rest: "---\n"},
		{name: "a null document", rest: "---\nnull\n---\n~\n"},
		{name: "a null document with its tag written", rest: "--- !!null null\n--- !!null ~\n"},
		{name: "a comment", rest: "---\n# no more\n"},
		{name: "a second document", rest: "---\nkind: Second\n", refused: true},
		{name: "one after an empty one", rest: "---\n---\nkind: Second\n", refused: true},
		{name: "an empty text", rest: "--- \"\"\n", refused: true},
		{name: "a null tag over text", rest: "--- !!null dropped\n", refused: true},
		{name: "broken YAML", rest: "---\n[\n", broken: true},
	}
	for _, r := range readers {
		for _, tc := range cases {
			t.Run(r.name+"/"+tc.name, func(t *testing.T) {
				err := r.read([]byte(r.doc + tc.rest))
				if got := stderrors.Is(err, oam.ErrMoreThanOneDocument); got != tc.refused {
					t.Errorf("errors.Is(err, ErrMoreThanOneDocument) = %v, want %v; err = %v", got, tc.refused, err)
				}
				if got := err != nil; got != (tc.refused || tc.broken) {
					t.Errorf("err = %v, want an error: %v", err, tc.refused || tc.broken)
				}
			})
		}
	}
}
