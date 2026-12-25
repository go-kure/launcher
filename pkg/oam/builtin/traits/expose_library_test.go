package traits_test

import (
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// A library caller may hand Transform typed Go values, which no schema check of
// a document has seen. The expose rule refuses them at any depth, naming the
// property and the type, so that no host or path goes unchecked and nothing is
// lost (go-kure/launcher#2076).
func TestExposeRule_LibraryValuesRefused(t *testing.T) {
	type flag bool
	type group string
	rule := func(key string, value any) []any {
		return []any{map[string]any{"host": "shop.example.com", "paths": []any{map[string]any{}}, key: value}}
	}
	for _, tc := range []struct {
		name, field string
		value       any
		want        string
	}{
		{"typed rules", "rules", []map[string]any{{"host": "shop.example.com"}}, "[]map[string]interface {}"},
		{"typed rule", "rules", []any{map[string]string{"host": "shop.example.com"}}, "rules[0]: not a value a document can hold: map[string]string"},
		{"typed match", "rules", rule("matches", []any{map[string]any{"path": map[string]string{"value": "/private"}}}), "rules[0].matches[0].path: not a value a document can hold: map[string]string"},
		{"typed hostnames", "hostnames", []string{"shop.example.com"}, "[]string"},
		{"typed annotations", "annotations", map[string]string{kAuthURL: "https://elsewhere.example.com/auth"}, "map[string]string"},
		{"named bool", "httpsRedirect", flag(false), "flag"},
		{"named group", "allowedGroups", []any{"admins", group("a,b")}, "allowedGroups[1] holds a"},
		{"number group", "allowedGroups", []any{"admins", 5}, "allowedGroups"},
		{"tls", "tls", []any{map[string]any{"secretName": "mine"}}, "tls"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			props := map[string]any{"hostnames": []any{"shop.example.com"}}
			if tc.field == "rules" {
				delete(props, "hostnames")
			}
			props[tc.field] = tc.value
			_, err := platformAnnotationsTransformer().Transform(webWithTrait(oam.Trait{Type: "expose", Properties: props}),
				oam.TransformContext{Namespace: "default", Classes: exposeClasses()})
			if err == nil || !strings.Contains(err.Error(), tc.field) || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("Transform: %v, want a refusal naming %s and %s", err, tc.field, tc.want)
			}
		})
	}
}

// Under `rules`, a typed nil and a value that holds itself are no document
// values either; each is refused with its place, not read as absent or walked
// for ever.
func TestExposeRule_LibraryRulesRefusedWithTheirPlace(t *testing.T) {
	cyclic := map[string]any{"host": "shop.example.com", "paths": []any{map[string]any{}}}
	cyclic["matches"] = []any{cyclic}
	for _, tc := range []struct {
		name string
		rule map[string]any
		want []string
	}{
		{
			"typed nil",
			map[string]any{"host": "shop.example.com", "paths": []any{map[string]any{}}, "matches": []string(nil)},
			[]string{"rules[0].matches: not a value a document can hold: []string"},
		},
		{"self-containing", cyclic, []string{"rules[0]: nested too deeply, or contains itself"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := platformAnnotationsTransformer().Transform(webWithTrait(oam.Trait{Type: "expose", Properties: map[string]any{"rules": []any{tc.rule}}}),
				oam.TransformContext{Namespace: "default", Classes: exposeClasses()})
			if err == nil {
				t.Fatal("Transform: no error, want a refusal")
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("Transform: %.300v, want it to contain %q", err, want)
				}
			}
		})
	}
}

// A number of any built-in Go kind is a number a decoded document has.
func TestExposeRule_LibraryNumbersAccepted(t *testing.T) {
	for _, port := range []any{int32(8080), uint16(8080), float64(8080)} {
		rules := []any{map[string]any{"host": "shop.example.com", "paths": []any{map[string]any{"port": port}}}}
		if _, err := platformAnnotationsTransformer().Transform(webWithTrait(oam.Trait{Type: "expose", Properties: map[string]any{"rules": rules}}),
			oam.TransformContext{Namespace: "default", Classes: exposeClasses()}); err != nil {
			t.Errorf("port %T: %v", port, err)
		}
	}
}
