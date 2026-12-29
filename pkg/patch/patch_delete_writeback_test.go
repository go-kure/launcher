package patch

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The write-back tests of go-kure/launcher#2265: a field or key that a patch deletes is gone from
// the written file.

// writeSet patches src through PatchableAppSet.WriteToFile and returns the written text, empty
// where no file was written, the patched document and the error of WriteToFile.
func writeSet(t *testing.T, src, patches string) (string, *YAMLDocument, error) {
	t.Helper()
	docs, err := LoadResourcesWithStructure(strings.NewReader(src))
	if err != nil {
		t.Fatalf("LoadResourcesWithStructure: %v", err)
	}
	specs, err := LoadPatchFile(strings.NewReader(patches))
	if err != nil {
		t.Fatalf("LoadPatchFile: %v", err)
	}
	set, err := NewPatchableAppSetWithStructure(docs, specs)
	if err != nil {
		t.Fatalf("NewPatchableAppSetWithStructure: %v", err)
	}
	out := filepath.Join(t.TempDir(), "out.yaml")
	writeErr := set.WriteToFile(out)
	text, err := os.ReadFile(out)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(text), docs.Documents[0], writeErr
}

// fieldPatch is a patch file that sets one path of the target.
func fieldPatch(target, path, value string) string {
	return "- target: " + target + "\n  patch:\n    " + path + ": " + value + "\n"
}

// requirePatched fails unless the written text loads to the data of the patched resource.
func requirePatched(t *testing.T, out string, doc *YAMLDocument) {
	t.Helper()
	got, err := marshalResource(requireLoads(t, out).Documents[0].Resource.Object)
	if err != nil {
		t.Fatal(err)
	}
	want, err := marshalResource(doc.Resource.Object)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("the written text does not hold the patched resource:\n%s\nwritten:\n%s", want, out)
	}
}

const deleteSrc = `apiVersion: apps/v1
kind: Deployment
metadata:
  name: web
  annotations:
    # about keep
    keep: "1"
    old: "1"
spec:
  replicas: 2
  paused: true
  selector:
    matchLabels:
      app: web
  template:
    metadata:
      labels:
        app: web
    spec:
      containers:
      - name: app
        image: a
        imagePullPolicy: Always
      - name: extra
        image: b
`

// The table of go-kure/launcher#2265, for WriteToFile and for WritePatchedFiles.
func TestWriteBack_DropsADeletedField(t *testing.T) {
	const target = "deployment.web"
	rows := []struct{ name, patch, gone string }{
		{"field", fieldPatch(target, "spec.paused[delete]", `""`), "paused"},
		{"annotation", fieldPatch(target, "metadata.annotations.old[delete]", `""`), "old:"},
		{"strategic null", "- target: " + target + "\n  type: strategic\n  patch:\n    spec:\n      paused: null\n", "paused"},
		{"list item", fieldPatch(target, "spec.template.spec.containers[delete=name=extra]", `""`), "extra"},
		{"field in a list item", fieldPatch(target, "spec.template.spec.containers[name=app].imagePullPolicy[delete]", `""`), "imagePullPolicy"},
		{"control", fieldPatch(target, "spec.replicas", "3"), "replicas: 2"},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			out, doc, err := writeSet(t, deleteSrc, row.patch)
			if err != nil {
				t.Fatalf("WriteToFile: %v", err)
			}
			if strings.Contains(out, row.gone) || !strings.Contains(out, "# about keep") {
				t.Errorf("want %q gone and the comment kept:\n%s", row.gone, out)
			}
			requirePatched(t, out, doc)

			dir := t.TempDir()
			patchFile, src := filepath.Join(dir, "p.yaml"), filepath.Join(dir, "src.yaml")
			if err := os.WriteFile(patchFile, []byte(row.patch), 0o600); err != nil {
				t.Fatal(err)
			}
			docs, err := LoadResourcesWithStructure(strings.NewReader(deleteSrc))
			if err != nil {
				t.Fatal(err)
			}
			set := &PatchableAppSet{DocumentSet: docs}
			if err := set.WritePatchedFiles(src, []string{patchFile}, dir); err != nil {
				t.Fatalf("WritePatchedFiles: %v", err)
			}
			text, err := os.ReadFile(GenerateOutputFilename(src, patchFile, dir))
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(text), row.gone) {
				t.Errorf("WritePatchedFiles: want %q gone:\n%s", row.gone, text)
			}
		})
	}
}

