package kurel

import (
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"

	"github.com/go-kure/launcher/pkg/oam"
)

// These tests pin how the `expose` trait takes its address, issuer, sign-in,
// redirect and traffic source from the Cluster Profile's classes
// (go-kure/launcher#2076).

const (
	nginxClass = `    - {name: nginx, type: networking.k8s.io/v1/IngressClass, default: true, serves: [public],
       hostnames: ["*.example.com"], trafficFrom: [{namespace: ingress-nginx}],
       auth: {url: "https://auth.example.com/oauth2/auth", signinURL: "https://auth.example.com/oauth2/start", responseHeaders: [X-User, X-Email]}}
`
	officeGateway = `    - {name: office, type: gateway.networking.k8s.io/v1/Gateway, namespace: gateway-system, tls: gateway, serves: [internal]}
`
	issuers = `    - {name: letsencrypt, type: cert-manager.io/v1/ClusterIssuer, serves: [public], zones: [example.com]}
    - {name: office-ca, type: cert-manager.io/v1/ClusterIssuer, default: true}
`
	routeProfile = classProfileHead + "  classes:\n" + nginxClass + officeGateway + issuers

	// bareIngress states neither host names, traffic source nor sign-in, serves
	// both aliases, and there is no issuer.
	bareIngress = classProfileHead + `  classes:
    - {name: plain, type: networking.k8s.io/v1/IngressClass, default: true, serves: [public, internal]}
`
)

// exposeApp is an Application with one webservice "frontend" holding traits.
func exposeApp(traits string) string {
	return `apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: my-app
  namespace: default
spec:
  components:
    - name: frontend
      type: webservice
      properties: {image: "ghcr.io/example/frontend:v1.0.0", port: 8080}
      traits:
` + traits
}

func exposeTrait(props string) string {
	return exposeApp("        - type: expose\n          properties: {" + props + "}\n")
}

func docOfKind(docs []map[string]any, kind, name string) map[string]any {
	for _, d := range docs {
		meta, _ := d["metadata"].(map[string]any)
		if d["kind"] == kind && (name == "" || meta["name"] == name) {
			return d
		}
	}
	return nil
}

func buildExpose(t *testing.T, app, profile string) ([]map[string]any, string) {
	t.Helper()
	docs, warnings, err := buildPVCDocsWithProfile(t, app, profile)
	if err != nil {
		t.Fatalf("build: %v\n%s", err, warnings)
	}
	return docs, warnings
}

func ingressOf(t *testing.T, docs []map[string]any) (map[string]any, map[string]any) {
	t.Helper()
	d := docOfKind(docs, "Ingress", "")
	if d == nil {
		t.Fatalf("no Ingress among %d documents", len(docs))
	}
	meta := d["metadata"].(map[string]any)
	annotations, _ := meta["annotations"].(map[string]any)
	return d["spec"].(map[string]any), annotations
}

func wantAnnotations(t *testing.T, got map[string]any, want map[string]string) {
	t.Helper()
	const nginx = "nginx.ingress.kubernetes.io/"
	all := map[string]string{}
	for key, value := range got {
		if strings.HasPrefix(key, nginx) || strings.HasPrefix(key, "cert-manager.io/") {
			all[key], _ = value.(string)
		}
	}
	if !reflect.DeepEqual(all, want) {
		t.Errorf("annotations = %v, want %v", all, want)
	}
}

