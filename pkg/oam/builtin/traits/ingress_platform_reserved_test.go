package traits_test

import (
	stderrors "errors"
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

// TestIngressHandler_AllowedHostnameWildcard_InlineAuthoringRejected is the Finding-1
// regression proof: before this fix, IngressHandler.PropertySchema() described
// allowedHostnameWildcard as platform-reserved in prose only (the doc comment above
// PropertySchema), without the PropertySchema.PlatformReserved flag that actually
// wires into enforcePlatformReserved (transform.go's applyTraits, for a non-sealed,
// directly-authored trait). That let an author set the platform's hostname wildcard.
// This test proves it cannot:authoring allowedHostnameWildcard inline on a directly-authored ingress
// trait is rejected exactly like an authored networkPolicy is (platform_reserved_test.go,
// TestLower_RejectsAuthoredPlatformReservedTraitProperty, mirrored here for the ingress
// trait handler position instead of the synthetic trait-lowering-rule position).
func TestIngressHandler_AllowedHostnameWildcard_InlineAuthoringRejected(t *testing.T) {
	tr := ingressWildcardTransformer()
	_, err := tr.Transform(ingressWildcardApp("*.apps.example.com"), oam.TransformContext{Namespace: "default"})
	if err == nil {
		t.Fatal("want error: allowedHostnameWildcard is platform-reserved and must not be authorable inline on ingress")
	}
	if !stderrors.Is(err, oam.ErrPlatformReserved) {
		t.Errorf("expected the error to wrap ErrPlatformReserved, got: %v", err)
	}
	if !strings.Contains(err.Error(), "allowedHostnameWildcard") {
		t.Errorf("expected the error to name allowedHostnameWildcard, got: %v", err)
	}
}

// TestIngressHandler_AllowedHostnameWildcard_Reserved pins that the schema which
// reads this key from capability rendering declares it platform-reserved.
func TestIngressHandler_AllowedHostnameWildcard_Reserved(t *testing.T) {
	schema, ok := (&traits.IngressHandler{}).PropertySchema()["allowedHostnameWildcard"]
	if !ok {
		t.Fatal("ingress declares no allowedHostnameWildcard property")
	}
	if !schema.PlatformReserved {
		t.Error("ingress must declare allowedHostnameWildcard platform-reserved")
	}
}
