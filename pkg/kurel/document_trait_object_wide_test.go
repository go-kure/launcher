package kurel_test

import (
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"

	libkurel "github.com/go-kure/launcher/pkg/kurel"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/shipped"
)

// These tests pin that the object-wide traits, `metadata`, `prune-protection` and
// `force-replace`, cover the same objects whether an author writes them on a component or a
// trait document asks for them on its carrier (go-kure/launcher#2308).

const wrappedType = "wrapped.acme.example@v1"

const objectWideDoc = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Trait
metadata:
  name: asked.acme.example
  version: v1
spec:
  supports: ["*"]
  carrierTraits:
    - id: meta
      type: metadata.launcher.gokure.dev@v1
      properties:
        labels:
          probe: "y"
    - id: keep
      type: prune-protection.launcher.gokure.dev@v1
    - id: force
      type: force-replace.launcher.gokure.dev@v1
`

// wrappedDoc asks for the trait document that asks for the object-wide traits.
const wrappedDoc = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Trait
metadata:
  name: wrapped.acme.example
  version: v1
spec:
  supports: ["*"]
  carrierTraits:
    - id: inner
      type: ` + askedType + `
`

// addingDoc adds a component of its own beside the carrier.
const addingDoc = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Trait
metadata:
  name: asked.acme.example
  version: v1
spec:
  supports: ["*"]
  components:
    - id: info
      name: info
      type: configmap@v1
      properties:
        data:
          a: b
  carrierTraits:
    - id: meta
      type: metadata.launcher.gokure.dev@v1
      properties:
        labels:
          probe: "y"
    - id: keep
      type: prune-protection.launcher.gokure.dev@v1
    - id: force
      type: force-replace.launcher.gokure.dev@v1
`

const writtenObjectWide = `
      traits:
        - type: metadata
          properties:
            labels:
              probe: "y"
        - type: prune-protection
        - type: force-replace`

const allPostgresqlObjects = `{version: "17", storageSize: 1Gi, pooler: {enabled: true}, ` +
	`databases: [{name: app, owner: app, databaseReclaimPolicy: delete}], ` +
	`backup: {objectStore: {destinationPath: "s3://bucket/db/", s3Credentials: {inheritFromIAMRole: true}}, ` +
	`schedules: [{name: daily, schedule: "0 0 0 * * *"}]}, ` +
	`recovery: {source: {serverName: origin, objectStore: {destinationPath: "s3://bucket/origin/", s3Credentials: {inheritFromIAMRole: true}}}}}`

// reached is what the object-wide traits did to one object.
type reached struct {
	Label    bool
	Delivery stack.DeliveryIntent
}

var (
	notReached   = reached{}
	fullyReached = reached{Label: true, Delivery: stack.DeliveryIntent{PruneProtection: true, ForceReplace: true}}
)

// documentObjects transforms the package at dir through the library and returns what
// reached each object, by "<kind>/<name>".
func documentObjects(t *testing.T, dir string) (map[string]reached, error) {
	t.Helper()
	transformer := libkurel.NewBuiltinTransformer()
	ships, err := shipped.Load(transformer)
	if err != nil {
		t.Fatal(err)
	}
	if err := registerModels(transformer, ships, filepath.Join(dir, "models"), nil); err != nil {
		t.Fatalf("loading models: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "app.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	app, err := oam.ParseWithExtraTypes(data, nil, transformer.LowerableTypes())
	if err != nil {
		t.Fatalf("parsing: %v", err)
	}
	cluster, err := transformer.Transform(app, oam.TransformContext{})
	if err != nil {
		return nil, err
	}
	out := map[string]reached{}
	var refused error
	var bundle func(*stack.Bundle)
	bundle = func(b *stack.Bundle) {
		if b == nil {
			return
		}
		for _, child := range b.Children {
			bundle(child)
		}
		for _, a := range b.Applications {
			objects, err := a.Generate()
			if err != nil {
				refused = err
				continue
			}
			for _, o := range objects {
				key := (*o).GetObjectKind().GroupVersionKind().Kind + "/" + (*o).GetName()
				out[key] = reached{Label: (*o).GetLabels()["probe"] == "y", Delivery: a.Delivery}
			}
		}
	}
	var node func(*stack.Node)
	node = func(n *stack.Node) {
		bundle(n.Bundle)
		for _, child := range n.Children {
			node(child)
		}
	}
	node(cluster.Node)
	return out, refused
}

// generatedSource is the name the helm rule gives the source of identity in the
// application "shop".
func generatedSource(identity string) string {
	sum := sha256.Sum256([]byte(identity))
	return "shop-source-" + hex.EncodeToString(sum[:])[:10]
}

// kinds is the sorted keys of the objects in state want.
func kinds(objects map[string]reached, want reached) []string {
	var out []string
	for _, key := range slices.Sorted(maps.Keys(objects)) {
		if objects[key] == want {
			out = append(out, key)
		}
	}
	return out
}

func mustDocumentObjects(t *testing.T, app string, files map[string]string) map[string]reached {
	t.Helper()
	got, err := documentObjects(t, modelPackage(t, app, files))
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	return got
}

// Every object of a component is covered, by both routes; a generated source of the
// document is covered by neither.
func TestDocumentBuild_ObjectWideTraitsByBothRoutes(t *testing.T) {
	twoOCI := func(traits string) string {
		return oneComponentApp("oci", `{source: {url: "oci://reg.example.com/a"}, version: "1.0.0"}`, traits) +
			`    - name: other
      type: oci
      properties: {source: {url: "oci://reg.example.com/a"}, version: "1.0.0"}
