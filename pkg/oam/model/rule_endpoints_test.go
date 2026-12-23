package model_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/model"
	"github.com/go-kure/launcher/pkg/oam/netpol"
)

// These tests pin the endpoints of a model (go-kure/launcher#1829): a model forwards the
// endpoints of its parts, each part asked as a consumer would ask the part's own component, so a
// connection can name the model component as its target.

// epRule is a lowering rule that declares the endpoints it is given, for a part type with a
// known endpoint name.
type epRule struct {
	typ string
	eps []netpol.Endpoint
	// onAsk, when set, runs each time the endpoints are asked.
	onAsk func()
}

func (r epRule) ComponentType() string { return r.typ }

func (epRule) LowerComponent(c *oam.Component, _ oam.LoweringContext) (oam.LoweringResult, error) {
	return oam.LoweringResult{Components: []oam.Component{{Name: c.Name + "-cfg", Type: "configmap@v1", Properties: map[string]any{}}}}, nil
}

func (r epRule) Endpoints(*oam.Component) ([]netpol.Endpoint, error) {
	if r.onAsk != nil {
		r.onAsk()
	}
	return r.eps, nil
}

// slowAsk is what the part type "epslow" runs when its endpoints are asked.
var slowAsk func()

// namedEndpoint is an endpoint named name, with a selector of its own.
func namedEndpoint(name, app string) netpol.Endpoint {
	return netpol.Endpoint{
		Name:        name,
		PodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": app}},
		Ports:       []intstr.IntOrString{intstr.FromInt32(8080)},
	}
}

const webPartProps = `
        image: nginx:1.27
        port: 8080
`

// endpointsDoc is a model of the given parts that publishes nothing.
func endpointsDoc(parts string) string {
	return outputsDoc("webapp.acme.example", "  outputs: {}\n", parts)
}

// endpointsTransformer registers the models of docs, in order, with the epRule types
// "epa@v1" and "epb@v1" declared (both with an endpoint named "http").
func endpointsTransformer(t *testing.T, docs ...string) *oam.Transformer {
	t.Helper()
	tr := expandTransformer(t)
	tr.RegisterComponentLowering(epRule{typ: "epa", eps: []netpol.Endpoint{namedEndpoint("http", "a")}})
	tr.RegisterComponentLowering(epRule{typ: "epb", eps: []netpol.Endpoint{namedEndpoint("http", "b")}})
	tr.RegisterComponentLowering(epRule{typ: "epnone"})
	tr.RegisterComponentLowering(epRule{typ: "epslow", eps: []netpol.Endpoint{namedEndpoint("http", "slow")}, onAsk: func() {
		if slowAsk != nil {
			slowAsk()
		}
	}})
	if err := tr.DeclareComponentTypes(map[string]oam.TypeID{
		"epa": {Name: "epa", Version: "v1"}, "epb": {Name: "epb", Version: "v1"}, "epnone": {Name: "epnone", Version: "v1"},
		"epslow": {Name: "epslow", Version: "v1"},
	}); err != nil {
		t.Fatalf("DeclareComponentTypes: %v", err)
	}
	reg := model.NewRegistry(tr)
	for _, doc := range docs {
		m, err := model.Load([]byte(doc))
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if err := reg.Register(m); err != nil {
			t.Fatalf("Register: %v", err)
		}
	}
	return tr
}

func mustEndpoints(t *testing.T, tr *oam.Transformer, c oam.Component) []netpol.Endpoint {
	t.Helper()
	eps, err := tr.ComponentEndpoints(&c)
	if err != nil {
		t.Fatalf("ComponentEndpoints(%s %s): %v", c.Name, c.Type, err)
	}
	return eps
}

// componentKey is the component label under the default domain.
const componentKey = "gokure.dev/component"

// underComponent is eps as the pods of a part of component carry them: the parts of one model
// component share its component label.
func underComponent(eps []netpol.Endpoint, component string) []netpol.Endpoint {
	out := make([]netpol.Endpoint, len(eps))
	for i, ep := range eps {
		out[i] = ep
		if _, ok := ep.PodSelector.MatchLabels[componentKey]; ok {
			out[i].PodSelector = ep.PodSelector.DeepCopy()
			out[i].PodSelector.MatchLabels[componentKey] = component
		}
	}
	return out
}

