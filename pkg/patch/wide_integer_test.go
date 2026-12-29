package patch

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The tests below pin go-kure/launcher#2131: yaml.v3 reads a plain integer above the int64
// range as a uint64, which an unstructured object cannot hold, so a deep copy of it
// panicked. The loader gives it as a json.Number with the same digits.

func TestResolve_KeepsAnIntegerAboveInt64(t *testing.T) {
	const spec = "spec:\n  n: 9223372036854775808 # wide\n  m: 18446744073709551615\n  l: [9223372036854775808]\n"
	authored := []string{"n: 9223372036854775808 # wide", "m: 18446744073709551615", "9223372036854775808]"}
	rows := []struct {
		name, base, patch string
		want              []string
	}{
		{"field patch", spec, "- target: x\n  patch:\n    spec.other: 1\n", authored},
		{"strategic patch", spec, "- target: x\n  type: strategic\n  patch:\n    metadata:\n      labels:\n        a: b\n", authored},
		{"wide value in a field patch", "spec:\n  n: 1\n", "- target: x\n  patch:\n    spec.n: 18446744073709551615\n",
			[]string{"n: 18446744073709551615"}},
	}
	kinds := []struct{ name, head string }{
		{"known kind", "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: x\n"},
		{"unknown kind", "apiVersion: example.dev/v1\nkind: Widget\nmetadata:\n  name: x\n"},
	}
	for _, k := range kinds {
		for _, row := range rows {
			t.Run(k.name+"/"+row.name, func(t *testing.T) {
				documents, err := LoadResourcesWithStructure(strings.NewReader(k.head + row.base))
				if err != nil {
					t.Fatal(err)
				}
				specs, err := LoadPatchFile(strings.NewReader(row.patch))
				if err != nil {
					t.Fatal(err)
				}
				set, err := NewPatchableAppSetWithStructure(documents, specs)
				if err != nil {
					t.Fatal(err)
				}
				// with it, the ConfigMap takes the typed merge
				if set.KindLookup, err = DefaultKindLookup(); err != nil {
					t.Fatal(err)
				}
				gvk := documents.Documents[0].Resource.GroupVersionKind()
				if _, typed := set.KindLookup.LookupKind(gvk); typed != (k.name == "known kind") {
					t.Fatalf("the lookup knows %s: %v", gvk, typed)
				}
				out := filepath.Join(t.TempDir(), "out.yaml")
				if err := set.WriteToFile(out); err != nil {
					t.Fatal(err)
				}
				written, err := os.ReadFile(out)
				if err != nil {
					t.Fatal(err)
				}
				for _, want := range row.want {
					if !strings.Contains(string(written), want) {
						t.Errorf("the written text lacks %q:\n%s", want, written)
					}
				}
			})
		}
	}
}

// The type a caller sees: int64 up to the largest one, json.Number above it.
func TestLoadResourcesFromMultiYAML_IntegerTypes(t *testing.T) {
	resources, err := LoadResourcesFromMultiYAML(strings.NewReader(
		"apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: x\nspec:\n  fits: 9223372036854775807\n  wide: 9223372036854775808\n"))
	if err != nil {
		t.Fatal(err)
	}
	spec := resources[0].Object["spec"].(map[string]any)
	if spec["fits"] != int64(math.MaxInt64) {
		t.Errorf("fits is %v (%T), want the largest int64", spec["fits"], spec["fits"])
	}
	if spec["wide"] != json.Number("9223372036854775808") {
		t.Errorf("wide is %v (%T), want a json.Number", spec["wide"], spec["wide"])
	}
}
