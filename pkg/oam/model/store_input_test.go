package model_test

import (
	"reflect"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// These tests pin that an `external-secret` trait launcher itself adds, on a
// part of a model or of a trait document, takes its store from the Cluster
// Profile's classes and lists it (go-kure/launcher#2074).

const (
	cssKind = "external-secrets.io/v1/ClusterSecretStore"
	esType  = "external-secret.launcher.gokure.dev@v1"
)

const storeNameInput = `    store:
      type: string
`

// storePart is a web component that carries one external-secret trait, whose
// store is the input `store`.
func storePart(id string) string {
	return `    - id: ` + id + `
      name: ` + id + `
      type: ` + webType + `
      properties:
        image: registry.example/app:1
        port: 8080
      traits:
        - type: ` + esType + `
          properties:
            secretName: db
            data:
              - secretKey: password
            store: "${ inputs.store }"
`
}

func TestExternalSecretStoreOnAPart(t *testing.T) {
	classes := []oam.ClusterClass{{Name: "vault", Type: cssKind, Default: true}, {Name: "aws", Type: cssKind}}
	for _, doc := range []struct {
		name  string
		comps func(t *testing.T, props map[string]any) (*oam.Transformer, []oam.Component)
	}{
		{"a model", func(t *testing.T, props map[string]any) (*oam.Transformer, []oam.Component) {
			tr, _ := registered(t, classModel(storeNameInput, storePart("app")))
			return tr, []oam.Component{{Name: "orders", Type: webappType, Properties: props}}
		}},
		{"a trait document", func(t *testing.T, props map[string]any) (*oam.Transformer, []oam.Component) {
			tr, _ := registeredTrait(t, traitHeader+"  inputs:\n"+storeNameInput+"  components:\n"+storePart("extra"))
			return tr, stamped("orders", props)
		}},
	} {
		for _, tc := range []struct {
			name  string
			props map[string]any
			class string
			how   oam.ClassHow
		}{
			{"left out", nil, "vault", oam.ClassDefaulted},
			{"written", map[string]any{"store": "aws"}, "aws", "named"},
		} {
			t.Run(doc.name+", "+tc.name, func(t *testing.T) {
				tr, comps := doc.comps(t, tc.props)
				app := &oam.Application{
					APIVersion: oam.SupportedAPIVersion, Kind: "Application",
					Metadata: oam.Metadata{Name: "shop", Namespace: "demo"},
					Spec:     oam.ApplicationSpec{Components: comps},
				}
				_, res, err := tr.TransformWithPolicy(app, oam.TransformContext{Namespace: "demo", Classes: classes})
				if err != nil {
					t.Fatalf("TransformWithPolicy: %v", err)
				}
				var got []string
				for _, c := range res.Classes {
					got = append(got, c.Trait+" "+c.Path+" "+c.Kind+" "+c.Class+" "+string(c.How))
				}
				want := []string{"external-secret store " + cssKind + " " + tc.class + " " + string(tc.how)}
				if len(got) != 1 {
					t.Fatalf("Classes = %q, want one", got)
				}
				// The trait is reported under the name the part wrote.
				got[0] = "external-secret" + got[0][len(res.Classes[0].Trait):]
				if !reflect.DeepEqual(got, want) {
					t.Errorf("Classes = %q, want %q", got, want)
				}
			})
		}
	}
}
