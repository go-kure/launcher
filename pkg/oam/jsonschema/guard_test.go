package jsonschema

import (
	"reflect"
	"strconv"
	"testing"

	"github.com/go-kure/kure/pkg/stack"

	"github.com/go-kure/launcher/pkg/oam"
)

// notWritten holds the fields that are not in the output, each with its reason.
var notWritten = map[string]string{
	"PropertySchema.GoValue":                  "says how a handler decodes a value; no keyword states the letter case it reads (README)",
	"TypeCatalogEntry.Position":               "it is where the entry sits in TypeSchemas",
	"TypeCatalogEntry.Key":                    "it is where the entry sits in TypeSchemas",
	"TypeCatalogEntry.ShortName":              "it is the leading label of the qualified name",
	"ContractMetadata.RequiredCapabilityKeys": "names capability bindings, which the kurel rebuild removes",
	"ContractMetadata.Prerequisites":          "a fact of a build, not of the type's properties",
	"ContractMetadata.Readiness":              "a fact of a build, not of the type's properties",
	"PlatformNeed.Capability":                 "the group of its Kinds, which are written",
}

type contractProbe struct{ md oam.ContractMetadata }

func (p contractProbe) CanHandle(string) bool                  { return true }
func (p contractProbe) ContractMetadata() oam.ContractMetadata { return p.md }
func (p contractProbe) ToApplicationConfig(*oam.Component, string) (stack.ApplicationConfig, error) {
	return nil, nil
}

// TestEveryFieldReachesTheOutput fails when a field of a type the conversion
// reads changes and the output does not, so a field added later cannot be left
// out unnoticed.
func TestEveryFieldReachesTheOutput(t *testing.T) {
	object := func(t *testing.T, p map[string]oam.PropertySchema, e []oam.ExclusiveGroup, a []oam.AtLeastOneGroup) any {
		t.Helper()
		out, err := Object(p, e, a)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	checkFields(t, oam.PropertySchema{}, func(t *testing.T, v oam.PropertySchema) any {
		return object(t, map[string]oam.PropertySchema{"p": v}, nil, nil)
	})
	checkFields(t, oam.RequiredWhen{Key: "a", Equals: "b"}, func(t *testing.T, v oam.RequiredWhen) any {
		return object(t, map[string]oam.PropertySchema{"p": {RequiredWhen: &v}}, nil, nil)
	})
	checkFields(t, oam.ExclusiveGroup{Keys: []string{"a", "b"}}, func(t *testing.T, v oam.ExclusiveGroup) any {
		return object(t, nil, []oam.ExclusiveGroup{v}, nil)
	})
	checkFields(t, oam.AtLeastOneGroup{Keys: []string{"a"}}, func(t *testing.T, v oam.AtLeastOneGroup) any {
		return object(t, nil, nil, []oam.AtLeastOneGroup{v})
	})
	contract := func(t *testing.T, v oam.ContractMetadata) any {
		tr := oam.NewTransformer(nil, nil)
		tr.RegisterComponent("probe", contractProbe{v})
		all, err := Types(tr)
		if err != nil {
			t.Fatal(err)
		}
		return all.Components["probe"]
	}
	checkFields(t, oam.ContractMetadata{}, contract)
	// A need with a When is not written, so its other fields are read without one.
	checkFields(t, oam.PlatformNeed{Kinds: []string{"g/v1/K"}}, func(t *testing.T, v oam.PlatformNeed) any {
		return contract(t, oam.ContractMetadata{PlatformNeeds: []oam.PlatformNeed{v}})
	})
	checkFields(t, oam.TypeCatalogEntry{Position: oam.PositionTrait, Key: "a", QualifiedName: "a@v1"}, func(_ *testing.T, v oam.TypeCatalogEntry) any {
		out := map[string]any{}
		facts(out, v, oam.ContractMetadata{})
		return out
	})
}

// The kinds of the needs without a When are published sorted, each once.
func TestAPIKindsAreSortedAndOnce(t *testing.T) {
	tr := oam.NewTransformer(nil, nil)
	tr.RegisterComponent("probe", contractProbe{oam.ContractMetadata{PlatformNeeds: []oam.PlatformNeed{
		{Capability: "g", Kinds: []string{"g/v1/Z", "g/v1/A"}},
		{Capability: "g", Kinds: []string{"g/v1/A"}},
		{Capability: "h", When: "one use", Kinds: []string{"h/v1/K"}},
	}}})
	all, err := Types(tr)
	if err != nil {
		t.Fatal(err)
	}
	got, want := all.Components["probe"][KeyAPIKinds], []any{"g/v1/A", "g/v1/Z"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s = %v, want %v", KeyAPIKinds, got, want)
	}
}

func checkFields[T any](t *testing.T, base T, write func(*testing.T, T) any) {
	t.Helper()
	typ := reflect.TypeFor[T]()
	for i := range typ.NumField() {
		field := typ.Field(i)
		if !field.IsExported() {
			continue
		}
		name := typ.Name() + "." + field.Name
		t.Run(name, func(t *testing.T) {
			changed := base
			other(t, reflect.ValueOf(&changed).Elem().Field(i), 0)
			same := reflect.DeepEqual(write(t, base), write(t, changed))
			reason, excepted := notWritten[name]
			switch {
			case excepted && !same:
				t.Errorf("%s is listed as not written (%s) but changes the output", name, reason)
			case !excepted && same:
				t.Errorf("%s does not reach the output: write it, or list it in notWritten with a reason", name)
			}
		})
	}
}

// fillDepth bounds how far other fills a type that nests itself. It is enough to
// give a key group inside a list its keys.
const fillDepth = 4

// other sets v to a value it does not hold, filling nested types to fillDepth.
func other(t *testing.T, v reflect.Value, depth int) {
	t.Helper()
	switch v.Kind() {
	case reflect.String:
		v.SetString(v.String() + "x" + strconv.Itoa(depth))
	case reflect.Bool:
		v.SetBool(!v.Bool())
	case reflect.Int, reflect.Int64:
		v.SetInt(v.Int() + 1)
	case reflect.Interface:
		v.Set(reflect.ValueOf("y"))
	case reflect.Pointer:
		if depth < fillDepth {
			v.Set(reflect.New(v.Type().Elem()))
			other(t, v.Elem(), depth+1)
		}
	case reflect.Slice:
		if depth < fillDepth {
			v.Set(reflect.MakeSlice(v.Type(), 2, 2))
			other(t, v.Index(0), depth+1)
			other(t, v.Index(1), depth+2)
		}
	case reflect.Map:
		if depth < fillDepth {
			key, value := reflect.New(v.Type().Key()).Elem(), reflect.New(v.Type().Elem()).Elem()
			other(t, key, depth+1)
			other(t, value, depth+1)
			v.Set(reflect.MakeMap(v.Type()))
			v.SetMapIndex(key, value)
		}
	case reflect.Struct:
		for i := range v.NumField() {
			// A declaration holds one of Type and Types: a filled one holds Type.
			// A need with a When holds for one use only, and is not written.
			both := v.Type() == reflect.TypeFor[oam.PropertySchema]() && v.Type().Field(i).Name == "Types" ||
				v.Type() == reflect.TypeFor[oam.PlatformNeed]() && v.Type().Field(i).Name == "When"
			if v.Type().Field(i).IsExported() && !both {
				other(t, v.Field(i), depth+1)
			}
		}
	default:
		t.Fatalf("no test value for kind %s: add one here", v.Kind())
	}
}
