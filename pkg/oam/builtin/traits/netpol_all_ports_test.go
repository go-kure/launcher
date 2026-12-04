package traits_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
	"github.com/go-kure/launcher/pkg/oam/netpol"
)

// generatedByApp generates every application of the cluster and returns each one's objects as
// JSON, keyed by the application's name.
func generatedByApp(t *testing.T, c *stack.Cluster) map[string]string {
	t.Helper()
	out := map[string]string{}
	var visitBundle func(b *stack.Bundle)
	visitBundle = func(b *stack.Bundle) {
		if b == nil {
			return
		}
		for _, a := range b.Applications {
			objs, err := a.Config.Generate(a)
			if err != nil {
				t.Fatalf("Generate %q: %v", a.Name, err)
			}
			raw, err := json.Marshal(objs)
			if err != nil {
				t.Fatalf("marshal %q: %v", a.Name, err)
			}
			out[a.Name] = string(raw)
		}
		for _, ch := range b.Children {
			visitBundle(ch)
		}
	}
	var visitNode func(n *stack.Node)
	visitNode = func(n *stack.Node) {
		if n == nil {
			return
		}
		visitBundle(n.Bundle)
		for _, ch := range n.Children {
			visitNode(ch)
		}
	}
	visitNode(c.Node)
	return out
}

// End-to-end (go-kure/launcher#1851): a chart component that declares no endpoints is opened on
// every TCP port of its labelled pods through the all-ports form, as a consumer that knows only
// the component label would supply it. The endpoint-ingress policy of the chart and the egress
// policy of its client select the chart's component-label value with ports [{protocol: TCP}], and
// every other generated object is the same as without the peers.
func TestTransform_AllPortsPeersOnAChartComponent(t *testing.T) {
	newTransformer := func() *oam.Transformer {
		tr := oam.NewTransformer(nil, nil)
		registerWebservice(tr)
		tr.RegisterComponent("helmrelease", &components.HelmReleaseHandler{})
		return tr
	}
	app := &oam.Application{
		APIVersion: oam.SupportedAPIVersion,
		Kind:       "Application",
		Metadata:   oam.Metadata{Name: "myapp", Namespace: "default"},
		Spec: oam.ApplicationSpec{
			Components: []oam.Component{
				{Name: "shop", Type: "helmrelease", Properties: map[string]any{"chart": map[string]any{"spec": map[string]any{
					"chart":     "podinfo",
					"sourceRef": map[string]any{"kind": "HelmRepository", "name": "podinfo"},
				}}}},
				{Name: "web", Type: "webservice", Properties: map[string]any{"image": "nginx:1.25", "port": 8080}},
			},
		},
	}
	labelKey := oam.ComponentLabelKeyForDomain(oam.DefaultDomain)
	shopPods := &metav1.LabelSelector{MatchLabels: map[string]string{labelKey: oam.ComponentLabelValue("shop")}}
	webPods := &metav1.LabelSelector{MatchLabels: map[string]string{labelKey: oam.ComponentLabelValue("web")}}

	base, _, err := newTransformer().TransformWithPolicy(app, oam.TransformContext{Namespace: "default"})
	if err != nil {
		t.Fatalf("TransformWithPolicy without peers: %v", err)
	}
	withPeers, _, err := newTransformer().TransformWithPolicy(app, oam.TransformContext{
		Namespace: "default",
		IngressPeers: map[string][]netpol.IngressPeer{"shop": {{
			Endpoint: netpol.Endpoint{PodSelector: shopPods, AllPorts: true},
			Sources:  []netpol.TrafficSource{{Namespace: "default", PodSelector: webPods}},
		}}},
		EgressPeers: map[string][]netpol.EgressPeer{"web": {{Namespace: "default", PodSelector: shopPods, AllPorts: true}}},
	})
	if err != nil {
		t.Fatalf("TransformWithPolicy with all-ports peers: %v", err)
	}

	before, after := generatedByApp(t, base), generatedByApp(t, withPeers)
	added := map[string]bool{"shop-allow-endpoint-ingress": true, "web-allow-egress-traffic": true}
	for name := range added {
		if _, ok := after[name]; !ok {
			t.Fatalf("expected %q; apps: %v", name, clusterAppNames(withPeers))
		}
	}
	for name, objs := range after {
		if added[name] {
			continue
		}
		if before[name] != objs {
			t.Errorf("application %q changed with the peers:\nbefore %s\nafter  %s", name, before[name], objs)
		}
	}
	for name := range before {
		if _, ok := after[name]; !ok {
			t.Errorf("application %q disappeared with the peers", name)
		}
	}

	var ingress, egress []*networkingv1.NetworkPolicy
	for _, objs := range []struct {
		name string
		into *[]*networkingv1.NetworkPolicy
	}{{"shop-allow-endpoint-ingress", &ingress}, {"web-allow-egress-traffic", &egress}} {
		var list []map[string]any
		if err := json.Unmarshal([]byte(after[objs.name]), &list); err != nil || len(list) != 1 {
			t.Fatalf("%s: %d objects, %v", objs.name, len(list), err)
		}
		raw, _ := json.Marshal(list[0])
		var np networkingv1.NetworkPolicy
		if err := json.Unmarshal(raw, &np); err != nil {
			t.Fatalf("%s: %v", objs.name, err)
		}
		*objs.into = append(*objs.into, &np)
	}
	allTCP := func(what string, ports []networkingv1.NetworkPolicyPort) {
		if len(ports) != 1 || ports[0].Protocol == nil || *ports[0].Protocol != corev1.ProtocolTCP || ports[0].Port != nil {
			t.Errorf("%s ports = %+v, want exactly [{protocol: TCP}]", what, ports)
		}
	}
	in := ingress[0]
	if in.Spec.PodSelector.MatchLabels[labelKey] != "shop" || len(in.Spec.PodSelector.MatchLabels) != 1 {
		t.Errorf("ingress podSelector = %v, want %s=shop", in.Spec.PodSelector.MatchLabels, labelKey)
	}
	if len(in.Spec.Ingress) != 1 {
		t.Fatalf("ingress rules = %+v", in.Spec.Ingress)
	}
	allTCP("ingress", in.Spec.Ingress[0].Ports)
	eg := egress[0]
	if len(eg.Spec.Egress) != 1 || len(eg.Spec.Egress[0].To) != 1 {
		t.Fatalf("egress rules = %+v", eg.Spec.Egress)
	}
	if to := eg.Spec.Egress[0].To[0].PodSelector; to == nil || to.MatchLabels[labelKey] != "shop" {
		t.Errorf("egress to.podSelector = %v, want %s=shop", to, labelKey)
	}
	allTCP("egress", eg.Spec.Egress[0].Ports)
	if !strings.Contains(before["shop"], labelKey) {
		t.Errorf("the chart's HelmRelease carries no component-label post-renderer: %s", before["shop"])
	}
}
