package oam_test

import (
	stderrors "errors"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

func TestCheckMapKeys(t *testing.T) {
	refused := []struct {
		name, doc string
		line      int
		key       string
	}{
		{"a date", "a:\n  2026-01-01: x\n", 2, "2026-01-01"},
		{"a time in a flow map", "a: {2026-01-01T00:00:00Z: x}\n", 1, "2026-01-01T00:00:00Z"},
		{"a tagged key", "a: {!!timestamp '2026-01-01': x}\n", 1, "2026-01-01"},
		{"an alias of a time", "a: &t 2026-01-01\nb:\n  *t : x\n", 3, "2026-01-01"},
		{"below a list", "a:\n- b: {2026-01-01: x}\n", 2, "2026-01-01"},
		{"a later document", "a: 1\n---\n2026-01-01: x\n", 3, "2026-01-01"},
	}
	for _, tc := range refused {
		t.Run(tc.name, func(t *testing.T) {
			line, err := oam.CheckMapKeys([]byte(tc.doc))
			want := `map key "` + tc.key + `" is a timestamp: write the key as a quoted string, without a !!timestamp tag`
			if err == nil || err.Error() != want || line != tc.line {
				t.Fatalf("got line %d, %v, want line %d, %s", line, err, tc.line, want)
			}
		})
	}
	passed := []string{
		"a: {'2026-01-01': x, \"2026-01-02\": y, !!str 2026-01-03: z}\n",
		"a: 2026-01-01\n",
		"a: [2026-01-01]\n",
		"a: {1: x, true: y, null: z, 2026: w, 12:30: v}\n",
		"a: [\n", // no YAML: the decode that follows reports it
		"",
	}
	for _, doc := range passed {
		if line, err := oam.CheckMapKeys([]byte(doc)); err != nil {
			t.Errorf("%q: line %d, %v, want it to pass", doc, line, err)
		}
	}
}

// Every parse function of an Application refuses a time key as it refuses any parse failure, also
// in a place that holds strings only, such as a label.
func TestParseRefusesATimestampKey(t *testing.T) {
	const doc = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: shop
  labels:
    2026-01-01: x
spec:
  components: []
`
	parsers := map[string]func([]byte) error{
		"Parse":      func(d []byte) error { _, err := oam.Parse(d); return err },
		"ParseMulti": func(d []byte) error { _, err := oam.ParseMulti(d); return err },
		"ParseWithExtraTraitTypes": func(d []byte) error {
			_, err := oam.ParseWithExtraTraitTypes(d, nil)
			return err
		},
		"ParseWithExtraTypes": func(d []byte) error {
			_, err := oam.ParseWithExtraTypes(d, nil, oam.LowerableTypes{})
			return err
		},
	}
	for name, parse := range parsers {
		err := parse([]byte(doc))
		var refusal *errors.ParseError
		if !stderrors.As(err, &refusal) || refusal.Kind != "Application" || refusal.Line != 6 ||
			!strings.Contains(err.Error(), `map key "2026-01-01" is a timestamp`) {
			t.Errorf("%s: got %v", name, err)
		}
	}
}