func TestExposeClass_Ingress(t *testing.T) {
	redirect := func(value string) map[string]string {
		return map[string]string{
			"cert-manager.io/cluster-issuer":                 "letsencrypt",
			"nginx.ingress.kubernetes.io/ssl-redirect":       value,
			"nginx.ingress.kubernetes.io/force-ssl-redirect": value,
		}
	}
	signedIn := redirect("true")
	signedIn["nginx.ingress.kubernetes.io/auth-url"] = "https://auth.example.com/oauth2/auth?allowed_groups=admins,devs"
	signedIn["nginx.ingress.kubernetes.io/auth-signin"] = "https://auth.example.com/oauth2/start"
	signedIn["nginx.ingress.kubernetes.io/auth-response-headers"] = "X-User,X-Email"

	cases := []struct {
		name  string
		props string
		want  map[string]string
	}{
		{"public", "class: public, hostnames: [app.example.com]", redirect("true")},
		{"default class", "hostnames: [app.example.com]", redirect("true")},
		{"no redirect", "hostnames: [app.example.com], httpsRedirect: false", redirect("false")},
		{"signed in", "hostnames: [app.example.com], allowedGroups: [admins, devs]", signedIn},
		{"deeper label", "hostnames: [a.b.example.com]", redirect("true")},
		{"rules", "rules: [{host: app.example.com, paths: [{path: /}]}]", redirect("true")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			docs, warnings := buildExpose(t, exposeTrait(tc.props), routeProfile)
			spec, annotations := ingressOf(t, docs)
			if spec["ingressClassName"] != "nginx" {
				t.Errorf("ingressClassName = %v, want nginx", spec["ingressClassName"])
			}
			wantAnnotations(t, annotations, tc.want)
			tls, _ := spec["tls"].([]any)
			if len(tls) != 1 || tls[0].(map[string]any)["secretName"] != "frontend-tls" {
				t.Errorf("tls = %v, want one entry with the secret frontend-tls", spec["tls"])
			}
			policy := docOfKind(docs, "NetworkPolicy", "")
			if policy == nil || !strings.Contains(fmt.Sprint(policy), "ingress-nginx") {
				t.Errorf("no NetworkPolicy admitting the namespace ingress-nginx: %v", policy)
			}
			if warnings != "" {
				t.Errorf("unexpected warning: %s", warnings)
			}
		})
	}
}

// A class that names its controller gives the Ingress, with TLS and sign-in,
// that the same class gave before the field existed (go-kure/launcher#2168).
func TestExposeClass_IngressController(t *testing.T) {
	const want = `apiVersion: networking.k8s.io/v1
kind: Ingress
metadata:
  annotations:
    cert-manager.io/cluster-issuer: letsencrypt
    nginx.ingress.kubernetes.io/auth-response-headers: X-User,X-Email
    nginx.ingress.kubernetes.io/auth-signin: https://auth.example.com/oauth2/start
    nginx.ingress.kubernetes.io/auth-url: https://auth.example.com/oauth2/auth?allowed_groups=admins,devs
    nginx.ingress.kubernetes.io/force-ssl-redirect: "true"
    nginx.ingress.kubernetes.io/ssl-redirect: "true"
  labels:
    launcher.gokure.dev/application: my-app
    launcher.gokure.dev/component: frontend
    launcher.gokure.dev/part: frontend
  name: frontend
  namespace: default
spec:
  ingressClassName: nginx
  rules:
  - host: app.example.com
    http:
      paths:
      - backend:
          service:
            name: frontend
            port:
              number: 8080
        path: /
        pathType: Prefix
  tls:
  - hosts:
    - app.example.com
    secretName: frontend-tls
`
	named := strings.Replace(nginxClass, "serves: [public],", "serves: [public], controller: ingress-nginx,", 1)
	docs, warnings := buildExpose(t, exposeTrait("hostnames: [app.example.com], allowedGroups: [admins, devs]"),
		classProfileHead+"  classes:\n"+named+officeGateway+issuers)
	got, err := yaml.Marshal(docOfKind(docs, "Ingress", ""))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Errorf("Ingress =\n%s\nwant\n%s", got, want)
	}
	if warnings != "" {
		t.Errorf("unexpected warning: %s", warnings)
	}
}

// Classes a Go caller passes in are held to the same words as a profile's.
func TestExposeClass_UnknownControllerFromACaller(t *testing.T) {
	_, err := transformClass(t, exposeTrait("hostnames: [app.example.com]"), oam.TransformContext{Classes: []oam.ClusterClass{
		{Name: "web", Type: "networking.k8s.io/v1/IngressClass", Default: true, Controller: "traefik"},
	}})
	if err == nil || !strings.Contains(err.Error(), "spec.classes[0].controller") {
		t.Fatalf("error = %v, want a refusal of spec.classes[0].controller", err)
	}
}

