package components_test

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

// The issuer kinds publish the fields of certv1.IssuerSpec to the full depth
// (go-kure/launcher#2069).

// issuerWith is an ACME issuer with one solver.
func issuerWith(solver map[string]any) map[string]any {
	return map[string]any{"acme": map[string]any{
		"server":              "https://acme.example.com/directory",
		"privateKeySecretRef": map[string]any{"name": "account"},
		"solvers":             []any{solver},
	}}
}

// issuerSolver is the schema of one ACME solver of the issuer kind h.
func issuerSolver(t *testing.T, h oam.PropertySchemaProvider) oam.PropertySchema {
	t.Helper()
	solvers := h.PropertySchema()["acme"].Properties["solvers"]
	if solvers.Items == nil {
		t.Fatal("acme.solvers publishes no list")
	}
	return *solvers.Items
}

var issuerKinds = map[string]interface {
	oam.ComponentHandler
	oam.PropertySchemaProvider
}{
	"issuer":        &components.IssuerHandler{},
	"clusterissuer": &components.ClusterIssuerHandler{},
}

// certBuild builds a one-component Application as kurel does: the authored
// properties are held to the schema, then the transform runs.
func certBuild(componentType string, h oam.ComponentHandler, props map[string]any) error {
	tr := oam.NewTransformer(map[string]oam.ComponentHandler{componentType: h}, nil)
	app, err := tr.ValidateAuthoredProperties(mfApp(componentType, props))
	if err != nil {
		return err
	}
	_, err = pvTransform(componentType, h, app.Spec.Components[0].Properties, nil)
	return err
}

func TestCertManagerSchemas_DNS01NamesItsProviders(t *testing.T) {
	want := []string{"acmeDNS", "akamai", "azureDNS", "cloudDNS", "cloudflare", "digitalocean", "rfc2136", "route53", "webhook"}
	for kind, h := range issuerKinds {
		dns01 := issuerSolver(t, h).Properties["dns01"].Properties
		got := slices.Sorted(maps.Keys(dns01))
		for _, name := range want {
			if !slices.Contains(got, name) {
				t.Errorf("%s: acme.solvers[].dns01 publishes %v, without %s", kind, got, name)
			}
		}
	}
}

func TestCertManagerSchemas_RefuseAValueOutsideACRDSet(t *testing.T) {
	props := issuerWith(map[string]any{"dns01": map[string]any{
		"cnameStrategy": "Sometimes",
		"cloudflare":    map[string]any{"apiTokenSecretRef": map[string]any{"name": "token"}},
	}})
	for kind, h := range issuerKinds {
		err := certBuild(kind, h, props)
		if err == nil || !strings.Contains(err.Error(), "acme.solvers[0].dns01.cnameStrategy") || !strings.Contains(err.Error(), "not in allowed set") {
			t.Errorf("%s: got %v, want the value at acme.solvers[0].dns01.cnameStrategy refused", kind, err)
		}
	}
}

// The CRDs put no set on any field of a solver's pod template, or on its
// serviceType, so none is published and the build takes what the document says.
// cert-manager's webhook still holds serviceType to "", ClusterIP and NodePort.
func TestCertManagerSchemas_PodTemplateTakesWhatTheCRDTakes(t *testing.T) {
	for kind, h := range issuerKinds {
		http01 := issuerSolver(t, h).Properties["http01"].Properties
		for _, solver := range []string{"ingress", "gatewayHTTPRoute"} {
			node := http01[solver].Properties
			tolerations := node["podTemplate"].Properties["spec"].Properties["tolerations"]
			if tolerations.Items == nil {
				t.Errorf("%s: %s publishes no pod template toleration", kind, solver)
				continue
			}
			operator, ok := tolerations.Items.Properties["operator"]
			if !ok || operator.Enum != nil {
				t.Errorf("%s: %s toleration operator published %t with set %v, want a field with no set", kind, solver, ok, operator.Enum)
			}
			serviceType, ok := node["serviceType"]
			if !ok || serviceType.Enum != nil {
				t.Errorf("%s: %s.serviceType published %t with set %v, want a field with no set", kind, solver, ok, serviceType.Enum)
			}

			route := map[string]any{
				"serviceType": "Anything",
				"podTemplate": map[string]any{"spec": map[string]any{
					"tolerations": []any{map[string]any{"key": "k", "operator": "Whatever"}},
				}},
			}
			if solver == "gatewayHTTPRoute" {
				route["parentRefs"] = []any{map[string]any{"name": "edge"}}
			}
			if err := certBuild(kind, h, issuerWith(map[string]any{"http01": map[string]any{solver: route}})); err != nil {
				t.Errorf("%s: %s: %v", kind, solver, err)
			}
		}
	}
}

