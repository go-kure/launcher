package traits_test

import (
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// A library caller may hand Transform typed Go values, which no schema check of
// a document has seen. The expose rule refuses what it cannot read, so that no
// host goes unchecked and no property is lost (go-kure/launcher#2076).
func TestExposeRule_LibraryValuesRefused(t *testing.T) {
	type flag bool
	host := []any{"shop.example.com"}
	for _, tc := range []struct {
		field string
		value any
	}{
		{"rules", []map[string]any{{"host": "shop.example.com", "paths": []any{map[string]any{}}}}},
		{"rules", []any{map[string]string{"host": "shop.example.com"}}},
		{"hostnames", []string{"shop.example.com"}},
		{"annotations", map[string]string{kAuthURL: "https://elsewhere.example.com/auth"}},
		{"httpsRedirect", flag(false)},
		{"tls", []any{map[string]any{"secretName": "mine"}}},
	} {
		t.Run(tc.field, func(t *testing.T) {
			props := map[string]any{"hostnames": host}
			if tc.field == "rules" {
				delete(props, "hostnames")
			}
			props[tc.field] = tc.value
			_, err := platformAnnotationsTransformer().Transform(webWithTrait(oam.Trait{Type: "expose", Properties: props}),
				oam.TransformContext{Namespace: "default", Classes: exposeClasses()})
			if err == nil || !strings.Contains(err.Error(), tc.field) {
				t.Errorf("Transform: %v, want a refusal naming %s", err, tc.field)
			}
		})
	}
}
