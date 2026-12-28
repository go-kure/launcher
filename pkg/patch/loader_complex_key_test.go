package patch

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const complexKeyHead = "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: c\n"

func complexKeyError(line string) string {
	return "line " + line + `: a key that is a list or a mapping cannot be read where a merge key "<<" applies: write the key as text`
}

// yaml.v3 panics where it merges a mapping that has a key which is a list or a mapping. Every
// loader gives an error that names the line of the key instead.
func TestLoaders_ComplexKeyBesideMergeKey(t *testing.T) {
	resources := map[string]struct{ in, line string }{
		"list key":            {complexKeyHead + "? [a]\n: b\n<<: {}\n", "5"},
		"mapping key":         {complexKeyHead + "? {a: b}\n: c\n<<: {}\n", "5"},
		"alias of a list":     {complexKeyHead + "x: &l [a]\n? *l\n: b\n<<: {}\n", "6"},
		"in a merged mapping": {complexKeyHead + "data:\n  1: x\n  <<: {? [a] : b}\n", "7"},
		"in a list of merged": {complexKeyHead + "data:\n  1: x\n  <<: [{? [a] : b}]\n", "7"},
		// The key walk that runs before the decode meets this panic first.
		"a key whose own merge fails": {complexKeyHead + "data:\n  1: y\n  ? {2: z, <<: {? [a] : b}}\n  : c\n  <<: {}\n", "7"},
	}
	wraps := map[string]string{
		"multi":     "failed to decode resource document: ",
		"structure": "failed to parse document 0 into unstructured: ",
	}
	for loader, load := range loadersByName() {
		for name, tc := range resources {
			t.Run(loader+"/"+name, func(t *testing.T) {
				err := load(tc.in)
				want := wraps[loader] + complexKeyError(tc.line)
				if err == nil || err.Error() != want {
					t.Fatalf("err = %v, want %q", err, want)
				}
			})
		}
	}

	patches := map[string]struct{ in, want string }{
		"patch map":        {"? [a]\n: b\n<<: {}\n", "invalid simple patch map: " + complexKeyError("1")},
		"patch list field": {"- target: c\n  patch:\n    ? [a]\n    : b\n    <<: {}\n", "invalid patch list: " + complexKeyError("3")},
		"patch list entry": {"- target: c\n  ? [a]\n  : b\n  <<: {}\n", "invalid patch list: " + complexKeyError("2")},
	}
	for name, tc := range patches {
		t.Run("patch/"+name, func(t *testing.T) {
			_, err := LoadPatchFile(strings.NewReader(tc.in))
			if err == nil || err.Error() != tc.want {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}

	// An alias reaches into an earlier document only where one decoder reads the whole stream.
	t.Run("multi/alias into an earlier document", func(t *testing.T) {
		in := complexKeyHead + "x: &l [a]\n---\n" + complexKeyHead + "? *l\n: b\n<<: {}\n"
		_, err := LoadResourcesFromMultiYAML(strings.NewReader(in))
		want := "failed to decode resource document: " + complexKeyError("11")
		if err == nil || err.Error() != want {
			t.Fatalf("err = %v, want %q", err, want)
		}
	})
}

// An input that was an error before the merge-key check keeps its text.
func TestLoaders_ComplexKeyErrorsKeepTheirText(t *testing.T) {
	const invalid = `yaml: invalid map key: []interface {}{"a"}`
	const notText = "yaml: unmarshal errors:\n  line 5: cannot unmarshal !!seq into string"
	cases := map[string]struct{ in, want string }{
		"under data":              {complexKeyHead + "data:\n  ? [a]\n  : b\n  <<: {}\n", invalid},
		"a key that holds one":    {complexKeyHead + "data:\n  1: y\n  ? {? [a] : b, <<: {}}\n  : c\n  <<: {}\n", invalid},
		"no merge key":            {complexKeyHead + "? [a]\n: b\n", notText},
		"merged into the root":    {complexKeyHead + "<<: {? [a] : b}\n", notText},
		"merge of an earlier one": {complexKeyHead + "x: &m {? [a] : b}\n---\n" + complexKeyHead + "data:\n  1: y\n  <<: *m\n", invalid},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := LoadResourcesFromMultiYAML(strings.NewReader(tc.in))
			want := "failed to decode resource document: " + tc.want
			if err == nil || err.Error() != want {
				t.Fatalf("err = %v, want %q", err, want)
			}
		})
	}
}

// Only the decoder's panic over such a key becomes an error. Any other panic goes on.
func TestDecodeChecked_KeepsAnotherPanic(t *testing.T) {
	cases := map[string]struct {
		in    string
		check func(*yaml.Node) error
	}{
		"not a runtime error, beside such a key": {"? [a]\n: b\n<<: {}\n", func(*yaml.Node) error { panic("boom") }},
		"a runtime error, with no such key": {"a: b\n", func(*yaml.Node) error {
			var none []int
			_ = none[len(none)]
			return nil
		}},
		"another runtime error, beside such a key": {"? [a]\n: b\n<<: {}\n", func(*yaml.Node) error {
			var none []int
			_ = none[len(none)]
			return nil
		}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			var node yaml.Node
			if err := yaml.Unmarshal([]byte(tc.in), &node); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if recover() == nil {
					t.Fatal("the panic was swallowed")
				}
			}()
			var out map[string]any
			t.Fatalf("returned %v", decodeChecked(&node, &out, tc.check))
		})
	}
}
