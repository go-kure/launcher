package definition_test

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
	"github.com/go-kure/launcher/pkg/oam/definition"
)

// The tests in this file hold the loader's route for a CRD with no spec (go-kure/launcher#1821):
// the fields of the object's top level are the component's properties, and they are emitted at
// the top level. The fixture is a made-up kind shaped like a VolumeSnapshotClass: a required
// string, a required enum and a map of strings, with a status the cluster owns.

// noSpecCRD is the CRD of example.gokure.dev/v1alpha1 Gadget, in the scope given. root is lines
// added at the top of the root schema, indented as the properties are.
func noSpecCRD(scope, root string) string {
	return fmt.Sprintf(`apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata:
  name: gadgets.example.gokure.dev
spec:
  group: example.gokure.dev
  names: {kind: Gadget, listKind: GadgetList, plural: gadgets, singular: gadget}
  scope: %s
  versions:
  - name: v1alpha1
    served: true
    storage: true
    schema:
      openAPIV3Schema:
        type: object
%s        properties:
          apiVersion: {type: string}
          kind: {type: string}
          metadata: {type: object}
          driver: {type: string, description: The driver that handles the gadget.}
          deletionPolicy: {type: string, enum: [Delete, Retain]}
          parameters:
            type: object
            additionalProperties: {type: string}
          status: {type: object, properties: {ready: {type: boolean}}}
        required: [deletionPolicy, driver]
`, scope, root)
}

// noSpecDefinition writes a definition of the Gadget kind over crd into a new directory, with
// extra added to its spec (indented two spaces), and returns the path of the document.
func noSpecDefinition(t *testing.T, crd, extra string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "crds"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "crds", "gadgets.yaml"), []byte(crd), 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(crd))
	def := `apiVersion: launcher.gokure.dev/v1alpha1
kind: ComponentDefinition
metadata:
  name: gadget
spec:
  emits:
    apiVersion: example.gokure.dev/v1alpha1
    kind: Gadget
  schema:
    crd: crds/gadgets.yaml
    sha256: ` + hex.EncodeToString(sum[:]) + `
  markerClasses: [secret, image, url, replicas, storage, hostPath]
` + extra
	path := filepath.Join(dir, "gadget.yaml")
	if err := os.WriteFile(path, []byte(def), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func loadGadget(t *testing.T, scope string) *definition.Handler {
	t.Helper()
	h, err := definition.Load(noSpecDefinition(t, noSpecCRD(scope, ""), ""))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return h
}

func goodGadget() map[string]any {
	return map[string]any{
		"driver":         "csi.example.gokure.dev",
		"deletionPolicy": "Delete",
		"parameters":     map[string]any{"tier": "fast"},
	}
}

func TestNoSpec_PublishesTheTopLevelFields(t *testing.T) {
	h := loadGadget(t, "Cluster")
	schema := h.PropertySchema()
	var names []string
	for name := range schema {
		names = append(names, name)
	}
	slices.Sort(names)
	// The identity keys are launcher's, and status is the cluster's: none is published.
	if want := []string{"deletionPolicy", "driver", "parameters"}; !slices.Equal(names, want) {
		t.Fatalf("published properties = %v, want %v", names, want)
	}
	if !schema["driver"].Required || !schema["deletionPolicy"].Required || schema["parameters"].Required {
		t.Errorf("Required: driver %v, deletionPolicy %v, parameters %v; want true, true, false",
			schema["driver"].Required, schema["deletionPolicy"].Required, schema["parameters"].Required)
	}
	if got := schema["parameters"]; got.Type != oam.PropertyTypeObject || got.AdditionalPropertiesSchema == nil ||
		got.AdditionalPropertiesSchema.Type != oam.PropertyTypeString {
		t.Errorf("parameters = %+v, want an object of strings", got)
	}
	if got := schema["driver"]; got.Type != oam.PropertyTypeString || got.Description == "" {
		t.Errorf("driver = %+v, want a described string", got)
	}
	// The kind holds no pod spec and no marker, so no property carries a refusal class.
	for name, p := range schema {
		if len(p.BoundedBy) != 0 {
			t.Errorf("%s is bounded by %v, want no class", name, p.BoundedBy)
		}
	}
}

func TestNoSpec_EmitsTheFieldsAtTheTopLevel(t *testing.T) {
	for _, c := range []struct {
		scope   string
		cluster bool
	}{{"Cluster", true}, {"Namespaced", false}} {
		t.Run(c.scope, func(t *testing.T) {
			h := loadGadget(t, c.scope)
			cfg, err := h.ToApplicationConfig(&oam.Component{Name: "web", Properties: goodGadget()}, "demo")
			if err != nil {
				t.Fatal(err)
			}
			pc, ok := cfg.(*components.PassthroughConfig)
			if !ok {
				t.Fatalf("%T is not a passthrough config", cfg)
			}
			if pc.ClusterScoped != c.cluster {
				t.Errorf("ClusterScoped = %v, want %v", pc.ClusterScoped, c.cluster)
			}
			if _, has := pc.Object["spec"]; has {
				t.Errorf("the object holds a spec: %v", pc.Object)
			}
			if pc.Object["driver"] != "csi.example.gokure.dev" || pc.Object["deletionPolicy"] != "Delete" ||
				pc.Object["apiVersion"] != "example.gokure.dev/v1alpha1" || pc.Object["kind"] != "Gadget" {
				t.Errorf("object = %v, want the authored fields and the identity at the top level", pc.Object)
			}
			if got := pc.Object["parameters"].(map[string]any)["tier"]; got != "fast" {
				t.Errorf("parameters.tier = %v, want fast", got)
			}
			if got := pc.Object["metadata"].(map[string]any)["name"]; got != "web" {
				t.Errorf("metadata.name = %v, want web", got)
			}
			// Through the whole pipeline: the object is built, and generated.
			if err := buildComponent(h, &oam.NoopPolicy{}, goodGadget()); err != nil {
				t.Errorf("build: %v", err)
			}
		})
	}
}

// What the loader does for a kind with a spec is what it did: the spec of the example still
// holds, and a component with no properties carries the empty spec, not a null.
func TestNoSpec_AComponentWithNoPropertiesIsTheCRDsToRefuse(t *testing.T) {
	h := loadGadget(t, "Cluster")
	_, err := h.ToApplicationConfig(&oam.Component{Name: "web"}, "demo")
	if err == nil || !strings.Contains(err.Error(), "driver") {
		t.Errorf("a gadget with no properties: err = %v, want the CRD's required field named", err)
	}
}

func TestNoSpec_RefusesWhatTheCRDRefuses(t *testing.T) {
	with := func(key string, value any) map[string]any {
		props := goodGadget()
		props[key] = value
		return props
	}
	without := func(key string) map[string]any {
		props := goodGadget()
		delete(props, key)
		return props
	}
	cases := []struct {
		name  string
		props map[string]any
		want  string
	}{
		{"an unknown field", with("bogus", 1), "fields the CRD does not declare: bogus"},
		{"a field of the wrong type", with("driver", 5), "driver"},
		{"a value outside the enum", with("deletionPolicy", "Keep"), "deletionPolicy"},
		{"a missing required field", without("deletionPolicy"), "deletionPolicy"},
		{"a map value of the wrong type", with("parameters", map[string]any{"tier": 1}), "parameters"},
		{"an explicit null", with("driver", nil), "driver"},
	}
	h := loadGadget(t, "Cluster")
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := h.ToApplicationConfig(&oam.Component{Name: "web", Properties: c.props}, "demo")
			if err == nil {
				t.Fatal("accepted")
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Errorf("error %q does not hold %q", err, c.want)
			}
		})
	}
}

