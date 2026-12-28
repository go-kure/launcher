package oam_test

import (
	stderrors "errors"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// nullKey is the refusal of a mapping key that is null.
const nullKey = "a mapping key is null: quote it to keep it as text, or remove the entry"

// TestNullKeysAreRefused holds that no authored document reads with a null key: yaml.v3 drops such
// a key with its value (go-kure/launcher#2131).
func TestNullKeysAreRefused(t *testing.T) {
	cases := []struct{ name, doc, want string }{
		{"null", "{a: kept, null: lost}", "line 1: " + nullKey},
		{"Null", "{Null: lost}", "line 1: " + nullKey},
		{"NULL", "{NULL: lost}", "line 1: " + nullKey},
		{"a tilde", "{~: lost}", "line 1: " + nullKey},
		{"a null tag", `{!!null "": lost}`, "line 1: " + nullKey},
		{"nothing before the colon", "{? : lost}", "line 1: " + nullKey},
		{"a tilde beside a null", "{~: a, null: b}", "line 1: " + nullKey},
		{"nested", "a:\n  b: c\n  null: lost\n", "a: line 3: " + nullKey},
		{"in a list", "a:\n- {b: {~: lost}}\n", "a[0].b: line 2: " + nullKey},
		{"in a base that nothing merges", "{base: &b {null: x}, y: {z: *b}}", "base: line 1: " + nullKey},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got any
			err := oam.DecodeAuthored([]byte(tc.doc), &got)
			if err == nil || err.Error() != tc.want {
				t.Errorf("got %#v, err = %v, want %q", got, err, tc.want)
			}
		})
	}
}

// Two null keys of one spelling are a duplicate to the YAML decoder, which answers first.
func TestTwoNullKeysOfOneSpellingAreRefused(t *testing.T) {
	for _, doc := range []string{"{null: a, null: b}", "{~: a, ~: b}"} {
		var got any
		if err := oam.DecodeAuthored([]byte(doc), &got); err == nil {
			t.Errorf("%s: read as %#v", doc, got)
		}
	}
}

// ReadAuthored reads any node tree, so a merge may name a mapping outside the tree it is handed.
func TestReadAuthoredRefusesANullKeyMergedFromOutsideTheTree(t *testing.T) {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte("base: &b {null: lost}\nuse:\n  <<: *b\n"), &doc); err != nil {
		t.Fatal(err)
	}
	use := doc.Content[0].Content[3]
	want := "line 1: " + nullKey
	if _, err := oam.ReadAuthored(use); err == nil || err.Error() != want {
		t.Errorf("err = %v, want %q", err, want)
	}
}

func TestParseRefusesANullKey(t *testing.T) {
	const app = "apiVersion: launcher.gokure.dev/v1alpha1\nkind: Application\nmetadata:\n  name: a\nspec:\n  components:\n  - name: web\n    type: webservice\n    properties:\n      image: x\n"
	cases := []struct {
		name, doc string
		line      int
		want      string
	}{
		{"in the properties of a component", app + "      null: lost\n", 11, "spec.components[0].properties: line 11: "},
		{"below a property", app + "      env:\n        ~: lost\n", 12, "spec.components[0].properties.env: line 12: "},
		{"in the properties of a trait", app + "    traits:\n    - type: scaler\n      properties: {replicas: 2, null: lost}\n", 13, "spec.components[0].traits[0].properties: line 13: "},
		{"in a component", app + "    null: lost\n", 11, "spec.components[0]: line 11: "},
		{"at the top", app + "null: lost\n", 11, "line 11: "},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := oam.Parse([]byte(tc.doc))
			var parse *errors.ParseError
			if !stderrors.As(err, &parse) || !strings.Contains(err.Error(), tc.want+nullKey) {
				t.Fatalf("err = %v, want a parse error with %q", err, tc.want+nullKey)
			}
			if parse.Line != tc.line {
				t.Errorf("Line = %d, want %d", parse.Line, tc.line)
			}
		})
	}
}