`
	}
	app := func(typ, props string) func(string) string {
		return func(traits string) string { return oneComponentApp(typ, props, traits) }
	}
	cases := []struct {
		name   string
		app    func(traits string) string
		models map[string]string
		// covered and untouched are the objects in each state.
		covered, untouched []string
	}{
		{
			name:    "webservice",
			app:     app("webservice", "{image: myregistry/shop:v1.0.0, port: 8080}"),
			covered: []string{"Deployment/web", "Service/web", "ServiceAccount/web"},
		},
		{
			name: "postgresql",
			app:  app("postgresql", allPostgresqlObjects),
			covered: []string{
				"Cluster/web", "Database/web-app", "ObjectStore/web", "ObjectStore/web-recovery-source",
				"Pooler/web-pooler", "ScheduledBackup/web-daily",
			},
		},
		{
			name:    "a model with traitsTo",
			app:     app("pair.acme.example@v1", "{}"),
			models:  map[string]string{"models/pair.yaml": appAndSettingsModel},
			covered: []string{"ConfigMap/web-settings", "Deployment/web-app", "Service/web-app", "ServiceAccount/web-app"},
		},
		{
			name:      "helm with a generated source",
			app:       app("helm", `{chart: api, version: 1.0.0, source: {url: "https://charts.example.com"}}`),
			covered:   []string{"HelmRelease/web"},
			untouched: []string{"HelmRepository/" + generatedSource("helm:https://charts.example.com")},
		},
		{
			name:      "oci with a named source",
			app:       app("oci", `{source: {url: "oci://reg.example.com/a", name: platform}, version: "1.0.0"}`),
			covered:   []string{"Kustomization/web"},
			untouched: []string{"OCIRepository/platform"},
		},
		{
			name:    "oci with its own source",
			app:     app("oci", `{source: {url: "oci://reg.example.com/a"}, version: "1.0.0"}`),
			covered: []string{"Kustomization/web", "OCIRepository/web"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{"models/asked.yaml": objectWideDoc}
			maps.Copy(files, tc.models)
			written := mustDocumentObjects(t, tc.app(writtenObjectWide), files)
			asked := mustDocumentObjects(t, tc.app(askedTraits), files)
			for name, got := range map[string]map[string]reached{"written": written, "asked": asked} {
				if covered := kinds(got, fullyReached); !slices.Equal(covered, tc.covered) {
					t.Errorf("%s: covered = %v, want %v (all: %v)", name, covered, tc.covered, got)
				}
				if untouched := kinds(got, notReached); !slices.Equal(untouched, tc.untouched) {
					t.Errorf("%s: untouched = %v, want %v (all: %v)", name, untouched, tc.untouched, got)
				}
			}
			if !reflect.DeepEqual(asked, written) {
				t.Errorf("asked by the trait document:\n%v\nwritten by the author:\n%v", asked, written)
			}
		})
	}

	// Two consumers share the source; it is neither one's.
	t.Run("two oci components on one source", func(t *testing.T) {
		files := map[string]string{"models/asked.yaml": objectWideDoc}
		written := mustDocumentObjects(t, twoOCI(writtenObjectWide), files)
		asked := mustDocumentObjects(t, twoOCI(askedTraits), files)
		if got := kinds(asked, notReached); len(got) != 2 || !strings.HasPrefix(got[1], "OCIRepository/") {
			t.Errorf("untouched = %v, want the other Kustomization and the shared source", got)
		}
		if !reflect.DeepEqual(asked, written) {
			t.Errorf("asked by the trait document:\n%v\nwritten by the author:\n%v", asked, written)
		}
	})
}

// A trait document that asks for a trait document covers what that one covers.
func TestDocumentBuild_ObjectWideTraitsThroughTwoTraitDocuments(t *testing.T) {
	got := mustDocumentObjects(t,
		oneComponentApp("postgresql", allPostgresqlObjects, "\n      traits:\n        - type: "+wrappedType),
		map[string]string{"models/asked.yaml": objectWideDoc, "models/wrapped.yaml": wrappedDoc})
	if covered := kinds(got, fullyReached); len(covered) != 6 || len(got) != 6 {
		t.Errorf("covered = %v of %v, want all six objects", covered, got)
	}
}

// A component a trait document adds is not a part of the carrier.
func TestDocumentBuild_ObjectWideTraitsNotOnAnAddedComponent(t *testing.T) {
	got := mustDocumentObjects(t,
		oneComponentApp("webservice", "{image: myregistry/shop:v1.0.0, port: 8080}", askedTraits),
		map[string]string{"models/asked.yaml": addingDoc})
	want := []string{"Deployment/web", "Service/web", "ServiceAccount/web"}
	if covered := kinds(got, fullyReached); !slices.Equal(covered, want) {
		t.Errorf("covered = %v, want %v (all: %v)", covered, want, got)
	}
	if untouched := kinds(got, notReached); len(untouched) != 1 || !strings.HasPrefix(untouched[0], "ConfigMap/") {
		t.Errorf("untouched = %v, want the added ConfigMap", untouched)
	}
}

// A trait document that a model writes on one of its entries covers that entry and what
// it lowers into, and no other entry.
func TestDocumentBuild_ObjectWideTraitsOnAnInnerEntry(t *testing.T) {
	const model = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Model
metadata:
  name: stack.acme.example
  version: v1
spec:
  outputs: {}
  components:
    - id: settings
      type: configmap@v1
      properties:
        data:
          a: b
    - id: db
      type: postgresql@v1
      properties:
        pooler:
          enabled: true
        databases:
          - name: app
            owner: app
      traits:
        - type: ` + askedType + `
`
	got := mustDocumentObjects(t, oneComponentApp("stack.acme.example@v1", "{}", ""),
		map[string]string{"models/asked.yaml": objectWideDoc, "models/stack.yaml": model})
	want := []string{"Cluster/web-db", "Database/web-db-app", "Pooler/web-db-pooler"}
	if covered := kinds(got, fullyReached); !slices.Equal(covered, want) {
		t.Errorf("covered = %v, want %v (all: %v)", covered, want, got)
	}
	if untouched := kinds(got, notReached); !slices.Equal(untouched, []string{"ConfigMap/web-settings"}) {
		t.Errorf("untouched = %v, want the ConfigMap of the other entry", untouched)
	}
}

// A second value on an object the trait is shared to is refused, naming the trait.
func TestDocumentBuild_ObjectWideTraitsTwoValuesOnAnotherEntry(t *testing.T) {
	model := strings.Replace(appAndSettingsModel, "          a: b\n", `          a: b
      traits:
        - type: metadata.launcher.gokure.dev@v1
          properties: {labels: {probe: "other"}}
`, 1)
	_, err := documentObjects(t, modelPackage(t, oneComponentApp("pair.acme.example@v1", "{}", askedTraits),
		map[string]string{"models/asked.yaml": objectWideDoc, "models/pair.yaml": model}))
	requireRefused(t, err, `labels["probe"]`, `ConfigMap "web-settings"`, askedType)
}
