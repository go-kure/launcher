package oam

import (
	"reflect"
	"slices"
	"sort"
	"strings"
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
		if strings.HasSuffix(n, suffix) && n != suffix {
			out = append(out, n)
		}
	}
	sort.Strings(out)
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
			name:    "every part gets its own policy",
			entries: []peerEntry{{"shop-worker", "shop", true}, {"shop-app", "shop", true}},
			peers:   map[string][]netpol.EgressPeer{"shop": {dbEgressPeer}},
			want:    []string{"shop-app-allow-egress-traffic", "shop-worker-allow-egress-traffic"},
		},
		{
			name:    "a part whose config does not say it runs pods gets one too (a Helm or passthrough part)",
			entries: []peerEntry{{"shop-chart", "shop", false}},
			peers:   map[string][]netpol.EgressPeer{"shop": {dbEgressPeer}},
			want:    []string{"shop-chart-allow-egress-traffic"},
		},
		{
			name:    "a part with peers of its own keeps them and the others read the authored component's",
			entries: []peerEntry{{"shop-app", "shop", true}, {"shop-worker", "shop", true}},
			peers:   map[string][]netpol.EgressPeer{"shop-worker": {dbEgressPeer}, "shop": {dbEgressPeer}},
			want:    []string{"shop-app-allow-egress-traffic", "shop-worker-allow-egress-traffic"},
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

// TestSynthesizeEgress_AnEntryKeepsItsOwnPeers: a part with peers under its own name gets those, and
// a sibling without gets the authored component's, each to a different destination so that reading
// the wrong list shows.
func TestSynthesizeEgress_AnEntryKeepsItsOwnPeers(t *testing.T) {
	cluster, componentMap := peerFixture(peerEntry{"shop-app", "shop", true}, peerEntry{"shop-worker", "shop", true})
	own := dbEgressPeer
	own.Namespace = "own"
	peers := map[string][]netpol.EgressPeer{"shop": {dbEgressPeer}, "shop-worker": {own}}
	if err := synthesizeEgressNetworkPolicies(cluster, componentMap, peers, ComponentLabel); err != nil {
		t.Fatalf("synthesizeEgressNetworkPolicies: %v", err)
	}
	got := map[string]string{}
	for _, a := range cluster.Node.Bundle.Applications {
		if cfg, ok := a.Config.(*componentEgressPolicyConfig); ok {
			if len(cfg.Peers) != 1 {
				t.Fatalf("%s has %d peers, want 1", cfg.ComponentName, len(cfg.Peers))
			}
			got[cfg.ComponentName] = cfg.Peers[0].Namespace
		}
	}
	want := map[string]string{"shop-app": "data", "shop-worker": "own"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("destinations = %v, want %v", got, want)
	}
}

// TestSynthesizeEgress_UnderTheAppKeyEachPartSelectsItsOwnPods: with ComponentLabelKey "app" a part
// keeps its own label value beside the authored component's, so each part's policy selects both
// and the sibling parts are all allowed out (go-kure/launcher#1834 review).
func TestSynthesizeEgress_UnderTheAppKeyEachPartSelectsItsOwnPods(t *testing.T) {
	cluster, componentMap := peerFixture(peerEntry{"shop-app", "shop", true}, peerEntry{"shop-worker", "shop", true})
	peers := map[string][]netpol.EgressPeer{"shop": {dbEgressPeer}}
	if err := synthesizeEgressNetworkPolicies(cluster, componentMap, peers, appLabelKey); err != nil {
		t.Fatalf("synthesizeEgressNetworkPolicies: %v", err)
	}
	seen := map[string][]string{}
	for _, a := range cluster.Node.Bundle.Applications {
		cfg, ok := a.Config.(*componentEgressPolicyConfig)
		if !ok {
			continue
		}
		np := egressPolicyFromGenerate(t, cfg)
		if len(np.Spec.PodSelector.MatchExpressions) != 1 {
			t.Fatalf("%s selector = %+v, want one In expression", a.Name, np.Spec.PodSelector)
		}
		seen[cfg.ComponentName] = np.Spec.PodSelector.MatchExpressions[0].Values
	}
	for part, want := range map[string][]string{"shop-app": {"shop", "shop-app"}, "shop-worker": {"shop", "shop-worker"}} {
		if !slices.Equal(seen[part], want) {
			t.Errorf("%s selects %v, want %v", part, seen[part], want)
		}
	}
}

// TestCheckPeerKeys: a peers key that is the emitted name of one component's entry and the
// authored name of another component refuses the build, naming the key and both components.
func TestCheckPeerKeys(t *testing.T) {
	// Models authored "shop" and "shop-app" emit the entries "shop-app" and "shop-app-web".
	_, componentMap := peerFixture(peerEntry{"shop-app", "shop", true}, peerEntry{"shop-app-web", "shop-app", true})
	err := checkPeerKeys(componentMap, []string{"shop-app"})
	if err == nil {
		t.Fatal("an ambiguous key was accepted")
	}
	for _, want := range []string{`"shop-app"`, `"shop"`, `"shop-app-web"`} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not name %s", err, want)
		}
	}
	for name, keys := range map[string][]string{
		"the authored key of the first":      {"shop"},
		"a key no entry has":                 {"blog"},
		"the entry that is its own authored": {"shop-app-web"},
		"no keys":                            nil,
	} {
		if err := checkPeerKeys(componentMap, keys); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A component under its own name is never ambiguous with itself.
	_, own := peerFixture(peerEntry{"shop", "shop", true})
	if err := checkPeerKeys(own, []string{"shop"}); err != nil {
		t.Errorf("a component under its own name: %v", err)
	}
}
