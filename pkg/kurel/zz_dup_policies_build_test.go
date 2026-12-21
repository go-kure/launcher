package kurel

import (
	"testing"

	"github.com/go-kure/kure/pkg/stack"
	"github.com/go-kure/launcher/pkg/oam"
)

// leafBundles returns every leaf bundle under node, keyed by name.
func leafBundles(node *stack.Node) map[string]*stack.Bundle {
	out := map[string]*stack.Bundle{}
	var walkBundle func(b *stack.Bundle)
	walkBundle = func(b *stack.Bundle) {
		if b == nil {
			return
		}
		if b.IsUmbrella() {
			for _, c := range b.Children {
				walkBundle(c)
			}
			return
		}
		out[b.Name] = b
	}
	var walk func(n *stack.Node)
	walk = func(n *stack.Node) {
		if n == nil {
			return
		}
		walkBundle(n.Bundle)
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(node)
	return out
}

// transformWithBuiltins runs parse -> ValidateAuthoredProperties -> Transform
// with kurel's own transformer, the path runBuild takes, and returns the cluster
// tree and policy result that `kurel build`'s flat manifest output does not show.
func transformWithBuiltins(t *testing.T, appYAML string) (*stack.Cluster, *oam.PolicyResult, error) {
	t.Helper()
	transformer := NewBuiltinTransformer()
	app, err := oam.ParseWithExtraTypes([]byte(appYAML), nil, transformer.LowerableTypes())
	if err != nil {
		t.Fatalf("parsing: %v", err)
	}
	validated, err := transformer.ValidateAuthoredProperties(app)
	if err != nil {
		t.Fatalf("validating: %v", err)
	}
	return transformer.TransformWithPolicy(validated, oam.TransformContext{Domain: kurelDomain})
}

const policyAppHeader = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: shop
  namespace: default
spec:
  components:
    - name: api
      type: webservice
      properties:
        image: ghcr.io/example/api:v1.0.0
        port: 8080
    - name: web
      type: webservice
      properties:
        image: ghcr.io/example/web:v1.0.0
        port: 8080
  policies:
`
