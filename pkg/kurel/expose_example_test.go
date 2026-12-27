package kurel

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
)

// exposeExample is the example of paths and a redirect on `expose`
// (go-kure/launcher#2168).
const exposeExample = "../../examples/16-expose-paths.yaml"

// TestExposeExample builds that one file with a platform of each class type and
// pins the routes that come out.
func TestExposeExample(t *testing.T) {
	read := func(t *testing.T, path string) string {
		t.Helper()
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	app := read(t, exposeExample)
	// The application says nothing of what builds its routes.
	for _, word := range []string{"ingress", "gateway", "nginx", "httproute"} {
		if strings.Contains(strings.ToLower(app), word) {
			t.Errorf("%s holds the word %q", exposeExample, word)
		}
	}

	cases := []struct {
		profile string
		want    []string
	}{
		{"nginx-certmanager-vault", []string{
			"Ingress api: www.example.com /api(/|$)(.*) ImplementationSpecific -> api:8080, rewrite /$2",
			"Ingress web-apex: example.com /(.*) ImplementationSpecific -> web:8080, rewrite https://www.example.com/$1",
			"Ingress web: www.example.com / Prefix -> web:8080",
		}},
		{"gateway-certmanager-aws", []string{
			"HTTPRoute api: [www.example.com] [map[backendRefs:[map[name:api port:8080]] " +
				"filters:[map[type:URLRewrite urlRewrite:map[path:map[replacePrefixMatch:/ type:ReplacePrefixMatch]]]] " +
				"matches:[map[path:map[type:PathPrefix value:/api]]]]]",
			"HTTPRoute web-apex: [example.com] [map[filters:[map[requestRedirect:map[hostname:www.example.com statusCode:301] " +
				"type:RequestRedirect]]]]",
			"HTTPRoute web: [www.example.com] [map[backendRefs:[map[name:web port:8080]]]]",
		}},
	}
	for _, c := range cases {
		t.Run(c.profile, func(t *testing.T) {
			docs, _ := buildExpose(t, app, read(t, "../../examples/cluster-profiles/"+c.profile+".yaml"))
			got := exampleRoutes(docs)
			if !slices.Equal(got, c.want) {
				t.Errorf("routes\n got %s\nwant %s", strings.Join(got, "\n     "), strings.Join(c.want, "\n     "))
			}
		})
	}
}

// exampleRoutes is one line for each path of an Ingress and for each HTTPRoute
// among docs, sorted.
func exampleRoutes(docs []map[string]any) []string {
	var out []string
	for _, d := range docs {
		meta, _ := d["metadata"].(map[string]any)
		spec, _ := d["spec"].(map[string]any)
		switch d["kind"] {
		case "HTTPRoute":
			out = append(out, fmt.Sprintf("HTTPRoute %v: %v %v", meta["name"], spec["hostnames"], spec["rules"]))
		case "Ingress":
			rewrite := ""
			if a, ok := meta["annotations"].(map[string]any); ok {
				if target, ok := a["nginx.ingress.kubernetes.io/rewrite-target"]; ok {
					rewrite = fmt.Sprintf(", rewrite %v", target)
				}
			}
			rules, _ := spec["rules"].([]any)
			for _, r := range rules {
				rule, _ := r.(map[string]any)
				http, _ := rule["http"].(map[string]any)
				paths, _ := http["paths"].([]any)
				for _, p := range paths {
					path, _ := p.(map[string]any)
					backend, _ := path["backend"].(map[string]any)
					service, _ := backend["service"].(map[string]any)
					port, _ := service["port"].(map[string]any)
					out = append(out, fmt.Sprintf("Ingress %v: %v %v %v -> %v:%v%s",
						meta["name"], rule["host"], path["path"], path["pathType"], service["name"], port["number"], rewrite))
				}
			}
		}
	}
	slices.Sort(out)
	return out
}
