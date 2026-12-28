package patch

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"
)

const (
	streamDocA = "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: a\n"
	streamDocB = "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: b\n"
)

// documentStreams are inputs both resource loaders read, with the number of resources each holds.
var documentStreams = []struct {
	name string
	in   string
	want int
}{
	{"bare separator", streamDocA + "---\n" + streamDocB, 2},
	{"separator with a space", streamDocA + "--- \n" + streamDocB, 2},
	{"separator with a tab", streamDocA + "---\t\n" + streamDocB, 2},
	{"CRLF", strings.ReplaceAll(streamDocA+"---\n"+streamDocB, "\n", "\r\n"), 2},
	{"lone CR", strings.ReplaceAll(streamDocA+"---\n"+streamDocB, "\n", "\r"), 2},
	{"doubled CR in a block", streamDocA + "data:\n  k: |\n    x\r\r\n    y\n", 1},
	{"end marker before the separator", streamDocA + "...\n---\n" + streamDocB, 2},
	{"comment on the separator", streamDocA + "--- # second\n" + streamDocB, 2},
	{"tag on the separator", streamDocA + "--- !!map\n" + streamDocB, 2},
	{"anchor on the separator", streamDocA + "--- &x\n" + streamDocB, 2},
	{"document on the separator line", streamDocA + "--- {apiVersion: v1, kind: ConfigMap, metadata: {name: b}}\n", 2},
	{"indented marker in a block", streamDocA + "data:\n  k: |\n    x\n    ---\n    y\n", 1},
	{"directive first", "%YAML 1.1\n---\n" + streamDocA, 1},
	{"directive after a document", streamDocA + "%YAML 1.1\n---\n" + streamDocB, 2},
	{"directive after an end marker", streamDocA + "...\n%YAML 1.1\n---\n" + streamDocB, 2},
	{"end marker then a comment", streamDocA + "...\n# c\n", 1},
	{"block at the end of a document", streamDocA + "data:\n  k: |\n    x\n---\n" + streamDocB, 2},
	{"kept block", streamDocA + "data:\n  k: |+\n    x\n\n\n---\n" + streamDocB, 2},
	{"long line", streamDocA + "data:\n  k: " + strings.Repeat("x", 70000) + "\n", 1},
	{"comment before the first separator", "# licence\n---\n" + streamDocA, 1},
	{"empty and null documents", streamDocA + "---\n---\nnull\n---\n" + streamDocB, 2},
	{"ended empty document", "---\n...\n---\n" + streamDocA, 1},
	{"byte order mark", "\ufeff---\n" + streamDocA + "---\n" + streamDocB, 2},
	{"trailing separator", streamDocA + "---\n", 1},
	{"U+FEFF after a separator", streamDocA + "---\n\ufeff#x: value\n", 2},
	{"U+FEFF after a blank first line", "\n\ufeff#x: value\n", 1},
	{"U+FEFF that a left-out separator moves to a read boundary", "a: b\n---\n" + strings.Repeat(" ", 508) + "\r\r\n\ufeff#x: value\n", 2},
	{"empty stream", "", 0},
}

// yamlLineEnds are the line breaks the decoder counts, the plain one aside.
var yamlLineEnds = map[string]string{"CR": "\r", "CRLF": "\r\n", "NEL": "\u0085", "LS": "\u2028", "PS": "\u2029"}

// describeObjects renders what a loader read, so that two loads can be compared. fmt sorts map
// keys, and a NaN reads equal to a NaN, which reflect.DeepEqual does not give.
func describeObjects(t *testing.T, in string) (multi, structure []string, multiErr, structureErr error) {
	t.Helper()
	resources, multiErr := LoadResourcesFromMultiYAML(strings.NewReader(in))
	for _, r := range resources {
		multi = append(multi, fmt.Sprintf("%#v", r.Object))
	}
	set, structureErr := LoadResourcesWithStructure(strings.NewReader(in))
	if set != nil {
		for _, r := range set.GetResources() {
			structure = append(structure, fmt.Sprintf("%#v", r.Object))
		}
	}
	return multi, structure, multiErr, structureErr
}

func assertSameDocuments(t *testing.T, in string) []string {
	t.Helper()
	multi, structure, multiErr, structureErr := describeObjects(t, in)
	if multiErr != nil || structureErr != nil {
		t.Fatalf("resource loader error %v, structure loader error %v", multiErr, structureErr)
	}
	if strings.Join(multi, "\n") != strings.Join(structure, "\n") {
		t.Fatalf("structure loader read\n%q\nresource loader read\n%q", structure, multi)
	}
	return structure
}

func TestLoadersFindTheSameDocuments(t *testing.T) {
	for _, tc := range documentStreams {
		t.Run(tc.name, func(t *testing.T) {
			if got := len(assertSameDocuments(t, tc.in)); got != tc.want {
				t.Fatalf("read %d resources, want %d", got, tc.want)
			}
		})
	}
}

// A line end the decoder counts must not move a cut, in a comment or in a quoted scalar.
func TestLoadersFindTheSameDocumentsAroundEveryLineEnd(t *testing.T) {
	for name, br := range yamlLineEnds {
		t.Run(name+" in a comment", func(t *testing.T) {
			in := streamDocA + "# one" + br + "# two\n---\n" + streamDocB
			if got := len(assertSameDocuments(t, in)); got != 2 {
				t.Fatalf("read %d resources, want 2", got)
			}
		})
		t.Run(name+" in a quoted scalar", func(t *testing.T) {
			in := streamDocA + "data:\n  k: \"one" + br + "  two\"\n---\n" + streamDocB
			if got := len(assertSameDocuments(t, in)); got != 2 {
				t.Fatalf("read %d resources, want 2", got)
			}
		})
	}
}

