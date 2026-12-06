package model

import (
	"errors"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

const validTrait = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Trait
metadata:
  name: scrape.acme.example
  version: v1
spec:
  celEnv: "1"
  supports:
    - webservice
    - role-deployment
  inputs:
    path:
      type: string
      default: /metrics
    port:
      type: integer
      required: true
  values:
    - name: target
      expr: "${inputs.path}"
  parts:
    - id: scrape
      name: "${self.name}"
      type: servicemonitor.monitoring.coreos.com@v1
      properties:
        path: "${values.target}"
      traits:
        - type: metadata.launcher.gokure.dev@v1
          properties:
            labels:
              team: acme
`

// traitWith returns validTrait with the first occurrence of old replaced by repl, and fails the
// test when old is not there, so a row cannot pass by changing nothing.
func traitWith(t *testing.T, old, repl string) []byte {
	t.Helper()
	if !strings.Contains(validTrait, old) {
		t.Fatalf("validTrait holds no %q", old)
	}
	return []byte(strings.Replace(validTrait, old, repl, 1))
}

// loadTraitRefused loads doc and fails the test unless it is refused with an error that holds
// want, with no trait returned.
func loadTraitRefused(t *testing.T, doc []byte, want string) error {
	t.Helper()
	tr, err := LoadTrait(doc)
	if err == nil {
		t.Fatalf("LoadTrait accepted the document: %+v", tr)
	}
	if tr != nil {
		t.Fatalf("LoadTrait returned a trait together with an error: %+v", tr)
	}
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("error %q does not name %q", err, want)
	}
	return err
}

func TestLoadTrait_Valid(t *testing.T) {
	tr, err := LoadTrait([]byte(validTrait))
	if err != nil {
		t.Fatalf("LoadTrait: %v", err)
	}
	if tr.Kind != TraitKind || tr.APIVersion != oam.SupportedAPIVersion {
		t.Fatalf("envelope = %q %q", tr.APIVersion, tr.Kind)
	}
	if tr.Metadata.Name != "scrape.acme.example" || tr.Metadata.Version != "v1" {
		t.Fatalf("metadata = %+v", tr.Metadata)
	}
	if tr.Spec.CELEnv != CELEnvV1 {
		t.Fatalf("celEnv = %q", tr.Spec.CELEnv)
	}
	if got := strings.Join(tr.Spec.Supports, ","); got != "webservice,role-deployment" {
		t.Fatalf("supports = %q", got)
	}
	if got := tr.Spec.Inputs["port"]; got.Type != oam.PropertyTypeInteger || !got.Required {
		t.Fatalf("input port = %+v", got)
	}
	if got := tr.Spec.Inputs["path"]; got.Type != oam.PropertyTypeString || got.Default != "/metrics" {
		t.Fatalf("input path = %+v", got)
	}
	if len(tr.Spec.Values) != 1 || tr.Spec.Values[0].Name != "target" || tr.Spec.Values[0].Expr != "${inputs.path}" {
		t.Fatalf("values = %+v", tr.Spec.Values)
	}
	if len(tr.Spec.Parts) != 1 {
		t.Fatalf("parts = %d", len(tr.Spec.Parts))
	}
	part := tr.Spec.Parts[0]
	if part.ID != "scrape" || part.Type != "servicemonitor.monitoring.coreos.com@v1" || part.Name != "${self.name}" {
		t.Fatalf("part = %+v", part)
	}
	if len(part.Traits) != 1 || part.Traits[0].Type != "metadata.launcher.gokure.dev@v1" {
		t.Fatalf("part traits = %+v", part.Traits)
	}
}

func TestLoadTrait_UnknownFieldRefused(t *testing.T) {
	cases := []struct{ name, old, repl, want string }{
		{"top level", "kind: Trait\n", "kind: Trait\nextends: base\n", "extends"},
		{"spec typo", "  parts:\n", "  partz:\n", "partz"},
		{"spec field of a model", "  values:\n", "  patches: []\n  values:\n", "patches"},
		{"part field", "      traits:\n", "      patches:\n", "patches"},
		{"metadata field", "  version: v1\n", "  version: v1\n  namespace: x\n", "namespace"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			loadTraitRefused(t, traitWith(t, tc.old, tc.repl), tc.want)
		})
	}
}

func TestLoadTrait_SupportsRequired(t *testing.T) {
	list := "  supports:\n    - webservice\n    - role-deployment\n"
	cases := []struct{ name, repl string }{
		{"absent", ""},
		{"empty list", "  supports: []\n"},
		{"null", "  supports: null\n"},
		{"empty value", "  supports:\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := loadTraitRefused(t, traitWith(t, list, tc.repl), "spec.supports")
			if !errors.Is(err, ErrInvalid) {
				t.Fatalf("a missing list must wrap ErrInvalid: %v", err)
			}
			if !strings.Contains(err.Error(), `["*"]`) {
				t.Fatalf("error %q does not name the any entry", err)
			}
		})
	}
}

func TestLoadTrait_SupportsAnyEntry(t *testing.T) {
	list := "  supports:\n    - webservice\n    - role-deployment\n"
	tr, err := LoadTrait(traitWith(t, list, "  supports: [\"*\"]\n"))
	if err != nil {
		t.Fatalf("the any entry alone is refused: %v", err)
	}
	if len(tr.Spec.Supports) != 1 || tr.Spec.Supports[0] != SupportsAny {
		t.Fatalf("supports = %q", tr.Spec.Supports)
	}
	mixed := []struct{ name, repl, at string }{
		{"any first", "  supports: [\"*\", webservice]\n", "spec.supports[0]"},
		{"any last", "  supports: [webservice, \"*\"]\n", "spec.supports[1]"},
		{"any twice", "  supports: [\"*\", \"*\"]\n", "spec.supports[0]"},
	}
	for _, tc := range mixed {
		t.Run(tc.name, func(t *testing.T) {
			err := loadTraitRefused(t, traitWith(t, list, tc.repl), tc.at)
			if !errors.Is(err, ErrInvalid) {
				t.Fatalf("a refusal of the list must wrap ErrInvalid: %v", err)
			}
		})
	}
}

func TestLoadTrait_SupportsEntries(t *testing.T) {
	list := "  supports:\n    - webservice\n    - role-deployment\n"
	cases := []struct{ name, repl, want string }{
		{"upper case", "  supports: [WebService]\n", "spec.supports[0]"},
		{"empty entry", "  supports: [\"\"]\n", "spec.supports[0]"},
		{"entry with a version", "  supports: [webservice@v1]\n", "spec.supports[0]"},
		{"entry with a space", "  supports: [\"web service\"]\n", "spec.supports[0]"},
		{"duplicate", "  supports: [webservice, role-deployment, webservice]\n", "spec.supports[2]"},
		{"null element", "  supports: [webservice, null]\n", "spec.supports[1]"},
		{"scalar instead of a list", "  supports: webservice\n", "line 8"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			loadTraitRefused(t, traitWith(t, list, tc.repl), tc.want)
		})
	}
	// A dotted name is a type name too: a component type that comes from a definition.
	if _, err := LoadTrait(traitWith(t, list, "  supports: [batch-job, webapp.acme.example]\n")); err != nil {
		t.Fatalf("a dotted component type name is refused: %v", err)
	}
}

func TestLoadTrait_OutputsRefused(t *testing.T) {
	for name, repl := range map[string]string{
		"empty":    "  outputs: {}\n  parts:\n",
		"an entry": "  outputs:\n    scrape: \"${ parts.scrape.name }\"\n  parts:\n",
	} {
		t.Run(name, func(t *testing.T) {
			loadTraitRefused(t, traitWith(t, "  parts:\n", repl), "outputs")
		})
	}
}

func TestLoadTrait_BoundedByRefusedOnInput(t *testing.T) {
	cases := []struct{ name, old, repl, want string }{
		{"input", "      required: true\n", "      required: true\n      boundedBy: [registry]\n", "spec.inputs.port"},
		{"empty list", "      required: true\n", "      required: true\n      boundedBy: []\n", "spec.inputs.port"},
		{"nested property", "    port:\n      type: integer\n      required: true\n",
			"    port:\n      type: object\n      properties:\n        n:\n          type: integer\n          boundedBy: [replicas]\n", "spec.inputs.port.properties.n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := loadTraitRefused(t, traitWith(t, tc.old, tc.repl), tc.want)
			if !strings.Contains(err.Error(), "boundedBy") {
				t.Fatalf("error %q does not name boundedBy", err)
			}
			if !errors.Is(err, ErrInvalid) {
				t.Fatalf("a rule failure must wrap ErrInvalid: %v", err)
			}
		})
	}
}

// Load, the model loader, refuses a kind: Trait document. A full trait document is refused by the
// strict decode (a Model has no spec.supports); one that carries only fields a model has is
// refused by the kind check, which is the refusal a later dispatch by kind relies on.
func TestLoad_RefusesTraitDocument(t *testing.T) {
	if m, err := Load([]byte(validTrait)); err == nil || m != nil {
		t.Fatalf("Load accepted a trait document: %+v, %v", m, err)
	}
	modelShaped := strings.Replace(validModel, "kind: Model", "kind: Trait", 1)
	m, err := Load([]byte(modelShaped))
	if err == nil || m != nil {
		t.Fatalf("Load accepted a kind: Trait document: %+v, %v", m, err)
	}
	if !strings.Contains(err.Error(), `kind "Trait", want "Model"`) {
		t.Fatalf("error %q is not the kind refusal", err)
	}
}

func TestLoadTrait_Envelope(t *testing.T) {
	cases := []struct {
		name string
		doc  []byte
		want string
	}{
		{"empty input", nil, "empty"},
		{"model document", []byte(validModel), `kind "Model", want "Trait"`},
		{"other kind", traitWith(t, "kind: Trait", "kind: Package"), "kind"},
		{"wrong apiVersion", traitWith(t, "launcher.gokure.dev/v1alpha1", "launcher.gokure.dev/v1"), "apiVersion"},
		{"two documents", append(traitWith(t, "", ""), []byte("---\n"+validTrait)...), "one document"},
		{"anchor", traitWith(t, "    - webservice\n", "    - &w webservice\n"), "anchors"},
		{"merge key", traitWith(t, "      properties:\n        path:", "      properties:\n        <<: {a: b}\n        path:"), "merge keys"},
		{"null part", traitWith(t, "  parts:\n    - id: scrape\n", "  parts:\n    - null\n    - id: scrape\n"), "spec.parts"},
		{"null value", traitWith(t, "  values:\n    - name: target\n", "  values:\n    - null\n    - name: target\n"), "spec.values"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := loadTraitRefused(t, tc.doc, tc.want)
			if errors.Is(err, ErrInvalid) && tc.name != "null part" && tc.name != "null value" {
				t.Fatalf("an envelope failure must not wrap ErrInvalid: %v", err)
			}
		})
	}
}

// The checks a trait shares with a model run on a trait: one row each, so a loader that skipped
// one of them fails here.
func TestLoadTrait_SharedRules(t *testing.T) {
	cases := []struct{ name, old, repl, want string }{
		{"name without a domain", "scrape.acme.example", "scrape", "metadata.name"},
		{"version missing", "  version: v1\n", "", "metadata.version"},
		{"celEnv missing", "  celEnv: \"1\"\n", "", "spec.celEnv"},
		{"celEnv other value", "celEnv: \"1\"", "celEnv: \"2\"", "spec.celEnv"},
		{"input name with a hyphen", "    path:\n", "    my-path:\n", "spec.inputs"},
		{"input without a type", "      type: integer\n      required: true\n", "      required: true\n", "spec.inputs.port"},
		{"exclusive group of one key", "  values:\n", "  exclusive:\n    - keys: [path]\n  values:\n", "spec.exclusive"},
		{"exclusive group names no input", "  values:\n", "  exclusive:\n    - keys: [path, other]\n  values:\n", "spec.exclusive"},
		{"value name twice", "  parts:\n", "    - name: target\n      expr: \"${1}\"\n  parts:\n", "spec.values[1].name"},
		{"value without an expression", "      expr: \"${inputs.path}\"\n", "      expr: \"\"\n", "spec.values[0].expr"},
		{"part id with a hyphen", "id: scrape", "id: my-scrape", "spec.parts[0].id"},
		{"part type short name", "type: servicemonitor.monitoring.coreos.com@v1", "type: servicemonitor", "spec.parts[0].type"},
		{"trait type short name", "type: metadata.launcher.gokure.dev@v1", "type: metadata", "spec.parts[0].traits[0].type"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := loadTraitRefused(t, traitWith(t, tc.old, tc.repl), tc.want)
			if !errors.Is(err, ErrInvalid) {
				t.Fatalf("a rule failure must wrap ErrInvalid: %v", err)
			}
		})
	}
	t.Run("no parts", func(t *testing.T) {
		i := strings.Index(validTrait, "  parts:\n")
		loadTraitRefused(t, []byte(validTrait[:i]+"  parts: []\n"), "spec.parts")
	})
}

// A trait that holds a valid exclusive group loads it.
func TestLoadTrait_ExclusiveLoads(t *testing.T) {
	doc := strings.Replace(string(traitWith(t, "  values:\n", "  exclusive:\n    - keys: [path, host]\n  values:\n")),
		"    port:\n", "    host:\n      type: string\n    port:\n", 1)
	tr, err := LoadTrait([]byte(doc))
	if err != nil {
		t.Fatalf("LoadTrait: %v", err)
	}
	if len(tr.Spec.Exclusive) != 1 || len(tr.Spec.Exclusive[0].Keys) != 2 {
		t.Fatalf("exclusive = %+v", tr.Spec.Exclusive)
	}
}

func TestLoadTrait_ReturnsFirstFailureInDocumentOrder(t *testing.T) {
	doc := strings.Replace(validTrait, "celEnv: \"1\"", "celEnv: \"2\"", 1)
	doc = strings.Replace(doc, "  supports:\n    - webservice\n    - role-deployment\n", "", 1)
	doc = strings.Replace(doc, "type: integer", "type: nonsense", 1)
	loadTraitRefused(t, []byte(doc), "spec.celEnv")
	doc = strings.Replace(doc, "celEnv: \"2\"", "celEnv: \"1\"", 1)
	loadTraitRefused(t, []byte(doc), "spec.supports")
	doc = strings.Replace(doc, "  celEnv: \"1\"\n", "  celEnv: \"1\"\n  supports: [webservice]\n", 1)
	loadTraitRefused(t, []byte(doc), "spec.inputs.port")
}
