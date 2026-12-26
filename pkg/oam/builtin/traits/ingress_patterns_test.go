package traits

import (
	"reflect"
	"testing"

	"github.com/go-kure/kure/pkg/stack"
	networkingv1 "k8s.io/api/networking/v1"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/internal/ingressnginx"
)

// wrappedRouteConfig is another package's wrapper of a route that has a say of
// its own on the paths, and says what it wraps (oam.ConfigWrapper).
type wrappedRouteConfig struct {
	*IngressConfig
	asked *bool
}

func (w wrappedRouteConfig) WrappedApplicationConfig() stack.ApplicationConfig {
	return w.IngressConfig
}

func (w wrappedRouteConfig) RewritePaths(class, host string, write oam.PathWriter) error {
	*w.asked = true
	return w.IngressConfig.RewritePaths(class, host, write)
}

// A decorating trait asks such a wrapper, and does not go past it to the route.
func TestDecorator_AsksAWrappedRoute(t *testing.T) {
	asked := false
	decorated := decoratorBase{Inner: wrappedRouteConfig{&IngressConfig{IngressClassName: "nginx"}, &asked}}
	if err := decorated.RewritePaths("nginx", "www.example.com", ingressnginx.NewPatterns().Write); err != nil {
		t.Fatalf("RewritePaths: %v", err)
	}
	if !asked {
		t.Error("the wrapper was not asked")
	}
}

// A route that got no class takes no pattern, and stops on a path a pattern
// would read otherwise: the cluster's default class may be the one that strips.
func TestIngressConfig_NoClassOnAPatternHost(t *testing.T) {
	for _, c := range []struct {
		path, pathType string
		refused        bool
	}{
		{"/", "Prefix", false},
		{"/api", "Prefix", true},
	} {
		config := &IngressConfig{
			Rules: []IngressRule{{Host: "www.example.com", Paths: []IngressPath{{Path: c.path, PathType: c.pathType}}}},
		}
		write := func(string, string) (string, string, error) {
			t.Error("a route with no class was handed to the writer")
			return "", "", nil
		}
		if err := config.RewritePaths("nginx", "www.example.com", write); (err != nil) != c.refused {
			t.Errorf("RewritePaths(%q, %q) = %v, want refused %t", c.path, c.pathType, err, c.refused)
		}
	}
}

// The paths change in what Generate returns alone: the rules, which the claims,
// the certificates and the network rules read, stay as written, and a second
// Generate gives the same.
func TestIngressConfig_PatternsAreWrittenInGenerateAlone(t *testing.T) {
	config := &IngressConfig{
		IngressClassName: "nginx",
		ServiceName:      "api",
		Rules:            []IngressRule{{Host: "www.example.com", Paths: []IngressPath{{Path: "/api", PathType: "Prefix", Port: 8080}}}},
	}
	claims := config.RouteClaims()
	if err := config.RewritePaths("nginx", "www.example.com", ingressnginx.NewPatterns().Write); err != nil {
		t.Fatalf("RewritePaths: %v", err)
	}
	for range 2 {
		objects, err := config.Generate(stack.NewApplication("api", "default", config))
		if err != nil {
			t.Fatalf("Generate: %v", err)
		}
		ingress, ok := (*objects[0]).(*networkingv1.Ingress)
		if !ok {
			t.Fatalf("Generate returned %T", *objects[0])
		}
		if got := ingress.Spec.Rules[0].HTTP.Paths[0].Path; got != "/api(/|$)(.*)" {
			t.Errorf("path = %q, want the pattern", got)
		}
	}
	if got := config.Rules[0].Paths[0].Path; got != "/api" {
		t.Errorf("the rules hold %q, want /api as written", got)
	}
	if got := config.RouteClaims(); !reflect.DeepEqual(got, claims) {
		t.Errorf("claims = %v, want %v", got, claims)
	}
}
