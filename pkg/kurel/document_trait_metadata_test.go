package kurel_test

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

// These tests pin that a `metadata` trait a trait document asks for on its carrier reaches
// every object of the component it lands on (go-kure/launcher#2303).

const askedType = "asked.acme.example@v1"

// askedTraitDoc asks for the built-in metadata trait on its carrier; pod adds podMetadata,
// which only a component that runs pods takes.
func askedTraitDoc(pod bool) string {
	doc := `apiVersion: launcher.gokure.dev/v1alpha1
kind: Trait
metadata:
  name: asked.acme.example
  version: v1
spec:
  supports: ["*"]
  carrierTraits:
    - id: asked
      type: metadata.launcher.gokure.dev@v1
      properties:
        labels:
          probe: "y"
`
	if pod {
		doc += `        podMetadata:
          labels:
            probepod: "y"
`
	}
	return doc
}

// authoredTraits is the same request, written by the author on the component.
func authoredTraits(pod bool) string {
	traits := `
      traits:
        - type: metadata
          properties:
            labels:
              probe: "y"`
	if pod {
		traits += `
            podMetadata:
              labels:
                probepod: "y"`
	}
	return traits
}

const askedTraits = `
      traits:
        - type: ` + askedType

// oneComponentApp is an application of the one component "web".
func oneComponentApp(typ, props, traits string) string {
	return `apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: shop
  namespace: default
spec:
  components:
    - name: web
      type: ` + typ + `
      properties: ` + props + traits + `
`
}

// appAndSettingsModel puts a trait of its component on its app entry.
const appAndSettingsModel = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Model
metadata:
  name: pair.acme.example
  version: v1
spec:
  outputs: {}
  traitsTo: [app]
  components:
    - id: settings
      type: configmap@v1
      properties:
        data:
          a: b
    - id: app
      type: webservice@v1
      properties:
        image: myregistry/shop:v1.0.0
        port: 8080
