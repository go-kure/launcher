package oam_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// go-kure/launcher#2131: a !!binary value that the YAML library cannot decode is
// refused with its place and never its value. The library's own error names no line.

const notBase64Refusal = "a !!binary value that is not base64 is not allowed"

func TestAuthoredDocuments_RefuseBinaryThatIsNotBase64(t *testing.T) {
	application := func(properties string) func() error {
		return func() error { _, err := oam.Parse(applicationWith(properties)); return err }
	}
	platform := func(spec string) func() error {
		return func() error { _, err := parseProfileSpec(spec); return err }
	}
	for _, tc := range []struct {
		name  string
		read  func() error
		place string
		line  int
	}{
		{"an application value", application("        stringData:\n          k: !!binary pa55word$\n"),
			"spec.components[0].properties.stringData.k: ", 11},
		{"an application list item", application("        extra:\n          - a\n          - !!binary pa55word$\n"),
			"spec.components[0].properties.extra[1]: ", 12},
		{"an application key", application("        stringData:\n          !!binary pa55word$: v\n"),
			"spec.components[0].properties.stringData: ", 11},
		{"an anchored value read twice", application("        stringData:\n          a: &v !!binary pa55word$\n          b: *v\n"),
			"spec.components[0].properties.stringData.a: ", 11},
		// 01 and 1 are one key to the first decode and two texts to the second, which reads the value.
		{"a value only the second decode reads", application("        stringData:\n          <<: {01: !!binary pa55word$}\n          1: ok\n"),
			"spec.components[0].properties.stringData.<<.01: ", 11},
		{"a platform value", platform("facts:\n  region: !!binary pa55word$"), "spec.facts.region: ", 0},
		{"a platform key", platform("facts:\n  !!binary pa55word$: eu"), "spec.facts: ", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.read()
			if err == nil {
				t.Fatal("want the document refused, got none")
			}
			if want := tc.place + "line "; !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), notBase64Refusal) {
				t.Errorf("error = %q\nwant it to say %q and %q", err, want, notBase64Refusal)
			}
			if strings.Contains(err.Error(), "pa55word") {
				t.Errorf("the error holds the value: %q", err)
			}
			var located interface{ Line() int }
			switch {
			case !errors.As(err, &located):
				t.Errorf("error = %#v, has no line", err)
			case tc.line != 0 && located.Line() != tc.line:
				t.Errorf("line = %d, want %d", located.Line(), tc.line)
			}
		})
	}
}

// Only the library's own error is given a place: an unknown field that holds its
// words keeps its refusal.
func TestDecodeAuthored_KeepsErrorThatQuotesTheBinaryError(t *testing.T) {
	var v struct {
		A string `yaml:"a"`
	}
	err := oam.DecodeAuthored([]byte("\"!!binary value contains invalid base64 data\": !!binary pa55word$\n"), &v)
	if err == nil || !strings.Contains(err.Error(), "not found in type") || strings.Contains(err.Error(), notBase64Refusal) {
		t.Errorf("error = %v, want the unknown field refused", err)
	}
}

// The decode skips a merged value for a key written beside the merge, so such a
// value is no reason to refuse the document.
func TestParse_KeepsDocumentWhoseBadBinaryIsNotDecoded(t *testing.T) {
	app, err := oam.Parse(applicationWith("        stringData:\n          <<: {k: !!binary pa55word$}\n          k: ok\n"))
	if err != nil {
		t.Fatal(err)
	}
	stringData := app.Spec.Components[0].Properties["stringData"].(map[string]any)
	if stringData["k"] != "ok" {
		t.Errorf("stringData = %q, want k: ok", stringData)
	}
}

// The library judges the base64, so line breaks in it stay allowed.
func TestParse_KeepsBinaryOverSeveralLines(t *testing.T) {
	app, err := oam.Parse(applicationWith("        stringData:\n          a: !!binary |\n            aGVsbG8g\n            d29ybGQ=\n"))
	if err != nil {
		t.Fatal(err)
	}
	stringData := app.Spec.Components[0].Properties["stringData"].(map[string]any)
	if stringData["a"] != "hello world" {
		t.Errorf("stringData = %q, want a: hello world", stringData)
	}
}
