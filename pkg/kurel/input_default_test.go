package kurel

import (
	"context"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// A default is held to the rule a written value is held to.
func TestLoad_DefaultFitsItsInput(t *testing.T) {
	load := func(input string) error {
		_, err := LoadDocuments(context.Background(), [][]byte{[]byte(ownHeader +
			"Package\nmetadata: {name: shop.example.org, version: v1.0.0}\nspec:\n  inputs:\n    x: " + input + "\n  components: []\n")})
		return err
	}
	for input, want := range map[string]string{
		"{type: array, default: hello}":                                                "spec.inputs.x.default",
		"{type: integer, default: 1.5}":                                                "spec.inputs.x.default",
		"{type: integer, default: 1e19}":                                               "spec.inputs.x.default: is a whole number outside the 64-bit range",
		"{type: string, default: 7}":                                                   "spec.inputs.x.default",
		"{type: array, items: {type: integer}, default: [1e19]}":                       "spec.inputs.x.default[0]",
		"{type: object, properties: {n: {type: integer, default: 1.5}}}":               "spec.inputs.x.properties.n.default",
		"{types: [string, integer], default: 1e19}":                                    "outside the 64-bit range",
		"{type: object, properties: {n: {type: integer}}, default: {n: x}}":            "spec.inputs.x.default.n",
		"{type: object, additionalPropertiesSchema: {type: integer}, default: {k: x}}": "spec.inputs.x.default.k",
		"{type: object, default: []}":                                                  "spec.inputs.x.default",
		"{types: [array, string], items: {type: integer}, default: [1, x]}":            "spec.inputs.x.default[1]",
	} {
		err := load(input)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want it to hold %q", input, err, want)
		}
	}
	for _, input := range []string{
		"{type: integer, default: 2.0}",
		"{type: number, default: 1e19}",
		"{types: [string, integer], default: 1}",
		"{types: [integer, number], default: 1e19}",
		"{type: image, default: {repository: web, tag: \"1\"}}",
		"{type: object, additionalPropertiesSchema: {type: integer}, default: {free: 1}}",
		"{type: array, default: [1, a, null]}",
		// A null for a declared item or field is left as it is: it has no type to miss.
		"{type: array, items: {type: integer}, default: [null]}",
		"{type: object, properties: {n: {type: integer}}, default: {n: null}}",
		"{type: object, default: {free: 1}}",
		"{type: object, properties: {n: {type: integer}}, default: {other: x}}",
		"{type: string, enum: [a], default: b}",
		"{type: array, items: {type: string, enum: [a]}, default: [b]}",
	} {
		if err := load(input); err != nil {
			t.Errorf("%s: %v", input, err)
		}
	}
}

// A Go program's maps are read as a document's are: a typed one is held to the
// declared fields, and one with a key that is no string is free-form content.
func TestValidateInputDefault_Maps(t *testing.T) {
	object := oam.PropertySchema{Type: oam.PropertyTypeObject}
	counted := oam.PropertySchema{Type: oam.PropertyTypeObject, Properties: map[string]oam.PropertySchema{"n": {Type: oam.PropertyTypeInteger}}}
	err := oam.ValidateInputDefault(counted, map[string]float64{"n": 1e19}, "d")
	if err == nil || !strings.Contains(err.Error(), "d.n") {
		t.Errorf("typed map: err = %v", err)
	}
	if err := oam.ValidateInputDefault(object, map[any]any{nil: "x"}, "d"); err != nil {
		t.Errorf("free-form map with a null key: %v", err)
	}
	if err := oam.ValidateInputDefault(counted, map[any]any{nil: "x"}, "d"); err == nil {
		t.Error("a null key under declared fields: accepted")
	}
}

// An integer input takes no whole number outside the 64-bit range from a values
// file, and the refusal names the file and no value.
func TestCheckValues_IntegerRange(t *testing.T) {
	pkg := loadFiles(t, map[string]string{"package.yaml": ownHeader + `Package
metadata: {name: shop.example.org, version: v1.0.0}
spec:
  inputs:
    count: {type: integer}
    nested: {type: object, properties: {list: {type: array, items: {type: integer}}}}
  components: []
`})
	for values, want := range map[string]string{
		"count: 1e19\n":             "inputs.count",
		"nested: {list: [-1e19]}\n": "inputs.nested.list[0]",
	} {
		err := CheckValues(context.Background(), pkg, Values{Files: []ValuesFile{{Name: "v.yaml", Data: []byte(values)}}}, ProfileSource{})
		if err == nil {
			t.Errorf("%q: accepted", values)
			continue
		}
		msg := err.Error()
		if !strings.Contains(msg, want) || !strings.Contains(msg, "64-bit range") || !strings.Contains(msg, "v.yaml") || strings.Contains(msg, "e+19") {
			t.Errorf("%q: %v", values, err)
		}
	}
}
