package kurel

import (
	"fmt"
	"strings"
	"testing"
)

// These tests pin `redirectTo` on `expose` (go-kure/launcher#2168): what it
// builds on a Gateway, what it refuses, and the chains of redirects an
// application may not hold.

// redirectProfile has a public and an internal Gateway, and a public
// IngressClass that `classType` reaches.
const redirectProfile = classProfileHead + `  classes:
    - {name: edge, type: gateway.networking.k8s.io/v1/Gateway, namespace: infra, tls: gateway, default: true,
       serves: [public], hostnames: [example.com, "*.example.com"], trafficFrom: [{namespace: envoy}]}
    - {name: lan, type: gateway.networking.k8s.io/v1/Gateway, namespace: infra, tls: gateway,
       serves: [internal], hostnames: [example.com, "*.example.com"]}
    - {name: nginx, type: networking.k8s.io/v1/IngressClass, serves: [public],
       hostnames: [example.com, "*.example.com"], trafficFrom: [{namespace: ingress-nginx}]}
`

// portless is a worker, which has no port and no Service.
func portless(name string, traits ...string) string {
	out := strings.Replace(routeComponent(name, traits...), ", port: 8080", "", 1)
	return strings.Replace(out, "type: webservice", "type: worker", 1)
}

func wantRedirectRoute(t *testing.T, app, name, want string) string {
	t.Helper()
	docs, warnings := buildExpose(t, app, redirectProfile)
	d := docOfKind(docs, "HTTPRoute", name)
	if d == nil {
		t.Fatalf("no HTTPRoute %q among %d documents", name, len(docs))
	}
	if got := fmt.Sprint(d["spec"]); got != want {
		t.Errorf("spec of %q\n got %s\nwant %s", name, got, want)
	}
	return warnings
}

func TestExposeRedirect_Host(t *testing.T) {
	const want = "map[hostnames:[example.com] parentRefs:[map[name:edge namespace:infra]] " +
		"rules:[map[filters:[map[requestRedirect:map[hostname:www.example.com statusCode:301] type:RequestRedirect]]]]]"
	apex := exposeOf("name: apex, class: public, hostnames: [example.com], redirectTo: www.example.com")

	t.Run("beside the route that serves", func(t *testing.T) {
		app := routeApp(routeComponent("web", exposeOf("class: public, hostnames: [www.example.com]"), apex))
		wantRedirectRoute(t, app, "web-apex", want)
	})
	t.Run("alone, on a component with no Service", func(t *testing.T) {
		app := routeApp(portless("web", apex))
		warnings := wantRedirectRoute(t, app, "web-apex", want)
		docs, _ := buildExpose(t, app, redirectProfile)
		if d := docOfKind(docs, "Service", ""); d != nil {
			t.Errorf("a Service is built: %v", d)
		}
		if all := fmt.Sprint(docs); strings.Contains(all, "envoy") {
			t.Errorf("a redirect opens the component to the class's traffic source: %s", all)
		}
		if strings.Contains(warnings, "trafficFrom") {
			t.Errorf("warnings speak of a traffic source: %s", warnings)
		}
	})
	t.Run("on a class with no trafficFrom", func(t *testing.T) {
		app := routeApp(portless("web", exposeOf("class: internal, hostnames: [example.com], redirectTo: www.example.com")))
		if _, warnings := buildExpose(t, app, redirectProfile); strings.Contains(warnings, "trafficFrom") {
			t.Errorf("warnings speak of a traffic source: %s", warnings)
		}
	})
	t.Run("to a host name the class does not take", func(t *testing.T) {
		app := routeApp(portless("web", exposeOf("hostnames: [example.com], redirectTo: www.example.org")))
		buildExpose(t, app, redirectProfile)
	})
}

