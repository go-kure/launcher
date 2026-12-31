package oam_test

import (
	"errors"
	"strings"
	"testing"

	kurelerrors "github.com/go-kure/launcher/pkg/errors"
)

// go-kure/launcher#2131: a name the platform file states that Kubernetes
// refuses is refused when the file is read, at its place in the file.
func TestParseClusterProfile_NamesKubernetesRefuses(t *testing.T) {
	ic := func(settings string) string { return "classes: [{name: a, type: " + icType + ", " + settings + "}]" }
	gw := func(settings string) string {
		return "classes: [{name: a, type: " + gwType + ", tls: gateway, " + settings + "}]"
	}
	issuer := func(zone string) string {
		return "classes: [{name: a, type: " + issuerType + ", zones: [" + zone + "]}]"
	}
	source := func(settings string) string { return ic("trafficFrom: [{" + settings + "}]") }

	const (
		hostAt  = "spec.classes[0].hostnames[0]"
		zoneAt  = "spec.classes[0].zones[0]"
		noName  = "is not a name Kubernetes takes"
		upper   = "has upper case, which Kubernetes refuses: write "
		noHost  = "not a host name Kubernetes takes"
		lowered = "upper case, which Kubernetes refuses: write the host name in lower case"
		labelAt = "spec.classes[0].trafficFrom[0].podSelector.matchLabels"
	)
	cases := []struct {
		name, spec, field, want string
	}{
		{"host upper case", ic(`hostnames: ["*.Example.com"]`), hostAt, lowered},
		{"two wildcards", ic(`hostnames: ["*.*.example.com"]`), hostAt, noHost},
		{"a url", ic(`hostnames: ["https://x.example.com"]`), hostAt, noHost},
		{"an underscore", ic(`hostnames: [a_b.example.com]`), hostAt, noHost},
		{"a wildcard inside a label", ic(`hostnames: ["*example.com"]`), hostAt, noHost},
		{"a path", ic(`hostnames: ["*.example.com/"]`), hostAt, noHost},
		{"an empty host", ic(`hostnames: [""]`), hostAt, noHost},
		{"an address", ic(`hostnames: [10.0.0.1]`), hostAt, "an IP address"},
		{"the second host", gw(`namespace: gateway-system, hostnames: [a.example.com, b_c]`), "spec.classes[0].hostnames[1]", noHost},
		{"the second class", "classes: [{name: s, type: " + scType + "}, {name: a, type: " + icType + ", hostnames: [b_c]}]", "spec.classes[1].hostnames[0]", noHost},

		{"a wildcard zone", issuer(`"*.example.com"`), zoneAt, `a zone holds every name below it: write it without the leading "*."`},
		{"zone upper case", issuer("Example.com"), zoneAt, lowered},
		{"zone with a final dot", issuer("example.com."), zoneAt, noHost},
		{"an empty zone", issuer(`""`), zoneAt, noHost},

		{"Gateway namespace", gw("namespace: Gateway_System"), "spec.classes[0].namespace", `"Gateway_System" ` + noName},
		{"Gateway namespace upper case", gw("namespace: Gateway-System"), "spec.classes[0].namespace", upper + `"gateway-system"`},
		{"a namespace with a dot", gw("namespace: a.b"), "spec.classes[0].namespace", noName},
		{"source namespace", source("namespace: a_b"), "spec.classes[0].trafficFrom[0].namespace", `"a_b" ` + noName},
		{"collector namespace", "metrics: {trafficFrom: [{namespace: A}]}", "spec.metrics.trafficFrom[0].namespace", upper + `"a"`},

		{"label key", source(`namespace: a, podSelector: {matchLabels: {"a b": c}}`), labelAt, `"a b" is not a label key Kubernetes takes`},
		{"label value", source(`namespace: a, podSelector: {matchLabels: {app: "c d"}}`), labelAt, `the value of "app" is not a label value Kubernetes takes`},
		{"label key prefix upper case", source(`namespace: a, podSelector: {matchLabels: {Example.com/MyLabel: c}}`), labelAt, upper + `"example.com/MyLabel"`},

		{"class name", "classes: [{name: a_1, type: " + scType + "}]", "spec.classes[0].name", `"a_1" ` + noName},
		{"class name upper case", "classes: [{name: Nginx, type: " + icType + "}]", "spec.classes[0].name", upper + `"nginx"`},

		{"base domain url", `facts: {baseDomain: "https://Bad_Domain/"}`, "spec.facts.baseDomain", noHost},
		{"base domain upper case", "facts: {baseDomain: Example.com}", "spec.facts.baseDomain", lowered},
		{"base domain wildcard", `facts: {baseDomain: "*.example.com"}`, "spec.facts.baseDomain", noHost},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parseProfileSpec(tc.spec)
			var refusal *kurelerrors.ValidationError
			if !errors.As(err, &refusal) {
				t.Fatalf("error = %v, want a ValidationError", err)
			}
			if refusal.Field != tc.field {
				t.Errorf("field = %q, want %q", refusal.Field, tc.field)
			}
			for _, want := range []string{tc.field + ": ", tc.want} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error = %q, want it to say %q", err, want)
				}
			}
			// Only a host name, a zone and baseDomain are hosts.
			if !strings.Contains(tc.field, "host") && !strings.Contains(tc.field, "zones") &&
				!strings.Contains(tc.field, "baseDomain") && strings.Contains(err.Error(), "host") {
				t.Errorf("error = %q, says host of a value that is none", err)
			}
		})
	}
}

