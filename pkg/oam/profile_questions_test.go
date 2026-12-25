package oam

import (
	"slices"
	"testing"
)

func TestClusterProfileSpec_HasAPI(t *testing.T) {
	spec := ClusterProfileSpec{
		APIs:    []string{"postgresql.cnpg.io", "cilium.io/v2", "operator.victoriametrics.com/v1beta1/VMServiceScrape"},
		Classes: []ClusterClass{{Name: "web", Type: ingressClassKind}},
	}
	policy := ClusterProfileSpec{APIs: []string{"networking.k8s.io/v1/NetworkPolicy"}}
	for _, tc := range []struct {
		name string
		spec ClusterProfileSpec
		api  string
		want bool
	}{
		{"a group listed", spec, "postgresql.cnpg.io", true},
		{"a version of a listed group", spec, "postgresql.cnpg.io/v1", true},
		{"a kind of a listed group", spec, "postgresql.cnpg.io/v1/Cluster", true},
		{"the group of a listed version", spec, "cilium.io", true},
		{"another version", spec, "cilium.io/v2alpha1", false},
		{"the group of a listed kind", spec, "operator.victoriametrics.com", true},
		{"the version of a listed kind", spec, "operator.victoriametrics.com/v1beta1", true},
		{"another kind", spec, "operator.victoriametrics.com/v1beta1/VMRule", false},
		{"the group of a class type", spec, "networking.k8s.io", true},
		{"a group that only starts alike", spec, "postgresql.cnpg", false},
		{"a kind of the API server", spec, "apps/v1/Deployment", false},
		{"NetworkPolicy under a class type", spec, "networking.k8s.io/v1/NetworkPolicy", false},
		{"NetworkPolicy listed", policy, "networking.k8s.io/v1/NetworkPolicy", true},
		{"nothing stated", ClusterProfileSpec{}, "postgresql.cnpg.io", false},
		{"no API", spec, "", false},
		{"four parts", spec, "a/b/c/d", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.spec.HasAPI(tc.api); got != tc.want {
				t.Errorf("HasAPI(%q) = %v, want %v", tc.api, got, tc.want)
			}
		})
	}
}

func TestClusterProfileSpec_HasClass(t *testing.T) {
	spec := ClusterProfileSpec{Classes: []ClusterClass{
		{Name: "ssd", Type: storageClassKind, Default: true},
		{Name: "cephfs", Type: storageClassKind, Serves: []string{"shared"}},
	}}
	for _, tc := range []struct {
		kind, alias string
		want        bool
	}{
		{storageClassKind, "", true},
		{storageClassKind, "shared", true},
		// The default would stand in for fast, and does not count.
		{storageClassKind, "fast", false},
		{gatewayKind, "", false},
	} {
		if got := spec.HasClass(tc.kind, tc.alias); got != tc.want {
			t.Errorf("HasClass(%q, %q) = %v, want %v", tc.kind, tc.alias, got, tc.want)
		}
	}
}

func TestClusterProfileSpec_RouteDomain(t *testing.T) {
	class := func(c ClusterClass) ClusterProfileSpec {
		c.Name, c.Type, c.Serves = "edge", gatewayKind, []string{"public"}
		return ClusterProfileSpec{Classes: []ClusterClass{c}}
	}
	for _, tc := range []struct {
		name, alias, want string
		spec              ClusterProfileSpec
	}{
		{"the only wildcard", "public", "example.com", class(ClusterClass{Hostnames: []string{"shop.example.net", "*.example.com"}})},
		{"the preferred one", "public", "b.example", class(ClusterClass{Hostnames: []string{"*.a.example", "*.b.example"}, Preferred: "*.b.example"})},
		{"one wildcard twice", "public", "example.com", class(ClusterClass{Hostnames: []string{"*.example.com", "*.Example.com"}})},
		{"a star beside a wildcard", "public", "example.com", class(ClusterClass{Hostnames: []string{"*", "*.example.com"}})},
		{"several and none preferred", "public", "", class(ClusterClass{Hostnames: []string{"*.a.example", "*.b.example"}})},
		{"a star alone", "public", "", class(ClusterClass{Hostnames: []string{"*"}})},
		{"no wildcard", "public", "", class(ClusterClass{Hostnames: []string{"shop.example.net"}})},
		{"the default for no alias", "", "example.com", class(ClusterClass{Default: true, Hostnames: []string{"*.example.com"}})},
		{"no default for no alias", "", "", class(ClusterClass{Hostnames: []string{"*.example.com"}})},
		{"an alias no class serves", "internal", "", class(ClusterClass{Default: true, Hostnames: []string{"*.example.com"}})},
		{"nothing stated", "public", "", ClusterProfileSpec{}},
		{"an alias no route has", "typo", "", class(ClusterClass{Default: true, Hostnames: []string{"*.example.com"}})},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok, err := tc.spec.RouteDomain(tc.alias)
			if err != nil || got != tc.want || ok != (tc.want != "") {
				t.Errorf("RouteDomain(%q) = %q, %v, %v; want %q", tc.alias, got, ok, err, tc.want)
			}
		})
	}
}

// RouteDomain answers for the class a class property of a route takes, so the
// two agree for every alias of a route: served, and unserved with a default.
func TestClusterProfileSpec_RouteDomainFollowsTheClass(t *testing.T) {
	spec := ClusterProfileSpec{Classes: []ClusterClass{
		{Name: "edge", Type: gatewayKind, Namespace: "edge", TLS: "gateway", Default: true, Hostnames: []string{"*.edge.example"}},
		{Name: "web", Type: ingressClassKind, Serves: []string{"public"}, Hostnames: []string{"*.web.example"}},
	}}
	domains := map[string]string{"edge": "edge.example", "web": "web.example"}
	lowering := LoweringContext{classes: spec.Classes}
	for _, a := range ClassAliases() {
		if !slices.Contains(a.APIKinds, gatewayKind) {
			continue
		}
		class, found, err := lowering.ResolveClass("class", RouteClassTypes(), a.Name)
		want := ""
		if err == nil && found {
			want = domains[class.Name]
		}
		if got, _, _ := spec.RouteDomain(a.Name); got != want {
			t.Errorf("RouteDomain(%q) = %q, and the class of the alias has %q", a.Name, got, want)
		}
	}
}