// TestEndpoints_OnePartIsTheTypedComponent: a model of one webservice part has the endpoints of
// the webservice component the part would be on its own, but for the component label, which is
// the model component's.
func TestEndpoints_OnePartIsTheTypedComponent(t *testing.T) {
	tr := endpointsTransformer(t, endpointsDoc(`
    - id: app
      type: webservice@v1
      properties:`+webPartProps))
	got := mustEndpoints(t, tr, oam.Component{Name: "shop", Type: webappType})
	want := mustEndpoints(t, tr, oam.Component{Name: "shop-app", Type: "webservice@v1", Properties: map[string]any{"image": "nginx:1.27", "port": 8080}})
	if len(want) != 1 {
		t.Fatalf("the typed webservice has %d endpoints, want 1", len(want))
	}
	if want = underComponent(want, "shop"); !reflect.DeepEqual(got, want) {
		t.Errorf("the model's endpoints = %+v, want the typed component's %+v", got, want)
	}
}

// TestEndpoints_PartsAreForwardedInPartOrder: every part's endpoints are forwarded, in the order
// of the parts, and a part with no endpoints adds none.
func TestEndpoints_PartsAreForwardedInPartOrder(t *testing.T) {
	tr := endpointsTransformer(t, endpointsDoc(`
    - id: creds
      type: `+secretType+`
      properties: {}
    - id: db
      type: `+pgType+`
      properties: {}
    - id: app
      type: webservice@v1
      properties:`+webPartProps))
	got := mustEndpoints(t, tr, oam.Component{Name: "shop", Type: webappType})
	want := append(
		mustEndpoints(t, tr, oam.Component{Name: "shop-db", Type: pgType, Properties: map[string]any{}}),
		mustEndpoints(t, tr, oam.Component{Name: "shop-app", Type: "webservice@v1", Properties: map[string]any{"image": "nginx:1.27", "port": 8080}})...)
	if len(want) < 2 {
		t.Fatalf("the typed parts have %d endpoints, want at least 2", len(want))
	}
	if want = underComponent(want, "shop"); !reflect.DeepEqual(got, want) {
		t.Errorf("the model's endpoints = %+v, want %+v", got, want)
	}
}

// TestEndpoints_NoPartDeclaresOne: a model whose parts declare none has none, as before.
func TestEndpoints_NoPartDeclaresOne(t *testing.T) {
	tr := endpointsTransformer(t, endpointsDoc(`
    - id: creds
      type: `+secretType+`
      properties: {}
    - id: none
      type: epnone@v1
      properties: {}
`))
	if got := mustEndpoints(t, tr, oam.Component{Name: "shop", Type: webappType}); len(got) != 0 {
		t.Errorf("endpoints = %+v, want none", got)
	}
}

// TestEndpoints_ANameTwoPartsDeclareFailsTheBuild: the error names the model component, both
// parts and the endpoint name.
func TestEndpoints_ANameTwoPartsDeclareFailsTheBuild(t *testing.T) {
	tr := endpointsTransformer(t, endpointsDoc(`
    - id: first
      type: epa@v1
      properties: {}
    - id: second
      type: epb@v1
      properties: {}
`))
	_, err := tr.ComponentEndpoints(&oam.Component{Name: "shop", Type: webappType})
	if err == nil {
		t.Fatal("two parts declaring an endpoint named http were accepted")
	}
	want := `: component "shop": the spec.components entries "first" (component "shop-first") and "second" (component "shop-second") both declare an endpoint named "http"`
	if !strings.Contains(err.Error(), want) {
		t.Errorf("error %q does not hold %q", err, want)
	}
}

// TestEndpoints_ForEachInstancesOfANamedEndpointClash: the instances of one forEach part of a type
// that declares a named endpoint give the model two endpoints of one name, which a consumer cannot
// tell apart, so the query fails and names the model component, the part and the instances.
func TestEndpoints_ForEachInstancesOfANamedEndpointClash(t *testing.T) {
	tr := endpointsTransformer(t, endpointsDoc(`
    - id: many
      name: "w${ item }"
      type: epa@v1
      forEach:
        as: item
        in: "${ ['a', 'b'] }"
      properties: {}
`))
	_, err := tr.ComponentEndpoints(&oam.Component{Name: "shop", Type: webappType})
	if err == nil {
		t.Fatal("two instances declaring an endpoint named http were accepted")
	}
	for _, want := range []string{`"shop"`, `"many"`, `"http"`, `shop-wa`, `shop-wb`} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not name %s", err, want)
		}
	}
}

// TestEndpoints_UnnamedEndpointsMayRepeat: the clash is of names, as for a single component.
func TestEndpoints_UnnamedEndpointsMayRepeat(t *testing.T) {
	tr := endpointsTransformer(t, endpointsDoc(`
    - id: one
      type: webservice@v1
      properties:`+webPartProps+`
    - id: two
      type: webservice@v1
      properties:`+webPartProps))
	if got := mustEndpoints(t, tr, oam.Component{Name: "shop", Type: webappType}); len(got) != 2 {
		t.Errorf("endpoints = %+v, want the two unnamed ones", got)
	}
}