func TestExposeClass_Gateway(t *testing.T) {
	docs, warnings := buildExpose(t, exposeTrait("class: internal, hostnames: [app.office.test], httpsRedirect: false"), routeProfile)
	route := docOfKind(docs, "HTTPRoute", "")
	if route == nil {
		t.Fatalf("no HTTPRoute among %d documents", len(docs))
	}
	parents := route["spec"].(map[string]any)["parentRefs"].([]any)
	parent := parents[0].(map[string]any)
	if len(parents) != 1 || parent["name"] != "office" || parent["namespace"] != "gateway-system" {
		t.Errorf("parentRefs = %v, want gateway-system/office", parents)
	}
	if policy := docOfKind(docs, "NetworkPolicy", ""); policy != nil {
		t.Errorf("unexpected NetworkPolicy for a class with no trafficFrom: %v", policy)
	}
	for _, want := range []string{"host names are not checked", "trafficFrom", "httpsRedirect"} {
		if !strings.Contains(warnings, want) {
			t.Errorf("warnings %q do not name %s", warnings, want)
		}
	}
}

func TestExposeClass_Issuers(t *testing.T) {
	t.Run("no issuer class", func(t *testing.T) {
		docs, warnings := buildExpose(t, exposeTrait("class: public, hostnames: [app.example.com]"), bareIngress)
		spec, annotations := ingressOf(t, docs)
		wantAnnotations(t, annotations, map[string]string{})
		if spec["tls"] != nil {
			t.Errorf("tls = %v, want none", spec["tls"])
		}
		if !strings.Contains(warnings, "plain HTTP") {
			t.Errorf("warnings %q do not say plain HTTP", warnings)
		}
	})
	t.Run("internal falls back to the default issuer", func(t *testing.T) {
		profile := bareIngress + `    - {name: office-ca, type: cert-manager.io/v1/ClusterIssuer, default: true}
`
		docs, warnings := buildExpose(t, exposeTrait("class: internal, hostnames: [app.example.com]"), profile)
		_, annotations := ingressOf(t, docs)
		if annotations["cert-manager.io/cluster-issuer"] != "office-ca" {
			t.Errorf("cluster-issuer = %v, want office-ca", annotations["cert-manager.io/cluster-issuer"])
		}
		if !strings.Contains(warnings, `"internal"`) {
			t.Errorf("warnings %q do not name the alias", warnings)
		}
	})
}

// An Ingress host is held to the class's hostnames and the issuer's zones; one
// line says that host names are not checked, only where neither list exists.
func TestExposeClass_IngressHostReport(t *testing.T) {
	class := func(extra string) string {
		return classProfileHead + "  classes:\n" +
			"    - {name: plain, type: networking.k8s.io/v1/IngressClass, default: true, serves: [public]" + extra + "}\n"
	}
	issuer := func(extra string) string {
		return "    - {name: letsencrypt, type: cert-manager.io/v1/ClusterIssuer, serves: [public]" + extra + "}\n"
	}
	const listed, zoned = `, hostnames: ["*.example.com"]`, ", zones: [example.com]"
	for _, tc := range []struct {
		name, profile string
		lines         int
	}{
		{"hostnames only", class(listed) + issuer(""), 0},
		{"hostnames and no issuer", class(listed), 0},
		{"zones only", class("") + issuer(zoned), 0},
		{"neither", class("") + issuer(""), 1},
		{"no hostnames and no issuer", class(""), 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, warnings := buildExpose(t, exposeTrait("class: public, hostnames: [app.example.com]"), tc.profile)
			if got := strings.Count(warnings, "host names are not checked"); got != tc.lines {
				t.Errorf("lines about unchecked host names = %d, want %d: %q", got, tc.lines, warnings)
			}
		})
	}
}

