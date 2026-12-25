package traits_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/go-kure/kure/pkg/stack"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

// Transformer.RoutedBackends (go-kure/launcher#1133): where each route of each
// routing trait lands. The document matrix is a golden file, regenerated with
// UPDATE_GOLDEN=1 and reviewed by hand; the cases that need a trait of their
// own to shape the bundles are separate tests below.

func routedApp(comps ...oam.Component) *oam.Application {
	return &oam.Application{
		APIVersion: oam.SupportedAPIVersion,
		Kind:       "Application",
		Metadata:   oam.Metadata{Name: "myapp", Namespace: "default"},
		Spec:       oam.ApplicationSpec{Components: comps},
	}
}

func routedTransformer() *oam.Transformer {
	tr := serviceKindTransformer()
	tr.RegisterComponent("helmrelease", &components.HelmReleaseHandler{})
	return tr
}

// routedBackends reads app's routes on a cluster with the given route classes;
// nil is one IngressClass that names no traffic source.
func routedBackends(t *testing.T, tr *oam.Transformer, app *oam.Application, classes []oam.ClusterClass) []oam.RoutedBackend {
	t.Helper()
	if classes == nil {
		classes = ingressClasses()
	}
	got, err := tr.RoutedBackends(app, oam.TransformContext{Namespace: "default", Classes: classes})
	if err != nil {
		t.Fatalf("RoutedBackends: %v", err)
	}
	return got
}

// routerTo is a deployment named "router" whose ingress carries the given paths.
func routerTo(paths ...any) oam.Component {
	return oam.Component{
		Name:       "router",
		Type:       "deployment",
		Properties: rawDeploymentProps("router", "ghcr.io/example/router:1.0"),
		Traits: []oam.Trait{{Type: "ingress", Properties: map[string]any{
			"rules": []any{map[string]any{"host": "api.example.com", "paths": paths}},
		}}},
	}
}

func routePath(backend string, port any) map[string]any {
	p := map[string]any{"path": "/", "backend": backend}
	switch v := port.(type) {
	case string:
		p["portName"] = v
	default:
		p["port"] = v
	}
	return p
}

func TestRoutedBackends_Matrix(t *testing.T) {
	chart := oam.Component{
		Name: "metrics",
		Type: "helmrelease",
		Properties: map[string]any{"chart": map[string]any{"spec": map[string]any{
			"chart":     "kube-prometheus-stack",
			"sourceRef": map[string]any{"kind": "HelmRepository", "name": "prometheus-community"},
		}}},
		Traits: []oam.Trait{{Type: "ingress", Properties: map[string]any{
			"servicePort": 9090,
			"rules":       []any{map[string]any{"host": "m.example.com", "paths": []any{map[string]any{"path": "/"}}}},
		}}},
	}
	web := oam.Component{
		Name:       "web",
		Type:       "webservice",
		Properties: map[string]any{"image": "nginx:1.25", "port": 8080},
	}
	cases := []struct {
		name string
		app  *oam.Application
	}{
		{"selector_numbered_and_named_port", routedApp(apiServerComponent(), apiServiceComponent(),
			routerTo(routePath("api", 80), routePath("api", "http")))},
		{"selector_unmatched_port_and_udp", routedApp(apiServerComponent(), apiServiceComponent(),
			routerTo(routePath("api", 9999), routePath("api", 53)))},
		{"externalname", routedApp(externalNameService(externalNamePorts), routerTo(routePath("db", 5432)))},
		{"config_wrapped", routedApp(apiServerComponent(),
			apiServiceComponent(decoratingTrait()),
			func() oam.Component {
				r := routerTo(routePath("api", 80))
				r.Traits = append([]oam.Trait{decoratingTrait()}, r.Traits...)
				return r
			}())},
		{"webservice_owner", routedApp(web, routerTo(routePath("web", 8080), routePath("web", 9999)))},
		{"deployment_without_a_service_is_unowned", routedApp(apiServerComponent(), routerTo(routePath("api-server", 8080)))},
		{"chart_with_service_port", routedApp(chart)},
		{"unowned_bare_service", routedApp(routerTo(map[string]any{
			"path": "/", "backend": "legacy", "port": 80,
			"backendSelector": map[string]any{"matchLabels": map[string]any{"app": "legacy"}},
		}))},
		// Two groups of one owned Service (one with an authored selector, one
		// without) are one row: the owner's selector wins and each port counts once.
		{"owned_service_in_two_selector_groups", routedApp(apiServerComponent(), apiServiceComponent(), routerTo(
			map[string]any{
				"path": "/a", "backend": "api", "port": 80,
				"backendSelector": map[string]any{"matchLabels": map[string]any{"app": "other"}},
			},
			routePath("api", 80), routePath("api", "http")))},
		{"self_route", routedApp(apiServerComponent(), apiServiceComponent(ingressTrait(map[string]any{"path": "/"})))},
		{"httproute", routedApp(apiServerComponent(), apiServiceComponent(), oam.Component{
			Name:       "gate",
			Type:       "webservice",
			Properties: map[string]any{"image": "nginx:1.25", "port": 8081},
			Traits: []oam.Trait{{Type: "httproute", Properties: map[string]any{
				"parentRefs": []any{map[string]any{"name": "gw"}},
				"rules": []any{map[string]any{
					"backendRefs": []any{map[string]any{"name": "api", "port": 80}},
				}},
			}}},
		})},
	}
	got := map[string][]oam.RoutedBackend{}
	for _, tc := range cases {
		got[tc.name] = routedBackends(t, routedTransformer(), tc.app, nil)
	}
	assertRoutedGolden(t, filepath.Join("testdata", "routed_backends", "matrix.golden.json"), got)
}

