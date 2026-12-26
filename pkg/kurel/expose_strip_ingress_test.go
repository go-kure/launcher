package kurel

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// These tests pin `stripPath` on an ingress-nginx class (go-kure/launcher#2168):
// the Ingress takes the path as a pattern and rewrites what it captures, and
// every other path of the host name is written as a pattern too, so that it
// takes the requests it took before.

const (
	wwwHost = "hostnames: [www.example.com]"
	nginxNS = "nginx.ingress.kubernetes.io/"
)

// patternReport is the line a stripped host name gets.
const patternReport = `component "api": the IngressClass "nginx" strips "/api" with a pattern, so ingress-nginx reads every path ` +
	`of host name "www.example.com" as a pattern: upper and lower case then match alike, also in the routes of ` +
	`another application on that host name`

// stripAPI is api, which takes /api of www.example.com and has it cut off.
var stripAPI = routeComponent("api", exposeOf(wwwHost+", path: /api, stripPath: true"))

// routeOnWWW is a component with an ingress trait that writes paths for
// www.example.com, and more properties beside them.
func routeOnWWW(name, paths string, more ...string) string {
	props := "rules: [{host: www.example.com, paths: [" + paths + "]}]"
	for _, m := range more {
		props += ", " + m
	}
	return routeComponent(name, traitOf("ingress", props))
}

// kindIngress is an ingress component of class that sends path of
// www.example.com to the Service api.
func kindIngress(name, class, path, pathType string) string {
	if pathType != "" {
		pathType = ", pathType: " + pathType
	}
	return ingressObject(name, "ingressClassName: "+class,
		"rules: [{host: www.example.com, http: {paths: [{path: "+path+pathType+
			", backend: {service: {name: api, port: {number: 8080}}}}]}}]")
}

// wantPaths holds the Ingress called name to its "pathType path" pairs.
func wantPaths(t *testing.T, docs []map[string]any, name string, want ...string) {
	t.Helper()
	if got := pathsOf(t, docs, "Ingress", name); !reflect.DeepEqual(got, want) {
		t.Errorf("paths of Ingress %q = %v, want %v", name, got, want)
	}
}

// annotationsOf returns the annotations of the Ingress called name.
func annotationsOf(t *testing.T, docs []map[string]any, name string) map[string]any {
	t.Helper()
	d := docOfKind(docs, "Ingress", name)
	if d == nil {
		t.Fatalf("no Ingress %q among %d documents", name, len(docs))
	}
	annotations, _ := d["metadata"].(map[string]any)["annotations"].(map[string]any)
	return annotations
}

func TestExposeStripIngress_Documents(t *testing.T) {
	plain, plainReport := buildExpose(t, stripApp(""), nginxRedirectProfile)
	stripped, report := buildExpose(t, stripApp(", stripPath: true"), nginxRedirectProfile)

	wantPaths(t, stripped, "api", "ImplementationSpecific /api(/|$)(.*)")
	wantPaths(t, stripped, "web", "Prefix /")
	want := map[string]any{}
	for key, value := range annotationsOf(t, plain, "api") {
		want[key] = value
	}
	want[nginxNS+"rewrite-target"] = "/$2"
	if got := annotationsOf(t, stripped, "api"); !reflect.DeepEqual(got, want) {
		t.Errorf("annotations of api = %v, want %v", got, want)
	}

	// Nothing else differs: the other Ingress, the certificate's Secret and the
	// network rules read the address as written.
	if len(stripped) != len(plain) {
		t.Fatalf("%d documents, want the %d of the application without stripPath", len(stripped), len(plain))
	}
	for i := range stripped {
		if d := docOfKind(stripped[i:i+1], "Ingress", "api"); d != nil {
			before := docOfKind(plain[i:i+1], "Ingress", "api")
			if before == nil {
				t.Fatalf("document %d is the Ingress of api in one build alone", i)
			}
			if got, want := fmt.Sprint(d["spec"].(map[string]any)["tls"]), fmt.Sprint(before["spec"].(map[string]any)["tls"]); got != want {
				t.Errorf("tls of api = %s, want %s", got, want)
			}
			continue
		}
		if !reflect.DeepEqual(stripped[i], plain[i]) {
			t.Errorf("stripPath changed %v", stripped[i])
		}
	}

	if got := strings.Count(report, patternReport); got != 1 {
		t.Errorf("the report says %d times that the host name is read as patterns, want once: %s", got, report)
	}
	if strings.Contains(plainReport, "with a pattern") {
		t.Errorf("an application without stripPath reports patterns: %s", plainReport)
	}
}

