package oam

import (
	"cmp"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/oam/internal/ingressnginx"
)

const sharedNginx = `class "nginx"`

// sharedClaim is a prefix claim of an Ingress on the class "nginx".
func sharedClaim(host, path string) RouteClaim {
	return RouteClaim{
		Component: "emitted", Class: sharedNginx, Ingress: true, Host: host, Path: path,
		Match: `path "` + path + `" (prefix)`,
	}
}

func sharedRoute(host, path string) stack.ApplicationConfig {
	return claimingRoute{sharedClaim(host, path)}
}

// It takes patterns, as the built-in redirects do.
func sharedRedirect(path, to string) stack.ApplicationConfig {
	claim := sharedClaim("www.example.com", path)
	claim.RedirectTo = to
	return patternedRoute{claimingRoute{claim}}
}

// sharedApp is one application whose cluster holds routes, each under the
// ownership wrapper a transform puts on it for the component it is named for.
func sharedApp(application string, routes map[string]stack.ApplicationConfig) ApplicationRoutes {
	bundle := &stack.Bundle{}
	for component, config := range routes {
		owned := wrapOwnedConfig(config, component, selectorScope{})
		bundle.Applications = append(bundle.Applications, stack.NewApplication(component, "default", owned))
	}
	slices.SortFunc(bundle.Applications, func(a, b *stack.Application) int {
		if a.Name < b.Name {
			return -1
		}
		return 1
	})
	return ApplicationRoutes{Application: application, Cluster: &stack.Cluster{Node: &stack.Node{Bundle: bundle}}}
}

type sharedRoutes = map[string]stack.ApplicationConfig

// sharedHostRedirect redirects the whole host name from to the host name to.
func sharedHostRedirect(from, to string) stack.ApplicationConfig {
	claim := sharedClaim(from, "/")
	claim.RedirectTo, claim.TakesHost = to, true
	return claimingRoute{claim}
}

// unclaimedStrip cuts a path off on host and claims no address.
type unclaimedStrip struct{ host string }

func (unclaimedStrip) Generate(*stack.Application) ([]*client.Object, error) { return nil, nil }

func (r unclaimedStrip) StrippedHosts() (string, []string) { return "nginx", []string{r.host} }

func (unclaimedStrip) RewritePaths(string, string, PathWriter) error { return nil }

// unclaimedRefusal takes patterns, claims no address and cannot write its paths.
type unclaimedRefusal struct{}

func (unclaimedRefusal) Generate(*stack.Application) ([]*client.Object, error) { return nil, nil }

func (unclaimedRefusal) StrippedHosts() (string, []string) { return "nginx", nil }

func (unclaimedRefusal) RewritePaths(string, string, PathWriter) error {
	return errors.New("its paths cannot be written")
}

// unclaimedPath writes one path as a pattern and claims no address, as a canary.
type unclaimedPath struct{ path string }

func (unclaimedPath) Generate(*stack.Application) ([]*client.Object, error) { return nil, nil }

func (unclaimedPath) StrippedHosts() (string, []string) { return "nginx", nil }

func (r unclaimedPath) RewritePaths(_, _ string, write PathWriter) error {
	_, _, err := write(r.path, "Prefix")
	return err
}

// patternedRoute takes patterns and cuts nothing off.
type patternedRoute struct{ claimingRoute }

func (patternedRoute) StrippedHosts() (string, []string) { return "nginx", nil }

// It refuses an Ingress with no class as the built-in routes do.
func (r patternedRoute) RewritePaths(_, host string, write PathWriter) error {
	if host != r.claim.Host {
		return nil
	}
	pathType := "Prefix"
	if strings.HasSuffix(r.claim.Match, " (exact)") {
		pathType = "Exact"
	}
	if r.claim.Class == "no class" {
		return ingressnginx.CheckClassless(r.claim.Path, pathType)
	}
	_, _, err := write(r.claim.Path, pathType)
	return err
}

