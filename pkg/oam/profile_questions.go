package oam

import (
	"slices"
	"strings"

	"github.com/go-kure/launcher/pkg/errors"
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

// RouteDomain returns the domain of the route class that a class property of
// both route types takes for alias, "" for one that names none. The domain is
// the class's preferred wildcard, or its only one, without "*.". It is false
// where the alias comes to no class, and where the class has no wildcard, or
// several and prefers none.
// It is an error where an IngressClass and a Gateway both serve alias and there
// is no default route class to pick the type: an `expose` without `classType`
// stops there too.
func (s ClusterProfileSpec) RouteDomain(alias string) (string, bool, error) {
	// The class is the zero value where the alias comes to none.
	class, _, err := LoweringContext{classes: s.Classes}.ResolveClass("class", RouteClassTypes(), alias)
	var ambiguous *ambiguousAliasError
	if errors.As(err, &ambiguous) {
		// A domain is asked of no trait, so `classType` is no way out here. The
		// alias may be the value of an input, which a failed expression never prints.
		return "", false, errors.Errorf("%s: mark one Gateway or IngressClass class `default: true`, or write the host without `platform.domain`",
			ambiguous.ambiguity("the alias asked for"))
	}
	if class.Preferred != "" {
		domain := strings.TrimPrefix(class.Preferred, "*.")
		return domain, domain != "", nil
	}
	domains := wildcardDomains(class.Hostnames)
	if len(domains) != 1 {
		return "", false, nil
	}
	return domains[0], true, nil
}

// wildcardDomains are the domains of the wildcards among hosts, without "*.".
// Listeners of one Gateway can repeat a hostname, so each is named once.
func wildcardDomains(hosts []string) []string {
	var domains []string
	for _, host := range hosts {
		rest, wildcard := strings.CutPrefix(host, "*.")
		if wildcard && rest != "" && !slices.ContainsFunc(domains, func(d string) bool { return strings.EqualFold(d, rest) }) {
			domains = append(domains, rest)
		}
	}
	return domains
}
