package oam

import (
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/go-kure/launcher/pkg/oam/netpol"
)

// The all-ports form (go-kure/launcher#1851): an explicit, platform-supplied AllPorts on
// netpol.Endpoint and netpol.EgressPeer means every TCP port of the selected pods. It is
// never the meaning of an empty Ports.

func allPortsEndpoint() netpol.Endpoint {
	return netpol.Endpoint{
		PodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"gokure.dev/component": "shop"}},
		AllPorts:    true,
	}
}

func allPortsPeer() netpol.EgressPeer {
	return netpol.EgressPeer{
		Namespace:   "shop",
		PodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"gokure.dev/component": "shop"}},
		AllPorts:    true,
	}
}

// assertAllTCPPorts checks that ports is exactly one entry with protocol TCP and no port: the
// NetworkPolicy form of every TCP port.
func assertAllTCPPorts(t *testing.T, what string, ports []networkingv1.NetworkPolicyPort) {
	t.Helper()
	if len(ports) != 1 {
		t.Fatalf("%s: ports = %+v, want exactly [{protocol: TCP}]", what, ports)
	}
	p := ports[0]
	if p.Protocol == nil || *p.Protocol != corev1.ProtocolTCP || p.Port != nil || p.EndPort != nil {
		t.Errorf("%s: port = %+v, want {protocol: TCP} with no port", what, p)
	}
}

var badSelectors = map[string]*metav1.LabelSelector{
	"nil selector":       nil,
	"empty matchLabels":  {MatchLabels: map[string]string{}},
	"matchExpressions":   {MatchLabels: map[string]string{"a": "b"}, MatchExpressions: []metav1.LabelSelectorRequirement{{Key: "x", Operator: metav1.LabelSelectorOpExists}}},
	"only an expression": {MatchExpressions: []metav1.LabelSelectorRequirement{{Key: "x", Operator: metav1.LabelSelectorOpExists}}},
}

// --- Endpoint: validation, rules 1 to 4 ---

func TestValidateEndpoint_AllPorts(t *testing.T) {
	withPorts := allPortsEndpoint()
	withPorts.Ports = []intstr.IntOrString{intstr.FromInt32(8080)}
	cases := []struct {
		name    string
		ep      netpol.Endpoint
		wantErr string
	}{
		{"all ports, no ports", allPortsEndpoint(), ""},
		{"all ports, TCP", func() netpol.Endpoint { e := allPortsEndpoint(); e.Protocol = corev1.ProtocolTCP; return e }(), ""},
		{"all ports with ports (rule 1)", withPorts, "exclusive"},
		{"all ports, UDP (rule 3)", func() netpol.Endpoint { e := allPortsEndpoint(); e.Protocol = corev1.ProtocolUDP; return e }(), "TCP"},
		{"all ports, SCTP (rule 3)", func() netpol.Endpoint { e := allPortsEndpoint(); e.Protocol = corev1.ProtocolSCTP; return e }(), "TCP"},
		{"no ports, no all ports (rule 4)", netpol.Endpoint{PodSelector: allPortsEndpoint().PodSelector}, "at least one port"},
	}
	for name, sel := range badSelectors {
		e := allPortsEndpoint()
		e.PodSelector = sel
		cases = append(cases, struct {
			name    string
			ep      netpol.Endpoint
			wantErr string
		}{"all ports, " + name + " (rule 2)", e, "pod selector"})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validateEndpoint(tc.ep)
			if tc.wantErr == "" {
				if err != nil {
					t.Errorf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("err = %v, want it to contain %q", err, tc.wantErr)
			}
		})
	}
}

// --- Endpoint ingress: emission, rules 2, 5 and 6 ---

