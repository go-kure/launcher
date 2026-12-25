package traits_test

import (
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/traits"
)

func httprouteFromBundle(t *testing.T, bundle *stack.Bundle) *gatewayv1.HTTPRoute {
	t.Helper()
	if len(bundle.Applications) == 0 {
		t.Fatal("no sub-application in bundle")
	}
	objs, err := bundle.Applications[0].Generate()
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	for _, o := range objs {
		if r, ok := (*o).(*gatewayv1.HTTPRoute); ok {
			return r
		}
	}
	t.Fatal("no HTTPRoute object generated")
	return nil
}

func httprouteTrait(extra map[string]any) *oam.Trait {
	props := map[string]any{
		"rules": []any{map[string]any{
			"matches": []any{map[string]any{
				"path": map[string]any{"type": "PathPrefix", "value": "/"},
			}},
		}},
	}
	for k, v := range extra {
		props[k] = v
	}
	return &oam.Trait{Type: "httproute", Properties: props}
}

// classGateway is the Gateway class of a route as the engine or a lowering rule
// hands it to the handler.
func classGateway(namespace string) map[string]any {
	return map[string]any{"name": "public", "namespace": namespace}
}

func TestHTTPRoute_SynthParentRefFromClass(t *testing.T) {
	h := &traits.HTTPRouteHandler{}
	app := newWebApp("web", "default")
	bundle := &stack.Bundle{}
	if err := h.Apply(httprouteTrait(map[string]any{"platformClass": classGateway("gateway-system")}), app, bundle); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	route := httprouteFromBundle(t, bundle)
	if len(route.Spec.ParentRefs) != 1 {
		t.Fatalf("expected 1 parentRef, got %d", len(route.Spec.ParentRefs))
	}
	pr := route.Spec.ParentRefs[0]
	if string(pr.Name) != "public" {
		t.Errorf("parentRef name = %q, want public", pr.Name)
	}
	if pr.Namespace == nil || string(*pr.Namespace) != "gateway-system" {
		t.Errorf("parentRef namespace = %v, want gateway-system", pr.Namespace)
	}
}

func TestHTTPRoute_SynthParentRefRespectsNamespace(t *testing.T) {
	h := &traits.HTTPRouteHandler{}
	app := newWebApp("web", "default")
	bundle := &stack.Bundle{}
	err := h.Apply(httprouteTrait(map[string]any{"platformClass": classGateway("infra")}), app, bundle)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	route := httprouteFromBundle(t, bundle)
	if pr := route.Spec.ParentRefs[0]; pr.Namespace == nil || string(*pr.Namespace) != "infra" {
		t.Errorf("parentRef namespace = %v, want infra", pr.Namespace)
	}
}

// The author's parentRefs name the Gateway, so the profile's default Gateway
// class is not added; a class already chosen beside them is refused.
func TestHTTPRoute_UserParentRefsWin(t *testing.T) {
	trait := httprouteTrait(map[string]any{
		"parentRefs": []any{map[string]any{"name": "custom", "namespace": "other"}},
	})
	tr := oam.NewTransformer(nil, nil)
	registerWebservice(tr)
	tr.RegisterBuiltinTrait("httproute", &traits.HTTPRouteHandler{})
	cluster, err := tr.Transform(webWithTrait(*trait), oam.TransformContext{Namespace: "default", Classes: gatewayClasses()})
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	apps, err := oam.GenerateApplications(cluster)
	if err != nil {
		t.Fatalf("GenerateApplications: %v", err)
	}
	var refs []gatewayv1.ParentReference
	for _, a := range apps {
		for _, o := range a.Objects {
			if route, ok := (*o).(*gatewayv1.HTTPRoute); ok {
				refs = route.Spec.ParentRefs
			}
		}
	}
	if len(refs) != 1 || string(refs[0].Name) != "custom" {
		t.Errorf("parentRefs = %+v, want the author's one alone", refs)
	}

	both := httprouteTrait(map[string]any{
		"platformClass": classGateway("gateway-system"),
		"parentRefs":    []any{map[string]any{"name": "custom"}},
	})
	err = (&traits.HTTPRouteHandler{}).Apply(both, newWebApp("web", "default"), &stack.Bundle{})
	if err == nil || !strings.Contains(err.Error(), "`class` may not be written beside parentRefs") {
		t.Errorf("Apply = %v, want the class beside parentRefs refused", err)
	}
}

func TestHTTPRoute_NoParentRefsNoGateway(t *testing.T) {
	h := &traits.HTTPRouteHandler{}
	app := newWebApp("web", "default")
	bundle := &stack.Bundle{}
	if err := h.Apply(httprouteTrait(map[string]any{}), app, bundle); err == nil {
		t.Fatal("expected error when neither parentRefs nor a Gateway class is present")
	}
}