func TestSettleSharedRoutes_Refusals(t *testing.T) {
	const host = "www.example.com"
	whole := sharedClaim(host, "/")
	whole.RedirectTo, whole.TakesHost = "other.example.com", true
	strip := strippingRoute{claimingRoute{sharedClaim(host, "/api")}}

	cases := []struct {
		name string
		apps []ApplicationRoutes
		want RouteError
		text string
		// host is that of the refusal, where it is not www.example.com.
		host string
	}{
		{
			name: "one address",
			apps: []ApplicationRoutes{
				sharedApp("a/shop", sharedRoutes{"web": sharedRoute(host, "/p")}),
				sharedApp("b/shop", sharedRoutes{"web": sharedRoute(host, "/p")}),
			},
			want: RouteError{Application: "b/shop", Component: "web", OtherApplication: "a/shop", OtherComponent: "web"},
			text: `component "web" of application "a/shop" and component "web" of application "b/shop": ` +
				`hostname "www.example.com", class "nginx", path "/p" (prefix) is claimed twice; give each its own path`,
		},
		{
			name: "a redirect of the whole host name in the first",
			apps: []ApplicationRoutes{
				sharedApp("a", sharedRoutes{"apex": claimingRoute{whole}}),
				sharedApp("b", sharedRoutes{"web": sharedRoute(host, "/p")}),
			},
			want: RouteError{Application: "b", Component: "web", OtherApplication: "a", OtherComponent: "apex"},
			text: `component "apex" of application "a" and component "web" of application "b": ` +
				`hostname "www.example.com", class "nginx", is redirected as a whole, so no other route takes a path of it`,
		},
		{
			name: "a redirect of the whole host name in the second",
			apps: []ApplicationRoutes{
				sharedApp("a", sharedRoutes{"web": sharedRoute(host, "/p")}),
				sharedApp("b", sharedRoutes{"apex": claimingRoute{whole}}),
			},
			want: RouteError{Application: "a", Component: "web", OtherApplication: "b", OtherComponent: "apex"},
			text: `component "apex" of application "b" and component "web" of application "a": ` +
				`hostname "www.example.com", class "nginx", is redirected as a whole, so no other route takes a path of it`,
		},
		{
			name: "a redirect chain",
			apps: []ApplicationRoutes{
				sharedApp("a", sharedRoutes{"web": sharedRedirect("/old", "/new")}),
				sharedApp("b", sharedRoutes{"web": sharedRedirect("/new", "/newer")}),
			},
			want: RouteError{Application: "b", Component: "web", OtherApplication: "a", OtherComponent: "web"},
			text: `component "web" of application "a" and component "web" of application "b": ` +
				`component "web" of application "a" writes redirectTo "/new", which is redirected again; ` +
				`change one of the two so that no request is redirected twice`,
		},
		{
			name: "redirected again once case matches alike",
			apps: []ApplicationRoutes{
				sharedApp("a", sharedRoutes{"moved": sharedRedirect("/old", "/NEW")}),
				sharedApp("b", sharedRoutes{"moved": sharedRedirect("/new", "/x")}),
				sharedApp("c", sharedRoutes{"api": strip}),
			},
			want: RouteError{Application: "a", Component: "moved", OtherApplication: "c", OtherComponent: "api"},
			text: `component "moved" of application "a": host name "www.example.com" is read as patterns, because ` +
				`component "api" of application "c" strips a path there, so upper and lower case match alike and ` +
				`redirectTo "/NEW" is redirected again by component "moved" of application "b"; change it, or the path that takes it`,
		},
		{
			// The route that cuts no path off is the one that cannot stay, also
			// where it sorts earlier.
			name: "one address, the second strips",
			apps: []ApplicationRoutes{
				sharedApp("a", sharedRoutes{"web": sharedRoute(host, "/api")}),
				sharedApp("z", sharedRoutes{"api": strip}),
			},
			want: RouteError{Application: "a", Component: "web", OtherApplication: "z", OtherComponent: "api"},
			text: `component "web" of application "a" and component "api" of application "z": ` +
				`hostname "www.example.com", class "nginx", path "/api" (prefix) is claimed twice; give each its own path`,
		},
		{
			name: "one address, one a redirect of the whole host name",
			apps: []ApplicationRoutes{
				sharedApp("a", sharedRoutes{"web": sharedRoute(host, "/")}),
				sharedApp("z", sharedRoutes{"apex": claimingRoute{whole}}),
			},
			want: RouteError{Application: "a", Component: "web", OtherApplication: "z", OtherComponent: "apex"},
			text: `component "web" of application "a" and component "apex" of application "z": ` +
				`hostname "www.example.com", class "nginx", path "/" (prefix) is claimed twice; give each its own path`,
		},
		{
			// The class and host name are those of the route named first.
			name: "a redirect chain over two host names",
			host: "two.example",
			apps: []ApplicationRoutes{
				sharedApp("a", sharedRoutes{"one": sharedHostRedirect("one.example", "two.example")}),
				sharedApp("z", sharedRoutes{"two": sharedHostRedirect("two.example", "three.example")}),
			},
			want: RouteError{Application: "z", Component: "two", OtherApplication: "a", OtherComponent: "one"},
			text: `component "one" of application "a" and component "two" of application "z": ` +
				`component "one" of application "a" writes redirectTo "two.example", which is redirected again; ` +
				`change one of the two so that no request is redirected twice`,
		},
		{
			// The stripping route is beside the redirect, so the other application
			// is the one whose redirect takes the request.
			name: "redirected again, the strip beside the first redirect",
			apps: []ApplicationRoutes{
				sharedApp("a", sharedRoutes{"moved": sharedRedirect("/old", "/NEW"), "api": strip}),
				sharedApp("b", sharedRoutes{"moved": sharedRedirect("/new", "/x")}),
			},
			want: RouteError{Application: "a", Component: "moved", OtherApplication: "b", OtherComponent: "moved"},
			text: `component "moved" of application "a": host name "www.example.com" is read as patterns, because ` +
				`component "api" of application "a" strips a path there, so upper and lower case match alike and ` +
				`redirectTo "/NEW" is redirected again by component "moved" of application "b"; change it, or the path that takes it`,
		},
		{
			// A config may say where it strips and claim nothing.
			name: "redirected again, the strip claims nothing",
			apps: []ApplicationRoutes{
				sharedApp("a", sharedRoutes{"moved": sharedRedirect("/old", "/NEW")}),
				sharedApp("b", sharedRoutes{"moved": sharedRedirect("/new", "/x")}),
				sharedApp("c", sharedRoutes{"api": unclaimedStrip{host}}),
			},
			want: RouteError{Application: "a", Component: "moved", OtherApplication: "c", OtherComponent: "api"},
			text: `component "moved" of application "a": host name "www.example.com" is read as patterns, because ` +
				`component "api" of application "c" strips a path there, so upper and lower case match alike and ` +
				`redirectTo "/NEW" is redirected again by component "moved" of application "b"; change it, or the path that takes it`,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			want := c.want
			want.Class, want.Host, want.message = sharedNginx, cmp.Or(c.host, host), c.text
			reversed := slices.Clone(c.apps)
			slices.Reverse(reversed)
			for _, apps := range [][]ApplicationRoutes{c.apps, reversed} {
				given := slices.Clone(apps)
				lines, err := SettleSharedRoutes(apps)
				var refusal *RouteError
				if !errors.As(err, &refusal) {
					t.Fatalf("SettleSharedRoutes = %v, want a *RouteError", err)
				}
				if *refusal != want {
					t.Errorf("refusal = %#v, want %#v", *refusal, want)
				}
				if lines != nil {
					t.Errorf("lines = %q beside a refusal", lines)
				}
				if !reflect.DeepEqual(apps, given) {
					t.Error("SettleSharedRoutes reordered the caller's slice")
				}
			}
		})
	}
}