`

// labelled returns the objects of a build that carry the label, as sorted "<kind>/<name>".
func labelled(objects map[string]map[string]any) []string {
	var keys []string
	for key, obj := range objects {
		meta, _ := obj["metadata"].(map[string]any)
		if labels, _ := meta["labels"].(map[string]any); labels["probe"] == "y" {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	return keys
}

// buildAsked builds the component "web" with the given traits, the asked trait document and
// the models.
func buildAsked(t *testing.T, typ, props, traits string, pod bool, models map[string]string) map[string]map[string]any {
	t.Helper()
	files := map[string]string{"models/asked.yaml": askedTraitDoc(pod)}
	for name, content := range models {
		files[name] = content
	}
	out, err := buildModelPackage(t, modelPackage(t, oneComponentApp(typ, props, traits), files))
	requireBuilt(t, out, err)
	return buildObjects(t, out)
}

// The trait document gives the output the same trait gives when the author writes it.
func TestDocumentBuild_TraitDocumentMetadataReachesEveryObject(t *testing.T) {
	cases := []struct {
		name, typ, props string
		pod              bool
		want             []string
	}{
		{
			name: "webservice", typ: "webservice",
			props: "{image: myregistry/shop:v1.0.0, port: 8080}", pod: true,
			want: []string{"Deployment/web", "Service/web", "ServiceAccount/web"},
		},
		{
			name: "worker", typ: "worker",
			props: "{image: myregistry/shop:v1.0.0}", pod: true,
			want: []string{"Deployment/web", "ServiceAccount/web"},
		},
		{
			name: "oci with its own source", typ: "oci",
			props: `{source: {url: "oci://reg.example.com/a"}, version: "1.0.0"}`,
			want:  []string{"Kustomization/web", "OCIRepository/web"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			authored := buildAsked(t, tc.typ, tc.props, authoredTraits(tc.pod), tc.pod, nil)
			asked := buildAsked(t, tc.typ, tc.props, askedTraits, tc.pod, nil)
			if got := labelled(authored); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("written by the author, the label is on %v, want %v", got, tc.want)
			}
			if got := labelled(asked); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("asked by the trait document, the label is on %v, want %v", got, tc.want)
			}
			if !reflect.DeepEqual(asked, authored) {
				t.Errorf("asked by the trait document:\n%v\nwritten by the author:\n%v", asked, authored)
			}
		})
	}
}

// On a component of a model type the trait lands on the entry the model names, and reaches
// every object of that entry. The other entries do not get it.
func TestDocumentBuild_TraitDocumentMetadataOnAModelEntry(t *testing.T) {
	got := labelled(buildAsked(t, "pair.acme.example@v1", "{}", askedTraits, true,
		map[string]string{"models/pair.yaml": appAndSettingsModel}))
	want := []string{"Deployment/web-app", "Service/web-app", "ServiceAccount/web-app"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the label is on %v, want %v", got, want)
	}
}

// The members of a postgresql component that share its name get the label. The others do not:
// an author writes the trait on the component to reach them.
func TestDocumentBuild_TraitDocumentMetadataOnPostgresql(t *testing.T) {
	props := `{version: "17", storageSize: 1Gi, pooler: {enabled: true}, ` +
		`databases: [{name: app, owner: app}], ` +
		`backup: {objectStore: {destinationPath: "s3://bucket/db/", s3Credentials: {inheritFromIAMRole: true}}, ` +
		`schedules: [{name: daily, schedule: "0 0 0 * * *"}]}}`
	dir := modelPackage(t, oneComponentApp("postgresql", props, askedTraits),
		map[string]string{"models/asked.yaml": askedTraitDoc(false)})
	out, err := runDocument(t, "build", dir, "--profile", "../../examples/cluster-profiles/prod.yaml")
	requireBuilt(t, out, err)
	objects := buildObjects(t, out)
	if len(objects) <= 2 {
		t.Fatalf("the build holds no member with a name of its own:\n%s", out)
	}
	if got, want := labelled(objects), []string{"Cluster/web", "ObjectStore/web"}; !reflect.DeepEqual(got, want) {
		t.Errorf("the label is on %v, want %v", got, want)
	}
}

// Two values for one key are refused. The refusal names the trait document and the object that
// holds the key, because the author sees only the document's type in the package.
func TestDocumentBuild_TraitDocumentMetadataTwoValuesRefused(t *testing.T) {
	const other = `
        - type: metadata
          properties:
            labels:
              probe: "other"`
	for name, traits := range map[string]string{
		"the author's first": "\n      traits:" + other + "\n        - type: " + askedType,
		"the document first": askedTraits + other,
	} {
		t.Run(name, func(t *testing.T) {
			app := oneComponentApp("webservice", "{image: myregistry/shop:v1.0.0, port: 8080}", traits)
			dir := modelPackage(t, app, map[string]string{"models/asked.yaml": askedTraitDoc(false)})
			_, err := buildModelPackage(t, dir)
			requireRefused(t, err, `labels["probe"]`, `Deployment "web"`, askedType, `component "web"`)
		})
	}
}

// With no trait rule's metadata on the component, the refusal names the object only.
func TestDocumentBuild_AuthoredMetadataTwoValuesRefusedNamesNoTrait(t *testing.T) {
	traits := `
      traits:
        - type: metadata
          properties: {labels: {probe: "y"}}
        - type: metadata
          properties: {labels: {probe: "other"}}`
	app := oneComponentApp("webservice", "{image: myregistry/shop:v1.0.0, port: 8080}", traits)
	_, err := buildModelPackage(t, modelPackage(t, app, nil))
	requireRefused(t, err, `labels["probe"]`, `Deployment "web"`)
	if err != nil && strings.Contains(err.Error(), "takes metadata from") {
		t.Errorf("the refusal names a trait rule that is not there: %v", err)
	}
}
