package kurel

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"
	"github.com/go-kure/kure/pkg/stack/helm"
	"helm.sh/helm/v4/pkg/chart/common"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

// These tests pin the Kubernetes version a chart is rendered for
// (go-kure/launcher#2318): the platform file's spec.kubernetesVersion, on every
// render of a helmtemplate component.

// serveKubeVersionChart serves a chart with one ConfigMap holding the version it
// was rendered for and, where constraint is not empty, that kubeVersion in its
// Chart.yaml. It returns the repository URL.
func serveKubeVersionChart(t *testing.T, constraint string) string {
	t.Helper()
	files := map[string]string{
		"testchart/templates/cm.yaml": "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: seen\ndata:\n  version: \"{{ .Capabilities.KubeVersion.Version }}\"\n",
	}
	if constraint != "" {
		files["testchart/Chart.yaml"] = fmt.Sprintf("apiVersion: v2\nname: testchart\nversion: 0.1.0\nkubeVersion: %q\n", constraint)
	}
	chart := buildMinimalChartTar(t, "testchart", "0.1.0", files)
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

// chartSpellings are the two ways to author a chart launcher renders itself.
var chartSpellings = []struct{ componentType, extra string }{
	{"helmtemplate", ""},
	{"helm", "        delivery: template\n"},
}

// chartProfile is a platform file stating version, or no version for "".
func chartProfile(version string) string {
	spec := "spec: {}\n"
	if version != "" {
		spec = "spec:\n  kubernetesVersion: \"" + version + "\"\n"
	}
	return "apiVersion: launcher.gokure.dev/v1alpha1\nkind: ClusterProfile\nmetadata: {name: target}\n" + spec
}

// renderedVersion is the version the chart of serveKubeVersionChart saw.
func renderedVersion(t *testing.T, docs []map[string]any) string {
	t.Helper()
	for _, doc := range docs {
		if doc["kind"] == "ConfigMap" {
			data, _ := doc["data"].(map[string]any)
			version, _ := data["version"].(string)
			return version
		}
	}
	t.Fatalf("no ConfigMap in the output: %v", docs)
	return ""
}

func TestChartKubeVersion_PlatformFile(t *testing.T) {
	url := serveKubeVersionChart(t, "")
	for _, sp := range chartSpellings {
		doc := hookApp("app", hookComponent("web", sp.componentType, url, sp.extra), "")
		for stated, want := range map[string]string{
			// Without a patch level Helm writes none either.
			"1.25":    "v1.25",
			"v1.25.3": "v1.25.3",
			"":        common.DefaultCapabilities.KubeVersion.Version,
		} {
			t.Run(sp.componentType+" "+stated, func(t *testing.T) {
				docs, err := buildWithProfile(t, doc, chartProfile(stated))
				if err != nil {
					t.Fatalf("build: %v", err)
				}
				if got := renderedVersion(t, docs); got != want {
					t.Errorf("the chart was rendered for %q, want %q", got, want)
				}
			})
		}
	}
}

func TestChartKubeVersion_Refusal(t *testing.T) {
	url := serveKubeVersionChart(t, ">=1.30.0-0")
	for name, extra := range map[string]string{
		"values only":  "",
		"secretValues": "        secretValues:\n          token: hidden-token\n",
	} {
		t.Run(name, func(t *testing.T) {
			doc := hookApp("app", hookComponent("web", "helmtemplate", url, extra), "")
			_, err := buildWithProfile(t, doc, chartProfile("1.25"))
			requireRefused(t, err, `"web"`, "kubeVersion: >=1.30.0-0", "Kubernetes v1.25", "spec.kubernetesVersion")
			var refusal *helm.KubeVersionError
			if !errors.As(err, &refusal) {
				t.Errorf("errors.As finds no *helm.KubeVersionError in %v", err)
			}
			if strings.Contains(err.Error(), "hidden-token") {
				t.Errorf("the refusal holds the secret value: %v", err)
			}
		})
	}
}

// A chart that only the stated version satisfies builds with secretValues: the
// renders without them, which check the scopes and the objects, get it too.
func TestChartKubeVersion_SecondRender(t *testing.T) {
	url := serveKubeVersionChart(t, "<1.26.0-0")
	doc := hookApp("app", hookComponent("web", "helmtemplate", url, "        secretValues:\n          token: hidden-token\n"), "")
	docs, err := buildWithProfile(t, doc, chartProfile("1.25"))
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if got := renderedVersion(t, docs); got != "v1.25" {
		t.Errorf("the chart was rendered for %q, want v1.25", got)
	}
}

// transformedChart transforms doc under ctx and generates its YAML, as a library
// caller that states the target itself does.
func transformedChart(t *testing.T, doc string, ctx oam.TransformContext, addChart ...oam.TraitHandler) (string, error) {
	t.Helper()
	transformer := NewBuiltinTransformer()
	for _, handler := range addChart {
		transformer.RegisterTrait("addchart", handler)
	}
	app, err := oam.ParseWithExtraTypes([]byte(doc), []string{"addchart"}, transformer.LowerableTypes())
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
		return "", err
	}
	apps, err := oam.GenerateApplications(cluster)
	if err != nil {
		return "", err
	}
	_, yaml, err := encodeObjects(apps)
	return string(yaml), err
}

