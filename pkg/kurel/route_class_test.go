package kurel

import (
	"fmt"
	"strings"
	"testing"
)

// These tests pin how an authored `ingress` or `httproute` trait takes its
// IngressClass or Gateway from the Cluster Profile's classes
// (go-kure/launcher#2076).

// One class of each route type: the IngressClass serves `public`, the Gateway
// `internal`. An alias is served once over both types, and there is one default
// among them, so each type that is taken unwritten has a profile of its own.
const (
	ingressDefault = classProfileHead + `  classes:
    - {name: nginx, type: networking.k8s.io/v1/IngressClass, default: true, serves: [public],
       hostnames: ["*.example.com"], trafficFrom: [{namespace: ingress-nginx}]}
    - {name: edge, type: gateway.networking.k8s.io/v1/Gateway, namespace: infra, tls: gateway,
       serves: [internal], hostnames: ["*.example.com"], trafficFrom: [{namespace: envoy}]}
`
	gatewayDefault = classProfileHead + `  classes:
    - {name: nginx, type: networking.k8s.io/v1/IngressClass, serves: [public],
       hostnames: ["*.example.com"], trafficFrom: [{namespace: ingress-nginx}]}
    - {name: edge, type: gateway.networking.k8s.io/v1/Gateway, namespace: infra, tls: gateway, default: true,
       serves: [internal], hostnames: ["*.example.com"], trafficFrom: [{namespace: envoy}]}
`

	// These classes state neither host names nor a traffic source.
	quietIngress = classProfileHead + `  classes:
    - {name: lan, type: networking.k8s.io/v1/IngressClass, default: true}
`
	quietGateway = classProfileHead + `  classes:
    - {name: office, type: gateway.networking.k8s.io/v1/Gateway, namespace: gateway-system, tls: gateway, default: true}
`
)

func routeTrait(traitType, props string) string {
	return exposeApp("        - type: " + traitType + "\n          properties: {" + props + "}\n")
}

func ingressRoute(props string) string {
	rules := "rules: [{host: app.example.com, paths: [{}]}]"
	if props != "" {
		rules += ", " + props
	}
	return routeTrait("ingress", rules)
}

func gatewayRoute(props string) string {
	rules := "rules: [{}]"
	if props != "" {
		rules += ", " + props
	}
	return routeTrait("httproute", rules)
}

// routeClassOf returns the IngressClass name, or the parent references, of the
// one route among docs.
func routeClassOf(t *testing.T, docs []map[string]any) string {
	t.Helper()
	if d := docOfKind(docs, "Ingress", ""); d != nil {
		name, _ := d["spec"].(map[string]any)["ingressClassName"].(string)
		return name
	}
	d := docOfKind(docs, "HTTPRoute", "")
	if d == nil {
		t.Fatalf("no route among %d documents", len(docs))
	}
	var parents []string
	for _, p := range d["spec"].(map[string]any)["parentRefs"].([]any) {
		parent := p.(map[string]any)
		parents = append(parents, fmt.Sprintf("%v/%v", parent["namespace"], parent["name"]))
	}
	return strings.Join(parents, ",")
}

func TestRouteClass_Taken(t *testing.T) {
	cases := []struct {
		name, app, profile, want, from string
	}{
		{"ingress default", ingressRoute(""), ingressDefault, "nginx", "ingress-nginx"},
		{"ingress alias", ingressRoute("class: public"), gatewayDefault, "nginx", "ingress-nginx"},
		{"ingress quiet class", ingressRoute(""), quietIngress, "lan", ""},
		{"httproute default", gatewayRoute(""), gatewayDefault, "infra/edge", "envoy"},
		{"httproute alias", gatewayRoute("class: internal"), ingressDefault, "infra/edge", "envoy"},
		{"httproute quiet class", gatewayRoute(""), quietGateway, "gateway-system/office", ""},
		{"httproute empty parentRefs", gatewayRoute("parentRefs: []"), gatewayDefault, "infra/edge", "envoy"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			docs, warnings := buildExpose(t, tc.app, tc.profile)
			if got := routeClassOf(t, docs); got != tc.want {
				t.Errorf("class = %q, want %q", got, tc.want)
			}
			policy := docOfKind(docs, "NetworkPolicy", "")
			if tc.from == "" {
				if policy != nil {
					t.Errorf("unexpected NetworkPolicy for a class with no trafficFrom: %v", policy)
				}
				if !strings.Contains(warnings, "states no trafficFrom") {
					t.Errorf("warnings %q do not say the class states no trafficFrom", warnings)
				}
				return
			}
			if policy == nil || !strings.Contains(fmt.Sprint(policy), tc.from) {
				t.Errorf("no NetworkPolicy admitting the namespace %s: %v", tc.from, policy)
			}
			if warnings != "" {
				t.Errorf("unexpected warning: %s", warnings)
			}
		})
	}
}

func TestRouteClass_HostReport(t *testing.T) {
	for _, tc := range []struct{ name, app, profile string }{
		{"ingress", routeTrait("ingress", "rules: [{host: app.other.test, paths: [{}]}]"), quietIngress},
		{"httproute", gatewayRoute("hostnames: [app.other.test]"), quietGateway},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, warnings := buildExpose(t, tc.app, tc.profile)
			for _, want := range []string{`component "frontend" trait "` + tc.name + `"`, "states no hostnames, so host names are not checked"} {
				if !strings.Contains(warnings, want) {
					t.Errorf("warnings %q do not say %q", warnings, want)
				}
			}
		})
	}
}

