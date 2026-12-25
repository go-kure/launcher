package traits_test

import "github.com/go-kure/launcher/pkg/oam"

// The route classes of a test's Cluster Profile. A profile has one default among
// them, so a document that leaves `class` unwritten takes it only on the trait
// whose class type the default is.

// ingressClasses is one IngressClass, the default, serving public, whose traffic
// comes from the namespaces named.
func ingressClasses(from ...string) []oam.ClusterClass {
	return []oam.ClusterClass{{
		Name: "nginx", Type: "networking.k8s.io/v1/IngressClass",
		Default: true, Serves: []string{"public"}, TrafficFrom: trafficFrom(from),
	}}
}

// gatewayClasses is one Gateway, the default, serving internal, whose traffic
// comes from the namespaces named.
func gatewayClasses(from ...string) []oam.ClusterClass {
	return []oam.ClusterClass{{
		Name: "office", Type: "gateway.networking.k8s.io/v1/Gateway",
		Namespace: "gateway-system", TLS: "gateway",
		Default: true, Serves: []string{"internal"}, TrafficFrom: trafficFrom(from),
	}}
}

func trafficFrom(namespaces []string) []oam.ClusterTrafficSource {
	var out []oam.ClusterTrafficSource
	for _, namespace := range namespaces {
		out = append(out, oam.ClusterTrafficSource{Namespace: namespace})
	}
	return out
}
