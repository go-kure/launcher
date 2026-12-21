package kurel

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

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

// serveHookChart serves a chart with three hook groups (pre-install, main,
// post-install) and returns the repository URL.
func serveHookChart(t *testing.T) string {
	t.Helper()
	return serveChartWithHooks(t, "pre-install", "post-install")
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
