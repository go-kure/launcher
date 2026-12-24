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
		{
			"an enum of lists that holds no alias",
			"    storage:\n      type: array\n      enum: [[fast], [nvme]]\n      items:\n        type: class\n        of: [" + scKind + "]\n",
			"spec.inputs.storage.enum[1][0]", "unknown class alias",
		},
		{"a null enum member", class(of + "      enum: [null]\n"), "spec.inputs.storage.enum[0]", "string"},
		{
			"a null in an enum of lists",
			"    storage:\n      type: array\n      enum: [[null]]\n      items:\n        type: class\n        of: [" + scKind + "]\n",
			"spec.inputs.storage.enum[0][0]", "string",
		},
		{
			"a null in a default list",
			"    storage:\n      type: array\n      default: [fast, null]\n      items:\n        type: class\n        of: [" + scKind + "]\n",
			"spec.inputs.storage.default[1]", "no class alias",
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

// claimOf builds comps on a cluster with storageClasses and returns the claim the pvc trait
// named data: <component>-data, after the part that carries it. Each build here has one.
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
			if !ok || !strings.HasSuffix(claim.Name, "-data") {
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
	t.Fatalf("the build made no claim named <component>-data")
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

// The value a user writes on the model's component is held to the input's aliases: at that
// property by the authored check, as for every input, and by the build in any case.
func TestRule_ClassInputRefusesWhatIsNoAlias(t *testing.T) {
	tr, _ := registered(t, classModel(storageInput, volumeParts("${ inputs.storage }")))
	comps := []oam.Component{{Name: "orders", Type: webappType, Properties: map[string]any{"storage": "nvme"}}}
	_, err := tr.ValidateAuthoredProperties(&oam.Application{
		APIVersion: oam.SupportedAPIVersion, Kind: "Application",
		Metadata: oam.Metadata{Name: "shop", Namespace: "demo"},
		Spec:     oam.ApplicationSpec{Components: comps},
	})
	if err == nil || !strings.Contains(err.Error(), "unknown class alias") || !strings.Contains(err.Error(), "properties.storage") {
		t.Fatalf("want the alias refused at properties.storage, got %v", err)
	}
	// Transform alone refuses it too, also where the input fills a plain string, which nothing
	// else would refuse.
	plain := strings.Replace(plainParts, "k: v", `k: "${ inputs.storage }"`, 1)
	for name, parts := range map[string]string{"a class property": volumeParts("${ inputs.storage }"), "a string": plain} {
		tr, _ := registered(t, classModel(storageInput, parts))
		_, err := claimOf(t, tr, comps)
		if err == nil || !strings.Contains(err.Error(), "unknown class alias") || !strings.Contains(err.Error(), "properties.storage") {
			t.Errorf("%s: want the build to refuse the alias at properties.storage, got %v", name, err)
		}
	}
}

// volumeDoc is a trait document of the inputs given that emits a component with one claim.
func volumeDoc(inputs, class string) string {
	return traitHeader + "  inputs:\n" + inputs + `  components:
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
            class: "` + class + `"
`
}

// volumeModel is a model named volume that passes its class input to a claim.
const volumeType = "volume.acme.example@v1"

func volumeModel(of, parts string) string {
	return "apiVersion: launcher.gokure.dev/v1alpha1\nkind: Model\nmetadata:\n  name: volume.acme.example\n  version: v1\nspec:\n  inputs:\n" +
		"    storage:\n      type: class\n      of: [" + of + "]\n" +
		"    many:\n      type: array\n      items:\n        type: class\n        of: [" + of + "]\n" +
		"    named:\n      type: object\n      additionalPropertiesSchema:\n        type: class\n        of: [" + of + "]\n" +
		"  outputs: {}\n  components:\n" + parts
}

// overVolume is a model of the inputs given whose one part is the volume model.
func overVolume(inputs, props string) string {
	return classModel(inputs, "    - id: vol\n      name: vol\n      type: "+volumeType+"\n      properties:\n"+props)
}

// registerAfter registers the model doc on a registry that already holds the volume model.
func registerAfter(t *testing.T, volume, doc string) error {
	t.Helper()
	_, reg := registered(t, volume)
	m, err := model.Load([]byte(doc))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return reg.Register(m)
}

func refusesWiring(t *testing.T, err error, wants ...string) {
	t.Helper()
	if !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("want ErrInvalid, got %v", err)
	}
	for _, want := range append(wants, "type: class") {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%v\nwant it to say %q", err, want)
		}
	}
}

