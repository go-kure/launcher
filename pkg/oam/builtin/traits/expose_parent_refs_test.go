package traits_test

import (
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// The class names where a route attaches, so a parentRefs a library caller
// writes is refused: on a Gateway it would be replaced, and an Ingress has no
// use for it (go-kure/launcher#2076).
func TestExposeRule_LibraryParentRefsRefused(t *testing.T) {
	gateway := []oam.ClusterClass{{
		Name: "gw", Type: "gateway.networking.k8s.io/v1/Gateway", Namespace: "gateway-system",
		TLS: "gateway", Default: true, Serves: []string{"public"},
	}}
	for name, classes := range map[string][]oam.ClusterClass{"ingress class": exposeClasses(), "gateway class": gateway} {
		t.Run(name, func(t *testing.T) {
			props := map[string]any{
				"hostnames":  []any{"shop.example.com"},
				"parentRefs": []any{map[string]any{"name": "mine"}},
			}
			_, err := platformAnnotationsTransformer().Transform(webWithTrait(oam.Trait{Type: "expose", Properties: props}),
				oam.TransformContext{Namespace: "default", Classes: classes})
			if err == nil || !strings.Contains(err.Error(), "parentRefs is not a property of the expose trait") {
				t.Errorf("Transform: %v, want a refusal of parentRefs", err)
			}
		})
	}
}
