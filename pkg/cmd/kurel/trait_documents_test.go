package kurel

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"gopkg.in/yaml.v3"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/shipped"
)

// These tests pin how `kurel build` loads a `kind: Trait` document (go-kure/launcher#1923):
// from <app dir>/models/ and from the --model files, in the same order as a model, with the
// library's refusals.

// stampTraitDoc is a trait that adds a ConfigMap next to its carrier and stamps a label on the
// carrier's objects. supports names what a test needs.
func stampTraitDoc(supports string) string {
	return `apiVersion: launcher.gokure.dev/v1alpha1
kind: Trait
metadata:
  name: stamp.acme.example
  version: v1
spec:
  celEnv: "1"
  supports: ` + supports + `
  inputs:
    tier:
      type: string
      default: web
  parts:
    - id: info
      name: info
      type: configmap@v1
      properties:
        data:
          component: "${ self.name }"
          tier: "${ inputs.tier }"
  carrierTraits:
    - id: stamp
      type: metadata.launcher.gokure.dev@v1
      properties:
        labels:
          tier: "${ inputs.tier }"
`
}

// traitApp is an application of one webservice that carries the trait type typ.
func traitApp(typ string) string {
	return `apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: shop
  namespace: default
spec:
  components:
    - name: web
      type: webservice
      properties:
        image: myregistry/shop:v1.0.0
        port: 8080
      traits:
        - type: ` + typ + `
          properties:
            tier: frontend
`
}

const stampType = "stamp.acme.example@v1"

// buildObjects decodes the build output into its objects by "<kind>/<name>".
func buildObjects(t *testing.T, out string) map[string]map[string]any {
	t.Helper()
	objects := map[string]map[string]any{}
	for _, raw := range strings.Split(out, "\n---\n") {
		var obj map[string]any
		if err := yaml.Unmarshal([]byte(raw), &obj); err != nil {
			t.Fatalf("decoding an output document: %v\n%s", err, raw)
		}
		if obj == nil {
			continue
		}
		meta, _ := obj["metadata"].(map[string]any)
		objects[fmt.Sprintf("%v/%v", obj["kind"], meta["name"])] = obj
	}
	return objects
}

// requireStamped checks the objects of the stamp trait on the carrier web: the ConfigMap it
// adds, and the label it stamps on the carrier's Deployment.
func requireStamped(t *testing.T, out, tier string) {
	t.Helper()
	objects := buildObjects(t, out)
	cm, ok := objects["ConfigMap/web-info"]
	if !ok {
		t.Fatalf("no ConfigMap web-info:\n%s", out)
	}
	data, _ := cm["data"].(map[string]any)
	if data["component"] != "web" || data["tier"] != tier {
		t.Errorf("ConfigMap web-info: data = %v, want component web and tier %s", data, tier)
	}
	dep, ok := objects["Deployment/web"]
	if !ok {
		t.Fatalf("no Deployment web:\n%s", out)
	}
	meta, _ := dep["metadata"].(map[string]any)
	labels, _ := meta["labels"].(map[string]any)
	if labels["tier"] != tier {
		t.Errorf("Deployment web: labels = %v, want tier %s", labels, tier)
	}
}

// The control: with no trait document loaded, the trait type is unknown.
func TestBuildCommand_TraitDocumentNoneLoadedRefusesTheType(t *testing.T) {
	dir := modelPackage(t, traitApp(stampType), nil)
	_, err := buildModelPackage(t, dir)
	requireRefused(t, err, stampType)
}

// Proof 1 of go-kure/launcher#1923: a trait of models/ on a webservice.
func TestBuildCommand_TraitDocumentOnWebservice(t *testing.T) {
	dir := modelPackage(t, traitApp(stampType), map[string]string{"models/stamp.yaml": stampTraitDoc("[webservice]")})
	out, err := buildModelPackage(t, dir)
	requireBuilt(t, out, err)
	requireStamped(t, out, "frontend")
}

