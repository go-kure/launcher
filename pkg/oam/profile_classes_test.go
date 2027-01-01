package oam_test

import (
	"errors"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	kurelerrors "github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// parseProfileSpec parses a profile whose spec is the given YAML.
func parseProfileSpec(spec string) (*oam.ClusterProfile, error) {
	return oam.ParseClusterProfile([]byte("apiVersion: launcher.gokure.dev/v1alpha1\n" +
		"kind: ClusterProfile\nmetadata:\n  name: test-cluster\nspec:\n  " +
		strings.ReplaceAll(spec, "\n", "\n  ") + "\n"))
}

const (
	scType     = "storage.k8s.io/v1/StorageClass"
	gwType     = "gateway.networking.k8s.io/v1/Gateway"
	icType     = "networking.k8s.io/v1/IngressClass"
	issuerType = "cert-manager.io/v1/ClusterIssuer"
	storeType  = "external-secrets.io/v1/ClusterSecretStore"
	snapType   = "snapshot.storage.k8s.io/v1/VolumeSnapshotClass"

	// gwOK is the settings a Gateway class cannot do without.
	gwOK = "type: " + gwType + ", namespace: gateway-system, tls: gateway"
	// nullRefusal is what a null in a field that states what is served draws.
	nullRefusal = "null; give it a value or leave the key out"
)

func TestParseClusterProfile_Refusals(t *testing.T) {
	cases := []struct {
		name  string
		spec  string
		field string // empty for a refusal of the strict decoder
		want  string
	}{
		{"type misspelt", "classes: [{name: a, type: storage.k8s.io/v1/Storageclass}]", "spec.classes[0].type", "has no class type"},
		{"type of another version", "classes: [{name: a, type: storage.k8s.io/v1beta1/StorageClass}]", "spec.classes[0].type", "has no class type"},
		{"type without a group", "classes: [{name: a, type: StorageClass}]", "spec.classes[0].type", "has no class type"},
		{"no type", "classes: [{name: a}]", "spec.classes[0].type", "has no class type"},
		{"no name", "classes: [{type: " + scType + "}]", "spec.classes[0].name", "needs a name"},

		{"class twice", "classes: [{name: a, type: " + scType + "}, {name: a, type: " + scType + "}]", "spec.classes[1].name", "listed twice"},
		{"Gateway twice", "classes: [{name: a, " + gwOK + "}, {name: a, " + gwOK + "}]", "spec.classes[1].name", "listed twice"},

		{"unknown alias", "classes: [{name: a, type: " + scType + ", serves: [premium]}]", "spec.classes[0].serves", `takes the aliases fast, bulk, local, shared`},
		{"alias of another type", "classes: [{name: a, " + gwOK + ", serves: [fast]}]", "spec.classes[0].serves", `takes the aliases public, internal`},
		{"alias on a store", "classes: [{name: a, type: " + storeType + ", serves: [internal]}]", "spec.classes[0].serves", "takes no alias"},

		{"alias served twice", "classes: [{name: a, type: " + scType + ", serves: [fast]}, {name: b, type: " + scType + ", serves: [fast]}]", "spec.classes[1].serves", "served twice"},
		{"alias twice on one class", "classes: [{name: a, type: " + scType + ", serves: [fast, fast]}]", "spec.classes[0].serves", "served twice"},
		{"alias served by two Gateways", "classes: [{name: a, " + gwOK + ", serves: [public]}, {name: b, " + gwOK + ", serves: [public]}]", "spec.classes[1].serves", "served twice"},
		{"alias served by two IngressClasses", "classes: [{name: a, type: " + icType + ", serves: [public]}, {name: b, type: " + icType + ", serves: [public]}]", "spec.classes[1].serves", "served twice"},
		{"issuer alias served twice", "classes: [{name: a, type: " + issuerType + ", serves: [public]}, {name: b, type: " + issuerType + ", serves: [public]}]", "spec.classes[1].serves", "served twice"},
		{"two default StorageClasses", "classes: [{name: a, type: " + scType + ", default: true}, {name: b, type: " + scType + ", default: true}]", "spec.classes[1].default", "one default"},
		{"default Gateway and IngressClass", "classes: [{name: a, " + gwOK + ", default: true}, {name: a, type: " + icType + ", default: true}]", "spec.classes[1].default", "one default"},
		{"two default issuers", "classes: [{name: a, type: " + issuerType + ", default: true}, {name: b, type: " + issuerType + ", default: true}]", "spec.classes[1].default", "one default"},
		{"two default stores", "classes: [{name: a, type: " + storeType + ", default: true}, {name: b, type: " + storeType + ", default: true}]", "spec.classes[1].default", "one default"},

		{"zones on a StorageClass", "classes: [{name: a, type: " + scType + ", zones: [example.com]}]", "spec.classes[0].zones", "takes no zones"},
		{"an empty list is still written", "classes: [{name: a, type: " + scType + ", zones: []}]", "spec.classes[0].zones", "takes no zones"},
		{"namespace on an IngressClass", "classes: [{name: a, type: " + icType + ", namespace: x}]", "spec.classes[0].namespace", "takes no namespace"},
		{"tls on an IngressClass", "classes: [{name: a, type: " + icType + ", tls: gateway}]", "spec.classes[0].tls", "takes no tls"},
		{"certificateHostnames on a Gateway", "classes: [{name: a, " + gwOK + ", certificateHostnames: [a.example.com]}]", "spec.classes[0].certificateHostnames", "takes no certificateHostnames"},
		{"an empty certificateHostnames on an issuer", "classes: [{name: a, type: " + issuerType + ", certificateHostnames: []}]", "spec.classes[0].certificateHostnames", "takes no certificateHostnames"},
		{"every host as a certificate name", "classes: [{name: a, type: " + icType + ", certificateHostnames: ['*']}]", "spec.classes[0].certificateHostnames[0]", "no certificate covers every host"},
		{"a certificate name that is no host name", "classes: [{name: a, type: " + icType + ", certificateHostnames: [a.example.com, a_b.example.com]}]", "spec.classes[0].certificateHostnames[1]", "not a host name"},
		{"hostnames on an issuer", "classes: [{name: a, type: " + issuerType + ", hostnames: [a.example.com]}]", "spec.classes[0].hostnames", "takes no hostnames"},
		{"preferred on a StorageClass", "classes: [{name: a, type: " + scType + ", preferred: '*.example.com'}]", "spec.classes[0].preferred", "takes no preferred"},
		{"trafficFrom on a store", "classes: [{name: a, type: " + storeType + ", trafficFrom: []}]", "spec.classes[0].trafficFrom", "takes no trafficFrom"},
		{"keyPattern on a Gateway", "classes: [{name: a, " + gwOK + ", keyPattern: x}]", "spec.classes[0].keyPattern", "takes no keyPattern"},
		{"copyStorageClass on a StorageClass", "classes: [{name: a, type: " + scType + ", copyStorageClass: a}]", "spec.classes[0].copyStorageClass", "takes no copyStorageClass"},
		{"copyStorageClass naming no class", "classes: [{name: a, type: " + snapType + ", copyStorageClass: b}]", "spec.classes[0].copyStorageClass", `no StorageClass "b"`},
		{"copyStorageClass naming another type", "classes: [{name: b, type: " + icType + "}, {name: a, type: " + snapType + ", copyStorageClass: b}]", "spec.classes[1].copyStorageClass", `no StorageClass "b"`},
		{"copyStorageClass written empty", "classes: [{name: a, type: " + snapType + `, copyStorageClass: ""}]`, "spec.classes[0].copyStorageClass", "empty"},
		{"alias on a snapshot class", "classes: [{name: a, type: " + snapType + ", serves: [fast]}]", "spec.classes[0].serves", "takes no alias"},
		{"two default snapshot classes", "classes: [{name: a, type: " + snapType + ", default: true}, {name: b, type: " + snapType + ", default: true}]", "spec.classes[1].default", "one default"},
		{"tls listenerSet", "classes: [{name: a, type: " + gwType + ", namespace: x, tls: listenerSet}]", "spec.classes[0].tls", "not built yet"},
		{"tls unknown", "classes: [{name: a, type: " + gwType + ", namespace: x, tls: terminate}]", "spec.classes[0].tls", `"tls: gateway"`},
		{"Gateway without tls", "classes: [{name: a, type: " + gwType + ", namespace: x}]", "spec.classes[0].tls", `"tls: gateway"`},
		{"Gateway without namespace", "classes: [{name: a, type: " + gwType + ", tls: gateway}]", "spec.classes[0].namespace", "needs a namespace"},
		{"preferred not listed", "classes: [{name: a, " + gwOK + ", hostnames: ['*.example.com'], preferred: '*.example.net'}]", "spec.classes[0].preferred", "not a wildcard"},
		{"preferred no wildcard", "classes: [{name: a, " + gwOK + ", hostnames: [a.example.com], preferred: a.example.com}]", "spec.classes[0].preferred", "not a wildcard"},
		{"preferred without hostnames", "classes: [{name: a, type: " + icType + ", preferred: '*.example.com'}]", "spec.classes[0].preferred", "not a wildcard"},

		{"auth on a Gateway", "classes: [{name: a, " + gwOK + ", auth: {url: 'https://a.example.com/x'}}]", "spec.classes[0].auth", "takes no auth"},
		{"auth without url", "classes: [{name: a, type: " + icType + ", auth: {}}]", "spec.classes[0].auth.url", "needs a url"},
		{"auth url with a query", "classes: [{name: a, type: " + icType + ", auth: {url: 'https://a.example.com/x?y=z'}}]", "spec.classes[0].auth.url", "without a query"},
		{"auth with an empty header", "classes: [{name: a, type: " + icType + ", auth: {url: 'https://a.example.com/x', responseHeaders: [X-User, '']}}]", "spec.classes[0].auth.responseHeaders[1]", "not empty"},
		{"auth with two headers in one entry", "classes: [{name: a, type: " + icType + ", auth: {url: 'https://a.example.com/x', responseHeaders: ['X-User,X-Email']}}]", "spec.classes[0].auth.responseHeaders[0]", "one header"},
		{"auth header that is no header name", "classes: [{name: a, type: " + icType + ", auth: {url: 'https://a.example.com/x', responseHeaders: ['X User']}}]", "spec.classes[0].auth.responseHeaders[0]", "not a header name"},
		{"auth url with a fragment", "classes: [{name: a, type: " + icType + ", auth: {url: 'https://a.example.com/x#part'}}]", "spec.classes[0].auth.url", "without a fragment"},
		{"auth url of spaces", "classes: [{name: a, type: " + icType + ", auth: {url: ' '}}]", "spec.classes[0].auth.url", "without spaces"},
		{"auth url that does not parse", "classes: [{name: a, type: " + icType + ", auth: {url: 'https://[broken'}}]", "spec.classes[0].auth.url", "absolute http or https"},
		{"auth url without a host", "classes: [{name: a, type: " + icType + ", auth: {url: /oauth2/auth}}]", "spec.classes[0].auth.url", "absolute http or https"},
		{"auth url of a port only", "classes: [{name: a, type: " + icType + ", auth: {url: 'https://:443/oauth2/auth'}}]", "spec.classes[0].auth.url", "absolute http or https"},
		{"auth url of a form feed", "classes: [{name: a, type: " + icType + `, auth: {url: "\f"}}]`, "spec.classes[0].auth.url", "absolute http or https"},
		{"auth sign-in url with a space", "classes: [{name: a, type: " + icType + ", auth: {url: 'https://a.example.com/x', signinURL: 'https://a.example.com/a b'}}]", "spec.classes[0].auth.signinURL", "without spaces"},
		{"auth sign-in url with a port and no host", "classes: [{name: a, type: " + icType + ", auth: {url: 'https://a.example.com/x', signinURL: 'https://:443/start'}}]", "spec.classes[0].auth.signinURL", "no host name"},
		{"auth sign-in url with no authority", "classes: [{name: a, type: " + icType + ", auth: {url: 'https://a.example.com/x', signinURL: 'https:///start'}}]", "spec.classes[0].auth.signinURL", "no host name"},
		{"auth sign-in url with a user and no host", "classes: [{name: a, type: " + icType + ", auth: {url: 'https://a.example.com/x', signinURL: '//user@/start'}}]", "spec.classes[0].auth.signinURL", "no host name"},
		{"auth sign-in url that does not parse", "classes: [{name: a, type: " + icType + ", auth: {url: 'https://a.example.com/x', signinURL: 'https://[broken'}}]", "spec.classes[0].auth.signinURL", "does not parse"},
		{"auth with an unknown key", "classes: [{name: a, type: " + icType + ", auth: {url: 'https://a.example.com/x', allowedGroups: [a]}}]", "", "field allowedGroups not found"},
		{"null auth", "classes: [{name: a, type: " + icType + ", auth: null}]", "spec", nullRefusal},

		{"controller launcher does not know", "classes: [{name: a, type: " + icType + ", controller: traefik}]", "spec.classes[0].controller", `write "ingress-nginx"`},
		// Leaving the key out would refuse the sign-in next, and the message says so.
		{"controller launcher does not know, with sign-in", "classes: [{name: a, type: " + icType + ", controller: traefik, auth: {url: 'https://a.example.com/x'}}]", "spec.classes[0].controller", "a class with auth needs it"},
		{"controller of another program named nginx", "classes: [{name: a, type: " + icType + ", controller: nginx}]", "spec.classes[0].controller", "F5"},
		{"controller in another case", "classes: [{name: a, type: " + icType + ", controller: Ingress-Nginx}]", "spec.classes[0].controller", "not one launcher knows"},
		{"controller on a Gateway", "classes: [{name: a, " + gwOK + ", controller: ingress-nginx}]", "spec.classes[0].controller", "takes no controller"},
		{"empty controller", "classes: [{name: a, type: " + icType + ", controller: ''}]", "spec.classes[0].controller", "leave the key out"},
		// The class takes no controller, so the message must not offer a value without saying where.
		{"empty controller on a Gateway", "classes: [{name: a, " + gwOK + ", controller: ''}]", "spec.classes[0].controller", `"ingress-nginx" on an IngressClass`},
		{"null controller", "classes: [{name: a, type: " + icType + ", controller: null}]", "spec", nullRefusal},

		{"networkPolicies unknown value", "networkPolicies: enforced", "spec.networkPolicies", `"unenforced"`},
		{"unenforced beside the entry", "apis: [networking.k8s.io/v1/NetworkPolicy]\nnetworkPolicies: unenforced", "spec.networkPolicies", "contradict"},

		{"metrics with an empty list", "metrics: {trafficFrom: []}", "spec.metrics.trafficFrom", "at least one source"},
		{"metrics with nothing", "metrics: {}", "spec.metrics.trafficFrom", "at least one source"},
		{"metrics source without namespace", "metrics: {trafficFrom: [{}]}", "spec.metrics.trafficFrom[0].namespace", "needs a namespace"},
		{"class source without namespace", "classes: [{name: a, type: " + icType + ", trafficFrom: [{podSelector: {matchLabels: {a: b}}}]}]", "spec.classes[0].trafficFrom[0].namespace", "needs a namespace"},
		{"podSelector without matchLabels", "metrics: {trafficFrom: [{namespace: a, podSelector: {}}]}", "spec.metrics.trafficFrom[0].podSelector", "needs matchLabels"},
		{"null matchLabels", "metrics: {trafficFrom: [{namespace: a, podSelector: {matchLabels: null}}]}", "spec.metrics.trafficFrom[0].podSelector", "needs matchLabels"},
		// A null selector decodes like an absent one, which selects the whole namespace.
		{"null podSelector on the collector", "metrics: {trafficFrom: [{namespace: a, podSelector: null}]}", "spec", nullRefusal},
		{"null podSelector on a class", "classes:\n- name: a\n  type: " + icType + "\n  trafficFrom:\n  - namespace: a\n    podSelector:", "spec", nullRefusal},
		{"unknown key in a source", "metrics: {trafficFrom: [{namespace: a, ipBlock: x}]}", "", "field ipBlock not found"},

		{"empty API", `apis: [""]`, "spec.apis[0]", "group/version/Kind"},
		{"API with an empty part", "apis: [a.example.com//Kind]", "spec.apis[0]", "group/version/Kind"},
		{"API with four parts", "apis: [a.example.com/v1/Kind/x]", "spec.apis[0]", "group/version/Kind"},

		// Written with no value: the typed decode drops it or reads it as left out.
		{"null networkPolicies", "networkPolicies:", "spec", nullRefusal},
		{"null metrics", "metrics: null", "spec", nullRefusal},
		{"null API", "apis: [null]", "spec", nullRefusal},
		{"null class", "classes: [null]", "spec", nullRefusal},
		{"null alias on a store", "classes: [{name: a, type: " + storeType + ", serves: [null]}]", "spec", nullRefusal},
		{"null source", "metrics: {trafficFrom: [{namespace: a}, null]}", "spec", nullRefusal},
		{"null fact name", "facts: {null: production}", "", "a mapping key is null"},
		{"null custom fact", "facts: {custom: {a: null}}", "spec", nullRefusal},
		{"null under a merge key", "classes: [{<<: {tls: null}, name: a, type: " + scType + "}]", "spec", nullRefusal},
		{"null fact name under a merge key", "facts: {<<: {null: production}}", "", "a mapping key is null"},
		// the list key is refused before the null key it stands under
		{"null key over an unhashable merge key", "facts:\n  null:\n    1: x\n    <<:\n      ? [a]\n      : b", "", "a key that is a list or a mapping cannot be read beside a merge key"},
		// The null is written in a field the check does not walk, and reached only by its alias.
		{"a null through an alias", "kubernetesVersion: &none null\napis: [*none]", "spec", nullRefusal},
		{"an alias cycle that a merge overrides", "facts: {custom: {x: y, <<: {x: &loop [*loop, null]}}}", "spec", nullRefusal},

		{"fact outside the vocabulary", "facts: {costCenter: cc-1}", "", "field costCenter not found in type oam.ClusterFacts"},
		{"reloader is later", "reloader: {name: stakater}", "", "field reloader not found"},
		{"the rest of the policy is later", "policy: {maxReplicas: 1}", "", "field maxReplicas not found in type oam.ProfilePolicy"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parseProfileSpec(tc.spec)
			if err == nil {
				t.Fatal("parsed, want a refusal")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %q, want it to say %q", err, tc.want)
			}
			if tc.field == "" {
				return
			}
			var refusal *kurelerrors.ValidationError
			if !errors.As(err, &refusal) {
				t.Fatalf("error = %v, want a ValidationError", err)
			}
			if refusal.Field != tc.field {
				t.Errorf("field = %q, want %q", refusal.Field, tc.field)
			}
		})
	}
}

