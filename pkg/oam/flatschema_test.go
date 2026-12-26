package oam

import (
	stderrors "errors"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/go-kure/launcher/pkg/errors"
)

// --- kurel parameters: rich fields rejected by key presence ---

// packageWithParamField builds a Package document with a single string parameter
// carrying one extra field line (e.g. `enum: []`).
func packageWithParamField(extra string) string {
	return `
apiVersion: launcher.gokure.dev/v1alpha1
kind: Package
metadata:
  name: my-app
spec:
  parameters:
  - name: mode
    type: string
    ` + extra + `
`
}

func TestParsePackage_RejectsRichParamFields(t *testing.T) {
	// Includes zero-value cases (enum: [], properties: {}, items: null,
	// additionalProperties: false) that a decoded-value check could not distinguish
	// from "omitted". They must be rejected by key presence at decode time.
	cases := map[string]string{
		"enum":                       `enum: ["dev", "prod"]`,
		"enum-empty":                 `enum: []`,
		"properties-empty":           `properties: {}`,
		"items-null":                 `items: null`,
		"additionalProperties-false": `additionalProperties: false`,
		"additionalProperties-true":  `additionalProperties: true`,
		"exclusive-empty":            `exclusive: []`,
		"gatedPaths-empty":           `gatedPaths: {}`,
		"valueGatedPaths-empty":      `valueGatedPaths: {}`,
		"valueGatedPaths":            `valueGatedPaths: {a: {dev: SomeGate}}`,
		"valueGates":                 `valueGates: {dev: SomeGate}`,
		"valueGates-empty":           `valueGates: {}`,
	}
	for name, extra := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := ParsePackage([]byte(packageWithParamField(extra)))
			if err == nil {
				t.Fatalf("expected error for kurel param with %s, got nil", name)
			}
			var parseErr *errors.ParseError
			if !stderrors.As(err, &parseErr) {
				t.Errorf("expected *errors.ParseError, got %T: %v", err, err)
			}
		})
	}
}

func TestParsePackage_RejectsUnknownParamField(t *testing.T) {
	// An unknown/misspelled field is no longer caught by KnownFields (the custom
	// unmarshaler bypasses it); the allow-set must reproduce that strictness.
	_, err := ParsePackage([]byte(packageWithParamField("bogusfield: x")))
	if err == nil {
		t.Fatal("expected error for unknown param field, got nil")
	}
	var parseErr *errors.ParseError
	if !stderrors.As(err, &parseErr) {
		t.Errorf("expected *errors.ParseError, got %T: %v", err, err)
	}
}

func TestParsePackage_NamelessParamItem_ValidationError(t *testing.T) {
	// An empty-mapping list item (`- {}`) passes the key guard (no keys) and decodes
	// to a zero ParameterDecl, which validatePackage rejects as "name is required" —
	// a ValidationError, not a ParseError. This proves the guard forwards a nameless
	// param to semantic validation rather than turning it into a parse error.
	// (A truly null item, `- null`, is dropped entirely by yaml.v3 both before and
	// after this change — preserved behavior, nothing to assert.)
	input := `
apiVersion: launcher.gokure.dev/v1alpha1
kind: Package
metadata:
  name: my-app
spec:
  parameters:
  - {}
`
	_, err := ParsePackage([]byte(input))
	if err == nil {
		t.Fatal("expected error for nameless parameter list item, got nil")
	}
	var valErr *errors.ValidationError
	if !stderrors.As(err, &valErr) {
		t.Fatalf("expected *errors.ValidationError, got %T: %v", err, err)
	}
	if !strings.Contains(err.Error(), "name") {
		t.Errorf("error should mention the missing name, got: %v", err)
	}
}

func TestParsePackage_ResolvesParamAlias(t *testing.T) {
	// An aliased parameter item (`- *base`) must resolve to its mapping and decode
	// like plain yaml.v3 — reaching semantic validation (here: duplicate name),
	// not being rejected as a parse error for "not a mapping".
	input := `
apiVersion: launcher.gokure.dev/v1alpha1
kind: Package
metadata:
  name: my-app
spec:
  parameters:
  - &base
    name: a
    type: string
  - *base
`
	_, err := ParsePackage([]byte(input))
	if err == nil {
		t.Fatal("expected duplicate-name error for aliased param, got nil")
	}
	var valErr *errors.ValidationError
	if !stderrors.As(err, &valErr) {
		t.Fatalf("expected *errors.ValidationError (proving the alias decoded), got %T: %v", err, err)
	}
	if !strings.Contains(err.Error(), "duplicate") {
		t.Errorf("expected duplicate-name error, got: %v", err)
	}
}

// --- PropertySchema is now YAML-decodable ---

func TestPropertySchema_YAMLDecode(t *testing.T) {
	const doc = `
type: string
description: a mode
required: true
default: dev
`
	var ps PropertySchema
	if err := yaml.Unmarshal([]byte(doc), &ps); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if ps.Type != PropertyTypeString {
		t.Errorf("Type = %q, want string", ps.Type)
	}
	if ps.Description != "a mode" || !ps.Required || ps.Default != "dev" {
		t.Errorf("fields not preserved: %+v", ps)
	}
}
