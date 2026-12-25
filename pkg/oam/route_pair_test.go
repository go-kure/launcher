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
					for _, got := range []error{err, resolveErr, domainErr} {
						want := `IngressClass "web" of the Cluster Profile`
						if swapped {
							want = `Gateway "edge"`
						}
						if got == nil || !strings.Contains(got.Error(), want) || !strings.Contains(got.Error(), `both serve "public"`) ||
							!strings.Contains(got.Error(), "`classType: gateway`") {
							t.Errorf("error = %v, want one naming both classes and the field", got)
						}
						if errors.Is(got, ErrMissingClass) {
							t.Errorf("error %v says a class is missing", got)
						}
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
