package oam

import (
	"slices"
	"strings"
)

// This file answers what an expression of a package asks of a Cluster Profile
// (docs/kurel/design.md §5.3, go-kure/launcher#2071).

// ClassTypes returns the API kinds a class of a Cluster Profile may have.
func ClassTypes() []string {
	var kinds []string
	for _, t := range classTypes() {
		kinds = append(kinds, t.kind)
	}
	return kinds
}

// RouteClassTypes returns the class types that route hosts, which are those
// that have a domain.
func RouteClassTypes() []string { return []string{gatewayKind, ingressClassKind} }

// HasAPI reports whether the cluster serves api: a group, a group/version or a
// group/version/Kind. A kind is answered as ServesAPI answers it. A group or a
// group/version is served where an entry of `apis` or the type of a class lies
// under it, or an entry of lower precision covers it.
func (s ClusterProfileSpec) HasAPI(api string) bool {
	parts := strings.Split(api, "/")
	if len(parts) > 3 || slices.Contains(parts, "") {
		return false
	}
	if len(parts) == 3 {
		return s.ServesAPI(api)
	}
	under := func(entry string) bool { return entry == api || strings.HasPrefix(entry, api+"/") }
	return slices.Contains(s.APIs, parts[0]) || slices.ContainsFunc(s.APIs, under) ||
		slices.ContainsFunc(s.Classes, func(c ClusterClass) bool { return under(c.Type) })
}

// HasClass reports whether the profile has a class of the type kind and, with an
// alias, whether one of that type serves it. A default that would stand in for
// the alias does not count.
func (s ClusterProfileSpec) HasClass(kind, alias string) bool {
	return slices.ContainsFunc(s.Classes, func(c ClusterClass) bool {
		return c.Type == kind && (alias == "" || slices.Contains(c.Serves, alias))
	})
}

// RouteDomain returns the domain of the route class a class property takes for
// alias, "" for one that names none. The domain is the class's preferred
// wildcard, or its only one, without "*.". It is false where the alias comes to
// no class, and where the class has no wildcard, or several and prefers none.
func (s ClusterProfileSpec) RouteDomain(alias string) (string, bool) {
	var class ClusterClass
	if alias == "" {
		class, _ = defaultClass(s.Classes, RouteClassTypes())
	} else if found, _, err := resolveClassAlias(s.Classes, RouteClassTypes(), alias); err == nil {
		class = found
	}
	if class.Preferred != "" {
		domain := strings.TrimPrefix(class.Preferred, "*.")
		return domain, domain != ""
	}
	domain := ""
	for _, host := range class.Hostnames {
		rest, wildcard := strings.CutPrefix(host, "*.")
		// Listeners of one Gateway can repeat a hostname.
		if !wildcard || strings.EqualFold(rest, domain) {
			continue
		}
		if domain != "" {
			return "", false
		}
		domain = rest
	}
	return domain, domain != ""
}
