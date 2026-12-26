package oam

import (
	"cmp"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/go-kure/kure/pkg/stack"

	"github.com/go-kure/launcher/pkg/errors"
)

// RouteClaim is one address a route takes on a cluster: the requests of Match,
// sent to Host, through Class. Two route objects of one application must not
// hold one claim, so each field says all that tells two apart, in the words a
// refusal prints.
type RouteClaim struct {
	// Component is the component whose route it is.
	Component string
	// Class is where the route attaches: an Ingress's `class "nginx"`, or one
	// parent of an HTTPRoute, `Gateway "infra/edge"` or `default Gateway`.
	Class string
	// Ingress says the claim is of an Ingress, which an annotation can exempt
	// (canary) or give a class.
	Ingress bool
	// Host is the host name as written, a wildcard included; "" is every host
	// name.
	Host string
	// Match is what of a request the route takes: `path "/api" (prefix)`, with
	// its method, headers and query parameters where it states them.
	Match string
	// Path is the path of an Ingress's claim, as Match names it.
	Path string
	// SignIn says that the Ingress of the claim asks for a sign-in.
	SignIn bool
}

// RouteClaimer is implemented by a config that generates a route.
type RouteClaimer interface {
	// RouteClaims returns the addresses the generated route takes.
	RouteClaims() []RouteClaim
}

// RouteClaimsOf returns the claims of cfg, or of the config a ConfigWrapper
// around it holds, and none where it generates no route. A config that wraps
// another one and is no ConfigWrapper forwards them itself.
func RouteClaimsOf(cfg stack.ApplicationConfig) []RouteClaim {
	if c, ok := cfg.(RouteClaimer); ok {
		return c.RouteClaims()
	}
	if w, ok := cfg.(ConfigWrapper); ok {
		if inner := w.WrappedApplicationConfig(); inner != nil {
			return RouteClaimsOf(inner)
		}
	}
	return nil
}

// checkRouteClaims refuses an application two of whose route objects take one
// address: which of the two answers would be the controller's choice. One object
// may list an address twice.
func checkRouteClaims(cluster *stack.Cluster, componentMap map[string]componentEntry) error {
	// address is a claim without its component.
	type address struct{ class, host, match string }
	type holder struct {
		route     *stack.Application
		component string
	}
	held := map[address]holder{}
	var refusal error
	walkRoutes(cluster, func(route *stack.Application) {
		for _, claim := range RouteClaimsOf(route.Config) {
			if refusal != nil {
				return
			}
			component := authoredName(componentMap, claim.Component)
			at := address{claim.Class, claim.Host, claim.Match}
			first, taken := held[at]
			switch {
			case !taken:
				held[at] = holder{route, component}
			case first.route != route:
				refusal = claimedTwice(first.component, component, claim)
			}
		}
	})
	return refusal
}

// openPaths returns a line for each host name of an IngressClass on which the
// route of one component asks for a sign-in and another component's path is open
// without one.
func openPaths(cluster *stack.Cluster, componentMap map[string]componentEntry) []string {
	type address struct{ host, class string }
	type open struct{ path, component string }
	// The maps stay nil, and nothing is allocated, where no route is an Ingress.
	// signed holds the components that ask for a sign-in, exact the paths they
	// ask it on for that path alone.
	var signed, exact map[address][]string
	var unsigned map[address][]open
	walkRoutes(cluster, func(app *stack.Application) {
		for _, claim := range RouteClaimsOf(app.Config) {
			if !claim.Ingress {
				continue
			}
			if signed == nil {
				signed, exact, unsigned = map[address][]string{}, map[address][]string{}, map[address][]open{}
			}
			at := address{claim.Host, claim.Class}
			component := authoredName(componentMap, claim.Component)
			if claim.SignIn {
				signed[at] = append(signed[at], component)
				if strings.HasSuffix(claim.Match, " (exact)") {
					exact[at] = append(exact[at], claim.Path)
				}
				continue
			}
			unsigned[at] = append(unsigned[at], open{claim.Path, component})
		}
	})
	if len(signed) == 0 {
		return nil
	}
	byAddress := func(a, b address) int { return cmp.Or(cmp.Compare(a.host, b.host), cmp.Compare(a.class, b.class)) }
	var lines []string
	for _, at := range slices.SortedFunc(maps.Keys(signed), byAddress) {
		slices.SortFunc(unsigned[at], func(a, b open) int {
			return cmp.Or(cmp.Compare(a.path, b.path), cmp.Compare(a.component, b.component))
		})
		who := slices.Compact(slices.Sorted(slices.Values(signed[at])))
		var paths []string
		for _, o := range slices.Compact(unsigned[at]) {
			// What a component that asks for a sign-in leaves open is its own
			// choice.
			if slices.Contains(who, o.component) {
				continue
			}
			path := strconv.Quote(o.path)
			// The path itself asks; what is below it does not.
			if slices.Contains(exact[at], o.path) {
				path = "below " + path
			}
			paths = append(paths, path+" (component "+strconv.Quote(o.component)+")")
		}
		if len(paths) == 0 {
			continue
		}
		for i, component := range who {
			who[i] = "component " + strconv.Quote(component)
		}
		verb := " asks"
		if len(who) > 1 {
			verb = " ask"
		}
		lines = append(lines, hostText(at.host)+": "+strings.Join(who, " and ")+verb+
			" for a sign-in; open without one: "+strings.Join(paths, ", "))
	}
	// Two classes can read alike.
	return slices.Compact(lines)
}

// walkRoutes calls visit for every application of cluster that can hold a
// route: those of each bundle, a sibling group's members in place of the group.
func walkRoutes(cluster *stack.Cluster, visit func(*stack.Application)) {
	walkBundles(cluster.Node, func(bundle *stack.Bundle) {
		for _, app := range bundle.Applications {
			routes := []*stack.Application{app}
			if group, ok := UnwrapConfig(app.Config).(*siblingGroupConfig); ok {
				routes = group.members
			}
			for _, route := range routes {
				visit(route)
			}
		}
	})
}

// authoredName is the name the document gives the component whose config calls
// it component.
func authoredName(componentMap map[string]componentEntry, component string) string {
	if entry, ok := componentMap[component]; ok {
		return authoredComponent(entry.component)
	}
	return component
}

// hostText names a claim's host name in a refusal or a report line.
func hostText(host string) string {
	if host == "" {
		return "every hostname"
	}
	return "hostname " + strconv.Quote(host)
}

// claimedTwice is the refusal of an address that the routes of first and second
// both take.
func claimedTwice(first, second string, claim RouteClaim) error {
	address := hostText(claim.Host) + ", " + claim.Class + ", " + claim.Match
	if first == second {
		return errors.Errorf("component %q: %s is claimed by two of its routes; give each its own path", first, address)
	}
	return errors.Errorf("components %q and %q: %s is claimed twice; give each its own path", first, second, address)
}
