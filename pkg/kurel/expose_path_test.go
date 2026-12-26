package kurel

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// These tests pin `path` on `expose` and the check that no two routes of an
// application claim one address (go-kure/launcher#2168), each on both types of
// class.

// routeComponent is one webservice component with the given traits.
func routeComponent(name string, traits ...string) string {
	out := `    - name: ` + name + `
      type: webservice
      properties: {image: "ghcr.io/example/` + name + `:v1.0.0", port: 8080}
`
	if len(traits) > 0 {
		out += "      traits:\n"
		for _, trait := range traits {
			out += "        - " + trait + "\n"
		}
	}
	return out
}

func routeApp(components ...string) string {
	return `apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: my-app
  namespace: default
spec:
  components:
` + strings.Join(components, "")
}

func traitOf(traitType, props string) string {
	return "{type: " + traitType + ", properties: {" + props + "}}"
}

func exposeOf(props string) string { return traitOf("expose", props) }

var routeProfiles = []struct{ name, profile, kind string }{
	{"ingress", ingressDefault, "Ingress"},
	{"gateway", gatewayDefault, "HTTPRoute"},
}

// pathsOf returns "type value" for each path of the one route of the component
// among docs.
func pathsOf(t *testing.T, docs []map[string]any, kind, name string) []string {
	t.Helper()
	d := docOfKind(docs, kind, name)
	if d == nil {
		t.Fatalf("no %s %q among %d documents", kind, name, len(docs))
	}
	var out []string
	for _, r := range d["spec"].(map[string]any)["rules"].([]any) {
		rule := r.(map[string]any)
		if http, ok := rule["http"].(map[string]any); ok {
			for _, p := range http["paths"].([]any) {
				path := p.(map[string]any)
				out = append(out, fmt.Sprintf("%v %v", path["pathType"], path["path"]))
			}
			continue
		}
		matches, _ := rule["matches"].([]any)
		for _, m := range matches {
			path := m.(map[string]any)["path"].(map[string]any)
			out = append(out, fmt.Sprintf("%v %v", path["type"], path["value"]))
		}
	}
	return out
}

func refusalOf(t *testing.T, app, profile string, want ...string) {
	t.Helper()
	_, _, err := buildPVCDocsWithProfile(t, app, profile)
	if err == nil {
		t.Fatal("built, want a refusal")
	}
	for _, w := range want {
		if !strings.Contains(err.Error(), w) {
			t.Errorf("error %q does not say %s", err, w)
		}
	}
}

// One application, two components, one hostname, no word of either type of
// class in it.
func TestExposePath_Builds(t *testing.T) {
	app := routeApp(
		routeComponent("web", exposeOf("hostnames: [app.example.com]")),
		routeComponent("api", exposeOf("hostnames: [app.example.com], path: /api")),
	)
	for _, p := range routeProfiles {
		t.Run(p.name, func(t *testing.T) {
			docs, _ := buildExpose(t, app, p.profile)
			prefix := "Prefix"
			if p.kind == "HTTPRoute" {
				prefix = "PathPrefix"
			}
			if got, want := pathsOf(t, docs, p.kind, "api"), []string{prefix + " /api"}; !reflect.DeepEqual(got, want) {
				t.Errorf("api paths = %v, want %v", got, want)
			}
			// A route of a Gateway with no path of its own writes no match.
			want := []string{"Prefix /"}
			if p.kind == "HTTPRoute" {
				want = nil
			}
			if got := pathsOf(t, docs, p.kind, "web"); !reflect.DeepEqual(got, want) {
				t.Errorf("web paths = %v, want %v", got, want)
			}
		})
	}
}

func TestExposePath_RootIsNoPath(t *testing.T) {
	for _, p := range routeProfiles {
		t.Run(p.name, func(t *testing.T) {
			plain, _ := buildExpose(t, routeApp(routeComponent("web", exposeOf("hostnames: [app.example.com]"))), p.profile)
			root, _ := buildExpose(t, routeApp(routeComponent("web", exposeOf("hostnames: [app.example.com], path: /"))), p.profile)
			if !reflect.DeepEqual(plain, root) {
				t.Errorf("path / builds %v, want %v", root, plain)
			}
		})
	}
}

