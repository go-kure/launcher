package shipped_test

import (
	"testing"

	"github.com/go-kure/launcher/pkg/oam/shipped"
)

// A shipped definition is launcher's own, read against its CRD, so loading it draws no hint
// (go-kure/launcher#1833): a hint on one is a field that needs a marker, or a name the hint rule reads
// wrongly. The set is iterated and never listed, so a definition added later meets the test.
func TestShippedDefinitionsDrawNoHints(t *testing.T) {
	definitions, err := shipped.Definitions()
	if err != nil {
		t.Fatalf("Definitions: %v", err)
	}
	if len(definitions) < 3 {
		t.Fatalf("%d shipped definitions, want at least the three VictoriaMetrics ones: the set was not reached", len(definitions))
	}
	for _, d := range definitions {
		t.Run(d.File, func(t *testing.T) {
			if hints := d.Handler.Hints(); len(hints) != 0 {
				t.Errorf("%s draws %d hint(s):\n%s", d.File, len(hints), joinLines(hints))
			}
		})
	}
}

func joinLines(lines []string) string {
	out := ""
	for _, l := range lines {
		out += "  " + l + "\n"
	}
	return out
}
