package components_test

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/kurel"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
	"github.com/go-kure/launcher/pkg/oam/builtin/registry"
)

type schemaSource interface {
	PropertySchema() map[string]oam.PropertySchema
}

// registered are the handlers and lowering rules of the registry that publish a
// schema, by the set they are registered in and their name.
func registered() map[string]schemaSource {
	out := map[string]schemaSource{}
	add := func(set, name string, v any) {
		if s, ok := v.(schemaSource); ok {
			out[set+" "+name] = s
		}
	}
	for name, h := range registry.ComponentHandlers() {
		add("component", name, h)
	}
	for name, r := range registry.ComponentLoweringRules() {
		add("component rule", name, r)
	}
	for name, h := range registry.TraitHandlers() {
		add("trait", name, h)
	}
	for name, r := range registry.TraitLoweringRules() {
		add("trait rule", name, r)
	}
	for name, h := range registry.PolicyHandlers() {
		add("policy", name, h)
	}
	return out
}

// refs collects the address of every map, non-empty slice and pointer v holds,
// each with the path that leads to it.
func refs(v reflect.Value, path string, out map[uintptr]string) {
	switch v.Kind() {
	case reflect.Pointer:
		if !v.IsNil() {
			out[v.Pointer()] = path
			refs(v.Elem(), path, out)
		}
	case reflect.Interface:
		if !v.IsNil() {
			refs(v.Elem(), path, out)
		}
	case reflect.Slice:
		if v.Cap() > 0 {
			out[v.Pointer()] = path
		}
		for i := range v.Len() {
			refs(v.Index(i), fmt.Sprintf("%s[%d]", path, i), out)
		}
	case reflect.Map:
		if !v.IsNil() {
			out[v.Pointer()] = path
		}
		for it := v.MapRange(); it.Next(); {
			refs(it.Value(), fmt.Sprintf("%s.%v", path, it.Key()), out)
		}
	case reflect.Struct:
		for i := range v.NumField() {
			refs(v.Field(i), path+"."+v.Type().Field(i).Name, out)
		}
	default:
		// No other kind of a schema holds a reference.
	}
}

func requireNoSharedRefs(t *testing.T, a, b any) {
	t.Helper()
	first, second := map[uintptr]string{}, map[uintptr]string{}
	refs(reflect.ValueOf(a), "", first)
	refs(reflect.ValueOf(b), "", second)
	for addr, path := range first {
		if other, ok := second[addr]; ok {
			t.Fatalf("shared reference: %s and %s", path, other)
		}
	}
}

// scribble changes everything a reader can change in place: every map loses its
// keys and every slice and pointer its value.
func scribble(v reflect.Value) {
	switch v.Kind() {
	case reflect.Pointer:
		if !v.IsNil() {
			scribble(v.Elem())
			v.Elem().SetZero()
		}
	case reflect.Interface:
		if !v.IsNil() {
			scribble(v.Elem())
		}
	case reflect.Slice:
		for i := range v.Len() {
			scribble(v.Index(i))
			if v.Index(i).CanSet() {
				v.Index(i).SetZero()
			}
		}
	case reflect.Map:
		for _, key := range v.MapKeys() {
			// A map value is not addressable: what it refers to is changed
			// through the copy, and then the key is deleted.
			scribble(v.MapIndex(key))
			v.SetMapIndex(key, reflect.Value{})
		}
	case reflect.Struct:
		for i := range v.NumField() {
			scribble(v.Field(i))
		}
	default:
		// A scalar is changed by the slice or pointer that holds it.
	}
}

func TestSchemaCache_GivesWhatTheDerivationGives(t *testing.T) {
	cached := 0
	for name, s := range registered() {
		want, ok := components.UncachedSchema(s)
		if !ok {
			continue
		}
		cached++
		if got := s.PropertySchema(); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: the published schema is not what the derivation gives", name)
		}
	}
	// The pod, the workloads, the Gateway kinds and the other derived kinds.
	if cached < 50 {
		t.Fatalf("%d cached schemas, want at least 50", cached)
	}
}