func TestExposeClass_TwoExposures(t *testing.T) {
	app := exposeApp(`        - type: expose
          properties: {class: public, hostnames: [app.example.com]}
        - type: expose
          properties: {name: office, class: internal, hostnames: [app.office.test]}
`)
	docs, _ := buildExpose(t, app, routeProfile)
	if docOfKind(docs, "Ingress", "") == nil || docOfKind(docs, "HTTPRoute", "") == nil {
		t.Errorf("want one Ingress and one HTTPRoute among %d documents", len(docs))
	}
}

// A component exposed on an IngressClass may keep a hand-written route on a
// Gateway for the same host.
func TestExposeClass_BesideAnAuthoredRoute(t *testing.T) {
	app := exposeApp(`        - type: expose
          properties: {class: public, hostnames: [app.example.com]}
        - type: httproute
          properties:
            parentRefs: [{name: office, namespace: gateway-system}]
            hostnames: [app.example.com]
            rules: [{}]
`)
	docs, _ := buildExpose(t, app, routeProfile)
	if docOfKind(docs, "Ingress", "") == nil || docOfKind(docs, "HTTPRoute", "") == nil {
		t.Errorf("want one Ingress and one HTTPRoute among %d documents", len(docs))
	}
}

func TestExposeClass_Refusals(t *testing.T) {
	const gatewayOnly = classProfileHead + "  classes:\n" + officeGateway
	const noDefaultRoute = classProfileHead + `  classes:
    - {name: nginx, type: networking.k8s.io/v1/IngressClass, serves: [public]}
`
	const privateIssuerOnly = classProfileHead + "  classes:\n" + nginxClass +
		"    - {name: office-ca, type: cert-manager.io/v1/ClusterIssuer, default: true}\n"
	const host = "hostnames: [app.example.com]"
	cases := []struct {
		name    string
		props   string
		profile string
		want    []string
	}{
		{"public not served", "class: public, " + host, gatewayOnly, []string{`"public"`}},
		{"internal not served", "class: internal, " + host, noDefaultRoute, []string{`"internal"`}},
		{"unknown alias", "class: fast, " + host, "", []string{`"fast"`, "public", "internal"}},
		{"wrong case", "class: Public, " + host, "", []string{`"Public"`, `"public"`}},
		{"no route class", host, classlessProfile, []string{"spec.classes", "IngressClass", "Gateway"}},
		{"no default route class", host, noDefaultRoute, []string{"spec.classes", "`class`"}},
		{"issuer not serving public", "class: public, " + host, privateIssuerOnly, []string{`"public"`, "ClusterIssuer"}},
		{"host outside the class", "hostnames: [notes.other.org]", "", []string{"notes.other.org", `"nginx"`}},
		{"apex", "hostnames: [example.com]", "", []string{`"example.com"`, `"nginx"`}},
		{"host outside the zones", "class: public, " + host,
			bareIngress + "    - {name: letsencrypt, type: cert-manager.io/v1/ClusterIssuer, serves: [public], zones: [other.org]}\n",
			[]string{"app.example.com", `"letsencrypt"`}},
		{"sign-in on a Gateway", "class: internal, allowedGroups: [admins], " + host, "", []string{"allowedGroups", `"office"`}},
		{"sign-in without auth", "allowedGroups: [admins], " + host, bareIngress, []string{"allowedGroups", `"plain"`}},
		{"no group", "allowedGroups: [], " + host, "", []string{"allowedGroups"}},
		// Read as absent, a null would open the application.
		{"null groups", "allowedGroups: null, " + host, "", []string{"allowedGroups"}},
		{"secretName without an issuer", "secretName: mine, " + host, bareIngress, []string{"secretName", "ClusterIssuer"}},
		{"controllerType", "controllerType: ingress", "", []string{"controllerType", "`class`"}},
		{"ingressClassName", "ingressClassName: nginx", "", []string{"ingressClassName", "`class`"}},
		{"gatewayName", "gatewayName: office", "", []string{"gatewayName", "`class`"}},
		{"gatewayNamespace", "gatewayNamespace: gateway-system", "", []string{"gatewayNamespace", "`class`"}},
		{"certManagerClusterIssuer", "certManagerClusterIssuer: letsencrypt", "", []string{"certManagerClusterIssuer", "spec.classes"}},
		{"allowedHostnameWildcard", `allowedHostnameWildcard: "*.example.com"`, "", []string{"allowedHostnameWildcard", "spec.classes"}},
		{"authURL", "authURL: https://a.example.com/x", "", []string{"authURL", "`auth`"}},
		{"authSigninURL", "authSigninURL: https://a.example.com/x", "", []string{"authSigninURL", "`auth`"}},
		{"authResponseHeaders", "authResponseHeaders: X-User", "", []string{"authResponseHeaders", "`auth`"}},
		{"sslRedirect", "sslRedirect: false", "", []string{"sslRedirect", "httpsRedirect"}},
		{"forceSslRedirect", "forceSslRedirect: false", "", []string{"forceSslRedirect", "httpsRedirect"}},
		{"scope", "scope: internal", "", []string{"scope", "name"}},
		{"networkPolicy", "networkPolicy: {trafficSources: []}", "", []string{"networkPolicy", "trafficFrom"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			profile := tc.profile
			if profile == "" {
				profile = routeProfile
			}
			_, _, err := buildPVCDocsWithProfile(t, exposeTrait(tc.props), profile)
			requireRefused(t, err, tc.want...)
		})
	}
}

