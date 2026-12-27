package oam

import (
	"cmp"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/go-kure/kure/pkg/stack"

	"github.com/go-kure/launcher/pkg/oam/internal/ingressnginx"
)

// PathWriter returns a path and path type as the class's controller has to read
// them.
type PathWriter func(path, pathType string) (string, string, error)

// PathPatternRoute is implemented by a config that generates an Ingress whose
// paths launcher can write as patterns. On ingress-nginx, a route that cuts its
// path off (expose stripPath) makes every path of its host name a pattern, so
// the other Ingresses of that class and host name have theirs written as
// patterns too.
//
// A config that wraps another one forwards both methods, or is a ConfigWrapper.
// A config that does neither builds as before, and is refused where it takes a
// path other than "/" of a host name read as patterns. An Ingress that claims no
// address, as a canary does (RouteClaimer), is not refused: a config of a canary
// has to implement this.
type PathPatternRoute interface {
	// StrippedHosts returns the IngressClass and the host names whose path the
	// route cuts off; no host names where it cuts none.
	StrippedHosts() (class string, hosts []string)
	// RewritePaths applies write, in Generate, to every path the route takes of
	// host through class, and does nothing where it takes none. It calls write
	// on those paths at once too, and returns its refusal, as it refuses an
	// annotation of its own that changes how patterns are read. The paths it
	// claims (RouteClaimer) stay as written.
	RewritePaths(class, host string, write PathWriter) error
}

// PathPatternRouteOf returns cfg, or the first config a ConfigWrapper around it
// holds, as a PathPatternRoute. A config that decorates another one forwards to
// what this returns, so that a wrapper of another package keeps its say.
func PathPatternRouteOf(cfg stack.ApplicationConfig) (PathPatternRoute, bool) {
	if r, ok := cfg.(PathPatternRoute); ok {
		return r, true
	}
	if w, ok := cfg.(ConfigWrapper); ok {
		if inner := w.WrappedApplicationConfig(); inner != nil {
			return PathPatternRouteOf(inner)
		}
	}
	return nil, false
}

// strippedHost is a host name of an IngressClass on which a route cuts a path
// off.
type strippedHost struct{ class, host string }

// stripper is the first component that cuts a path off on a host name, and the
// path its claims name.
type stripper struct {
	name routeName
	path string
	// unclaimed says that the route claims nothing on the host name.
	unclaimed bool
}

// said is what a text calls the stripper. Transform, which sees one
// application, names no component for a route that claims nothing there.
func (s stripper) said() routeName {
	if s.unclaimed && s.name.application == "" {
		return routeName{}
	}
	return s.name
}

// addStrippedHosts adds to stripped the host names on which a route of cluster
// cuts a path off, each under the first such route. The map stays nil, and
// nothing is allocated, where no route strips a path.
func addStrippedHosts(stripped map[strippedHost]stripper, cluster *stack.Cluster, name nameIn) map[strippedHost]stripper {
	walkOwnedRoutes(cluster, func(owner, app *stack.Application) {
		route, ok := PathPatternRouteOf(app.Config)
		if !ok {
			return
		}
		class, hosts := route.StrippedHosts()
		for _, host := range hosts {
			at := strippedHost{class, host}
			if _, known := stripped[at]; known {
				continue
			}
			// A route that claims nothing on the host name is still named.
			by := stripper{name: name(owner, RouteClaim{Component: componentOfRoute(app)}), unclaimed: true}
			for _, claim := range RouteClaimsOf(app.Config) {
				if claim.Host == host {
					by = stripper{name: name(owner, claim), path: claim.Path}
					break
				}
			}
			if stripped == nil {
				stripped = map[strippedHost]stripper{}
			}
			stripped[at] = by
		}
	})
	return stripped
}

// sortedHosts returns the hosts of stripped by host name and class.
func sortedHosts(stripped map[strippedHost]stripper) []strippedHost {
	order := func(a, b strippedHost) int { return cmp.Or(cmp.Compare(a.host, b.host), cmp.Compare(a.class, b.class)) }
	return slices.SortedFunc(maps.Keys(stripped), order)
}

// writePathPatterns hands the writer of its patterns to every route of an
// IngressClass and host name on which one route cuts a path off, and returns a
// line for each such host name. The paths themselves change in Generate, so the
// claims, the certificates and the network rules read them as written.
func writePathPatterns(cluster *stack.Cluster, componentMap map[string]componentEntry) ([]string, error) {
	name := nameInDocument(componentMap)
	stripped := addStrippedHosts(nil, cluster, name)
	if len(stripped) == 0 {
		return nil, nil
	}

	claims := namedClaims(cluster, name)
	var lines []string
	for _, at := range sortedHosts(stripped) {
		by := stripped[at]
		patterns := ingressnginx.NewPatterns()
		var refusal error
		walkRoutes(cluster, func(app *stack.Application) {
			if refusal != nil {
				return
			}
			refusal = writeRoutePatterns(app, claims, at, patterns, by, componentMap)
		})
		if refusal == nil {
			refusal = redirectedInAnyCase(claims, at, by)
		}
		if refusal != nil {
			return nil, refusal
		}
		lines = append(lines, by.said().String()+": the IngressClass "+strconv.Quote(at.class)+
			" strips "+strconv.Quote(by.path)+" with a pattern, so ingress-nginx reads every path of host name "+
			strconv.Quote(at.host)+" as a pattern: upper and lower case then match alike, also in the routes of "+
			"another application on that host name")
	}
	return lines, nil
}