// TestEndpoints_AForEachPartGivesOneEachInstance: every component the render emits is asked.
func TestEndpoints_AForEachPartGivesOneEachInstance(t *testing.T) {
	tr := endpointsTransformer(t, endpointsDoc(`
    - id: many
      name: "w${ item }"
      type: webservice@v1
      forEach:
        as: item
        in: "${ ['a', 'b'] }"
      properties:`+webPartProps))
	got := mustEndpoints(t, tr, oam.Component{Name: "shop", Type: webappType})
	if len(got) != 2 {
		t.Fatalf("endpoints = %+v, want one per instance", got)
	}
	// Both instances run pods of the one component, so they share its selector.
	for _, ep := range got {
		if ep.PodSelector.MatchLabels[componentKey] != "shop" {
			t.Errorf("an instance does not select the pods of component shop: %+v", got)
		}
	}
}

// TestEndpoints_ANestedModelForwardsItsParts: a model that is a part of another forwards its own
// parts' endpoints, under the nested name.
func TestEndpoints_ANestedModelForwardsItsParts(t *testing.T) {
	inner := endpointsDoc(`
    - id: app
      type: webservice@v1
      properties:` + webPartProps)
	outer := outputsDoc("outer.acme.example", "  outputs: {}\n", `
    - id: inner
      type: `+webappType+`
      properties: {}
`)
	tr := endpointsTransformer(t, inner, outer)
	got := mustEndpoints(t, tr, oam.Component{Name: "x", Type: "outer.acme.example@v1"})
	want := mustEndpoints(t, tr, oam.Component{Name: "x-inner-app", Type: "webservice@v1", Properties: map[string]any{"image": "nginx:1.27", "port": 8080}})
	if want = underComponent(want, "x"); !reflect.DeepEqual(got, want) {
		t.Errorf("the nested model's endpoints = %+v, want %+v", got, want)
	}
}

// TestEndpoints_APartThatOutlastsTheBuildDeadlineFailsTheQuery: the limit of the build holds for the
// query of the parts too, so a part whose endpoints take longer than the time left fails the query
// and is not answered after the deadline.
func TestEndpoints_APartThatOutlastsTheBuildDeadlineFailsTheQuery(t *testing.T) {
	tr := endpointsTransformer(t, endpointsDoc(`
    - id: slow
      type: epslow@v1
      properties: {}
`))
	now := time.Now()
	t.Cleanup(model.SetBuildClock(func() time.Time { return now }))
	slowAsk = func() { now = now.Add(time.Hour) }
	t.Cleanup(func() { slowAsk = nil })
	_, err := tr.ComponentEndpoints(&oam.Component{Name: "shop", Type: webappType})
	if err == nil {
		t.Fatal("the endpoints of a part were answered after the deadline of the build")
	}
	if !errors.Is(err, model.ErrLimit) || !strings.Contains(err.Error(), "longer than") {
		t.Errorf("error %q, want ErrLimit naming the time limit", err)
	}
}

// TestEndpoints_TheNamingHookReachesAPart: the endpoints of a model are the ones a consumer that
// sets Naming gets for the part's own component: the selector of a postgresql part carries the
// name the hook gives its Cluster.
func TestEndpoints_TheNamingHookReachesAPart(t *testing.T) {
	tr := endpointsTransformer(t, endpointsDoc(`
    - id: db
      type: `+pgType+`
      properties: {}
`))
	naming := hookedNaming(oam.NameRolePostgresqlCluster)
	got, err := tr.ComponentEndpointsNamed("app", &oam.Component{Name: "shop", Type: webappType}, naming)
	if err != nil {
		t.Fatalf("ComponentEndpointsNamed: %v", err)
	}
	want, err := tr.ComponentEndpointsNamed("app", &oam.Component{Name: "shop-db", Type: pgType, Properties: map[string]any{}}, naming)
	if err != nil {
		t.Fatalf("ComponentEndpointsNamed (typed): %v", err)
	}
	if len(want) == 0 || !reflect.DeepEqual(got, want) {
		t.Errorf("the model's endpoints = %+v, want the typed component's %+v", got, want)
	}
	if v := want[0].PodSelector.MatchLabels["cnpg.io/cluster"]; !strings.HasPrefix(v, "h-") {
		t.Errorf("the typed selector carries %q, want the hook's name: the test does not reach the hook", v)
	}
}
