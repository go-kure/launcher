package kurel

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// These tests pin that the Ingresses of one host name ask for one certificate
// where one can serve them, and what the build report says where two are asked
// for (go-kure/launcher#2168).

// certProfile has two IngressClasses; nginx serves both aliases, so a route
// picks its issuer with `class`, and the default issuer signs without one.
const certProfile = classProfileHead + `  classes:
    - {name: nginx, type: networking.k8s.io/v1/IngressClass, controller: ingress-nginx, default: true, serves: [public, internal],
       hostnames: ["*.example.com"], trafficFrom: [{namespace: ingress-nginx}],
       auth: {url: "https://auth.example.com/oauth2/auth", signinURL: "https://auth.example.com/oauth2/start"}}
    - {name: other, type: networking.k8s.io/v1/IngressClass, hostnames: ["*.example.com"], trafficFrom: [{namespace: other}]}
` + issuers

const (
	hostA = "a.example.com"
	hostB = "b.example.com"
	hostC = "c.example.com"
	hostD = "d.example.com"
)

// certificatesOf says for each Ingress among docs which Secrets its TLS entries
// name, for which host names, and which ClusterIssuer it asks.
func certificatesOf(docs []map[string]any) map[string]string {
	out := map[string]string{}
	for _, d := range docs {
		if d["kind"] != "Ingress" {
			continue
		}
		meta := d["metadata"].(map[string]any)
		var entries []string
		tls, _ := d["spec"].(map[string]any)["tls"].([]any)
		for _, e := range tls {
			entry := e.(map[string]any)
			var hosts []string
			for _, h := range entry["hosts"].([]any) {
				hosts = append(hosts, h.(string))
			}
			entries = append(entries, fmt.Sprintf("%v(%s)", entry["secretName"], strings.Join(hosts, " ")))
		}
		annotations, _ := meta["annotations"].(map[string]any)
		if issuer, ok := annotations["cert-manager.io/cluster-issuer"]; ok {
			entries = append(entries, fmt.Sprintf("asks %v", issuer))
		}
		out[meta["name"].(string)] = strings.Join(entries, " ")
	}
	return out
}

// reportedOf returns the warnings of report that hold part.
func reportedOf(report, part string) []string {
	var out []string
	for line := range strings.SplitSeq(report, "\n") {
		if line, ok := strings.CutPrefix(line, "warning: "); ok && strings.Contains(line, part) {
			out = append(out, line)
		}
	}
	return out
}

// hostsOf writes the hostnames property.
func hostsOf(hosts ...string) string { return "hostnames: [" + strings.Join(hosts, ", ") + "]" }

func annotation(key, value string) string {
	return `annotations: {` + key + `: "` + value + `"}`
}

