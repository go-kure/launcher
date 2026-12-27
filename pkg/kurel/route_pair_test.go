package kurel

import (
	"fmt"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/model"
)

// These tests pin a cluster whose IngressClass and Gateway serve the same
// aliases (go-kure/launcher#2170): which of the two each route trait takes, and
// how `classType` on `expose` chooses one.

// pairProfile is that cluster. def names the default class, "nginx" or "edge",
// or is "" for none; swapped lists the Gateway first.
func pairProfile(def string, swapped bool) string {
	class := func(name, rest string) string {
		if name == def {
			rest += ", default: true"
		}
		return "    - {name: " + name + ", " + rest + "}\n"
	}
	nginx := class("nginx", `type: networking.k8s.io/v1/IngressClass, controller: ingress-nginx, serves: [public, internal], hostnames: ["*.web.example.com"],trafficFrom: [{namespace: ingress-nginx}]`)
	edge := class("edge", `type: gateway.networking.k8s.io/v1/Gateway, namespace: infra, tls: gateway, serves: [public, internal], hostnames: ["*.edge.example.com"], trafficFrom: [{namespace: envoy}]`)
	if swapped {
		nginx, edge = edge, nginx
	}
	// One issuer for both aliases, so that an Ingress builds without a warning.
	const issuer = "    - {name: ca, type: cert-manager.io/v1/ClusterIssuer, default: true, serves: [public, internal], zones: [example.com]}\n"
	return classProfileHead + "  classes:\n" + nginx + edge + issuer
}

var bothOrders = []bool{false, true}

func TestRoutePair_Taken(t *testing.T) {
	const (
		web  = "rules: [{host: app.web.example.com, paths: [{}]}]"
		edge = "rules: [{}], hostnames: [app.edge.example.com]"
	)
	cases := []struct {
		name, def, trait, props, want, from string
	}{
		{"ingress, ingress default", "nginx", "ingress", web + ", class: public", "nginx", "ingress-nginx"},
		{"ingress, gateway default", "edge", "ingress", web + ", class: internal", "nginx", "ingress-nginx"},
		{"ingress, no default", "", "ingress", web + ", class: public", "nginx", "ingress-nginx"},
		{"httproute, ingress default", "nginx", "httproute", edge + ", class: public", "infra/edge", "envoy"},
		{"httproute, gateway default", "edge", "httproute", edge + ", class: internal", "infra/edge", "envoy"},
		{"httproute, no default", "", "httproute", edge + ", class: public", "infra/edge", "envoy"},

		{"expose follows the ingress default", "nginx", "expose", "class: public, hostnames: [app.web.example.com]", "nginx", "ingress-nginx"},
		{"expose follows the gateway default", "edge", "expose", "class: internal, hostnames: [app.edge.example.com]", "infra/edge", "envoy"},
		{"classType takes the gateway", "nginx", "expose", "class: public, classType: gateway, hostnames: [app.edge.example.com]", "infra/edge", "envoy"},
		{"classType takes the ingress", "edge", "expose", "class: public, classType: ingress, hostnames: [app.web.example.com]", "nginx", "ingress-nginx"},
		{"classType of the default", "nginx", "expose", "class: public, classType: ingress, hostnames: [app.web.example.com]", "nginx", "ingress-nginx"},
		{"classType takes the ingress, no default", "", "expose", "class: public, classType: ingress, hostnames: [app.web.example.com]", "nginx", "ingress-nginx"},
		{"classType takes the gateway, no default", "", "expose", "class: public, classType: gateway, hostnames: [app.edge.example.com]", "infra/edge", "envoy"},
		{"classType without a class takes the default", "edge", "expose", "classType: gateway, hostnames: [app.edge.example.com]", "infra/edge", "envoy"},
		{"a null classType is none", "edge", "expose", "class: public, classType: null, hostnames: [app.edge.example.com]", "infra/edge", "envoy"},
	}
	for _, swapped := range bothOrders {
		for _, tc := range cases {
			t.Run(fmt.Sprintf("%s, swapped=%t", tc.name, swapped), func(t *testing.T) {
				docs, warnings := buildExpose(t, routeTrait(tc.trait, tc.props), pairProfile(tc.def, swapped))
				if got := routeClassOf(t, docs); got != tc.want {
					t.Errorf("class = %q, want %q", got, tc.want)
				}
				if policy := docOfKind(docs, "NetworkPolicy", ""); policy == nil || !strings.Contains(fmt.Sprint(policy), tc.from) {
					t.Errorf("no NetworkPolicy admitting the namespace %s: %v", tc.from, policy)
				}
				if warnings != "" {
					t.Errorf("unexpected warning: %s", warnings)
				}
			})
		}
	}
}