func TestEndpointIngress_AllPortsEmitsTCPWithNoPort(t *testing.T) {
	cfg := &componentEndpointIngressPolicyConfig{
		ComponentName: "shop",
		Endpoint:      allPortsEndpoint(),
		Rules: []endpointIngressRule{{Sources: []netpol.TrafficSource{
			src("web", "gokure.dev/component", "web"),
			{Namespace: "other"}, // namespace-wide: dropped
		}}},
	}
	np := endpointPolicyOrNil(t, cfg)
	if np == nil {
		t.Fatal("expected a policy, got nil")
	}
	if got := np.Spec.PodSelector.MatchLabels; len(got) != 1 || got["gokure.dev/component"] != "shop" {
		t.Errorf("podSelector = %v, want the endpoint's own gokure.dev/component=shop", got)
	}
	if len(np.Spec.Ingress) != 1 {
		t.Fatalf("ingress = %+v, want one rule", np.Spec.Ingress)
	}
	rule := np.Spec.Ingress[0]
	assertAllTCPPorts(t, "ingress rule", rule.Ports)
	if len(rule.From) != 1 || rule.From[0].PodSelector.MatchLabels["gokure.dev/component"] != "web" {
		t.Errorf("from = %+v, want only the valid source web", rule.From)
	}
}

// Rule 5: sources are unchanged, so an all-ports endpoint with only namespace-wide sources emits
// nothing, through Generate and through groupIngressPeers alike.
func TestEndpointIngress_AllPortsNamespaceWideSourcesEmitNothing(t *testing.T) {
	sources := []netpol.TrafficSource{{Namespace: "web"}, {Namespace: "other", PodSelector: &metav1.LabelSelector{}}}
	cfg := &componentEndpointIngressPolicyConfig{ComponentName: "shop", Endpoint: allPortsEndpoint(), Rules: []endpointIngressRule{{Sources: sources}}}
	if np := endpointPolicyOrNil(t, cfg); np != nil {
		t.Errorf("expected no policy, got %+v", np.Spec)
	}
	if groups := groupIngressPeers([]netpol.IngressPeer{{Endpoint: allPortsEndpoint(), Sources: sources}}); len(groups) != 0 {
		t.Errorf("expected no group, got %+v", groups)
	}
}

// Rule 2 on the ingress side (lead ruling R1): an all-ports endpoint with a malformed selector is
// dropped, fail-closed, and emits no policy. This fails if the selector check is removed for the
// all-ports form, because the policy would then select every pod of the namespace.
func TestEndpointIngress_AllPortsBadSelectorEmitsNothing(t *testing.T) {
	for name, sel := range badSelectors {
		t.Run(name, func(t *testing.T) {
			ep := allPortsEndpoint()
			ep.PodSelector = sel
			srcs := []netpol.TrafficSource{src("web", "gokure.dev/component", "web")}
			if groups := groupIngressPeers([]netpol.IngressPeer{{Endpoint: ep, Sources: srcs}}); len(groups) != 0 {
				t.Errorf("groupIngressPeers kept an all-ports endpoint with %s: %+v", name, groups)
			}
			cfg := &componentEndpointIngressPolicyConfig{ComponentName: "shop", Endpoint: ep, Rules: []endpointIngressRule{{Sources: srcs}}}
			if np := endpointPolicyOrNil(t, cfg); np != nil {
				t.Errorf("Generate emitted a policy for an all-ports endpoint with %s: %+v", name, np.Spec)
			}
		})
	}
}

// Rule 1 and rule 3 at the synthesis entry points: an endpoint that names ports and all ports, or
// all ports over UDP, is dropped and emits nothing.
func TestEndpointIngress_AllPortsInvalidCombinationsEmitNothing(t *testing.T) {
	withPorts := allPortsEndpoint()
	withPorts.Ports = []intstr.IntOrString{intstr.FromInt32(8080)}
	udp := allPortsEndpoint()
	udp.Protocol = corev1.ProtocolUDP
	for name, ep := range map[string]netpol.Endpoint{"all ports with ports": withPorts, "all ports over UDP": udp} {
		t.Run(name, func(t *testing.T) {
			srcs := []netpol.TrafficSource{src("web", "gokure.dev/component", "web")}
			if groups := groupIngressPeers([]netpol.IngressPeer{{Endpoint: ep, Sources: srcs}}); len(groups) != 0 {
				t.Errorf("groupIngressPeers kept it: %+v", groups)
			}
			cfg := &componentEndpointIngressPolicyConfig{ComponentName: "shop", Endpoint: ep, Rules: []endpointIngressRule{{Sources: srcs}}}
			if np := endpointPolicyOrNil(t, cfg); np != nil {
				t.Errorf("Generate emitted a policy: %+v", np.Spec)
			}
		})
	}
}