func TestExposeStripIngress_OtherPaths(t *testing.T) {
	app := routeApp(stripAPI,
		routeComponent("web", exposeOf(wwwHost)),
		routeComponent("v2", exposeOf(wwwHost+", path: /api/v2")),
		routeOnWWW("health", "{path: /api/health, pathType: Exact}"),
		routeOnWWW("admin", "{path: /admin}"),
		routeOnWWW("dotted", "{path: /v1.2}"),
	)
	docs, _ := buildExpose(t, app, nginxRedirectProfile)
	wantPaths(t, docs, "web", "Prefix /")
	wantPaths(t, docs, "v2", "ImplementationSpecific /api/v2(/|$)(.*)")
	wantPaths(t, docs, "health-ingress", "ImplementationSpecific /api/health(?:$)(?:$)")
	wantPaths(t, docs, "admin-ingress", "ImplementationSpecific /admin(/|$)(.*)")
	wantPaths(t, docs, "dotted-ingress", `ImplementationSpecific /v1\.2(/|$)(.*)`)
	for _, name := range []string{"web", "v2", "health-ingress", "admin-ingress", "dotted-ingress"} {
		if got := annotationsOf(t, docs, name)[nginxNS+"rewrite-target"]; got != nil {
			t.Errorf("Ingress %q rewrites to %v, want no rewrite", name, got)
		}
	}
}

func TestExposeStripIngress_TwoRoutes(t *testing.T) {
	app := routeApp(stripAPI,
		routeComponent("v2", exposeOf(wwwHost+", path: /api/v2, stripPath: true")),
	)
	docs, report := buildExpose(t, app, nginxRedirectProfile)
	wantPaths(t, docs, "api", "ImplementationSpecific /api(/|$)(.*)")
	wantPaths(t, docs, "v2", "ImplementationSpecific /api/v2(/|$)(.*)")
	for _, name := range []string{"api", "v2"} {
		if got := annotationsOf(t, docs, name)[nginxNS+"rewrite-target"]; got != "/$2" {
			t.Errorf("Ingress %q rewrites to %v, want /$2", name, got)
		}
	}
	if got := strings.Count(report, `of host name "www.example.com" as a pattern`); got != 1 {
		t.Errorf("the host name is reported %d times, want once: %s", got, report)
	}
}

