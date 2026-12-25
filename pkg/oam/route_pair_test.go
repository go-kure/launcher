package oam

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

// An IngressClass and a Gateway may serve one alias (go-kure/launcher#2170):
// every reader of the classes takes the type of the default route class, or
// stops where there is none.
func TestRouteAlias_ServedByBothTypes(t *testing.T) {
	web := ClusterClass{Name: "web", Type: ingressClassKind, Serves: []string{"public"}, Hostnames: []string{"*.web.example"}}
	edge := ClusterClass{Name: "edge", Type: gatewayKind, Namespace: "infra", TLS: "gateway", Serves: []string{"public"}, Hostnames: []string{"*.edge.example"}}
	// Another class of the route types, which is the default and serves nothing.
	spare := ClusterClass{Name: "spare", Type: gatewayKind, Namespace: "infra", TLS: "gateway", Default: true}
	both := RouteClassTypes()

	for _, swapped := range []bool{false, true} {
		for _, tc := range []struct{ def, want, domain string }{
			{"web", "web", "web.example"},
			{"edge", "edge", "edge.example"},
			{"spare", "edge", "edge.example"},
			{"", "", ""},
		} {
			t.Run(fmt.Sprintf("default %q, swapped=%t", tc.def, swapped), func(t *testing.T) {
				first, second := web, edge
				if swapped {
					first, second = edge, web
				}
				first.Default, second.Default = first.Name == tc.def, second.Name == tc.def
				classes := []ClusterClass{first, second}
				if tc.def == "spare" {
					classes = append(classes, spare)
				}
				spec := ClusterProfileSpec{Classes: classes}

				class, how, err := ClassFor(classes, both, "public")
				resolved, _, resolveErr := LoweringContext{classes: classes}.ResolveClass("class", both, "public")
				domain, ok, domainErr := spec.RouteDomain("public")
				if tc.want == "" {
					// The same text in both list orders; `classType` answers no domain.
					const field, host = "`classType: gateway`", "write the host without `platform.domain`"
					for _, got := range []struct {
						err         error
						served, way string
					}{
						{err, `"public"`, field},
						{resolveErr, `"public"`, field},
						// The alias of a domain may be the value of an input.
						{domainErr, "the alias asked for", host},
					} {
						want := `Gateway "edge" and IngressClass "web" of the Cluster Profile both serve ` + got.served
						if got.err == nil || !strings.Contains(got.err.Error(), want) || !strings.Contains(got.err.Error(), got.way) {
							t.Fatalf("error = %v, want one with %s and %s", got.err, want, got.way)
						}
						if errors.Is(got.err, ErrMissingClass) {
							t.Errorf("error %v says a class is missing", got.err)
						}
					}
					if msg := domainErr.Error(); strings.Contains(msg, "classType") || strings.Contains(msg, "public") {
						t.Errorf("error %v names a field that answers no domain, or the alias", domainErr)
					}
				} else {
					if err != nil || resolveErr != nil || domainErr != nil {
						t.Fatalf("errors: %v, %v, %v", err, resolveErr, domainErr)
					}
					if class.Name != tc.want || how != ClassServes || resolved.Name != tc.want {
						t.Errorf("class = %q (%s), %q; want %q", class.Name, how, resolved.Name, tc.want)
					}
					if !ok || domain != tc.domain {
						t.Errorf("domain = %q, %v; want %q", domain, ok, tc.domain)
					}
				}
				// A caller that holds the type asks for that one alone.
				for kind, name := range map[string]string{ingressClassKind: "web", gatewayKind: "edge"} {
					if got, _, err := ClassFor(classes, []string{kind}, "public"); err != nil || got.Name != name {
						t.Errorf("ClassFor(%s) = %q, %v; want %q", kind, got.Name, err, name)
					}
				}
			})
		}
	}
}
