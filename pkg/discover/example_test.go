package discover_test

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/discover"
	"github.com/go-kure/launcher/pkg/oam"
)

// offered are the "#" lines of a draft that OpenProfilePoints offers, each by
// its text, with whether it is marked as an example.
func offered(t *testing.T, text string) map[string]bool {
	t.Helper()
	points, err := oam.OpenProfilePoints([]byte(text))
	if err != nil {
		t.Fatalf("%v:\n%s", err, text)
	}
	lines := strings.Split(text, "\n")
	found := map[string]bool{}
	for _, p := range points {
		for _, fix := range p.Fixes {
			if fix.Line > 0 {
				found[strings.TrimSpace(lines[fix.Line-1])] = fix.Example
			}
		}
	}
	return found
}

// calledExamples are the "#" lines of a draft that stand below "##" lines with
// "(example)".
func calledExamples(text string) []string {
	var found []string
	example := false
	for _, line := range strings.Split(text, "\n") {
		body := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(body, "##"):
			example = example || strings.Contains(body, "(example)")
		default:
			if example && strings.HasPrefix(body, "#") {
				found = append(found, body)
			}
			example = false
		}
	}
	return found
}

// Every "#" line a draft writes an example in is marked, so that no command takes
// it for the cluster's. A line the draft comes to write shows up here, and is
// then said to be an example or not.
func TestDraftExamplesAreMarked(t *testing.T) {
	const ingressClass = `
apiVersion: networking.k8s.io/v1
kind: IngressClass
metadata: {name: traefik}
spec: {controller: traefik.io/ingress-controller}
`
	const rest = `
---
apiVersion: cert-manager.io/v1
kind: ClusterIssuer
metadata: {name: own}
spec: {ca: {secretName: own-ca}}
`
	const hostWithoutWildcard = `
---
apiVersion: networking.k8s.io/v1
kind: Ingress
metadata: {name: web, namespace: apps}
spec: {ingressClassName: traefik, rules: [{host: localhost}]}
`
	// What every one of the drafts below holds.
	always := map[string]bool{
		"#serves: [public, internal]":                        false,
		"#serves: [internal]":                                false,
		"#default: true":                                     false,
		"#hostnames: ['*.apps.example.com']":                 true,
		"#trafficFrom: [{namespace: ingress-nginx}]":         true,
		"#metrics: {trafficFrom: [{namespace: monitoring}]}": true,
		"#facts:":                                     false,
		"#clusterName: prod-eu-1":                     true,
		"#region: eu-west":                            true,
		"#baseDomain: example.com":                    true,
		"#provider: hetzner":                          true,
		"#- networking.k8s.io/v1/NetworkPolicy":       false,
		"#networkPolicies: unenforced":                false,
		"#apis: [networking.k8s.io/v1/NetworkPolicy]": false,
	}
	tests := []struct {
		name    string
		cluster discover.Cluster
		// why is what the draft says above its hostnames.
		why string
	}{
		{name: "no Ingress", cluster: discover.Cluster{Objects: objects(t, ingressClass+rest)}, why: "No Ingress with a host name"},
		{
			name:    "no usable wildcard",
			cluster: discover.Cluster{Objects: objects(t, ingressClass+rest+hostWithoutWildcard)},
			why:     "No host of its Ingresses",
		},
		{
			name: "Ingresses not read",
			cluster: discover.Cluster{
				Objects: objects(t, ingressClass+rest),
				Unread:  []discover.Unread{{Group: "networking.k8s.io", Resource: "ingresses", Reason: "forbidden"}},
			},
			why: "The Ingresses could not be read",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, text := draft(t, tt.cluster)
			if !strings.Contains(text, tt.why) {
				t.Fatalf("the draft does not say %q:\n%s", tt.why, text)
			}
			got := offered(t, text)
			for line, example := range got {
				if want, known := always[line]; !known || want != example {
					t.Errorf("%s: marked %t, want %t (known: %t)", line, example, want, known)
				}
			}
			for _, line := range calledExamples(text) {
				// The words of serves are a choice, and no entry asks for the
				// environment or for policy.
				if !got[line] && !strings.HasPrefix(line, "#serves:") && !strings.HasPrefix(line, "#environment:") &&
					!strings.HasPrefix(line, "#policy:") {
					t.Errorf("%s: called an example and not marked:\n%s", line, text)
				}
			}
			for line, want := range always {
				if _, found := got[line]; want && !found {
					t.Errorf("%s: not offered:\n%s", line, text)
				}
			}
		})
	}

	// A guess is not an example: the same line, with what was found above it.
	golden, err := os.ReadFile(filepath.Join("testdata", "full-cluster.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"#trafficFrom: [{namespace: infra}]": false, "#region: eu-west": false, "#baseDomain: example.com": false}
	got := offered(t, string(golden))
	maps.DeleteFunc(got, func(line string, _ bool) bool { _, asked := want[line]; return !asked })
	if !maps.Equal(got, want) {
		t.Errorf("marked %v, want %v", got, want)
	}
}