func TestSettleSharedRoutes_SignIn(t *testing.T) {
	const host = "www.example.com"
	signed := sharedClaim(host, "/admin")
	signed.SignIn = true
	admin := claimingRoute{signed}

	cases := []struct {
		name string
		apps []ApplicationRoutes
		want []string
	}{
		{
			// The components share a name, and the application tells them apart.
			name: "signed in one, open in another",
			apps: []ApplicationRoutes{
				sharedApp("a", sharedRoutes{"web": admin}),
				sharedApp("b", sharedRoutes{"web": sharedRoute(host, "/p")}),
			},
			want: []string{`hostname "www.example.com": component "web" of application "a" asks for a sign-in; ` +
				`open without one: "/p" (component "web" of application "b")`},
		},
		{
			// What one application leaves open beside its own sign-in its
			// transform reported.
			name: "only what another application leaves open",
			apps: []ApplicationRoutes{
				sharedApp("a", sharedRoutes{"admin": admin, "web": sharedRoute(host, "/b")}),
				sharedApp("b", sharedRoutes{"web": sharedRoute(host, "/c")}),
			},
			want: []string{`hostname "www.example.com": component "admin" of application "a" asks for a sign-in; ` +
				`open without one: "/c" (component "web" of application "b")`},
		},
		{
			name: "one application",
			apps: []ApplicationRoutes{sharedApp("a", sharedRoutes{"admin": admin, "web": sharedRoute(host, "/b")})},
		},
		{
			name: "nothing signed",
			apps: []ApplicationRoutes{
				sharedApp("a", sharedRoutes{"web": sharedRoute(host, "/a")}),
				sharedApp("b", sharedRoutes{"web": sharedRoute(host, "/b")}),
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			lines, err := SettleSharedRoutes(c.apps)
			if err != nil {
				t.Fatalf("SettleSharedRoutes: %v", err)
			}
			if !reflect.DeepEqual(lines, c.want) {
				t.Errorf("lines = %q, want %q", lines, c.want)
			}
		})
	}
}