// redirectedInAnyCase refuses a path redirect of at whose target a redirect there
// takes once upper and lower case match alike: redirectChain, which compares the
// paths as written, does not see it, and one to its own path in another case
// never ends.
func redirectedInAnyCase(claims []namedClaim, at strippedHost, by stripper) error {
	class := "class " + strconv.Quote(at.class)
	var written, folded []namedClaim
	for _, claim := range claims {
		if claim.Ingress && claim.Class == class && claim.Host == at.host {
			written = append(written, claim)
			claim.Path = strings.ToLower(claim.Path)
			folded = append(folded, claim)
		}
	}
	for _, first := range written {
		if !strings.HasPrefix(first.RedirectTo, "/") {
			continue
		}
		next, ok := answering(folded, class, at.host, strings.ToLower(first.RedirectTo))
		if !ok || !strings.HasPrefix(next.RedirectTo, "/") {
			continue
		}
		// The other route is the one that cuts the path off; where only the
		// redirect that takes the request is of another application, that one.
		other, taker := by.name, ""
		if next.name.application != first.name.application {
			taker = " by " + next.name.String()
			if by.name.application == first.name.application {
				other = next.name
			}
		}
		return routeError(first.name, other, class, at.host,
			"%s: host name %q is read as patterns, because %s strips a path there, "+
				"so upper and lower case match alike and redirectTo %q is redirected again%s; change it, or the path that takes it",
			first.name, at.host, by.said(), first.RedirectTo, taker)
	}
	return nil
}

// componentOfRoute is what app's config calls its component, else app's name.
func componentOfRoute(app *stack.Application) string {
	if named, ok := UnwrapConfig(app.Config).(ComponentNamed); ok {
		return cmp.Or(named.ComponentName(), app.Name)
	}
	return app.Name
}

// twoSpellings returns the component refused, which claims path on at, and one
// that claims it there spelled in another case, the one that cannot stay as
// written first.
func twoSpellings(all []namedClaim, at strippedHost, refused routeName, path string) (routeName, routeName, bool) {
	class := "class " + strconv.Quote(at.class)
	path = strings.TrimRight(path, "/")
	var own, other *namedClaim
	for _, c := range all {
		if c.Class != class || c.Host != at.host {
			continue
		}
		switch written := strings.TrimRight(c.Path, "/"); {
		case c.name == refused:
			if written == path {
				own = &c
			}
		case written != path && strings.EqualFold(written, path):
			other = &c
		}
	}
	if own == nil || other == nil {
		return routeName{}, routeName{}, false
	}
	first, second := blameFirst(*own, *other)
	return first.name, second.name, true
}

// writeRoutePatterns hands app's route the writer of the patterns of at, or
// refuses one that cannot be handed it and takes a path there. all holds the
// claims of every route of the cluster.
func writeRoutePatterns(app *stack.Application, all []namedClaim, at strippedHost, patterns *ingressnginx.Patterns,
	by stripper, componentMap map[string]componentEntry,
) error {
	claims := RouteClaimsOf(app.Config)
	component := componentOfRoute(app)
	if len(claims) > 0 {
		component = claims[0].Component
	}
	refused := routeName{component: authoredName(componentMap, cmp.Or(component, app.Name))}
	// refuse names first and other in the typed refusal, and attached as the
	// class of first; the text is about the refused route and the stripper.
	refuse := func(first, other routeName, attached, rest string) error {
		return routeError(first, other, attached, at.host,
			"%s: host name %q is read as patterns, because %s strips a path there%s",
			refused, at.host, by.said(), rest)
	}
	class := "class " + strconv.Quote(at.class)
	// The route keeps write for Generate, which a caller may run at once.
	var written atomic.Bool
	// spelled is a path the writer refused for how another one spells it.
	var spelled atomic.Pointer[string]
	if route, ok := PathPatternRouteOf(app.Config); ok {
		write := func(path, pathType string) (string, string, error) {
			written.Store(true)
			pattern, patternType, err := patterns.Write(path, pathType)
			if err != nil && (pathType == "Prefix" || pathType == "Exact") {
				spelled.Store(&path)
			}
			return pattern, patternType, err
		}
		if err := route.RewritePaths(at.class, at.host, write); err != nil {
			first, other := refused, by.name
			if path := spelled.Load(); path != nil {
				if a, b, ok := twoSpellings(all, at, refused, *path); ok {
					first, other = a, b
				}
			}
			return refuse(first, other, class, ", so "+err.Error())
		}
	}
	if written.Load() {
		return nil
	}
	// A route that takes "/" alone is read the same as a pattern.
	for _, claim := range claims {
		if !claim.Ingress || claim.Host != at.host || (claim.Path == "/" && !strings.HasSuffix(claim.Match, " (exact)")) {
			continue
		}
		taker := strconv.Quote(authoredName(componentMap, claim.Component))
		switch {
		case claim.Class == class:
			return refuse(refused, by.name, claim.Class, ", and launcher cannot write the paths of component "+taker+
				" as patterns: an Ingress has to set ingressClassName, and a route config of a library has to "+
				"implement oam.PathPatternRoute")
		case !strings.HasPrefix(claim.Class, "class "):
			// The cluster may hand it its default class, which launcher cannot know.
			return refuse(refused, by.name, claim.Class, ", and the Ingress of component "+taker+
				" names no IngressClass, so it may take the cluster's default one: set ingressClassName")
		}
	}
	return nil
}