func TestRouteClass_Refusals(t *testing.T) {
	// Neither class is the default.
	const noDefault = classProfileHead + `  classes:
    - {name: nginx, type: networking.k8s.io/v1/IngressClass, serves: [public]}
    - {name: edge, type: gateway.networking.k8s.io/v1/Gateway, namespace: infra, tls: gateway, serves: [internal]}
`
	outside := routeTrait("ingress", "rules: [{host: app.other.test, paths: [{}]}]")
	cases := []struct {
		name, app, profile string
		want               []string
	}{
		{"ingress no class", ingressRoute(""), classProfileHead, []string{"no IngressClass class to take", "public or internal"}},
		{"httproute no class", gatewayRoute(""), classProfileHead, []string{"no Gateway class to take"}},
		{"ingress no default", ingressRoute(""), noDefault, []string{"no IngressClass class to take"}},
		{"httproute no default", gatewayRoute(""), noDefault, []string{"no Gateway class to take"}},
		{"ingress default is a Gateway", ingressRoute(""), gatewayDefault, []string{"no IngressClass class to take"}},
		{"httproute default is an IngressClass", gatewayRoute(""), ingressDefault, []string{"no Gateway class to take"}},
		{"ingress alias of a Gateway", ingressRoute("class: internal"), ingressDefault, []string{`"internal"`, "IngressClass"}},
		{"httproute alias of an IngressClass", gatewayRoute("class: public"), gatewayDefault, []string{`"public"`, "Gateway"}},
		{"ingress unknown alias", ingressRoute("class: nginx"), ingressDefault, []string{`unknown class alias "nginx"`}},
		{"ingress host outside", outside, ingressDefault, []string{`"app.other.test"`, `"nginx" accepts`}},
		{"httproute host outside", gatewayRoute("hostnames: [app.other.test]"), gatewayDefault, []string{`"app.other.test"`, `"edge" accepts`}},
		{"ingress TLS host outside", ingressRoute("tls: [{hosts: [other.example.net], secretName: other-tls}]"), ingressDefault, []string{`"other.example.net"`, `"nginx" accepts`}},
		{"ingressClassName", ingressRoute("ingressClassName: nginx"), ingressDefault, []string{"ingressClassName", "write `class`"}},
		{"allowedHostnameWildcard", ingressRoute(`allowedHostnameWildcard: "*.example.com"`), ingressDefault, []string{"allowedHostnameWildcard", "`hostnames`"}},
		{"gatewayName", gatewayRoute("gatewayName: edge"), gatewayDefault, []string{"gatewayName", "write `class`"}},
		{"gatewayNamespace", gatewayRoute("gatewayNamespace: infra"), gatewayDefault, []string{"gatewayNamespace", "write `class`"}},
		{"ingress scope", ingressRoute("scope: a"), ingressDefault, []string{"scope", "write `name`"}},
		{"httproute scope", gatewayRoute("scope: a"), gatewayDefault, []string{"scope", "write `name`"}},
		{"ingress platformClass", ingressRoute("platformClass: {name: nginx}"), ingressDefault, []string{"platformClass"}},
		{"httproute platformClass", gatewayRoute("platformClass: {name: edge}"), gatewayDefault, []string{"platformClass"}},
		{"class beside parentRefs", gatewayRoute("class: internal, parentRefs: [{name: own}]"), gatewayDefault, []string{"`class`", "parentRefs"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := buildPVCDocsWithProfile(t, tc.app, tc.profile)
			if err == nil {
				t.Fatal("built, want a refusal")
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not name %s", err, want)
				}
			}
		})
	}
}

// An httproute that names its Gateway itself takes no class: nothing of the
// profile's reaches it, and the report says that no NetworkPolicy rule is added
// and, where it writes hostnames, that they are not checked.
func TestRouteClass_OwnParentRefs(t *testing.T) {
	const own = "parentRefs: [{name: own, namespace: edge-system}]"
	const noPolicy = `warning: component "frontend" trait "httproute": parentRefs names the Gateway, so the trait adds no NetworkPolicy rule for its traffic`
	for _, profile := range []struct{ name, text string }{{"with classes", gatewayDefault}, {"without", classProfileHead}} {
		t.Run(profile.name, func(t *testing.T) {
			docs, warnings := buildExpose(t, gatewayRoute(own+", hostnames: [app.other.test]"), profile.text)
			if got := routeClassOf(t, docs); got != "edge-system/own" {
				t.Errorf("parentRefs = %q, want edge-system/own", got)
			}
			if policy := docOfKind(docs, "NetworkPolicy", ""); policy != nil {
				t.Errorf("unexpected NetworkPolicy: %v", policy)
			}
			want := `warning: component "frontend" trait "httproute": parentRefs names the Gateway, so host names are not checked` + "\n" + noPolicy
			if strings.TrimSpace(warnings) != want {
				t.Errorf("warnings = %q, want %q", warnings, want)
			}
		})
	}
	t.Run("no hostnames", func(t *testing.T) {
		if _, warnings := buildExpose(t, gatewayRoute(own), gatewayDefault); strings.TrimSpace(warnings) != noPolicy {
			t.Errorf("warnings = %q, want %q", warnings, noPolicy)
		}
	})
}

func TestRouteClass_CapabilityBindingRefused(t *testing.T) {
	for _, key := range []string{"ingress", "ingress.lan", "httproute", "httproute.lan"} {
		t.Run(key, func(t *testing.T) {
			profile := ingressDefault + "  capabilities:\n    " + key + ": {rendering: {}}\n"
			_, _, err := buildPVCDocsWithProfile(t, ingressRoute(""), profile)
			if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("capability %q is not read", key)) {
				t.Fatalf("error = %v, want the refusal of the binding %q", err, key)
			}
		})
	}
}