func TestExposePath_Refusals(t *testing.T) {
	const host = "hostnames: [app.example.com], "
	const holds = `starts with "/" and holds letters, digits, ".", "_", "-" and "/" only`
	cases := []struct{ name, props, want string }{
		{"no leading slash", host + "path: api", holds},
		{"empty", host + `path: ""`, holds},
		{"not a string", host + "path: 7", "properties.path: expected string"},
		{"pattern", host + `path: "/api/*"`, holds},
		{"escape", host + `path: "/a%20b"`, holds},
		{"query", host + `path: "/a?b=1"`, holds},
		{"fragment", host + `path: "/a#b"`, holds},
		{"space", host + `path: "/a b"`, holds},
		{"tilde", host + `path: "/~a"`, holds},
		{"colon", host + `path: "/a:b"`, holds},
		{"at", host + `path: "/a@b"`, holds},
		{"semicolon", host + `path: "/a;b"`, holds},
		{"comma", host + `path: "/a,b"`, holds},
		{"trailing slash", host + "path: /api/", `write "/api"`},
		{"empty segment", host + "path: //api", `no "//", "." or ".." segment`},
		{"dot segment", host + "path: /a/./b", `no "//", "." or ".." segment`},
		{"dot dot segment", host + "path: /a/..", `no "//", "." or ".." segment`},
		{"too long", host + "path: /" + strings.Repeat("a", 1024), "1024"},
		{"beside rules", host + "path: /api, rules: [{}]", "path and rules are not written together"},
		{"without hostnames", "path: /api", "path needs hostnames"},
	}
	for _, p := range routeProfiles {
		for _, tc := range cases {
			t.Run(p.name+"/"+tc.name, func(t *testing.T) {
				refusalOf(t, routeApp(routeComponent("web", exposeOf(tc.props))), p.profile, `"web"`, tc.want)
			})
		}
	}
}

func TestRouteClaims_Twice(t *testing.T) {
	const host = "hostnames: [app.example.com]"
	const twice = "is claimed twice; give each its own path"
	// An ingress or httproute trait that claims /api, and the kind component
	// that does.
	traitRoute := map[string]string{
		"Ingress":   traitOf("ingress", "rules: [{host: app.example.com, paths: [{path: /api}]}]"),
		"HTTPRoute": traitOf("httproute", "hostnames: [app.example.com], rules: [{matches: [{path: {type: PathPrefix, value: /api}}]}]"),
	}
	const kindIngress = `    - name: edge
      type: ingress
      properties:
        ingressClassName: nginx
        rules:
          - host: app.example.com
            http: {paths: [{path: /api/, pathType: Prefix, backend: {service: {name: web, port: {number: 8080}}}}]}
`
	const kindRoute = `    - name: edge
      type: httproute
      properties:
        parentRefs: [{name: edge, namespace: infra}]
        hostnames: [app.example.com]
        rules: [{matches: [{path: {type: PathPrefix, value: /api/}}], backendRefs: [{name: web, port: 8080}]}]
`
	kind := map[string]string{"Ingress": kindIngress, "HTTPRoute": kindRoute}
	tagged := map[string]string{
		"Ingress":   kindIngress + "      traits:\n        - " + traitOf("metadata", "labels: {team: a}") + "\n",
		"HTTPRoute": kindRoute + "      traits:\n        - " + traitOf("metadata", "labels: {team: a}") + "\n",
	}
	for _, p := range routeProfiles {
		cases := []struct {
			name, app string
			want      []string
		}{
			{"two components", routeApp(
				routeComponent("web", exposeOf(host+", path: /api")),
				routeComponent("api", exposeOf(host+", path: /api")),
			), []string{`components "web" and "api"`, `hostname "app.example.com"`, `path "/api" (prefix)`, twice}},
			{"two components without path", routeApp(
				routeComponent("web", exposeOf(host)),
				routeComponent("api", exposeOf(host+", path: /")),
			), []string{`components "web" and "api"`, `path "/" (prefix)`, twice}},
			{"two exposes of one component", routeApp(
				routeComponent("web", exposeOf(host+", path: /api, name: a"), exposeOf(host+", path: /api, name: b")),
			), []string{`component "web":`, "claimed by two of its routes"}},
			{"expose and route trait", routeApp(
				routeComponent("web", exposeOf(host+", path: /api")),
				routeComponent("api", traitRoute[p.kind]),
			), []string{`components "web" and "api"`, twice}},
			{"expose and kind component", routeApp(
				routeComponent("web", exposeOf(host+", path: /api")), kind[p.kind],
			), []string{`components "web" and "edge"`, twice}},
			{"expose and kind component under metadata", routeApp(
				routeComponent("web", exposeOf(host+", path: /api")), tagged[p.kind],
			), []string{`components "web" and "edge"`, twice}},
		}
		for _, tc := range cases {
			t.Run(p.name+"/"+tc.name, func(t *testing.T) {
				refusalOf(t, tc.app, p.profile, tc.want...)
			})
		}
	}
}

