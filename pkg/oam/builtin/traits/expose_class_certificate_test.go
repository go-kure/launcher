package traits_test

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	networkingv1 "k8s.io/api/networking/v1"

	"github.com/go-kure/launcher/pkg/oam"
)

// heldClasses are exposeClasses where the controller of the IngressClass holds a
// certificate. The issuer's zones hold none of those names, so an issuer that is
// asked for one of them refuses the build.
func heldClasses() []oam.ClusterClass {
	classes := exposeClasses()
	classes[0].CertificateHostnames = []string{"*.apps.example.com", "shop.example.net"}
	classes[1].Zones = []string{"example.org"}
	return classes
}

// exposeOn is an expose trait on hosts, and extra beside them.
func exposeOn(extra map[string]any, hosts ...string) oam.Trait {
	names := make([]any, len(hosts))
	for i, host := range hosts {
		names[i] = host
	}
	props := map[string]any{"hostnames": names}
	maps.Copy(props, extra)
	return oam.Trait{Type: "expose", Properties: props}
}

// wantSameIngress compares what the rule decides of an Ingress: its name, spec
// and annotations.
func wantSameIngress(t *testing.T, got, want *networkingv1.Ingress) {
	t.Helper()
	if got.Name != want.Name || !reflect.DeepEqual(got.Spec, want.Spec) {
		t.Errorf("Ingress %q spec = %+v, want %q %+v", got.Name, got.Spec, want.Name, want.Spec)
	}
	if !maps.Equal(got.Annotations, want.Annotations) {
		t.Errorf("annotations = %v, want %v", got.Annotations, want.Annotations)
	}
}

// TestExposeRule_ClassCertificate: where the class's certificate covers every
// routed host, the Ingress is the one of certificateSecret without the Secret's
// name, with an issuer and without one (go-kure/launcher#2335).
func TestExposeRule_ClassCertificate(t *testing.T) {
	both := []string{"a.apps.example.com", "shop.example.net"}
	for _, tc := range []struct {
		name  string
		extra map[string]any
		hosts []string
	}{
		{"a label and a listed name", nil, both},
		{"the wildcard itself", nil, []string{"*.apps.example.com"}},
		{"no redirect", map[string]any{"httpsRedirect": false}, both},
		{"a written redirect", map[string]any{"httpsRedirect": true}, both},
		{"sign-in", map[string]any{"allowedGroups": []any{"admins"}}, both},
		{"redirectTo", map[string]any{"redirectTo": "new.example.com"}, both[:1]},
		{"stripPath", map[string]any{"path": "/api", "stripPath": true}, both},
		{"a covered server alias", serverAlias("b.apps.example.com, "), both},
	} {
		t.Run(tc.name, func(t *testing.T) {
			own := maps.Clone(tc.extra)
			if own == nil {
				own = map[string]any{}
			}
			own["certificateSecret"] = "my-cert"
			want, _, err := ownCertificateIngress(t, exposeOn(own, tc.hosts...), exposeClasses())
			if err != nil {
				t.Fatalf("certificateSecret: %v", err)
			}
			want.Spec.TLS[0].SecretName = ""
			for name, classes := range map[string][]oam.ClusterClass{
				"issuer":    heldClasses(),
				"no issuer": heldClasses()[:1],
			} {
				got, warnings, err := ownCertificateIngress(t, exposeOn(tc.extra, tc.hosts...), classes)
				if err != nil {
					t.Fatalf("%s: %v", name, err)
				}
				wantSameIngress(t, got, want)
				for _, line := range warnings {
					if strings.Contains(line, "ClusterIssuer") || strings.Contains(line, "TLS") || strings.Contains(line, "plain HTTP") {
						t.Errorf("%s: warning %q", name, line)
					}
				}
			}
		})
	}
}

// serverAlias is the properties of an expose trait with ingress-nginx's
// annotation of further host names.
func serverAlias(names string) map[string]any {
	return map[string]any{"annotations": map[string]any{"nginx.ingress.kubernetes.io/server-alias": names}}
}

