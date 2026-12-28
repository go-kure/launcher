package oam_test

import (
	"reflect"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/go-kure/launcher/pkg/oam"
)

// TestReadAuthoredTakesAMergeOfAnUnsetAlias holds that a node tree built in Go, with an alias that
// names no node under a merge key, is read and not a panic.
func TestReadAuthoredTakesAMergeOfAnUnsetAlias(t *testing.T) {
	merge := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!merge", Value: "<<"}
	n := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: []*yaml.Node{merge, {Kind: yaml.AliasNode}}}
	if _, err := oam.ReadAuthored(n); err != nil {
		t.Fatal(err)
	}
}

// TestMergedKeysThatWouldBeDropped holds that a key a YAML merge would drop is refused, and that
// the same key is kept where no merge reads it (go-kure/launcher#2131).
func TestMergedKeysThatWouldBeDropped(t *testing.T) {
	const (
		null  = "a null key of a merged mapping can be dropped: quote the key to keep it as text"
		merge = `the key "<<" of a merged mapping would be dropped: write the entries out instead of merging them`
	)
	refused := []struct{ name, doc, want string }{
		{"a null key", "{a: kept, <<: {null: lost}}", "line 1: " + null},
		{"a quoted merge key", `{a: kept, <<: {"<<": lost}}`, "line 1: " + merge},
		{"in a list of mappings", "{a: kept, <<: [{b: two}, {~: lost}]}", "line 1: " + null},
		{"in a merge of the merged", "{a: kept, <<: {<<: {null: lost}}}", "line 1: " + null},
		{"behind an alias", "base: &b\n  null: lost\nx:\n  <<: *b\n", "x: line 2: " + null},
		{"behind an alias in a list", "base: &b {\"<<\": lost}\nx: {<<: [*b]}\n", "x: line 1: " + merge},
	}
	for _, tc := range refused {
		t.Run(tc.name, func(t *testing.T) {
			var got any
			err := oam.DecodeAuthored([]byte(tc.doc), &got)
			if err == nil || err.Error() != tc.want {
				t.Errorf("got %#v, err = %v, want %q", got, err, tc.want)
			}
		})
	}
	kept := []struct {
		name, doc string
		want      any
	}{
		{"a null key outside a merge", "{a: kept, null: x}", map[any]any{"a": "kept", nil: "x"}},
		{"a quoted merge key outside a merge", `{a: kept, "<<": x}`, map[string]any{"a": "kept", "<<": "x"}},
		{"a quoted null under a merge", `{a: kept, <<: {"null": x}}`, map[string]any{"a": "kept", "null": "x"}},
		{
			"a base that nothing merges", "{base: &b {null: x}, y: {z: *b}}",
			map[string]any{"base": map[any]any{nil: "x"}, "y": map[string]any{"z": map[any]any{nil: "x"}}},
		},
		{"an ordinary merge", "{base: &b {c: d}, x: {<<: *b}}", map[string]any{"base": map[string]any{"c": "d"}, "x": map[string]any{"c": "d"}}},
	}
	for _, tc := range kept {
		t.Run(tc.name, func(t *testing.T) {
			var got any
			if err := oam.DecodeAuthored([]byte(tc.doc), &got); err != nil || !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %#v, err = %v, want %#v", got, err, tc.want)
			}
		})
	}
}
