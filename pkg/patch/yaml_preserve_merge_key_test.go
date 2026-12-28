package patch

import (
	"bytes"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

const mergeKeyMeta = "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: merged\n"

// A patch that sets the key `<<` of a resource writes text that loads to the patched resource,
// whatever the document held: a merge key, an alias merge, a quoted "<<" key or none of these.
// Where the authored merge key cannot keep the data, the document is written from the resource.
func TestWriteBack_MergeKeyLoadsToThePatchedResource(t *testing.T) {
	documents := map[string]string{
		"block merge": mergeKeyMeta + "data:\n  <<:\n    a: x\n",
		"flow merge":  mergeKeyMeta + "data: {<<: {a: x}, k: v}\n",
		"alias merge": mergeKeyMeta + "binaryData: &b {a: eA==}\ndata:\n  <<: *b\n",
		"quoted key":  mergeKeyMeta + "data:\n  \"<<\": lit\n  k: v\n",
		"plain data":  mergeKeyMeta + "data:\n  k: v\n",
	}
	values := map[string]any{"scalar": "new", "mapping": map[string]any{"b": "y"}}
	routes := map[string]func(*testing.T, *YAMLDocument, any) error{
		"patch": func(_ *testing.T, doc *YAMLDocument, value any) error {
			return doc.ApplyPatchesToDocument([]PatchOp{{Op: "replace", Path: "data.<<", Value: value}})
		},
		"strategic": func(t *testing.T, doc *YAMLDocument, value any) error {
			lookup, err := DefaultKindLookup()
			if err != nil {
				t.Fatalf("DefaultKindLookup: %v", err)
			}
			return doc.ApplyStrategicPatchesToDocument([]StrategicPatch{{Patch: map[string]any{"data": map[string]any{"<<": value}}}}, lookup)
		},
		"update": func(_ *testing.T, doc *YAMLDocument, value any) error {
			doc.Resource.Object["data"].(map[string]any)["<<"] = value
			return doc.UpdateDocumentFromResource()
		},
	}
	for docName, src := range documents {
		for valueName, value := range values {
			for routeName, route := range routes {
				t.Run(docName+"/"+valueName+"/"+routeName, func(t *testing.T) {
					doc := loadOneDocument(t, src)
					if err := route(t, doc, value); err != nil {
						t.Fatalf("write-back: %v", err)
					}
					want, err := marshalResource(doc.Resource.Object)
					if err != nil {
						t.Fatalf("marshal the patched resource: %v", err)
					}
					written, err := yaml.Marshal(doc.Node)
					if err != nil {
						t.Fatalf("marshal the document: %v", err)
					}
					set, err := LoadResourcesWithStructure(bytes.NewReader(written))
					if err != nil {
						t.Fatalf("the written text does not load again: %v\n%s", err, written)
					}
					got, err := marshalResource(set.Documents[0].Resource.Object)
					if err != nil {
						t.Fatalf("marshal the loaded resource: %v", err)
					}
					if !bytes.Equal(got, want) {
						t.Errorf("the written text loads to other data:\n%s\nwant:\n%s", written, want)
					}
				})
			}
		}
	}
}

// A patch to another field keeps the authored merge key and the comments beside it.
func TestWriteBack_MergeKeyIsKeptWhenItStillReadsTheSame(t *testing.T) {
	doc := loadOneDocument(t, mergeKeyMeta+"data:\n  # kept\n  <<:\n    a: x\n  other: y\n")
	out := writeBack(t, doc, "patch", []string{"data", "other"}, "z")
	for _, want := range []string{"# kept", "<<:\n", "other: z"} {
		if !strings.Contains(out, want) {
			t.Errorf("the written text lacks %q:\n%s", want, out)
		}
	}
}

// A block scalar whose text starts with a line break keeps that break through a write-back.
func TestWriteBack_LeadingLineBreakIsKept(t *testing.T) {
	doc := loadOneDocument(t, mergeKeyMeta+"data:\n  k: |\n\n    x\n  other: y\n")
	out := writeBack(t, doc, "patch", []string{"data", "other"}, "z")
	set, err := LoadResourcesWithStructure(strings.NewReader(out))
	if err != nil {
		t.Fatalf("the written text does not load again: %v\n%s", err, out)
	}
	data, ok := set.Documents[0].Resource.Object["data"].(map[string]any)
	if !ok || data["k"] != "\nx\n" {
		t.Errorf("data.k = %q, want %q\n%s", data["k"], "\nx\n", out)
	}
}

// A quoted `"<<"` key is an ordinary string key, and a patch to another field keeps its quotes.
func TestWriteBack_QuotedMergeLikeKeyIsKept(t *testing.T) {
	doc := loadOneDocument(t, mergeKeyMeta+"data:\n  \"<<\": literal\n  other: x\n")
	out := writeBack(t, doc, "patch", []string{"data", "other"}, "z")
	if !strings.Contains(out, "\"<<\": literal") {
		t.Errorf("the quoted key was not kept:\n%s", out)
	}
	if _, err := LoadResourcesWithStructure(strings.NewReader(out)); err != nil {
		t.Errorf("the written text does not load again: %v\n%s", err, out)
	}
}
