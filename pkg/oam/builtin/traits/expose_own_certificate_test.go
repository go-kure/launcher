package traits_test

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	networkingv1 "k8s.io/api/networking/v1"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/traits"
)

// ownCertificate is an expose trait on two hosts with a TLS Secret of the
// author's own, and extra beside it.
func ownCertificate(extra map[string]any) oam.Trait {
	props := map[string]any{
		"hostnames":         []any{"shop.example.com", "www.example.com"},
		"certificateSecret": "my-cert",
	}
	maps.Copy(props, extra)
	return oam.Trait{Type: "expose", Properties: props}
}

// ownCertificateIngress builds trait under classes and returns the Ingress and
// the warnings.
func ownCertificateIngress(t *testing.T, trait oam.Trait, classes []oam.ClusterClass) (*networkingv1.Ingress, []string, error) {
	t.Helper()
	tr := platformAnnotationsTransformer()
	var warnings []string
	tr.SetWarningHandler(func(line string) { warnings = append(warnings, line) })
	cluster, err := tr.Transform(webWithTrait(trait), oam.TransformContext{Namespace: "default", Classes: classes})
	if err != nil {
		return nil, warnings, err
	}
	apps, err := oam.GenerateApplications(cluster)
	if err != nil {
		return nil, warnings, err
	}
	for _, a := range apps {
		for _, p := range a.Objects {
			if ing, ok := (*p).(*networkingv1.Ingress); ok {
				return ing, warnings, nil
			}
		}
	}
	t.Fatal("no Ingress generated")
	return nil, nil, nil
}

// TestExposeRule_OwnCertificate: the Ingress differs from the one a ClusterIssuer
// signs in the Secret it names and in the issuer annotation alone, so the
// redirect, the sign-in and the Ingress's name are as with an issuer
// (go-kure/launcher#2307).
func TestExposeRule_OwnCertificate(t *testing.T) {
	for _, tc := range []struct {
		name  string
		extra map[string]any
	}{
		{"plain", nil},
		{"no redirect", map[string]any{"httpsRedirect": false}},
		{"sign-in", map[string]any{"allowedGroups": []any{"admins"}}},
		{"redirectTo", map[string]any{"redirectTo": "new.example.com", "hostnames": []any{"shop.example.com"}}},
		{"stripPath", map[string]any{"path": "/api", "stripPath": true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			signedTrait := ownCertificate(tc.extra)
			delete(signedTrait.Properties, "certificateSecret")
			signed, _, err := ownCertificateIngress(t, signedTrait, exposeClasses())
			if err != nil {
				t.Fatalf("with an issuer and no own Secret: %v", err)
			}
			for name, classes := range map[string][]oam.ClusterClass{
				"issuer":    exposeClasses(),
				"no issuer": exposeClasses()[:1],
			} {
				own, warnings, err := ownCertificateIngress(t, ownCertificate(tc.extra), classes)
				if err != nil {
					t.Fatalf("%s: %v", name, err)
				}
				want := signed.DeepCopy()
				delete(want.Annotations, kClusterIssuer)
				want.Spec.TLS[0].SecretName = "my-cert"
				if own.Name != "web" || !reflect.DeepEqual(own.Spec, want.Spec) {
					t.Errorf("%s: Ingress %q spec = %+v, want %+v", name, own.Name, own.Spec, want.Spec)
				}
				if !maps.Equal(own.Annotations, want.Annotations) {
					t.Errorf("%s: annotations = %v, want %v", name, own.Annotations, want.Annotations)
				}
				for _, line := range warnings {
					if strings.Contains(line, "ClusterIssuer") || strings.Contains(line, "TLS") || strings.Contains(line, "plain HTTP") {
						t.Errorf("%s: warning %q", name, line)
					}
				}
			}
		})
	}
}

// A null states no Secret: a package writes one for an input that is unset.
func TestExposeRule_OwnCertificateNull(t *testing.T) {
	trait := ownCertificate(map[string]any{"certificateSecret": nil})
	ing, _, err := ownCertificateIngress(t, trait, exposeClasses())
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	if got := ing.Spec.TLS; len(got) != 1 || got[0].SecretName != "web-tls" || ing.Annotations[kClusterIssuer] == "" {
		t.Errorf("TLS = %+v, annotations = %v, want the issuer's", got, ing.Annotations)
	}
}

// A null secretName, as an unset package input leaves, is none beside an own
// certificate: the Ingress builds, and a Gateway refuses certificateSecret.
func TestExposeRule_OwnCertificateNullSecretName(t *testing.T) {
	trait := ownCertificate(map[string]any{"secretName": nil})
	ing, _, err := ownCertificateIngress(t, trait, exposeClasses())
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	if got := ing.Spec.TLS; len(got) != 1 || got[0].SecretName != "my-cert" {
		t.Errorf("TLS = %+v, want my-cert", got)
	}
	gateway := []oam.ClusterClass{{Name: "gw", Namespace: "infra", Type: "gateway.networking.k8s.io/v1/Gateway", Default: true, Serves: []string{"public"}, TLS: "gateway"}}
	if _, _, err := ownCertificateIngress(t, trait, gateway); err == nil || !strings.Contains(err.Error(), "certificateSecret is not used on the Gateway") {
		t.Errorf("Gateway: %v, want certificateSecret refused", err)
	}
}

