package traits_test

import (
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
	"github.com/go-kure/launcher/pkg/oam/builtin/traits"
)

// go-kure/launcher#2131: a refused host name is not printed, as for certificate
// names. The refusal names the field, the entry and the rule.

const (
	upperRule = "upper case, which Kubernetes refuses: write the host name in lower case"
	nameRule  = "not a host name Kubernetes takes: "
	ipRule    = "an IP address, and this takes a host name"
)

// hiddenHosts are refused values with the parts of each that no refusal holds.
var hiddenHosts = []struct {
	name, host, rule string
	hidden           []string
}{
	{"a url with a password", "https://user:pa55word@x.example.com", nameRule, []string{"pa55word", "user:"}},
	{"a token in upper case", "TOKEN-A1B2C3.example.com", upperRule, []string{"TOKEN-A1B2C3", "token-a1b2c3"}},
	{"an address", "10.1.2.3", ipRule, []string{"10.1.2.3"}},
}

func requireHidden(t *testing.T, err error, want string, hidden []string) {
	t.Helper()
	if err == nil {
		t.Fatalf("no error, want one that says %q", want)
	}
	if !strings.Contains(err.Error(), want) {
		t.Errorf("error = %q\nwant it to contain %q", err, want)
	}
	for _, value := range hidden {
		if strings.Contains(err.Error(), value) {
			t.Errorf("error = %q\nholds %q", err, value)
		}
	}
}

func TestRouteHostNameRefusalDoesNotPrintTheName(t *testing.T) {
	entries := map[string]string{
		"expose ingress hostnames": "hostnames[0]: ",
		"expose ingress rules":     "rules[0].host: ",
		"expose gateway hostnames": "hostnames[0]: ",
		"ingress rule host":        "rules[0].host: ",
		"ingress tls host":         "tls[0].hosts[0]: ",
		"httproute hostnames":      "hostnames[0]: ",
		"httproute redirect":       "requestRedirect.hostname: ",
		"httproute rewrite":        "urlRewrite.hostname: ",
	}
	for _, place := range hostPlaces {
		for _, tc := range hiddenHosts {
			if place.ip && tc.rule == ipRule {
				continue
			}
			t.Run(place.name+"/"+tc.name, func(t *testing.T) {
				_, _, err := silentRoute(place.classes(), place.trait, place.props(tc.host))
				requireHidden(t, err, entries[place.name]+tc.rule, tc.hidden)
			})
		}
	}
}

// The entry is counted in the list as the author wrote it.
func TestRouteHostNameRefusalNamesTheEntry(t *testing.T) {
	const bad = "Hello.example.com"
	good := obj{"host": "a.example.com", "paths": list{obj{}}}
	wrong := obj{"host": bad, "paths": list{obj{}}}
	for _, tc := range []struct {
		name, trait string
		props       obj
		entry       string
	}{
		{"expose hostnames", "expose", obj{"hostnames": list{"a.example.com", "b.example.com", bad}}, "hostnames[2]: "},
		{"expose rules", "expose", obj{"rules": list{good, wrong}}, "rules[1].host: "},
		{"ingress rules", "ingress", obj{"rules": list{good, wrong}}, "rules[1].host: "},
		{"ingress tls", "ingress", obj{"rules": appRules(), "tls": list{
			obj{"hosts": list{"a.example.com"}, "secretName": "a"},
			obj{"hosts": list{"a.example.com", bad}, "secretName": "b"},
		}}, "tls[1].hosts[1]: "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := silentRoute(ingressClasses(), tc.trait, tc.props)
			requireHidden(t, err, tc.entry+upperRule, []string{bad, "hello.example.com"})
		})
	}
}

func TestIngressManagedTLSHostRefusalDoesNotPrintTheName(t *testing.T) {
	for _, tc := range hiddenHosts {
		if tc.rule == ipRule {
			continue
		}
		t.Run(tc.name, func(t *testing.T) {
			_, err := appliedIngress(t, ingressTraitWith(map[string]any{
				"managedTLS": map[string]any{"hosts": []any{"a.example.com", tc.host}},
			}))
			requireHidden(t, err, "managedTLS.hosts[1]: "+tc.rule, tc.hidden)
		})
	}
}