func TestExposeRedirect_Path(t *testing.T) {
	const want = "map[hostnames:[www.example.com] parentRefs:[map[name:edge namespace:infra]] " +
		"rules:[map[filters:[map[requestRedirect:map[path:map[replaceFullPath:/new type:ReplaceFullPath] statusCode:301] type:RequestRedirect]] " +
		"matches:[map[path:map[type:PathPrefix value:/old]]]]]]"
	app := routeApp(routeComponent("web",
		exposeOf("hostnames: [www.example.com]"),
		exposeOf("name: old, hostnames: [www.example.com], path: /old, redirectTo: /new")))
	wantRedirectRoute(t, app, "web-old", want)
}

func TestExposeRedirect_Accepted(t *testing.T) {
	const host = "hostnames: [www.example.com], "
	cases := []struct{ name, props string }{
		{"a longer name is not below", host + "path: /old, redirectTo: /older"},
		{"the root", host + "path: /old, redirectTo: /"},
		{"a slash at the end", host + "path: /old, redirectTo: /new/"},
		{"null is absent", host + "redirectTo: null"},
		{"a wildcard that does not cover the target", `hostnames: ["*.example.com"], redirectTo: www.example.org`},
		{"a wildcard does not cover its own domain", `hostnames: ["*.example.com"], redirectTo: example.com`},
		{"a last label that only starts with a digit", host + "redirectTo: site.3com"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			buildExpose(t, routeApp(routeComponent("web", exposeOf(tc.props))), redirectProfile)
		})
	}
}

func TestExposeRedirect_Refusals(t *testing.T) {
	const host = "hostnames: [example.com], "
	const to = "redirectTo: www.example.com"
	const form = `write a path that starts with "/", or a full host name`
	cases := []struct{ name, props, want string }{
		{"empty", host + `redirectTo: ""`, form},
		{"url", host + `redirectTo: "https://www.example.com"`, form},
		{"wildcard", host + `redirectTo: "*.example.com"`, form},
		{"port", host + `redirectTo: "www.example.com:8443"`, form},
		{"with a path", host + `redirectTo: www.example.com/a`, form},
		{"upper case", host + `redirectTo: WWW.example.com`, form},
		{"one label", host + `redirectTo: new`, form},
		{"address", host + `redirectTo: 192.0.2.1`, form},
		{"short address", host + `redirectTo: "127.1"`, form},
		{"hexadecimal address", host + `redirectTo: 10.0.0.0x1`, form},
		{"an empty hexadecimal number", host + `redirectTo: host.0x`, form},
		{"not a string", host + "redirectTo: 7", "properties.redirectTo: expected string"},
		{"path with a query", host + `path: /old, redirectTo: "/new?a=1"`, `redirectTo "/new?a=1": a path starts with "/"`},
		{"two slashes", host + "path: /old, redirectTo: //www.example.com", `no "//", "." or ".." segment`},
		{"beside rules", host + to + ", rules: [{}]", "redirectTo and rules are not written together: on a Gateway class write a RequestRedirect filter and `backendRefs: []`"},
		{"beside groups", host + to + ", allowedGroups: [a]", "asks for no sign-in: leave allowedGroups out"},
		{"beside servicePort", host + to + ", servicePort: 80", "leave servicePort out"},
		{"beside serviceName", host + to + ", serviceName: web", "leave serviceName out"},
		{"without hostnames", to, "redirectTo needs hostnames"},
		{"a path from every path", host + "redirectTo: /new", `takes every path, "/new" too, so it redirects to itself`},
		{"a path from the root", host + "path: /, redirectTo: /new", "takes every path"},
		{"itself", host + "path: /old, redirectTo: /old", `at or below path "/old"`},
		{"itself with a slash", host + "path: /old, redirectTo: /old/", `at or below path "/old"`},
		{"below", host + "path: /old, redirectTo: /old/x", `at or below path "/old"`},
		{"own host name", host + "redirectTo: example.com", "is one of hostnames, so it redirects to itself"},
		{"covered by a wildcard", `hostnames: ["*.example.com"], ` + to, `is covered by "*.example.com" of hostnames`},
		{"covered two labels down", `hostnames: ["*.example.com"], redirectTo: a.b.example.com`, `is covered by "*.example.com"`},
		{"on an IngressClass with no controller", host + to + ", class: public, classType: ingress", `the class "nginx" names no controller that launcher can redirect with`},
		{"the reserved property", host + "platformRedirect: x.example.com", `unsupported field "platformRedirect"`},
		{"stripPath", host + to + ", stripPath: true", "stripPath"},
		{"a slash past the longest path", host + `path: /old, redirectTo: "/` + strings.Repeat("a", 1023) + `/"`, "1025 characters long"},
		{"a label past 63 characters", host + "redirectTo: " + strings.Repeat("a", 64) + ".example.com", form},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			refusalOf(t, routeApp(routeComponent("web", exposeOf(tc.props))), redirectProfile, `"web"`, tc.want)
		})
	}
}

