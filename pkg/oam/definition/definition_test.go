package definition_test

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
	"github.com/go-kure/launcher/pkg/oam/definition"
)

// exampleDefinitions is the definitions directory of the example a user starts from.
const exampleDefinitions = "../../kurel/testdata/documents/custom-component/definitions"

var digestLine = regexp.MustCompile(`sha256: [0-9a-f]{64}`)

// copyExample copies the example's definition and CRD into a new directory and
// returns the path of the definition document.
func copyExample(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "crds"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"batchjob.yaml", "crds/batchjob.yaml"} {
		data, err := os.ReadFile(filepath.Join(exampleDefinitions, f))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, f), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return filepath.Join(dir, "batchjob.yaml")
}

// edit replaces the first old in the file at path.
func edit(t *testing.T, path, old, replacement string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), old) {
		t.Fatalf("%s does not hold %q", path, old)
	}
	if err := os.WriteFile(path, []byte(strings.Replace(string(data), old, replacement, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
}

// cutFrom removes the first from in the file at path, and everything after it. A file that
// does not hold from is left as it is.
func cutFrom(t *testing.T, path, from string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	i := strings.Index(string(data), from)
	if i < 0 {
		return
	}
	if err := os.WriteFile(path, data[:i], 0o644); err != nil {
		t.Fatal(err)
	}
}

// writeCRD replaces the CRD with crd and pins its new digest in the definition. The markers of
// the example name nodes of the example's CRD, so they go with it: a case that replaces the CRD
// writes the markers it wants (markerDef).
func writeCRD(t *testing.T, def, crd string) {
	t.Helper()
	crdPath := filepath.Join(filepath.Dir(def), "crds", "batchjob.yaml")
	if err := os.WriteFile(crdPath, []byte(crd), 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(crd))
	data, err := os.ReadFile(def)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(def, digestLine.ReplaceAll(data, []byte("sha256: "+hex.EncodeToString(sum[:]))), 0o644); err != nil {
		t.Fatal(err)
	}
	cutFrom(t, def, "  # The nodes that hold a field")
}

// crdWithSchema is a CRD for example.gokure.dev/v1alpha1 BatchJob whose version
// block is versionBlock, so a case can break one part of it.
func crdWithSchema(versionBlock string) string {
	return `apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata:
  name: batchjobs.example.gokure.dev
spec:
  group: example.gokure.dev
  names: {kind: BatchJob, listKind: BatchJobList, plural: batchjobs, singular: batchjob}
  scope: Namespaced
  versions:
` + versionBlock
}

func TestLoad_Example(t *testing.T) {
	h, err := definition.Load(filepath.Join(exampleDefinitions, "batchjob.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if got := h.TypeName(); got != "batch-job" {
		t.Errorf("TypeName = %q, want batch-job", got)
	}
	if got := h.Identity(); got.Name != "batchjob.example.gokure.dev" || got.Version != "v1alpha1" {
		t.Errorf("Identity = %+v, want batchjob.example.gokure.dev@v1alpha1", got)
	}
	schema := h.PropertySchema()
	for _, name := range []string{"image", "mode", "parallelism", "port", "resources", "env"} {
		if _, ok := schema[name]; !ok {
			t.Errorf("PropertySchema does not publish %q", name)
		}
	}
	if !schema["image"].Required || schema["parallelism"].Required {
		t.Errorf("Required: image %v, parallelism %v; want true, false", schema["image"].Required, schema["parallelism"].Required)
	}
	if got := schema["port"].Types; len(got) != 2 {
		t.Errorf("port Types = %v, want string and integer", got)
	}
}

// A handler may be shared between transformers (go-kure/launcher#1790), so what
// PropertySchema returns is the caller's own: a write into it reaches no later call.
func TestPropertySchema_IsTheCallersOwn(t *testing.T) {
	load := func() *definition.Handler {
		h, err := definition.Load(filepath.Join(exampleDefinitions, "batchjob.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	// A second handler's schema, which the writes below cannot reach, is what to expect.
	h, want := load(), load().PropertySchema()

	// No map, slice or pointer of one call is in another's.
	first, second := h.PropertySchema(), h.PropertySchema()
	for name, p := range first {
		a, b := reflect.ValueOf(p), reflect.ValueOf(second[name])
		for i := range a.NumField() {
			f := a.Field(i)
			reference := slices.Contains([]reflect.Kind{reflect.Map, reflect.Slice, reflect.Pointer}, f.Kind())
			if reference && !f.IsNil() && f.Pointer() == b.Field(i).Pointer() {
				t.Errorf("%s: two calls share %s", name, a.Type().Field(i).Name)
			}
		}
	}

	first["added"] = oam.PropertySchema{Type: oam.PropertyTypeString}
	delete(first, "mode")
	image := first["image"]
	image.Required = false
	first["image"] = image
	first["port"].Types[0] = oam.PropertyTypeBoolean

	if got := h.PropertySchema(); !reflect.DeepEqual(got, want) {
		t.Errorf("after a caller wrote into a returned schema, PropertySchema = %+v, want %+v", got, want)
	}
}

// A spec property with no type, which a CRD may leave to
// x-kubernetes-preserve-unknown-fields, is published as one of no declared type.
func TestLoad_TypelessSpecPropertyIsPublishedOpen(t *testing.T) {
	def := copyExample(t)
	crd, err := os.ReadFile(filepath.Join(filepath.Dir(def), "crds", "batchjob.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	writeCRD(t, def, strings.Replace(string(crd), "              env:\n", "              extra:\n                x-kubernetes-preserve-unknown-fields: true\n              env:\n", 1))
	h, err := definition.Load(def)
	if err != nil {
		t.Fatal(err)
	}
	p, ok := h.PropertySchema()["extra"]
	if !ok || p.Type != "" || len(p.Types) != 0 {
		t.Errorf("extra = %+v (published %v), want a property of no declared type", p, ok)
	}
}

func TestLoad_Refusals(t *testing.T) {
	cases := []struct {
		name string
		edit func(t *testing.T, def string)
		want string
	}{
		{"unknown field in the document", func(t *testing.T, def string) { edit(t, def, "spec:\n", "spec:\n  extra: 1\n") }, "extra"},
		{"wrong apiVersion", func(t *testing.T, def string) {
			edit(t, def, "launcher.gokure.dev/v1alpha1", "launcher.gokure.dev/v1")
		}, "apiVersion"},
		{"no metadata.name", func(t *testing.T, def string) { edit(t, def, "  name: batch-job\n", "") }, "metadata.name"},
		{"metadata.name that reads as a version", func(t *testing.T, def string) { edit(t, def, "  name: batch-job\n", "  name: batch-job@v1\n") }, "plain name"},
		{"emits without a group", func(t *testing.T, def string) {
			edit(t, def, "example.gokure.dev/v1alpha1", "v1alpha1")
		}, "spec.emits"},
		{"absolute crd path", func(t *testing.T, def string) { edit(t, def, "crds/batchjob.yaml", "/etc/hostname") }, "relative path inside"},
		{"crd path that leaves the directory", func(t *testing.T, def string) { edit(t, def, "crds/batchjob.yaml", "../batchjob.yaml") }, "relative path inside"},
		{"digest mismatch", func(t *testing.T, def string) { edit(t, def, "sha256: cfb6", "sha256: 0fb6") }, "the definition pins"},
		{"no digest", func(t *testing.T, def string) {
			data, _ := os.ReadFile(def)
			if err := os.WriteFile(def, digestLine.ReplaceAll(data, nil), 0o644); err != nil {
				t.Fatal(err)
			}
		}, "the definition pins"},
		{"missing crd file", func(t *testing.T, def string) { edit(t, def, "crds/batchjob.yaml", "crds/missing.yaml") }, "reading the pinned CRD"},
		{"CRD names another kind", func(t *testing.T, def string) { edit(t, def, "kind: BatchJob", "kind: Other") }, "spec.emits names Other"},
		{"CRD in another group", func(t *testing.T, def string) {
			edit(t, def, "apiVersion: example.gokure.dev/v1alpha1", "apiVersion: other.gokure.dev/v1alpha1")
		}, "group other.gokure.dev"},
		{"version the CRD does not carry", func(t *testing.T, def string) {
			edit(t, def, "example.gokure.dev/v1alpha1", "example.gokure.dev/v1beta1")
		}, `does not serve version "v1beta1"`},
		{"version that is not served", func(t *testing.T, def string) {
			writeCRD(t, def, crdWithSchema("  - name: v1alpha1\n    served: false\n    storage: true\n    schema:\n      openAPIV3Schema: {type: object}\n"))
		}, "does not serve"},
		{"version with no schema", func(t *testing.T, def string) {
			writeCRD(t, def, crdWithSchema("  - name: v1alpha1\n    served: true\n    storage: true\n"))
		}, "has no schema"},
		{"schema that is not structural", func(t *testing.T, def string) {
			writeCRD(t, def, crdWithSchema("  - name: v1alpha1\n    served: true\n    storage: true\n    schema:\n      openAPIV3Schema:\n        type: object\n        properties:\n          spec:\n            type: object\n            properties:\n              untyped: {}\n"))
		}, "not structural"},
		{"schema with no spec", func(t *testing.T, def string) {
			writeCRD(t, def, crdWithSchema("  - name: v1alpha1\n    served: true\n    storage: true\n    schema:\n      openAPIV3Schema:\n        type: object\n        properties:\n          status: {type: object}\n"))
		}, "declares no spec"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			def := copyExample(t)
			c.edit(t, def)
			_, err := definition.Load(def)
			if err == nil {
				t.Fatal("loaded")
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Errorf("error %q does not hold %q", err, c.want)
			}
		})
	}
}

func TestRegister_RefusesTheSameTypeTwice(t *testing.T) {
	h, err := definition.Load(filepath.Join(exampleDefinitions, "batchjob.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	tr := oam.NewTransformer(nil, nil)
	if err := definition.Register(tr, h); err != nil {
		t.Fatal(err)
	}
	err = definition.Register(tr, h)
	if err == nil || !strings.Contains(err.Error(), `"batch-job" is already declared`) {
		t.Errorf("second Register: %v, want the type refused as already declared", err)
	}
	if _, err := tr.ResolveComponentType("batchjob.example.gokure.dev@v1alpha1"); err != nil {
		t.Errorf("the identity does not resolve: %v", err)
	}
}

// variant copies the example under another type name and kind, in the same group.
func variant(t *testing.T, typeName, kind string) string {
	t.Helper()
	def := copyExample(t)
	crd, err := os.ReadFile(filepath.Join(filepath.Dir(def), "crds", "batchjob.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	writeCRD(t, def, strings.NewReplacer("BatchJob", kind, "batchjob", strings.ToLower(kind)).Replace(string(crd)))
	edit(t, def, "name: batch-job", "name: "+typeName)
	edit(t, def, "kind: BatchJob", "kind: "+kind)
	return def
}

// A type's identity is also known by its short name, so an identity whose short
// name is a type already registered would take that type's name over.
func TestRegister_RefusesAnIdentityThatShadowsARegisteredName(t *testing.T) {
	tr := oam.NewTransformer(nil, nil)
	first, err := definition.Load(variant(t, "widget", "BatchJob"))
	if err != nil {
		t.Fatal(err)
	}
	if err := definition.Register(tr, first); err != nil {
		t.Fatal(err)
	}
	second, err := definition.Load(variant(t, "jobs", "Widget"))
	if err != nil {
		t.Fatal(err)
	}
	err = definition.Register(tr, second)
	if err == nil || !strings.Contains(err.Error(), `"widget"`) {
		t.Fatalf("Register: %v, want the short name widget refused", err)
	}
	if h, ok := tr.ComponentHandlerFor("widget"); !ok || h != oam.ComponentHandler(first) {
		t.Errorf("type widget is no longer the first definition's handler")
	}
}

// The qualified name of an identity resolves before a plain name too: a definition whose
// identity is the plain name of an earlier definition would take that type over, and the later
// definition is refused (go-kure/launcher#1716).
func TestRegister_RefusesAnIdentityWhoseQualifiedNameIsARegisteredName(t *testing.T) {
	tr := oam.NewTransformer(nil, nil)
	first, err := definition.Load(variant(t, "widget.example.gokure.dev", "BatchJob"))
	if err != nil {
		t.Fatal(err)
	}
	if err := definition.Register(tr, first); err != nil {
		t.Fatal(err)
	}
	second, err := definition.Load(variant(t, "widgets", "Widget"))
	if err != nil {
		t.Fatal(err)
	}
	err = definition.Register(tr, second)
	if err == nil || !strings.Contains(err.Error(), `"widget.example.gokure.dev"`) {
		t.Fatalf("Register: %v, want the qualified name widget.example.gokure.dev refused", err)
	}
	if h, ok := tr.ComponentHandlerFor("widget.example.gokure.dev"); !ok || h != oam.ComponentHandler(first) {
		t.Errorf("the name widget.example.gokure.dev is no longer the first definition's handler")
	}
}

// Two versions of one defined kind share a qualified name and keep their own plain names. The
// second is no shadowing: the qualified name is a declared type's, not a plain key nobody claims.
// The built-in webservice makes the short name ambiguous, as in a build, so only the qualified
// name stands between the second definition and its registration (go-kure/launcher#1716).
func TestRegister_AcceptsASecondVersionOfOneType(t *testing.T) {
	tr := oam.NewTransformer(nil, nil)
	tr.RegisterBuiltinComponentLowering(components.WebserviceRule{})
	if err := tr.DeclareComponentTypes(map[string]oam.TypeID{"webservice": {Name: "webservice.launcher.gokure.dev", Version: "v1"}}); err != nil {
		t.Fatal(err)
	}
	alpha, err := definition.Load(variant(t, "webservice-alpha", "Webservice"))
	if err != nil {
		t.Fatal(err)
	}
	if err := definition.Register(tr, alpha); err != nil {
		t.Fatalf("first version: %v", err)
	}
	betaPath := variant(t, "webservice-beta", "Webservice")
	crd, err := os.ReadFile(filepath.Join(filepath.Dir(betaPath), "crds", "batchjob.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	writeCRD(t, betaPath, strings.Replace(string(crd), "name: v1alpha1", "name: v1beta1", 1))
	edit(t, betaPath, "apiVersion: example.gokure.dev/v1alpha1", "apiVersion: example.gokure.dev/v1beta1")
	beta, err := definition.Load(betaPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := definition.Register(tr, beta); err != nil {
		t.Fatalf("second version: %v", err)
	}
	for _, name := range []string{"webservice-alpha", "webservice-beta"} {
		if _, ok := tr.ComponentHandlerFor(name); !ok {
			t.Errorf("the plain name %s reaches no handler", name)
		}
	}
}

// A library transformer may hold a lowering rule with no declared identity;
// the collision is an error, never a panic.
func TestRegister_RefusesALoweringRuleName(t *testing.T) {
	tr := oam.NewTransformer(nil, nil)
	tr.RegisterComponentLowering(components.WebserviceRule{})
	h, err := definition.Load(variant(t, "webservice", "BatchJob"))
	if err != nil {
		t.Fatal(err)
	}
	err = definition.Register(tr, h)
	if err == nil || !strings.Contains(err.Error(), `"webservice"`) {
		t.Errorf("Register: %v, want the name refused", err)
	}
}

// plainKeyRule is a lowering rule a library caller registers under a plain type name and
// declares no identity for.
type plainKeyRule struct{ name string }

func (r plainKeyRule) ComponentType() string { return r.name }

func (plainKeyRule) LowerComponent(*oam.Component, oam.LoweringContext) (oam.LoweringResult, error) {
	return oam.LoweringResult{}, nil
}

// An identity resolves before a plain name, and a definition is known by its short name and by its
// qualified name, so a definition of the plain name of a lowering rule that no declared type claims
// would be built in the rule's place. It is refused for the short name and for the qualified name,
// and nothing is left behind (go-kure/launcher#1719).
func TestRegister_RefusesAnIdentityThatShadowsAnUndeclaredLoweringRule(t *testing.T) {
	cases := []struct{ name, key, want string }{
		{"the short name", "widget", `"widget"`},
		{"the qualified name", "widget.example.gokure.dev", `"widget.example.gokure.dev"`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tr := oam.NewTransformer(nil, nil)
			tr.RegisterComponentLowering(plainKeyRule{c.key})
			h, err := definition.Load(variant(t, "gadgets", "Widget"))
			if err != nil {
				t.Fatal(err)
			}
			err = definition.Register(tr, h)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("Register: %v, want %s refused", err, c.want)
			}
			if _, ok := tr.ComponentLoweringRuleFor(c.key); !ok {
				t.Errorf("the plain name %s no longer reaches its rule", c.key)
			}
			if _, ok := tr.ComponentHandlerFor("gadgets"); ok {
				t.Error("the refused definition left a handler under its type name")
			}
			if id, err := tr.ResolveComponentType(h.Identity().String()); err == nil {
				t.Errorf("the refused definition left its identity declared as %s", id)
			}
		})
	}
}

// A short name that a declared type claims is no plain key nobody claims: a definition of it
// registers, and a reference to the short name is reported ambiguous, never shadowed.
func TestRegister_AcceptsAShortNameADeclaredRuleClaims(t *testing.T) {
	tr := oam.NewTransformer(nil, nil)
	tr.RegisterComponentLowering(plainKeyRule{"gizmo"})
	if err := tr.DeclareComponentTypes(map[string]oam.TypeID{"gizmo": {Name: "widget.acme.example", Version: "v1"}}); err != nil {
		t.Fatal(err)
	}
	h, err := definition.Load(variant(t, "gadgets", "Widget"))
	if err != nil {
		t.Fatal(err)
	}
	if err := definition.Register(tr, h); err != nil {
		t.Fatalf("Register: %v", err)
	}
	if _, err := tr.ResolveComponentType("widget"); !errors.Is(err, oam.ErrTypeReferenceAmbiguous) {
		t.Errorf("widget resolves to %v, want it ambiguous", err)
	}
}

func TestLoad_RefusesADocumentThatIsNotACRD(t *testing.T) {
	def := copyExample(t)
	crd, err := os.ReadFile(filepath.Join(filepath.Dir(def), "crds", "batchjob.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	writeCRD(t, def, strings.Replace(string(crd), "apiVersion: apiextensions.k8s.io/v1\nkind: CustomResourceDefinition\n", "apiVersion: v1\nkind: ConfigMap\n", 1))
	_, err = definition.Load(def)
	if err == nil || !strings.Contains(err.Error(), "CustomResourceDefinition") {
		t.Errorf("Load: %v, want the pinned file refused as no CRD", err)
	}
}

// The published top level is closed, so a spec that is open cannot be published.
func TestLoad_RefusesAnOpenSpec(t *testing.T) {
	cases := []struct{ name, line string }{
		{"additionalProperties", "            additionalProperties: {type: string}\n"},
		{"x-kubernetes-preserve-unknown-fields", "            x-kubernetes-preserve-unknown-fields: true\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			def := copyExample(t)
			writeCRD(t, def, crdWithSchema("  - name: v1alpha1\n    served: true\n    storage: true\n    schema:\n      openAPIV3Schema:\n        type: object\n        properties:\n          spec:\n            type: object\n"+c.line))
			_, err := definition.Load(def)
			if err == nil || !strings.Contains(err.Error(), "spec is open") {
				t.Errorf("Load: %v, want the open spec refused", err)
			}
		})
	}
}

// A relative crd path that a symlink carries out of the definition's directory is
// refused, as an environment binding's path is; the digest of the file it reaches
// would match, so only the containment check stops the read.
func TestLoad_RefusesACRDPathThatASymlinkLeads_Outside(t *testing.T) {
	cases := []struct {
		name string
		link func(t *testing.T, def, outside string)
	}{
		{"a symlinked file", func(t *testing.T, def, outside string) {
			crds := filepath.Join(filepath.Dir(def), "crds")
			if err := os.Rename(filepath.Join(crds, "batchjob.yaml"), filepath.Join(outside, "batchjob.yaml")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(outside, "batchjob.yaml"), filepath.Join(crds, "batchjob.yaml")); err != nil {
				t.Fatal(err)
			}
		}},
		{"a symlinked directory", func(t *testing.T, def, outside string) {
			dir := filepath.Dir(def)
			if err := os.Rename(filepath.Join(dir, "crds"), filepath.Join(outside, "crds")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(outside, "crds"), filepath.Join(dir, "crds")); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			def := copyExample(t)
			c.link(t, def, t.TempDir())
			_, err := definition.Load(def)
			if err == nil || !strings.Contains(err.Error(), "resolves outside") {
				t.Errorf("Load: %v, want the path refused as resolving outside the directory", err)
			}
		})
	}
}

// A symlink that stays inside the definition's directory is read.
func TestLoad_AcceptsACRDPathThatASymlinkLeadsInside(t *testing.T) {
	def := copyExample(t)
	crds := filepath.Join(filepath.Dir(def), "crds")
	if err := os.Symlink("batchjob.yaml", filepath.Join(crds, "alias.yaml")); err != nil {
		t.Fatal(err)
	}
	edit(t, def, "crds/batchjob.yaml", "crds/alias.yaml")
	if _, err := definition.Load(def); err != nil {
		t.Errorf("Load: %v", err)
	}
}

// The API server checks the apiVersion, kind and metadata of a field marked
// x-kubernetes-embedded-resource apart from the schema, which this check does not
// run, so such a CRD is refused at load rather than half checked.
func TestLoad_RefusesAnEmbeddedResource(t *testing.T) {
	cases := []struct{ name, old, replacement, path string }{
		{"in the spec", "              env:\n", "              template:\n                type: object\n                x-kubernetes-embedded-resource: true\n                x-kubernetes-preserve-unknown-fields: true\n              env:\n", "spec.template"},
		{"in an array item", "                    value:\n                      type: string\n", "                    value:\n                      type: string\n                    embedded:\n                      type: object\n                      x-kubernetes-embedded-resource: true\n                      x-kubernetes-preserve-unknown-fields: true\n", "spec.env[].embedded"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			def := copyExample(t)
			crd, err := os.ReadFile(filepath.Join(filepath.Dir(def), "crds", "batchjob.yaml"))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(crd), c.old) {
				t.Fatalf("the example CRD does not hold %q", c.old)
			}
			writeCRD(t, def, strings.Replace(string(crd), c.old, c.replacement, 1))
			_, err = definition.Load(def)
			if err == nil || !strings.Contains(err.Error(), "x-kubernetes-embedded-resource") || !strings.Contains(err.Error(), c.path) {
				t.Errorf("Load: %v, want the embedded resource at %s refused", err, c.path)
			}
		})
	}
}

// A pinned CRD file is one YAML document: a second, valid or not, is refused and
// never left unread.
func TestLoad_RefusesACRDFileWithASecondDocument(t *testing.T) {
	for name, extra := range map[string]string{"a malformed one": "---\nspec: [\n", "a valid one": "---\napiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: x\n"} {
		t.Run(name, func(t *testing.T) {
			def := copyExample(t)
			crd, err := os.ReadFile(filepath.Join(filepath.Dir(def), "crds", "batchjob.yaml"))
			if err != nil {
				t.Fatal(err)
			}
			writeCRD(t, def, string(crd)+extra)
			_, err = definition.Load(def)
			if err == nil || !strings.Contains(err.Error(), "more than one YAML document") {
				t.Errorf("Load: %v, want the second document refused", err)
			}
		})
	}
}

// One YAML document per definition file: a second is refused, never dropped.
func TestLoad_RefusesASecondDocument(t *testing.T) {
	def := copyExample(t)
	data, err := os.ReadFile(def)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(def, append(append(data, "---\n"...), data...), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = definition.Load(def)
	if err == nil || !strings.Contains(err.Error(), "more than one YAML document") {
		t.Errorf("Load: %v, want the second document refused", err)
	}
}
