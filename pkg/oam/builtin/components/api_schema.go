package components

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"unicode"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/go-kure/launcher/pkg/oam"
)

// This file derives the property schema of a Kubernetes API type from the type
// itself (go-kure/launcher#1946): the field names and value types from its json
// tags, the descriptions from its SwaggerDoc. What launcher adds to a type is
// stated here (the fixed value sets) or by the schema that holds the fields (the
// fields a kind refuses, the feature gates). A Flux type has no SwaggerDoc:
// helmActionSchema takes its descriptions from the CRD.
//
// Every object is open and no field is required: the strict decode stays the one
// check on which keys a document may write, in any spelling it reads.

// descriptionCap is the most bytes a published description holds.
const descriptionCap = 400

// apiSchema is the schema of a value of the API type typ, described by desc.
func apiSchema(typ reflect.Type, desc string) oam.PropertySchema {
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	s := oam.PropertySchema{Description: desc, GoValue: true}
	switch typ {
	case reflect.TypeFor[resource.Quantity]():
		s.Types = []oam.PropertyType{oam.PropertyTypeString, oam.PropertyTypeNumber}
		return s
	case reflect.TypeFor[intstr.IntOrString]():
		s.Types = []oam.PropertyType{oam.PropertyTypeInteger, oam.PropertyTypeString}
		return s
	case reflect.TypeFor[metav1.Time](), reflect.TypeFor[metav1.Duration]():
		s.Type = oam.PropertyTypeString
		return s
	case reflect.TypeFor[metav1.ObjectMeta]():
		return apiMetadata(desc)
	}
	switch typ.Kind() {
	case reflect.Struct:
		s.Type, s.AdditionalProperties = oam.PropertyTypeObject, true
		s.Properties = apiFields(typ)
	case reflect.Slice:
		s.Type = oam.PropertyTypeArray
		items := apiSchema(typ.Elem(), apiElementDoc(typ.Elem(), "One entry of the list."))
		s.Items = &items
	case reflect.Map:
		s.Type = oam.PropertyTypeObject
		value := apiSchema(typ.Elem(), apiElementDoc(typ.Elem(), "The value of one key."))
		s.AdditionalPropertiesSchema = &value
	case reflect.String:
		s.Type = oam.PropertyTypeString
	case reflect.Bool:
		s.Type = oam.PropertyTypeBoolean
	case reflect.Int, reflect.Int32, reflect.Int64:
		s.Type = oam.PropertyTypeInteger
	default:
		// No field of a published type is of another kind: the node declares no
		// type, and TestPodSchemas_CoverAPITypes fails on it.
	}
	return s
}

// apiFields are the schemas of the fields of the struct type typ, by json name,
// an embedded struct's fields among them.
func apiFields(typ reflect.Type) map[string]oam.PropertySchema {
	docs := swaggerDoc(typ)
	fields := map[string]oam.PropertySchema{}
	for f := range typ.Fields() {
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		switch {
		case name == "" && f.Anonymous:
			maps.Copy(fields, apiFields(f.Type))
		case name != "" && name != "-":
			field := apiSchema(f.Type, shortDescription(docs[name]))
			if set, ok := apiFieldEnums[typ.Name()+"."+name]; ok {
				set = slices.Clone(set) // the table's slice is not a caller's to write
				if field.Items != nil {
					field.Items.Enum = set
				} else {
					field.Enum = set
				}
			}
			fields[name] = field
		}
	}
	if typ == reflect.TypeFor[corev1.NodeSelectorTerm]() {
		narrowMatchFields(fields)
	}
	return fields
}

// narrowMatchFields holds the operator of a node field selector to the two the
// API server takes there, of the set a label expression takes.
func narrowMatchFields(term map[string]oam.PropertySchema) {
	list := term["matchFields"]
	item := *list.Items
	item.Properties = maps.Clone(item.Properties)
	operator := item.Properties["operator"]
	// "" is listed as the strict decode takes it.
	operator.Enum = enumValues(orEmpty([]corev1.NodeSelectorOperator{corev1.NodeSelectorOpIn, corev1.NodeSelectorOpNotIn}))
	item.Properties["operator"] = operator
	list.Items = &item
	term["matchFields"] = list
}

// apiMetadata is the schema of an ObjectMeta a template holds: the two maps an
// author writes there. Its other fields stay open.
func apiMetadata(desc string) oam.PropertySchema {
	docs := swaggerDoc(reflect.TypeFor[metav1.ObjectMeta]())
	stringMap := reflect.TypeFor[map[string]string]()
	return oam.PropertySchema{
		Type: oam.PropertyTypeObject, AdditionalProperties: true, GoValue: true,
		Description: desc,
		Properties: map[string]oam.PropertySchema{
			"labels":      apiSchema(stringMap, shortDescription(docs["labels"])),
			"annotations": apiSchema(stringMap, shortDescription(docs["annotations"])),
		},
	}
}

// withAPIFields declares on prop, a structured property or a list of them, the
// fields derived has for it. prop keeps its description, enum and gates; a
// scalar property is returned as it is.
func withAPIFields(prop, derived oam.PropertySchema) oam.PropertySchema {
	switch {
	case prop.Type == oam.PropertyTypeObject && derived.Properties != nil:
		prop.Properties, prop.GoValue = derived.Properties, true
	case prop.Type == oam.PropertyTypeArray && prop.Items != nil && derived.Items.Properties != nil:
		item := *prop.Items
		item.Properties, item.GoValue = derived.Items.Properties, true
		prop.Items, prop.GoValue = &item, true
	}
	return prop
}

// apiFieldDoc is the description of the field of typ whose json name is name.
func apiFieldDoc(typ reflect.Type, name string) string {
	return shortDescription(swaggerDoc(typ)[name])
}

// swaggerDoc is what typ says of its fields, "" holding what it says of itself.
func swaggerDoc(typ reflect.Type) map[string]string {
	if doc, ok := reflect.Zero(typ).Interface().(interface{ SwaggerDoc() map[string]string }); ok {
		return doc.SwaggerDoc()
	}
	return nil
}

// apiElementDoc describes an element of the type typ: what a struct says of
// itself, else fallback.
func apiElementDoc(typ reflect.Type, fallback string) string {
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	if typ.Kind() == reflect.Struct {
		if d := shortDescription(swaggerDoc(typ)[""]); d != "" {
			return d
		}
	}
	return fallback
}

// shortDescription is doc cut to descriptionCap: whole sentences where one ends
// within it, else whole words and an ellipsis.
func shortDescription(doc string) string {
	if len(doc) <= descriptionCap {
		return doc
	}
	head := doc[:descriptionCap]
	for end := strings.LastIndex(head, ". "); end > 0; end = strings.LastIndex(head[:end], ". ") {
		if next := []rune(doc[end+2:]); len(next) > 0 && unicode.IsUpper(next[0]) {
			return doc[:end+1]
		}
	}
	const ellipsis = "..."
	head = head[:descriptionCap-len(ellipsis)]
	return head[:strings.LastIndex(head, " ")] + ellipsis
}
