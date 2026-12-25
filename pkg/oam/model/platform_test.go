package model_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/model"
)

// statedPlatform is a cluster of a test: the APIs and classes it has, the domain
// of each route alias, and its facts.
type statedPlatform struct {
	apis, classes  []string // classes as "<type> <alias>", the alias empty for any
	domains, facts map[string]string
	ambiguous      map[string]error // by alias
}

func (p statedPlatform) HasAPI(api string) bool { return slices.Contains(p.apis, api) }
func (p statedPlatform) HasClass(kind, alias string) bool {
	return slices.Contains(p.classes, kind+" "+alias)
}

func (p statedPlatform) Domain(alias string) (string, bool, error) {
	if err := p.ambiguous[alias]; err != nil {
		return "", false, err
	}
	domain, ok := p.domains[alias]
	return domain, ok, nil
}

// A platform that cannot say which class an alias comes to stops the build, a
// default in the call or not (go-kure/launcher#2170).
func TestPackage_PlatformAmbiguousDomain(t *testing.T) {
	platform := statedPlatform{ambiguous: map[string]error{"public": errors.New("two classes serve it")}}
	for _, expr := range []string{
		"platform.domain('public')",
		"platform.domain('public', 'localtest.me')",
		"platform.domain(inputs.exposure, 'localtest.me')",
	} {
		_, err := ask(t, expr, platform, map[string]any{"exposure": "public"})
		if err == nil || !strings.Contains(err.Error(), "two classes serve it") || !strings.Contains(err.Error(), "platform.domain(") {
			t.Errorf("%s: got %v", expr, err)
		}
	}
}

func (p statedPlatform) Fact(name string) (string, bool) {
	value, ok := p.facts[name]
	return value, ok
}

var stated = statedPlatform{
	apis:    []string{"postgresql.cnpg.io"},
	classes: []string{"storage.k8s.io/v1/StorageClass shared", "external-secrets.io/v1/ClusterSecretStore "},
	domains: map[string]string{"": "default.example", "public": "example.com"},
	facts:   map[string]string{"clusterName": "prod-eu-1", "custom.costCenter": "42"},
}

var exposureInputs = map[string]oam.PropertySchema{
	"exposure": {Type: oam.PropertyTypeClass, Of: []string{"gateway.networking.k8s.io/v1/Gateway", "networking.k8s.io/v1/IngressClass"}},
	"storage":  {Type: oam.PropertyTypeClass, Of: []string{"storage.k8s.io/v1/StorageClass"}},
	"host":     {Type: oam.PropertyTypeString},
	"web": {Type: oam.PropertyTypeObject, Properties: map[string]oam.PropertySchema{
		"exposure": gatewayClass,
		"tls":      {Type: oam.PropertyTypeObject, Properties: map[string]oam.PropertySchema{"exposure": gatewayClass}},
	}},
	"routes": {Type: oam.PropertyTypeObject, AdditionalPropertiesSchema: &gatewayClass},
	"zones": {Type: oam.PropertyTypeObject, AdditionalPropertiesSchema: &oam.PropertySchema{
		Type:       oam.PropertyTypeObject,
		Properties: map[string]oam.PropertySchema{"exposure": gatewayClass},
	}},
	"hosts": {Type: oam.PropertyTypeObject, AdditionalPropertiesSchema: &oam.PropertySchema{Type: oam.PropertyTypeString}},
	// The schema check lets a string declare properties, which declare nothing.
	// An expression gets as far as asking for one only where the type is not
	// checked, below an object or on a union.
	"odd": {Type: oam.PropertyTypeObject, Properties: map[string]oam.PropertySchema{
		"name": {Type: oam.PropertyTypeString, Properties: map[string]oam.PropertySchema{"exposure": gatewayClass}},
	}},
}

var gatewayClass = oam.PropertySchema{Type: oam.PropertyTypeClass, Of: []string{"gateway.networking.k8s.io/v1/Gateway"}}

// ask expands a package whose one component holds expr, and returns what it came to.
func ask(t *testing.T, expr string, platform model.Platform, inputs map[string]any) (any, error) {
	t.Helper()
	p, err := compilePackage(t, model.PackageDocument{
		Name: "shop", Version: "1.0.0",
		Inputs: exposureInputs,
		Components: []model.Component{{
			ID: "settings", Type: "configmap@v1",
			Properties: map[string]any{"data": map[string]any{"answer": "${ string(" + expr + ") }"}},
		}},
	})
	if err != nil {
		return nil, err
	}
	components, _, err := p.Expand(context.Background(), expandTransformer(t), model.PackageBuild{Name: "shop", Namespace: "shop", Inputs: inputs, Platform: platform}, nil)
	if err != nil {
		return nil, err
	}
	data, ok := components[0].Properties["data"].(map[string]any)
	if !ok {
		t.Fatalf("data is %#v", components[0].Properties["data"])
	}
	return data["answer"], nil
}

