package kurel

import (
	"maps"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"sigs.k8s.io/yaml"
)

// generateForTarget transforms appYAML under ctx and generates it, returning the
// first error of either step.
func generateForTarget(t *testing.T, appYAML string, ctx oam.TransformContext) error {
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
		return err
	}
	_, err = oam.GenerateApplications(cluster)
	return err
}

// serviceNameHookDoc is a webservice named web.
func serviceNameHookDoc(t *testing.T) string {
	t.Helper()
	out, err := yaml.Marshal(serviceNameApp("web", "webservice", webserviceProps(nil)))
	if err != nil {
		t.Fatalf("marshaling: %v", err)
	}
	return string(out)
}

// serviceNameApp is a one-component Application document.
func serviceNameApp(name, typ string, props map[string]any) map[string]any {
	return labelInvariantApp(name, typ, props, "", nil)
}

func webserviceProps(extra map[string]any) map[string]any {
	props := map[string]any{"image": "ghcr.io/example/web:v1.0.0", "port": 8080}
	maps.Copy(props, extra)
	return props
}