// A host the certificate does not cover leaves the whole exposure as it is on a
// class without the setting. A wildcard stands for one label, and a server alias
// is a host the Ingress answers for.
func TestExposeRule_ClassCertificateNotCovered(t *testing.T) {
	covered := []string{"a.apps.example.com"}
	for _, tc := range []struct {
		name  string
		hosts []string
		extra map[string]any
	}{
		{"two levels deep", []string{"a.b.apps.example.com"}, nil},
		{"the wildcard's own domain", []string{"apps.example.com"}, nil},
		{"a deeper wildcard", []string{"*.b.apps.example.com"}, nil},
		{"below a listed name", []string{"a.shop.example.net"}, nil},
		{"one of two", []string{"a.apps.example.com", "other.example.com"}, nil},
		{"an uncovered server alias", covered, serverAlias("b.apps.example.com,other.example.com")},
		{"a server alias with its apex", covered, serverAlias(".apps.example.com")},
		// nginx matches it at any depth, although the list holds the same words.
		{"a wildcard server alias", covered, serverAlias("*.apps.example.com")},
		{"a server alias that is a pattern", covered, serverAlias("~www[0-9].apps.example.com")},
		// A certificate's wildcard stands for a DNS label, never for a part of
		// an address.
		{"an IP address server alias", covered, serverAlias("192.0.2.10")},
		// Kubernetes reads leading zeros in a dotted address.
		{"a zero-padded IP address server alias", covered, serverAlias("192.000.2.10")},
	} {
		for _, issuer := range []bool{true, false} {
			classes := heldClasses()
			classes[0].CertificateHostnames = append(classes[0].CertificateHostnames, "*.0.2.10", "*.000.2.10")
			classes[1].Zones = nil
			plain := exposeClasses()
			if !issuer {
				classes, plain = classes[:1], plain[:1]
			}
			want, wantWarnings, err := ownCertificateIngress(t, exposeOn(tc.extra, tc.hosts...), plain)
			if err != nil {
				t.Fatalf("%s, issuer %t, without the setting: %v", tc.name, issuer, err)
			}
			got, warnings, err := ownCertificateIngress(t, exposeOn(tc.extra, tc.hosts...), classes)
			if err != nil {
				t.Fatalf("%s, issuer %t: %v", tc.name, issuer, err)
			}
			wantSameIngress(t, got, want)
			if !slices.Equal(warnings, wantWarnings) {
				t.Errorf("%s, issuer %t: warnings = %q, want %q", tc.name, issuer, warnings, wantWarnings)
			}
		}
	}
}

// The entry a ClusterIssuer signs lists the rule hosts alone, so the report
// names the server-alias annotation where a certificate for those hosts, and for
// the names of cert-manager.io/alt-names, does not cover one of its names. The
// Ingress is the one without the alias, beside the annotation itself
// (go-kure/launcher#2131).
func TestExposeRule_ServerAliasWithoutCertificate(t *testing.T) {
	const key = "nginx.ingress.kubernetes.io/server-alias"
	const line = "does not cover a name of annotation " + key
	// heldClasses whose issuer proves the hosts the controller holds.
	held := heldClasses()
	held[1].Zones = nil
	own := map[string]any{"certificateSecret": "my-cert"}
	for _, tc := range []struct {
		name string
		// classes build the exposure, and without builds it with no alias.
		classes, without []oam.ClusterClass
		extra            map[string]any
		altNames, alias  string
		hosts            []string
		reported         bool
	}{
		{"outside the hosts", exposeClasses(), exposeClasses(), nil, "", "b.example.com", []string{"a.example.com"}, true},
		{"one name of two outside", exposeClasses(), exposeClasses(), nil, "", "a.example.com,b.example.com", []string{"a.example.com"}, true},
		{"outside the controller's certificate and the hosts", held, exposeClasses(), nil, "", "other.example.com", []string{"a.apps.example.com"}, true},
		{"outside alt-names", exposeClasses(), exposeClasses(), nil, "c.example.com", "b.example.com", []string{"a.example.com"}, true},
		{"in alt-names", exposeClasses(), exposeClasses(), nil, " c.example.com ,, b.example.com ", "b.example.com", []string{"a.example.com"}, false},
		{"a host", exposeClasses(), exposeClasses(), nil, "", "b.example.com", []string{"a.example.com", "b.example.com"}, false},
		{"under a wildcard host", exposeClasses(), exposeClasses(), nil, "", "b.example.com", []string{"*.example.com"}, false},
		{"no annotation", exposeClasses(), exposeClasses(), nil, "", "", []string{"a.example.com"}, false},
		{"certificateSecret", exposeClasses(), exposeClasses(), own, "", "b.example.com", []string{"a.example.com"}, false},
		{"held by the controller", held, held, nil, "", "b.apps.example.com", []string{"a.apps.example.com"}, false},
		{"no issuer", exposeClasses()[:1], exposeClasses()[:1], nil, "", "b.example.com", []string{"a.example.com"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// properties are those of the exposure, with the alias where one is given.
			properties := func(alias string) map[string]any {
				annotations := map[string]any{}
				if tc.altNames != "" {
					annotations["cert-manager.io/alt-names"] = tc.altNames
				}
				if alias != "" {
					annotations[key] = alias
				}
				extra := map[string]any{"annotations": annotations}
				maps.Copy(extra, tc.extra)
				return extra
			}
			want, _, err := ownCertificateIngress(t, exposeOn(properties(""), tc.hosts...), tc.without)
			if err != nil {
				t.Fatalf("without the alias: %v", err)
			}
			if tc.alias != "" {
				if want.Annotations == nil {
					want.Annotations = map[string]string{}
				}
				want.Annotations[key] = tc.alias
			}
			got, warnings, err := ownCertificateIngress(t, exposeOn(properties(tc.alias), tc.hosts...), tc.classes)
			if err != nil {
				t.Fatalf("Transform: %v", err)
			}
			wantSameIngress(t, got, want)
			if reported := slices.ContainsFunc(warnings, func(w string) bool { return strings.Contains(w, line) }); reported != tc.reported {
				t.Errorf("reported = %t, want %t; warnings %q", reported, tc.reported, warnings)
			}
		})
	}
}

