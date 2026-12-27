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

	names := slices.Sorted(maps.Keys(published))
	names = slices.AppendSeq(names, maps.Keys(builtinComponentHandlers()))
	names = slices.AppendSeq(names, maps.Keys(builtinComponentLoweringRules()))
	slices.Sort(names)

	for _, name := range slices.Compact(names) {
		got, ok := tr.ComponentSchema(name)
		if !ok {
			t.Errorf("ComponentSchema(%q) = false", name)
			continue
		}
		if !reflect.DeepEqual(got, published[name]) {
			t.Errorf("ComponentSchema(%q) differs from HandlerSchemas().Components[%q]", name, name)
		}
	}
}
