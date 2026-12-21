package kurel

import (
	"maps"
	"testing"

	"github.com/go-kure/kure/pkg/stack"
	"github.com/go-kure/launcher/pkg/oam"
)

func certificateTrait(secretName string) oam.Trait {
	return oam.Trait{Type: "certificate", Properties: map[string]any{"secretName": secretName, "dnsNames": []any{"app.example.com"}}}
}

func configMapTrait(name string) oam.Trait {
	return oam.Trait{Type: "configmap", Properties: map[string]any{"name": name, "data": map[string]any{"K": "v"}}}
}

func externalSecretTrait(secretName string) oam.Trait {
	return oam.Trait{Type: "external-secret", Properties: map[string]any{
		"secretName": secretName, "provider": "vault",
		"data": []any{map[string]any{"secretKey": "PASSWORD", "remoteRef": map[string]any{"key": "prod/app", "property": "password"}}},
	}}
}

// fluxNSComponent is the registry fixture for typ, with extra properties set
// over it and traits attached.
func fluxNSComponent(t *testing.T, name, typ string, extra map[string]any, traits ...oam.Trait) oam.Component {
	t.Helper()
	fx, ok := componentLabelFixtures[typ]
	if !ok || fx.props == nil {
		t.Fatalf("no static fixture for component type %q", typ)
	}
	props := maps.Clone(fx.props)
	maps.Copy(props, extra)
	return oam.Component{Name: name, Type: typ, Properties: props, Traits: traits}
}

// fluxNSObjects builds comps under the Flux namespace and returns the
// namespace of every generated object, keyed "Kind/name".
func fluxNSObjects(t *testing.T, comps ...oam.Component) map[string]string {
	t.Helper()
	return fluxNSObjectsNamed(t, nil, comps...)
}

// fluxNSObjectsNamed is fluxNSObjects with naming for the Naming hook.
func fluxNSObjectsNamed(t *testing.T, naming func(oam.NameRequest) (string, bool), comps ...oam.Component) map[string]string {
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
		FluxNamespace: fluxNSTarget, Domain: kurelDomain, Capabilities: capabilities, Naming: naming,
	})
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	got := map[string]string{}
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
					got[(*o).GetObjectKind().GroupVersionKind().Kind+"/"+(*o).GetName()] = (*o).GetNamespace()
				}
			}
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(cluster.Node)
	return got
}

const fluxNSTarget = "custom-flux"

// hrOCIChart is a chart template of kind OCIRepository with the spec keys of
// spec added to its url.
func hrOCIChart(spec map[string]any) map[string]any {
	s := map[string]any{"url": "oci://registry.example.com/charts/app"}
	maps.Copy(s, spec)
	return map[string]any{"kind": "OCIRepository", "spec": s}
}

func secretRef(name string) map[string]any { return map[string]any{"name": name} }