const stringInput = `    storage:
      type: string
`

// An input that is the whole value of a class property is a class input of the property's kinds.
func TestRegister_ClassWiring(t *testing.T) {
	const gwAndIngress = gatewayKind + ", networking.k8s.io/v1/IngressClass"
	const objectInput = "    cfg:\n      type: object\n      properties:\n        name:\n          type: string\n        storage:\n          type: class\n          of: [" + scKind + "]\n"
	register := func(t *testing.T, doc string) error {
		t.Helper()
		m, err := model.Load([]byte(doc))
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		return model.NewRegistry(expandTransformer(t)).Register(m)
	}
	registerTrait := func(t *testing.T, doc string) error {
		t.Helper()
		tt, err := model.LoadTrait([]byte(doc))
		if err != nil {
			t.Fatalf("LoadTrait: %v", err)
		}
		return model.NewRegistry(expandTransformer(t)).RegisterTrait(tt)
	}

	t.Run("a string input on a part trait", func(t *testing.T) {
		err := register(t, classModel(stringInput, volumeParts("${ inputs.storage }")))
		refusesWiring(t, err, "inputs.storage", "spec.components[0].traits[0].properties.class", scKind)
	})
	t.Run("a string field of an object input", func(t *testing.T) {
		err := register(t, classModel(objectInput, volumeParts("${ inputs.cfg.name }")))
		refusesWiring(t, err, "inputs.cfg.name")
	})
	t.Run("a class field of an object input", func(t *testing.T) {
		tr, _ := registered(t, classModel(objectInput, volumeParts("${ inputs.cfg.storage }")))
		claim, err := claimOf(t, tr, []oam.Component{{Name: "orders", Type: webappType, Properties: map[string]any{"cfg": map[string]any{"storage": "fast"}}}})
		if err != nil {
			t.Fatalf("Transform: %v", err)
		}
		if got := prop(t, claim, "spec", "storageClassName"); got != "nvme" {
			t.Errorf("storageClassName = %v, want nvme", got)
		}
	})
	t.Run("what is not judged", func(t *testing.T) {
		for _, class := range []string{"${ inputs.cfg['name'] }", "${ inputs.cfg.name + '' }", "fast"} {
			if err := register(t, classModel(objectInput, volumeParts(class))); err != nil {
				t.Errorf("class: %s: %v", class, err)
			}
		}
	})
	t.Run("a component property", func(t *testing.T) {
		err := registerAfter(t, volumeModel(scKind, volumeParts("${ inputs.storage }")),
			overVolume(stringInput, "        storage: \"${ inputs.storage }\"\n"))
		refusesWiring(t, err, "spec.components[0].properties.storage")
	})
	t.Run("an element of a list", func(t *testing.T) {
		err := registerAfter(t, volumeModel(scKind, volumeParts("${ inputs.storage }")),
			overVolume(stringInput, "        many: [fast, \"${ inputs.storage }\"]\n"))
		refusesWiring(t, err, "spec.components[0].properties.many[1]")
	})
	t.Run("a value under a key that is no string", func(t *testing.T) {
		err := registerAfter(t, volumeModel(scKind, volumeParts("${ inputs.storage }")),
			overVolume(stringInput, "        named:\n          1: \"${ inputs.storage }\"\n"))
		refusesWiring(t, err, "spec.components[0].properties.named.1")
	})
	// In a document a number key is its text, so 01 and "1" are two keys, and the path names the one
	// written. A Go map can hold the integer 1 beside the text "1": two keys of one path.
	t.Run("two keys of one path", func(t *testing.T) {
		for range 20 {
			err := registerAfter(t, volumeModel(scKind, volumeParts("${ inputs.storage }")),
				overVolume(stringInput, "        named:\n          01: \"${ inputs.storage }\"\n          \"1\": null\n"))
			refusesWiring(t, err, "spec.components[0].properties.named.01")
		}
		schema := oam.PropertySchema{Type: oam.PropertyTypeObject, AdditionalPropertiesSchema: &oam.PropertySchema{Type: oam.PropertyTypeClass, Of: []string{scKind}}}
		for range 20 {
			if err := oam.CheckClassAliases(schema, map[any]any{1: "nvme", "1": nil}, "p"); err == nil {
				t.Fatal("the alias nvme beside a null under the same text was taken")
			}
		}
	})
	t.Run("an open field of an object input", func(t *testing.T) {
		open := func(value string) string {
			return "    cfg:\n      type: object\n      additionalPropertiesSchema:\n" + value
		}
		err := register(t, classModel(open("        type: string\n"), volumeParts("${ inputs.cfg.storage }")))
		refusesWiring(t, err, "inputs.cfg.storage")
		if err := register(t, classModel(open("        type: class\n        of: ["+scKind+"]\n"), volumeParts("${ inputs.cfg.storage }"))); err != nil {
			t.Errorf("a class value schema: %v", err)
		}
	})
	t.Run("fewer kinds than the property takes", func(t *testing.T) {
		err := registerAfter(t, volumeModel(gwAndIngress, plainParts),
			overVolume("    route:\n      type: class\n      of: ["+gatewayKind+"]\n", "        storage: \"${ inputs.route }\"\n"))
		if err != nil {
			t.Fatalf("Register: %v", err)
		}
	})
	t.Run("more kinds than the property takes", func(t *testing.T) {
		err := registerAfter(t, volumeModel(gatewayKind, plainParts),
			overVolume("    route:\n      type: class\n      of: ["+gwAndIngress+"]\n", "        storage: \"${ inputs.route }\"\n"))
		refusesWiring(t, err, "inputs.route", gatewayKind)
	})
	t.Run("a trait document, part trait", func(t *testing.T) {
		refusesWiring(t, registerTrait(t, volumeDoc(stringInput, "${ inputs.storage }")), "inputs.storage")
	})
	t.Run("a trait document, carrier trait", func(t *testing.T) {
		doc := traitHeader + "  inputs:\n" + stringInput + "  components:\n" + plainParts +
			"  carrierTraits:\n    - id: vol\n      type: " + pvcType + "\n      properties:\n        name: data\n        size: 1Gi\n        class: \"${ inputs.storage }\"\n"
		refusesWiring(t, registerTrait(t, doc), "spec.carrierTraits[0].properties.class")
	})
	t.Run("a lazy model", func(t *testing.T) {
		tr := expandTransformer(t)
		m, err := model.Load([]byte(classModel(stringInput, volumeParts("${ inputs.storage }"))))
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if err := model.NewRegistry(tr).RegisterLazy(m, "shipped/webapp.yaml"); err != nil {
			t.Fatalf("RegisterLazy: %v", err)
		}
		_, err = claimOf(t, tr, []oam.Component{{Name: "orders", Type: webappType, Properties: map[string]any{"storage": "fast"}}})
		if err == nil || !strings.Contains(err.Error(), "type: class") || !strings.Contains(err.Error(), "shipped/webapp.yaml") {
			t.Fatalf("want the wiring refused and the source named, got %v", err)
		}
	})
}