// Rule 6: a ported and an all-ports endpoint on one selector are two groups, so two policies with
// distinct names; the all-ports group keeps its form.
func TestEndpointIngress_PortedAndAllPortsOnOneSelectorAreTwoPolicies(t *testing.T) {
	ported := allPortsEndpoint()
	ported.AllPorts = false
	ported.Ports = []intstr.IntOrString{intstr.FromInt32(8080)}
	if endpointKey(ported) == endpointKey(allPortsEndpoint()) {
		t.Fatalf("endpointKey does not tell the two forms apart: %q", endpointKey(ported))
	}
	srcs := []netpol.TrafficSource{src("web", "gokure.dev/component", "web")}
	groups := groupIngressPeers([]netpol.IngressPeer{
		{Endpoint: ported, Sources: srcs},
		{Endpoint: allPortsEndpoint(), Sources: srcs},
	})
	if len(groups) != 2 {
		t.Fatalf("expected 2 groups, got %d: %+v", len(groups), groups)
	}
	all := 0
	for _, g := range groups {
		if g.Endpoint.AllPorts {
			all++
			if len(g.Endpoint.Ports) != 0 {
				t.Errorf("all-ports group carries ports %v", g.Endpoint.Ports)
			}
		}
	}
	if all != 1 {
		t.Errorf("expected exactly one all-ports group, got %d", all)
	}

	cluster, componentMap, _ := egressFixture("shop", "default")
	synthesizeEndpointIngressNetworkPolicies(cluster, componentMap, map[string][]netpol.IngressPeer{"shop": {
		{Endpoint: ported, Sources: srcs},
		{Endpoint: allPortsEndpoint(), Sources: srcs},
	}})
	var names []string
	sawAll := false
	for _, app := range cluster.Node.Bundle.Applications {
		if !strings.HasPrefix(app.Name, "shop-allow-endpoint-ingress") {
			continue
		}
		names = append(names, app.Name)
		objs, err := app.Config.Generate(app)
		if err != nil || len(objs) != 1 {
			t.Fatalf("Generate %q: %d objects, %v", app.Name, len(objs), err)
		}
		np := (*objs[0]).(*networkingv1.NetworkPolicy)
		if np.Name != app.Name {
			t.Errorf("resource name %q != layout name %q", np.Name, app.Name)
		}
		if p := np.Spec.Ingress[0].Ports[0]; p.Port == nil {
			sawAll = true
			assertAllTCPPorts(t, np.Name, np.Spec.Ingress[0].Ports)
		}
	}
	if len(names) != 2 || names[0] == names[1] {
		t.Errorf("policy names = %v, want two distinct names", names)
	}
	if !sawAll {
		t.Errorf("no all-ports policy among %v", names)
	}
}

// --- Egress: boundary, normalisation and emission ---

