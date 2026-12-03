package oam

import (
	"slices"
	"testing"

	"github.com/go-kure/kure/pkg/stack"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/go-kure/launcher/pkg/oam/netpol"
)

// go-kure/launcher#1829: a component a rule emits under another name than its authored one (a
// model part, "shop-app" for the authored "shop") is a connection peer under the authored name:
// the platform keys EgressPeers and IngressPeers by the component it knows. The synthesis finds
// the peers of the authored component when the emitted name has none, and attaches one policy
// per authored component, not one per emitted part.

// podsStubConfig is an application config whose component runs pods.
type podsStubConfig struct{ stubAppConfig }

func (*podsStubConfig) ServiceAccountName() (string, bool) { return "", true }

// peerEntry is one emitted component of the authored component authored, with a config that runs
// pods or not.
type peerEntry struct {
	name, authored string
	pods           bool
}

// peerFixture builds a single-leaf cluster holding one application per entry, and the
// componentMap the transform builds for them.
func peerFixture(entries ...peerEntry) (*stack.Cluster, map[string]componentEntry) {
	var apps []*stack.Application
	componentMap := map[string]componentEntry{}
	for i, e := range entries {
		var cfg stack.ApplicationConfig = &stubAppConfig{}
		if e.pods {
			cfg = &podsStubConfig{}
		}
		app := stack.NewApplication(e.name, "default", cfg)
		apps = append(apps, app)
		comp := Component{Name: e.name}
		if e.authored != "" {
			comp.origin = &Origin{Component: e.authored}
		}
		componentMap[e.name] = componentEntry{index: i, component: comp, app: app}
	}
	return &stack.Cluster{Node: &stack.Node{Bundle: &stack.Bundle{Applications: apps}}}, componentMap
}

var dbEgressPeer = netpol.EgressPeer{
	Namespace:   "data",
	PodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "pg"}},
	Ports:       []intstr.IntOrString{intstr.FromInt32(5432)},
}

// synthesizedNames returns the names of the applications synthesis added: those with the suffix.
func synthesizedNames(cluster *stack.Cluster, suffix string) []string {
	var out []string
	for _, n := range egressAppNames(cluster) {
		if len(n) > len(suffix) && n[len(n)-len(suffix):] == suffix {
			out = append(out, n)
		}
	}
	return out
}

func TestSynthesizeEgress_FallsBackToTheAuthoredComponent(t *testing.T) {
	for _, tc := range []struct {
		name    string
		entries []peerEntry
		peers   map[string][]netpol.EgressPeer
		want    []string
	}{
		{
			name:    "a model part that runs pods gets the policy of its authored component",
			entries: []peerEntry{{"shop-app", "shop", true}},
			peers:   map[string][]netpol.EgressPeer{"shop": {dbEgressPeer}},
			want:    []string{"shop-app-allow-egress-traffic"},
		},
		{
			name:    "two parts that run pods get one policy, on the first by name",
			entries: []peerEntry{{"shop-worker", "shop", true}, {"shop-app", "shop", true}},
			peers:   map[string][]netpol.EgressPeer{"shop": {dbEgressPeer}},
			want:    []string{"shop-app-allow-egress-traffic"},
		},
		{
			name:    "a part that runs no pods is skipped for the first that does",
			entries: []peerEntry{{"shop-aaa", "shop", false}, {"shop-app", "shop", true}},
			peers:   map[string][]netpol.EgressPeer{"shop": {dbEgressPeer}},
			want:    []string{"shop-app-allow-egress-traffic"},
		},
		{
			name:    "no part runs pods: no policy",
			entries: []peerEntry{{"shop-config", "shop", false}},
			peers:   map[string][]netpol.EgressPeer{"shop": {dbEgressPeer}},
			want:    nil,
		},
		{
			name:    "peers keyed by the emitted name win and the authored name adds nothing",
			entries: []peerEntry{{"shop-app", "shop", true}, {"shop-worker", "shop", true}},
			peers:   map[string][]netpol.EgressPeer{"shop-worker": {dbEgressPeer}, "shop": {dbEgressPeer}},
			want:    []string{"shop-worker-allow-egress-traffic"},
		},
		{
			name:    "a component under its own name is looked up once, as before",
			entries: []peerEntry{{"shop", "shop", true}},
			peers:   map[string][]netpol.EgressPeer{"shop": {dbEgressPeer}},
			want:    []string{"shop-allow-egress-traffic"},
		},
		{
			name:    "another authored component's peers are not borrowed",
			entries: []peerEntry{{"shop-app", "shop", true}},
			peers:   map[string][]netpol.EgressPeer{"blog": {dbEgressPeer}},
			want:    nil,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cluster, componentMap := peerFixture(tc.entries...)
			if err := synthesizeEgressNetworkPolicies(cluster, componentMap, tc.peers, ComponentLabel); err != nil {
				t.Fatalf("synthesizeEgressNetworkPolicies: %v", err)
			}
			got := synthesizedNames(cluster, "-allow-egress-traffic")
			if !slices.Equal(got, tc.want) {
				t.Errorf("egress policies = %v, want %v", got, tc.want)
			}
		})
	}
}

