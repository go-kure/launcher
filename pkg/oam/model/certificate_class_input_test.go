package model_test

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// A class input reaches the `certificate` trait as an alias, from a part of a
// model and from a trait document, and the Certificate takes the ClusterIssuer
// class that serves it (go-kure/launcher#2074).

const (
	issuerKind  = "cert-manager.io/v1/ClusterIssuer"
	certType    = "certificate.launcher.gokure.dev@v1"
	issuerInput = "    issuer:\n      type: class\n      of: [" + issuerKind + "]\n"
)

// issuerName builds comps on a cluster with two issuer classes and returns the
// issuer of the one Certificate.
func issuerName(t *testing.T, tr *oam.Transformer, comps []oam.Component) string {
	t.Helper()
	app := &oam.Application{
		APIVersion: oam.SupportedAPIVersion, Kind: "Application",
		Metadata: oam.Metadata{Name: "shop", Namespace: "demo"},
		Spec:     oam.ApplicationSpec{Components: comps},
	}
	cluster, err := tr.Transform(app, oam.TransformContext{Namespace: "demo", Classes: []oam.ClusterClass{
		{Name: "office-ca", Type: issuerKind, Default: true},
		{Name: "letsencrypt", Type: issuerKind, Serves: []string{"public"}},
	}})
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	apps, err := oam.GenerateApplications(cluster)
	if err != nil {
		t.Fatalf("GenerateApplications: %v", err)
	}
	for _, a := range apps {
		for _, obj := range a.Objects {
			raw, err := json.Marshal(*obj)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			var doc struct {
				Kind string `json:"kind"`
				Spec struct {
					IssuerRef struct {
						Name string `json:"name"`
					} `json:"issuerRef"`
				} `json:"spec"`
			}
			if err := json.Unmarshal(raw, &doc); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if doc.Kind == "Certificate" {
				return doc.Spec.IssuerRef.Name
			}
		}
	}
	t.Fatal("the build made no Certificate")
	return ""
}

func TestRule_ClassInputReachesACertificate(t *testing.T) {
	const parts = `    - id: cfg
      name: cfg
      type: configmap@v1
      properties:
        data:
          k: v
      traits:
        - type: ` + certType + `
          properties:
            name: tls
            dnsNames: [app.example.com]
            class: "${ inputs.issuer }"
`
	for name, tc := range map[string]struct {
		props map[string]any
		want  string
	}{
		"an alias": {map[string]any{"issuer": "public"}, "letsencrypt"},
		"left out": {nil, "office-ca"},
	} {
		t.Run(name, func(t *testing.T) {
			tr, _ := registered(t, classModel(issuerInput, parts))
			if got := issuerName(t, tr, []oam.Component{{Name: "orders", Type: webappType, Properties: tc.props}}); got != tc.want {
				t.Errorf("issuerRef.name = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestTraitRule_ClassInputReachesACertificate(t *testing.T) {
	const doc = traitHeader + "  inputs:\n" + issuerInput + `  components:
    - id: extra
      name: extra
      type: configmap@v1
      properties:
        data:
          k: v
      traits:
        - type: ` + certType + `
          properties:
            name: tls
            dnsNames: [app.example.com]
            class: "${ inputs.issuer }"
`
	tr, _ := registeredTrait(t, doc)
	if got := issuerName(t, tr, stamped("orders", map[string]any{"issuer": "public"})); got != "letsencrypt" {
		t.Errorf("issuerRef.name = %q, want letsencrypt", got)
	}

	// The refusal for a class the cluster does not give keeps its type where the
	// trait comes from a model (go-kure/launcher#2139).
	_, err := tr.Transform(&oam.Application{
		APIVersion: oam.SupportedAPIVersion, Kind: "Application",
		Metadata: oam.Metadata{Name: "shop", Namespace: "demo"},
		Spec:     oam.ApplicationSpec{Components: stamped("orders", map[string]any{"issuer": "public"})},
	}, oam.TransformContext{Namespace: "demo", Classes: []oam.ClusterClass{{Name: "office-ca", Type: issuerKind, Default: true}}})
	var missing *oam.MissingClassError
	if !errors.As(err, &missing) || missing.Name != "public" {
		t.Errorf("err = %v, want an *oam.MissingClassError for %q", err, "public")
	}
}
