package oam

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"

	"github.com/go-kure/kure/pkg/stack"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam/internal/ingressnginx"
)

// ApplicationRoutes is one application of a cluster that several are put on.
type ApplicationRoutes struct {
	// Application names it in report lines and refusals, and is never looked up.
	// It is unique on the cluster, for example "<namespace>/<name>": two
	// applications of one name can live in two namespaces.
	Application string
	// Cluster is what the application's transform returned.
	Cluster *stack.Cluster
}

// RouteError is a refusal about two routes on one cluster. Application and
// Component name the route that cannot stay as written: not the redirect of a
// whole host name, and not the one that cuts a path off. Where neither is more
// to blame, they name the one that sorts later, by application and then
// component. Class and Host are those of that route.
//
// A redirect that is redirected again only once upper and lower case match alike
// is what Application and Component name, and beside it the route that cuts a
// path off on the host name, or the redirect that takes it where only that one
// is of another application. A refusal of Transform, which sees one
// application, leaves both application fields empty.
type RouteError struct {
	Application      string
	Component        string
	OtherApplication string
	OtherComponent   string
	// Class is where the routes attach, as RouteClaim.Class writes it, and ""
	// where the route that cannot stay claims nothing.
	Class string
	// Host is the host name, "" for every host name.
	Host string

	message string
}

// Error implements error.
func (e *RouteError) Error() string { return e.message }

// SettleSharedRoutes holds the routes of applications that were transformed one
// at a time, and are put on one cluster, to what Transform holds the routes of
// one application to. It refuses two routes that take one address, a path of a
// host name that another application redirects as a whole, and a request
// redirected twice by two redirects of one kind (host name or path), also where
// it is so only because a route cuts a path off on that host name. It returns a
// report line for each host name that one application asks a sign-in on and
// another leaves a path of open, in a component that asks for none on that host
// name. A refusal about two routes is a *RouteError.
//
// Where a route of one application cuts a path off on a host name, the routes of
// every application are handed the writer of its patterns (PathPatternRoute),
// which changes what their configs generate. What one transform would refuse
// there is refused here too, and a report line says for which host names the
// call did so for applications other than the stripping one.
//
// Call it once, with every application of the cluster, before the first Generate
// of any of their configs. After an error, generate from none of these
// clusters. Of a cluster it reads Node alone, and it reaches a route through
// every ConfigWrapper around its config. A config that wraps another one without
// being a ConfigWrapper, and forwards neither RouteClaimer nor PathPatternRoute,
// hides its route from the call, also one that a sub-application decorator put
// on after Transform compared it.
func SettleSharedRoutes(apps []ApplicationRoutes) ([]string, error) {
	sorted := slices.Clone(apps)
	slices.SortFunc(sorted, func(a, b ApplicationRoutes) int { return cmp.Compare(a.Application, b.Application) })
	// The names are checked first, so that the refusal does not depend on which
	// of two entries of one name comes first.
	for i, a := range sorted {
		switch {
		case a.Application == "":
			return nil, errors.New("SettleSharedRoutes: an application has no name")
		case i > 0 && sorted[i-1].Application == a.Application:
			return nil, errors.Errorf("SettleSharedRoutes: application %q is given twice; give each a name that is unique on the cluster", a.Application)
		}
	}
	for _, a := range sorted {
		if a.Cluster == nil {
			return nil, errors.Errorf("SettleSharedRoutes: application %q has no cluster", a.Application)
		}
	}
	var claims []namedClaim
	var stripped map[strippedHost]stripper
	for _, a := range sorted {
		name := nameAmongApplications(a.Application)
		claims = append(claims, namedClaims(a.Cluster, name)...)
		stripped = addStrippedHosts(stripped, a.Cluster, name)
	}
	if err := checkRouteClaims(claims); err != nil {
		return nil, err
	}
	var lines []string
	for _, at := range sortedHosts(stripped) {
		by := stripped[at]
		patterns := ingressnginx.NewPatterns()
		for _, a := range sorted {
			name := nameAmongApplications(a.Application)
			if err := writeClusterPatterns(a.Cluster, at, patterns, by, name); err != nil {
				return nil, err
			}
			// Where it strips there itself, its own transform has said it.
			if _, own := addStrippedHosts(nil, a.Cluster, name)[at]; own {
				continue
			}
			unwritten, err := unwrittenIngressLines(a.Cluster, at, by, name)
			if err != nil {
				return nil, err
			}
			lines = append(lines, unwritten...)
		}
		if err := redirectedInAnyCase(claims, at, by); err != nil {
			return nil, err
		}
		if routedByAnother(claims, at, by.name.application) {
			lines = append(lines, fmt.Sprintf("%s strips a path of host name %q on the IngressClass %q, "+
				"so every path of that host name is read as a pattern: the paths of the routes of this call "+
				"were written as patterns, those of anything else on that host name were not",
				by.said(), at.host, at.class))
		}
	}
	return append(openPaths(claims, true), lines...), nil
}

