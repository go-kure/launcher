package traits_test

import (
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/traits"
)

// ingressWildcardApp builds a webservice + plain ingress trait that authors
// allowedHostnameWildcard inline, targeting IngressHandler directly.
func ingressWildcardApp(wildcard string) *oam.Application {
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
						"allowedHostnameWildcard": wildcard,
					},
				}},
			}},
		},
	}
}

func ingressWildcardTransformer() *oam.Transformer {
	tr := oam.NewTransformer(nil, nil)
	registerWebservice(tr)
	tr.RegisterBuiltinTrait("ingress", &traits.IngressHandler{})
	return tr
}

// The hosts a class accepts are the Cluster Profile's to state. An author cannot
// write them on the trait, and the refusal says where they are stated.
func TestIngressHandler_AllowedHostnameWildcard_Refused(t *testing.T) {
	tr := ingressWildcardTransformer()
	_, err := tr.Transform(ingressWildcardApp("*.apps.example.com"), oam.TransformContext{Namespace: "default", Classes: ingressClasses()})
	if err == nil {
		t.Fatal("want error: allowedHostnameWildcard is no property of the ingress trait")
	}
	for _, want := range []string{"allowedHostnameWildcard", "state `hostnames` on the class under spec.classes of the Cluster Profile"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("Transform: %v, want it to contain %q", err, want)
		}
	}
}