func assertRoutedGolden(t *testing.T, path string, got any) {
	t.Helper()
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	if err := enc.Encode(got); err != nil {
		t.Fatalf("encoding the result: %v", err)
	}
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s (UPDATE_GOLDEN=1 writes it): %v", path, err)
	}
	if !bytes.Equal(want, buf.Bytes()) {
		t.Errorf("%s differs; run with UPDATE_GOLDEN=1 and review the diff\ngot:\n%s", path, buf.String())
	}
}

// A route is reported whether or not any traffic source is configured; a source
// changes nothing about where the route lands.
func TestRoutedBackends_TrafficSourcesChangeNothing(t *testing.T) {
	app := routedApp(apiServerComponent(), apiServiceComponent(),
		routerTo(routePath("api", 80), routePath("api", 9999)))
	bare := routedBackends(t, routedTransformer(), app, nil)
	if len(bare) == 0 {
		t.Fatal("no route reported without traffic sources")
	}
	with := routedBackends(t, routedTransformer(), app, ingressClasses("ingress-nginx"))
	if !reflect.DeepEqual(bare, with) {
		t.Errorf("with traffic sources: %+v\nwithout: %+v", with, bare)
	}
}

func TestRoutedBackends_Deterministic(t *testing.T) {
	app := routedApp(apiServerComponent(), apiServiceComponent(),
		routerTo(routePath("api", 80), routePath("api", "http"), routePath("api", 9999)))
	first := routedBackends(t, routedTransformer(), app, nil)
	second := routedBackends(t, routedTransformer(), app, nil)
	if !reflect.DeepEqual(first, second) {
		t.Errorf("two calls differ:\n%+v\n%+v", first, second)
	}
}

// The method only observes: it neither changes the document nor what a later
// TransformWithPolicy builds from it.
func TestRoutedBackends_LeavesTheBuildUnchanged(t *testing.T) {
	app := routedApp(apiServerComponent(), apiServiceComponent(), routerTo(routePath("api", 80)))
	classes := ingressClasses("ingress-nginx")
	snapshot := func(v any) string {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("marshalling a snapshot: %v", err)
		}
		return string(b)
	}
	// build renders every object the build generates, policies included.
	build := func(tr *oam.Transformer) string {
		cluster, _, err := tr.TransformWithPolicy(app, oam.TransformContext{Namespace: "default", Classes: classes})
		if err != nil {
			t.Fatalf("TransformWithPolicy: %v", err)
		}
		generated, err := oam.GenerateApplications(cluster)
		if err != nil {
			t.Fatalf("GenerateApplications: %v", err)
		}
		type rendered struct {
			Name    string
			Objects []client.Object
		}
		var out []rendered
		for _, g := range generated {
			r := rendered{Name: g.Name}
			for _, o := range g.Objects {
				r.Objects = append(r.Objects, *o)
			}
			out = append(out, r)
		}
		return snapshot(out)
	}
	tr := routedTransformer()
	appBefore, buildBefore := snapshot(app), build(tr)
	if rows := routedBackends(t, tr, app, classes); len(rows) == 0 {
		t.Fatal("no route reported, so the case observes nothing")
	}
	if appAfter := snapshot(app); appAfter != appBefore {
		t.Errorf("RoutedBackends changed the document:\nbefore %s\nafter  %s", appBefore, appAfter)
	}
	if buildAfter := build(tr); buildAfter != buildBefore {
		t.Errorf("the build after RoutedBackends differs from the build before it:\nbefore %s\nafter  %s", buildBefore, buildAfter)
	}
}