func TestExposeCertificate(t *testing.T) {
	web := func(props ...string) string {
		return routeComponent("web", exposeOf(strings.Join(props, ", ")))
	}
	at := func(name string, props ...string) string {
		return routeComponent(name, exposeOf(strings.Join(props, ", ")+", path: /"+name))
	}
	const (
		canary  = `annotations: {nginx.ingress.kubernetes.io/canary: "true"}`
		two     = `hostname "a.example.com" gets two certificates (component "web", component "api"); to make them one, `
		give    = two + "give one of them all their hostnames"
		asks    = " asks office-ca"
		ownName = two + `remove the other cert-manager annotations of component "api"`
	)
	cases := []struct {
		name       string
		components []string
		want       map[string]string
		lines      []string
	}{
		{"equal host names", []string{web(hostsOf(hostA)), at("api", hostsOf(hostA))},
			map[string]string{"web": "web-tls(a.example.com)" + asks, "api": "web-tls(a.example.com)"}, nil},
		{"contained host names", []string{web(hostsOf(hostA, hostB)), at("api", hostsOf(hostB))},
			map[string]string{"web": "web-tls(a.example.com b.example.com)" + asks, "api": "web-tls(b.example.com)"}, nil},
		{"the most host names ask first", []string{at("zed", hostsOf(hostA, hostB)), at("api", hostsOf(hostA))},
			map[string]string{"zed": "zed-tls(a.example.com b.example.com)" + asks, "api": "zed-tls(a.example.com)"}, nil},
		{"the one that takes / asks before name order", []string{web(hostsOf(hostA)), at("api", hostsOf(hostA))},
			map[string]string{"web": "web-tls(a.example.com)" + asks, "api": "web-tls(a.example.com)"}, nil},
		{"then the first component name", []string{at("web", hostsOf(hostA)), at("api", hostsOf(hostA))},
			map[string]string{"web": "api-tls(a.example.com)", "api": "api-tls(a.example.com)" + asks}, nil},
		{"one route per host name", []string{web(hostsOf(hostA)), at("api", hostsOf(hostB))},
			map[string]string{"web": "web-tls(a.example.com)" + asks, "api": "api-tls(b.example.com)" + asks}, nil},
		{"partial overlap", []string{web(hostsOf(hostA, hostB)), at("api", hostsOf(hostA, hostC))},
			map[string]string{
				"web": "web-tls(a.example.com b.example.com)" + asks,
				"api": "api-tls(a.example.com c.example.com)" + asks,
			}, []string{give}},
		{"three certificates", []string{web(hostsOf(hostA, hostB)), at("api", hostsOf(hostA, hostC)), at("zed", hostsOf(hostA, hostD))},
			map[string]string{
				"web": "web-tls(a.example.com b.example.com)" + asks,
				"api": "api-tls(a.example.com c.example.com)" + asks,
				"zed": "zed-tls(a.example.com d.example.com)" + asks,
			}, []string{`hostname "a.example.com" gets 3 certificates (component "web", component "api", component "zed"); to make them one, give one of them all their hostnames`}},
		{"two certificates of one component", []string{routeComponent("web",
			exposeOf(hostsOf(hostA, hostB)+", name: x"), exposeOf(hostsOf(hostA, hostC)+", path: /y, name: y"))},
			map[string]string{
				"web-x": "web-x-tls(a.example.com b.example.com)" + asks,
				"web-y": "web-y-tls(a.example.com c.example.com)" + asks,
			}, []string{`hostname "a.example.com" gets two certificates (component "web" (Ingress "web-x"), component "web" (Ingress "web-y")); to make them one, give one of them all their hostnames`}},
		{"two issuers", []string{web(hostsOf(hostA), "class: public"), at("api", hostsOf(hostA), "class: internal")},
			map[string]string{"web": "web-tls(a.example.com) asks letsencrypt", "api": "api-tls(a.example.com)" + asks},
			[]string{two + "sign them with one ClusterIssuer"}},
		{"two issuers that overlap in part", []string{web(hostsOf(hostA, hostB), "class: public"), at("api", hostsOf(hostA, hostC), "class: internal")},
			map[string]string{
				"web": "web-tls(a.example.com b.example.com) asks letsencrypt",
				"api": "api-tls(a.example.com c.example.com)" + asks,
			}, []string{two + "sign them with one ClusterIssuer, and give one of them all their hostnames"}},
		{"a written secretName is joined", []string{web(hostsOf(hostA)), at("api", hostsOf(hostA), "secretName: shared")},
			map[string]string{"web": "shared(a.example.com)", "api": "shared(a.example.com)" + asks}, nil},
		{"two written names", []string{web(hostsOf(hostA), "secretName: one"), at("api", hostsOf(hostA), "secretName: two")},
			map[string]string{"web": "one(a.example.com)" + asks, "api": "two(a.example.com)" + asks},
			[]string{two + "leave secretName out on all but one of them, and give that one all their hostnames"}},
		{"a written name that lists too few", []string{web(hostsOf(hostA), "secretName: one"), at("api", hostsOf(hostA, hostB))},
			map[string]string{"web": "one(a.example.com)" + asks, "api": "api-tls(a.example.com b.example.com)" + asks},
			[]string{two + `give component "web" all their hostnames`}},
		{"cert-manager.io annotation", []string{web(hostsOf(hostA)), at("api", hostsOf(hostA), annotation("cert-manager.io/common-name", hostA))},
			map[string]string{"web": "web-tls(a.example.com)" + asks, "api": "api-tls(a.example.com)" + asks}, []string{ownName}},
		{"acme annotation", []string{web(hostsOf(hostA)), at("api", hostsOf(hostA), annotation("acme.cert-manager.io/http01-edit-in-place", "true"))},
			map[string]string{"web": "web-tls(a.example.com)" + asks, "api": "api-tls(a.example.com)" + asks}, []string{ownName}},
		{"tls-acme annotation", []string{web(hostsOf(hostA)), at("api", hostsOf(hostA), annotation("kubernetes.io/tls-acme", "true"))},
			map[string]string{"web": "web-tls(a.example.com)" + asks, "api": "api-tls(a.example.com)" + asks}, []string{ownName}},
		{"nobody joins an annotated one", []string{web(hostsOf(hostA), annotation("cert-manager.io/common-name", hostA)), at("api", hostsOf(hostA))},
			map[string]string{"web": "web-tls(a.example.com)" + asks, "api": "api-tls(a.example.com)" + asks},
			[]string{two + `remove the other cert-manager annotations of component "web"`}},
		{"the platform's issuer written by the author", []string{web(hostsOf(hostA)), at("api", hostsOf(hostA), annotation("cert-manager.io/cluster-issuer", "office-ca"))},
			map[string]string{"web": "web-tls(a.example.com)" + asks, "api": "web-tls(a.example.com)"}, nil},
		{"a canary asks last", []string{web(hostsOf(hostA)), routeComponent("api", exposeOf(hostsOf(hostA)+", "+canary))},
			map[string]string{"web": "web-tls(a.example.com)" + asks, "api": "web-tls(a.example.com)"}, nil},
		{"a canary with a host name more", []string{web(hostsOf(hostA)), routeComponent("api", exposeOf(hostsOf(hostA, hostB)+", "+canary))},
			map[string]string{"web": "web-tls(a.example.com)" + asks, "api": "api-tls(a.example.com b.example.com)" + asks},
			[]string{two + "give one that is no canary all their hostnames"}},
	}
	for _, tc := range cases {
		reversed := slices.Clone(tc.components)
		slices.Reverse(reversed)
		for order, components := range map[string][]string{"as written": tc.components, "reversed": reversed} {
			t.Run(tc.name+"/"+order, func(t *testing.T) {
				docs, report := buildExpose(t, routeApp(components...), certProfile)
				if got := certificatesOf(docs); !maps.Equal(got, tc.want) {
					t.Errorf("certificates = %v, want %v", got, tc.want)
				}
				if got := reportedOf(report, "certificates ("); !reflect.DeepEqual(got, tc.lines) {
					t.Errorf("lines = %q, want %q", got, tc.lines)
				}
			})
		}
	}
}

