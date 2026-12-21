package kurel

import (
	"testing"

	"github.com/go-kure/kure/pkg/stack"
	"github.com/go-kure/launcher/pkg/oam"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// helmValuesComponent is a helm component referencing an existing
// HelmRepository under valuesMode: configMap, with traits attached.
func helmValuesComponent(values map[string]any, traits ...oam.Trait) oam.Component {
	return oam.Component{Name: "podinfo", Type: "helm", Traits: traits, Properties: map[string]any{
		"chart":      "podinfo",
		"source":     map[string]any{"kind": "HelmRepository", "name": "podinfo"},
		"valuesMode": "configMap",
		"values":     values,
		"valuesFrom": []any{map[string]any{"kind": "Secret", "name": "creds"}},
	}}
}

// helmValuesTransform builds comp under fluxNS ("" for none) and returns every
// generated object in emission order, or the first Transform/Generate error.
func helmValuesTransform(t *testing.T, fluxNS string, comp oam.Component) ([]client.Object, error) {
	t.Helper()
	app := &oam.Application{
		APIVersion: oam.SupportedAPIVersion,
		Kind:       "Application",
		Metadata:   oam.Metadata{Name: "app", Namespace: "default"},
		Spec:       oam.ApplicationSpec{Components: []oam.Component{comp}},
	}
	cluster, err := newBuiltinTransformer().Transform(app, oam.TransformContext{FluxNamespace: fluxNS, Domain: kurelDomain})
	if err != nil {
		return nil, err
	}
	var objs []client.Object
	var walk func(n *stack.Node) error
	walk = func(n *stack.Node) error {
		if n == nil {
			return nil
		}
		if n.Bundle != nil {
			for _, a := range n.Bundle.Applications {
				generated, err := a.Config.Generate(a)
				if err != nil {
					return err
				}
				for _, o := range generated {
					objs = append(objs, *o)
				}
			}
		}
		for _, c := range n.Children {
			if err := walk(c); err != nil {
				return err
			}
		}
		return nil
	}
	return objs, walk(cluster.Node)
}