func TestParseClusterProfile_UnknownClassTypeNamesTheAccepted(t *testing.T) {
	_, err := parseProfileSpec("classes: [{name: a, type: example.com/v1/Thing}]")
	if err == nil {
		t.Fatal("parsed, want a refusal")
	}
	for _, want := range []string{scType, gwType, icType, issuerType, storeType} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want it to name %s", err, want)
		}
	}
}

func TestParseClusterProfile_Accepted(t *testing.T) {
	cases := map[string]string{
		"one name for two types": "classes: [{name: standard, type: " + scType + "}, {name: standard, type: " + icType + "}]",
		"one name for Gateways of two namespaces": "classes: [{name: a, type: " + gwType + ", namespace: x, tls: gateway}, " +
			"{name: a, type: " + gwType + ", namespace: y, tls: gateway}]",
		"one default per set": "classes: [{name: a, type: " + scType + ", default: true}, {name: b, " + gwOK + ", default: true}, " +
			"{name: c, type: " + issuerType + ", default: true}, {name: d, type: " + storeType + ", default: true}]",
		"one alias name in two sets": "classes: [{name: a, " + gwOK + ", serves: [public, internal]}, " +
			"{name: b, type: " + issuerType + ", serves: [public, internal]}]",
		"one alias for a Gateway and an IngressClass": "classes: [{name: a, " + gwOK + ", serves: [public]}, " +
			"{name: a, type: " + icType + ", serves: [public]}]",
		"an empty trafficFrom on a class":    "classes: [{name: a, type: " + icType + ", trafficFrom: []}]",
		"an IngressClass with a controller":  "classes: [{name: a, type: " + icType + ", controller: ingress-nginx}]",
		"an IngressClass with a domain":      "classes: [{name: a, type: " + icType + ", hostnames: ['*.example.com'], preferred: '*.example.com'}]",
		"a listener with no hostname":        "classes: [{name: a, " + gwOK + ", hostnames: ['*']}]",
		"an IngressClass with a certificate": "classes: [{name: a, type: " + icType + ", certificateHostnames: ['*.apps.example.com', shop.example.net]}]",
		"an IngressClass with sign-in":       "classes: [{name: a, type: " + icType + ", controller: ingress-nginx, auth: {url: 'https://a.example.com/oauth2/auth', signinURL: 'https://a.example.com/oauth2/start?rd=$escaped_request_uri', responseHeaders: [X-User, X-Email]}}]",
		// The controller fills its own variables, and the sign-in page may be
		// on the application's host.
		"an IngressClass with a variable":   "classes: [{name: a, type: " + icType + ", controller: ingress-nginx, auth: {url: 'https://$host/oauth2/auth', signinURL: '/oauth2/start?rd=$escaped_request_uri', responseHeaders: [X_User]}}]",
		"unenforced beside a wider entry":   "apis: [networking.k8s.io/v1]\nclasses: [{name: a, type: " + icType + "}]\nnetworkPolicies: unenforced",
		"a custom fact":                     "facts: {clusterName: c, custom: {costCenter: cc-1}}",
		"an empty string reads as left out": "networkPolicies: ''\nfacts: {region: '', custom: {a: ''}}",
	}
	for name, spec := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := parseProfileSpec(spec); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// A Gateway or IngressClass class lists host names, matched as Gateway API
// matches them; an issuer lists DNS zones, which hold every name below them. A
// wildcard host passes only where the list holds every name it stands for.
func TestClusterClass_Hosts(t *testing.T) {
	listed := []string{"*.example.com", "shop.example.net"}
	for _, tc := range []struct {
		host  string
		names []string
		want  bool
	}{
		{"a.example.com", listed, true},
		{"a.b.example.com", listed, true},
		{"example.com", listed, false},
		{"notexample.com", listed, false},
		{"A.Example.COM", listed, true},
		{"shop.example.net", listed, true},
		{"SHOP.example.net", listed, true},
		{"a.shop.example.net", listed, false},
		{"notes.other.org", listed, false},
		{"*.example.com", listed, true},
		{"*.a.example.com", listed, true},
		{"*.EXAMPLE.com", listed, true},
		{"*.example.net", listed, false},
		{"*.example.com", []string{"foo.example.com"}, false},
		{"*.example.com", []string{"*.a.example.com"}, false},
		{"anything.at.all", []string{"*"}, true},
		{"*.example.org", []string{"*"}, true},
		// Only a whole leftmost label is a wildcard.
		{"notexample.com", []string{"*example.com"}, false},
		{"a.example.com", []string{"*example.com"}, false},
	} {
		c := oam.ClusterClass{Name: "r", Type: gwType, Hostnames: tc.names}
		if got, checked := c.AcceptsHost(tc.host); got != tc.want || !checked {
			t.Errorf("hostnames %v: AcceptsHost(%q) = %v, %v; want %v, true", tc.names, tc.host, got, checked, tc.want)
		}
	}

	zones := []string{"example.com", "Internal.Example.Net"}
	for _, tc := range []struct {
		host string
		want bool
	}{
		{"example.com", true},
		{"a.example.com", true},
		{"a.b.example.com", true},
		{"A.EXAMPLE.com", true},
		{"notexample.com", false},
		{"a.internal.example.net", true},
		{"example.net", false},
		{"*.example.com", true},
		{"*.a.example.com", true},
		{"*.example.net", false},
		{"*.com", false},
	} {
		c := oam.ClusterClass{Name: "i", Type: issuerType, Zones: zones}
		if got, checked := c.ProvesHost(tc.host); got != tc.want || !checked {
			t.Errorf("zones %v: ProvesHost(%q) = %v, %v; want %v, true", zones, tc.host, got, checked, tc.want)
		}
	}

	// A class that lists nothing checks nothing, written empty or left out.
	for _, c := range []oam.ClusterClass{{}, {Hostnames: []string{}, Zones: []string{}}} {
		if ok, checked := c.AcceptsHost("a.example.com"); !ok || checked {
			t.Errorf("%+v: AcceptsHost = %v, %v; want true, false", c, ok, checked)
		}
		if ok, checked := c.ProvesHost("a.example.com"); !ok || checked {
			t.Errorf("%+v: ProvesHost = %v, %v; want true, false", c, ok, checked)
		}
	}
}

func TestClusterProfileSpec_ServesAPI(t *testing.T) {
	spec := oam.ClusterProfileSpec{
		APIs: []string{
			"postgresql.cnpg.io",
			"operator.victoriametrics.com/v1beta1/VMServiceScrape",
			"cilium.io/v2",
			"networking.k8s.io",
			"networking.k8s.io/v1",
		},
		Classes: []oam.ClusterClass{
			{Name: "a", Type: icType},
			{Name: "b", Type: gwType},
			{Name: "c", Type: storeType},
		},
	}
	cases := map[string]bool{
		"postgresql.cnpg.io/v1/Cluster":                        true,
		"cilium.io/v2/CiliumNetworkPolicy":                     true,
		"cilium.io/v2alpha1/CiliumL2AnnouncementPolicy":        false,
		"operator.victoriametrics.com/v1beta1/VMServiceScrape": true,
		"operator.victoriametrics.com/v1beta1/VMPodScrape":     false,
		"gateway.networking.k8s.io/v1/HTTPRoute":               true,
		"gateway.networking.k8s.io/v1alpha2/TLSRoute":          false,
		"external-secrets.io/v1/ExternalSecret":                true,
		"cert-manager.io/v1/Certificate":                       false,
		"networking.k8s.io/v1/Ingress":                         true,
		"networking.k8s.io/v1/NetworkPolicy":                   false,
		// Anything less precise than one kind is not a question it answers.
		"postgresql.cnpg.io":             false,
		"cilium.io/v2":                   false,
		"cilium.io//CiliumNetworkPolicy": false,
		"":                               false,
	}
	for api, want := range cases {
		if got := spec.ServesAPI(api); got != want {
			t.Errorf("ServesAPI(%q) = %v, want %v", api, got, want)
		}
	}
	spec.APIs = append(spec.APIs, "networking.k8s.io/v1/NetworkPolicy")
	if !spec.ServesAPI("networking.k8s.io/v1/NetworkPolicy") {
		t.Error("the exact NetworkPolicy entry is not counted")
	}
}

func TestExampleClusterProfilesParse(t *testing.T) {
	for _, path := range []string{
		"../../examples/cluster-profiles/dev.yaml",
		"../../examples/cluster-profiles/prod.yaml",
		"../../examples/notes/examples/kind-profile.yaml",
		"../../examples/hello-web/examples/kind-profile.yaml",
	} {
		t.Run(path, func(t *testing.T) {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			profile, err := oam.ParseClusterProfile(data)
			if err != nil {
				t.Fatal(err)
			}
			if len(profile.Spec.Classes) == 0 {
				t.Fatal("no classes were read")
			}
			// A service that stores a profile writes it out and reads it back.
			out, err := yaml.Marshal(profile)
			if err != nil {
				t.Fatal(err)
			}
			again, err := oam.ParseClusterProfile(out)
			if err != nil {
				t.Fatalf("the written profile is refused: %v\n%s", err, out)
			}
			// `apis: []` and no apis say the same, and are written the same.
			if len(profile.Spec.APIs) == 0 {
				profile.Spec.APIs = nil
			}
			if !reflect.DeepEqual(profile, again) {
				t.Errorf("the profile changed on the way:\n%s", out)
			}
		})
	}
}

// Every whole Cluster Profile the page shows must be one launcher reads.
func TestClusterProfilePageExamplesParse(t *testing.T) {
	page, err := os.ReadFile("../../docs/oam/design-cluster-profile.md")
	if err != nil {
		t.Fatal(err)
	}
	withClasses := 0
	for _, fence := range regexp.MustCompile("(?ms)^```yaml[^\n]*\n(.*?)^```").FindAllSubmatch(page, -1) {
		if !strings.Contains(string(fence[1]), "kind: ClusterProfile") {
			continue
		}
		profile, err := oam.ParseClusterProfile(fence[1])
		if err != nil {
			t.Errorf("%v\n%s", err, fence[1])
			continue
		}
		if len(profile.Spec.Classes) > 0 {
			withClasses++
		}
	}
	if withClasses == 0 {
		t.Error("the page shows no profile with classes")
	}
}

func TestClusterFactsAreTheVocabulary(t *testing.T) {
	var fields, facts []string
	for field := range reflect.TypeFor[oam.ClusterFacts]().Fields() {
		if name, _, _ := strings.Cut(field.Tag.Get("yaml"), ","); name != "custom" {
			fields = append(fields, name)
		}
	}
	for _, fact := range oam.WellKnownFacts() {
		facts = append(facts, fact.Name)
	}
	if !slices.Equal(fields, facts) {
		t.Errorf("ClusterFacts has the fields %v, the vocabulary the facts %v", fields, facts)
	}
}
