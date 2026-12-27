package kurel

import (
	"maps"
	"reflect"
	"slices"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/registry"
	"github.com/go-kure/launcher/pkg/oam/shipped"
)

// TestComponentPropertySchema_EqualsHandlerSchemas holds
// Transformer.ComponentPropertySchema to HandlerSchemas().Components for every
// component type kurel ships: built-in handlers and lowering rules, definitions and
// models, each asked by its identity and, where one type alone claims it, by its short
// name. It shows that the two answer the same, and not that a schema is right: they read
// it through the same code.
func TestComponentPropertySchema_EqualsHandlerSchemas(t *testing.T) {
	t.Parallel()
	tr := NewBuiltinTransformer()
	if _, err := shipped.Load(tr); err != nil {
		t.Fatal(err)
	}
	published := tr.HandlerSchemas().Components

	// The identities are listed apart from the published map, so that a type the map
	// lacks is still asked for.
	identities := registry.ComponentTypeIDs()
	definitions, err := shipped.Definitions()
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range definitions {
		identities[d.Handler.TypeName()] = d.Handler.Identity()
	}
	models, err := shipped.Models()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range models {
		identities[m.Model.Key()] = m.Model.Identity()
	}
	for _, key := range slices.Sorted(maps.Keys(published)) {
		if _, ok := identities[key]; !ok {
			t.Errorf("HandlerSchemas().Components holds %q, which no identity is listed for", key)
		}
	}

	claims := map[string]int{}
	for _, id := range identities {
		claims[id.ShortName()]++
	}
	check := func(ref string, want map[string]oam.PropertySchema) {
		if got := tr.ComponentPropertySchema(ref); !reflect.DeepEqual(got, want) {
			t.Errorf("ComponentPropertySchema(%q) = %d properties; want %d", ref, len(got), len(want))
		}
	}
	for _, key := range slices.Sorted(maps.Keys(identities)) {
		id := identities[key]
		check(id.String(), published[key])
		if claims[id.ShortName()] == 1 {
			check(id.ShortName(), published[key])
		}
	}
}