// The class's hostnames hold the hosts of an own certificate, the issuer's zones
// do not, and a class with neither is reported as unchecked.
func TestExposeRule_OwnCertificateHosts(t *testing.T) {
	classes := exposeClasses()
	classes[1].Zones = []string{"example.org"}
	if _, _, err := ownCertificateIngress(t, ownCertificate(nil), classes); err != nil {
		t.Errorf("hosts outside the issuer's zones: %v, want them built", err)
	}
	_, warnings, err := ownCertificateIngress(t, ownCertificate(nil), classes)
	if err != nil || !slices.ContainsFunc(warnings, func(w string) bool { return strings.Contains(w, "host names are not checked") }) {
		t.Errorf("class without hostnames: %v, warnings %q", err, warnings)
	}
	classes[0].Hostnames = []string{"*.example.org"}
	if _, _, err := ownCertificateIngress(t, ownCertificate(nil), classes); err == nil || !strings.Contains(err.Error(), "shop.example.com") {
		t.Errorf("host outside the class's hostnames: %v, want a refusal", err)
	}
}

func TestExposeRule_OwnCertificateRefused(t *testing.T) {
	gateway := []oam.ClusterClass{{Name: "gw", Namespace: "infra", Type: "gateway.networking.k8s.io/v1/Gateway", Default: true, Serves: []string{"public"}, TLS: "gateway"}}
	const (
		writes = "cert-manager can write its certificate into your Secret"
		other  = "no cert-manager annotation is taken beside a Secret of your own"
	)
	type refusal struct {
		name    string
		extra   map[string]any
		classes []oam.ClusterClass
		want    []string
	}
	cases := []refusal{
		{"empty", map[string]any{"certificateSecret": ""}, exposeClasses(), []string{"certificateSecret must be a non-empty string"}},
		{"number", map[string]any{"certificateSecret": 5}, exposeClasses(), []string{"certificateSecret must be a non-empty string"}},
		{"no object name", map[string]any{"certificateSecret": "My_Cert"}, exposeClasses(), []string{"certificateSecret", "My_Cert"}},
		{"beside secretName", map[string]any{"secretName": "other"}, exposeClasses(), []string{"certificateSecret and secretName are not written together"}},
		{"gateway", nil, gateway, []string{`certificateSecret is not used on the Gateway "gw": the Gateway holds its certificates; leave it out`}},
		{"no host", map[string]any{"hostnames": nil, "rules": []any{map[string]any{"paths": []any{map[string]any{}}}}}, exposeClasses(), []string{"certificateSecret needs a host, and `rules` names none"}},
		{"secretName unsigned", map[string]any{"certificateSecret": nil, "secretName": "other"}, exposeClasses()[:1], []string{"secretName requires platform-managed TLS", "write certificateSecret"}},
	}
	// cert-manager asks for a certificate on an issuer annotation that names
	// one, and on tls-acme only where its value, as rendered, is true.
	for _, a := range []struct {
		key   string
		value any
		why   string
	}{
		{kClusterIssuer, "x", writes},
		{"cert-manager.io/issuer", "x", writes},
		{kClusterIssuer, "", other},
		{"kubernetes.io/tls-acme", "true", writes},
		{"kubernetes.io/tls-acme", true, writes},
		{"kubernetes.io/tls-acme", 1, writes},
		{"kubernetes.io/tls-acme", "false", other},
		{"cert-manager.io/common-name", "x", other},
		{"cert-manager.io/inject-apiserver-ca", "true", other},
		{"acme.cert-manager.io/http01-edit-in-place", "x", other},
	} {
		cases = append(cases, refusal{
			fmt.Sprintf("%s %#v", a.key, a.value),
			map[string]any{"annotations": map[string]any{a.key: a.value}},
			exposeClasses(),
			[]string{"annotation " + a.key + " cannot stand beside certificateSecret: " + a.why + "; remove " + a.key},
		})
	}
	t.Run("a null annotation", func(t *testing.T) {
		null := map[string]any{"annotations": map[string]any{"kubernetes.io/tls-acme": nil}}
		if _, _, err := ownCertificateIngress(t, ownCertificate(null), exposeClasses()); err != nil {
			t.Errorf("refused: %v, want it built", err)
		}
	})
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := ownCertificateIngress(t, ownCertificate(tc.extra), tc.classes)
			if err == nil {
				t.Fatal("built, want a refusal")
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q, want %q in it", err, want)
				}
			}
		})
	}
}

// launcher neither renames nor claims the Secret the author named, so a trait
// of the component may be what makes it.
func TestExposeRule_OwnCertificateOfATrait(t *testing.T) {
	tr := platformAnnotationsTransformer()
	tr.RegisterBuiltinTrait("certificate", &traits.CertificateHandler{})
	app := webWithTrait(ownCertificate(map[string]any{"certificateSecret": "web-own"}))
	app.Spec.Components[0].Traits = append(app.Spec.Components[0].Traits, oam.Trait{Type: "certificate", Properties: map[string]any{
		"name": "own", "dnsNames": []any{"shop.example.com", "www.example.com"},
	}})
	cluster, err := tr.Transform(app, oam.TransformContext{Namespace: "default", Classes: exposeClasses()})
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	if _, err := oam.GenerateApplications(cluster); err != nil {
		t.Fatalf("GenerateApplications: %v", err)
	}
}
