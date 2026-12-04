package oam

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// The walk of a Helm values tree (inHelmValues, go-kure/launcher#1857) and the
// lowering check that reads a tree through it (LoweringContext.CheckHelmValues).

func helmValuesReserved(t *testing.T) *reservedMetadataKeys {
	t.Helper()
	reserved, err := parseReservedMetadataKeys([]string{"platform.example/"})
	if err != nil {
		t.Fatalf("parseReservedMetadataKeys: %v", err)
	}
	return reserved
}

// TestInHelmValues reads which key the walk finds first and where, for the
// selector exception and for the order of the walk: every key of a map before
// any map below it, and the keys of one map in sorted order.
func TestInHelmValues(t *testing.T) {
	reserved := helmValuesReserved(t)
	for name, tc := range map[string]struct {
		tree      any
		path, key string // empty key: nothing is found
	}{
		"a key right under nodeSelector is not read": {
			tree: map[string]any{"nodeSelector": map[string]any{"platform.example/pool": "gpu"}},
		},
		"a key right under matchLabels is not read": {
			tree: map[string]any{"affinity": []any{map[string]any{"matchLabels": map[string]any{"platform.example/app": "web"}}}},
		},
		"a map below a selector map is read": {
			tree: map[string]any{"nodeSelector": map[string]any{
				"platform.example/pool": "gpu",
				"options":               map[string]any{"podLabels": map[string]any{"platform.example/zone": "a"}},
			}},
			path: "values.nodeSelector.options.podLabels", key: "platform.example/zone",
		},
		"a list below a selector map is read": {
			tree: map[string]any{"matchLabels": map[string]any{"extra": []any{map[string]any{"platform.example/zone": "a"}}}},
			path: "values.matchLabels.extra[0]", key: "platform.example/zone",
		},
		"a selector name on a value that is no map is no selector": {
			tree: map[string]any{"nodeSelector": []any{map[string]any{"platform.example/zone": "a"}}},
			path: "values.nodeSelector[0]", key: "platform.example/zone",
		},
		"a key that is a value is not read": {
			tree: map[string]any{"selectedBy": "platform.example/zone", "list": []any{"platform.example/zone"}},
		},
		"the keys of one map in sorted order": {
			tree: map[string]any{"platform.example/z": "1", "platform.example/a": "1"},
			path: "values", key: "platform.example/a",
		},
		"a key of a map before a key below it": {
			tree: map[string]any{"a": map[string]any{"platform.example/deep": "1"}, "platform.example/top": "1"},
			path: "values", key: "platform.example/top",
		},
		"maps below one map in the order of their keys": {
			tree: map[string]any{"b": map[string]any{"platform.example/b": "1"}, "a": map[string]any{"platform.example/a": "1"}},
			path: "values.a", key: "platform.example/a",
		},
		"list elements in order": {
			tree: []any{map[string]any{"x": "1"}, map[string]any{"platform.example/second": "1"}, map[string]any{"platform.example/third": "1"}},
			path: "values[1]", key: "platform.example/second",
		},
	} {
		t.Run(name, func(t *testing.T) {
			path, key, entry, found := reserved.inHelmValues(tc.tree, "values")
			if tc.key == "" {
				if found {
					t.Errorf("found %q at %s, want nothing", key, path)
				}
				return
			}
			if !found || path != tc.path || key != tc.key || entry != "platform.example/" {
				t.Errorf("found %v: %q at %s (entry %q), want %q at %s", found, key, path, entry, tc.key, tc.path)
			}
		})
	}
}

// TestCheckHelmValues_NeverQuotesAValue: a tree that does not encode as JSON is
// refused in words of the check's own, never the encoder's, which can quote a
// value; and a context with no reserved list reads nothing.
func TestCheckHelmValues_NeverQuotesAValue(t *testing.T) {
	const token = "s3cr3t-token"
	lctx := LoweringContext{reserved: helmValuesReserved(t)}
	for name, tc := range map[string]struct {
		tree any
		want string
	}{
		"a value JSON cannot encode": {
			tree: map[string]any{"password": make(chan int)},
			want: "secretValues: the tree does not encode as JSON",
		},
		"a number that is no number": {
			tree: map[string]any{"password": json.Number(token)},
			want: "secretValues: the tree does not encode as JSON",
		},
	} {
		t.Run(name, func(t *testing.T) {
			err := lctx.CheckHelmValues("secretValues", tc.tree)
			if err == nil || err.Error() != tc.want {
				t.Fatalf("err = %v, want %s", err, tc.want)
			}
			if strings.Contains(err.Error(), token) || errors.Is(err, ErrReservedMetadataKey) {
				t.Errorf("err = %v: it quotes the value or reads as a reserved key", err)
			}
		})
	}

	if err := (LoweringContext{}).CheckHelmValues("values", map[string]any{"platform.example/zone": "a"}); err != nil {
		t.Errorf("a context with no reserved list refused: %v", err)
	}
}
