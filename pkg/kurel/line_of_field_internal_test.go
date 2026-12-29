package kurel

import (
	"testing"

	"go.yaml.in/yaml/v3"
)

// Where a path can also be read through a value that cannot be followed, no key
// has the line.
func TestLineOfFieldBesideValueNotFollowed(t *testing.T) {
	for name, c := range map[string]struct {
		doc  string
		want int
	}{
		"a dotted key alone":       {doc: "settings.mode: x\n", want: 1},
		"beside an expression":     {doc: "settings: \"${ {'mode': false} }\"\nsettings.mode: x\n"},
		"beside an alias":          {doc: "base: &b {mode: false}\nsettings: *b\nsettings.mode: x\n"},
		"an expression alone":      {doc: "settings: \"${ {'mode': false} }\"\n"},
		"beside a text of no hole": {doc: "settings: plain\nsettings.mode: x\n", want: 2},
	} {
		var doc yaml.Node
		if err := yaml.Unmarshal([]byte(c.doc), &doc); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := lineOfField(doc.Content[0], "settings.mode"); got != c.want {
			t.Errorf("%s: line %d, want %d", name, got, c.want)
		}
	}
}