// A caller's cluster may hold nothing but its Node, and its configs may wrap a
// transform's more than once.
func TestSettleSharedRoutes_ThroughACallersWrappers(t *testing.T) {
	const host = "www.example.com"
	apps := []ApplicationRoutes{
		sharedApp("a", sharedRoutes{"web": sharedRoute(host, "/p")}),
		sharedApp("b", sharedRoutes{"web": sharedRoute(host, "/p")}),
	}
	for _, a := range apps {
		held := a.Cluster.Node.Bundle.Applications[0]
		held.Config = wrappedRoute{wrappedRoute{held.Config}}
	}
	// One in a child node, one in a child bundle: both are walked.
	apps[0].Cluster.Node = &stack.Node{Children: []*stack.Node{apps[0].Cluster.Node}}
	apps[1].Cluster.Node.Bundle = &stack.Bundle{Children: []*stack.Bundle{apps[1].Cluster.Node.Bundle}}

	_, err := SettleSharedRoutes(apps)
	var refusal *RouteError
	if !errors.As(err, &refusal) {
		t.Fatalf("SettleSharedRoutes = %v, want a *RouteError", err)
	}
	if refusal.Component != "web" || refusal.OtherComponent != "web" {
		t.Errorf("components = %q and %q, want the owning component of each", refusal.Component, refusal.OtherComponent)
	}
}

// On a host name one application strips a path on, the routes of every
// application get the writer of its patterns, and what cannot be written so is
// refused with both applications (go-kure/launcher#2213).
func TestSettleSharedRoutes_PatternRefusals(t *testing.T) {
	const host = "www.example.com"
	strips := func() ApplicationRoutes {
		return sharedApp("a", sharedRoutes{"web": strippingRoute{claimingRoute{sharedClaim(host, "/api")}}})
	}
	classless := sharedClaim(host, "/web")
	classless.Class = "no class"

	cases := []struct {
		name  string
		route stack.ApplicationConfig
		want  RouteError
		text  string
	}{
		{
			name:  "a path that differs in case",
			route: patternedRoute{claimingRoute{sharedClaim(host, "/API")}},
			want:  RouteError{Component: "api", OtherComponent: "web", Class: sharedNginx},
			text: `component "api" of application "b": host name "www.example.com" is read as patterns, ` +
				`because component "web" of application "a" strips a path there, so the paths`,
		},
		{
			name:  "a route that takes no writer",
			route: claimingRoute{sharedClaim(host, "/p")},
			want:  RouteError{Component: "api", OtherComponent: "web", Class: sharedNginx},
			text:  `launcher cannot write the paths of component "api" of application "b" as patterns`,
		},
		{
			name:  "an Ingress with no class",
			route: patternedRoute{claimingRoute{classless}},
			want:  RouteError{Component: "api", OtherComponent: "web", Class: "no class"},
			text:  `an Ingress with no ingressClassName may be read there too`,
		},
		{
			name:  "a route that claims nothing",
			route: unclaimedRefusal{},
			want:  RouteError{Component: "api", OtherComponent: "web"},
			text:  `so its paths cannot be written`,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			other := func() ApplicationRoutes { return sharedApp("b", sharedRoutes{"api": c.route}) }
			for _, apps := range [][]ApplicationRoutes{{strips(), other()}, {other(), strips()}} {
				_, err := SettleSharedRoutes(apps)
				var refusal *RouteError
				if !errors.As(err, &refusal) {
					t.Fatalf("SettleSharedRoutes = %v, want a *RouteError", err)
				}
				if !strings.Contains(refusal.message, c.text) {
					t.Errorf("text = %q, want it to hold %q", refusal.message, c.text)
				}
				got, want := *refusal, c.want
				got.message = ""
				want.Application, want.OtherApplication, want.Host = "b", "a", host
				if got != want {
					t.Errorf("refusal = %#v, want %#v", got, want)
				}
			}
		})
	}
}