// The hostnames shorthand: on an Ingress one rule per host, on a Gateway one
// match-all rule, and authored rules are kept.
func TestExposeClass_Shorthand(t *testing.T) {
	docs, _ := buildExpose(t, exposeTrait("hostnames: [a.example.com, b.example.com]"), routeProfile)
	spec, _ := ingressOf(t, docs)
	rules := fmt.Sprint(spec["rules"])
	if len(spec["rules"].([]any)) != 2 {
		t.Errorf("rules = %s, want one per host", rules)
	}
	for _, want := range []string{"host:a.example.com", "host:b.example.com", "path:/", "number:8080"} {
		if !strings.Contains(rules, want) {
			t.Errorf("rules = %s, want %s", rules, want)
		}
	}
	for _, tc := range []struct{ name, props, want string }{
		// No matches is Gateway API's match-all.
		{"match-all", "", "backendRefs:[map[name:frontend port:8080]]]"},
		{"authored rules", ", rules: [{matches: [{path: {type: PathPrefix, value: /api}}]}]", "value:/api"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			docs, _ := buildExpose(t, exposeTrait("class: internal, hostnames: [shop.office.test]"+tc.props), routeProfile)
			spec := docOfKind(docs, "HTTPRoute", "")["spec"].(map[string]any)
			if got := fmt.Sprint(spec["hostnames"]); got != "[shop.office.test]" {
				t.Errorf("hostnames = %s, want them kept", got)
			}
			if got := spec["rules"].([]any); len(got) != 1 || !strings.Contains(fmt.Sprint(got), tc.want) {
				t.Errorf("rules = %v, want one with %s", got, tc.want)
			}
		})
	}
}