func TestExposeRedirect_ReservedOnTheRoutes(t *testing.T) {
	for _, trait := range []string{
		traitOf("httproute", "hostnames: [example.com], rules: [{}], platformRedirect: www.example.com"),
		traitOf("ingress", "rules: [{host: example.com}], platformRedirect: www.example.com"),
	} {
		refusalOf(t, routeApp(routeComponent("web", trait)), redirectProfile, "platformRedirect")
	}
}

// redirect is an expose trait that sends from on to to, with the trait's name.
func redirect(name, from, to string, more ...string) string {
	props := "name: " + name + ", hostnames: [" + from + "], redirectTo: " + to
	for _, m := range more {
		props += ", " + m
	}
	return exposeOf(props)
}

func TestExposeRedirect_Chains(t *testing.T) {
	const a, b, c = "a.example.com", "b.example.com", "c.example.com"
	refused := []struct {
		name string
		app  string
		want string
	}{
		{"two hosts",
			routeApp(routeComponent("web", redirect("x", a, b)), routeComponent("api", redirect("y", b, c))),
			`components "web" and "api": "web" writes redirectTo "b.example.com", which is redirected again; change one of the two so that no request is redirected twice`},
		{"one component",
			routeApp(routeComponent("web", redirect("x", a, b), redirect("y", b, c))),
			`component "web": one of its routes writes redirectTo "b.example.com", which another of them redirects again`},
		{"back and forth on a path",
			routeApp(routeComponent("web", redirect("x", a, b)), routeComponent("api", redirect("y", b, a, "path: /x"))),
			"which is redirected again"},
		{"two paths",
			routeApp(routeComponent("web", redirect("x", a, "/mid", "path: /old")), routeComponent("api", redirect("y", a, "/new", "path: /mid"))),
			`"web" writes redirectTo "/mid", which is redirected again`},
		{"a path below a redirected one",
			routeApp(routeComponent("web", redirect("x", a, "/mid/x", "path: /old")), routeComponent("api", redirect("y", a, "/new", "path: /mid"))),
			`"web" writes redirectTo "/mid/x", which is redirected again`},
		{"beside the route of the same address",
			routeApp(routeComponent("web", redirect("x", a, b)), routeComponent("api", exposeOf("hostnames: ["+a+"]"))),
			"is claimed twice"},
		{"a redirected path below the one a host is sent to",
			routeApp(routeComponent("web", redirect("x", a, b)), routeComponent("api",
				exposeOf("hostnames: ["+b+"]"), redirect("y", b, c, "path: /x"))),
			"which is redirected again"},
		{"a longer path that serves only with a header",
			routeApp(
				routeComponent("web", redirect("x", a, "/mid/page", "path: /old"), redirect("y", a, "/new", "path: /mid")),
				routeComponent("api", exposeOf("hostnames: ["+a+"], rules: [{matches: [{path: {type: PathPrefix, value: /mid/page}, headers: [{name: x, value: y}]}]}]"))),
			"which another of them redirects again"},
		{"an exact route serves the path and not those below it",
			routeApp(
				routeComponent("web", redirect("x", a, b, "path: /x")),
				routeComponent("api", redirect("y", b, c),
					exposeOf("hostnames: ["+b+"], rules: [{matches: [{path: {type: Exact, value: /x}}]}]"))),
			"which is redirected again"},
	}
	for _, tc := range refused {
		t.Run(tc.name, func(t *testing.T) {
			refusalOf(t, tc.app, redirectProfile, tc.want)
		})
	}

	legal := []struct{ name, app string }{
		{"each class its own way", routeApp(
			routeComponent("web", redirect("x", "old.example.com", "www.example.com", "class: public")),
			routeComponent("api", redirect("y", "www.example.com", "intra.example.org", "class: internal")))},
		{"paths that do not meet", routeApp(
			routeComponent("web", redirect("x", "api.example.com", "docs.example.com", "path: /docs")),
			routeComponent("api", redirect("y", "docs.example.com", "api.example.com", "path: /api")))},
		{"a longer name is another path", routeApp(
			routeComponent("web", redirect("x", a, b, "path: /ab")),
			routeComponent("api", redirect("y", b, a, "path: /a")))},
		{"a host, then a path of it", routeApp(
			routeComponent("web", redirect("x", "example.com", "www.example.com")),
			routeComponent("api", redirect("y", "www.example.com", "/new", "path: /old")))},
		// The longest path answers, so a route that serves one takes the request.
		{"a path served below a redirected one", routeApp(
			routeComponent("web", redirect("x", a, "/mid/page", "path: /old"), redirect("y", a, "/new", "path: /mid")),
			routeComponent("api", exposeOf("hostnames: ["+a+"], path: /mid/page")))},
		{"a path served on the host sent to", routeApp(
			routeComponent("web", redirect("x", a, b, "path: /x")),
			routeComponent("api", redirect("y", b, c), exposeOf("hostnames: ["+b+"], path: /x")))},
		{"a path served on the host that is redirected", routeApp(
			routeComponent("web", redirect("x", a, b), exposeOf("hostnames: ["+a+"], path: /api")),
			routeComponent("api", redirect("y", b, c, "path: /api")))},
	}
	for _, tc := range legal {
		t.Run(tc.name, func(t *testing.T) {
			buildExpose(t, tc.app, redirectProfile)
		})
	}
}