func TestExposeStripIngress_Written(t *testing.T) {
	t.Run("a canary of another component", func(t *testing.T) {
		app := routeApp(stripAPI, routeOnWWW("next", "{path: /api}", `annotations: {`+nginxNS+`canary: "true"}`))
		docs, _ := buildExpose(t, app, nginxRedirectProfile)
		wantPaths(t, docs, "next-ingress", "ImplementationSpecific /api(/|$)(.*)")
	})
	t.Run("the ingress component", func(t *testing.T) {
		app := routeApp(stripAPI,
			kindIngress("raw", "nginx", "/raw", "Prefix"),
			kindIngress("one", "nginx", "/one", "Exact"),
		)
		docs, _ := buildExpose(t, app, nginxRedirectProfile)
		wantPaths(t, docs, "raw", "ImplementationSpecific /raw(/|$)(.*)")
		wantPaths(t, docs, "one", "ImplementationSpecific /one(?:$)(?:$)")
	})
	t.Run("a path redirect beside", func(t *testing.T) {
		app := routeApp(stripAPI, routeComponent("web",
			exposeOf("name: old, "+wwwHost+", path: /old, redirectTo: /new")))
		docs, _ := buildExpose(t, app, nginxRedirectProfile)
		wantPaths(t, docs, "web-old", "ImplementationSpecific /old(/|$)(.*)")
		if got := annotationsOf(t, docs, "web-old")[nginxNS+"permanent-redirect"]; got != "https://www.example.com/new" {
			t.Errorf("permanent-redirect = %v", got)
		}
	})
	t.Run("a sign-in", func(t *testing.T) {
		const profile = classProfileHead + `  classes:
    - {name: nginx, type: networking.k8s.io/v1/IngressClass, controller: ingress-nginx, default: true, serves: [public],
       hostnames: ["*.example.com"], trafficFrom: [{namespace: ingress-nginx}],
       auth: {url: "https://auth.example.com/oauth2/auth", signinURL: "https://auth.example.com/oauth2/start"}}
`
		docs, _ := buildExpose(t, stripApp(", stripPath: true, allowedGroups: [staff]"), profile)
		wantPaths(t, docs, "api", "ImplementationSpecific /api(/|$)(.*)")
		got := annotationsOf(t, docs, "api")
		if got[nginxNS+"rewrite-target"] != "/$2" || got[nginxNS+"auth-url"] == nil {
			t.Errorf("annotations of api = %v, want the rewrite and the sign-in", got)
		}
	})
}

// A host name, or a class, on which no route strips keeps its paths.
func TestExposeStripIngress_Untouched(t *testing.T) {
	app := routeApp(stripAPI,
		routeComponent("web", exposeOf("hostnames: [other.example.com], path: /api")),
		routeComponent("lan", traitOf("ingress", "class: internal, rules: [{host: www.example.com, paths: [{path: /lan}]}]")),
		kindIngress("raw", "other", "/raw", "ImplementationSpecific"),
	)
	docs, _ := buildExpose(t, app, nginxRedirectProfile)
	wantPaths(t, docs, "web", "Prefix /api")
	wantPaths(t, docs, "lan-ingress", "Prefix /lan")
	wantPaths(t, docs, "raw", "ImplementationSpecific /raw")
}