// A refused host, zone or label value is not printed: the path says which it is.
func TestParseClusterProfile_RefusedValuesAreNotPrinted(t *testing.T) {
	const gwFrom = "classes: [{name: a, type: " + icType + ", "
	for name, tc := range map[string]struct {
		spec   string
		hidden []string
	}{
		"a url as a host":          {gwFrom + `hostnames: ["https://user:pa55word@x.example.com"]}]`, []string{"pa55word", "user:"}},
		"a token in upper case":    {gwFrom + `hostnames: [TOKEN-A1B2C3.example.com]}]`, []string{"TOKEN-A1B2C3", "token-a1b2c3"}},
		"an address":               {gwFrom + `hostnames: [10.1.2.3]}]`, []string{"10.1.2.3"}},
		"a wildcard zone":          {"classes: [{name: a, type: " + issuerType + `, zones: ["*.pa55word.example.com"]}]`, []string{"pa55word"}},
		"a base domain":            {"facts: {baseDomain: TOKEN-A1B2C3.example.com}", []string{"TOKEN-A1B2C3", "token-a1b2c3"}},
		"a label value with space": {gwFrom + `trafficFrom: [{namespace: a, podSelector: {matchLabels: {app: "pa55 word"}}}]}]`, []string{"pa55 word"}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := parseProfileSpec(tc.spec)
			if err == nil {
				t.Fatal("want the file refused, got none")
			}
			for _, value := range tc.hidden {
				if strings.Contains(err.Error(), value) {
					t.Errorf("error = %q, holds %q", err, value)
				}
			}
		})
	}
}

func TestParseClusterProfile_NamesKubernetesTakes(t *testing.T) {
	_, err := parseProfileSpec(`classes:
- {name: standard.v2, type: ` + scType + `}
- {name: nginx, type: ` + icType + `, hostnames: ["*", "*.example.com", a.example.com],
   trafficFrom: [{namespace: ingress-nginx, podSelector: {matchLabels: {app.kubernetes.io/name: Traefik_1, k8s-app: ""}}}]}
- {name: office, ` + gwOK + `}
- {name: letsencrypt, type: ` + issuerType + `, zones: [example.com, local]}
facts: {baseDomain: example.com}`)
	if err != nil {
		t.Fatal(err)
	}
}