// A rule is written for the kind of the class. A key that kind does not read is
// refused: dropped, it would open more than the author wrote.
func TestExposeClass_RuleKeys(t *testing.T) {
	const (
		ingressRule = "host: app.example.com, paths: [{path: /private}]"
		matches     = "matches: [{path: {type: PathPrefix, value: /api}}]"
	)
	for _, tc := range []struct{ name, class, rule, key string }{
		{"host and paths on a Gateway", "internal", ingressRule, "host"},
		{"paths on a Gateway", "internal", "paths: [{path: /private}]", "paths"},
		{"matches on an Ingress", "public", matches, "matches"},
		{"unknown on a Gateway", "internal", "bogus: 1", "bogus"},
		{"unknown on an Ingress", "public", ingressRule + ", bogus: 1", "bogus"},
		{"mixed on a Gateway", "internal", matches + ", paths: [{path: /private}]", "paths"},
		{"mixed on an Ingress", "public", ingressRule + ", filters: []", "filters"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			class, kind := `"nginx"`, "IngressClass"
			if tc.class == "internal" {
				class, kind = `"office"`, "Gateway"
			}
			_, _, err := buildPVCDocsWithProfile(t, exposeTrait("class: "+tc.class+", rules: [{"+tc.rule+"}]"), routeProfile)
			requireRefused(t, err, `"`+tc.key+`"`, class, kind, "`hostnames`")
		})
	}
	// hostnames builds on both.
	for _, class := range []string{"public", "internal"} {
		buildExpose(t, exposeTrait("class: "+class+", hostnames: [app.example.com]"), routeProfile)
	}
}

// A null rules is absent, so hostnames stands for the rules.
func TestExposeClass_NullRules(t *testing.T) {
	for class, kind := range map[string]string{"public": "Ingress", "internal": "HTTPRoute"} {
		docs, _ := buildExpose(t, exposeTrait("class: "+class+", hostnames: [app.example.com], rules: null"), routeProfile)
		if docOfKind(docs, kind, "") == nil {
			t.Errorf("class %s: no %s among %d documents", class, kind, len(docs))
		}
	}
}

// An entry that names nothing is refused, not dropped or passed on.
func TestExposeClass_BlankEntries(t *testing.T) {
	for _, tc := range []struct{ field, props string }{
		{"hostnames", `class: internal, hostnames: [app.example.com, ""]`},
		{"hostnames", `hostnames: [app.example.com, "  "]`},
		{"allowedGroups", `hostnames: [app.example.com], allowedGroups: [admins, ""]`},
		{"allowedGroups", `hostnames: [app.example.com], allowedGroups: [admins, " "]`},
	} {
		_, _, err := buildPVCDocsWithProfile(t, exposeTrait(tc.props), routeProfile)
		requireRefused(t, err, tc.field)
	}
}

// Each group reaches the sign-in as written.
func TestExposeClass_Groups(t *testing.T) {
	const host = "hostnames: [app.example.com], "
	docs, _ := buildExpose(t, exposeTrait(host+`allowedGroups: ["r&d", "all staff", "a+b"]`), routeProfile)
	_, annotations := ingressOf(t, docs)
	const want = "https://auth.example.com/oauth2/auth?allowed_groups=r%26d,all+staff,a%2Bb"
	if got := annotations["nginx.ingress.kubernetes.io/auth-url"]; got != want {
		t.Errorf("auth-url = %v, want %s", got, want)
	}
	_, _, err := buildPVCDocsWithProfile(t, exposeTrait(host+`allowedGroups: ["a,b"]`), routeProfile)
	requireRefused(t, err, "allowedGroups", "comma")
}