func TestExposeStripIngress_Refusals(t *testing.T) {
	// read is the start of every refusal of a path or an annotation of
	// component on the stripped host name.
	read := func(component string) string {
		return `component "` + component + `": host name "www.example.com" is read as patterns, ` +
			`because component "api" strips a path there`
	}
	byHand := func(component, key string) string {
		return read(component) + ", so the annotation " + nginxNS + key + " cannot be set by hand there: remove it"
	}
	cookie := func(component string) string {
		return read(component) + ", so affinity: cookie needs a session-cookie-path there, written in the same place"
	}
	const classless = ", so an Ingress with no ingressClassName may be read there too: set ingressClassName, and remove a kubernetes.io/ingress.class annotation"
	const affinity = "annotations: {" + nginxNS + "affinity: cookie}"
	const cookiePath = nginxNS + "session-cookie-path: /p"
	// own is an ingress component with annotations of its own; its metadata
	// trait is read apart from them.
	own := func(annotation string) string {
		return kindIngress("x", "nginx", "/p", "Prefix") + "        annotations: {" + annotation + "}\n"
	}
	cases := []struct{ name, component, want string }{
		{"a path the controller reads its own way",
			routeOnWWW("x", "{path: /p, pathType: ImplementationSpecific}"),
			read("x") + `, so the path "/p" cannot be ImplementationSpecific: write pathType Prefix or Exact`},
		{"the same in an ingress component", kindIngress("x", "nginx", "/p", "ImplementationSpecific"),
			read("x") + `, so the path "/p" cannot be ImplementationSpecific`},
		// An author who writes no type is never told about one: the trait fills
		// Prefix, and the ingress component asks for a type.
		{"no type in an ingress component", kindIngress("x", "nginx", "/p", ""), `"pathType" is required`},
		{"a rewrite by hand", routeOnWWW("x", "{path: /p}", "annotations: {"+nginxNS+"rewrite-target: /y}"),
			byHand("x", "rewrite-target")},
		{"use-regex by hand", routeOnWWW("x", "{path: /p}", "annotations: {"+nginxNS+`use-regex: "true"}`),
			byHand("x", "use-regex")},
		{"a rewrite through the metadata trait",
			annotated(kindIngress("x", "nginx", "/p", "Prefix"), nginxNS+"rewrite-target: /y"),
			byHand("x", "rewrite-target")},
		{"a cookie with no path", routeOnWWW("x", "{path: /p}", affinity), cookie("x")},
		{"a rewrite in the component's annotations", own(nginxNS + "rewrite-target: /y"), byHand("x", "rewrite-target")},
		{"a cookie with no path through the metadata trait",
			annotated(kindIngress("x", "nginx", "/p", "Prefix"), nginxNS+"affinity: cookie"), cookie("x")},
		{"a cookie whose path the metadata trait writes",
			annotated(own(nginxNS+"affinity: cookie"), cookiePath), cookie("x")},
		{"a cookie the metadata trait writes",
			annotated(own(cookiePath), nginxNS+"affinity: cookie"), cookie("x")},
		{"two paths that differ in case", routeOnWWW("x", "{path: /API}"),
			read("x") + `, so the paths "/api" and "/API" are one address there: rename one`},
		// The controller reads no rewrite of a canary's own.
		{"stripPath on a canary",
			routeComponent("x", exposeOf(wwwHost+", path: /p, stripPath: true, annotations: {"+nginxNS+`canary: "true"}`)),
			"stripPath cannot be set on a canary"},
		{"an ingress component with no class",
			ingressObject("x", "rules: [{host: www.example.com, http: {paths: [{path: /p, pathType: Prefix"+
				", backend: {service: {name: api, port: {number: 8080}}}}]}}]"),
			read("x") + classless},
		// The controller takes it by its class annotation, and the canary would
		// keep its plain path beside the route's pattern.
		{"a canary with no class",
			ingressObject("x", "annotations: {kubernetes.io/ingress.class: nginx, "+nginxNS+`canary: "true"}`,
				"rules: [{host: www.example.com, http: {paths: [{path: /api, pathType: Prefix"+
					", backend: {service: {name: api, port: {number: 8080}}}}]}}]"),
			read("x") + classless},
		// Without regard to case the target is the path itself: it never ends.
		{"a redirect to its own path in another case",
			routeComponent("x", exposeOf(wwwHost+", path: /old, redirectTo: /OLD")),
			`upper and lower case match alike and redirectTo "/OLD" is redirected again`},
		// The claims read the paths as written.
		{"an address claimed twice", routeOnWWW("x", "{path: /api}"), "is claimed twice"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			refusalOf(t, routeApp(stripAPI, c.component), nginxRedirectProfile, c.want)
		})
	}
	t.Run("use-regex on the route that strips", func(t *testing.T) {
		app := routeApp(routeComponent("api",
			exposeOf(wwwHost+", path: /api, stripPath: true, annotations: {"+nginxNS+`use-regex: "true"}`)))
		refusalOf(t, app, nginxRedirectProfile, byHand("api", "use-regex"))
	})
	t.Run("another rewrite on the route that strips", func(t *testing.T) {
		app := routeApp(routeComponent("api",
			exposeOf(wwwHost+", path: /api, stripPath: true, annotations: {"+nginxNS+"rewrite-target: /y}")))
		refusalOf(t, app, nginxRedirectProfile, `"api"`, "platform-managed by the expose trait")
	})
}