// webhook.config is any JSON value. A node of type object would refuse the
// scalar the API takes, so the schema declares none and webhook stays open. The
// build still refuses a null element of a list there, as anywhere below
// properties.
func TestCertManagerSchemas_WebhookConfigTakesAnyJSON(t *testing.T) {
	for kind, h := range issuerKinds {
		webhook := issuerSolver(t, h).Properties["dns01"].Properties["webhook"]
		if _, ok := webhook.Properties["config"]; ok || !webhook.AdditionalProperties || webhook.Properties["solverName"].Type != oam.PropertyTypeString {
			t.Errorf("%s: webhook = open %t, config declared %t, want an open object with solverName and no config node", kind, webhook.AdditionalProperties, ok)
		}
		for _, config := range []any{map[string]any{"a": 1}, "abc", []any{"a"}, 3, true} {
			props := issuerWith(map[string]any{"dns01": map[string]any{"webhook": map[string]any{
				"groupName": "acme.example.com", "solverName": "solver", "config": config,
			}}})
			if err := certBuild(kind, h, props); err != nil {
				t.Errorf("%s: config %v: %v", kind, config, err)
			}
		}
	}
}

// The sets launcher states by hand still list what they listed, MLDSA among them.
func TestCertManagerSchemas_HandSetValuesStillBuild(t *testing.T) {
	spec := (&components.CertificateHandler{}).PropertySchema()
	for name, tc := range map[string]struct {
		node  oam.PropertySchema
		set   []any
		extra map[string]any
	}{
		"an algorithm behind a feature gate": {
			spec["privateKey"].Properties["algorithm"], []any{"ECDSA", "Ed25519", "MLDSA", "RSA", ""},
			map[string]any{"privateKey": map[string]any{"algorithm": "MLDSA"}},
		},
		"an empty encoding": {
			spec["privateKey"].Properties["encoding"], []any{"PKCS1", "PKCS8", ""},
			map[string]any{"privateKey": map[string]any{"encoding": ""}},
		},
		"a rotation policy": {
			spec["privateKey"].Properties["rotationPolicy"], []any{"Always", "Never", ""},
			map[string]any{"privateKey": map[string]any{"rotationPolicy": "Never"}},
		},
		"an output format": {
			spec["additionalOutputFormats"].Items.Properties["type"], []any{"CombinedPEM", "DER", ""},
			map[string]any{"additionalOutputFormats": []any{map[string]any{"type": "CombinedPEM"}}},
		},
		"a renewal policy": {
			spec["renewal"].Properties["policy"], []any{"Disabled", "RenewBefore", ""},
			map[string]any{"renewal": map[string]any{"policy": "Disabled"}},
		},
	} {
		if !slices.Equal(tc.node.Enum, tc.set) {
			t.Errorf("%s: the set is %q, want %q", name, tc.node.Enum, tc.set)
		}
		props := map[string]any{
			"secretName": "web-tls",
			"issuerRef":  map[string]any{"name": "ca"},
			"dnsNames":   []any{"a.example.com"},
		}
		maps.Copy(props, tc.extra)
		if err := certBuild("certificate", &components.CertificateHandler{}, props); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}