// Where rules and hostnames are both written the rules drive routing, the
// certificate covers the routed hosts only, each once and in order, and every
// written host is held to the class and the issuer.
func TestExposeClass_RulesAndHostnames(t *testing.T) {
	const prodZone = classProfileHead + "  classes:\n" + nginxClass +
		"    - {name: letsencrypt, type: cert-manager.io/v1/ClusterIssuer, serves: [public], zones: [prod.example.com]}\n"
	_, _, unrouted := buildPVCDocsWithProfile(t, exposeTrait("rules: [{host: app.prod.example.com, paths: [{path: /}]}], hostnames: [dev.example.com]"), prodZone)
	requireRefused(t, unrouted, "dev.example.com", `"letsencrypt"`)

	rule := func(host string) string { return "{host: " + host + ".example.com, paths: [{path: /}]}" }
	twice, _ := buildExpose(t, exposeTrait("rules: ["+rule("a")+", "+rule("a")+", "+rule("b")+"]"), routeProfile)
	twiceSpec, _ := ingressOf(t, twice)
	if got := fmt.Sprint(twiceSpec["tls"].([]any)[0].(map[string]any)["hosts"]); got != "[a.example.com b.example.com]" {
		t.Errorf("tls hosts = %s, want a then b, each once", got)
	}

	const rules = "rules: [{host: main.example.com, paths: [{path: /}]}]"
	docs, _ := buildExpose(t, exposeTrait(rules+", hostnames: [extra.example.com]"), routeProfile)
	spec, _ := ingressOf(t, docs)
	if got := fmt.Sprint(spec["rules"]); !strings.Contains(got, "main.example.com") || strings.Contains(got, "extra.") {
		t.Errorf("rules = %s, want main.example.com only", got)
	}
	if got := fmt.Sprint(spec["tls"]); !strings.Contains(got, "main.example.com") || strings.Contains(got, "extra.") {
		t.Errorf("tls = %s, want main.example.com only", got)
	}
	_, _, err := buildPVCDocsWithProfile(t, exposeTrait(rules+", hostnames: [bad.other.org]"), routeProfile)
	requireRefused(t, err, "bad.other.org", `"nginx"`)
}

// A Gateway class that states host names holds a route to them.
func TestExposeClass_GatewayHostnames(t *testing.T) {
	const profile = classProfileHead + `  classes:
    - {name: office, type: gateway.networking.k8s.io/v1/Gateway, namespace: gateway-system, tls: gateway, default: true, hostnames: ["*.office.test"]}
`
	buildExpose(t, exposeTrait("hostnames: [app.office.test]"), profile)
	_, _, err := buildPVCDocsWithProfile(t, exposeTrait("hostnames: [app.other.org]"), profile)
	requireRefused(t, err, "app.other.org", `"office"`)
}

// An authored annotation that says what the rule writes stays; one that says
// otherwise is refused; where the rule writes none it is left as written.
func TestExposeClass_AuthoredAnnotations(t *testing.T) {
	const host = "hostnames: [app.example.com], "
	const redirect = "nginx.ingress.kubernetes.io/ssl-redirect"
	for _, tc := range []struct {
		name, props, profile, key, value string
	}{
		{"the same", host + `annotations: {"` + redirect + `": true}`, routeProfile, redirect, "true"},
		{"unrelated", host + `annotations: {example.com/owner: team-a}`, routeProfile, "example.com/owner", "team-a"},
		{"nothing written over it", host + `annotations: {"` + redirect + `": "false"}`, bareIngress, redirect, "false"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			docs, _ := buildExpose(t, exposeTrait(tc.props), tc.profile)
			_, annotations := ingressOf(t, docs)
			if annotations[tc.key] != tc.value {
				t.Errorf("annotation %s = %v, want %q", tc.key, annotations[tc.key], tc.value)
			}
		})
	}
	for _, tc := range []struct {
		name, props, key, source string
	}{
		{"redirect", host + `annotations: {"` + redirect + `": "false"}`, redirect, "httpsRedirect"},
		{"issuer", host + `annotations: {cert-manager.io/cluster-issuer: mine}`, "cert-manager.io/cluster-issuer", "ClusterIssuer"},
		{"sign-in", host + `allowedGroups: [admins], annotations: {nginx.ingress.kubernetes.io/auth-url: "https://a.example.com/x"}`,
			"nginx.ingress.kubernetes.io/auth-url", "auth.url"},
	} {
		t.Run("refused "+tc.name, func(t *testing.T) {
			_, _, err := buildPVCDocsWithProfile(t, exposeTrait(tc.props), routeProfile)
			requireRefused(t, err, "annotation "+tc.key, tc.source)
		})
	}
}

