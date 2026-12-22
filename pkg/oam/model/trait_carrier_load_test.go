package model

import (
	"errors"
	"strings"
	"testing"
)

// carrierDoc is a trait document with the given parts and carrierTraits blocks, each already
// indented as a field of spec.
func carrierDoc(parts, carrier string) []byte {
	return []byte("apiVersion: launcher.gokure.dev/v1alpha1\nkind: Trait\nmetadata:\n  name: scrape.acme.example\n  version: v1\nspec:\n  celEnv: \"1\"\n  supports: [webservice]\n" + parts + carrier)
}

const (
	oneCarrierPart = "  components:\n    - id: scrape\n      type: servicemonitor.monitoring.coreos.com@v1\n      properties: {}\n"
	oneCarrier     = "  carrierTraits:\n    - id: stamp\n      type: metadata.launcher.gokure.dev@v1\n      properties:\n        labels: {team: acme}\n"
)

func TestLoadTrait_CarrierTraitsLoad(t *testing.T) {
	for name, doc := range map[string][]byte{
		"parts and carrier traits": carrierDoc(oneCarrierPart, oneCarrier),
		"carrier traits only":      carrierDoc("  components: []\n", oneCarrier),
		"carrier traits, no parts": carrierDoc("", oneCarrier),
	} {
		t.Run(name, func(t *testing.T) {
			tr, err := LoadTrait(doc)
			if err != nil {
				t.Fatalf("LoadTrait: %v", err)
			}
			if len(tr.Spec.CarrierTraits) != 1 {
				t.Fatalf("carrierTraits = %+v", tr.Spec.CarrierTraits)
			}
			c := tr.Spec.CarrierTraits[0]
			if c.ID != "stamp" || c.Type != "metadata.launcher.gokure.dev@v1" || c.Properties["labels"] == nil {
				t.Fatalf("carrier trait = %+v", c)
			}
		})
	}
}

func TestLoadTrait_CarrierTraitsRefused(t *testing.T) {
	const part = "  components:\n    - id: stamp\n      type: servicemonitor.monitoring.coreos.com@v1\n      properties: {}\n"
	cases := []struct{ name, parts, carrier, want string }{
		{"forEach", oneCarrierPart, oneCarrier + "      forEach: {as: x, in: \"${ [1] }\"}\n", "forEach"},
		{"name", oneCarrierPart, oneCarrier + "      name: x\n", "name"},
		{"traits", oneCarrierPart, oneCarrier + "      traits: []\n", "traits"},
		{"annotations", oneCarrierPart, oneCarrier + "      annotations: {}\n", "annotations"},
		{"id twice", oneCarrierPart, oneCarrier + "    - id: stamp\n      type: metadata.launcher.gokure.dev@v1\n", "spec.carrierTraits[1].id"},
		{"id of a part", part, oneCarrier, "spec.carrierTraits[0].id"},
		{"id not an identifier", oneCarrierPart, strings.Replace(oneCarrier, "id: stamp", "id: my-stamp", 1), "spec.carrierTraits[0].id"},
		{"short type", oneCarrierPart, strings.Replace(oneCarrier, "metadata.launcher.gokure.dev@v1", "metadata", 1), "spec.carrierTraits[0].type"},
		{"no type", oneCarrierPart, strings.Replace(oneCarrier, "      type: metadata.launcher.gokure.dev@v1\n", "", 1), "spec.carrierTraits[0].type"},
		{"null element", oneCarrierPart, "  carrierTraits:\n    - null\n", "spec.carrierTraits"},
		{"neither list", "  components: []\n", "", "spec.components"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tr, err := LoadTrait(carrierDoc(tc.parts, tc.carrier))
			if err == nil {
				t.Fatalf("LoadTrait accepted the document: %+v", tr)
			}
			if tr != nil {
				t.Fatalf("LoadTrait returned a trait with an error: %+v", tr)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not name %q", err, tc.want)
			}
		})
	}
	t.Run("a refusal of a rule wraps ErrInvalid", func(t *testing.T) {
		_, err := LoadTrait(carrierDoc(oneCarrierPart, strings.Replace(oneCarrier, "metadata.launcher.gokure.dev@v1", "metadata", 1)))
		if !errors.Is(err, ErrInvalid) {
			t.Fatalf("error %v does not wrap ErrInvalid", err)
		}
	})
}

// A model has no carrierTraits: the strict decode refuses the field by name.
func TestLoad_RefusesCarrierTraits(t *testing.T) {
	doc := strings.Replace(validModel, "  components:\n", "  carrierTraits:\n    - id: stamp\n      type: metadata.launcher.gokure.dev@v1\n  components:\n", 1)
	if doc == validModel {
		t.Fatal("validModel holds no spec.components line to put the field before")
	}
	m, err := Load([]byte(doc))
	if err == nil || m != nil {
		t.Fatalf("Load accepted a model with carrierTraits: %+v, %v", m, err)
	}
	if !strings.Contains(err.Error(), "carrierTraits") {
		t.Fatalf("error %q does not name carrierTraits", err)
	}
}
