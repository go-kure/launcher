package components_test

import (
	"maps"
	"slices"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
	"github.com/go-kure/launcher/pkg/oam/builtin/registry"
)

// Each entry of ownFieldTexts is what its field publishes, in place of the
// type's text. The texts are spelled out here, so that a removed or changed
// entry fails.
func TestAPIDescriptions_OwnTextsArePublished(t *testing.T) {
	handlers := registry.ComponentHandlers()
	published := func(kind string) map[string]oam.PropertySchema {
		return handlers[kind].(oam.PropertySchemaProvider).PropertySchema()
	}
	cases := map[string]struct {
		node oam.PropertySchema
		want string
	}{
		"AzureDiskVolumeSource.cachingMode": {
			published("persistentvolume")["azureDisk"].Properties["cachingMode"],
			"The host caching mode, one of the listed values.",
		},
		"Validation.reason": {
			published("validatingadmissionpolicy")["validations"].Items.Properties["reason"],
			"Why the validation failed, one of the listed values.",
		},
	}
	for key, tc := range cases {
		if tc.node.Description != tc.want {
			t.Errorf("%s: published as %q, want %q", key, tc.node.Description, tc.want)
		}
	}
	if got, want := slices.Sorted(maps.Keys(components.OwnFieldTexts)), slices.Sorted(maps.Keys(cases)); !slices.Equal(got, want) {
		t.Errorf("ownFieldTexts holds %v, and this test holds %v to their text", got, want)
	}
}

// A node a full-depth kind publishes says what its API type says of the field,
// where the type has a text, never only that the value is one of its set
// (go-kure/launcher#2069).
func TestAPIDescriptions_NoPlaceholderWhereTheTypeHasAText(t *testing.T) {
	t.Parallel()
	handlers := registry.ComponentHandlers()
	held := 0
	var walk func(string, oam.PropertySchema, oam.PropertySchema)
	walk = func(at string, node, derived oam.PropertySchema) {
		if derived.Description != "" {
			held++
			if node.Description == components.ListedValueText || node.Description == components.ListedValuesText {
				t.Errorf("%s: published as %q, and its type says %q", at, node.Description, derived.Description)
			}
		}
		for _, key := range slices.Sorted(maps.Keys(node.Properties)) {
			walk(at+"."+key, node.Properties[key], derived.Properties[key])
		}
		if node.Items != nil && derived.Items != nil {
			walk(at+"[]", *node.Items, *derived.Items)
		}
		if node.AdditionalPropertiesSchema != nil && derived.AdditionalPropertiesSchema != nil {
			walk(at+".k", *node.AdditionalPropertiesSchema, *derived.AdditionalPropertiesSchema)
		}
	}
	for _, kind := range slices.Sorted(maps.Keys(components.APIDepthKinds)) {
		provider, ok := handlers[kind].(oam.PropertySchemaProvider)
		if !ok {
			t.Fatalf("%s: no component handler with a schema", kind)
		}
		schema := provider.PropertySchema()
		derived := components.APIFields(components.APIDepthKinds[kind])
		for _, key := range slices.Sorted(maps.Keys(schema)) {
			walk(kind+" "+key, schema[key], derived[key])
		}
	}
	// A walk that pairs no node with its type's text proves nothing.
	if held < 1000 {
		t.Errorf("held %d nodes to a text of their type, want the fields of the pod specs and more", held)
	}
}
