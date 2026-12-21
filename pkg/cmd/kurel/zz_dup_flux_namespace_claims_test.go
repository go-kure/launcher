package kurel

import (
	"testing"

	"github.com/go-kure/kure/pkg/stack"

	"github.com/go-kure/launcher/pkg/oam"
)

// fluxNSBuild builds comps under the Flux namespace, with hook as the naming
// hook, through the generated-object collision check, and returns every
// generated object keyed "Kind namespace/name".
func fluxNSBuild(t *testing.T, hook func(oam.NameRequest) (string, bool), comps ...oam.Component) (map[string]bool, error) {
	t.Helper()
	app := &oam.Application{
		APIVersion: oam.SupportedAPIVersion,
		Kind:       "Application",
		Metadata:   oam.Metadata{Name: "app", Namespace: "default"},
		Spec:       oam.ApplicationSpec{Components: comps},
	}
	capabilities := map[string]oam.CapabilityBinding{
		"certificate": {Rendering: map[string]any{"issuerRef": map[string]any{"name": "letsencrypt-prod", "kind": "ClusterIssuer"}}},
	}
	cluster, err := newBuiltinTransformer().Transform(app, oam.TransformContext{
		FluxNamespace: fluxNSTarget, Domain: kurelDomain, Capabilities: capabilities, Naming: hook,
	})
	if err != nil {
		return nil, err
	}
	apps, err := oam.GenerateApplications(cluster)
	if err != nil {
		return nil, err
	}
	if err := oam.CheckInDocumentCollisions(apps); err != nil {
		return nil, err
	}
	got := map[string]bool{}
	var walk func(n *stack.Node)
	walk = func(n *stack.Node) {
		if n == nil {
			return
		}
		if n.Bundle != nil {
			for _, a := range n.Bundle.Applications {
				objs, err := a.Config.Generate(a)
				if err != nil {
					t.Fatalf("Generate %s: %v", a.Name, err)
				}
				for _, o := range objs {
					got[(*o).GetObjectKind().GroupVersionKind().Kind+" "+(*o).GetNamespace()+"/"+(*o).GetName()] = true
				}
			}
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(cluster.Node)
	return got, nil
}

func requireObjects(t *testing.T, got map[string]bool, want ...string) {
	t.Helper()
	for _, w := range want {
		if !got[w] {
			t.Errorf("no %s among the generated objects", w)
		}
	}
}