// A delete that the authored layout cannot show, or could lose, ends with a file that holds the
// patched resource.
func TestWriteBack_DeleteKeepsTheData(t *testing.T) {
	const merged = widgetHead + "spec:\n  base: &b\n    k: v\n  data:\n    <<: *b\n    o: p\n"
	rows := []struct{ name, src, patch string }{
		{"the only key of a mapping", widgetHead + "spec:\n  data:\n    a: b\n", fieldPatch("widget.w", "spec.data.a[delete]", `""`)},
		{"a key from a merge key", merged, fieldPatch("widget.w", "spec.data.k[delete]", `""`)},
		{"the anchor of a merge key", merged, fieldPatch("widget.w", "spec.base[delete]", `""`)},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			out, doc, err := writeSet(t, row.src, row.patch)
			if err != nil {
				t.Fatalf("WriteToFile: %v", err)
			}
			requirePatched(t, out, doc)
		})
	}
}

// A comment under a deleted key goes with it, and a heading set off by blank lines stays. A null
// key of the root mapping is no part of the resource and stays.
func TestWriteBack_DeleteKeepsWhatWasNotDeleted(t *testing.T) {
	const src = widgetHead + "data:\n  a: \"1\"\n  # under a\n\n  # heading\n\n  b: \"2\"\n~: x\n"
	out, doc, err := writeSet(t, src, fieldPatch("widget.w", "data.a[delete]", `""`))
	if err != nil {
		t.Fatalf("WriteToFile: %v", err)
	}
	if strings.Contains(out, "under a") || !strings.Contains(out, "# heading") || !strings.Contains(out, "~: x") {
		t.Errorf("want the comment under a gone, the heading and the null key kept:\n%s", out)
	}
	requirePatched(t, out, doc)
}

// What is written and what is not. A resource without a name or a kind loads, so it is written. A
// number that does not survive a write and a load (an integer past 64 bits reads as a float, which
// is written another way) costs the document no comment. A resource whose own YAML does not load
// is an error, and no file is written.
func TestWriteBack_WritesOnlyTextThatLoads(t *testing.T) {
	const src = widgetHead + "# about spec\nspec:\n  a: b\n"
	// A strategic patch on a known kind keeps every digit of a number in the resource, which a
	// load of the written text does not.
	release := func(number string) string {
		return "apiVersion: helm.toolkit.fluxcd.io/v2\nkind: HelmRelease\nmetadata:\n  name: x\nspec:\n" +
			"  interval: 1m\n  values:\n    # about n\n    n: " + number + "\n"
	}
	const interval = "- target: helmrelease.x\n  type: strategic\n  patch:\n    spec:\n      interval: 5m\n"
	written := func(number string) string { return "# about n\n    n: " + number + "\n" }
	rows := []struct {
		name, src, patch string
		want, gone, err  string // lines of the written file, or the error
		inexact          bool   // the written number is not the resource's own
	}{
		{"name deleted", src, fieldPatch("widget.w", "metadata.name[delete]", `""`), "# about spec", "name:", "", false},
		{"kind deleted", src, fieldPatch("widget.w", "kind[delete]", `""`), "# about spec", "kind:", "", false},
		{"number 5", release("5"), interval, written("5"), "1m", "", false},
		{"number past 64 bits", release("18446744073709551616"), interval, written("18446744073709552000"), "1m", "", true},
		{"wide float", release("9223372036854775808.0"), interval, written("9223372036854776000"), "1m", "", false},
		{
			"binary key beside an added text key", widgetHead + "data:\n  !!binary /w==: a\n",
			fieldPatch("widget.w", "data./w==", "b"), "", "",
			"cannot be written as YAML that loads", false,
		},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			out, doc, err := writeSet(t, row.src, row.patch)
			if row.err != "" {
				if err == nil || !strings.Contains(err.Error(), row.err) || !strings.Contains(err.Error(), "already defined") {
					t.Errorf("WriteToFile = %v, want %q with the loader's reason", err, row.err)
				}
				if out != "" {
					t.Errorf("a file was written:\n%s", out)
				}
				return
			}
			if err != nil {
				t.Fatalf("WriteToFile: %v", err)
			}
			if !strings.Contains(out, row.want) || strings.Contains(out, row.gone) {
				t.Errorf("want %q kept and %q gone:\n%s", row.want, row.gone, out)
			}
			if !row.inexact {
				requirePatched(t, out, doc)
			}
		})
	}
}