// redirectTo is a path or a host name, so a value that is neither is not printed,
// and neither is a hostnames entry it differs from only in case.
func TestExposeRedirectRefusalDoesNotPrintTheHost(t *testing.T) {
	const form = `redirectTo: write a path that starts with "/", or a full host name`
	for _, tc := range []struct {
		name, host, to, want string
		hidden               []string
	}{
		{"a url with a password", "a.example.com", "https://user:pa55word@x.example.com", form, []string{"pa55word", "user:"}},
		{"a token in upper case", "a.example.com", "TOKEN-A1B2C3.example.com", form, []string{"TOKEN-A1B2C3", "token-a1b2c3"}},
		{"an address", "a.example.com", "10.1.2.3", form, []string{"10.1.2.3"}},
		{"a host in upper case", "TOKEN-A1B2C3.example.com", "token-a1b2c3.example.com",
			"hostnames[0]: " + upperRule, []string{"TOKEN-A1B2C3", "token-a1b2c3"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Not silentRoute: a route that redirects takes no servicePort.
			tr := oam.NewTransformer(map[string]oam.ComponentHandler{"deployment": &components.DeploymentHandler{}}, nil)
			tr.RegisterBuiltinTrait("httproute", &traits.HTTPRouteHandler{})
			tr.RegisterBuiltinTrait("ingress", &traits.IngressHandler{})
			tr.RegisterBuiltinTraitLowering(traits.ExposeRule{})
			_, err := tr.Transform(&oam.Application{
				APIVersion: oam.SupportedAPIVersion, Kind: "Application",
				Metadata: oam.Metadata{Name: "a", Namespace: "default"},
				Spec: oam.ApplicationSpec{Components: []oam.Component{{
					Name: "web", Type: "deployment",
					Properties: obj{"template": obj{"spec": obj{"containers": list{obj{"name": "c", "image": "nginx:1.25"}}}}},
					Traits: []oam.Trait{{Type: "expose", Properties: obj{
						"hostnames": list{tc.host}, "redirectTo": tc.to,
					}}},
				}}},
			}, oam.TransformContext{Namespace: "default", Classes: ingressClasses()})
			requireHidden(t, err, tc.want, tc.hidden)
		})
	}
}

// A name of the server-alias annotation gets no check of its form, so it is
// printed only where it has the form of a host name.
func TestServerAliasRefusalPrintsHostNamesOnly(t *testing.T) {
	const (
		tail    = ` of annotation ` + aliasKey
		classOf = ` the class "nginx"`
		stated  = ` (hostnames: *.example.com)`
	)
	outside := func(n string) string {
		return "server name " + n + " (counted from 1)" + tail + " is not one" + classOf + " accepts" + stated
	}
	pattern := func(n string) string {
		return "server name " + n + " (counted from 1)" + tail +
			" is a pattern, which cannot be compared with the host names of" + classOf + stated
	}
	for _, traitType := range []string{"ingress", "expose"} {
		for _, tc := range []struct {
			name, alias, want string
			hidden            []string
		}{
			{"a url", "api.example.com, https://user:pa55word@x.other.org", outside("2"), []string{"pa55word"}},
			{"a token in upper case", "TOKEN-A1B2C3.other.org", outside("1"), []string{"TOKEN-A1B2C3", "token-a1b2c3"}},
			{"an address", ",10.1.2.3", outside("2"), []string{"10.1.2.3"}},
			{"a dotted url", ".user:pa55word@other.org", outside("1"), []string{"pa55word"}},
			{"a regular expression", "api.example.com,~pa55word", pattern("2"), []string{"pa55word"}},
			{"a trailing wildcard", "pa55word.*", pattern("1"), []string{"pa55word"}},
		} {
			t.Run(traitType+"/"+tc.name, func(t *testing.T) {
				classes := hostClasses(ingressClasses(), "*.example.com")
				_, _, err := silentRoute(classes, traitType, aliasRoute(traitType, tc.alias))
				requireHidden(t, err, tc.want, tc.hidden)
			})
		}
	}
}
