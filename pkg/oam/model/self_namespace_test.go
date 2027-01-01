package model_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/model"
)

// These tests pin self.namespace in a Model and a Trait document (go-kure/launcher#2336): the
// namespace the build writes its objects into, the same at every depth, and no default where
// nobody gave a query or a hand-built scope one.

// nsParts is a part whose name and whose data hold self.namespace.
const nsParts = `
    - id: cfg
      name: "cfg-${ self.namespace }"
      type: configmap@v1
      properties:
        data:
          ns: "${ self.namespace }"
`

// nsModel publishes the name of nsParts, so that a query for its outputs renders it.
var nsModel = outputsDoc("webapp.acme.example", "  outputs:\n    cfg: \"${ components.cfg.name }\"\n", nsParts)

const nsTrait = `  components:
    - id: extra
      name: extra
      type: configmap@v1
      properties:
        data:
          ns: "${ self.namespace }"
`

// namespaceCases are where a build takes its namespace from: the document, the override of the
// build, and neither.
var namespaceCases = []struct {
	name, document, override, want string
}{
	{"document", "demo", "", "demo"},
	{"override", "demo", "prod", "prod"},
	{"override alone", "", "prod", "prod"},
	{"neither", "", "", "default"},
}

// builtConfigMaps is the data of each ConfigMap a Transform of comps generates, by name, and
// fails the test where one is not in namespace.
func builtConfigMaps(t *testing.T, tr *oam.Transformer, comps []oam.Component, document, override, namespace string) map[string]map[string]any {
	t.Helper()
	app := &oam.Application{
		APIVersion: oam.SupportedAPIVersion, Kind: "Application",
		Metadata: oam.Metadata{Name: "shop", Namespace: document},
		Spec:     oam.ApplicationSpec{Components: comps},
	}
	cluster, err := tr.Transform(app, oam.TransformContext{Namespace: override})
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	apps, err := oam.GenerateApplications(cluster)
	if err != nil {
		t.Fatalf("GenerateApplications: %v", err)
	}
	out := map[string]map[string]any{}
	for _, a := range apps {
		for _, o := range a.Objects {
			obj := *o
			if got := obj.GetNamespace(); got != namespace {
				t.Errorf("object %s is in namespace %q, want %q", obj.GetName(), got, namespace)
			}
			out[obj.GetName()] = unstructuredData(t, obj)
		}
	}
	return out
}

// unstructuredData is the data of a built ConfigMap.
func unstructuredData(t *testing.T, obj any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(obj)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var m struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	return m.Data
}

func wantNamespace(t *testing.T, objs map[string]map[string]any, name, want string) {
	t.Helper()
	data, ok := objs[name]
	if !ok {
		t.Fatalf("no ConfigMap %s in %v", name, objs)
	}
	if got := data["ns"]; got != want {
		t.Errorf("%s: self.namespace = %v, want %s", name, got, want)
	}
}

func TestSelfNamespace_Model(t *testing.T) {
	tr, _ := registered(t, nsModel)
	for _, tc := range namespaceCases {
		t.Run(tc.name, func(t *testing.T) {
			objs := builtConfigMaps(t, tr, orders(), tc.document, tc.override, tc.want)
			wantNamespace(t, objs, "orders-cfg-"+tc.want, tc.want)
		})
	}
}

func TestSelfNamespace_Trait(t *testing.T) {
	tr, _ := registeredTrait(t, traitHeader+nsTrait)
	for _, tc := range namespaceCases {
		t.Run(tc.name, func(t *testing.T) {
			objs := builtConfigMaps(t, tr, stamped("orders", nil), tc.document, tc.override, tc.want)
			wantNamespace(t, objs, "orders-extra", tc.want)
		})
	}
}

// A model that emits a model reads the same value, and so does a trait on a component a model
// emits.
func TestSelfNamespace_AtEveryDepth(t *testing.T) {
	outer := outputsDoc("shop.acme.example", "  outputs: {}\n", `
    - id: app
      type: `+webappType+`
      properties: {}
    - id: outer
      name: outer
      type: configmap@v1
      properties:
        data:
          ns: "${ self.namespace }"
          inner: "${ components.app.cfg.name }"
      traits:
        - type: `+stampType+`
`)
	tr, _ := registeredTrait(t, traitHeader+nsTrait)
	registerModel(t, tr, nsModel)
	registerModel(t, tr, outer)
	objs := builtConfigMaps(t, tr, []oam.Component{{Name: "orders", Type: consumerType}}, "demo", "prod", "prod")
	for name, data := range objs {
		if data["ns"] != "prod" {
			t.Errorf("%s: self.namespace = %v, want prod", name, data["ns"])
		}
	}
	if len(objs) != 3 {
		t.Fatalf("the build made %d ConfigMaps (%v), want 3", len(objs), objs)
	}
}

