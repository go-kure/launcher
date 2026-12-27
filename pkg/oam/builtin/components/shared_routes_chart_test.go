package components_test

import (
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

// hostStrip is a component that cuts a path off on shop.example.com.
type hostStrip struct{}

func (hostStrip) CanHandle(componentType string) bool { return componentType == "strip" }

func (hostStrip) ToApplicationConfig(*oam.Component, string) (stack.ApplicationConfig, error) {
	return hostStrip{}, nil
}

func (hostStrip) Generate(*stack.Application) ([]*client.Object, error) { return nil, nil }

func (hostStrip) StrippedHosts() (string, []string) { return "nginx", []string{"shop.example.com"} }

func (hostStrip) RewritePaths(string, string, oam.PathWriter) error { return nil }

const chartIngress = `apiVersion: networking.k8s.io/v1
kind: Ingress
metadata:
  name: {{ .Values.name }}
spec:
  ingressClassName: nginx
  rules:
  - host: shop.example.com
    http:
      paths:
      - path: {{ .Values.path }}
        pathType: Prefix
        backend:
          service:
            name: api
            port:
              number: 80
`

// An Ingress a chart renders is reported by Transform and by the call, and
// neither line holds what the chart's values put into it (go-kure/launcher#2213).
func TestUnwrittenIngressLine_Chart(t *testing.T) {
	srv := startMinimalHelmChartServer(t, "testchart", "0.1.0", map[string]string{"ingress.yaml": chartIngress})
	transform := func(comps ...oam.Component) (*stack.Cluster, []string) {
		tr := oam.NewTransformer(map[string]oam.ComponentHandler{
			"helmtemplate": &components.HelmTemplateHandler{},
			"strip":        hostStrip{},
		}, nil)
		var lines []string
		tr.SetWarningHandler(func(line string) { lines = append(lines, line) })
		chart := oam.Component{Name: "db", Type: "helmtemplate", Properties: map[string]any{
			"chart": "testchart", "version": "0.1.0", "source": map[string]any{"url": srv},
			"values": map[string]any{"name": "tok-name", "path": "/tok-path"},
		}}
		cluster, err := tr.Transform(&oam.Application{
			Metadata: oam.Metadata{Name: "shop"},
			Spec:     oam.ApplicationSpec{Components: append([]oam.Component{chart}, comps...)},
		}, oam.TransformContext{Namespace: "demo"})
		if err != nil {
			t.Fatalf("Transform: %v", err)
		}
		return cluster, lines
	}
	check := func(by string, lines []string, component string) {
		var found []string
		for _, line := range lines {
			if strings.Contains(line, "an Ingress it carries") {
				found = append(found, line)
			}
		}
		if len(found) != 1 || !strings.Contains(found[0], component) {
			t.Fatalf("%s: lines = %q, want one for %s", by, lines, component)
		}
		if strings.Contains(found[0], "tok-") {
			t.Errorf("%s: line = %q, holds a value of the chart", by, found[0])
		}
	}

	_, lines := transform(oam.Component{Name: "web", Type: "strip"})
	check("Transform", lines, `component "db"`)

	chart, _ := transform()
	strips, _ := oam.NewTransformer(map[string]oam.ComponentHandler{"strip": hostStrip{}}, nil).Transform(&oam.Application{
		Metadata: oam.Metadata{Name: "front"},
		Spec:     oam.ApplicationSpec{Components: []oam.Component{{Name: "web", Type: "strip"}}},
	}, oam.TransformContext{Namespace: "demo"})
	across, err := oam.SettleSharedRoutes([]oam.ApplicationRoutes{
		{Application: "one/front", Cluster: strips},
		{Application: "two/shop", Cluster: chart},
	})
	if err != nil {
		t.Fatalf("SettleSharedRoutes: %v", err)
	}
	check("SettleSharedRoutes", across, `component "db" of application "two/shop"`)
}