func TestRoutePair_Refusals(t *testing.T) {
	// The Gateway serves no public alias.
	const ingressOnlyPublic = classProfileHead + `  classes:
    - {name: nginx, type: networking.k8s.io/v1/IngressClass, default: true, serves: [public]}
    - {name: edge, type: gateway.networking.k8s.io/v1/Gateway, namespace: infra, tls: gateway, serves: [internal]}
`
	for _, swapped := range bothOrders {
		for _, tc := range []struct {
			name, props, profile string
			want                 []string
		}{
			{
				"no default and nothing chooses", "class: public", pairProfile("", swapped),
				[]string{`both serve "public"`, `IngressClass "nginx"`, `Gateway "edge"`, "no default route class", "`classType: ingress` or `classType: gateway`"},
			},
			{
				"classType of the other type, no class", "classType: gateway", pairProfile("nginx", swapped),
				[]string{"no default Gateway class", "classType"},
			},
			{
				"classType of the other type, no class, gateway default", "classType: ingress", pairProfile("edge", swapped),
				[]string{"no default IngressClass class", "classType"},
			},
			{
				"a type that does not serve the alias", "class: public, classType: gateway", ingressOnlyPublic,
				[]string{`no Gateway class of the Cluster Profile serves "public"`, `IngressClass "nginx" serves it`, "classType"},
			},
			{
				"a value that is no type", "class: public, classType: nginx", pairProfile("nginx", swapped),
				// The trait's schema refuses a written value before the rule reads it.
				[]string{"properties.classType", "not in allowed set [ingress gateway]"},
			},
			{
				"a host of the other class", "class: public, classType: gateway, hostnames: [app.web.example.com]", pairProfile("nginx", swapped),
				[]string{`not one the class "edge" accepts`, "`classType: gateway`", "`platform.domain('public')` answers for the IngressClass"},
			},
			{
				"rules of the other type", "class: public, classType: gateway, rules: [{paths: [{}]}]", pairProfile("nginx", swapped),
				[]string{`the class "edge" is a Gateway, whose rules take`},
			},
		} {
			t.Run(fmt.Sprintf("%s, swapped=%t", tc.name, swapped), func(t *testing.T) {
				_, _, err := buildPVCDocsWithProfile(t, exposeTrait(tc.props), tc.profile)
				if err == nil {
					t.Fatal("build succeeded")
				}
				for _, want := range tc.want {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("error %q does not say %q", err, want)
					}
				}
			})
		}
	}
}

// An `expose` that a trait document or a model emits takes the class that a
// written one with the same properties takes.
func TestRoutePair_Emitted(t *testing.T) {
	const expose = "{type: expose@v1, properties: {class: public, classType: gateway, hostnames: [app.edge.example.com]}}"
	trait := "apiVersion: launcher.gokure.dev/v1alpha1\nkind: Trait\nmetadata:\n  name: front.example.test\n  version: v1\n" +
		"spec:\n  supports: [\"*\"]\n  carrierTraits:\n    - id: web\n      type: expose@v1\n" +
		// The carrier has no Service of its own, so the trait names one.
		"      properties: {class: public, classType: gateway, hostnames: [app.edge.example.com], serviceName: frontend, servicePort: 8080}\n"
	part := checkDoc("site.example.test", "  outputs: {}\n  components:\n    - id: web\n      type: webservice@v1\n"+
		"      properties: {image: \"ghcr.io/example/site:v1.0.0\", port: 8080}\n      traits:\n        - "+expose+"\n")
	for name, app := range map[string]string{
		"a trait document": exposeApp("        - {type: front.example.test@v1, properties: {}}\n"),
		"a model":          oneComponent("web", "site.example.test@v1", "{}"),
	} {
		for _, swapped := range bothOrders {
			t.Run(fmt.Sprintf("%s, swapped=%t", name, swapped), func(t *testing.T) {
				tr := NewBuiltinTransformer()
				registry := model.NewRegistry(tr)
				tt, err := model.LoadTrait([]byte(trait))
				if err != nil {
					t.Fatalf("model.LoadTrait: %v", err)
				}
				if err := registry.RegisterTrait(tt); err != nil {
					t.Fatalf("RegisterTrait: %v", err)
				}
				m, err := model.Load([]byte(part))
				if err != nil {
					t.Fatalf("model.Load: %v", err)
				}
				if err := registry.Register(m); err != nil {
					t.Fatalf("Register: %v", err)
				}
				parsed, err := oam.ParseWithExtraTypes([]byte(app), nil, tr.LowerableTypes())
				if err != nil {
					t.Fatalf("parse: %v", err)
				}
				profile, err := oam.ParseClusterProfile([]byte(pairProfile("nginx", swapped)))
				if err != nil {
					t.Fatalf("ParseClusterProfile: %v", err)
				}
				result, err := Render(tr, RenderInput{Application: parsed, Profile: profile})
				if err != nil {
					t.Fatalf("Render: %v", err)
				}
				var docs []map[string]any
				for _, raw := range strings.Split(string(result.YAML), "\n---\n") {
					var doc map[string]any
					if err := yaml.Unmarshal([]byte(raw), &doc); err != nil {
						t.Fatalf("decoding output document: %v\n%s", err, raw)
					}
					docs = append(docs, doc)
				}
				if got := routeClassOf(t, docs); got != "infra/edge" {
					t.Errorf("class = %q, want infra/edge", got)
				}
			})
		}
	}
}