// A query about a component takes the component's namespace. Without one a model that renders
// fails on the read, and the error names both places a caller gives it.
func TestSelfNamespace_Queries(t *testing.T) {
	tr := endpointsTransformer(t, outputsDoc("webapp.acme.example",
		"  outputs:\n    cfg: \"${ components.cfg.name }\"\n", nsParts+`
    - id: web
      type: `+webType+`
      properties:`+webPartProps))
	bare := oam.Component{Name: "orders", Type: webappType}
	placed := bare.WithNamespace("prod")

	outs, err := tr.ComponentOutputsNamed("shop", &placed, nil)
	if err != nil {
		t.Fatalf("outputs with a namespace: %v", err)
	}
	if len(outs) != 1 || outs[0].Name != "orders-cfg-prod" {
		t.Errorf("outputs = %v, want one named orders-cfg-prod", outs)
	}
	if _, err := tr.ComponentEndpointsNamed("shop", &placed, nil); err != nil {
		t.Fatalf("endpoints with a namespace: %v", err)
	}

	_, outputsErr := tr.ComponentOutputsNamed("shop", &bare, nil)
	_, endpointsErr := tr.ComponentEndpointsNamed("shop", &bare, nil)
	for query, err := range map[string]error{"outputs": outputsErr, "endpoints": endpointsErr} {
		if err == nil {
			t.Errorf("the %s query without a namespace read self.namespace", query)
			continue
		}
		for _, want := range []string{"self.namespace", "Self.Namespace", "Component.WithNamespace"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s: error %q does not name %q", query, err, want)
			}
		}
	}
}

// A component that carries a namespace is built into the build's.
func TestSelfNamespace_ATransformIgnoresTheComponents(t *testing.T) {
	tr, _ := registered(t, nsModel)
	comps := []oam.Component{orders()[0].WithNamespace("elsewhere")}
	objs := builtConfigMaps(t, tr, comps, "demo", "", "demo")
	wantNamespace(t, objs, "orders-cfg-demo", "demo")
}

// A caller of Expand sets Self.Namespace; an entry that is a model is asked under it too.
func TestSelfNamespace_Expand(t *testing.T) {
	tr, _ := registered(t, nsModel)
	c := compileParts(t, `
    - id: app
      type: `+webappType+`
      properties: {}
    - id: outer
      name: outer
      type: configmap@v1
      properties:
        data:
          ns: "${ self.namespace }"
          inner: "${ components.app.cfg.name }"
`)
	if err := tr.DeclareComponentTypes(nil); err != nil {
		t.Fatalf("DeclareComponentTypes: %v", err)
	}
	sc := expandScope
	sc.Self.Namespace = "prod"
	comps, err := c.Expand(tr, sc, nil, nil)
	if err != nil {
		t.Fatalf("Expand: %v", err)
	}
	if got := prop(t, comps[1].Properties, "data", "inner"); got != "app-cfg-prod" {
		t.Errorf("the inner model's name = %v, want app-cfg-prod", got)
	}
	if got := prop(t, comps[1].Properties, "data", "ns"); got != "prod" {
		t.Errorf("self.namespace = %v, want prod", got)
	}
}

// A scope built by hand without a namespace fails on the read: never an empty string, never
// "default".
func TestSelfNamespace_ScopeWithoutOne(t *testing.T) {
	c := compileParts(t, nsParts)
	comps, err := c.Expand(expandTransformer(t), expandScope, nil, nil)
	if err == nil {
		t.Fatalf("Expand read self.namespace from a scope without one: %v", comps)
	}
	for _, want := range []string{"self.namespace", "Self.Namespace", "Component.WithNamespace"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not name %q", err, want)
		}
	}
	// A part that does not read it is not asked for one.
	if _, err := compileParts(t, dbThenWorker).Expand(expandTransformer(t), expandScope, nil, nil); err != nil {
		t.Fatalf("Expand of a model that reads no namespace: %v", err)
	}
}

// A package reads its build's namespace, and an entry that is a model is asked under it.
func TestSelfNamespace_Package(t *testing.T) {
	tr, _ := registered(t, nsModel)
	p, err := compilePackage(t, model.PackageDocument{
		Components: []model.Component{
			{ID: "app", Type: webappType},
			configMapEntry("outer", "outer", "${ self.namespace }/${ components.app.cfg.name }"),
		},
	})
	if err != nil {
		t.Fatalf("CompilePackage: %v", err)
	}
	comps, _, err := p.Expand(context.Background(), tr, model.PackageBuild{Name: "shop", Namespace: "apps"}, nil)
	if err != nil {
		t.Fatalf("Expand: %v", err)
	}
	if got := prop(t, comps[1].Properties, "data", "k"); got != "apps/shop-app-cfg-apps" {
		t.Errorf("k = %v, want apps/shop-app-cfg-apps", got)
	}

	// A build without a namespace reads the empty string in the package itself.
	p, err = compilePackage(t, model.PackageDocument{
		Components: []model.Component{configMapEntry("cfg", "", "<${ self.namespace }>")},
	})
	if err != nil {
		t.Fatalf("CompilePackage: %v", err)
	}
	comps, _, err = p.Expand(context.Background(), expandTransformer(t), model.PackageBuild{Name: "shop"}, nil)
	if err != nil {
		t.Fatalf("Expand without a namespace: %v", err)
	}
	if got := prop(t, comps[0].Properties, "data", "k"); got != "<>" {
		t.Errorf("k = %v, want <>", got)
	}
}
