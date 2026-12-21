package kurel

import (
	"fmt"
	"testing"

	"github.com/go-kure/kure/pkg/stack"
	"github.com/go-kure/launcher/pkg/oam"
)

func declineEveryName(requests *[]oam.NameRequest) func(oam.NameRequest) (string, bool) {
	return func(req oam.NameRequest) (string, bool) {
		*requests = append(*requests, req)
		return "", false
	}
}

// generatedNames lists every bundle of cluster and every generated object as
// "application: Kind namespace/name", in order.
func generatedNames(cluster *stack.Cluster, apps []oam.GeneratedApplication) []string {
	var out []string
	var walk func(b *stack.Bundle)
	walk = func(b *stack.Bundle) {
		out = append(out, "bundle "+b.Name)
		for _, child := range b.Children {
			walk(child)
		}
	}
	walk(cluster.Node.Bundle)
	for _, a := range apps {
		for _, p := range a.Objects {
			if p == nil {
				continue
			}
			obj := *p
			out = append(out, fmt.Sprintf("%s: %s %s/%s", a.Name, obj.GetObjectKind().GroupVersionKind().Kind, obj.GetNamespace(), obj.GetName()))
		}
	}
	return out
}

// namingTransform transforms appYAML under ctx and generates the result.
func namingTransform(t *testing.T, appYAML string, ctx oam.TransformContext) (*stack.Cluster, []oam.GeneratedApplication) {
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
	ctx.Domain = kurelDomain
	cluster, err := transformer.Transform(validated, ctx)
	if err != nil {
		t.Fatalf("transforming: %v", err)
	}
	apps, err := oam.GenerateApplications(cluster)
	if err != nil {
		t.Fatalf("generating: %v", err)
	}
	if err := oam.CheckInDocumentCollisions(apps); err != nil {
		t.Fatalf("collision check: %v", err)
	}
	return cluster, apps
}

// postgresqlComponent parses appYAML and returns its authored postgresql
// component named db, as a consumer holds it when it asks for endpoints.
func postgresqlComponent(t *testing.T, appYAML string) (*oam.Transformer, *oam.Component) {
	t.Helper()
	transformer := NewBuiltinTransformer()
	app, err := oam.ParseWithExtraTypes([]byte(appYAML), nil, transformer.LowerableTypes())
	if err != nil {
		t.Fatalf("parsing: %v", err)
	}
	for i := range app.Spec.Components {
		if app.Spec.Components[i].Name == "db" {
			return transformer, &app.Spec.Components[i]
		}
	}
	t.Fatal("the document has no component db")
	return nil, nil
}

// renameBy answers with names[Role+" "+Default] where the map has one.
func renameBy(names map[string]string) func(oam.NameRequest) (string, bool) {
	return func(req oam.NameRequest) (string, bool) {
		name, ok := names[string(req.Role)+" "+req.Default]
		return name, ok
	}
}
