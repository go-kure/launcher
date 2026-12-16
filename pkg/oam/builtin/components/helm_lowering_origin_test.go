package components_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// go-kure/launcher#2006: a consumer that renders several charts in one request reads
// which component the lowering refused from the error's Origin, not from its text.
func TestHelmRule_TemplateRefusalNamesTheComponent(t *testing.T) {
	for name, extra := range map[string]map[string]any{
		"targetNamespace": {"targetNamespace": "apps"},
		"valuesFrom":      {"valuesFrom": []any{map[string]any{"kind": "ConfigMap", "name": "vals"}}},
		"install":         {"install": map[string]any{"createNamespace": true}},
	} {
		t.Run(name, func(t *testing.T) {
			props := map[string]any{
				"delivery": "template",
				"chart":    "podinfo",
				"version":  "6.5.0",
				"source":   map[string]any{"url": "https://charts.example.com"},
			}
			for k, v := range extra {
				props[k] = v
			}
			_, err := ilTransformer().Transform(&oam.Application{
				APIVersion: oam.SupportedAPIVersion,
				Kind:       "Application",
				Metadata:   oam.Metadata{Name: "shop"},
				Spec: oam.ApplicationSpec{Components: []oam.Component{
					{Name: "plain", Type: "helm", Properties: map[string]any{"chart": "podinfo", "version": "6.5.0", "source": map[string]any{"url": "https://charts.example.com"}}},
					{Name: "tuned", Type: "helm", Properties: props},
				}},
			}, oam.TransformContext{})
			var le *oam.LoweringError
			if !errors.As(err, &le) {
				t.Fatalf("err = %T %v, want a *oam.LoweringError", err, err)
			}
			if le.Origin.Component != "tuned" || le.Origin.ComponentType != "helm" || le.Origin.Document != "shop" {
				t.Errorf("Origin = %+v, want component tuned of type helm in document shop", le.Origin)
			}
			// The refusal is the one this property draws, not another error of the component.
			if want := "delivery: template does not support " + name + " "; !strings.Contains(le.Cause.Error(), want) {
				t.Errorf("Cause = %q, want it to contain %q", le.Cause, want)
			}
		})
	}
}
