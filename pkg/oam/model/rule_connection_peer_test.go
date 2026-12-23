package model_test

import (
	"reflect"
	"strings"
	"testing"

	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/netpol"
)

// TestConnectionPeer_APassthroughOnlyModelGetsItsEgressPolicy: a part whose config does not
// declare that it runs pods (a passthrough workload here, as a Helm chart's) is still a part of the
// authored component, whose peers the platform supplied, so it gets the egress policy
// (go-kure/launcher#1834 review).
func TestConnectionPeer_APassthroughOnlyModelGetsItsEgressPolicy(t *testing.T) {
	tr := endpointsTransformer(t, endpointsDoc(`
    - id: raw
      type: passthrough@v1
      properties:
        object:
          apiVersion: apps/v1
          kind: Deployment
          metadata:
            name: raw
          spec:
            selector:
              matchLabels:
                app: raw
            template:
              metadata:
                labels:
                  app: raw
              spec:
                containers:
                  - name: c
                    image: nginx:1.27
`))
	app := &oam.Application{
		APIVersion: oam.SupportedAPIVersion, Kind: "Application",
		Metadata: oam.Metadata{Name: "shop", Namespace: "demo"},
		Spec:     oam.ApplicationSpec{Components: []oam.Component{{Name: "shop", Type: webappType}}},
	}
	cluster, err := tr.Transform(app, oam.TransformContext{Namespace: "demo", EgressPeers: map[string][]netpol.EgressPeer{"shop": {{
		Namespace:   "data",
		PodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "pg"}},
		Ports:       []intstr.IntOrString{intstr.FromInt32(5432)},
	}}}})
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	apps, err := oam.GenerateApplications(cluster)
	if err != nil {
		t.Fatalf("GenerateApplications: %v", err)
	}
	var found []string
	for _, a := range apps {
		if strings.HasSuffix(a.Name, "-allow-egress-traffic") {
			found = append(found, a.Name)
		}
	}
	if len(found) != 1 {
		t.Errorf("egress policies = %v, want one for the passthrough part", found)
	}
}

// TestConnectionPeer_ModelEqualsTypedComponent is go-kure/launcher#1829: an application whose
// component is a model of one webservice part, and the same application written with the typed
// webservice component, give the same endpoints, the same endpoint-ingress NetworkPolicy and the
// same egress NetworkPolicy. The platform keys the peers by the component it knows: "shop" for the
// model, and "shop-web" for the typed one (the name the model's part is given).
//
// The one difference is the component label the policies select: the pods of a component carry
// the label of the authored component, so the model's pods carry "shop" and the typed ones
// "shop-web". The test holds each policy to the label its own pods carry.
func TestConnectionPeer_ModelEqualsTypedComponent(t *testing.T) {
	tr := endpointsTransformer(t, endpointsDoc(`
    - id: web
      type: webservice@v1
      properties:`+webPartProps))

	modelComp := oam.Component{Name: "shop", Type: webappType}
	typedComp := oam.Component{Name: "shop-web", Type: "webservice@v1", Properties: map[string]any{"image": "nginx:1.27", "port": 8080}}

	modelEps := mustEndpoints(t, tr, modelComp)
	typedEps := mustEndpoints(t, tr, typedComp)
	if len(typedEps) != 1 || !reflect.DeepEqual(modelEps, underComponent(typedEps, "shop")) {
		t.Fatalf("endpoints: the model's %+v, the typed component's %+v", modelEps, typedEps)
	}

	ingressPeers := func(key string, endpoint netpol.Endpoint) map[string][]netpol.IngressPeer {
		return map[string][]netpol.IngressPeer{key: {{
			Endpoint: endpoint,
			Sources:  []netpol.TrafficSource{{Namespace: "edge", PodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "gw"}}}},
		}}}
	}
	egressPeers := func(key string) map[string][]netpol.EgressPeer {
		return map[string][]netpol.EgressPeer{key: {{
			Namespace:   "data",
			PodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "pg"}},
			Ports:       []intstr.IntOrString{intstr.FromInt32(5432)},
		}}}
	}
	policies := func(comp oam.Component, key string, endpoint netpol.Endpoint) map[string]*networkingv1.NetworkPolicy {
		t.Helper()
		app := &oam.Application{
			APIVersion: oam.SupportedAPIVersion, Kind: "Application",
			Metadata: oam.Metadata{Name: "shop", Namespace: "demo"},
			Spec:     oam.ApplicationSpec{Components: []oam.Component{comp}},
		}
		cluster, err := tr.Transform(app, oam.TransformContext{Namespace: "demo", IngressPeers: ingressPeers(key, endpoint), EgressPeers: egressPeers(key)})
		if err != nil {
			t.Fatalf("Transform %s: %v", comp.Name, err)
		}
		apps, err := oam.GenerateApplications(cluster)
		if err != nil {
			t.Fatalf("GenerateApplications %s: %v", comp.Name, err)
		}
		out := map[string]*networkingv1.NetworkPolicy{}
		for _, a := range apps {
			for _, o := range a.Objects {
				if np, ok := (*o).(*networkingv1.NetworkPolicy); ok {
					out[a.Name] = np
				}
			}
		}
		return out
	}
	onlyWithSuffix := func(all map[string]*networkingv1.NetworkPolicy, suffix string) *networkingv1.NetworkPolicy {
		t.Helper()
		var found []*networkingv1.NetworkPolicy
		var names []string
		for name, np := range all {
			names = append(names, name)
			if strings.HasSuffix(name, suffix) {
				found = append(found, np)
			}
		}
		if len(found) != 1 {
			t.Fatalf("want one policy ending %s, have %v", suffix, names)
		}
		return found[0]
	}

	fromModel := policies(modelComp, "shop", modelEps[0])
	fromTyped := policies(typedComp, "shop-web", typedEps[0])

	// The endpoint-ingress policy protects the endpoint's own pods: the same spec but for them.
	mi, ti := onlyWithSuffix(fromModel, "-allow-endpoint-ingress"), onlyWithSuffix(fromTyped, "-allow-endpoint-ingress")
	mi.Spec.PodSelector, ti.Spec.PodSelector = metav1.LabelSelector{}, metav1.LabelSelector{}
	if !reflect.DeepEqual(mi.Spec, ti.Spec) {
		t.Errorf("endpoint-ingress spec: the model's %+v, the typed component's %+v", mi.Spec, ti.Spec)
	}

	// The egress policy selects the pods of its component: the model's by the authored name.
	me, te := onlyWithSuffix(fromModel, "-allow-egress-traffic"), onlyWithSuffix(fromTyped, "-allow-egress-traffic")
	selects := func(np *networkingv1.NetworkPolicy) string {
		return np.Spec.PodSelector.MatchLabels[componentKey]
	}
	if got, want := selects(me), oam.ComponentLabelValue("shop"); got != want {
		t.Errorf("the model's egress policy selects %q, want the authored component's label %q", got, want)
	}
	if got, want := selects(te), oam.ComponentLabelValue("shop-web"); got != want {
		t.Errorf("the typed egress policy selects %q, want %q", got, want)
	}
	me.Spec.PodSelector, te.Spec.PodSelector = metav1.LabelSelector{}, metav1.LabelSelector{}
	if !reflect.DeepEqual(me.Spec, te.Spec) {
		t.Errorf("egress spec: the model's %+v, the typed component's %+v", me.Spec, te.Spec)
	}
}
