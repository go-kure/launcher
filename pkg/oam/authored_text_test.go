package oam_test

import (
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/go-kure/launcher/pkg/oam"
)

// The tests below pin go-kure/launcher#2131: a !!binary value is the one way an authored
// document can hold bytes that are no text, and every later step that goes through JSON
// would replace them without a word. It is refused where the document is read, with its
// place and never its value.

const notTextRefusal = "a !!binary value that is not UTF-8 text is not allowed"

// notTextValue is "hunter2" and the byte 0xff in base64.
const notTextValue = "aHVudGVyMv8="

func applicationWith(properties string) []byte {
	return []byte(`apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: demo
spec:
  components:
    - name: creds
      type: secret
      properties:
` + properties)
}

func TestParse_RefusesBytesThatAreNotText(t *testing.T) {
	rows := []struct {
		name, properties, place string
	}{
		{"a value", "        stringData:\n          k: !!binary " + notTextValue + "\n",
			"spec.components[0].properties.stringData.k: line 11: "},
		{"a list item", "        extra:\n          - a\n          - !!binary " + notTextValue + "\n",
			"spec.components[0].properties.extra[1]: line 12: "},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			_, err := oam.Parse(applicationWith(row.properties))
			if err == nil {
				t.Fatal("want the document refused, got none")
			}
			if want := row.place + notTextRefusal; !strings.Contains(err.Error(), want) {
				t.Errorf("error %q lacks %q", err, want)
			}
			for _, value := range []string{notTextValue, strings.TrimRight(notTextValue, "="), "hunter2", "\xff"} {
				if strings.Contains(err.Error(), value) {
					t.Errorf("the error holds the value: %q", err)
				}
			}
		})
	}
}

func TestReadAuthored_RefusesBytesThatAreNotText(t *testing.T) {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte("a:\n  - !!binary /w==\n"), &doc); err != nil {
		t.Fatal(err)
	}
	_, err := oam.ReadAuthored(&doc)
	if err == nil {
		t.Fatal("want the document refused, got none")
	}
	if want := "a[0]: line 2: " + notTextRefusal; !strings.Contains(err.Error(), want) {
		t.Errorf("error %q lacks %q", err, want)
	}
}

// Bytes that are UTF-8 text stay allowed under !!binary, and so does an escape: "\xff" in a
// double quoted YAML string is the character U+00FF and not the byte 0xff.
func TestParse_KeepsTextWrittenAsBinaryOrEscape(t *testing.T) {
	app, err := oam.Parse(applicationWith("        stringData:\n          a: !!binary aGk=\n          b: \"\\xff\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	stringData := app.Spec.Components[0].Properties["stringData"].(map[string]any)
	if stringData["a"] != "hi" || stringData["b"] != "\u00ff" {
		t.Errorf("stringData = %q, want a: hi and b: U+00FF", stringData)
	}
}
