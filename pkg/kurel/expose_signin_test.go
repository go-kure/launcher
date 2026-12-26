package kurel

import (
	"reflect"
	"testing"
)

// TestExposeSignIn pins the line that names a path left open beside one that
// asks for a sign-in (go-kure/launcher#2168).
func TestExposeSignIn(t *testing.T) {
	const signedIn = "allowedGroups: [admins]"
	open := func(name string, hosts ...string) string {
		return routeComponent(name, exposeOf(hostsOf(hosts...)+", path: /"+name))
	}
	web := func(props string) string {
		return routeComponent("web", exposeOf(hostsOf(hostA)+", "+props))
	}
	// edge is an ingress component of class with one path of hostA.
	edge := func(name, class, path string) string {
		return ingressObject(name, "ingressClassName: "+class,
			"rules: [{host: "+hostA+", http: {paths: [{path: "+path+", pathType: Prefix, backend: {service: {name: web, port: {number: 8080}}}}]}}]")
	}
	everyHost := func(name, path string) string {
		return ingressObject(name, "ingressClassName: nginx",
			"rules: [{http: {paths: [{path: "+path+", pathType: Prefix, backend: {service: {name: web, port: {number: 8080}}}}]}}]")
	}
	const authURL = `nginx.ingress.kubernetes.io/auth-url: "https://auth.example.com/oauth2/auth"`
	line := func(signed, open string) string {
		return `hostname "a.example.com": component "` + signed + `" asks for a sign-in; open without one: ` + open
	}
	apiOpen := line("web", `"/api" (component "api")`)
	cases := []struct {
		name  string
		app   string
		lines []string
	}{
		{"allowedGroups", routeApp(web(signedIn), open("api", hostA)), []string{apiOpen}},
		{"auth-url", routeApp(web(`annotations: {`+authURL+`}`), open("api", hostA)), []string{apiOpen}},
		{"auth-type", routeApp(web(annotation("nginx.ingress.kubernetes.io/auth-type", "basic")), open("api", hostA)), []string{apiOpen}},
		// ingress-nginx asks for the client certificate on the whole host name.
		{"auth-tls-secret", routeApp(web(annotation("nginx.ingress.kubernetes.io/auth-tls-secret", "default/ca")), open("api", hostA)), nil},
		{"its own open path", routeApp(routeComponent("web",
			exposeOf(hostsOf(hostA)+", path: /admin, name: x, "+signedIn),
			exposeOf(hostsOf(hostA)+", path: /public, name: y"))), nil},
		{"its own open path beside another's", routeApp(routeComponent("web",
			exposeOf(hostsOf(hostA)+", path: /admin, name: x, "+signedIn),
			exposeOf(hostsOf(hostA)+", path: /public, name: y")), open("api", hostA)), []string{apiOpen}},
		{"below a signed exact path", routeApp(routeComponent("web",
			traitOf("ingress", "rules: [{host: "+hostA+", paths: [{path: /api, pathType: Exact}]}], annotations: {"+authURL+"}")),
			open("api", hostA)), []string{line("web", `below "/api" (component "api")`)}},
		{"two open paths", routeApp(web(signedIn), open("zed", hostA), open("api", hostA)),
			[]string{line("web", `"/api" (component "api"), "/zed" (component "zed")`)}},
		{"ingress trait", routeApp(routeComponent("web", exposeOf(hostsOf(hostA))), routeComponent("api",
			traitOf("ingress", "rules: [{host: "+hostA+", paths: [{path: /api}]}], annotations: {"+authURL+"}"))),
			[]string{line("api", `"/" (component "web")`)}},
		{"metadata on the ingress kind", routeApp(annotated(edge("edge", "nginx", "/admin"), authURL), edge("plain", "nginx", "/")),
			[]string{line("edge", `"/" (component "plain")`)}},
		{"every host name", routeApp(annotated(everyHost("edge", "/admin"), authURL), everyHost("plain", "/")),
			[]string{`every hostname: component "edge" asks for a sign-in; open without one: "/" (component "plain")`}},
		{"all sign in", routeApp(web(signedIn), routeComponent("api", exposeOf(hostsOf(hostA)+", path: /api, "+signedIn))), nil},
		{"none signs in", routeApp(web("path: /"), open("api", hostA)), nil},
		{"another host name", routeApp(web(signedIn), open("api", hostB)), nil},
		{"another class", routeApp(annotated(edge("edge", "nginx", "/admin"), authURL), edge("plain", "other", "/")), nil},
		{"a canary", routeApp(web(signedIn), routeComponent("api",
			exposeOf(hostsOf(hostA)+`, annotations: {nginx.ingress.kubernetes.io/canary: "true"}`))), nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, report := buildExpose(t, tc.app, certProfile)
			if got := reportedOf(report, "asks for a sign-in"); !reflect.DeepEqual(got, tc.lines) {
				t.Errorf("lines = %q, want %q", got, tc.lines)
			}
		})
	}
}