func TestSynthesizeEgress_AllPortsPeerKeptAndEmitted(t *testing.T) {
	cluster, componentMap, _ := egressFixture("web", "default")
	peers := map[string][]netpol.EgressPeer{"web": {allPortsPeer()}}
	if err := synthesizeEgressNetworkPolicies(cluster, componentMap, peers, selectorScope{}); err != nil {
		t.Fatalf("synthesizeEgressNetworkPolicies: %v", err)
	}
	var cfg *componentEgressPolicyConfig
	for _, app := range cluster.Node.Bundle.Applications {
		if c, ok := app.Config.(*componentEgressPolicyConfig); ok {
			cfg = c
		}
	}
	if cfg == nil {
		t.Fatalf("no egress policy synthesized; apps: %v", egressAppNames(cluster))
	}
	np := egressPolicyFromGenerate(t, cfg)
	if len(np.Spec.Egress) != 1 || len(np.Spec.Egress[0].To) != 1 {
		t.Fatalf("egress = %+v, want one rule with one peer", np.Spec.Egress)
	}
	to := np.Spec.Egress[0].To[0]
	if to.NamespaceSelector == nil || to.NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] != "shop" {
		t.Errorf("namespaceSelector = %v, want shop", to.NamespaceSelector)
	}
	if to.PodSelector == nil || to.PodSelector.MatchLabels["gokure.dev/component"] != "shop" || len(to.PodSelector.MatchLabels) != 1 {
		t.Errorf("podSelector = %v, want gokure.dev/component=shop", to.PodSelector)
	}
	assertAllTCPPorts(t, "egress rule", np.Spec.Egress[0].Ports)
}

// Rule 2 on egress, the security guard: a selector-less all-ports peer is a build error naming the
// component, never a skip. This fails if the boundary check stops covering the all-ports form.
// Rule 1: all ports beside ports is a build error too.
func TestSynthesizeEgress_AllPortsBoundaryErrors(t *testing.T) {
	cases := map[string]netpol.EgressPeer{}
	for name, sel := range badSelectors {
		p := allPortsPeer()
		p.PodSelector = sel
		cases["all ports, "+name] = p
	}
	withPorts := allPortsPeer()
	withPorts.Ports = []intstr.IntOrString{intstr.FromInt32(8080)}
	cases["all ports with ports"] = withPorts
	for name, peer := range cases {
		t.Run(name, func(t *testing.T) {
			cluster, componentMap, _ := egressFixture("web", "default")
			err := synthesizeEgressNetworkPolicies(cluster, componentMap, map[string][]netpol.EgressPeer{"web": {peer}}, selectorScope{})
			if err == nil || !strings.Contains(err.Error(), `component "web"`) {
				t.Errorf("err = %v, want a build error naming component \"web\"", err)
			}
			if n := len(cluster.Node.Bundle.Applications); n != 1 {
				t.Errorf("expected no synthesis on error, got %d apps", n)
			}
		})
	}
}

// Rule 4, the other guard: a peer with no ports and no all ports is still dropped, so an empty
// list never becomes an all-ports allow. This fails if the skip is turned into an all-ports emit.
func TestSynthesizeEgress_EmptyPortsStillSkipped(t *testing.T) {
	cluster, componentMap, _ := egressFixture("web", "default")
	skipped := allPortsPeer()
	skipped.AllPorts = false
	if err := synthesizeEgressNetworkPolicies(cluster, componentMap, map[string][]netpol.EgressPeer{"web": {skipped}}, selectorScope{}); err != nil {
		t.Fatalf("synthesizeEgressNetworkPolicies: %v", err)
	}
	if n := len(cluster.Node.Bundle.Applications); n != 1 {
		t.Errorf("expected the portless peer to be skipped, got %d apps (%v)", n, egressAppNames(cluster))
	}
	if peers := buildEgressPeers([]netpol.EgressPeer{skipped}); len(peers) != 0 {
		t.Errorf("buildEgressPeers kept a portless peer: %+v", peers)
	}
}

// Rule 6 on egress: both forms on one selector are two peers, and dedup and sort are stable
// whatever the input order.
func TestBuildEgressPeers_AllPortsMixedDedupAndOrder(t *testing.T) {
	ported := allPortsPeer()
	ported.AllPorts = false
	ported.Ports = []intstr.IntOrString{intstr.FromInt32(8080)}
	if egressPeerKey(ported) == egressPeerKey(allPortsPeer()) {
		t.Fatalf("egressPeerKey does not tell the two forms apart: %q", egressPeerKey(ported))
	}
	a := buildEgressPeers([]netpol.EgressPeer{allPortsPeer(), ported, allPortsPeer()})
	b := buildEgressPeers([]netpol.EgressPeer{ported, allPortsPeer(), ported})
	if len(a) != 2 || len(b) != 2 {
		t.Fatalf("expected 2 peers each, got %d and %d", len(a), len(b))
	}
	for i := range a {
		if egressPeerKey(a[i]) != egressPeerKey(b[i]) {
			t.Errorf("peer %d differs: %s vs %s", i, egressPeerKey(a[i]), egressPeerKey(b[i]))
		}
	}
	all := 0
	for _, p := range a {
		if p.AllPorts {
			all++
		}
	}
	if all != 1 {
		t.Errorf("expected exactly one all-ports peer, got %d: %+v", all, a)
	}
}