// FuzzLoadersFindTheSameDocuments: for every input both loaders read, the resources are equal.
func FuzzLoadersFindTheSameDocuments(f *testing.F) {
	for _, tc := range documentStreams {
		if len(tc.in) < 4096 {
			f.Add(tc.in)
		}
	}
	f.Fuzz(func(t *testing.T, in string) {
		multi, structure, multiErr, structureErr := describeObjects(t, in)
		if multiErr != nil || structureErr != nil {
			return
		}
		if strings.Join(multi, "\n") != strings.Join(structure, "\n") {
			t.Fatalf("structure loader read\n%q\nresource loader read\n%q", structure, multi)
		}
	})
}

// utf16Stream encodes text as UTF-16 little endian with its byte order mark.
func utf16Stream(text string) string {
	out := []byte{0xff, 0xfe}
	for _, unit := range utf16.Encode([]rune(text)) {
		out = binary.LittleEndian.AppendUint16(out, unit)
	}
	return string(out)
}

func TestLoadResourcesWithStructureRefusesWhatItCannotCut(t *testing.T) {
	for name, in := range map[string]string{
		"content after an end marker":    streamDocA + "...\n" + streamDocB,
		"two UTF-16 documents":           utf16Stream(streamDocA + "---\n" + streamDocB),
		"alias into an earlier document": "a: &x 1\n---\nb: *x\n",
		"a no-break space as a document": streamDocA + "---\n\u00a0\n",
		// yaml.v3 reads a U+FEFF at the start of a line as a byte order mark when it is also at
		// the start of its read buffer, so the cut moves what the document says.
		"a U+FEFF that the cut moves to a read boundary": "a: b\n--- &x\n" + strings.Repeat(" ", 496) + "\r\r\n\ufeff#x: value\n",
	} {
		t.Run(name, func(t *testing.T) {
			if set, err := LoadResourcesWithStructure(strings.NewReader(in)); err == nil {
				t.Fatalf("no error, read %d resources", len(set.Documents))
			}
		})
	}
	t.Run("one UTF-16 document loads", func(t *testing.T) {
		if got := len(assertSameDocuments(t, utf16Stream(streamDocA))); got != 1 {
			t.Fatalf("read %d resources, want 1", got)
		}
	})
}

func loadStructure(t *testing.T, in string) *YAMLDocumentSet {
	t.Helper()
	set, err := LoadResourcesWithStructure(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	return set
}

func writtenSet(t *testing.T, set *YAMLDocumentSet) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "out.yaml")
	if err := set.WriteToFile(path); err != nil {
		t.Fatal(err)
	}
	out, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func TestLoadResourcesWithStructureKeepsEachDocumentText(t *testing.T) {
	bodyA, bodyB := strings.TrimSuffix(streamDocA, "\n"), strings.TrimSuffix(streamDocB, "\n")

	t.Run("a directive document loads again alone", func(t *testing.T) {
		set := loadStructure(t, streamDocA+"%YAML 1.1\n---\n"+streamDocB)
		if len(set.Documents) != 2 {
			t.Fatalf("%d documents, want 2", len(set.Documents))
		}
		if got := len(assertSameDocuments(t, set.Documents[1].Original)); got != 1 {
			t.Fatalf("Original %q holds %d resources", set.Documents[1].Original, got)
		}
	})

	t.Run("a comment before the first separator stays", func(t *testing.T) {
		set := loadStructure(t, "# licence\n---\n"+streamDocA)
		if got, want := set.Documents[0].Original, "# licence\n---\n"+bodyA; got != want {
			t.Errorf("Original %q, want %q", got, want)
		}
		if got := set.Documents[0].Order; got != 0 {
			t.Errorf("Order %d, want 0", got)
		}
		if got, want := writtenSet(t, set), "# licence\n"+streamDocA; got != want {
			t.Errorf("written %q, want %q", got, want)
		}
	})

	t.Run("a comment on the separator line stays", func(t *testing.T) {
		set := loadStructure(t, streamDocA+"--- # second\n"+streamDocB)
		if got, want := set.Documents[1].Original, "--- # second\n"+bodyB; got != want {
			t.Errorf("Original %q, want %q", got, want)
		}
		if got, want := writtenSet(t, set), streamDocA+"---\n# second\n"+streamDocB; got != want {
			t.Errorf("written %q, want %q", got, want)
		}
	})

	t.Run("a bare separator changes nothing", func(t *testing.T) {
		in := "# head a\n" + streamDocA + "# tail a\n---\n\n# head b\n" + streamDocB + "# tail b\n"
		set := loadStructure(t, in)
		if got, want := set.Documents[1].Original, "# head b\n"+streamDocB+"# tail b"; got != want {
			t.Errorf("Original %q, want %q", got, want)
		}
		want := "# head a\n" + streamDocA + "# tail a\n---\n# head b\n" + streamDocB + "# tail b\n"
		if got := writtenSet(t, set); got != want {
			t.Errorf("written %q, want %q", got, want)
		}
	})

	t.Run("CRLF gives LF", func(t *testing.T) {
		set := loadStructure(t, strings.ReplaceAll(streamDocA+"---\n"+streamDocB, "\n", "\r\n"))
		if got := set.Documents[1].Original; got != bodyB {
			t.Errorf("Original %q, want %q", got, bodyB)
		}
	})
}