// The identity keys are launcher's to set, and status is the cluster's. A property of such a name
// is refused whatever its value, and a spelling that differs in case cannot reach the object
// either.
func TestNoSpec_RefusesTheKeysLauncherAndTheClusterOwn(t *testing.T) {
	h := loadGadget(t, "Cluster")
	for _, key := range []string{"apiVersion", "kind", "metadata", "status", "Kind", "METADATA", "Status"} {
		t.Run(key, func(t *testing.T) {
			props := goodGadget()
			props[key] = map[string]any{}
			_, err := h.ToApplicationConfig(&oam.Component{Name: "web", Properties: props}, "demo")
			if err == nil {
				t.Fatal("accepted")
			}
			for _, want := range []string{key, "not authorable"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not hold %q", err, want)
				}
			}
		})
	}
}

// A pod spec or marker path starts at spec, and this kind has none, so a document that lists
// one is refused with the reason, and one that lists only the classes it read is not.
func TestNoSpec_RefusesPathsThatStartAtSpec(t *testing.T) {
	cases := []struct {
		name, extra string
		want        []string
	}{
		{"a podSpecs path", "  podSpecs:\n    - spec.template.spec\n", []string{"declares no spec", "podSpecs"}},
		{"a markers path", "  markers:\n    - path: spec.token\n      class: secret\n", []string{"declares no spec", "markers"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			path := noSpecDefinition(t, noSpecCRD("Cluster", ""), c.extra)
			got := loadRefusal(t, path)
			for _, want := range c.want {
				if !strings.Contains(got, want) {
					t.Errorf("error %q does not hold %q", got, want)
				}
			}
		})
	}
}

// loadRefusal loads the definition at path, which must be refused, and returns the refusal
// without the path: the path holds the name of the test, and a word of it must not satisfy a check.
func loadRefusal(t *testing.T, path string) string {
	t.Helper()
	_, err := definition.Load(path)
	if err == nil {
		t.Fatal("loaded")
	}
	return strings.ReplaceAll(err.Error(), path, "<definition>")
}

func TestNoSpec_RefusesAnOpenRootAndAKindWithNoField(t *testing.T) {
	cases := []struct {
		name, crd string
		want      string
	}{
		{"an open root", noSpecCRD("Cluster", "        x-kubernetes-preserve-unknown-fields: true\n"), "open"},
		{"no field of its own", strings.NewReplacer(
			"          driver: {type: string, description: The driver that handles the gadget.}\n", "",
			"          deletionPolicy: {type: string, enum: [Delete, Retain]}\n", "",
			"          parameters:\n            type: object\n            additionalProperties: {type: string}\n", "",
			"        required: [deletionPolicy, driver]\n", "").Replace(noSpecCRD("Cluster", "")),
			"declares no spec and no field of its own"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := loadRefusal(t, noSpecDefinition(t, c.crd, "")); !strings.Contains(got, c.want) {
				t.Errorf("error %q does not hold %q", got, c.want)
			}
		})
	}
}

// This kind holds no pod spec (one that did would be refused at load), so its component names
// no node for the pod policy, and the object a default could fill is read as any other.
func TestNoSpec_RecognizesNoPodSpec(t *testing.T) {
	h := loadGadget(t, "Cluster")
	cfg, err := h.ToApplicationConfig(&oam.Component{Name: "web", Properties: goodGadget()}, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if pc := cfg.(*components.PassthroughConfig); len(pc.PodSpecPaths) != 0 {
		t.Errorf("PodSpecPaths = %v, want none", pc.PodSpecPaths)
	}
}
