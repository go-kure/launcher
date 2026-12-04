package registry_test

import (
	"testing"
	"unicode/utf8"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/registry"
)

// traitDescriptionCap is the longest property description a built-in trait may
// carry: a consumer publishes descriptions capped at 400 characters, with no
// override for a trait property (go-kure/launcher#1772, go-kure/launcher#1864).
const traitDescriptionCap = 400

// TestTraitPropertyDescriptions_FitCap holds every property description of every
// built-in trait and trait lowering rule, at every depth, to the cap.
func TestTraitPropertyDescriptions_FitCap(t *testing.T) {
	// described counts the descriptions read, so the test cannot pass on schemas
	// that hold none.
	described := 0
	var walk func(path string, s oam.PropertySchema)
	walk = func(path string, s oam.PropertySchema) {
		if s.Description != "" {
			described++
		}
		if n := utf8.RuneCountInString(s.Description); n > traitDescriptionCap {
			t.Errorf("%s: description has %d characters, over the %d a consumer publishes", path, n, traitDescriptionCap)
		}
		for name, child := range s.Properties {
			walk(path+"."+name, child)
		}
		if s.Items != nil {
			walk(path+"[]", *s.Items)
		}
		if s.AdditionalPropertiesSchema != nil {
			walk(path+".*", *s.AdditionalPropertiesSchema)
		}
	}
	schemas := map[string]map[string]oam.PropertySchema{}
	// A trait with no schema publishes no description.
	add := func(owner string, v any) {
		if p, ok := v.(oam.PropertySchemaProvider); ok {
			schemas[owner] = p.PropertySchema()
		}
	}
	for name, h := range registry.TraitHandlers() {
		add("trait "+name, h)
	}
	for name, r := range registry.TraitLoweringRules() {
		add("trait rule "+name, r)
	}
	for owner, props := range schemas {
		for name, s := range props {
			walk(owner+": "+name, s)
		}
	}
	if described == 0 {
		t.Fatal("no built-in trait property description to check")
	}
}
