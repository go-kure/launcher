package oam

import (
	"reflect"
	"sync"
	"testing"

	"github.com/go-kure/kure/pkg/stack"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// claimingRoute is a route config of another package that knows nothing of path
// patterns: it claims one address and generates nothing.
type claimingRoute struct{ claim RouteClaim }

func (r claimingRoute) Generate(*stack.Application) ([]*client.Object, error) { return nil, nil }

func (r claimingRoute) RouteClaims() []RouteClaim { return []RouteClaim{r.claim} }

// strippingRoute cuts the path of its claim off on the class "nginx".
type strippingRoute struct{ claimingRoute }

func (r strippingRoute) StrippedHosts() (string, []string) { return "nginx", []string{r.claim.Host} }

func (r strippingRoute) RewritePaths(class, host string, write PathWriter) error {
	if class != "nginx" || host != r.claim.Host {
		return nil
	}
	_, _, err := write(r.claim.Path, "Prefix")
	return err
}

// wrappedRoute holds a route and says so (ConfigWrapper).
type wrappedRoute struct{ inner stack.ApplicationConfig }

func (w wrappedRoute) Generate(app *stack.Application) ([]*client.Object, error) {
	return w.inner.Generate(app)
}

func (w wrappedRoute) WrappedApplicationConfig() stack.ApplicationConfig { return w.inner }

// keptRoute keeps the writer it is handed, as a route does for Generate.
type keptRoute struct {
	strippingRoute
	write *PathWriter
}

func (r keptRoute) RewritePaths(class, host string, write PathWriter) error {
	*r.write = write
	return r.strippingRoute.RewritePaths(class, host, write)
}

// A caller may generate one transformed config several times at once.
func TestWritePathPatterns_TheWriterIsUsedAtOnce(t *testing.T) {
	var write PathWriter
	claim := RouteClaim{Component: "api", Class: `class "nginx"`, Ingress: true, Host: "www.example.com", Path: "/api",
		Match: `path "/api" (prefix)`}
	route := keptRoute{strippingRoute{claimingRoute{claim}}, &write}
	bundle := &stack.Bundle{Applications: []*stack.Application{stack.NewApplication("api", "default", route)}}
	if _, err := writePathPatterns(&stack.Cluster{Node: &stack.Node{Bundle: bundle}}, nil); err != nil {
		t.Fatalf("writePathPatterns: %v", err)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if _, _, err := write("/api", "Prefix"); err != nil {
				t.Errorf("write: %v", err)
			}
		})
	}
	wg.Wait()
}

func TestWritePathPatterns_RouteThatTakesNoWriter(t *testing.T) {
	claim := func(component, class, host, path, kind string) RouteClaim {
		return RouteClaim{
			Component: component, Class: class, Ingress: true, Host: host, Path: path,
			Match: `path "` + path + `" (` + kind + `)`,
		}
	}
	const nginx = `class "nginx"`
	const read = `component "x": host name "www.example.com" is read as patterns, because component "api" ` +
		`strips a path there, `
	const refusal = read + `and launcher cannot write the paths of component "x" as patterns: an Ingress has to set ` +
		`ingressClassName, and a route config of a library has to implement oam.PathPatternRoute`
	const classless = read + `and the Ingress of component "x" names no IngressClass, so it may take the cluster's ` +
		`default one: set ingressClassName`
	strip := strippingRoute{claimingRoute{claim("api", nginx, "www.example.com", "/api", "prefix")}}
	gateway := claim("x", `Gateway "infra/edge"`, "www.example.com", "/p", "prefix")
	gateway.Ingress = false
	cases := []struct {
		name  string
		other stack.ApplicationConfig
		want  string
	}{
		{"a path", claimingRoute{claim("x", nginx, "www.example.com", "/p", "prefix")}, refusal},
		{"a wrapped one", wrappedRoute{claimingRoute{claim("x", nginx, "www.example.com", "/p", "prefix")}}, refusal},
		{"the root alone", claimingRoute{claim("x", nginx, "www.example.com", "/", "exact")}, refusal},
		{"no class named", claimingRoute{claim("x", "no class", "www.example.com", "/p", "prefix")}, classless},
		{"no class named, the root prefix", claimingRoute{claim("x", "no class", "www.example.com", "/", "prefix")}, ""},
		// "/" as a prefix takes the same requests as a pattern.
		{"the root prefix", claimingRoute{claim("x", nginx, "www.example.com", "/", "prefix")}, ""},
		{"another host name", claimingRoute{claim("x", nginx, "other.example.com", "/p", "prefix")}, ""},
		{"another class", claimingRoute{claim("x", `class "other"`, "www.example.com", "/p", "prefix")}, ""},
		{"a route of a Gateway", claimingRoute{gateway}, ""},
		// A wrapper is read through, so a route that takes the writer is handed it.
		{"a wrapped route that strips", wrappedRoute{strippingRoute{claimingRoute{claim("x", nginx, "www.example.com", "/p", "prefix")}}}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bundle := &stack.Bundle{Applications: []*stack.Application{
				stack.NewApplication("api", "default", strip),
				stack.NewApplication("x", "default", c.other),
			}}
			lines, err := writePathPatterns(&stack.Cluster{Node: &stack.Node{Bundle: bundle}}, nil)
			got := ""
			if err != nil {
				got = err.Error()
			}
			if got != c.want {
				t.Fatalf("writePathPatterns = %q, want %q", got, c.want)
			}
			want := []string{`component "api": the IngressClass "nginx" strips "/api" with a pattern, so ingress-nginx ` +
				`reads every path of host name "www.example.com" as a pattern: upper and lower case then match alike, ` +
				`also in the routes of another application on that host name`}
			if err == nil && !reflect.DeepEqual(lines, want) {
				t.Errorf("lines = %q, want %q", lines, want)
			}
		})
	}
}
