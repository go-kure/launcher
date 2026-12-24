package model_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/model"
)

// These tests pin `type: class` on the inputs of a model and of a trait document
// (go-kure/launcher#2074): what the loader takes, and that the alias a user picks reaches the
// property the input fills.

const (
	scKind      = "storage.k8s.io/v1/StorageClass"
	gatewayKind = "gateway.networking.k8s.io/v1/Gateway"
	pvcType     = "pvc.launcher.gokure.dev@v1"
)

// classModel is a model of the inputs and the parts given, both already indented.
func classModel(inputs, parts string) string {
	return "apiVersion: launcher.gokure.dev/v1alpha1\nkind: Model\nmetadata:\n  name: webapp.acme.example\n  version: v1\nspec:\n  inputs:\n" +
		inputs + "  outputs: {}\n  components:\n" + parts
}

const plainParts = `    - id: cfg
      name: cfg
      type: configmap@v1
      properties:
        data:
          k: v
`

func TestLoad_ClassInput(t *testing.T) {
	const inputs = `    storage:
      type: class
      of: [` + scKind + `]
      default: fast
    grouped:
      type: object
      properties:
        storage:
          type: class
          of: [` + scKind + `]
          enum: [fast, bulk]
    many:
      type: array
      items:
        type: class
        of: [` + scKind + `]
`
	m, err := model.Load([]byte(classModel(inputs, plainParts)))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	got := m.Spec.Inputs["storage"]
	if got.Type != oam.PropertyTypeClass || !reflect.DeepEqual(got.Of, []string{scKind}) {
		t.Fatalf("input storage = type %q of %v, want class of %s", got.Type, got.Of, scKind)
	}
	if _, err := model.LoadTrait([]byte(traitHeader + "  inputs:\n" + inputs + "  components:\n" + plainParts)); err != nil {
		t.Fatalf("LoadTrait: %v", err)
	}
}

func TestLoad_ClassInputRefused(t *testing.T) {
	class := func(rest string) string {
		return "    storage:\n      type: class\n" + rest
	}
	of := "      of: [" + scKind + "]\n"
	cases := []struct {
		name, inputs, path, want string
	}{
		{"no of", class(""), "spec.inputs.storage", "without `of`"},
		{"an empty of", class("      of: []\n"), "spec.inputs.storage", "without `of`"},
		{"no class type", class("      of: [apps/v1/Deployment]\n"), "spec.inputs.storage", "no class type"},
		{"mixed property sets", class("      of: [" + scKind + ", " + gatewayKind + "]\n"), "spec.inputs.storage", "property set"},
		{"of on a string", "    storage:\n      type: string\n" + of, "spec.inputs.storage", "`of`"},
		{"class in types", "    storage:\n      types: [class, string]\n" + of, "spec.inputs.storage", "of"},
		{"class in types without of", "    storage:\n      types: [class, string]\n", "spec.inputs.storage", `"class"`},
		{"a default in the wrong case", class(of + "      default: Fast\n"), "spec.inputs.storage.default", `write "fast"`},
		{"a default that is a real name", class(of + "      default: nvme-local\n"), "spec.inputs.storage.default", "unknown class alias"},
		{"a default that is no string", class(of + "      default: 3\n"), "spec.inputs.storage.default", "string"},
		{"an enum value that is no alias", class(of + "      enum: [fast, blk]\n"), "spec.inputs.storage.enum[1]", "unknown class alias"},
		{
			"a nested default",
			"    storage:\n      type: object\n      default:\n        class: nvme-local\n      properties:\n        class:\n          type: class\n          of: [" + scKind + "]\n",
			"spec.inputs.storage.default.class", "unknown class alias",
		},
		{
			"a default in a list",
			"    storage:\n      type: array\n      default: [fast, quick]\n      items:\n        type: class\n        of: [" + scKind + "]\n",
			"spec.inputs.storage.default[1]", "unknown class alias",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := model.Load([]byte(classModel(tc.inputs, plainParts)))
			if !errors.Is(err, model.ErrInvalid) {
				t.Fatalf("Load: want ErrInvalid, got %v", err)
			}
			for _, want := range []string{tc.path, tc.want} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("Load: %v\nwant it to say %q", err, want)
				}
			}
		})
	}
}

// volumeParts is a web component that carries one claim, whose class is the text given.
func volumeParts(class string) string {
	return `    - id: app
      name: app
      type: ` + webType + `
      properties:
        image: registry.example/app:1
        port: 8080
      traits:
        - type: ` + pvcType + `
          properties:
            name: data
            size: 1Gi
            class: "` + class + `"
`
}

const storageInput = `    storage:
      type: class
      of: [` + scKind + `]
`