// ingressObject is an ingress component with the given spec lines.
func ingressObject(name string, lines ...string) string {
	out := "    - name: " + name + "\n      type: ingress\n      properties:\n"
	for _, line := range lines {
		out += "        " + line + "\n"
	}
	return out
}

// routeObject is an httproute component with the given spec lines.
func routeObject(name string, lines ...string) string {
	return strings.Replace(ingressObject(name, lines...), "type: ingress", "type: httproute", 1)
}

// annotated puts a metadata trait with annotation on component.
func annotated(component, annotation string) string {
	return component + "      traits:\n        - {type: metadata, properties: {annotations: {" + annotation + "}}}\n"
}

// The check reads an address as the API or the controller does, not as it is
// spelled.
func TestRouteClaims_AsRead(t *testing.T) {
	const parents = "parentRefs: [{name: edge, namespace: infra}]"
	const hostnames = "hostnames: [app.example.com]"
	const backend = "backend: {service: {name: web, port: {number: 8080}}}"
	headers := func(name, list string) string {
		return routeObject(name, parents, hostnames,
			"rules: [{matches: [{headers: ["+list+"]}], backendRefs: [{name: web, port: 8080}]}]")
	}
	defaulted := func(name string) string {
		return routeObject(name, "useDefaultGateways: All", hostnames, "rules: [{backendRefs: [{name: web, port: 8080}]}]")
	}
	catchAll := func(name string) string {
		return ingressObject(name, "ingressClassName: nginx", "defaultBackend: {service: {name: web, port: {number: 8080}}}")
	}
	specific := func(name, path string) string {
		return ingressObject(name, "ingressClassName: nginx",
			"rules: [{host: app.example.com, http: {paths: [{"+path+"pathType: ImplementationSpecific, "+backend+"}]}}]")
	}
	classless := func(name string) string {
		return ingressObject(name, "rules: [{host: app.example.com, http: {paths: [{path: /, pathType: Prefix, "+backend+"}]}}]")
	}
	const class = "kubernetes.io/ingress.class"
	const canary = "nginx.ingress.kubernetes.io/canary"
	const twice = "is claimed twice"

	refused := []struct {
		name, app string
		want      []string
	}{
		{"the canary annotation says nothing on an HTTPRoute", routeApp(
			headers("web", ""), annotated(headers("api", ""), canary+`: "true"`),
		), []string{`components "web" and "api"`, twice}},
		{"the first of two spellings of a header name counts", routeApp(
			headers("web", "{name: X-Team, value: blue}, {name: x-team, value: green}"),
			headers("api", "{name: X-Team, value: blue}"),
		), []string{`header x-team="blue"`, twice}},
		{"two routes on the default Gateways", routeApp(defaulted("web"), defaulted("api")),
			[]string{"default Gateway", twice}},
		{"two default backends", routeApp(catchAll("web"), catchAll("api")),
			[]string{"every hostname", `class "nginx"`, `path "/" (prefix)`, twice}},
		{"a default backend and a rule of every hostname", routeApp(catchAll("web"), ingressObject("api",
			"ingressClassName: nginx", "rules: [{http: {paths: [{path: /, pathType: Prefix, "+backend+"}]}}]")),
			[]string{"every hostname", `path "/" (prefix)`, twice}},
		{"an omitted ImplementationSpecific path is /", routeApp(specific("web", ""), specific("api", "path: /, ")),
			[]string{`path "/" (ImplementationSpecific)`, twice}},
		{"one class in the annotation", routeApp(
			annotated(classless("web"), class+": public"), annotated(classless("api"), class+": public"),
		), []string{`class "public"`, twice}},
	}
	for _, tc := range refused {
		t.Run(tc.name, func(t *testing.T) {
			refusalOf(t, tc.app, gatewayDefault, tc.want...)
		})
	}

	legal := []struct{ name, app string }{
		{"the first spelling of a header name differs", routeApp(
			headers("web", "{name: x-team, value: green}, {name: X-Team, value: blue}"),
			headers("api", "{name: X-Team, value: blue}"),
		)},
		{"two classes in the annotation of a metadata trait", routeApp(
			annotated(classless("web"), class+": public"), annotated(classless("api"), class+": internal"),
		)},
		{"a canary in another spelling of true", routeApp(
			specific("web", "path: /, "), annotated(specific("api", "path: /, "), canary+`: "TRUE"`),
		)},
	}
	for _, tc := range legal {
		t.Run(tc.name, func(t *testing.T) {
			buildExpose(t, tc.app, gatewayDefault)
		})
	}
}