// A wrong alias on a trait document is refused at the trait's own property, not at its part.
func TestTraitRule_ClassInputRefusesWhatIsNoAlias(t *testing.T) {
	tr, _ := registeredTrait(t, volumeDoc(storageInput, "${ inputs.storage }"))
	_, err := claimOf(t, tr, stamped("orders", map[string]any{"storage": "nvme"}))
	if err == nil {
		t.Fatal("the alias nvme was taken")
	}
	for _, want := range []string{"unknown class alias", "stamp.acme.example", "properties.storage"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%v\nwant it to say %q", err, want)
		}
	}
}

// The same holds for an alias below the top level of the trait's properties.
func TestTraitRule_NestedClassInputRefusesWhatIsNoAlias(t *testing.T) {
	const class = "type: class\n          of: [" + scKind + "]\n"
	for _, tc := range []struct {
		name, inputs, read, path string
		props                    map[string]any
	}{
		{
			"a field", "    cfg:\n      type: object\n      properties:\n        storage:\n          " + class,
			"${ inputs.cfg.storage }", "properties.cfg.storage", map[string]any{"cfg": map[string]any{"storage": "nvme"}},
		},
		{
			"a list element", "    many:\n      type: array\n      items:\n          " + class,
			"fast", "properties.many[1]", map[string]any{"many": []any{"fast", "nvme"}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr, _ := registeredTrait(t, volumeDoc(tc.inputs, tc.read))
			_, err := claimOf(t, tr, stamped("orders", tc.props))
			if err == nil || !strings.Contains(err.Error(), "unknown class alias") || !strings.Contains(err.Error(), tc.path) || strings.Contains(err.Error(), pvcType) {
				t.Fatalf("want the alias refused at %s of the document's trait, got %v", tc.path, err)
			}
		})
	}
}

