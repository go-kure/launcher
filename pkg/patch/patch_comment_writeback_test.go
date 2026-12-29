package patch

import (
	"strings"
	"testing"
)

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

// A comment stays with its entry, also where the value changes its kind or is emptied, and never
// moves to another one.
func TestWriteBack_KeepsACommentWithItsEntry(t *testing.T) {
	const scalar, block = "  a: x # note\n", "  a: # note\n    - x\n"
	const mapping = "  a: # note\n    k: v\n"
	const keyed = "  c:\n    - name: one\n      o: {p: q} # o\n      z: end\n  a: x\n"
	rows := []struct{ name, entry, path, value, want string }{
		{"scalar to mapping", scalar, "spec.a", "{k: v}", "  a: # note\n    k: v\n"},
		{"scalar to list", scalar, "spec.a", "[x]", "  a: # note\n    - x\n"},
		{"scalar to empty mapping", scalar, "spec.a", "{}", "  a: {} # note\n"},
		{"list emptied", block, "spec.a", "[]", "  a: [] # note\n"},
		{"mapping emptied", mapping, "spec.a", "{}", "  a: {} # note\n"},
		{"list to scalar", block, "spec.a", "w", "  a: w # note\n"},
		{"key and value", "  a: # one\n    x # two\n", "spec.a", "w", "  # one\n  a: w # two\n"},
		{"in a keyed item", keyed, "spec.a", "w", strings.Replace(keyed, "{p: q} # o\n      z: end\n  a: x", "# o\n        p: q\n      z: end\n  a: w", 1)},
		{"in a flow mapping", "  a: {c: x, # note\n    d: e}\n", "spec.a.c", "{k: v}", "  a: {c: {k: v}, d: e}\n"},
		{"block value under two comments", "  a: # one\n    x # two\n", "spec.a", "{k: v}", "  # one\n  a: # two\n    k: v\n"},
		{"in a flow list", "  c: [{name: one, o: {p: q}, # note\n    z: end}]\n  a: x\n", "spec.a", "w", "  c: [{name: one, o: {p: q} # note\n, z: end}]\n  a: w\n"},
		{"above a value in a flow mapping", "  a: {c:\n      # keep\n      x, d: e}\n", "spec.a.c", "{k: v}", "  a: {c: {\n      # keep\n      k: v}, d: e}\n"},
		{"beside a deleted null key", "  a:\n    ~: old\n    k: v # note\n", "spec.a.<nil>[delete]", `""`, "  a:\n    k: v # note\n"},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			src := widgetHead + "spec:\n" + row.entry + "  b: z\n"
			out, doc, err := writeSet(t, src, fieldPatch("widget.w", row.path, row.value))
			if err != nil {
				t.Fatalf("WriteToFile: %v", err)
			}
			requireExact(t, out, widgetHead+"spec:\n"+row.want+"  b: z\n")
			requirePatched(t, out, doc)
		})
	}
}