func TestExposeClass_SecretName(t *testing.T) {
	const host = "hostnames: [app.example.com], "
	fits := strings.Repeat("a", oam.ShortenLimitSubdomain)
	for _, name := range []string{"custom-tls", fits} {
		docs, _ := buildExpose(t, exposeTrait(host+"secretName: "+name), routeProfile)
		spec, _ := ingressOf(t, docs)
		if got := spec["tls"].([]any)[0].(map[string]any)["secretName"]; got != name {
			t.Errorf("secretName = %v, want %q as written", got, name)
		}
	}
	for _, name := range []string{"12345", `""`, fits + "a", "Custom-TLS", "custom_tls", "custom-", "team/custom-tls", "custom..tls", `" custom-tls"`} {
		_, _, err := buildPVCDocsWithProfile(t, exposeTrait(host+"secretName: "+name), routeProfile)
		requireRefused(t, err, "secretName")
	}
	_, _, err := buildPVCDocsWithProfile(t, exposeTrait("class: internal, secretName: mine"), routeProfile)
	requireRefused(t, err, "secretName", `"office"`)
}

// A route needs a service port, which a job has none of.
func TestExposeClass_NoServicePort(t *testing.T) {
	for _, class := range []string{"public", "internal"} {
		app := classApp("        - type: expose\n          properties: {class: " + class + ", hostnames: [app.example.com]}\n")
		_, _, err := buildPVCDocsWithProfile(t, app, routeProfile)
		requireRefused(t, err, "no service port")
	}
}

// What the rule writes on the ingress trait is not the author's to write.
func TestExposeClass_ReservedProperties(t *testing.T) {
	for _, property := range []string{"platformAnnotations: {a: b}", "managedTLS: {hosts: [app.example.com]}", "tls: [{secretName: mine}]"} {
		key, _, _ := strings.Cut(property, ":")
		_, _, err := buildPVCDocsWithProfile(t, exposeTrait("hostnames: [app.example.com], "+property), routeProfile)
		requireRefused(t, err, key)
	}
}

// The reference packages of docs/kurel/examples cannot be built yet, so an
// Application carries each one's `expose` trait and is built against the two
// profiles beside them, with the exposure their values files give.
func TestExposeClass_ReferenceProfiles(t *testing.T) {
	read := func(t *testing.T, name string) string {
		t.Helper()
		raw, err := os.ReadFile("../../docs/kurel/examples/profiles/" + name + ".yaml")
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	for _, pkg := range []string{"hello", "notes"} {
		t.Run(pkg+" on prod", func(t *testing.T) {
			docs, _ := buildExpose(t, exposeTrait("class: public, hostnames: ["+pkg+".example.com]"), read(t, "prod"))
			route := docOfKind(docs, "HTTPRoute", "")
			if route == nil {
				t.Fatalf("no HTTPRoute among %d documents", len(docs))
			}
			parents := route["spec"].(map[string]any)["parentRefs"].([]any)
			if parent := parents[0].(map[string]any); len(parents) != 1 || parent["name"] != "public" || parent["namespace"] != "gateway-system" {
				t.Errorf("parentRefs = %v, want gateway-system/public", parents)
			}
			policy := docOfKind(docs, "NetworkPolicy", "")
			if policy == nil || !strings.Contains(fmt.Sprint(policy), "envoy") {
				t.Errorf("no NetworkPolicy admitting the Gateway's pods: %v", policy)
			}
		})
		t.Run(pkg+" on dev", func(t *testing.T) {
			docs, _ := buildExpose(t, exposeTrait("class: internal, hostnames: ["+pkg+".dev.example.internal]"), read(t, "dev"))
			spec, annotations := ingressOf(t, docs)
			if spec["ingressClassName"] != "nginx" {
				t.Errorf("ingressClassName = %v, want nginx", spec["ingressClassName"])
			}
			if annotations["cert-manager.io/cluster-issuer"] != "office-ca" {
				t.Errorf("cluster-issuer = %v, want office-ca", annotations["cert-manager.io/cluster-issuer"])
			}
			if policy := docOfKind(docs, "NetworkPolicy", ""); policy != nil {
				t.Errorf("unexpected NetworkPolicy for a class with no trafficFrom: %v", policy)
			}
		})
	}
}
