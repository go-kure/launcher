package kurel

import (
	"fmt"
	"strings"
	"testing"
)

// These tests pin `redirectTo` on `expose` on an ingress-nginx class
// (go-kure/launcher#2168): the Ingress it builds, what it refuses, and what
// another route may still take beside it.

// nginxRedirectProfile has an ingress-nginx class, the default, one that names no
// controller, and an issuer for example.com.
const nginxRedirectProfile = classProfileHead + `  classes:
    - {name: nginx, type: networking.k8s.io/v1/IngressClass, controller: ingress-nginx, default: true, serves: [public],
       hostnames: [example.com, "*.example.com"], trafficFrom: [{namespace: ingress-nginx}]}
    - {name: other, type: networking.k8s.io/v1/IngressClass, serves: [internal], hostnames: [example.com, "*.example.com"]}
    - {name: letsencrypt, type: cert-manager.io/v1/ClusterIssuer, default: true, serves: [public], zones: [example.com]}
`

// wantRedirectIngress holds the Ingress called name to its annotations and spec.
// A key of annotations with no "/" is one of ingress-nginx.
func wantRedirectIngress(t *testing.T, app, profile, name string, annotations map[string]string, spec string) string {
	t.Helper()
	docs, warnings := buildExpose(t, app, profile)
	d := docOfKind(docs, "Ingress", name)
	if d == nil {
		t.Fatalf("no Ingress %q among %d documents", name, len(docs))
	}
	got, _ := d["metadata"].(map[string]any)["annotations"].(map[string]any)
	full := map[string]string{}
	for key, value := range annotations {
		if !strings.Contains(key, "/") {
			key = "nginx.ingress.kubernetes.io/" + key
		}
		full[key] = value
	}
	wantAnnotations(t, got, full)
	if got := fmt.Sprint(d["spec"]); got != spec {
		t.Errorf("spec of %q\n got %s\nwant %s", name, got, spec)
	}
	return warnings
}

func ingressSpec(host, path, pathType, service string, port int, secret string) string {
	tls := ""
	if secret != "" {
		tls = " tls:[map[hosts:[" + host + "] secretName:" + secret + "]]"
	}
	return fmt.Sprintf("map[ingressClassName:nginx rules:[map[host:%s http:map[paths:[map[backend:map[service:map[name:%s port:map[number:%d]]] path:%s pathType:%s]]]]]%s]",
		host, service, port, path, pathType, tls)
}

func TestExposeRedirectIngress_Host(t *testing.T) {
	const report = `the IngressClass "nginx" redirects host name "example.com" with a pattern`
	apex := exposeOf("name: apex, class: public, hostnames: [example.com], redirectTo: www.example.com")
	annotations := map[string]string{
		"cert-manager.io/cluster-issuer": "letsencrypt",
		"rewrite-target":                 "https://www.example.com/$1",
		"ssl-redirect":                   "true",
		"force-ssl-redirect":             "true",
	}

	t.Run("beside the route that serves", func(t *testing.T) {
		app := routeApp(routeComponent("web", exposeOf("hostnames: [www.example.com]"), apex))
		warnings := wantRedirectIngress(t, app, nginxRedirectProfile, "web-apex", annotations,
			ingressSpec("example.com", "/(.*)", "ImplementationSpecific", "web", 8080, "web-apex-tls"))
		if !strings.Contains(warnings, report) {
			t.Errorf("warnings do not say that the hostname is read as patterns: %s", warnings)
		}
	})
	t.Run("alone, on a component with no Service", func(t *testing.T) {
		app := routeApp(portless("web", apex))
		wantRedirectIngress(t, app, nginxRedirectProfile, "web-apex", annotations,
			ingressSpec("example.com", "/(.*)", "ImplementationSpecific", "web", 80, "web-apex-tls"))
		docs, warnings := buildExpose(t, app, nginxRedirectProfile)
		if d := docOfKind(docs, "Service", ""); d != nil {
			t.Errorf("a Service is built: %v", d)
		}
		if d := docOfKind(docs, "NetworkPolicy", ""); d != nil && strings.Contains(fmt.Sprint(d), "ingress-nginx") {
			t.Errorf("a redirect opens the component to the controller: %v", d)
		}
		if strings.Contains(warnings, "trafficFrom") {
			t.Errorf("warnings speak of a traffic source: %s", warnings)
		}
	})
	t.Run("on a component whose name can be no Service's", func(t *testing.T) {
		app := routeApp(portless("1web", apex))
		wantRedirectIngress(t, app, nginxRedirectProfile, "1web-apex", annotations,
			ingressSpec("example.com", "/(.*)", "ImplementationSpecific", "redirect-backend", 80, "1web-apex-tls"))
	})
	t.Run("httpsRedirect off keeps the scheme", func(t *testing.T) {
		app := routeApp(routeComponent("web",
			exposeOf("name: apex, hostnames: [example.com], redirectTo: www.example.com, httpsRedirect: false")))
		docs, _ := buildExpose(t, app, nginxRedirectProfile)
		_, got := ingressOf(t, docs)
		if target := got["nginx.ingress.kubernetes.io/rewrite-target"]; target != "$scheme://www.example.com/$1" {
			t.Errorf("rewrite-target = %v", target)
		}
	})
	t.Run("without an issuer keeps the scheme", func(t *testing.T) {
		app := routeApp(portless("web", apex))
		profile := strings.Replace(nginxRedirectProfile,
			"    - {name: letsencrypt, type: cert-manager.io/v1/ClusterIssuer, default: true, serves: [public], zones: [example.com]}\n", "", 1)
		wantRedirectIngress(t, app, profile, "web-apex",
			map[string]string{"rewrite-target": "$scheme://www.example.com/$1"},
			ingressSpec("example.com", "/(.*)", "ImplementationSpecific", "web", 80, ""))
	})
}

