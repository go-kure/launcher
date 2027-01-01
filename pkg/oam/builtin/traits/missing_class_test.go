package traits_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/go-kure/kure/pkg/stack"

	pkgerrors "github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/traits"
)

const (
	missingIssuer  = "cert-manager.io/v1/ClusterIssuer"
	missingIngress = "networking.k8s.io/v1/IngressClass"
	missingGateway = "gateway.networking.k8s.io/v1/Gateway"
	missingStore   = "external-secrets.io/v1/ClusterSecretStore"
)

func missingClassTransformer() *oam.Transformer {
	tr := platformAnnotationsTransformer()
	tr.RegisterBuiltinTrait("certificate", &traits.CertificateHandler{})
	tr.RegisterBuiltinTrait("external-secret", &traits.ExternalSecretHandler{})
	return tr
}

// TestMissingClassError: every refusal for a class the ClusterProfile does not
// give is an oam.ErrMissingClass whose *oam.MissingClassError says what was
// asked for, and reads as it did without it (go-kure/launcher#2139).
func TestMissingClassError(t *testing.T) {
	certificate := func(class string) oam.Trait {
		props := map[string]any{"name": "tls", "dnsNames": []any{"shop.example.com"}}
		if class != "" {
			props["class"] = class
		}
		return oam.Trait{Type: "certificate", Properties: props}
	}
	secretFrom := func(store any) oam.Trait {
		props := map[string]any{"secretName": "db", "data": []any{map[string]any{"secretKey": "password", "remoteRef": map[string]any{"key": "db"}}}}
		if store != nil {
			props["store"] = store
		}
		return oam.Trait{Type: "external-secret", Properties: props}
	}
	expose := func(props map[string]any) oam.Trait {
		props["hostnames"] = []any{"shop.example.com"}
		return oam.Trait{Type: "expose", Properties: props}
	}
	issuer := oam.ClusterClass{Name: "office-ca", Type: missingIssuer, Default: true}
	store := oam.ClusterClass{Name: "vault", Type: missingStore}
	route := func(serves string) oam.ClusterClass {
		return oam.ClusterClass{Name: "nginx", Type: missingIngress, Default: true, Serves: []string{serves}}
	}
	routes := []string{missingGateway, missingIngress}

	// What the engine puts before a refusal of a trait and of the expose rule,
	// and after the latter.
	const (
		onCertificate = `component "web" trait "certificate": `
		onSecret      = `component "web" trait "external-secret": `
		onExpose      = `lowering trait "expose" on component "web" in document "myapp" (kind "Application"): `
		rounds        = "\n  round 0: component/webservice@v1alpha1 \"web\" -> [web web web]"
		noIssuer      = "no ClusterIssuer to sign the certificate: give the Cluster Profile a default cert-manager.io/v1/ClusterIssuer class under spec.classes, or write a `class` (public or internal) that one of its classes serves"
		notPublic     = `no ClusterIssuer class of the Cluster Profile serves "public", and the default does not stand in: browsers trust a private CA only where it is installed; the Cluster Profile lists these ClusterIssuer classes: "office-ca" (default)`
		noStore       = "no ClusterSecretStore for the ExternalSecret: list the cluster's stores under spec.classes of the Cluster Profile, as entries of type external-secrets.io/v1/ClusterSecretStore"
	)

	cases := []struct {
		row      string
		trait    oam.Trait
		classes  []oam.ClusterClass
		kinds    []string
		alias    string
		property oam.PropertyErrorKind // of the *oam.PropertyError under it, "" where there is none
		field    string                // of the *errors.ValidationError under it, "" where there is none
		text     string
	}{
		{
			row: "an alias no class serves and the default does not stand in for", trait: certificate("public"), classes: []oam.ClusterClass{issuer},
			kinds: []string{missingIssuer}, alias: "public",
			text: onCertificate + `property "class": ` + notPublic,
		},
		{
			row: "the same in the issuer lookup of an exposure, under the alias its class serves", trait: expose(map[string]any{}), classes: []oam.ClusterClass{route("public"), issuer},
			kinds: []string{missingIssuer}, alias: "public",
			text: onExpose + "expose trait: " + notPublic + rounds,
		},
		{
			row: "a written name that is not listed", trait: secretFrom("vault"),
			kinds: []string{missingStore}, alias: "vault", property: oam.PropertyErrorType,
			text: onSecret + `properties.store: the Cluster Profile lists no ClusterSecretStore class "vault"; it lists none`,
		},
		{
			row: "no name and no class listed", trait: secretFrom(nil),
			kinds: []string{missingStore}, property: oam.PropertyErrorRequired,
			text: onSecret + "properties.store: the Cluster Profile lists no ClusterSecretStore class: list the cluster's ClusterSecretStores under spec.classes",
		},
		{
			row: "no name and no default", trait: secretFrom(nil), classes: []oam.ClusterClass{store, {Name: "aws", Type: missingStore}},
			kinds: []string{missingStore}, property: oam.PropertyErrorRequired,
			text: onSecret + "properties.store: the Cluster Profile has no default ClusterSecretStore class: mark one `default: true`, or write `store` (vault, aws)",
		},
		{
			row: "no ClusterIssuer for a certificate", trait: certificate(""),
			kinds: []string{missingIssuer}, text: onCertificate + noIssuer,
		},
		{
			row: "no ClusterIssuer for a certificate that writes an alias", trait: certificate("internal"),
			kinds: []string{missingIssuer}, alias: "internal", text: onCertificate + noIssuer,
		},
		{
			row: "no route class to expose on", trait: expose(map[string]any{}),
			kinds: routes, field: "class",
			text: onExpose + "no IngressClass or Gateway class to expose on: give the Cluster Profile a default networking.k8s.io/v1/IngressClass or gateway.networking.k8s.io/v1/Gateway class under spec.classes, or write a `class` (public or internal) that one of its classes serves" + rounds,
		},
		{
			row: "a secretName where no ClusterIssuer signs", trait: expose(map[string]any{"class": "internal", "secretName": "shop-tls"}), classes: []oam.ClusterClass{route("internal")},
			kinds: []string{missingIssuer}, alias: "internal", field: "secretName",
			text: onExpose + "secretName requires platform-managed TLS: no ClusterIssuer class signs for this route; for a Secret you made, write certificateSecret" + rounds,
		},
		{
			row: "the same with no class written, under the alias the route class serves", trait: expose(map[string]any{"secretName": "shop-tls"}), classes: []oam.ClusterClass{route("internal")},
			kinds: []string{missingIssuer}, alias: "internal", field: "secretName",
			text: onExpose + "secretName requires platform-managed TLS: no ClusterIssuer class signs for this route; for a Secret you made, write certificateSecret" + rounds,
		},
	}
	check := func(t *testing.T, err error, kinds []string, name, text string) {
		t.Helper()
		if err == nil {
			t.Fatal("no refusal")
		}
		if !errors.Is(err, oam.ErrMissingClass) {
			t.Errorf("not an oam.ErrMissingClass: %v", err)
		}
		if got := err.Error(); got != text {
			t.Errorf("error reads\n%s\nwant\n%s", got, text)
		}
		var missing *oam.MissingClassError
		if !errors.As(err, &missing) {
			t.Fatalf("error is %T, want it to wrap *oam.MissingClassError: %v", err, err)
		}
		got := slices.Sorted(slices.Values(missing.Kinds))
		if !slices.Equal(got, kinds) || missing.Name != name {
			t.Errorf("asked for %v %q, want %v %q", got, missing.Name, kinds, name)
		}
	}
	for _, tc := range cases {
		t.Run(tc.row, func(t *testing.T) {
			_, err := missingClassTransformer().Transform(webWithTrait(tc.trait), oam.TransformContext{Namespace: "default", Classes: tc.classes})
			check(t, err, tc.kinds, tc.alias, tc.text)
			if tc.property != "" {
				var property *oam.PropertyError
				if !errors.As(err, &property) || property.Kind != tc.property {
					t.Errorf("no *oam.PropertyError of kind %q under it: %v", tc.property, err)
				}
			}
			if tc.field != "" {
				var invalid *pkgerrors.ValidationError
				if !errors.As(err, &invalid) || invalid.Field != tc.field {
					t.Errorf("no *errors.ValidationError of field %q under it: %v", tc.field, err)
				}
			}
		})
	}

	// The engine fills or refuses `store` before the handler reads it, so only a
	// caller of the handler reaches its own refusal.
	t.Run("a handler given no store", func(t *testing.T) {
		trait := secretFrom(nil)
		err := (&traits.ExternalSecretHandler{}).Apply(&trait, stack.NewApplication("web", "default", stubConfig{}), &stack.Bundle{})
		check(t, err, []string{missingStore}, "", noStore)
	})

	// A caller of the handler can hand it a value that is no name at all.
	t.Run("a handler given what is not a name", func(t *testing.T) {
		ofWrongType := certificate("")
		ofWrongType.Properties["class"] = 5
		for _, tc := range []struct {
			trait   oam.Trait
			handler oam.TraitHandler
		}{
			{ofWrongType, &traits.CertificateHandler{}},
			{secretFrom(5), &traits.ExternalSecretHandler{}},
		} {
			err := tc.handler.Apply(&tc.trait, stack.NewApplication("web", "default", stubConfig{}), &stack.Bundle{})
			if err == nil || errors.Is(err, oam.ErrMissingClass) {
				t.Errorf("%s: err = %v, want a refusal that is not oam.ErrMissingClass", tc.trait.Type, err)
			}
		}
	})

	// A lowering rule can leave a typed nil, which names none as an absent value does.
	t.Run("a handler given a typed null", func(t *testing.T) {
		ofTypedNull := certificate("")
		ofTypedNull.Properties["class"] = []any(nil)
		err := (&traits.CertificateHandler{}).Apply(&ofTypedNull, stack.NewApplication("web", "default", stubConfig{}), &stack.Bundle{})
		check(t, err, []string{missingIssuer}, "", noIssuer)
		trait := secretFrom(map[string]any(nil))
		err = (&traits.ExternalSecretHandler{}).Apply(&trait, stack.NewApplication("web", "default", stubConfig{}), &stack.Bundle{})
		check(t, err, []string{missingStore}, "", noStore)
	})

	t.Run("a refusal for what is wrong in itself is not one", func(t *testing.T) {
		for _, trait := range []oam.Trait{certificate("fast"), secretFrom(5)} {
			_, err := missingClassTransformer().Transform(webWithTrait(trait), oam.TransformContext{Namespace: "default", Classes: []oam.ClusterClass{issuer, store}})
			if err == nil || errors.Is(err, oam.ErrMissingClass) {
				t.Errorf("%s: err = %v, want a refusal that is not oam.ErrMissingClass", trait.Type, err)
			}
		}
	})

	if err := oam.NewMissingClassError([]string{missingStore}, "vault", nil); err != nil {
		t.Errorf("a nil refusal gives %v", err)
	}
}