func storageClasses() []oam.ClusterClass {
	return []oam.ClusterClass{
		{Name: "standard", Type: scKind, Default: true},
		{Name: "nvme", Type: scKind, Serves: []string{"fast"}},
		{Name: "nfs", Type: scKind, Serves: []string{"shared"}},
	}
}

// claimOf builds comps on a cluster with storageClasses and returns the claim named data.
func claimOf(t *testing.T, tr *oam.Transformer, comps []oam.Component) (map[string]any, error) {
	t.Helper()
	app := &oam.Application{
		APIVersion: oam.SupportedAPIVersion, Kind: "Application",
		Metadata: oam.Metadata{Name: "shop", Namespace: "demo"},
		Spec:     oam.ApplicationSpec{Components: comps},
	}
	cluster, err := tr.Transform(app, oam.TransformContext{Namespace: "demo", Classes: storageClasses()})
	if err != nil {
		return nil, err
	}
	apps, err := oam.GenerateApplications(cluster)
	if err != nil {
		return nil, err
	}
	for _, a := range apps {
		for _, o := range a.Objects {
			claim, ok := (*o).(*corev1.PersistentVolumeClaim)
			if !ok || claim.Name != "data" {
				continue
			}
			raw, err := json.Marshal(claim)
			if err != nil {
				t.Fatalf("marshal the claim: %v", err)
			}
			var out map[string]any
			if err := json.Unmarshal(raw, &out); err != nil {
				t.Fatalf("unmarshal the claim: %v", err)
			}
			return out, nil
		}
	}
	t.Fatalf("the build made no claim named data")
	return nil, nil
}

// A class input of a model reaches a claim as an alias, and the claim takes the class that
// serves it, exactly as for an alias written on the trait.
func TestRule_ClassInputReachesAClaim(t *testing.T) {
	cases := []struct {
		name  string
		props map[string]any
		class string
		modes []any
	}{
		{"an alias", map[string]any{"storage": "fast"}, "nvme", []any{"ReadWriteOnce"}},
		{"shared", map[string]any{"storage": "shared"}, "nfs", []any{"ReadWriteMany"}},
		{"left out", nil, "standard", []any{"ReadWriteOnce"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tr, _ := registered(t, classModel(storageInput, volumeParts("${ inputs.storage }")))
			claim, err := claimOf(t, tr, []oam.Component{{Name: "orders", Type: webappType, Properties: tc.props}})
			if err != nil {
				t.Fatalf("Transform: %v", err)
			}
			if got := prop(t, claim, "spec", "storageClassName"); got != tc.class {
				t.Errorf("storageClassName = %v, want %s", got, tc.class)
			}
			if got := prop(t, claim, "spec", "accessModes"); !reflect.DeepEqual(got, tc.modes) {
				t.Errorf("accessModes = %v, want %v", got, tc.modes)
			}
		})
	}
}

// The value a user writes on the model's component is held to the input's aliases.
func TestRule_ClassInputRefusesWhatIsNoAlias(t *testing.T) {
	tr, _ := registered(t, classModel(storageInput, volumeParts("${ inputs.storage }")))
	_, err := claimOf(t, tr, []oam.Component{{Name: "orders", Type: webappType, Properties: map[string]any{"storage": "nvme"}}})
	if err == nil || !strings.Contains(err.Error(), "unknown class alias") || !strings.Contains(err.Error(), "properties.storage") {
		t.Fatalf("want the alias refused at properties.storage, got %v", err)
	}
}

// A trait document gets the alias its user wrote, not the class name the engine resolves for a
// trait that builds objects: its parts resolve the alias themselves.
func TestTraitRule_ClassInputReachesAClaim(t *testing.T) {
	const volume = `    storage:
      type: class
      of: [` + scKind + `]
`
	doc := traitHeader + "  inputs:\n" + volume + `  components:
    - id: extra
      name: extra
      type: ` + webType + `
      properties:
        image: registry.example/app:1
        port: 8080
      traits:
        - type: ` + pvcType + `
          properties:
            name: data
            size: 1Gi
            class: "${ inputs.storage }"
`
	for _, tc := range []struct {
		name  string
		props map[string]any
		class string
	}{
		{"an alias", map[string]any{"storage": "fast"}, "nvme"},
		{"left out", nil, "standard"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr, _ := registeredTrait(t, doc)
			claim, err := claimOf(t, tr, stamped("orders", tc.props))
			if err != nil {
				t.Fatalf("Transform: %v", err)
			}
			if got := prop(t, claim, "spec", "storageClassName"); got != tc.class {
				t.Errorf("storageClassName = %v, want %s", got, tc.class)
			}
		})
	}
}
