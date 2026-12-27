package oam

import (
	"cmp"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/go-kure/kure/pkg/stack"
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
	// Path is the path of the claim, as Match names it.
	Path string
	// SignIn says that the Ingress of the claim asks for a sign-in.
	SignIn bool
	// RedirectTo is where a route that only redirects sends the requests of the
	// claim: a path, which starts with "/", or a host name, which keeps the
	// request's path. "" for every other route, one with a redirect written in
	// its rules or annotations included.
	RedirectTo string
	// TakesHost says that the route takes every path of Host through Class,
	// whatever Match names, so no other route object may take one of them.
	TakesHost bool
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

// checkRouteClaims refuses claims two route objects of which take one address:
// which of the two answers would be the controller's choice. One object may list
// an address twice. It refuses a route beside one that takes its whole host name,
// and a chain of redirects, too.
func checkRouteClaims(claims []namedClaim) error {
	// address is a claim without its component.
	type address struct{ class, host, match string }
	held := map[address]namedClaim{}
	for _, claim := range claims {
		at := address{claim.Class, claim.Host, claim.Match}
		first, taken := held[at]
		switch {
		case !taken:
			held[at] = claim
		case !first.sameRoute(claim):
			return claimedTwice(first, claim)
		}
	}
	if err := besideWholeHost(claims); err != nil {
		return err
	}
	return redirectChain(claims)
}

// besideWholeHost refuses a route object beside another that takes its whole host
// name through the same class: that one answers every path of it.
func besideWholeHost(claims []namedClaim) error {
	for _, whole := range claims {
		if !whole.TakesHost {
			continue
		}
		for _, other := range claims {
			if whole.sameRoute(other) || other.Class != whole.Class || other.Host != whole.Host {
				continue
			}
			if whole.name == other.name {
				return routeError(other.name, whole.name, whole.Class, whole.Host,
					"%s: %s, %s, is redirected as a whole by one of its routes, so no other of them takes a path of it",
					whole.name, hostText(whole.Host), whole.Class)
			}
			// The route beside the redirect is the one that cannot stay.
			at, redirect := blameFirst(other, whole)
			return routeError(at.name, redirect.name, whole.Class, whole.Host,
				"%s: %s, %s, is redirected as a whole, so no other route takes a path of it",
				bothNames(whole.name, other.name), hostText(whole.Host), whole.Class)
		}
	}
	return nil
}

// redirectChain refuses a redirect whose request another redirect of its kind
// takes again, through the same class: the request is redirected twice, and such
// a chain can close into a loop.
func redirectChain(claims []namedClaim) error {
	for _, first := range claims {
		if first.RedirectTo == "" {
			continue
		}
		next, chained := redirectedAgain(first, claims)
		if !chained {
			continue
		}
		at, other := blameFirst(first, next)
		if first.name == next.name {
			return routeError(at.name, other.name, at.Class, at.Host,
				"%s: one of its routes writes redirectTo %q, which another of them redirects again; change one of the two so that no request is redirected twice",
				first.name, first.RedirectTo)
		}
		return routeError(at.name, other.name, at.Class, at.Host,
			"%s: %s writes redirectTo %q, which is redirected again; change one of the two so that no request is redirected twice",
			bothNames(first.name, next.name), first.name.bare(), first.RedirectTo)
	}
	return nil
}

// redirectedAgain returns the redirect that takes a request first has
// redirected, among those of its kind. A path redirect sends every request to
// one path of its own host name. A host name redirect keeps the request's path,
// so each path that first answers is looked up on the target host name.
func redirectedAgain(first namedClaim, claims []namedClaim) (namedClaim, bool) {
	if strings.HasPrefix(first.RedirectTo, "/") {
		next, ok := answering(claims, first.Class, first.Host, first.RedirectTo)
		return next, ok && strings.HasPrefix(next.RedirectTo, "/")
	}
	for _, path := range samplePaths(claims, first.Class, first.Host, first.RedirectTo) {
		if here, ok := answering(claims, first.Class, first.Host, path); !ok || here.Match != first.Match {
			continue
		}
		next, ok := answering(claims, first.Class, first.RedirectTo, path)
		if ok && next.RedirectTo != "" && !strings.HasPrefix(next.RedirectTo, "/") {
			return next, true
		}
	}
	return namedClaim{}, false
}

// samplePaths returns paths that meet every way the claims of class on two host
// names can answer: each claim's path, and one below it that no claim names.
func samplePaths(claims []namedClaim, class, from, to string) []string {
	var paths []string
	for _, c := range claims {
		if c.Class == class && (c.Host == from || c.Host == to) {
			paths = append(paths, c.Path, strings.TrimSuffix(c.Path, "/")+"/\x00")
		}
	}
	return paths
}

// answering returns the claim of class and host that takes a request for path
// and states nothing but a path: one that takes the whole host name, else an
// exact one of that path, else the one of the longest prefix.
func answering(claims []namedClaim, class, host, path string) (namedClaim, bool) {
	var best namedClaim
	found := false
	for _, c := range claims {
		if c.Class != class || c.Host != host {
			continue
		}
		// Match ends so only where it names no method, header or query parameter.
		switch {
		case c.TakesHost:
			return c, true
		case strings.HasSuffix(c.Match, " (exact)") && c.Path == path:
			return c, true
		case strings.HasSuffix(c.Match, " (prefix)") && takesPath(c.Path, path) && (!found || len(c.Path) > len(best.Path)):
			best, found = c, true
		}
	}
	return best, found
}

// takesPath says that the path prefix prefix takes path. A trailing "/" of a
// prefix says nothing.
func takesPath(prefix, path string) bool {
	prefix = strings.TrimSuffix(prefix, "/")
	return path == prefix || strings.HasPrefix(path, prefix+"/")
}

// openPaths returns a line for each host name of an IngressClass on which the
// route of one component asks for a sign-in and another component's path is open
// without one. Where claims are of several applications (across), a line names
// only what is open beside the sign-in of another application: each application's
// transform has reported the rest.
func openPaths(claims []namedClaim, across bool) []string {
	type address struct{ host, class string }
	type open struct {
		path string
		name routeName
	}
	// The maps stay nil, and nothing is allocated, where no route is an Ingress.
	// signed holds the components that ask for a sign-in, exact the paths they
	// ask it on for that path alone.
	var signed map[address][]routeName
	var exact map[address][]string
	var unsigned map[address][]open
	for _, claim := range claims {
		// A redirect serves nothing, so it leaves no path open.
		if !claim.Ingress || claim.RedirectTo != "" {
			continue
		}
		if signed == nil {
			signed, exact, unsigned = map[address][]routeName{}, map[address][]string{}, map[address][]open{}
		}
		at := address{claim.Host, claim.Class}
		if claim.SignIn {
			signed[at] = append(signed[at], claim.name)
			if strings.HasSuffix(claim.Match, " (exact)") {
				exact[at] = append(exact[at], claim.Path)
			}
			continue
		}
		unsigned[at] = append(unsigned[at], open{claim.Path, claim.name})
	}
	if len(signed) == 0 {
		return nil
	}
	byAddress := func(a, b address) int { return cmp.Or(cmp.Compare(a.host, b.host), cmp.Compare(a.class, b.class)) }
	var lines []string
	for _, at := range slices.SortedFunc(maps.Keys(signed), byAddress) {
		slices.SortFunc(unsigned[at], func(a, b open) int {
			return cmp.Or(cmp.Compare(a.path, b.path), compareNames(a.name, b.name))
		})
		who := slices.Compact(slices.SortedFunc(slices.Values(signed[at]), compareNames))
		var paths []string
		for _, o := range slices.Compact(unsigned[at]) {
			// What a component that asks for a sign-in leaves open is its own
			// choice.
			if slices.Contains(who, o.name) {
				continue
			}
			if across && !slices.ContainsFunc(who, func(n routeName) bool { return n.application != o.name.application }) {
				continue
			}
			path := strconv.Quote(o.path)
			// The path itself asks; what is below it does not.
			if slices.Contains(exact[at], o.path) {
				path = "below " + path
			}
			paths = append(paths, path+" ("+o.name.String()+")")
		}
		if len(paths) == 0 {
			continue
		}
		names := make([]string, len(who))
		for i, name := range who {
			names[i] = name.String()
		}
		verb := " asks"
		if len(names) > 1 {
			verb = " ask"
		}
		lines = append(lines, hostText(at.host)+": "+strings.Join(names, " and ")+verb+
			" for a sign-in; open without one: "+strings.Join(paths, ", "))
	}
	// Two classes can read alike.
	return slices.Compact(lines)
}

// walkRoutes calls visit for every application of cluster that can hold a
// route: those of each bundle, a sibling group's members in place of the group.
func walkRoutes(cluster *stack.Cluster, visit func(*stack.Application)) {
	walkOwnedRoutes(cluster, func(_, route *stack.Application) { visit(route) })
}

// walkOwnedRoutes is walkRoutes, handing visit the bundle's application that
// holds each route too: the one the transform's ownership wrapper is on.
func walkOwnedRoutes(cluster *stack.Cluster, visit func(owner, route *stack.Application)) {
	walkBundles(cluster.Node, func(bundle *stack.Bundle) {
		for _, app := range bundle.Applications {
			routes := []*stack.Application{app}
			if group, ok := UnwrapConfig(app.Config).(*siblingGroupConfig); ok {
				routes = group.members
			}
			for _, route := range routes {
				visit(app, route)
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

// routeHosts are the host names of claims by the component the document names,
// each once, sorted.
func routeHosts(claims []namedClaim) []RouteHost {
	var out []RouteHost
	for _, c := range claims {
		out = append(out, RouteHost{Component: c.name.component, Host: c.Host})
	}
	slices.SortFunc(out, func(a, b RouteHost) int {
		return cmp.Or(strings.Compare(a.Component, b.Component), strings.Compare(a.Host, b.Host))
	})
	return slices.Compact(out)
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
func claimedTwice(first, second namedClaim) error {
	address := hostText(second.Host) + ", " + second.Class + ", " + second.Match
	at, other := blameFirst(first, second)
	if first.name == second.name {
		return routeError(at.name, other.name, second.Class, second.Host,
			"%s: %s is claimed by two of its routes; give each its own path", first.name, address)
	}
	return routeError(at.name, other.name, second.Class, second.Host,
		"%s: %s is claimed twice; give each its own path", bothNames(first.name, second.name), address)
}