// A refused route that claims nothing names no class, also where it wrote its
// path first and the other one is refused against it.
func TestSettleSharedRoutes_CollisionWithAClaimlessRoute(t *testing.T) {
	const host = "www.example.com"
	apps := []ApplicationRoutes{
		sharedApp("a", sharedRoutes{"canary": unclaimedPath{"/API"}}),
		sharedApp("b", sharedRoutes{"web": strippingRoute{claimingRoute{sharedClaim(host, "/api")}}}),
	}
	_, err := SettleSharedRoutes(apps)
	var refusal *RouteError
	if !errors.As(err, &refusal) {
		t.Fatalf("SettleSharedRoutes = %v, want a *RouteError", err)
	}
	got := *refusal
	got.message = ""
	want := RouteError{Application: "a", Component: "canary", OtherApplication: "b", OtherComponent: "web", Host: host}
	if got != want {
		t.Errorf("refusal = %#v, want %#v", got, want)
	}
}

// twoClasses claims a path on another class before the one it writes, as a
// config of a library may.
type twoClasses struct{ unclaimedPath }

func (r twoClasses) RouteClaims() []RouteClaim {
	other := sharedClaim("www.example.com", "/t")
	other.Class = `class "traefik"`
	return []RouteClaim{other, sharedClaim("www.example.com", r.path)}
}

// Where a route that wrote its path first is blamed for a collision, the class is
// the one it wrote into, whichever class its first claim names.
func TestSettleSharedRoutes_CollisionWithARouteOfTwoClasses(t *testing.T) {
	const host = "www.example.com"
	_, err := SettleSharedRoutes([]ApplicationRoutes{
		sharedApp("a", sharedRoutes{"two": twoClasses{unclaimedPath{"/API"}}}),
		sharedApp("b", sharedRoutes{"web": strippingRoute{claimingRoute{sharedClaim(host, "/api")}}}),
	})
	var refusal *RouteError
	if !errors.As(err, &refusal) {
		t.Fatalf("SettleSharedRoutes = %v, want a *RouteError", err)
	}
	if refusal.Component != "two" || refusal.Class != sharedNginx {
		t.Errorf("refusal = %#v, want component two on %s", *refusal, sharedNginx)
	}
}

// The call says once, for each host name and class, that it wrote the patterns of
// its own applications alone, where another one than the stripping one has a
// route there.
func TestSettleSharedRoutes_PatternLines(t *testing.T) {
	const host = "www.example.com"
	strips := func(application, path string) ApplicationRoutes {
		return sharedApp(application, sharedRoutes{"web": strippingRoute{claimingRoute{sharedClaim(host, path)}}})
	}
	patterned := func(application, host, path string) ApplicationRoutes {
		return sharedApp(application, sharedRoutes{"api": patternedRoute{claimingRoute{sharedClaim(host, path)}}})
	}
	const line = `component "web" of application "a" strips a path of host name "www.example.com" on the IngressClass "nginx", ` +
		`so every path of that host name is read as a pattern: the paths of the routes of this call were written as patterns, ` +
		`those of anything else on that host name were not`
	cases := []struct {
		name string
		apps []ApplicationRoutes
		want []string
	}{
		{"one application", []ApplicationRoutes{strips("a", "/x")}, nil},
		{"another application", []ApplicationRoutes{strips("a", "/x"), patterned("b", host, "/p")}, []string{line}},
		{"another host name", []ApplicationRoutes{strips("a", "/x"), patterned("b", "other.example.com", "/p")}, nil},
		{"two that strip", []ApplicationRoutes{strips("a", "/x"), strips("b", "/y")}, []string{line}},
		{"the same, the other way round", []ApplicationRoutes{strips("b", "/y"), strips("a", "/x")}, []string{line}},
		// A canary claims no address, and its paths are written all the same.
		{"another application's canary", []ApplicationRoutes{strips("a", "/x"), sharedApp("b", sharedRoutes{"canary": unclaimedPath{"/p"}})}, []string{line}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			lines, err := SettleSharedRoutes(c.apps)
			if err != nil || !slices.Equal(lines, c.want) {
				t.Errorf("SettleSharedRoutes = %q, %v, want %q", lines, err, c.want)
			}
		})
	}
}

