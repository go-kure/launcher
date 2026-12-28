package traits_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// go-kure/launcher#2131: a host name Kubernetes refuses stops the build.

// hostPlaces are the places a route trait takes a host name. wildcard says that
// the place takes "*.example.com", ip that it takes an IP address.
var hostPlaces = []struct {
	name     string
	trait    string
	classes  func(...string) []oam.ClusterClass
	props    func(host string) obj
	wildcard bool
	ip       bool
}{
	{name: "expose ingress hostnames", trait: "expose", classes: ingressClasses, wildcard: true,
		props: func(h string) obj { return obj{"hostnames": list{h}} }},
	{name: "expose ingress rules", trait: "expose", classes: ingressClasses, wildcard: true,
		props: func(h string) obj { return obj{"rules": list{obj{"host": h, "paths": list{obj{}}}}} }},
	{name: "expose gateway hostnames", trait: "expose", classes: gatewayClasses, wildcard: true,
		props: func(h string) obj { return obj{"hostnames": list{h}} }},
	{name: "ingress rule host", trait: "ingress", classes: ingressClasses, wildcard: true,
		props: func(h string) obj { return obj{"rules": list{obj{"host": h, "paths": list{obj{}}}}} }},
	{name: "ingress tls host", trait: "ingress", classes: ingressClasses, wildcard: true, ip: true,
		props: func(h string) obj {
			return obj{"rules": appRules(), "tls": list{obj{"hosts": list{h}, "secretName": "certs"}}}
		}},
	{name: "httproute hostnames", trait: "httproute", classes: gatewayClasses, wildcard: true,
		props: func(h string) obj { return obj{"hostnames": list{h}, "rules": list{obj{}}} }},
	{name: "httproute redirect", trait: "httproute", classes: gatewayClasses,
		props: func(h string) obj {
			return obj{"rules": list{obj{"backendRefs": list{}, "filters": list{obj{
				"type": "RequestRedirect", "requestRedirect": obj{"hostname": h}}}}}}
		}},
	{name: "httproute rewrite", trait: "httproute", classes: gatewayClasses,
		props: func(h string) obj {
			return obj{"rules": list{obj{"filters": list{obj{
				"type": "URLRewrite", "urlRewrite": obj{"hostname": h}}}}}}
		}},
}

func TestRouteHostNameKubernetesRefuses(t *testing.T) {
	refused := func(host string) string {
		return fmt.Sprintf("host %q is not a name Kubernetes takes", host)
	}
	upper := `host "Hello.Example.com" has upper case, which Kubernetes refuses: write "hello.example.com"`
	for _, place := range hostPlaces {
		cases := map[string]string{
			"hello.example.com":     "",
			"Hello.Example.com":     upper,
			"he_llo.example.com":    refused("he_llo.example.com"),
			"a..example.com":        refused("a..example.com"),
			"https://x.example.com": refused("https://x.example.com"),
			"-x.example.com":        refused("-x.example.com"),
			"x.example.com.":        refused("x.example.com."),
			"*.*.example.com":       refused("*.*.example.com"),
			"*.example.com":         refused("*.example.com"),
			"10.0.0.1":              `host "10.0.0.1" is an IP address`,
		}
		if place.wildcard {
			cases["*.example.com"] = ""
		}
		if place.ip {
			cases["10.0.0.1"] = ""
		}
		for host, want := range cases {
			t.Run(place.name+"/"+host, func(t *testing.T) {
				_, _, err := silentRoute(place.classes(), place.trait, place.props(host))
				switch {
				case want == "" && err != nil:
					t.Fatal(err)
				case want != "" && (err == nil || !strings.Contains(err.Error(), want)):
					t.Errorf("error = %v\nwant it to contain %s", err, want)
				}
			})
		}
	}
}

// An address the class would accept is still no host name, and one the class
// refuses is told what is wrong with the name first.
func TestRouteHostNameIsReadBeforeTheClass(t *testing.T) {
	for _, host := range []string{"https://x.example.com", "Hello.Other.net"} {
		for _, classes := range []func(...string) []oam.ClusterClass{ingressClasses, gatewayClasses} {
			_, _, err := silentRoute(hostClasses(classes(), "*.example.com"), "expose", obj{"hostnames": list{host}})
			if err == nil || strings.Contains(err.Error(), "accepts") || !strings.Contains(err.Error(), "Kubernetes") {
				t.Errorf("%q: error = %v\nwant the refusal of the name, not of the class", host, err)
			}
		}
	}
}
