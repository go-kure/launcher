package kurel

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
)

// exposeExample is the example of paths and a redirect on `expose`
// (go-kure/launcher#2168).
const exposeExample = "testdata/applications/16-expose-paths.yaml"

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
			`Ingress api {"annotations":{"nginx.ingress.kubernetes.io/force-ssl-redirect":"true",` +
				`"nginx.ingress.kubernetes.io/rewrite-target":"/$2","nginx.ingress.kubernetes.io/ssl-redirect":"true"},` +
				`"spec":{"ingressClassName":"nginx","rules":[{"host":"www.example.com","http":{"paths":[` +
				`{"backend":{"service":{"name":"api","port":{"number":8080}}},"path":"/api(/|$)(.*)",` +
				`"pathType":"ImplementationSpecific"}]}}],"tls":[{"hosts":["www.example.com"],"secretName":"web-tls"}]}}`,
			`Ingress web {"annotations":{"cert-manager.io/cluster-issuer":"letsencrypt-prod",` +
				`"nginx.ingress.kubernetes.io/force-ssl-redirect":"true","nginx.ingress.kubernetes.io/ssl-redirect":"true"},` +
				`"spec":{"ingressClassName":"nginx","rules":[{"host":"www.example.com","http":{"paths":[` +
				`{"backend":{"service":{"name":"web","port":{"number":8080}}},"path":"/","pathType":"Prefix"}]}}],` +
				`"tls":[{"hosts":["www.example.com"],"secretName":"web-tls"}]}}`,
			`Ingress web-apex {"annotations":{"cert-manager.io/cluster-issuer":"letsencrypt-prod",` +
				`"nginx.ingress.kubernetes.io/force-ssl-redirect":"true",` +
				`"nginx.ingress.kubernetes.io/rewrite-target":"https://www.example.com/$1",` +
				`"nginx.ingress.kubernetes.io/ssl-redirect":"true"},` +
				`"spec":{"ingressClassName":"nginx","rules":[{"host":"example.com","http":{"paths":[` +
				`{"backend":{"service":{"name":"web","port":{"number":8080}}},"path":"/(.*)",` +
				`"pathType":"ImplementationSpecific"}]}}],"tls":[{"hosts":["example.com"],"secretName":"web-apex-tls"}]}}`,
		}},
		{"gateway-certmanager-aws", []string{
			`HTTPRoute api {"annotations":null,"spec":{"hostnames":["www.example.com"],` +
				`"parentRefs":[{"name":"prod-gateway","namespace":"gateway-system"}],` +
				`"rules":[{"backendRefs":[{"name":"api","port":8080}],` +
				`"filters":[{"type":"URLRewrite","urlRewrite":{"path":{"replacePrefixMatch":"/","type":"ReplacePrefixMatch"}}}],` +
				`"matches":[{"path":{"type":"PathPrefix","value":"/api"}}]}]}}`,
			`HTTPRoute web {"annotations":null,"spec":{"hostnames":["www.example.com"],` +
				`"parentRefs":[{"name":"prod-gateway","namespace":"gateway-system"}],` +
				`"rules":[{"backendRefs":[{"name":"web","port":8080}]}]}}`,
			`HTTPRoute web-apex {"annotations":null,"spec":{"hostnames":["example.com"],` +
				`"parentRefs":[{"name":"prod-gateway","namespace":"gateway-system"}],` +
				`"rules":[{"filters":[{"requestRedirect":{"hostname":"www.example.com","statusCode":301},"type":"RequestRedirect"}]}]}}`,
		}},
	}
	for _, c := range cases {
		t.Run(c.profile, func(t *testing.T) {
			docs, _ := buildExpose(t, app, read(t, "../../examples/cluster-profiles/"+c.profile+".yaml"))
			got := exampleRoutes(t, docs)
			if !slices.Equal(got, c.want) {
				t.Errorf("routes\n got %s\nwant %s", strings.Join(got, "\n     "), strings.Join(c.want, "\n     "))
			}
		})
	}
}

// exampleRoutes is one line for each Ingress and HTTPRoute among docs, with its
// annotations and its whole spec, sorted.
func exampleRoutes(t *testing.T, docs []map[string]any) []string {
	t.Helper()
	var out []string
	for _, d := range docs {
		if d["kind"] != "Ingress" && d["kind"] != "HTTPRoute" {
			continue
		}
		meta, _ := d["metadata"].(map[string]any)
		held, err := json.Marshal(map[string]any{"annotations": meta["annotations"], "spec": d["spec"]})
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, fmt.Sprintf("%v %v %s", d["kind"], meta["name"], held))
	}
	slices.Sort(out)
	return out
}