// An error the transform raises before the observation point is returned as is.
func TestRoutedBackends_ReturnsTheTransformError(t *testing.T) {
	app := routedApp(apiServerComponent(), apiServiceComponent(ingressTrait(map[string]any{"path": "/", "port": 53})))
	_, err := routedTransformer().RoutedBackends(app, oam.TransformContext{Namespace: "default", Classes: ingressClasses()})
	if err == nil {
		t.Fatal("expected the implicit-backend port refusal")
	}
}

// subAppBundleTrait puts what the ingress handler builds somewhere other than
// the bundle it was handed, or removes it, as its `op` says.
type subAppBundleTrait struct{}

func (subAppBundleTrait) CanHandle(t string) bool { return t == "subapp-shape" }

func (subAppBundleTrait) Apply(trait *oam.Trait, app *stack.Application, b *stack.Bundle) error {
	switch trait.Properties["op"] {
	case "remove-routing":
		kept := b.Applications[:0]
		for _, a := range b.Applications {
			if _, routes := a.Config.(interface{ TargetComponentName() string }); !routes {
				kept = append(kept, a)
			}
		}
		b.Applications = kept
	case "move-routing-to-child":
		child := &stack.Bundle{Name: "routing"}
		kept := b.Applications[:0]
		for _, a := range b.Applications {
			if _, routes := a.Config.(interface{ TargetComponentName() string }); routes {
				child.Applications = append(child.Applications, a)
			} else {
				kept = append(kept, a)
			}
		}
		b.Applications = kept
		b.Children = append(b.Children, child)
	case "add-empty-child":
		b.Children = append(b.Children, &stack.Bundle{Name: "extra"})
	}
	return nil
}

func shapedRouter(op string) oam.Component {
	r := routerTo(routePath("api", 80))
	r.Traits = append(r.Traits, oam.Trait{Type: "subapp-shape", Properties: map[string]any{"op": op}})
	return r
}

func shapedTransformer() *oam.Transformer {
	tr := routedTransformer()
	tr.RegisterTrait("subapp-shape", subAppBundleTrait{})
	return tr
}

func TestRoutedBackends_BundleShapes(t *testing.T) {
	plain := routedBackends(t, routedTransformer(), routedApp(apiServerComponent(), apiServiceComponent(),
		routerTo(routePath("api", 80))), nil)
	if len(plain) != 1 {
		t.Fatalf("baseline rows = %+v, want one", plain)
	}

	t.Run("a removed sub-application is not reported", func(t *testing.T) {
		got := routedBackends(t, shapedTransformer(), routedApp(apiServerComponent(), apiServiceComponent(),
			shapedRouter("remove-routing")), nil)
		if len(got) != 0 {
			t.Errorf("rows = %+v, want none", got)
		}
	})

	t.Run("a parent bundle with a child still reports its routes", func(t *testing.T) {
		got := routedBackends(t, shapedTransformer(), routedApp(apiServerComponent(), apiServiceComponent(),
			shapedRouter("add-empty-child")), nil)
		if !reflect.DeepEqual(got, plain) {
			t.Errorf("rows = %+v, want %+v", got, plain)
		}
	})

	t.Run("a sub-application in a child bundle is reported once", func(t *testing.T) {
		got := routedBackends(t, shapedTransformer(), routedApp(apiServerComponent(), apiServiceComponent(),
			shapedRouter("move-routing-to-child")), nil)
		if !reflect.DeepEqual(got, plain) {
			t.Errorf("rows = %+v, want %+v", got, plain)
		}
	})
}

// chartWithServiceRule lowers one component to a same-name sibling group: a chart
// release carrying an ingress with a trait-level servicePort, and a `service`
// member that fronts the chart's pods.
type chartWithServiceRule struct{}

func (chartWithServiceRule) ComponentType() string { return "chart-with-service" }