func TestRouteClaims_EveryHostname(t *testing.T) {
	refusalOf(t, routeApp(
		routeComponent("web", exposeOf("rules: [{}]")),
		routeComponent("api", exposeOf("rules: [{}]")),
	), gatewayDefault, `components "web" and "api"`, "every hostname", `Gateway "infra/edge"`)
}

func TestRouteClaims_Apart(t *testing.T) {
	const host = "hostnames: [app.example.com]"
	ingressPath := func(pathType string) string {
		return traitOf("ingress", "rules: [{host: app.example.com, paths: [{path: /api, pathType: "+pathType+"}]}]")
	}
	header := func(value string) string {
		return traitOf("httproute", "hostnames: [app.example.com], rules: [{matches: [{path: {type: PathPrefix, value: /api}, headers: [{name: x-group, value: "+value+"}]}]}]")
	}
	canary := traitOf("ingress", `rules: [{host: app.example.com, paths: [{}]}], annotations: {nginx.ingress.kubernetes.io/canary: "true"}`)
	cases := []struct{ name, profile, a, b string }{
		{"ingress path and rest", ingressDefault, exposeOf(host), exposeOf(host + ", path: /api")},
		{"gateway path and rest", gatewayDefault, exposeOf(host), exposeOf(host + ", path: /api")},
		{"two paths", ingressDefault, exposeOf(host + ", path: /api"), exposeOf(host + ", path: /api2")},
		{"exact beside prefix", ingressDefault, ingressPath("Prefix"), ingressPath("Exact")},
		{"header match", gatewayDefault, header("a"), header("b")},
		{"wildcard beside name", ingressDefault, exposeOf(host), exposeOf(`hostnames: ["*.example.com"]`)},
		{"two classes", ingressDefault, exposeOf(host), exposeOf(host + ", classType: gateway, class: internal")},
		{"canary", ingressDefault, exposeOf(host), canary},
		{"one route listing a path twice", gatewayDefault, exposeOf(host + ", path: /x"), traitOf("httproute", "hostnames: [app.example.com], rules: [{matches: [{}]}, {matches: [{}]}]")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			buildExpose(t, routeApp(routeComponent("web", tc.a), routeComponent("api", tc.b)), tc.profile)
		})
	}
	t.Run("canary under metadata", func(t *testing.T) {
		const edge = `    - name: edge
      type: ingress
      properties:
        ingressClassName: nginx
        rules:
          - host: app.example.com
            http: {paths: [{path: /, pathType: Prefix, backend: {service: {name: web, port: {number: 8080}}}}]}
      traits:
        - {type: metadata, properties: {annotations: {nginx.ingress.kubernetes.io/canary: "true"}}}
`
		buildExpose(t, routeApp(routeComponent("web", exposeOf(host)), edge), ingressDefault)
	})
}
