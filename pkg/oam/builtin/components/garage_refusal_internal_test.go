package components

import (
	"fmt"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/errors"
)

// TestGarageRefusal_LeavesNoPartOfAHiddenValue: every match of every hidden
// value, as it is and as quoted, is found in the operator's own message, so
// that masking one value cannot hide a part of another from the search
// (go-kure/launcher#1958).
func TestGarageRefusal_LeavesNoPartOfAHiddenValue(t *testing.T) {
	const shown = garageUnreadableValue
	imported := "HEAD" + strings.Repeat(`\`, 8) + "TAIL"
	inside := strings.Repeat(`\`, 16) + "TAIL"
	literal, tabbed := `x\ty\tz`, "x\ty\tzQQ"[:7]
	for name, tc := range map[string]struct {
		message string
		hidden  []string
		want    string
	}{
		"a value inside another's quoted form": {
			fmt.Sprintf("duplicate key %q", imported), []string{imported, inside},
			`duplicate key "` + shown + `"`,
		},
		"equal lengths, literal and real tabs": {
			fmt.Sprintf("hostname %q", tabbed), []string{literal, tabbed},
			`hostname "` + shown + `"`,
		},
		"two values that overlap": {
			`data key "prefix-shared-tail"`, []string{"prefix-shared", "shared-tail"},
			`data key "` + shown + `"`,
		},
		"a match across the operator's words": {
			`invalid globalAlias "pre fix/secret"`, []string{`globalAlias "pre fi`, "pre fix/secret"},
			"invalid " + shown + `"`,
		},
		"a value that overlaps itself": {
			`key "ababab-ab"`, []string{"abab"},
			`key "` + shown + `-ab"`,
		},
		"two places": {
			`"a/b" and "a/b"`, []string{"a/b"},
			`"` + shown + `" and "` + shown + `"`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			got := garageRefusal(errors.New(tc.message), tc.hidden).Error()
			if want := "refused by the Garage operator's validation: " + tc.want; got != want {
				t.Errorf("got  %s\nwant %s", got, want)
			}
		})
	}
}
