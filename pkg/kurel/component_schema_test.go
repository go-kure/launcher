package kurel

import (
	"maps"
	"reflect"
	"slices"
	"testing"

	"github.com/go-kure/launcher/pkg/oam/shipped"
)

// TestComponentSchema_EqualsHandlerSchemas holds Transformer.ComponentSchema to
// HandlerSchemas().Components for every component type kurel ships: built-in handlers
// and lowering rules, definitions and models. It shows that the two answer the same,
// and not that a schema is right: they read it through the same code.
func TestComponentSchema_EqualsHandlerSchemas(t *testing.T) {
	t.Parallel()
	tr := NewBuiltinTransformer()
	if _, err := shipped.Load(tr); err != nil {
		t.Fatal(err)
	}
	published := tr.HandlerSchemas().Components

	// The names are listed apart from the published map, so that a type the map
	// lacks is still asked for.
	names := slices.Sorted(maps.Keys(published))
	names = slices.AppendSeq(names, maps.Keys(builtinComponentHandlers()))
	// The lowering rules, built-in and shipped models.
	names = append(names, tr.LowerableTypes().ComponentTypes...)
	definitions, err := shipped.Definitions()
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range definitions {
		names = append(names, d.Handler.TypeName())
	}
	slices.Sort(names)

	for _, name := range slices.Compact(names) {
		got, ok := tr.ComponentSchema(name)
		want, present := published[name]
		if ok != present || !reflect.DeepEqual(got, want) {
			t.Errorf("ComponentSchema(%q) = %v properties, %v; HandlerSchemas().Components holds %v, %v",
				name, len(got), ok, len(want), present)
		}
	}
}