// The components only: the schemas of this package are what the cache holds. A
// trait with a hand-written schema may hand out a part of a package variable.
func TestSchemaCache_AChangedSchemaDoesNotReachTheNextReader(t *testing.T) {
	t.Parallel()
	for name, s := range registered() {
		if !strings.HasPrefix(name, "component") {
			continue
		}
		t.Run(name, func(t *testing.T) {
			want := s.PropertySchema()
			got := s.PropertySchema()
			requireNoSharedRefs(t, want, got)
			scribble(reflect.ValueOf(got))
			if !reflect.DeepEqual(s.PropertySchema(), want) {
				t.Fatal("a change to a returned schema shows in the next one")
			}
		})
	}
}

// fill gives every field of a PropertySchema a value that holds a reference,
// two levels deep. A field of a kind it does not know fails the test.
func fill(t *testing.T, v reflect.Value, depth int, composite any) {
	t.Helper()
	switch v.Kind() {
	case reflect.Pointer:
		if depth == 0 {
			return
		}
		v.Set(reflect.New(v.Type().Elem()))
		fill(t, v.Elem(), depth-1, composite)
	case reflect.Interface:
		v.Set(reflect.ValueOf(composite))
	case reflect.Slice:
		if depth == 0 {
			return
		}
		v.Set(reflect.MakeSlice(v.Type(), 1, 1))
		fill(t, v.Index(0), depth-1, composite)
	case reflect.Map:
		if depth == 0 {
			return
		}
		v.Set(reflect.MakeMap(v.Type()))
		elem := reflect.New(v.Type().Elem()).Elem()
		fill(t, elem, depth-1, composite)
		key := reflect.New(v.Type().Key()).Elem()
		key.SetString("key")
		v.SetMapIndex(key, elem)
	case reflect.Struct:
		for i := range v.NumField() {
			fill(t, v.Field(i), depth, composite)
		}
	case reflect.String:
		v.SetString("value")
	case reflect.Bool:
		v.SetBool(true)
	default:
		t.Fatalf("no value for a field of kind %s: teach fill and the clone about it", v.Kind())
	}
}

func TestSchemaCache_CloneSharesNothing(t *testing.T) {
	composites := map[string]any{
		"a map":         map[string]any{"a": []any{map[string]any{"b": "c"}}},
		"a slice":       []any{map[string]any{"a": []any{"b"}}},
		"a string map":  map[string]string{"a": "b"},
		"a string list": []string{"a"},
	}
	for name, composite := range composites {
		t.Run(name, func(t *testing.T) {
			var s oam.PropertySchema
			fill(t, reflect.ValueOf(&s).Elem(), 4, composite)
			// The composite value itself must not reach the clone either.
			in := map[string]oam.PropertySchema{"p": s}
			out := components.CloneSchemas(in)
			if !reflect.DeepEqual(out, in) {
				t.Fatal("the clone differs from the schema")
			}
			requireNoSharedRefs(t, in, out)
		})
	}
}

func TestSchemaCache_CloneKeepsNilAndEmpty(t *testing.T) {
	in := map[string]oam.PropertySchema{
		"nil": {},
		"empty": {
			Enum:       []any{},
			Default:    map[string]any{},
			Properties: map[string]oam.PropertySchema{},
			BoundedBy:  []oam.RefusalClass{},
			GatedPaths: map[string]string{},
		},
	}
	// DeepEqual tells a nil map or slice from an empty one.
	if out := components.CloneSchemas(in); !reflect.DeepEqual(out, in) {
		t.Fatalf("got %#v", out)
	}
	if components.CloneSchemas(nil) != nil {
		t.Fatal("a nil map of schemas is no longer nil")
	}
}

// Not parallel: it counts the allocations of the process.
func TestSchemaCache_DerivedDefaultsRulesAreBuiltOnce(t *testing.T) {
	components.DerivedDefaultsRules()
	// A copy of the built map takes a handful of allocations. Building the
	// rules again reads each type's whole schema, which takes thousands.
	if n := testing.AllocsPerRun(10, func() { components.DerivedDefaultsRules() }); n > 20 {
		t.Fatalf("%v allocations for a later call: the rules were built again", n)
	}
}

// Not parallel: it reads a count that any derivation in this binary moves.
func TestSchemaCache_ASecondRegistryBuildDerivesNothing(t *testing.T) {
	build := func() {
		kurel.NewBuiltinTransformer()
		for _, s := range registered() {
			s.PropertySchema()
		}
	}
	build()
	before := components.APIFieldsCalls()
	if before == 0 {
		t.Fatal("no derivation was counted")
	}
	build()
	if after := components.APIFieldsCalls(); after != before {
		t.Fatalf("the second build derived %d struct types", after-before)
	}
}