// A rule with no host has nothing to compare: an Ingress refuses it, as before.
func TestExposeRule_ClassCertificateNoHost(t *testing.T) {
	trait := oam.Trait{Type: "expose", Properties: map[string]any{"rules": []any{map[string]any{"paths": []any{map[string]any{}}}}}}
	for _, issuer := range []bool{true, false} {
		classes, plain := heldClasses(), exposeClasses()
		if !issuer {
			classes, plain = classes[:1], plain[:1]
		}
		_, _, want := ownCertificateIngress(t, trait, plain)
		_, _, got := ownCertificateIngress(t, trait, classes)
		if want == nil || got == nil || got.Error() != want.Error() {
			t.Errorf("issuer %t: error = %v, want %v", issuer, got, want)
		}
	}
}

// certificateSecret wins for the exposure that writes it.
func TestExposeRule_ClassCertificateOwnSecret(t *testing.T) {
	trait := exposeOn(map[string]any{"certificateSecret": "my-cert"}, "a.apps.example.com")
	ing, _, err := ownCertificateIngress(t, trait, heldClasses())
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	if got := ing.Spec.TLS; len(got) != 1 || got[0].SecretName != "my-cert" {
		t.Errorf("TLS = %+v, want my-cert", got)
	}
}

// The certificate's names bound no host: a class that states no hostnames is
// still reported, without a word of a ClusterIssuer, and one that does refuses.
func TestExposeRule_ClassCertificateHosts(t *testing.T) {
	trait := exposeOn(nil, "a.apps.example.com")
	_, warnings, err := ownCertificateIngress(t, trait, heldClasses())
	if err != nil || !slices.ContainsFunc(warnings, func(w string) bool {
		return strings.HasSuffix(w, `the class "nginx" states no hostnames, so host names are not checked`)
	}) {
		t.Errorf("class without hostnames: %v, warnings %q", err, warnings)
	}
	classes := heldClasses()
	classes[0].Hostnames = []string{"*.example.org"}
	if _, _, err := ownCertificateIngress(t, trait, classes); err == nil || !strings.Contains(err.Error(), "a.apps.example.com") {
		t.Errorf("host outside the class's hostnames: %v, want a refusal", err)
	}
}

// A class without `controller` leaves the redirect to it, and says so for a
// covered Ingress as for any with TLS.
func TestExposeRule_ClassCertificateNoController(t *testing.T) {
	classes := heldClasses()[:1]
	classes[0].Controller, classes[0].Auth = "", nil
	ing, warnings, err := ownCertificateIngress(t, exposeOn(nil, "a.apps.example.com"), classes)
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	if len(ing.Annotations) != 0 {
		t.Errorf("annotations = %v, want none", ing.Annotations)
	}
	if !slices.ContainsFunc(warnings, func(w string) bool { return strings.Contains(w, "redirect") }) {
		t.Errorf("warnings = %q, want the redirect line", warnings)
	}
}

func TestExposeRule_ClassCertificateRefused(t *testing.T) {
	check := func(name string, extra map[string]any, want ...string) {
		t.Run(name, func(t *testing.T) {
			_, _, err := ownCertificateIngress(t, exposeOn(extra, "a.apps.example.com"), heldClasses())
			if err == nil {
				t.Fatal("built, want a refusal")
			}
			for _, part := range want {
				if !strings.Contains(err.Error(), part) {
					t.Errorf("error %q, want %q in it", err, part)
				}
			}
		})
	}
	// The rule gives the repair that builds, leave it out, whatever the value.
	for name, value := range map[string]any{"secretName": "other", "secretName empty": "", "secretName null": nil, "secretName a number": 5} {
		check(name, map[string]any{"secretName": value},
			`secretName is not used here: the controller of the class "nginx" holds the certificate`)
	}
	for _, key := range []string{kClusterIssuer, "cert-manager.io/issuer", "kubernetes.io/tls-acme", "cert-manager.io/common-name", "acme.cert-manager.io/http01-edit-in-place"} {
		check(key, map[string]any{"annotations": map[string]any{key: "x"}},
			"annotation "+key+` cannot stand where the controller of the class "nginx" holds the certificate`,
			"remove "+key, "certificateSecret")
	}
}
