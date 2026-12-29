package oam_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// A program that holds the classes of a profile asks ClassFor what a build of a
// document would give a class property (go-kure/launcher#2076).
func TestClassFor(t *testing.T) {
	const (
		gateway = "gateway.networking.k8s.io/v1/Gateway"
		ingress = "networking.k8s.io/v1/IngressClass"
		storage = "storage.k8s.io/v1/StorageClass"
		issuer  = "cert-manager.io/v1/ClusterIssuer"
		store   = "external-secrets.io/v1/ClusterSecretStore"
	)
	route := []string{gateway, ingress}
	nginx := oam.ClusterClass{Name: "nginx", Type: ingress, Serves: []string{"public"}, Default: true}
	office := oam.ClusterClass{Name: "office", Type: gateway, Namespace: "gw", TLS: "gateway", Serves: []string{"internal"}}
	for _, tc := range []struct {
		name    string
		classes []oam.ClusterClass
		kinds   []string
		alias   string
		want    string
		how     oam.ClassHow
		refused string
		missing bool // the refusal is an oam.ErrMissingClass
	}{
		{name: "served", classes: []oam.ClusterClass{nginx, office}, kinds: route, alias: "internal", want: "office", how: oam.ClassServes},
		{name: "not written", classes: []oam.ClusterClass{nginx, office}, kinds: route, want: "nginx", how: oam.ClassDefaulted},
		{name: "a route never falls back", classes: []oam.ClusterClass{nginx}, kinds: route, alias: "internal", refused: `"internal"`, missing: true},
		{name: "an issuer may fall back", classes: []oam.ClusterClass{{Name: "office-ca", Type: issuer, Default: true}}, kinds: []string{issuer}, alias: "internal", want: "office-ca", how: oam.ClassFellBack},
		{name: "public not served", classes: []oam.ClusterClass{office}, kinds: route, alias: "public", refused: `"public"`, missing: true},
		{name: "no class of the kinds", classes: []oam.ClusterClass{{Name: "standard", Type: storage, Default: true}}, kinds: route, how: oam.ClassDefaulted},
		{name: "unknown alias", classes: []oam.ClusterClass{nginx}, kinds: route, alias: "fast", refused: "unknown class alias"},
		{name: "two property sets", classes: []oam.ClusterClass{nginx}, kinds: []string{ingress, issuer}, refused: "one property set"},
		{name: "a kind no class property names", classes: []oam.ClusterClass{{Name: "vault", Type: store, Default: true}}, kinds: []string{store}, refused: "takes no alias"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			class, how, err := oam.ClassFor(tc.classes, tc.kinds, tc.alias)
			if tc.refused != "" {
				if err == nil || !strings.Contains(err.Error(), tc.refused) {
					t.Fatalf("ClassFor = %q, %q, %v; want a refusal saying %s", class.Name, how, err, tc.refused)
				}
				if got := errors.Is(err, oam.ErrMissingClass); got != tc.missing {
					t.Errorf("errors.Is(%v, ErrMissingClass) = %v, want %v", err, got, tc.missing)
				}
				return
			}
			if err != nil {
				t.Fatalf("ClassFor: %v", err)
			}
			if class.Name != tc.want || how != tc.how {
				t.Errorf("ClassFor = %q, %q; want %q, %q", class.Name, how, tc.want, tc.how)
			}
		})
	}
}
