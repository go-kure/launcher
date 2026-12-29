package kurel

import (
	"reflect"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// A document is written in one form, whatever its file writes: no comment and no
// flow collection reaches a loader.
func TestDocumentData_WritesOneForm(t *testing.T) {
	const source = `# the document
a: {b: c, # in a flow mapping
  d: [e, f]}
g: h # after a value
# at the end of the document
`
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(source), &doc); err != nil {
		t.Fatal(err)
	}
	_, out, err := documentData(packageDocument{node: &doc})
	if err != nil {
		t.Fatal(err)
	}
	const want = `"a":
    "b": "c"
    "d":
        - "e"
        - "f"
"g": "h"
`
	if string(out) != want {
		t.Errorf("written as\n%s\nwant\n%s", out, want)
	}
}

// A loader gets a document written again, so every string must come through,
// whatever it holds and however its file writes it: as a value, as a list item
// and as a key.
func TestDocumentData_KeepsEveryString(t *testing.T) {
	alphabet := []string{"a", " ", "\n", "\t", "\r", "\u0085", "\u2028", "#", ":", "-", "%", "'", "\"", "\\"}
	values := []string{""}
	for from, length := 0, 1; length <= 3; length++ {
		to := len(values)
		for _, v := range values[from:to] {
			for _, c := range alphabet {
				values = append(values, v+c)
			}
		}
		from = to
	}
	// Long ones, which the writer may fold.
	for _, c := range alphabet {
		values = append(values, strings.Repeat("word"+c, 40), strings.Repeat(c, 100)+"end")
	}

	str := func(v string, style yaml.Style) *yaml.Node {
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: v, Style: style}
	}
	mapping := func(content ...*yaml.Node) *yaml.Node {
		return &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: content}
	}
	for name, style := range map[string]yaml.Style{"plain": 0, "single": yaml.SingleQuotedStyle, "literal": yaml.LiteralStyle, "folded": yaml.FoldedStyle} {
		t.Run(name, func(t *testing.T) {
			for _, v := range values {
				list := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Content: []*yaml.Node{str(v, style), str("z", 0)}}
				content := mapping(str("xa", 0), mapping(str("xb", 0), list, str("xc", 0), str(v, style)), str(v, style), str("d", 0))
				_, out, err := documentData(packageDocument{node: &yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{content}}})
				if err != nil {
					t.Fatalf("%q: %v", v, err)
				}
				var got map[string]any
				if err := yaml.Unmarshal(out, &got); err != nil {
					t.Fatalf("%q does not parse as written: %v\n%s", v, err, out)
				}
				want := map[string]any{"xa": map[string]any{"xb": []any{v, "z"}, "xc": v}, v: "d"}
				if !reflect.DeepEqual(want, got) {
					t.Fatalf("%q came back as %#v\n%s", v, got, out)
				}
			}
		})
	}
}
