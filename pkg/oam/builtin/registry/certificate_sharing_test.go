package registry_test

import (
	"fmt"
	"maps"
	"reflect"
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"
	networkingv1 "k8s.io/api/networking/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/registry"
)

// These tests pin that the certificate two Ingresses of one host name share
// (go-kure/launcher#2168) is shared through what a consumer does around the
// built-in handlers.

// consumedIngress is the ingress handler as a consumer wraps it: before writes
// into a component's trait, and the config it leaves remembers what it first
// generated.
type consumedIngress struct {
	oam.TraitHandler
	before func(component string, properties map[string]any)
}

func (h consumedIngress) Apply(trait *oam.Trait, app *stack.Application, bundle *stack.Bundle) error {
	copied := *trait
	copied.Properties = maps.Clone(trait.Properties)
	if h.before != nil {
		h.before(app.Name, copied.Properties)
	}
	count := len(bundle.Applications)
	if err := h.TraitHandler.Apply(&copied, app, bundle); err != nil {
		return err
	}
	for _, sub := range bundle.Applications[count:] {
		sub.Config = &rememberedConfig{inner: sub.Config}
	}
	return nil
}

type rememberedConfig struct {
	inner   stack.ApplicationConfig
	objects []*client.Object
}

func (c *rememberedConfig) Generate(app *stack.Application) ([]*client.Object, error) {
	if c.objects == nil {
		objects, err := c.inner.Generate(app)
		if err != nil {
			return nil, err
		}
		c.objects = objects
	}
	return c.objects, nil
}

func (c *rememberedConfig) WrappedApplicationConfig() stack.ApplicationConfig { return c.inner }

// consumedCertificates builds web and api, each with one expose trait of the
// given host names, api on /api, and says what each Ingress asks for and what
// the report says of certificates.
func consumedCertificates(t *testing.T, webHosts, apiHosts []any, before func(string, map[string]any), naming func(oam.NameRequest) (string, bool)) (map[string]string, []string) {
	t.Helper()
	tr := oam.NewTransformer(registry.ComponentHandlers(), nil)
	for _, r := range registry.ComponentLoweringRules() {
		tr.RegisterBuiltinComponentLowering(r)
	}
	for name, h := range registry.TraitHandlers() {
		if name == "ingress" {
			h = consumedIngress{TraitHandler: h, before: before}
		}
		tr.RegisterBuiltinTrait(name, h)
	}
	for name, h := range registry.PolicyHandlers() {
		tr.RegisterPolicy(name, h)
	}
	for _, r := range registry.TraitLoweringRules() {
		tr.RegisterBuiltinTraitLowering(r)
	}
	var lines []string
	tr.SetWarningHandler(func(line string) {
		if strings.Contains(line, "certificates (") {
			lines = append(lines, line)
		}
	})

	component := func(name string, props map[string]any) oam.Component {
		return oam.Component{
			Name: name, Type: "webservice",
			Properties: map[string]any{"image": "ghcr.io/example/" + name + ":v1.0.0", "port": 8080},
			Traits:     []oam.Trait{{Type: "expose", Properties: props}},
		}
	}
	cluster, _, err := tr.TransformWithPolicy(&oam.Application{
		APIVersion: oam.SupportedAPIVersion,
		Kind:       "Application",
		Metadata:   oam.Metadata{Name: "my-app", Namespace: "default"},
		Spec: oam.ApplicationSpec{Components: []oam.Component{
			component("web", map[string]any{"hostnames": webHosts}),
			component("api", map[string]any{"hostnames": apiHosts, "path": "/api"}),
		}},
	}, oam.TransformContext{Namespace: "default", Naming: naming, Classes: []oam.ClusterClass{
		{Name: "nginx", Type: "networking.k8s.io/v1/IngressClass", Default: true},
		{Name: "le", Type: "cert-manager.io/v1/ClusterIssuer", Default: true},
	}})
	if err != nil {
		t.Fatalf("TransformWithPolicy: %v", err)
	}
	apps, err := oam.GenerateApplications(cluster)
	if err != nil {
		t.Fatalf("GenerateApplications: %v", err)
	}
	out := map[string]string{}
	for _, app := range apps {
		for _, obj := range app.Objects {
			ingress, ok := (*obj).(*networkingv1.Ingress)
			if !ok {
				continue
			}
			var entries []string
			for _, entry := range ingress.Spec.TLS {
				entries = append(entries, fmt.Sprintf("%s(%s)", entry.SecretName, strings.Join(entry.Hosts, " ")))
			}
			if issuer, ok := ingress.Annotations["cert-manager.io/cluster-issuer"]; ok {
				entries = append(entries, "asks "+issuer)
			}
			out[ingress.Name] = strings.Join(entries, " ")
		}
	}
	return out, lines
}

func TestCertificateSharing_ThroughAConsumer(t *testing.T) {
	a := []any{"a.example.com"}
	both := []any{"a.example.com", "b.example.com"}
	// A rule of the consumer's writes a TLS entry beside the managed one.
	extraOnWeb := func(component string, properties map[string]any) {
		if component == "web" {
			properties["tls"] = []any{map[string]any{"hosts": []any{"d.example.com"}, "secretName": "extra"}}
		}
	}
	naming := func(r oam.NameRequest) (string, bool) {
		return r.Component + "-certificate", r.Role == oam.NameRoleTLSSecret
	}
	cases := []struct {
		name     string
		web, api []any
		before   func(string, map[string]any)
		naming   func(oam.NameRequest) (string, bool)
		want     map[string]string
		lines    []string
	}{
		{
			name: "a wrapper that remembers what it generated", web: a, api: a,
			want: map[string]string{"web": "web-tls(a.example.com) asks le", "api": "web-tls(a.example.com)"},
		},
		{
			name: "another TLS entry is kept, and joined", web: a, api: a, before: extraOnWeb,
			want: map[string]string{
				"web": "extra(d.example.com) web-tls(a.example.com) asks le",
				"api": "web-tls(a.example.com)",
			},
		},
		{
			name: "another TLS entry never joins", web: a, api: both, before: extraOnWeb,
			want: map[string]string{
				"web": "extra(d.example.com) web-tls(a.example.com) asks le",
				"api": "api-tls(a.example.com b.example.com) asks le",
			},
			lines: []string{`hostname "a.example.com" gets two certificates (component "web", component "api"); to make them one, remove the other tls entries of component "web"`},
		},
		{
			name: "a name the Naming hook gave is replaced", web: a, api: a, naming: naming,
			want: map[string]string{"web": "web-certificate(a.example.com) asks le", "api": "web-certificate(a.example.com)"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, lines := consumedCertificates(t, tc.web, tc.api, tc.before, tc.naming)
			if !maps.Equal(got, tc.want) {
				t.Errorf("certificates = %v, want %v", got, tc.want)
			}
			if !reflect.DeepEqual(lines, tc.lines) {
				t.Errorf("lines = %q, want %q", lines, tc.lines)
			}
		})
	}
}
