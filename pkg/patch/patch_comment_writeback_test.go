package patch

import "testing"

// The write-back tests of go-kure/launcher#2265 for comments: a comment behind a scalar value
// stays, on the lines a patch writes and on the lines it does not.

// A document with a comment on every line is written back with every comment, for a field patch
// and a strategic patch.
func TestWriteBack_KeepsACommentOnEveryLine(t *testing.T) {
	const src = `apiVersion: example.com/v1 # c-version
kind: Widget # c-kind
metadata: # c-metadata
  name: w # c-name
spec: # c-spec
  # c-head
  interval: 1m # c-changed
  timeout: 2m # c-unchanged
  list: # c-list
    - a # c-item
    - b # c-other
`
	const want = `apiVersion: example.com/v1 # c-version
kind: Widget # c-kind
metadata: # c-metadata
  name: w # c-name
spec: # c-spec
  # c-head
  interval: 5m # c-changed
  timeout: 2m # c-unchanged
  list: # c-list
    - a # c-item
    - b # c-other
`
	patches := map[string]string{
		"field":     fieldPatch("widget.w", "spec.interval", "5m"),
		"strategic": "- target: widget.w\n  type: strategic\n  patch:\n    spec:\n      interval: 5m\n",
	}
	for name, patch := range patches {
		t.Run(name, func(t *testing.T) {
			out, _, err := writeSet(t, src, patch)
			if err != nil {
				t.Fatalf("WriteToFile: %v", err)
			}
			requireExact(t, out, want)
		})
	}
}

// A comment behind a key stays where the value changes its kind or is emptied, and is written on
// the line of its key.
func TestWriteBack_KeepsTheCommentOfAReplacedValue(t *testing.T) {
	const scalar, block = "  a: x # note\n", "  a: # note\n    - x\n"
	const mapping = "  a: # note\n    k: v\n"
	rows := []struct{ name, entry, value, want string }{
		{"scalar to mapping", scalar, "{k: v}", "  a: # note\n    k: v\n"},
		{"scalar to list", scalar, "[x]", "  a: # note\n    - x\n"},
		{"scalar to empty mapping", scalar, "{}", "  a: {} # note\n"},
		{"list emptied", block, "[]", "  a: [] # note\n"},
		{"mapping emptied", mapping, "{}", "  a: {} # note\n"},
		{"list to scalar", block, "y", "  a: \"y\" # note\n"},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			src := widgetHead + "spec:\n" + row.entry + "  b: z\n"
			out, doc, err := writeSet(t, src, fieldPatch("widget.w", "spec.a", row.value))
			if err != nil {
				t.Fatalf("WriteToFile: %v", err)
			}
			requireExact(t, out, widgetHead+"spec:\n"+row.want+"  b: z\n")
			requirePatched(t, out, doc)
		})
	}
}