// A route of a Gateway, redirecting or not, moves no line of the report of
// paths that are open without a sign-in.
func TestExposeRedirect_SignInReport(t *testing.T) {
	const host = "hostnames: [app.example.com]"
	signed := routeComponent("web", exposeOf(host+", class: public, classType: ingress, path: /admin, allowedGroups: [a]"))
	open := routeComponent("api", exposeOf(host+", class: public, classType: ingress"))
	profile := strings.Replace(redirectProfile, "trafficFrom: [{namespace: ingress-nginx}]}",
		"trafficFrom: [{namespace: ingress-nginx}], controller: ingress-nginx,\n       auth: {url: \"https://auth.example.com/oauth2/auth\", signinURL: \"https://auth.example.com/oauth2/start\"}}", 1)
	moved := routeComponent("old", redirect("moved", "app.example.com", "www.example.com", "path: /old"))

	report := func(app string) string {
		t.Helper()
		_, warnings := buildExpose(t, app, profile)
		var lines []string
		for _, line := range strings.Split(warnings, "\n") {
			if strings.Contains(line, "open without one") {
				lines = append(lines, line)
			}
		}
		return strings.Join(lines, "\n")
	}
	without := report(routeApp(signed, open))
	if without == "" {
		t.Fatal("the control has no report line")
	}
	if with := report(routeApp(signed, open, moved)); with != without {
		t.Errorf("report with the redirect:\n%s\nwithout:\n%s", with, without)
	}
}
