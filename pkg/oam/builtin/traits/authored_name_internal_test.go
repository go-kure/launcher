package traits

import (
	"maps"
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"

	"github.com/go-kure/launcher/pkg/oam"
)

// appliedSubApplicationName applies a trait to component "web" and returns the
// name of the one sub-application it adds, which is the name of its object.
func appliedSubApplicationName(h oam.TraitHandler, props map[string]any) (string, error) {
	bundle := &stack.Bundle{}
	app := stack.NewApplication("web", "ns", &mockServicePortConfig{port: 80})
	if err := h.Apply(&oam.Trait{Properties: props}, app, bundle); err != nil {
		return "", err
	}
	return bundle.Applications[len(bundle.Applications)-1].Name, nil
}

// with returns a copy of props with key set to value.
func with(props map[string]any, key, value string) map[string]any {
	out := maps.Clone(props)
	out[key] = value
	return out
}

// TestAuthoredObjectName_UsedAsWrittenOrRefused covers every trait property
// whose authored value becomes an object's name (go-kure/launcher#787): a name
// that is a valid object name is used as written, at the full 253 characters
// too; one that is too long or has a character an object name cannot hold is
// refused with the property in the error, never shortened or passed on for the
// API server to refuse. An authored empty string is refused as well. A
// configmap trait's `name` is held to the same rule, and its object is named
// `<component>-<name>` (go-kure/launcher#2075).
func TestAuthoredObjectName_UsedAsWrittenOrRefused(t *testing.T) {
	app := stack.NewApplication("web", "ns", nil)
	volsync := map[string]any{"sourcePVC": "data", "schedule": "0 3 * * *"}
	certificate := map[string]any{
		"name":     "tls",
		"class":    "ca",
		"dnsNames": []any{"example.com"},
	}
	externalSecret := map[string]any{
		"secretName": "creds",
		"store":      "vault",
		"remoteRef":  map[string]any{"key": "prod/db"},
	}
	cilium := map[string]any{
		"endpointSelector": map[string]any{},
		"egress":           []any{map[string]any{"toEntities": []any{"world"}}},
	}

	sites := []struct {
		site     string
		property string
		use      func(value string) (string, error)
		// composed marks an object named after the component and the value.
		composed bool
	}{
		{site: "volsync repository Secret", property: "repository", use: func(v string) (string, error) {
			c, err := (&VolSyncHandler{}).parseProperties(with(volsync, "repository", v), app)
			if err != nil {
				return "", err
			}
			return c.Repository, nil
		}},
		{site: "volsync source claim", property: "sourcePVC", use: func(v string) (string, error) {
			c, err := (&VolSyncHandler{}).parseProperties(with(volsync, "sourcePVC", v), app)
			if err != nil {
				return "", err
			}
			return c.SourcePVC, nil
		}},
		{site: "certificate Certificate and Secret", property: "name", use: func(v string) (string, error) {
			c, err := (&CertificateHandler{}).parseProperties(with(certificate, "name", v), "", app)
			if err != nil {
				return "", err
			}
			return c.SecretName, nil
		}},
		{site: "external-secret ExternalSecret", property: "secretName", use: func(v string) (string, error) {
			c, err := (&ExternalSecretHandler{}).parseProperties(with(externalSecret, "secretName", v), app)
			if err != nil {
				return "", err
			}
			return c.SecretName, nil
		}},
		{site: "external-secret produced Secret", property: "targetSecretName", use: func(v string) (string, error) {
			c, err := (&ExternalSecretHandler{}).parseProperties(with(externalSecret, "targetSecretName", v), app)
			if err != nil {
				return "", err
			}
			return c.TargetSecretName, nil
		}},
		{site: "cilium-networkpolicy CiliumNetworkPolicy", property: "name", use: func(v string) (string, error) {
			c, err := (&CiliumNetworkPolicyHandler{}).parseProperties(with(cilium, "name", v), app)
			if err != nil {
				return "", err
			}
			return c.Name, nil
		}},
		{site: "configmap ConfigMap", property: "name", composed: true, use: func(v string) (string, error) {
			return appliedSubApplicationName(&ConfigMapHandler{},
				map[string]any{"name": v, "data": map[string]any{"key": "val"}})
		}},
		{site: "ingress Ingress", property: "name", use: func(v string) (string, error) {
			return appliedSubApplicationName(&IngressHandler{}, with(plainIngressProps(), "name", v))
		}},
		{site: "httproute HTTPRoute", property: "name", use: func(v string) (string, error) {
			return appliedSubApplicationName(&HTTPRouteHandler{}, with(plainHTTPRouteProps(), "name", v))
		}},
	}

	fits := strings.Repeat("a", oam.ShortenLimitSubdomain)
	refused := map[string]string{
		"one character too long":    fits + "a",
		"an upper-case character":   "Web",
		"an underscore":             "web_tls",
		"a trailing hyphen":         "web-",
		"a slash":                   "team/web",
		"an empty DNS label (a..b)": "a..b",
	}
	for _, s := range sites {
		t.Run(s.site, func(t *testing.T) {
			for _, name := range []string{"web-tls", "a.b", fits} {
				want := name
				if s.composed {
					var err error
					if want, err = oam.GeneratedName("web", name); err != nil {
						t.Fatal(err)
					}
				}
				got, err := s.use(name)
				if err != nil {
					t.Errorf("%s = %q: %v, want it accepted", s.property, name, err)
				} else if got != want {
					t.Errorf("%s = %q was used as %q, want %q", s.property, name, got, want)
				}
			}
			for why, name := range refused {
				_, err := s.use(name)
				if err == nil {
					t.Errorf("%s with %s (%q) was accepted, want it refused", s.property, why, name)
					continue
				}
				if !strings.Contains(err.Error(), s.property+" ") || !strings.Contains(err.Error(), "DNS-1123 subdomain") {
					t.Errorf("%s with %s: error %q, want it to name the property and the rule", s.property, why, err)
				}
			}
			// The empty string is authored too: it is refused, never read
			// as a request for the default name.
			if got, err := s.use(""); err == nil {
				t.Errorf("%s = \"\" was accepted and gave %q, want it refused", s.property, got)
			} else if !strings.Contains(err.Error(), s.property) {
				t.Errorf("%s = \"\": error %q, want it to name the property", s.property, err)
			}
		})
	}
}

// A whole name a lowering rule set (oam.Trait.SetObjectName) is held to the
// name rule, as the trait's `name` is: it is the object's metadata.name.
func TestTraitObjectName_AWholeNameIsHeldToTheNameRule(t *testing.T) {
	for _, whole := range []string{"BAD_NAME", strings.Repeat("a", 254)} {
		trait := &oam.Trait{}
		trait.SetObjectName(whole)
		if _, err := traitObjectName(trait, "web", "config"); err == nil || !strings.Contains(err.Error(), "SetObjectName") {
			t.Errorf("SetObjectName(%q): err = %v, want a refusal that names SetObjectName", whole, err)
		}
	}
}