// A trait document that was given no class leaves it unwritten: its part takes the default and
// reports the one resolution.
func TestTraitRule_UnwrittenClassInputIsResolvedOnce(t *testing.T) {
	tr, _ := registeredTrait(t, volumeDoc(storageInput, "${ inputs.storage }"))
	app := &oam.Application{
		APIVersion: oam.SupportedAPIVersion, Kind: "Application",
		Metadata: oam.Metadata{Name: "shop", Namespace: "demo"},
		Spec:     oam.ApplicationSpec{Components: stamped("orders", nil)},
	}
	_, res, err := tr.TransformWithPolicy(app, oam.TransformContext{Namespace: "demo", Classes: storageClasses()})
	if err != nil {
		t.Fatalf("TransformWithPolicy: %v", err)
	}
	if len(res.Classes) != 1 || res.Classes[0].Class != "standard" || res.Classes[0].Trait == stampType || res.Classes[0].How != oam.ClassDefaulted {
		t.Fatalf("Classes = %+v, want one default, reported at the claim", res.Classes)
	}
}

// A class field of a feature that is switched off, left out or written null, is no error and
// chooses no class: the part the switch gates is not built.
func TestClassInput_InASwitchedOffGroup(t *testing.T) {
	const inputs = "    cfg:\n      type: object\n      enabledByDefault: false\n      properties:\n" +
		"        storage:\n          type: class\n          of: [" + scKind + "]\n"
	// A field of an object input reads as dyn, so the gate compares it to be a bool.
	const when = "      when: \"${ inputs.cfg.enabled == true }\"\n"
	gatedModel := classModel(inputs, strings.Replace(volumeParts("${ inputs.cfg.storage }"),
		"      name: app\n", "      name: app\n"+when, 1)+plainParts)
	gatedTrait := strings.Replace(volumeDoc(inputs, "${ inputs.cfg.storage }"),
		"      name: extra\n", "      name: extra\n"+when, 1) + plainParts
	for _, doc := range []struct {
		name     string
		register func(t *testing.T) *oam.Transformer
		comps    func(props map[string]any) []oam.Component
	}{
		{
			"a model",
			func(t *testing.T) *oam.Transformer { tr, _ := registered(t, gatedModel); return tr },
			func(props map[string]any) []oam.Component {
				return []oam.Component{{Name: "orders", Type: webappType, Properties: props}}
			},
		},
		{
			"a trait document",
			func(t *testing.T) *oam.Transformer { tr, _ := registeredTrait(t, gatedTrait); return tr },
			func(props map[string]any) []oam.Component { return stamped("orders", props) },
		},
	} {
		for _, tc := range []struct {
			name    string
			cfg     map[string]any
			classes []string
		}{
			{"not written", nil, nil},
			{"off, left out", map[string]any{"enabled": false}, nil},
			{"off, null", map[string]any{"enabled": false, "storage": nil}, nil},
			// The control: the same documents choose a class once the group is on.
			{"on", map[string]any{"enabled": true, "storage": "fast"}, []string{"nvme"}},
		} {
			t.Run(doc.name+", "+tc.name, func(t *testing.T) {
				tr := doc.register(t)
				app := &oam.Application{
					APIVersion: oam.SupportedAPIVersion, Kind: "Application",
					Metadata: oam.Metadata{Name: "shop", Namespace: "demo"},
					Spec:     oam.ApplicationSpec{Components: doc.comps(map[string]any{"cfg": tc.cfg})},
				}
				if _, err := tr.ValidateAuthoredProperties(app); err != nil {
					t.Fatalf("ValidateAuthoredProperties: %v", err)
				}
				_, res, err := tr.TransformWithPolicy(app, oam.TransformContext{Namespace: "demo", Classes: storageClasses()})
				if err != nil {
					t.Fatalf("TransformWithPolicy: %v", err)
				}
				var got []string
				for _, c := range res.Classes {
					got = append(got, c.Class)
				}
				if !reflect.DeepEqual(got, tc.classes) {
					t.Errorf("classes = %v, want %v", got, tc.classes)
				}
			})
		}
	}
}

// A trait document gets the alias its user wrote, not the class name the engine resolves for a
// trait that builds objects: its parts resolve the alias themselves.
func TestTraitRule_ClassInputReachesAClaim(t *testing.T) {
	doc := volumeDoc(storageInput, "${ inputs.storage }")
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