func TestBuildCommand_TraitDocumentFlag(t *testing.T) {
	dir := modelPackage(t, traitApp(stampType), map[string]string{"extra/stamp.yaml": stampTraitDoc(`["*"]`)})
	out, err := buildModelPackage(t, dir, "--model", filepath.Join(dir, "extra", "stamp.yaml"))
	requireBuilt(t, out, err)
	requireStamped(t, out, "frontend")
}

// The trait's own supports list is judged: a trait that does not name webservice is refused.
func TestBuildCommand_TraitDocumentSupportsRefused(t *testing.T) {
	dir := modelPackage(t, traitApp(stampType), map[string]string{"models/stamp.yaml": stampTraitDoc("[worker]")})
	_, err := buildModelPackage(t, dir)
	requireRefused(t, err, "does not support this trait", "worker")
}

// Proof 3 of go-kure/launcher#1923: a short-name type is refused, with the identity named.
func TestBuildCommand_TraitDocumentShortNameRefused(t *testing.T) {
	dir := modelPackage(t, traitApp("stamp.acme.example"), map[string]string{"models/stamp.yaml": stampTraitDoc("[webservice]")})
	_, err := buildModelPackage(t, dir)
	requireRefused(t, err, stampType)
}

// Proof 2 of go-kure/launcher#1923: the policy's forbid list judges the built-in trait the trait
// document writes. kurel build has no policy flag, so the package goes through the loader and a
// transformer that holds a Policy.
func TestTraitDocumentPackage_ForbiddenBuiltinTraitRefused(t *testing.T) {
	dir := modelPackage(t, traitApp(stampType), map[string]string{"models/stamp.yaml": stampTraitDoc("[webservice]")})
	const metadataIdentity = "metadata.launcher.gokure.dev@v1"
	for name, tc := range map[string]struct {
		policy  *builtinCapPolicy
		refused bool
	}{
		"no list":                    {policy: &builtinCapPolicy{}},
		"forbids an unrelated trait": {policy: &builtinCapPolicy{forbidden: []string{"expose"}}},
		"forbids the built-in trait": {policy: &builtinCapPolicy{forbidden: []string{"metadata"}}, refused: true},
		"forbids the trait itself":   {policy: &builtinCapPolicy{forbidden: []string{stampType}}, refused: true},
		// A built-in trait is keyed by its plain name, and a plain entry is compared as written:
		// an entry that is the built-in's full identity matches nothing today
		// (go-kure/launcher#1931). The case pins that, and goes with the fix.
		"forbids the built-in by its identity": {policy: &builtinCapPolicy{forbidden: []string{metadataIdentity}}},
	} {
		t.Run(name, func(t *testing.T) {
			tr := newBuiltinTransformer()
			ships, err := shipped.Load(tr)
			if err != nil {
				t.Fatal(err)
			}
			if err := loadModels(tr, filepath.Join(dir, "models"), nil, ships); err != nil {
				t.Fatalf("loadModels: %v", err)
			}
			app, err := oam.ParseWithExtraTypes([]byte(traitApp(stampType)), nil, tr.LowerableTypes())
			if err != nil {
				t.Fatalf("parsing: %v", err)
			}
			_, _, err = tr.TransformWithPolicy(app, oam.TransformContext{Domain: kurelDomain, Policy: tc.policy})
			switch {
			case tc.refused && err == nil:
				t.Error("the forbid list did not refuse the build")
			case !tc.refused && err != nil:
				t.Errorf("unexpected refusal: %v", err)
			}
		})
	}
}

// A model and a trait name each other in either direction, and the files register in the order
// the names require, whatever the file names.
const traitNamesModel = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Trait
metadata:
  name: stamp.acme.example
  version: v1
spec:
  celEnv: "1"
  supports: ["*"]
  inputs:
    tier:
      type: string
      default: web
  parts:
    - id: settings
      name: settings
      type: settings.acme.example@v1
      properties:
        greeting: from-the-trait
`

const modelNamesTrait = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Model
metadata:
  name: shell.acme.example
  version: v1
spec:
  celEnv: "1"
  outputs: {}
  parts:
    - id: web
      type: webservice@v1
      properties:
        image: myregistry/shop:v1.0.0
        port: 8080
      traits:
        - type: stamp.acme.example@v1
          properties:
            tier: from-the-model
`