func TestPackage_Platform(t *testing.T) {
	for _, tc := range []struct {
		expr   string
		inputs map[string]any
		want   string
	}{
		{expr: "platform.hasAPI('postgresql.cnpg.io')", want: "true"},
		{expr: "platform.hasAPI('cilium.io/v2')", want: "false"},
		{expr: "platform.hasClass('storage.k8s.io/v1/StorageClass', 'shared')", want: "true"},
		{expr: "platform.hasClass('storage.k8s.io/v1/StorageClass', 'fast')", want: "false"},
		{expr: "platform.hasClass('external-secrets.io/v1/ClusterSecretStore')", want: "true"},
		{expr: "platform.hasClass('cert-manager.io/v1/ClusterIssuer')", want: "false"},
		{expr: "platform.domain('public')", want: "example.com"},
		{expr: "platform.domain('public', 'localtest.me')", want: "example.com"},
		{expr: "platform.domain('internal', 'localtest.me')", want: "localtest.me"},
		{expr: "platform.domain(inputs.exposure)", inputs: map[string]any{"exposure": "public"}, want: "example.com"},
		{expr: "platform.domain(inputs.exposure)", want: "default.example"},
		{expr: "platform.domain(inputs.web.exposure, 'localtest.me')", inputs: map[string]any{"web": map[string]any{"exposure": "internal"}}, want: "localtest.me"},
		{expr: "platform.domain(inputs.web.exposure)", inputs: map[string]any{"web": map[string]any{}}, want: "default.example"},
		// A settings group nobody wrote is there.
		{expr: "platform.domain(inputs.web.exposure)", want: "default.example"},
		// An entry of an open map has the map's entry schema, at any depth.
		{expr: "platform.domain(inputs.routes.web)", inputs: map[string]any{"routes": map[string]any{"web": "public"}}, want: "example.com"},
		{expr: "platform.domain(inputs.zones.eu.exposure)", inputs: map[string]any{"zones": map[string]any{"eu": map[string]any{"exposure": "public"}}}, want: "example.com"},
		{expr: "platform.domain(inputs.zones.eu.exposure)", inputs: map[string]any{"zones": map[string]any{"eu": map[string]any{}}}, want: "default.example"},
		{expr: "platform.fact('clusterName')", want: "prod-eu-1"},
		{expr: "platform.fact('custom/costCenter')", want: "42"},
		{expr: "platform.fact('region', 'none')", want: "none"},
		{expr: "platform.fact('custom/team', 'none')", want: "none"},
		{expr: "[1].exists(x, platform.fact('clusterName').startsWith('prod'))", want: "true"},
	} {
		t.Run(tc.expr, func(t *testing.T) {
			got, err := ask(t, tc.expr, stated, tc.inputs)
			if err != nil {
				t.Fatalf("Expand: %v", err)
			}
			if got != tc.want {
				t.Errorf("got %#v, want %q", got, tc.want)
			}
		})
	}
}

// A build with no platform is one for a cluster that states nothing.
func TestPackage_NoPlatform(t *testing.T) {
	for expr, want := range map[string]string{
		"platform.hasAPI('postgresql.cnpg.io')":                   "false",
		"platform.hasClass('storage.k8s.io/v1/StorageClass')":     "false",
		"platform.domain('public', 'localtest.me')":               "localtest.me",
		"platform.fact('clusterName', 'laptop')":                  "laptop",
		"platform.domain(inputs.exposure, 'localtest.me') + '/x'": "localtest.me/x",
	} {
		got, err := ask(t, expr, nil, nil)
		if err != nil || got != want {
			t.Errorf("%s: got %#v, %v; want %q", expr, got, err, want)
		}
	}
}

