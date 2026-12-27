package oam

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"

	"github.com/go-kure/kure/pkg/stack"

	"github.com/go-kure/launcher/pkg/errors"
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
// component. A refusal of Transform, which sees one application, leaves both
// application fields empty.
type RouteError struct {
	Application      string
	Component        string
	OtherApplication string
	OtherComponent   string
	// Class is where the routes attach, as RouteClaim.Class writes it.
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
// redirected twice, also where it is so only because a route cuts a path off on
// that host name. It returns a report line for each host name that one
// application asks a sign-in on and another leaves a path of open. A refusal
// about two routes is a *RouteError.
//
// It does not yet write the paths of one application as patterns where another
// cuts a path off on the host name, which ingress-nginx reads so all the same
// (go-kure/launcher#2213).
//
// Call it once, with every application of the cluster, before the first Generate
// of any of their configs. After an error, generate from none of these
// clusters. Of a cluster it reads Node alone, and it reaches a route through
// every ConfigWrapper around its config. A config that wraps another one without
// being a ConfigWrapper, and forwards neither RouteClaimer nor PathPatternRoute,
// hides its route here as it does from Transform.
func SettleSharedRoutes(apps []ApplicationRoutes) ([]string, error) {
	sorted := slices.Clone(apps)
	slices.SortFunc(sorted, func(a, b ApplicationRoutes) int { return cmp.Compare(a.Application, b.Application) })
	for i, a := range sorted {
		switch {
		case a.Application == "":
			return nil, errors.New("SettleSharedRoutes: an application has no name")
		case i > 0 && sorted[i-1].Application == a.Application:
			return nil, errors.Errorf("SettleSharedRoutes: application %q is given twice; give each a name that is unique on the cluster", a.Application)
		case a.Cluster == nil:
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
	for _, at := range sortedHosts(stripped) {
		if err := redirectedInAnyCase(claims, at, stripped[at]); err != nil {
			return nil, err
		}
	}
	return openPaths(claims, true), nil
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

// laterFirst returns a and b, the one that sorts later first: the order of a
// RouteError where neither route is more to blame.
func laterFirst(a, b routeName) (routeName, routeName) {
	if compareNames(a, b) < 0 {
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
			claims = append(claims, namedClaim{claim, name(owner, claim), route})
		}
	})
	return claims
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
