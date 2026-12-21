package kurel

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	kustv1 "github.com/fluxcd/kustomize-controller/api/v1"
	"github.com/go-kure/kure/pkg/stack"
	"github.com/go-kure/kure/pkg/stack/fluxcd"
	"github.com/go-kure/kure/pkg/stack/layout"
	"github.com/go-kure/launcher/pkg/oam"
)

// hookApp is a document named application holding components, and tail after
// them (policies).
func hookApp(application, components, tail string) string {
	return fmt.Sprintf(`apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: %s
  namespace: default
spec:
  components:
%s%s`, application, components, tail)
}

// hookComponent is a component named name of componentType (helmtemplate, or
// helm, which extra then switches to delivery: template) on the chart at url.
// extra is appended to its properties, one "        key: value\n" line each.
func hookComponent(name, componentType, url, extra string) string {
	return fmt.Sprintf(`    - name: %s
      type: %s
      properties:
        chart: testchart
        version: "0.1.0"
        source:
          url: %s
%s`, name, componentType, url, extra)
}

// hookGroupCluster transforms doc under ctx and gives every bundle that holds
// applications a source, for the Flux integration.
func hookGroupCluster(t *testing.T, doc string, ctx oam.TransformContext) (*stack.Cluster, error) {
	t.Helper()
	transformer := newBuiltinTransformer()
	app, err := oam.ParseWithExtraTypes([]byte(doc), nil, transformer.LowerableTypes())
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
		return nil, err
	}
	// The Flux workflow writes a Kustomization only for a bundle with a source.
	var source func(b *stack.Bundle)
	source = func(b *stack.Bundle) {
		if b == nil {
			return
		}
		if len(b.Applications) > 0 {
			b.SourceRef = &stack.SourceRef{Kind: "OCIRepository", Name: "artifact", URL: "oci://registry.example/artifact", Tag: "v1"}
		}
		for _, child := range b.Children {
			source(child)
		}
	}
	var nodes func(n *stack.Node)
	nodes = func(n *stack.Node) {
		if n == nil {
			return
		}
		source(n.Bundle)
		for _, child := range n.Children {
			nodes(child)
		}
	}
	nodes(cluster.Node)
	return cluster, nil
}

// hookGroupTree transforms doc under ctx, walks the result under per-layout
// placement and integrates Flux into the walked tree, as a consumer that writes
// one Kustomization per layout does.
func hookGroupTree(t *testing.T, doc string, ctx oam.TransformContext) (*layout.ManifestLayout, error) {
	t.Helper()
	cluster, err := hookGroupCluster(t, doc, ctx)
	if err != nil {
		return nil, err
	}
	root, err := layout.WalkCluster(cluster, perLayoutRules())
	if err != nil {
		return nil, err
	}
	if err := integrateHookGroupTree(root, cluster); err != nil {
		return nil, err
	}
	return root, nil
}

// integrateHookGroupTree integrates Flux into root, the tree walked from
// cluster under perLayoutRules.
func integrateHookGroupTree(root *layout.ManifestLayout, cluster *stack.Cluster) error {
	return fluxcd.NewWorkflowEngine().GetLayoutIntegrator().IntegrateWithLayout(root, cluster, perLayoutRules())
}

// perLayoutRules are the layout rules of a consumer that writes one Flux
// Kustomization per layout.
func perLayoutRules() layout.LayoutRules {
	rules := layout.DefaultLayoutRules()
	rules.FluxPlacement = layout.FluxIntegratedPerLayout
	return rules
}

// serveHookChart serves a chart with three hook groups (pre-install, main,
// post-install) and returns the repository URL.
func serveHookChart(t *testing.T) string {
	t.Helper()
	return serveChartWithHooks(t, "pre-install", "post-install")
}

// treeKustomizations returns every Flux Kustomization in the tree under root,
// by name, with the names its spec.dependsOn lists.
func treeKustomizations(root *layout.ManifestLayout) map[string][]string {
	out := map[string][]string{}
	var walk func(ml *layout.ManifestLayout)
	walk = func(ml *layout.ManifestLayout) {
		for _, o := range ml.Resources {
			kz, ok := o.(*kustv1.Kustomization)
			if !ok {
				continue
			}
			var deps []string
			for _, dep := range kz.Spec.DependsOn {
				deps = append(deps, dep.Name)
			}
			out[kz.Name] = deps
		}
		for _, child := range ml.Children {
			walk(child)
		}
	}
	walk(root)
	return out
}

// serveChartWithHooks serves a chart with one ConfigMap outside every hook and
// one for each of hooks, the value of its helm.sh/hook annotation, and returns
// the repository URL.
func serveChartWithHooks(t *testing.T, hooks ...string) string {
	t.Helper()
	cm := func(name, hook string) string {
		out := "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: {{ .Release.Name }}-" + name + "\n"
		if hook != "" {
			out += "  annotations:\n    helm.sh/hook: " + hook + "\n"
		}
		return out
	}
	templates := map[string]string{"testchart/templates/main.yaml": cm("main", "")}
	for i, hook := range hooks {
		templates[fmt.Sprintf("testchart/templates/hook%d.yaml", i)] = cm(fmt.Sprintf("hook%d", i), hook)
	}
	chart := buildMinimalChartTar(t, "testchart", "0.1.0", templates)
	// The chart URL is derived from the request: the handler runs on the server's
	// goroutines.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/index.yaml":
			fmt.Fprint(w, helmIndexYAML("testchart", "0.1.0", "http://"+r.Host+"/testchart-0.1.0.tgz"))
		case "/testchart-0.1.0.tgz":
			_, _ = w.Write(chart)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}