func TestPackage_PlatformMissing(t *testing.T) {
	for _, tc := range []struct {
		expr, want string
		inputs     map[string]any
	}{
		{expr: "platform.domain('internal')", want: "platform.domain('internal'): the platform file has no domain for it"},
		{expr: "platform.domain(inputs.exposure)", inputs: map[string]any{"exposure": "internal"}, want: "platform.domain(inputs.exposure): the platform file has no domain for it"},
		{expr: "platform.fact('region')", want: "platform.fact('region'): the platform file has no fact region"},
		{expr: "platform.fact('custom/team')", want: "platform.fact('custom/team'): the platform file has no fact custom/team"},
		// Below an object nobody wrote that is no settings group of the top
		// level, and at a key an open map does not hold, the read fails.
		{expr: "platform.domain(inputs.web.tls.exposure)", want: "no such key"},
		{expr: "platform.domain(inputs.routes.web)", want: "no such key"},
	} {
		t.Run(tc.expr, func(t *testing.T) {
			_, err := ask(t, tc.expr, stated, tc.inputs)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want an error holding %q", err, tc.want)
			}
			if tc.inputs != nil && strings.Contains(strings.ReplaceAll(err.Error(), "platform.domain(inputs.exposure)", ""), "internal") {
				t.Errorf("the refusal prints the value of the class input: %v", err)
			}
		})
	}
}

func TestPackage_PlatformRefusals(t *testing.T) {
	for expr, want := range map[string]string{
		"platform.hasAPI('a/b/c/d')":                                    "not a group, group/version or group/version/Kind",
		"platform.hasAPI('cilium.io/')":                                 "not a group, group/version or group/version/Kind",
		"platform.hasAPI(self.name)":                                    "an argument is a literal string",
		"platform.hasClass('StorageClass')":                             "no class type \"StorageClass\"",
		"platform.hasClass('storage.k8s.io/v1/StorageClass', 'public')": "takes no alias \"public\"",
		"platform.domain('fast')":                                       "takes no alias \"fast\"",
		"platform.domain('public', self.name)":                          "an argument is a literal string",
		"platform.domain(inputs.host)":                                  "inputs.host is no input of type class",
		"platform.domain(inputs.hosts.web)":                             "inputs.hosts.web is no input of type class",
		"platform.domain(inputs.odd.name.exposure)":                     "inputs.odd.name.exposure is no input of type class",
		"platform.domain(inputs.storage)":                               "inputs.storage has no domain",
		"platform.domain(inputs.exposure + 'x')":                        "a literal alias or an input of type class",
		"platform.fact('clustername')":                                  "no well-known fact \"clustername\"",
		"platform.fact('custom/')":                                      "no well-known fact \"custom/\"",
		"platform.fact(inputs.host)":                                    "an argument is a literal string",
		"cel.bind(f, 'clusterName', platform.fact(f))":                  "an argument is a literal string",
		"platform.hasClass('storage.k8s.io/v1/StorageClass', '')":       "takes no alias \"\"",
	} {
		t.Run(expr, func(t *testing.T) {
			_, err := ask(t, expr, stated, nil)
			if !errors.Is(err, model.ErrInvalid) || !strings.Contains(err.Error(), want) {
				t.Fatalf("got %v, want a refusal of the format holding %q", err, want)
			}
		})
	}
}

// A `when` that asks the platform is a condition another component can test, as
// one that reads an input is.
func TestPackage_PlatformWhenGuard(t *testing.T) {
	const when = "${ platform.hasAPI('postgresql.cnpg.io') }"
	p, err := compilePackage(t, model.PackageDocument{
		Name: "shop", Version: "1.0.0",
		Components: []model.Component{
			configMapEntry("always", "", "here"),
			{ID: "scrape", Type: "configmap@v1", When: when, Properties: map[string]any{"data": map[string]any{"a": "b"}}},
			{ID: "settings", Type: "configmap@v1", When: when, Properties: map[string]any{"data": map[string]any{"of": "${ components.scrape.name }"}}},
		},
	})
	if err != nil {
		t.Fatalf("CompilePackage: %v", err)
	}
	for _, tc := range []struct {
		platform model.Platform
		want     int
	}{{stated, 3}, {nil, 1}} {
		components, _, err := p.Expand(context.Background(), expandTransformer(t), model.PackageBuild{Name: "shop", Namespace: "shop", Platform: tc.platform}, nil)
		if err != nil || len(components) != tc.want {
			t.Errorf("got %d components, %v; want %d", len(components), err, tc.want)
		}
	}
}

func TestPackage_PlatformNotInAModel(t *testing.T) {
	m := &model.Model{
		Metadata: model.Metadata{Name: "m", Version: "1"},
		Spec: model.Spec{Components: []model.Component{{
			ID: "settings", Type: "configmap@v1",
			Properties: map[string]any{"data": map[string]any{"a": "${ platform.fact('clusterName') }"}},
		}}},
	}
	_, err := model.Compile(m)
	if !errors.Is(err, model.ErrInvalid) || !strings.Contains(err.Error(), "platform.fact is read only by a package") {
		t.Fatalf("got %v", err)
	}
}