// The residual guard: a directly built config with an all-ports peer and an invalid selector, or
// with all ports beside ports, errors at Generate.
func TestComponentEgressPolicyConfig_Generate_AllPortsResidualGuard(t *testing.T) {
	cases := map[string]netpol.EgressPeer{}
	for name, sel := range badSelectors {
		p := allPortsPeer()
		p.PodSelector = sel
		cases[name] = p
	}
	withPorts := allPortsPeer()
	withPorts.Ports = []intstr.IntOrString{intstr.FromInt32(8080)}
	cases["all ports with ports"] = withPorts
	for name, peer := range cases {
		t.Run(name, func(t *testing.T) {
			cfg := &componentEgressPolicyConfig{ComponentName: "web", Peers: []netpol.EgressPeer{peer}}
			app := stack.NewApplication("web-allow-egress-traffic", "default", cfg)
			if _, err := cfg.Generate(app); err == nil {
				t.Error("expected Generate to refuse, got nil")
			}
		})
	}
}

// The residual guard reads the peers as given, before dedup: an invalid peer that shares a valid
// peer's dedup key is refused whatever the order. The key holds neither ports beside AllPorts nor
// matchExpressions, so without that both cases below passed in one order and failed in the other.
func TestComponentEgressPolicyConfig_Generate_RefusesInvalidPeerBesideItsValidTwin(t *testing.T) {
	bothForms := allPortsPeer()
	bothForms.Ports = []intstr.IntOrString{intstr.FromInt32(8080)}
	ported := allPortsPeer()
	ported.AllPorts = false
	ported.Ports = []intstr.IntOrString{intstr.FromInt32(8080)}
	withExpression := ported
	withExpression.PodSelector = &metav1.LabelSelector{
		MatchLabels:      ported.PodSelector.MatchLabels,
		MatchExpressions: []metav1.LabelSelectorRequirement{{Key: "x", Operator: metav1.LabelSelectorOpExists}},
	}
	cases := map[string][2]netpol.EgressPeer{
		"all ports, then all ports with ports":   {allPortsPeer(), bothForms},
		"ported, then ported with an expression": {ported, withExpression},
	}
	for name, pair := range cases {
		for _, order := range [][]netpol.EgressPeer{{pair[0], pair[1]}, {pair[1], pair[0]}} {
			t.Run(name, func(t *testing.T) {
				cfg := &componentEgressPolicyConfig{ComponentName: "web", Peers: order}
				app := stack.NewApplication("web-allow-egress-traffic", "default", cfg)
				if _, err := cfg.Generate(app); err == nil {
					t.Errorf("expected Generate to refuse %+v, got nil", order)
				}
			})
		}
	}
}

// --- Rule 7, lead ruling R2: a provider never returns the all-ports form ---

func TestComponentEndpoints_RefusesAllPortsFromAProvider(t *testing.T) {
	tr := NewTransformer(nil, nil)
	tr.RegisterComponent("db", &stubEndpointHandler{typeName: "db", eps: []netpol.Endpoint{validEndpoint(), allPortsEndpoint()}})
	_, err := tr.ComponentEndpoints(&Component{Name: "x", Type: "db"})
	if err == nil || !strings.Contains(err.Error(), `component "x" endpoint[1]`) || !strings.Contains(err.Error(), "AllPorts") {
		t.Errorf("err = %v, want a refusal of endpoint[1] naming AllPorts", err)
	}
}