func (chartWithServiceRule) LowerComponent(comp *oam.Component, _ oam.LoweringContext) (oam.LoweringResult, error) {
	return oam.LoweringResult{Components: []oam.Component{
		{
			Name: comp.Name,
			Type: "helmrelease",
			Properties: map[string]any{"chart": map[string]any{"spec": map[string]any{
				"chart":     "kube-prometheus-stack",
				"sourceRef": map[string]any{"kind": "HelmRepository", "name": "prometheus-community"},
			}}},
			Traits: []oam.Trait{{Type: "ingress", Properties: map[string]any{
				"servicePort": 9090,
				"rules":       []any{map[string]any{"host": "m.example.com", "paths": []any{map[string]any{"path": "/"}}}},
			}}},
		},
		{
			Name: comp.Name,
			Type: "service",
			Properties: map[string]any{
				"selector": map[string]any{"app": "chart"},
				"ports":    []any{map[string]any{"name": "http", "port": 9090, "targetPort": 9091}},
			},
		},
	}}, nil
}

// In a sibling group the trait ran on the chart member, and the route is owned
// by the group, whose `service` member answers for the Service ports.
func TestRoutedBackends_SiblingGroup(t *testing.T) {
	tr := routedTransformer()
	tr.RegisterComponentLowering(chartWithServiceRule{})
	got := routedBackends(t, tr, routedApp(oam.Component{
		Name: "metrics", Type: "chart-with-service", Properties: map[string]any{},
	}), nil)
	if len(got) != 1 {
		t.Fatalf("rows = %+v, want one", got)
	}
	row := got[0]
	if row.Component != "metrics" || row.Service != "metrics" || row.Owner != "metrics" {
		t.Errorf("component %q service %q owner %q, want metrics for each", row.Component, row.Service, row.Owner)
	}
	if row.Pods.Kind != oam.RoutedPodsSelector || len(row.Ports) != 1 || row.Ports[0].Status != oam.RoutedPortMatched {
		t.Errorf("pods %+v ports %+v, want the service member's selector and a matched port", row.Pods, row.Ports)
	}
}

// chartWithNamedService is chartWithServiceRule with the group's Service named
// apart from the group by the consumer's Naming hook, and a chart ingress whose
// one path names that Service. The routing member's own Service is then not the
// group's, so the route is a route to another Service of the same component.
//
// With selfRoute, the ingress also routes one implicit port (a trait-level
// servicePort and a path with no backend) to the chart member's own Service,
// which is not the group's.
type chartWithNamedService struct{ selfRoute bool }

func (chartWithNamedService) ComponentType() string { return "chart-with-named-service" }

func (c chartWithNamedService) LowerComponent(comp *oam.Component, lctx oam.LoweringContext) (oam.LoweringResult, error) {
	svc := oam.Component{
		Name: comp.Name,
		Type: "service",
		Properties: map[string]any{
			"selector": map[string]any{"app": "chart"},
			"ports":    []any{map[string]any{"name": "http", "port": 9090, "targetPort": 9091}},
		},
	}
	if err := lctx.ResolveMemberName(&svc, oam.NameSpec{Role: oam.NameRoleObject, Kind: schema.GroupKind{Kind: "Service"}}); err != nil {
		return oam.LoweringResult{}, err
	}
	paths := []any{map[string]any{"path": "/", "backend": "metrics-http", "port": 9090}}
	ingress := map[string]any{"rules": []any{map[string]any{"host": "m.example.com", "paths": paths}}}
	if c.selfRoute {
		ingress["servicePort"] = 9090
		ingress["rules"] = []any{map[string]any{"host": "m.example.com", "paths": append(paths, map[string]any{"path": "/self"})}}
	}
	return oam.LoweringResult{Components: []oam.Component{
		{
			Name: comp.Name,
			Type: "helmrelease",
			Properties: map[string]any{"chart": map[string]any{"spec": map[string]any{
				"chart":     "kube-prometheus-stack",
				"sourceRef": map[string]any{"kind": "HelmRepository", "name": "prometheus-community"},
			}}},
			Traits: []oam.Trait{{Type: "ingress", Properties: ingress}},
		},
		svc,
	}}, nil
}

// metricsNaming names the group's Service apart from the group.
func metricsNaming(req oam.NameRequest) (string, bool) {
	if req.Role == oam.NameRoleObject && req.Component == "metrics" {
		return "metrics-http", true
	}
	return "", false
}