// A member of a sibling group is handed the writer as any other route is.
func TestSettleSharedRoutes_SiblingGroupMember(t *testing.T) {
	const host = "www.example.com"
	var write PathWriter
	member := stack.NewApplication("api", "default",
		keptRoute{strippingRoute{claimingRoute{sharedClaim(host, "/p")}}, &write})
	group := &siblingGroupConfig{members: []*stack.Application{member}}
	grouped := ApplicationRoutes{Application: "b", Cluster: &stack.Cluster{Node: &stack.Node{Bundle: &stack.Bundle{
		Applications: []*stack.Application{stack.NewApplication("api", "default", group)},
	}}}}
	strips := sharedApp("a", sharedRoutes{"web": strippingRoute{claimingRoute{sharedClaim(host, "/x")}}})
	if _, err := SettleSharedRoutes([]ApplicationRoutes{strips, grouped}); err != nil {
		t.Fatalf("SettleSharedRoutes: %v", err)
	}
	if write == nil {
		t.Fatal("the member was handed no writer")
	}
}

func TestSettleSharedRoutes_Input(t *testing.T) {
	one := sharedApp("a", sharedRoutes{"web": sharedRoute("www.example.com", "/p")})
	twice := ApplicationRoutes{Application: "b", Cluster: one.Cluster}
	cases := []struct {
		name string
		apps []ApplicationRoutes
		want string
	}{
		{"no name", []ApplicationRoutes{{Cluster: one.Cluster}}, "SettleSharedRoutes: an application has no name"},
		{
			"one name twice", []ApplicationRoutes{one, one},
			`SettleSharedRoutes: application "a" is given twice; give each a name that is unique on the cluster`,
		},
		{"no cluster", []ApplicationRoutes{{Application: "a"}}, `SettleSharedRoutes: application "a" has no cluster`},
		{
			"one name twice, the first with no cluster", []ApplicationRoutes{{Application: "a"}, one},
			`SettleSharedRoutes: application "a" is given twice; give each a name that is unique on the cluster`,
		},
		{
			"one name twice, the second with no cluster", []ApplicationRoutes{one, {Application: "a"}},
			`SettleSharedRoutes: application "a" is given twice; give each a name that is unique on the cluster`,
		},
		{
			// One cluster under two names takes every address twice.
			"one cluster under two names", []ApplicationRoutes{one, twice},
			`component "web" of application "a" and component "web" of application "b": ` +
				`hostname "www.example.com", class "nginx", path "/p" (prefix) is claimed twice; give each its own path`,
		},
		{"one application", []ApplicationRoutes{one}, ""},
		{"none", nil, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			lines, err := SettleSharedRoutes(c.apps)
			got := ""
			if err != nil {
				got = err.Error()
			}
			if got != c.want || lines != nil {
				t.Errorf("SettleSharedRoutes = %q, %q, want no line and %q", lines, got, c.want)
			}
		})
	}
}

// Where the route that strips is refused for another one's spelling of its path,
// that one is the route named first.
func TestRouteError_TwoSpellingsOfOnePath(t *testing.T) {
	const host = "www.example.com"
	bundle := &stack.Bundle{Applications: []*stack.Application{
		stack.NewApplication("x", "default", patternedRoute{claimingRoute{
			RouteClaim{Component: "x", Class: sharedNginx, Ingress: true, Host: host, Path: "/API", Match: `path "/API" (prefix)`},
		}}),
		stack.NewApplication("api", "default", strippingRoute{claimingRoute{
			RouteClaim{Component: "api", Class: sharedNginx, Ingress: true, Host: host, Path: "/api", Match: `path "/api" (prefix)`},
		}}),
	}}
	_, err := writePathPatterns(&stack.Cluster{Node: &stack.Node{Bundle: bundle}}, nil)
	var refusal *RouteError
	if !errors.As(err, &refusal) {
		t.Fatalf("writePathPatterns = %v, want a *RouteError", err)
	}
	want := RouteError{
		Component: "x", OtherComponent: "api", Class: sharedNginx, Host: host,
		message: `component "api": host name "www.example.com" is read as patterns, because component "api" ` +
			`strips a path there, so the paths "/API" and "/api" are one address there: rename one`,
	}
	if *refusal != want {
		t.Errorf("refusal = %#v, want %#v", *refusal, want)
	}
}