func ingressPeerOf(selector string) netpol.IngressPeer {
	return netpol.IngressPeer{
		Endpoint: netpol.Endpoint{
			PodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": selector}},
			Ports:       []intstr.IntOrString{intstr.FromInt32(8080)},
		},
		Sources: []netpol.TrafficSource{{Namespace: "edge", PodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "gw"}}}},
	}
}

func TestSynthesizeEndpointIngress_FallsBackToTheAuthoredComponent(t *testing.T) {
	for _, tc := range []struct {
		name    string
		entries []peerEntry
		peers   map[string][]netpol.IngressPeer
		want    int // endpoint-ingress policies
		on      string
	}{
		{
			name:    "a model part gets the policy of its authored component",
			entries: []peerEntry{{"shop-app", "shop", true}},
			peers:   map[string][]netpol.IngressPeer{"shop": {ingressPeerOf("shop-app")}},
			want:    1, on: "shop-app",
		},
		{
			name:    "two parts get one policy, on the first by name, whether or not it runs pods",
			entries: []peerEntry{{"shop-worker", "shop", true}, {"shop-db", "shop", false}},
			peers:   map[string][]netpol.IngressPeer{"shop": {ingressPeerOf("shop-db")}},
			want:    1, on: "shop-db",
		},
		{
			name:    "peers keyed by the emitted name win",
			entries: []peerEntry{{"shop-app", "shop", true}, {"shop-worker", "shop", true}},
			peers:   map[string][]netpol.IngressPeer{"shop-worker": {ingressPeerOf("shop-worker")}, "shop": {ingressPeerOf("shop-app")}},
			want:    1, on: "shop-worker",
		},
		{
			name:    "a component under its own name is looked up once, as before",
			entries: []peerEntry{{"shop", "shop", true}},
			peers:   map[string][]netpol.IngressPeer{"shop": {ingressPeerOf("shop")}},
			want:    1, on: "shop",
		},
		{
			name:    "another authored component's peers are not borrowed",
			entries: []peerEntry{{"shop-app", "shop", true}},
			peers:   map[string][]netpol.IngressPeer{"blog": {ingressPeerOf("blog")}},
			want:    0,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cluster, componentMap := peerFixture(tc.entries...)
			synthesizeEndpointIngressNetworkPolicies(cluster, componentMap, tc.peers)
			got := synthesizedNames(cluster, "-allow-endpoint-ingress")
			if len(got) != tc.want {
				t.Fatalf("endpoint-ingress policies = %v, want %d", got, tc.want)
			}
			if tc.want == 1 && got[0] != tc.on+"-allow-endpoint-ingress" {
				t.Errorf("endpoint-ingress policy = %q, want it on %q", got[0], tc.on)
			}
		})
	}
}