func TestExposeRedirectIngress_Path(t *testing.T) {
	old := exposeOf("name: old, hostnames: [www.example.com], path: /old, redirectTo: /new")
	app := routeApp(routeComponent("web", exposeOf("hostnames: [www.example.com]"), old))
	// The Ingress of the hostname asks for the one certificate.
	warnings := wantRedirectIngress(t, app, nginxRedirectProfile, "web-old", map[string]string{
		"permanent-redirect": "https://www.example.com/new",
		"ssl-redirect":       "true",
		"force-ssl-redirect": "true",
	}, ingressSpec("www.example.com", "/old", "Prefix", "web", 8080, "web-tls"))
	if strings.Contains(warnings, "with a pattern") {
		t.Errorf("a path redirect is no pattern: %s", warnings)
	}

	t.Run("without an issuer", func(t *testing.T) {
		profile := strings.Replace(nginxRedirectProfile,
			"    - {name: letsencrypt, type: cert-manager.io/v1/ClusterIssuer, default: true, serves: [public], zones: [example.com]}\n", "", 1)
		wantRedirectIngress(t, routeApp(portless("web", old)), profile, "web-old",
			map[string]string{"permanent-redirect": "http://www.example.com/new"},
			ingressSpec("www.example.com", "/old", "Prefix", "web", 80, ""))
	})
}

func TestExposeRedirectIngress_Refusals(t *testing.T) {
	const host = "hostnames: [example.com], "
	const to = "redirectTo: www.example.com"
	cases := []struct{ name, props, want string }{
		{"a class with no controller", "class: internal, " + host + to,
			`the class "other" names no controller that launcher can redirect with; state controller: ingress-nginx on the IngressClass under spec.classes`},
		{"a host name redirect with a path", host + "path: /old, " + to, "takes the whole host name: leave path out"},
		{"a path redirect of two host names", "hostnames: [example.com, www.example.com], path: /old, redirectTo: /new",
			"takes one host name: write one expose trait for each"},
		{"a path redirect of a wildcard", `hostnames: ["*.example.com"], path: /old, redirectTo: /new`,
			`write a full host name, not "*.example.com"`},
		{"covered by a wildcard", `hostnames: ["*.example.com"], ` + to, `is covered by "*.example.com" of hostnames`},
		{"another annotation value", host + to + `, annotations: {nginx.ingress.kubernetes.io/rewrite-target: "/x"}`,
			"platform-managed by the expose trait"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			refusalOf(t, routeApp(routeComponent("web", exposeOf(tc.props))), nginxRedirectProfile, `"web"`, tc.want)
		})
	}
}

