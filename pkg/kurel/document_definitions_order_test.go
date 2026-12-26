package kurel_test

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// These tests pin that the definitions of a package give the same result whatever their
// file names (go-kure/launcher#1873).

// exampleFile reads a file of the component definition example.
func exampleFile(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(componentDefinitionExample, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// twoVersionCRD is the example's BatchJob CRD with a second served version, v1beta1, of the
// same schema.
func twoVersionCRD(t *testing.T) string {
	t.Helper()
	crd := exampleFile(t, "definitions/crds/batchjob.yaml")
	i := strings.Index(crd, "  - name: v1alpha1\n")
	if i < 0 {
		t.Fatal("the example CRD has no v1alpha1 version entry")
	}
	beta := strings.NewReplacer("name: v1alpha1", "name: v1beta1", "storage: true", "storage: false").Replace(crd[i:])
	return crd + beta
}

// gadgetCRD is the example's CRD for another kind, Gadget, in the same group.
func gadgetCRD(t *testing.T) string {
	t.Helper()
	return strings.NewReplacer("BatchJob", "Gadget", "batchjobs", "gadgets", "batchjob", "gadget").
		Replace(exampleFile(t, "definitions/crds/batchjob.yaml"))
}

// definitionDoc is the example's definition with its type name, the apiVersion and kind it
// emits, and the CRD file it pins (path relative to definitions/, with that file's content).
func definitionDoc(t *testing.T, typeName, apiVersion, kind, crdPath, crd string) string {
	t.Helper()
	sum := sha256.Sum256([]byte(crd))
	doc := strings.NewReplacer(
		"name: batch-job", "name: "+typeName,
		"apiVersion: example.gokure.dev/v1alpha1", "apiVersion: "+apiVersion,
		"kind: BatchJob", "kind: "+kind,
		"crd: crds/batchjob.yaml", "crd: "+crdPath,
	).Replace(exampleFile(t, "definitions/batchjob.yaml"))
	return componentDefinitionDigest.ReplaceAllString(doc, "sha256: "+hex.EncodeToString(sum[:]))
}

// buildDefinitionsPackage builds the example's application with its component of type typ,
// and a definitions/ directory of files (paths relative to the package).
func buildDefinitionsPackage(t *testing.T, typ string, files map[string]string) (string, error) {
	t.Helper()
	dir := t.TempDir()
	writeTempFile(t, dir, "app.yaml", strings.Replace(exampleFile(t, "app.yaml"), "type: batch-job", "type: "+typ, 1))
	writeTempFile(t, dir, "cluster.yaml", exampleFile(t, "cluster.yaml"))
	for name, content := range files {
		if err := os.MkdirAll(filepath.Join(dir, filepath.Dir(name)), 0o755); err != nil {
			t.Fatal(err)
		}
		writeTempFile(t, dir, name, content)
	}
	return runDocument(t, "build", dir, "--profile", filepath.Join(dir, "cluster.yaml"))
}

// Two versions of one kind, one of them under the kind's short name: the definition whose type
// name is that short name registers first, whichever file name sorts first.
func TestDocumentBuild_ComponentDefinitionsLoadInAnyFileOrder(t *testing.T) {
	crd := twoVersionCRD(t)
	current := definitionDoc(t, "batchjob", "example.gokure.dev/v1beta1", "BatchJob", "crds/batchjob.yaml", crd)
	older := definitionDoc(t, "batchjob-v1alpha1", "example.gokure.dev/v1alpha1", "BatchJob", "crds/batchjob.yaml", crd)
	orders := map[string][2]string{"the short name sorts first": {current, older}, "the short name sorts last": {older, current}}
	for name, docs := range orders {
		t.Run(name, func(t *testing.T) {
			files := map[string]string{
				"definitions/crds/batchjob.yaml": crd,
				"definitions/a.yaml":             docs[0],
				"definitions/b.yaml":             docs[1],
			}
			for typ, want := range map[string]string{
				"batchjob-v1alpha1": "apiVersion: example.gokure.dev/v1alpha1\n",
				"batchjob@v1beta1":  "apiVersion: example.gokure.dev/v1beta1\n",
			} {
				out, err := buildDefinitionsPackage(t, typ, files)
				requireBuilt(t, out, err, want, "kind: BatchJob\n", "name: nightly\n")
			}
		})
	}
}

// A type name that is the short name of another kind's two versions is held by a type the name
// would never reach. Before go-kure/launcher#1873 that package built only when the definition
// of that type name sorted after both versions; now it registers first in every order, and the
// version whose short name it holds is refused, naming both files.
func TestDocumentBuild_ComponentDefinitionsShadowedShortNameRefusedInEveryOrder(t *testing.T) {
	crd, gadget := twoVersionCRD(t), gadgetCRD(t)
	files := map[string]string{
		"definitions/crds/batchjob.yaml": crd,
		"definitions/crds/gadget.yaml":   gadget,
		"definitions/m.yaml":             definitionDoc(t, "batchjob-v1alpha1", "example.gokure.dev/v1alpha1", "BatchJob", "crds/batchjob.yaml", crd),
		"definitions/n.yaml":             definitionDoc(t, "batchjob-v1beta1", "example.gokure.dev/v1beta1", "BatchJob", "crds/batchjob.yaml", crd),
	}
	shadow := definitionDoc(t, "batchjob", "example.gokure.dev/v1alpha1", "Gadget", "crds/gadget.yaml", gadget)
	for _, name := range []string{"definitions/a.yaml", "definitions/z.yaml"} {
		t.Run(name, func(t *testing.T) {
			withShadow := map[string]string{name: shadow}
			for k, v := range files {
				withShadow[k] = v
			}
			_, err := buildDefinitionsPackage(t, "batchjob-v1alpha1", withShadow)
			requireRefused(t, err, "m.yaml", filepath.Base(name), "its identity also answers to the type name of",
				`the short name "batchjob"`, "is a Component Kind that is already registered")
		})
	}
}

// A refusal with another cause, here a type name a built-in holds, keeps the library's reason
// and names the related definition as a fact only, which holds for this cause too.
func TestDocumentBuild_ComponentDefinitionsRelatedFileNamedAsAFactOnly(t *testing.T) {
	batchjob, gadget := exampleFile(t, "definitions/crds/batchjob.yaml"), gadgetCRD(t)
	_, err := buildDefinitionsPackage(t, "batchjob", map[string]string{
		"definitions/crds/batchjob.yaml": batchjob,
		"definitions/crds/gadget.yaml":   gadget,
		// The built-in type bucket refuses this one; its identity's short name is batchjob.
		"definitions/m.yaml": definitionDoc(t, "bucket", "example.gokure.dev/v1alpha1", "BatchJob", "crds/batchjob.yaml", batchjob),
		"definitions/z.yaml": definitionDoc(t, "batchjob", "example.gokure.dev/v1alpha1", "Gadget", "crds/gadget.yaml", gadget),
	})
	requireRefused(t, err, "m.yaml", `the Component Kind "bucket" is already declared`,
		`its identity also answers to the type name of "`, "z.yaml")
}

// Two definitions each of whose type name is the short name of the other's kind have no
// order: the build is refused, naming both files, whichever file name sorts first.
func TestDocumentBuild_ComponentDefinitionsCycleRefusedNamingBothFiles(t *testing.T) {
	batchjob, gadget := exampleFile(t, "definitions/crds/batchjob.yaml"), gadgetCRD(t)
	// Type gadget emits a BatchJob, type batchjob emits a Gadget.
	first := definitionDoc(t, "gadget", "example.gokure.dev/v1alpha1", "BatchJob", "crds/batchjob.yaml", batchjob)
	second := definitionDoc(t, "batchjob", "example.gokure.dev/v1alpha1", "Gadget", "crds/gadget.yaml", gadget)
	for _, docs := range [][2]string{{first, second}, {second, first}} {
		_, err := buildDefinitionsPackage(t, "gadget", map[string]string{
			"definitions/crds/batchjob.yaml": batchjob,
			"definitions/crds/gadget.yaml":   gadget,
			"definitions/a.yaml":             docs[0],
			"definitions/b.yaml":             docs[1],
		})
		requireRefused(t, err, "a cycle", "a.yaml", "b.yaml")
	}
}