const stampAnyTraitDoc = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Trait
metadata:
  name: stamp.acme.example
  version: v1
spec:
  celEnv: "1"
  supports: ["*"]
  inputs:
    tier:
      type: string
      default: web
  carrierTraits:
    - id: stamp
      type: metadata.launcher.gokure.dev@v1
      properties:
        labels:
          tier: "${ inputs.tier }"
`

func TestBuildCommand_TraitNamesAModel(t *testing.T) {
	// The trait file sorts first and needs the model, which sorts second.
	dir := modelPackage(t, traitApp(stampType), map[string]string{
		"models/a-stamp.yaml":    traitNamesModel,
		"models/b-settings.yaml": testBaseModel,
	})
	out, err := buildModelPackage(t, dir)
	requireBuilt(t, out, err, "greeting: from-the-trait")
}

func TestBuildCommand_ModelNamesATrait(t *testing.T) {
	// The model file sorts first and puts the trait on one of its parts.
	dir := modelPackage(t, modelApp("shell.acme.example@v1", "{}"), map[string]string{
		"models/a-shell.yaml": modelNamesTrait,
		"models/b-stamp.yaml": stampAnyTraitDoc,
	})
	out, err := buildModelPackage(t, dir)
	requireBuilt(t, out, err, "tier: from-the-model")
}

func TestBuildCommand_TraitAndModelFlagsNameEachOther(t *testing.T) {
	dir := modelPackage(t, traitApp(stampType), map[string]string{
		"models/stamp.yaml": traitNamesModel,
		"other/base.yaml":   testBaseModel,
	})
	out, err := buildModelPackage(t, dir, "--model", filepath.Join(dir, "other", "base.yaml"))
	requireBuilt(t, out, err, "greeting: from-the-trait")
}

func TestBuildCommand_TraitAndModelCycleRefusedNamingBothFiles(t *testing.T) {
	// The model puts the trait on a part, and the trait has the model as a part.
	cyclicTrait := strings.Replace(traitNamesModel, "settings.acme.example@v1", "shell.acme.example@v1", 1)
	dir := modelPackage(t, modelApp("shell.acme.example@v1", "{}"), map[string]string{
		"models/shell.yaml": modelNamesTrait,
		"models/stamp.yaml": cyclicTrait,
	})
	_, err := buildModelPackage(t, dir)
	requireRefused(t, err, "in a cycle", "shell.yaml", "stamp.yaml")
}

// A component type and a trait type are declared apart, so a model and a trait may share one
// identity, and the order of the files links a name in its own position only. Here model a names
// model b, and trait b names model a: a graph that took the two b documents for one name would
// read a cycle.
func TestLoadModels_ModelAndTraitOfOneIdentityAreNotOneName(t *testing.T) {
	model := func(name, partType string) string {
		return "apiVersion: launcher.gokure.dev/v1alpha1\nkind: Model\nmetadata:\n  name: " + name +
			"\n  version: v1\nspec:\n  celEnv: \"1\"\n  outputs: {}\n  parts:\n    - id: p\n      type: " + partType + "\n"
	}
	trait := "apiVersion: launcher.gokure.dev/v1alpha1\nkind: Trait\nmetadata:\n  name: b.example.org\n  version: v1\n" +
		"spec:\n  celEnv: \"1\"\n  supports: [\"*\"]\n  parts:\n    - id: p\n      type: a.example.org@v1\n"
	dir := modelPackage(t, traitApp(stampType), map[string]string{
		"models/a.yaml":       model("a.example.org", "b.example.org@v1"),
		"models/b-model.yaml": model("b.example.org", "configmap@v1"),
		"models/b-trait.yaml": trait,
	})
	tr := newBuiltinTransformer()
	ships, err := shipped.Load(tr)
	if err != nil {
		t.Fatal(err)
	}
	if err := loadModels(tr, filepath.Join(dir, "models"), nil, ships); err != nil {
		t.Fatalf("loadModels: %v", err)
	}
}

// The kind is read from the node tree, as the loaders read a document: a decode into a struct
// panics on a sequence key beside a merge key (pkg/oam/model load_repair_test.go), and a panic
// in the preliminary read would crash a build the loaders refuse with an error.
func TestLoadModels_KindOfAMalformedDocumentIsReadWithoutAPanic(t *testing.T) {
	for name, doc := range map[string]string{
		"merge key beside a sequence key": "apiVersion: launcher.gokure.dev/v1alpha1\nkind: Model\n? [x]\n: null\n<<: {}\n",
		"not a mapping":                   "- a\n- b\n",
		"empty":                           "",
		"kind not a scalar":               "kind: [Trait]\n",
	} {
		t.Run(name, func(t *testing.T) {
			dir := modelPackage(t, traitApp(stampType), map[string]string{"models/bad.yaml": doc})
			tr := newBuiltinTransformer()
			ships, err := shipped.Load(tr)
			if err != nil {
				t.Fatal(err)
			}
			err = loadModels(tr, filepath.Join(dir, "models"), nil, ships)
			requireRefused(t, err, "bad.yaml")
		})
	}
	if got := documentKind([]byte("apiVersion: v1\nkind: Trait\n")); got != "Trait" {
		t.Errorf("documentKind of a trait = %q, want Trait", got)
	}
}

func TestBuildCommand_TraitDocumentRefusalNamesTheFile(t *testing.T) {
	bad := strings.Replace(stampTraitDoc("[webservice]"), "  supports: [webservice]\n", "", 1)
	dir := modelPackage(t, traitApp(stampType), map[string]string{"models/stamp.yaml": bad})
	_, err := buildModelPackage(t, dir)
	requireRefused(t, err, "stamp.yaml", "spec.supports")
}

// The kind of the document decides the loader: a kind that is neither keeps the refusal of the
// model loader, naming the file.
func TestBuildCommand_ModelsDirectoryRefusesAnUnknownKind(t *testing.T) {
	dir := modelPackage(t, traitApp(stampType), map[string]string{
		"models/stamp.yaml": "apiVersion: launcher.gokure.dev/v1alpha1\nkind: Gadget\nmetadata:\n  name: stamp.acme.example\n  version: v1\n",
	})
	_, err := buildModelPackage(t, dir)
	requireRefused(t, err, "stamp.yaml", `kind "Gadget"`)
}

// A trait of a shipped identity is refused, as a model of one is, naming both.
func TestLoadModels_TraitOfAShippedIdentityRefused(t *testing.T) {
	dir := modelPackage(t, traitApp(stampType), map[string]string{"models/stamp.yaml": stampTraitDoc("[webservice]")})
	tr := newBuiltinTransformer()
	ships, err := shipped.LoadFS(tr, fstest.MapFS{}, fstest.MapFS{}, fstest.MapFS{"stamp.yaml": {Data: []byte(stampTraitDoc(`["*"]`))}})
	if err != nil {
		t.Fatal(err)
	}
	err = loadModels(tr, filepath.Join(dir, "models"), nil, ships)
	requireRefused(t, err, "stamp.yaml", "is shipped by launcher", "trait stamp.yaml")
}

// The example package builds.
func TestBuildCommand_TraitExample(t *testing.T) {
	out, err := runKurel(t, "build", "../../../examples/custom-trait",
		"--profile", "../../../examples/cluster-profiles/minimal.yaml")
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	objects := buildObjects(t, out)
	cm, ok := objects["ConfigMap/web-info"]
	if !ok {
		t.Fatalf("no ConfigMap web-info:\n%s", out)
	}
	if data, _ := cm["data"].(map[string]any); data["tier"] != "frontend" || data["component"] != "web" {
		t.Errorf("ConfigMap web-info: data = %v", data)
	}
	dep, ok := objects["Deployment/web"]
	if !ok {
		t.Fatalf("no Deployment web:\n%s", out)
	}
	meta, _ := dep["metadata"].(map[string]any)
	if labels, _ := meta["labels"].(map[string]any); labels["tier"] != "frontend" {
		t.Errorf("Deployment web: labels = %v, want tier frontend", labels)
	}
}