// A wildcard of an Ingress takes one label below its domain, one of a Gateway
// any number.
func TestExposeRedirectIngress_WildcardTakesOneLabel(t *testing.T) {
	buildExpose(t, routeApp(routeComponent("web",
		exposeOf(`hostnames: ["*.example.com"], redirectTo: a.b.example.com`))), nginxRedirectProfile)
}

func TestExposeRedirectIngress_BesideOtherRoutes(t *testing.T) {
	const a, b, c = "a.example.com", "b.example.com", "c.example.com"
	refused := []struct{ name, app, want string }{
		{"a path of a redirected host name",
			routeApp(routeComponent("web", redirect("x", a, b)), routeComponent("api", exposeOf("hostnames: ["+a+"], path: /api"))),
			`components "web" and "api": hostname "a.example.com", class "nginx", is redirected as a whole, so no other route takes a path of it`},
		{"written first",
			routeApp(routeComponent("api", exposeOf("hostnames: ["+a+"], path: /api")), routeComponent("web", redirect("x", a, b))),
			`is redirected as a whole`},
		{"a path redirect beside it",
			routeApp(routeComponent("web", redirect("x", a, b), redirect("y", a, "/new", "path: /old"))),
			`component "web": hostname "a.example.com", class "nginx", is redirected as a whole by one of its routes`},
		{"the route of its root",
			routeApp(routeComponent("web", redirect("x", a, b)), routeComponent("api", exposeOf("hostnames: ["+a+"]"))),
			"is redirected as a whole"},
		{"two hosts in a chain",
			routeApp(routeComponent("web", redirect("x", a, b)), routeComponent("api", redirect("y", b, c))),
			`"web" writes redirectTo "b.example.com", which is redirected again`},
		{"two paths in a chain",
			routeApp(routeComponent("web", redirect("x", a, "/mid", "path: /old")), routeComponent("api", redirect("y", a, "/new", "path: /mid"))),
			`"web" writes redirectTo "/mid", which is redirected again`},
	}
	for _, tc := range refused {
		t.Run(tc.name, func(t *testing.T) {
			refusalOf(t, tc.app, nginxRedirectProfile, tc.want)
		})
	}

	legal := []struct{ name, app string }{
		{"the host sent to serves", routeApp(
			routeComponent("web", redirect("x", "example.com", "www.example.com")),
			routeComponent("api", exposeOf("hostnames: [www.example.com]")))},
		{"a host, then a path of it", routeApp(
			routeComponent("web", redirect("x", "example.com", "www.example.com")),
			routeComponent("api", redirect("y", "www.example.com", "/new", "path: /old")))},
		// A full host name is taken before a wildcard of its domain.
		{"a name below a redirected wildcard", routeApp(
			routeComponent("web", redirect("x", `"*.example.com"`, "www.example.org")),
			routeComponent("api", exposeOf("hostnames: ["+a+"]")))},
	}
	for _, tc := range legal {
		t.Run(tc.name, func(t *testing.T) {
			buildExpose(t, tc.app, nginxRedirectProfile)
		})
	}
}

// A redirect serves nothing, so it is no path open without a sign-in.
func TestExposeRedirectIngress_SignInReport(t *testing.T) {
	const host = "hostnames: [app.example.com]"
	profile := strings.Replace(nginxRedirectProfile, "trafficFrom: [{namespace: ingress-nginx}]}",
		"trafficFrom: [{namespace: ingress-nginx}],\n       auth: {url: \"https://auth.example.com/oauth2/auth\", signinURL: \"https://auth.example.com/oauth2/start\"}}", 1)
	signed := routeComponent("web", exposeOf(host+", path: /admin, allowedGroups: [a]"))
	moved := routeComponent("old", redirect("moved", "app.example.com", "/new", "path: /old"))
	_, warnings := buildExpose(t, routeApp(signed, moved), profile)
	if strings.Contains(warnings, "open without one") {
		t.Errorf("a redirect is reported as an open path: %s", warnings)
	}
}
