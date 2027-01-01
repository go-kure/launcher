package shipped_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/jsonschema"
	"github.com/go-kure/launcher/pkg/oam/shipped"
)

// exposure.class of the workload model is the class of its expose trait (go-kure/launcher#2334).

const (
	gatewayKind      = "gateway.networking.k8s.io/v1/Gateway"
	ingressClassKind = "networking.k8s.io/v1/IngressClass"
)

// exposedWorkload is an exposed workload@v1 application. A nil class writes none.
func exposedWorkload(class any) *oam.Application {
	exposure := map[string]any{"enabled": true, "hostnames": []any{"orders.example"}}
	if class != nil {
		exposure["class"] = class
	}
	return &oam.Application{
		APIVersion: oam.SupportedAPIVersion,
		Kind:       "Application",
		Metadata:   oam.Metadata{Name: "shop", Namespace: "default"},
		Spec: oam.ApplicationSpec{Components: []oam.Component{{Name: "orders", Type: "workload@v1", Properties: map[string]any{
			"image": "reg/orders:1", "port": 8080, "exposure": exposure,
		}}}},
	}
}

// routeClasses is one Gateway class and one IngressClass class, each serving one route alias.
func routeClasses(gatewayServes, ingressServes, dflt string) []oam.ClusterClass {
	return []oam.ClusterClass{
		{Name: "office", Type: gatewayKind, Namespace: "gateway-system", TLS: "gateway", Serves: []string{gatewayServes}, Default: dflt == gatewayKind},
		{Name: "nginx", Type: ingressClassKind, Serves: []string{ingressServes}, Default: dflt == ingressClassKind},
	}
}

// routeOf transforms app and says where its one route attaches, as "Kind/name".
func routeOf(t *testing.T, app *oam.Application, classes []oam.ClusterClass) (string, error) {
	t.Helper()
	tr := scopeTransformer(t)
	if _, err := shipped.Load(tr); err != nil {
		t.Fatalf("shipped.Load: %v", err)
	}
	cluster, err := tr.Transform(app, oam.TransformContext{Classes: classes})
	if err != nil {
		return "", err
	}
	generated, err := oam.GenerateApplications(cluster)
	if err != nil {
		t.Fatalf("GenerateApplications: %v", err)
	}
	var routes []string
	for _, g := range generated {
		for _, o := range g.Objects {
			raw, err := json.Marshal(*o)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			var obj struct {
				Kind string `json:"kind"`
				Spec struct {
					IngressClassName string `json:"ingressClassName"`
					ParentRefs       []struct {
						Name string `json:"name"`
					} `json:"parentRefs"`
				} `json:"spec"`
			}
			if err := json.Unmarshal(raw, &obj); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			switch obj.Kind {
			case "Ingress":
				routes = append(routes, "Ingress/"+obj.Spec.IngressClassName)
			case "HTTPRoute":
				for _, p := range obj.Spec.ParentRefs {
					routes = append(routes, "HTTPRoute/"+p.Name)
				}
			}
		}
	}
	return strings.Join(routes, " "), nil
}

// In each case the default route class is the other one, so the route follows the written class.
func TestWorkloadExposureClassPicksTheRoute(t *testing.T) {
	for name, tc := range map[string]struct {
		class   any
		classes []oam.ClusterClass
		want    string
	}{
		"internal on a Gateway":       {"internal", routeClasses("internal", "public", ingressClassKind), "HTTPRoute/office"},
		"public on a Gateway":         {"public", routeClasses("public", "internal", ingressClassKind), "HTTPRoute/office"},
		"internal on an IngressClass": {"internal", routeClasses("public", "internal", gatewayKind), "Ingress/nginx"},
		"public on an IngressClass":   {"public", routeClasses("internal", "public", gatewayKind), "Ingress/nginx"},
		"no class, Gateway default":   {nil, routeClasses("internal", "public", gatewayKind), "HTTPRoute/office"},
		"no class, Ingress default":   {nil, routeClasses("internal", "public", ingressClassKind), "Ingress/nginx"},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := routeOf(t, exposedWorkload(tc.class), tc.classes)
			if err != nil {
				t.Fatalf("Transform: %v", err)
			}
			if got != tc.want {
				t.Errorf("route = %q, want %q", got, tc.want)
			}
		})
	}
}

// A default class does not stand in for a route alias that no class serves.
func TestWorkloadExposureClassNotServed(t *testing.T) {
	classes := []oam.ClusterClass{{Name: "nginx", Type: ingressClassKind, Serves: []string{"public"}, Default: true}}
	_, err := routeOf(t, exposedWorkload("internal"), classes)
	if err == nil {
		t.Fatal("Transform accepted a class the profile does not serve")
	}
	if want := `serves "internal"`; !strings.Contains(err.Error(), want) {
		t.Errorf("error %q does not say %q", err, want)
	}
}

func TestWorkloadExposurePublishedSchema(t *testing.T) {
	tr := scopeTransformer(t)
	if _, err := shipped.Load(tr); err != nil {
		t.Fatal(err)
	}
	inputs := tr.HandlerSchemas().Components["workload.launcher.gokure.dev@v1.0.0"]
	object, err := jsonschema.Object(inputs, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(object)
	if err != nil {
		t.Fatal(err)
	}
	var whole struct {
		Properties map[string]struct {
			Properties map[string]map[string]any `json:"properties"`
			Required   []string                  `json:"required"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(data, &whole); err != nil {
		t.Fatal(err)
	}
	exposure := whole.Properties["exposure"]
	class := exposure.Properties["class"]
	if class == nil {
		t.Fatalf("exposure has no class: %v", exposure.Properties)
	}
	want := map[string]any{
		"type":          "string",
		"enum":          []any{"public", "internal"},
		"x-launcher-of": []any{gatewayKind, ingressClassKind},
	}
	if !reflect.DeepEqual(class, want) {
		t.Errorf("exposure.class = %v, want %v", class, want)
	}
	for _, name := range exposure.Required {
		if name == "class" {
			t.Error("exposure.class must not be required")
		}
	}
}

func TestWorkloadExposureMisspeltKeyIsRefused(t *testing.T) {
	tr := scopeTransformer(t)
	if _, err := shipped.Load(tr); err != nil {
		t.Fatal(err)
	}
	app := exposedWorkload(nil)
	app.Spec.Components[0].Properties["exposure"].(map[string]any)["klass"] = "public"
	_, err := tr.ValidateAuthoredProperties(app)
	if err == nil {
		t.Fatal("ValidateAuthoredProperties accepted exposure.klass")
	}
	if want := "klass"; !strings.Contains(err.Error(), want) {
		t.Errorf("error %q does not name %q", err, want)
	}
}
