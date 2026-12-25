package traits_test

import (
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/traits"
)

// ingressTrafficSourcesApp builds a webservice + plain ingress trait (no
// networkPolicy authored inline — it is platform-reserved, D3), which yields a
// synthesized {comp}-allow-ingress-traffic policy after transform once the
// trait's class states where its traffic comes from.
func ingressTrafficSourcesApp() *oam.Application {
	return &oam.Application{
		APIVersion: oam.SupportedAPIVersion,
		Kind:       "Application",
		Metadata:   oam.Metadata{Name: "myapp", Namespace: "default"},
		Spec: oam.ApplicationSpec{
			Components: []oam.Component{{
				Name:       "web",
				Type:       "webservice",
				Properties: map[string]any{"image": "nginx:1.25", "port": 8080},
				Traits: []oam.Trait{{
					Type: "ingress",
					Properties: map[string]any{
						"rules": []any{map[string]any{
							"host":  "example.com",
							"paths": []any{map[string]any{"path": "/"}},
						}},
					},
				}},
			}},
		},
	}
}

func domainTestTransformer() *oam.Transformer {
	tr := oam.NewTransformer(nil, nil)
	registerWebservice(tr)
	tr.RegisterBuiltinTrait("ingress", &traits.IngressHandler{})
	return tr
}

// TransformContext.Domain drives the synthesized podSelector key: <domain>/component.
func TestTransform_Domain_DrivesIngressSelector(t *testing.T) {
	tr := domainTestTransformer()
	cluster, _, err := tr.TransformWithPolicy(ingressTrafficSourcesApp(),
		oam.TransformContext{Namespace: "default", Domain: "example.com", Classes: ingressClasses("ingress-nginx")})
	if err != nil {
		t.Fatalf("TransformWithPolicy: %v", err)
	}
	sel := synthesizedPodSelector(t, cluster, "web-allow-ingress-traffic")
	if sel["example.com/component"] != "web" {
		t.Errorf("podSelector = %v, want example.com/component=web", sel)
	}
	if len(sel) != 2 || sel["example.com/application"] != "myapp" {
		t.Errorf("podSelector should be the two labels, got %v", sel)
	}
}

// Empty Domain resolves to the library default gokure.dev.
func TestTransform_DefaultDomain_IngressSelector(t *testing.T) {
	tr := domainTestTransformer()
	cluster, _, err := tr.TransformWithPolicy(ingressTrafficSourcesApp(),
		oam.TransformContext{Namespace: "default", Classes: ingressClasses("ingress-nginx")})
	if err != nil {
		t.Fatalf("TransformWithPolicy: %v", err)
	}
	sel := synthesizedPodSelector(t, cluster, "web-allow-ingress-traffic")
	if sel["gokure.dev/component"] != "web" {
		t.Errorf("podSelector = %v, want gokure.dev/component=web", sel)
	}
}

func TestTransform_InvalidDomain_Errors(t *testing.T) {
	tr := domainTestTransformer()
	for _, bad := range []string{"https://example.com", "example.com/", "Example.com"} {
		_, _, err := tr.TransformWithPolicy(ingressTrafficSourcesApp(),
			oam.TransformContext{Namespace: "default", Domain: bad})
		if err == nil {
			t.Errorf("expected error for invalid Domain %q, got nil", bad)
		}
	}
}