// One certificate serves a host name on two IngressClasses: the issuer and the
// host names decide, not the class.
func TestExposeCertificate_TwoIngressClasses(t *testing.T) {
	const profile = classProfileHead + `  classes:
    - {name: nginx, type: networking.k8s.io/v1/IngressClass, default: true, serves: [public]}
    - {name: other, type: networking.k8s.io/v1/IngressClass, serves: [internal]}
    - {name: office-ca, type: cert-manager.io/v1/ClusterIssuer, default: true, serves: [public, internal]}
`
	docs, report := buildExpose(t, routeApp(
		routeComponent("web", exposeOf(hostsOf(hostA)+", class: public")),
		routeComponent("api", exposeOf(hostsOf(hostA)+", path: /api, class: internal")),
	), profile)

	classes := map[string]string{}
	for _, d := range docs {
		if d["kind"] == "Ingress" {
			name := d["metadata"].(map[string]any)["name"].(string)
			classes[name], _ = d["spec"].(map[string]any)["ingressClassName"].(string)
		}
	}
	if want := map[string]string{"web": "nginx", "api": "other"}; !maps.Equal(classes, want) {
		t.Fatalf("ingress classes = %v, want %v", classes, want)
	}
	want := map[string]string{"web": "web-tls(a.example.com) asks office-ca", "api": "web-tls(a.example.com)"}
	if got := certificatesOf(docs); !maps.Equal(got, want) {
		t.Errorf("certificates = %v, want %v", got, want)
	}
	if got := reportedOf(report, "certificates ("); got != nil {
		t.Errorf("lines = %q, want none", got)
	}
}

// On a Gateway each route builds as it did, and the report gets no line.
func TestExposeCertificate_Gateway(t *testing.T) {
	const signedIn = `annotations: {nginx.ingress.kubernetes.io/auth-url: "https://auth.example.com/oauth2/auth"}`
	docs, report := buildExpose(t, routeApp(
		routeComponent("web", exposeOf(hostsOf(hostA, hostB)+", "+signedIn)),
		routeComponent("api", exposeOf(hostsOf(hostA, hostC)+", path: /api")),
	), gatewayDefault)
	if got := certificatesOf(docs); len(got) != 0 {
		t.Errorf("Ingresses = %v, want none", got)
	}
	for _, part := range []string{"certificates (", "asks for a sign-in"} {
		if got := reportedOf(report, part); got != nil {
			t.Errorf("lines = %q, want none", got)
		}
	}
}