// routedByAnother says whether an application other than application routes a
// path of the host name of at through its class.
func routedByAnother(claims []namedClaim, at strippedHost, application string) bool {
	class := "class " + strconv.Quote(at.class)
	return slices.ContainsFunc(claims, func(c namedClaim) bool {
		return c.Ingress && c.Class == class && c.Host == at.host && c.name.application != application
	})
}

// routeName is the component a route is of and, among several applications, its
// application.
type routeName struct{ application, component string }

// String names the route's component in a refusal or a report line.
func (n routeName) String() string {
	name := "component " + strconv.Quote(n.component)
	if n.application != "" {
		name += " of application " + strconv.Quote(n.application)
	}
	return name
}

// bare names the component where the sentence has already called it one.
func (n routeName) bare() string {
	if n.application == "" {
		return strconv.Quote(n.component)
	}
	return n.String()
}

// bothNames names two routes' components at the start of a refusal.
func bothNames(a, b routeName) string {
	if a.application == "" && b.application == "" {
		return "components " + strconv.Quote(a.component) + " and " + strconv.Quote(b.component)
	}
	return a.String() + " and " + b.String()
}

func compareNames(a, b routeName) int {
	return cmp.Or(cmp.Compare(a.application, b.application), cmp.Compare(a.component, b.component))
}

// blameFirst returns a and b, first the claim a RouteError names as its own: a
// redirect of a whole host name is the least to blame, then a route that cuts a
// path off; of two alike, the one that sorts later comes first.
func blameFirst(a, b namedClaim) (namedClaim, namedClaim) {
	rank := func(c namedClaim) int {
		switch {
		case c.TakesHost:
			return 2
		case c.strips:
			return 1
		}
		return 0
	}
	if cmp.Or(cmp.Compare(rank(a), rank(b)), compareNames(b.name, a.name)) > 0 {
		return b, a
	}
	return a, b
}

// nameIn says what a refusal calls the component of claim, a claim of a route
// held by the bundle application owner.
type nameIn func(owner *stack.Application, claim RouteClaim) routeName

// nameInDocument names components as componentMap's document does.
func nameInDocument(componentMap map[string]componentEntry) nameIn {
	return func(_ *stack.Application, claim RouteClaim) routeName {
		return routeName{component: authoredName(componentMap, claim.Component)}
	}
}

// nameAmongApplications names the components of application after a transform:
// by the owner the transform stamped on each of its cluster's applications, else
// by what the claim calls it.
func nameAmongApplications(application string) nameIn {
	return func(owner *stack.Application, claim RouteClaim) routeName {
		return routeName{application, cmp.Or(owningComponentOf(owner.Config), claim.Component)}
	}
}

// namedClaim is a claim of one route, with the name a refusal prints for it.
type namedClaim struct {
	RouteClaim
	name routeName
	// route is the application that generates the route.
	route *stack.Application
	// strips says that the route cuts a path off where the claim is.
	strips bool
}

// sameRoute says that two claims are of one route object. A cluster given under
// two application names holds two of each.
func (c namedClaim) sameRoute(other namedClaim) bool {
	return c.route == other.route && c.name.application == other.name.application
}

// namedClaims returns the claims of every route of cluster, in the order the
// cluster holds them.
func namedClaims(cluster *stack.Cluster, name nameIn) []namedClaim {
	var claims []namedClaim
	walkOwnedRoutes(cluster, func(owner, route *stack.Application) {
		for _, claim := range RouteClaimsOf(route.Config) {
			claims = append(claims, namedClaim{claim, name(owner, claim), route, cutsPath(route.Config, claim)})
		}
	})
	return claims
}

// cutsPath says whether the route of cfg cuts a path off on the host name of
// claim, through its class.
func cutsPath(cfg stack.ApplicationConfig, claim RouteClaim) bool {
	route, ok := PathPatternRouteOf(cfg)
	if !ok || !claim.Ingress {
		return false
	}
	class, hosts := route.StrippedHosts()
	return claim.Class == "class "+strconv.Quote(class) && slices.Contains(hosts, claim.Host)
}

// routeError returns the RouteError of the routes at and other on host through
// class, its text built from format.
func routeError(at, other routeName, class, host, format string, args ...any) error {
	return &RouteError{
		Application: at.application, Component: at.component,
		OtherApplication: other.application, OtherComponent: other.component,
		Class: class, Host: host, message: fmt.Sprintf(format, args...),
	}
}
