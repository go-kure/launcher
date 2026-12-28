package components_test

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	certv1 "github.com/cert-manager/cert-manager/pkg/apis/certmanager/v1"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
	"github.com/go-kure/launcher/pkg/oam/builtin/registry"
)

// No kind publishes "" at a field whose object would carry it to a CRD whose
// fixed set lacks it (go-kure/launcher#2131): the build would take what the API
// server refuses.
func TestKindEnums_NoEmptyStringTheCRDRefuses(t *testing.T) {
	t.Parallel()
	typesOf := enumKindTypes(t)
	handlers := registry.ComponentHandlers()
	walked := map[string]bool{}
	for kind, handler := range handlers {
		p, ok := handler.(oam.PropertySchemaProvider)
		if !ok {
			continue
		}
		schema := p.PropertySchema()
		for _, f := range setsAtEveryDepth(schema) {
			walked[kind+"."+strings.Join(f.path, ".")] = true
		}
		for _, path := range refusedEmpty(t, typesOf[kind], schema) {
			t.Errorf("%s.%s: publishes \"\", which the object carries and the CRD's set lacks", kind, path)
		}
	}
	// The walk reached the kinds: an empty registry would pass the loop above.
	const known = "additionalOutputFormats[].type"
	if !walked["certificate."+known] {
		t.Fatalf("the walk did not reach certificate.%s", known)
	}

	// The control: one "" put back into a registered kind's schema is found.
	cert := handlers["certificate"].(oam.PropertySchemaProvider).PropertySchema()
	cert["additionalOutputFormats"].Items.Properties["type"] = oam.PropertySchema{Enum: []any{"DER", ""}}
	got := refusedEmpty(t, typesOf["certificate"], cert)
	if want := []string{known}; !slices.Equal(got, want) {
		t.Errorf("control: %q, want %q", got, want)
	}
}

// The walk goes below a map's values too, where goField follows it.
func TestKindEnums_EmptyStringWalkReachesMapValues(t *testing.T) {
	t.Parallel()
	type value struct {
		Format certv1.CertificateOutputFormatType `json:"type"`
	}
	type spec struct {
		ByName map[string]value `json:"byName"`
	}
	set := oam.PropertySchema{Enum: []any{"DER", ""}}
	schema := map[string]oam.PropertySchema{"byName": {
		AdditionalPropertiesSchema: &oam.PropertySchema{Properties: map[string]oam.PropertySchema{"type": set}},
	}}
	fields := setsAtEveryDepth(schema)
	if len(fields) != 1 || strings.Join(fields[0].path, ".") != "byName.*.type" {
		t.Fatalf("sets = %v, want the one at byName.*.type", fields)
	}
	if owner, name := goField([]reflect.Type{reflect.TypeFor[spec]()}, fields[0].path); owner != reflect.TypeFor[value]() || name != "type" {
		t.Errorf("goField = %v %q, want the value type's type", owner, name)
	}
}

// setsAtEveryDepth is the fixed sets of schema, those below a map's values
// included, a "*" for the key.
func setsAtEveryDepth(schema map[string]oam.PropertySchema) []enumField {
	var out []enumField
	var walk func(path []string, node oam.PropertySchema)
	walk = func(path []string, node oam.PropertySchema) {
		if len(node.Enum) > 0 {
			out = append(out, enumField{path: path, enum: node.Enum})
		}
		for _, key := range slices.Sorted(maps.Keys(node.Properties)) {
			walk(append(slices.Clone(path), key), node.Properties[key])
		}
		if node.Items != nil {
			list := slices.Clone(path)
			list[len(list)-1] += "[]"
			walk(list, *node.Items)
		}
		if node.AdditionalPropertiesSchema != nil {
			walk(append(slices.Clone(path), "*"), *node.AdditionalPropertiesSchema)
		}
	}
	for _, key := range slices.Sorted(maps.Keys(schema)) {
		walk([]string{key}, schema[key])
	}
	return out
}

// refusedEmpty is the paths of schema, the schema of a kind of one of types, whose
// enum holds a "" the API server would get and refuse.
func refusedEmpty(t *testing.T, types []reflect.Type, schema map[string]oam.PropertySchema) []string {
	t.Helper()
	var out []string
	for _, f := range setsAtEveryDepth(schema) {
		if !slices.Contains(f.enum, any("")) {
			continue
		}
		path := strings.Join(f.path, ".")
		owner, name := goField(types, f.path)
		switch {
		case owner == nil:
			t.Errorf("%s: publishes \"\" and no Go field is known for it", path)
		case components.CRDRefusesEmpty(owner, name):
			out = append(out, path)
		}
	}
	return out
}

// crdRefuses says the API server would refuse a "" at path of a kind of one of
// types.
func crdRefuses(types []reflect.Type, path []string) bool {
	owner, name := goField(types, path)
	return owner != nil && components.CRDRefusesEmpty(owner, name)
}

// goField is the struct that declares the field at path in the first of types
// that has one, and the field's json name.
func goField(types []reflect.Type, path []string) (reflect.Type, string) {
next:
	for _, at := range types {
		var owner reflect.Type
		var name string
		for _, segment := range path {
			// A map's key: the walk goes on in its value type. A set on the value
			// itself has no field of its own.
			if segment == "*" {
				if at = components.BaseType(at); at.Kind() != reflect.Map {
					continue next
				}
				at = at.Elem()
				owner, name = nil, ""
				continue
			}
			var list bool
			name, list = strings.CutSuffix(segment, "[]")
			var below reflect.Type
			if at = components.BaseType(at); at.Kind() == reflect.Struct {
				components.EachJSONField(at, func(o reflect.Type, n string, f reflect.StructField) {
					if n == name {
						owner, below = o, components.BaseType(f.Type)
					}
				})
			}
			if below == nil {
				continue next
			}
			if list {
				below = below.Elem()
			}
			at = below
		}
		return owner, name
	}
	return nil, ""
}