// twoSpellingsRoute is one component's route that takes two paths.
type twoSpellingsRoute struct{ first, second claimingRoute }

func (twoSpellingsRoute) Generate(*stack.Application) ([]*client.Object, error) { return nil, nil }

func (r twoSpellingsRoute) RouteClaims() []RouteClaim {
	return []RouteClaim{r.first.claim, r.second.claim}
}

func (twoSpellingsRoute) StrippedHosts() (string, []string) { return "nginx", nil }

func (r twoSpellingsRoute) RewritePaths(_, _ string, write PathWriter) error {
	for _, claim := range r.RouteClaims() {
		if _, _, err := write(claim.Path, "Prefix"); err != nil {
			return err
		}
	}
	return nil
}

// What a refusal of one application's patterns names, where the route that
// strips first is not the other one at issue.
func TestRouteError_PatternRefusals(t *testing.T) {
	const host = "www.example.com"
	route := func(name, class, path string) claimingRoute {
		return claimingRoute{RouteClaim{Component: name, Class: class, Ingress: true, Host: host, Path: path, Match: `path "` + path + `" (prefix)`}}
	}
	app := func(name string, cfg stack.ApplicationConfig) *stack.Application {
		return stack.NewApplication(name, "default", cfg)
	}
	setup := app("setup", strippingRoute{route("setup", sharedNginx, "/setup")})
	web := app("web", patternedRoute{route("web", sharedNginx, "/API")})
	api := app("api", strippingRoute{route("api", sharedNginx, "/api")})

	cases := []struct {
		name string
		apps []*stack.Application
		want RouteError
		text string
	}{
		{
			name: "two spellings, the second stripper refused",
			apps: []*stack.Application{setup, web, api},
			want: RouteError{Component: "web", OtherComponent: "api", Class: sharedNginx},
			text: `component "api": host name "www.example.com" is read as patterns, because component "setup" strips`,
		},
		{
			name: "two spellings, the route that strips nothing refused",
			apps: []*stack.Application{setup, api, web},
			want: RouteError{Component: "web", OtherComponent: "api", Class: sharedNginx},
			text: `component "web": host name "www.example.com" is read as patterns, because component "setup" strips`,
		},
		{
			// The text of one application is as it was; the fields name it.
			name: "a stripper that claims nothing",
			apps: []*stack.Application{app("bare", unclaimedStrip{host}), app("x", route("x", sharedNginx, "/p"))},
			want: RouteError{Component: "x", OtherComponent: "bare", Class: sharedNginx},
			text: `component "x": host name "www.example.com" is read as patterns, because component "" strips`,
		},
		{
			// Its own two spellings are no refusal between two components: the
			// route that strips stays named.
			name: "two spellings of one component",
			apps: []*stack.Application{setup, app("web", twoSpellingsRoute{
				route("web", sharedNginx, "/API"), route("web", sharedNginx, "/api"),
			})},
			want: RouteError{Component: "web", OtherComponent: "setup", Class: sharedNginx},
			text: `component "web": host name "www.example.com" is read as patterns, because component "setup" strips`,
		},
		{
			name: "an Ingress with no class",
			apps: []*stack.Application{api, app("x", route("x", "no class", "/web"))},
			want: RouteError{Component: "x", OtherComponent: "api", Class: "no class"},
			text: `names no IngressClass`,
		},
		{
			// A route that claims nothing names no class of its own: a canary
			// Ingress is one, with a class or without.
			name: "a refused route that claims nothing",
			apps: []*stack.Application{api, app("lib", unclaimedRefusal{})},
			want: RouteError{Component: "lib", OtherComponent: "api"},
			text: `component "lib": host name "www.example.com" is read as patterns, because component "api" strips`,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bundle := &stack.Bundle{Applications: c.apps}
			_, err := writePathPatterns(&stack.Cluster{Node: &stack.Node{Bundle: bundle}}, nil)
			var refusal *RouteError
			if !errors.As(err, &refusal) {
				t.Fatalf("writePathPatterns = %v, want a *RouteError", err)
			}
			if !strings.Contains(refusal.message, c.text) {
				t.Errorf("text = %q, want it to hold %q", refusal.message, c.text)
			}
			got, want := *refusal, c.want
			got.message, want.Host = "", host
			if got != want {
				t.Errorf("refusal = %#v, want %#v", got, want)
			}
		})
	}
}