// A route to the chart member's own Service, when the group's Service is named
// apart, is not a route to a Service the group's targeter describes: its ports
// stay unchecked, never matched against the other Service's selector.
func TestRoutedBackends_SelfRouteNotTheGroupsService(t *testing.T) {
	tr := routedTransformer()
	tr.RegisterComponentLowering(chartWithNamedService{selfRoute: true})
	got, err := tr.RoutedBackends(routedApp(oam.Component{
		Name: "metrics", Type: "chart-with-named-service", Properties: map[string]any{},
	}), oam.TransformContext{Namespace: "default", Classes: ingressClasses(), Naming: metricsNaming})
	if err != nil {
		t.Fatalf("RoutedBackends: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("rows = %+v, want two: the chart member's own Service and the group's", got)
	}
	byService := map[string]oam.RoutedBackend{}
	for _, row := range got {
		byService[row.Service] = row
	}
	group, ok := byService["metrics-http"]
	if !ok || group.Owner != "metrics" || group.Pods.Kind != oam.RoutedPodsSelector || len(group.Ports) != 1 || group.Ports[0].Status != oam.RoutedPortMatched {
		t.Errorf("group row %+v, want owner metrics, the service member's selector and a matched port", group)
	}
	self, ok := byService["metrics"]
	if !ok {
		t.Fatalf("rows = %+v, want one for the chart member's own Service %q", got, "metrics")
	}
	if self.Owner != "metrics" || self.Pods.Kind != oam.RoutedPodsOwner || self.Pods.Selector != nil {
		t.Errorf("self row owner %q pods %+v, want owner metrics, owner pods and no selector", self.Owner, self.Pods)
	}
	if len(self.Ports) != 1 || self.Ports[0].Status != oam.RoutedPortUnchecked || len(self.Ports[0].TargetPorts) != 0 {
		t.Errorf("self row ports %+v, want one unchecked port with no target ports", self.Ports)
	}
}

// A route to the routing component's own Service name, when another component
// owns a Service of that name (a `service` with an objectName), lands on that
// component's pods: the row names it as owner and matches the port against it.
// Every routing trait that reaches the self row (ingress and httproute, the two
// that report BackendPorts) does the same.
func TestRoutedBackends_SelfNamedRouteToAnotherComponentsService(t *testing.T) {
	traitsByName := map[string]oam.Trait{
		"ingress": {Type: "ingress", Properties: map[string]any{
			"servicePort": 80,
			"rules":       []any{map[string]any{"host": "api.example.com", "paths": []any{map[string]any{"path": "/"}}}},
		}},
		"httproute": {Type: "httproute", Properties: map[string]any{
			"servicePort": 80,
			"parentRefs":  []any{map[string]any{"name": "gw"}},
			"rules":       []any{map[string]any{}},
		}},
	}
	for name, trait := range traitsByName {
		t.Run(name, func(t *testing.T) {
			api := oam.Component{
				Name:       "api",
				Type:       "deployment",
				Properties: rawDeploymentProps("api", "ghcr.io/example/api:1.0"),
				Traits:     []oam.Trait{trait},
			}
			front := oam.Component{
				Name: "front",
				Type: "service",
				Properties: map[string]any{
					"objectName": "api",
					"selector":   map[string]any{"app": "api-server"},
					"ports":      []any{map[string]any{"name": "http", "port": 80, "targetPort": 8080}},
				},
			}
			got := routedBackends(t, routedTransformer(), routedApp(api, front), nil)
			if len(got) != 1 {
				t.Fatalf("rows = %+v, want one", got)
			}
			row := got[0]
			if row.Component != "api" || row.Service != "api" || row.Owner != "front" {
				t.Errorf("component %q service %q owner %q, want api, api, front", row.Component, row.Service, row.Owner)
			}
			if row.Pods.Kind != oam.RoutedPodsSelector || row.Pods.Selector == nil || row.Pods.Selector.MatchLabels["app"] != "api-server" {
				t.Errorf("pods %+v, want the front Service's selector", row.Pods)
			}
			if len(row.Ports) != 1 || row.Ports[0].Status != oam.RoutedPortMatched || len(row.Ports[0].TargetPorts) != 1 || row.Ports[0].TargetPorts[0].IntVal != 8080 {
				t.Errorf("ports %+v, want port 80 matched to target port 8080", row.Ports)
			}
		})
	}
}

// A route that names another Service of its own component, here the group's
// Service under a name the consumer chose, is reported like any other route.
func TestRoutedBackends_SiblingServiceNamedApart(t *testing.T) {
	tr := routedTransformer()
	tr.RegisterComponentLowering(chartWithNamedService{})
	got, err := tr.RoutedBackends(routedApp(oam.Component{
		Name: "metrics", Type: "chart-with-named-service", Properties: map[string]any{},
	}), oam.TransformContext{Namespace: "default", Classes: ingressClasses(), Naming: func(req oam.NameRequest) (string, bool) {
		if req.Role == oam.NameRoleObject && req.Component == "metrics" {
			return "metrics-http", true
		}
		return "", false
	}})
	if err != nil {
		t.Fatalf("RoutedBackends: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("rows = %+v, want one", got)
	}
	row := got[0]
	if row.Component != "metrics" || row.Service != "metrics-http" || row.Owner != "metrics" {
		t.Errorf("component %q service %q owner %q, want metrics, metrics-http, metrics", row.Component, row.Service, row.Owner)
	}
	if row.Pods.Kind != oam.RoutedPodsSelector || len(row.Ports) != 1 || row.Ports[0].Status != oam.RoutedPortMatched {
		t.Errorf("pods %+v ports %+v, want the service member's selector and a matched port", row.Pods, row.Ports)
	}
}

// subAppStampTrait wraps every sub-application of its component, so the routing
// sub-application ends the build behind a decorator.
type subAppStampTrait struct{}

func (subAppStampTrait) CanHandle(t string) bool { return t == "subapp-stamp" }

func (subAppStampTrait) DecoratesSubApplications() bool { return true }

func (subAppStampTrait) Apply(_ *oam.Trait, app *stack.Application, _ *stack.Bundle) error {
	app.Config = opaqueConfig{inner: app.Config}
	return nil
}

// opaqueConfig wraps a config so that none of its optional interfaces is visible,
// and marks every object it generates, which is how a test sees the wrapping
// through the ownership wrapper the build puts around it.
type opaqueConfig struct{ inner stack.ApplicationConfig }

func (c opaqueConfig) Generate(app *stack.Application) ([]*client.Object, error) {
	objs, err := c.inner.Generate(app)
	for _, p := range objs {
		ann := (*p).GetAnnotations()
		if ann == nil {
			ann = map[string]string{}
		}
		ann["test/opaque"] = "true"
		(*p).SetAnnotations(ann)
	}
	return objs, err
}

// A sub-application decorator wraps the routing sub-application late in the
// build; the method reads it at the observation point, before the wrapping.
func TestRoutedBackends_SubApplicationDecorated(t *testing.T) {
	tr := routedTransformer()
	tr.RegisterTrait("subapp-stamp", subAppStampTrait{})
	router := routerTo(routePath("api", 80))
	router.Traits = append(router.Traits, oam.Trait{Type: "subapp-stamp"})
	app := routedApp(apiServerComponent(), apiServiceComponent(), router)

	got := routedBackends(t, tr, app, nil)
	plain := routedBackends(t, routedTransformer(), routedApp(apiServerComponent(), apiServiceComponent(),
		routerTo(routePath("api", 80))), nil)
	if len(got) != 1 {
		t.Fatalf("rows = %+v, want one", got)
	}
	if !reflect.DeepEqual(got, plain) {
		t.Errorf("rows = %+v, want %+v", got, plain)
	}
	// The full build does run the wrapping, so the case does pin what it claims.
	cluster, _, err := tr.TransformWithPolicy(app, oam.TransformContext{Namespace: "default", Classes: ingressClasses()})
	if err != nil {
		t.Fatalf("TransformWithPolicy: %v", err)
	}
	generated, err := oam.GenerateApplications(cluster)
	if err != nil {
		t.Fatalf("GenerateApplications: %v", err)
	}
	wrapped := false
	for _, a := range generated {
		if a.Name != got[0].Application {
			continue
		}
		for _, o := range a.Objects {
			if (*o).GetAnnotations()["test/opaque"] == "true" {
				wrapped = true
			}
		}
	}
	if !wrapped {
		t.Errorf("the built cluster does not hold %q behind the decorator; the case pins nothing", got[0].Application)
	}
}