// addChartTrait appends a sub-application that renders a chart, as a library
// caller's own trait can.
type addChartTrait struct{ url string }

func (addChartTrait) CanHandle(t string) bool { return t == "addchart" }

func (h addChartTrait) Apply(_ *oam.Trait, app *stack.Application, bundle *stack.Bundle) error {
	bundle.Applications = append(bundle.Applications, stack.NewApplication("added", app.Namespace,
		&components.HelmTemplateConfig{Name: "added", SourceURL: h.url, Chart: "testchart", Version: "0.1.0"}))
	return nil
}

func TestChartKubeVersion_TraitAddedChart(t *testing.T) {
	doc := hookApp("app", `    - name: web
      type: configmap
      properties:
        data:
          a: b
      traits:
        - type: addchart
`, "")
	patch := 3
	ctx := oam.TransformContext{TargetVersion: &oam.KubernetesVersion{Major: 1, Minor: 25}, TargetPatch: &patch}
	got, err := transformedChart(t, doc, ctx, addChartTrait{serveKubeVersionChart(t, "")})
	if err != nil {
		t.Fatalf("transform: %v", err)
	}
	if want := "version: v1.25.3\n"; !strings.Contains(got, want) {
		t.Errorf("output does not hold %q:\n%s", want, got)
	}
}

func TestChartKubeVersion_LibraryCaller(t *testing.T) {
	doc := hookApp("app", hookComponent("web", "helmtemplate", serveKubeVersionChart(t, ""), ""), "")
	target := &oam.KubernetesVersion{Major: 1, Minor: 25}
	patch, below := 3, -1
	for name, tc := range map[string]struct {
		ctx  oam.TransformContext
		want string
	}{
		"version alone":         {oam.TransformContext{TargetVersion: target}, "v1.25"},
		"version and patch":     {oam.TransformContext{TargetVersion: target, TargetPatch: &patch}, "v1.25.3"},
		"patch without version": {oam.TransformContext{TargetPatch: &patch}, common.DefaultCapabilities.KubeVersion.Version},
		"negative, no version":  {oam.TransformContext{TargetPatch: &below}, common.DefaultCapabilities.KubeVersion.Version},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := transformedChart(t, doc, tc.ctx)
			if err != nil {
				t.Fatalf("transform: %v", err)
			}
			if want := "version: " + tc.want + "\n"; !strings.Contains(got, want) {
				t.Errorf("output does not hold %q:\n%s", want, got)
			}
		})
	}
	_, err := transformedChart(t, doc, oam.TransformContext{TargetVersion: target, TargetPatch: &below})
	requireRefused(t, err, "TransformContext.TargetPatch -1")
}