// Every order of three routes, each an Exact or a Prefix path in one of three
// spellings, with a class or without, beside one that strips: the refusal is of
// the first route that cannot be written, and names it, the route that has a
// part in it, its class and the host name.
func TestRouteError_SpellingShapes(t *testing.T) {
	const host = "www.example.com"
	type shape struct {
		path             string
		exact, classless bool
	}
	var shapes []shape
	for _, path := range []string{"/API", "/api", "/API/"} {
		for _, exact := range []bool{false, true} {
			shapes = append(shapes, shape{path, exact, false}, shape{path, exact, true})
		}
	}
	// Two paths are one address where they differ in case, a last "/" not
	// counted, unless both are Exact and only one of them has it.
	collide := func(a, b shape) bool {
		lastSlash := func(s shape) bool { return strings.HasSuffix(s.path, "/") }
		return strings.TrimRight(a.path, "/") != strings.TrimRight(b.path, "/") &&
			(!a.exact || !b.exact || lastSlash(a) == lastSlash(b))
	}
	names := []string{"x", "y", "z"}
	expected := func(three []shape) (RouteError, bool) {
		for i, s := range three {
			if s.classless {
				return RouteError{Component: names[i], OtherComponent: "setup", Class: "no class", Host: host}, true
			}
			for j, was := range three[:i] {
				if collide(was, s) {
					return RouteError{Component: names[i], OtherComponent: names[j], Class: sharedNginx, Host: host}, true
				}
			}
		}
		return RouteError{}, false
	}
	build := func(three []shape) *stack.Cluster {
		apps := []*stack.Application{stack.NewApplication("setup", "default", strippingRoute{claimingRoute{
			RouteClaim{Component: "setup", Class: sharedNginx, Ingress: true, Host: host, Path: "/setup", Match: `path "/setup" (prefix)`},
		}})}
		for i, s := range three {
			claim := RouteClaim{Component: names[i], Class: sharedNginx, Ingress: true, Host: host, Path: s.path, Match: `path "` + s.path + `" (prefix)`}
			if s.exact {
				claim.Match = `path "` + s.path + `" (exact)`
			}
			if s.classless {
				claim.Class = "no class"
			}
			apps = append(apps, stack.NewApplication(names[i], "default", patternedRoute{claimingRoute{claim}}))
		}
		return &stack.Cluster{Node: &stack.Node{Bundle: &stack.Bundle{Applications: apps}}}
	}
	for _, x := range shapes {
		for _, y := range shapes {
			for _, z := range shapes {
				three := []shape{x, y, z}
				want, refused := expected(three)
				_, err := writePathPatterns(build(three), nil)
				var refusal *RouteError
				if !errors.As(err, &refusal) {
					if refused || err != nil {
						t.Fatalf("%+v: writePathPatterns = %v, want %#v", three, err, want)
					}
					continue
				}
				got := *refusal
				got.message = ""
				if got != want {
					t.Fatalf("%+v: refusal = %#v, want %#v", three, got, want)
				}
			}
		}
	}
}

// Transform refuses with the same type, and names no application.
func TestRouteError_OfOneApplication(t *testing.T) {
	const host = "www.example.com"
	bundle := &stack.Bundle{Applications: []*stack.Application{
		stack.NewApplication("api", "default", strippingRoute{claimingRoute{
			RouteClaim{Component: "api", Class: sharedNginx, Ingress: true, Host: host, Path: "/api", Match: `path "/api" (prefix)`},
		}}),
		stack.NewApplication("x", "default", claimingRoute{
			RouteClaim{Component: "x", Class: sharedNginx, Ingress: true, Host: host, Path: "/p", Match: `path "/p" (prefix)`},
		}),
	}}
	_, err := writePathPatterns(&stack.Cluster{Node: &stack.Node{Bundle: bundle}}, nil)
	var refusal *RouteError
	if !errors.As(err, &refusal) {
		t.Fatalf("writePathPatterns = %v, want a *RouteError", err)
	}
	got := *refusal
	got.message = ""
	want := RouteError{Component: "x", OtherComponent: "api", Class: sharedNginx, Host: host}
	if got != want {
		t.Errorf("refusal = %#v, want %#v", got, want)
	}
}
