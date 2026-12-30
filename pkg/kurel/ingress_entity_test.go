package kurel

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/yaml"

	"github.com/go-kure/launcher/pkg/oam"
)

// These tests pin what a class whose trafficFrom names Cilium's `ingress` entity
// adds to a route (go-kure/launcher#2277).

const (
	entityEntry   = "apis: [networking.k8s.io/v1/NetworkPolicy, cilium.io/v2/CiliumNetworkPolicy]"
	entityClasses = "classes: [{name: plain, type: networking.k8s.io/v1/IngressClass, default: true, serves: [public, internal], trafficFrom: [{ciliumEntity: ingress}]}]"
	bothClasses   = "classes: [{name: plain, type: networking.k8s.io/v1/IngressClass, default: true, serves: [public, internal], trafficFrom: [{namespace: ingress-nginx}, {ciliumEntity: ingress}]}]"
	entityGateway = "classes: [{name: office, type: gateway.networking.k8s.io/v1/Gateway, namespace: gateway-system, tls: gateway, default: true, serves: [public], trafficFrom: [{ciliumEntity: ingress}]}]"
	splitClasses  = "classes: [{name: plain, type: networking.k8s.io/v1/IngressClass, default: true, serves: [public], trafficFrom: [{namespace: ingress-nginx}]}, " +
		"{name: cil, type: networking.k8s.io/v1/IngressClass, serves: [internal], trafficFrom: [{ciliumEntity: ingress}]}]"
)

// docsNamed returns the documents of kind in apps, by name, and their names in
// the order they are written.
func docsNamed(t *testing.T, built netpolBuild, kind string) (map[string]map[string]any, []string) {
	t.Helper()
	docs := map[string]map[string]any{}
	var names []string
	for _, doc := range generatedDocs(t, built.apps) {
		if doc["kind"] != kind {
			continue
		}
		name, _ := doc["metadata"].(map[string]any)["name"].(string)
		docs[name] = doc
		names = append(names, name)
	}
	return docs, names
}

// wantSpec holds the spec of the document name against spec, written as YAML.
func wantSpec(t *testing.T, docs map[string]map[string]any, name, spec string) {
	t.Helper()
	doc, ok := docs[name]
	if !ok {
		t.Errorf("no %s", name)
		return
	}
	var want map[string]any
	if err := yaml.Unmarshal([]byte(spec), &want); err != nil {
		t.Fatalf("yaml: %v", err)
	}
	got, err := yaml.Marshal(doc["spec"])
	if err != nil {
		t.Fatalf("yaml: %v", err)
	}
	var have map[string]any
	if err := yaml.Unmarshal(got, &have); err != nil {
		t.Fatalf("yaml: %v", err)
	}
	if !reflect.DeepEqual(have, want) {
		t.Errorf("%s spec =\n%s\nwant\n%s", name, got, spec)
	}
}

// entitySpec is the spec of an entity allowance for the pods of selector.
func entitySpec(selector, port string) string {
	return "endpointSelector: {matchLabels: " + selector + "}\n" +
		"ingress: [{fromEntities: [ingress], toPorts: [{ports: [{port: \"" + port + "\", protocol: TCP}]}]}]\n"
}

// entityPods is the selector of a component's pods, on their Kubernetes labels
// alone, as a NetworkPolicy reads them.
func entityPods(component string) string {
	return "{'k8s:" + kurelDomain + "/application': shop, 'k8s:" + kurelDomain + "/component': " + component + "}"
}

// namespacePods is the selector of the same pods in a NetworkPolicy.
func namespacePods(component string) string {
	return "{" + kurelDomain + "/application: shop, " + kurelDomain + "/component: " + component + "}"
}

// namespaceSpec is the spec of the NetworkPolicy allowance for a namespace
// source.
func namespaceSpec(selector, port string) string {
	return "podSelector: {matchLabels: " + selector + "}\npolicyTypes: [Ingress]\n" +
		"ingress: [{from: [{namespaceSelector: {matchLabels: {kubernetes.io/metadata.name: ingress-nginx}}}], ports: [{port: " + port + ", protocol: TCP}]}]\n"
}

func webWith(traits string) string {
	return packageApp("  components:\n" + componentWith("web", "webservice", webProps, traits))
}

func exposeAs(extra string) string {
	return "        - type: expose\n          properties: {" + extra + "rules: [{host: web.example.test, paths: [{path: /}]}]}\n"
}

func requireNoNetworkPolicy(t *testing.T, built netpolBuild) {
	t.Helper()
	if names := policyNames(built.apps); len(names) != 0 {
		t.Errorf("NetworkPolicies = %v, want none", names)
	}
}

func TestCiliumIngressEntity_Routes(t *testing.T) {
	for name, tc := range map[string]struct{ traits, classes string }{
		"expose": {exposeAs(""), entityClasses},
		"ingress": {`        - type: ingress
          properties: {rules: [{host: web.example.test, paths: [{path: /}]}]}
`, entityClasses},
		"httproute": {`        - type: httproute
          properties: {hostnames: [web.example.test], rules: [{}]}
`, entityGateway},
	} {
		t.Run(name, func(t *testing.T) {
			built := buildNetpol(t, NewBuiltinTransformer(), webWith(tc.traits), "none", nil, entityEntry, tc.classes)
			docs, names := docsNamed(t, built, "CiliumNetworkPolicy")
			if want := []string{"web-allow-ingress-entity"}; !slices.Equal(names, want) {
				t.Fatalf("CiliumNetworkPolicies = %v, want %v", names, want)
			}
			wantSpec(t, docs, "web-allow-ingress-entity", entitySpec(entityPods("web"), "8080"))
			requireNoNetworkPolicy(t, built)
		})
	}
}

func TestCiliumIngressEntity_ExternalBackend(t *testing.T) {
	built := buildNetpol(t, NewBuiltinTransformer(), routedApp(""), "none", nil, entityEntry, entityClasses)
	docs, names := docsNamed(t, built, "CiliumNetworkPolicy")
	if want := []string{"web-allow-ingress-entity", "legacy-svc-allow-ingress-entity"}; !slices.Equal(names, want) {
		t.Fatalf("CiliumNetworkPolicies = %v, want %v", names, want)
	}
	wantSpec(t, docs, "web-allow-ingress-entity", entitySpec(entityPods("web"), "8080"))
	wantSpec(t, docs, "legacy-svc-allow-ingress-entity", entitySpec("{'k8s:app': legacy}", "8081"))
	requireNoNetworkPolicy(t, built)
}

// A class with both forms: the NetworkPolicy never names the entity, the
// CiliumNetworkPolicy never names a namespace, and no rule is left without a peer.
func TestCiliumIngressEntity_BothForms(t *testing.T) {
	built := buildNetpol(t, NewBuiltinTransformer(), routedApp(""), "none", nil, entityEntry, bothClasses)
	cilium, _ := docsNamed(t, built, "CiliumNetworkPolicy")
	wantSpec(t, cilium, "web-allow-ingress-entity", entitySpec(entityPods("web"), "8080"))
	wantSpec(t, cilium, "legacy-svc-allow-ingress-entity", entitySpec("{'k8s:app': legacy}", "8081"))
	native, names := docsNamed(t, built, "NetworkPolicy")
	if want := []string{"web-allow-ingress-traffic", "legacy-svc-allow-ingress-traffic"}; !slices.Equal(names, want) {
		t.Fatalf("NetworkPolicies = %v, want %v", names, want)
	}
	wantSpec(t, native, "web-allow-ingress-traffic", namespaceSpec(namespacePods("web"), "8080"))
	wantSpec(t, native, "legacy-svc-allow-ingress-traffic", namespaceSpec("{app: legacy}", "8081"))
}

// Two routes to one port through classes of each form keep both allowances.
func TestCiliumIngressEntity_TwoClassesOnePort(t *testing.T) {
	traits := exposeAs("class: public, ") + exposeAs("class: internal, name: inside, ")
	built := buildNetpol(t, NewBuiltinTransformer(), webWith(traits), "none", nil, entityEntry, splitClasses)
	cilium, _ := docsNamed(t, built, "CiliumNetworkPolicy")
	wantSpec(t, cilium, "web-allow-ingress-entity", entitySpec(entityPods("web"), "8080"))
	routed := policyNamed(built.apps, "web-allow-ingress-traffic")
	if routed == nil {
		t.Fatalf("no web-allow-ingress-traffic among %v", policyNames(built.apps))
	}
	if len(routed.Spec.Ingress) != 1 || len(routed.Spec.Ingress[0].From) != 1 {
		t.Errorf("ingress = %+v, want one rule with one peer", routed.Spec.Ingress)
	}
}

// A class with today's form adds no Cilium object.
func TestCiliumIngressEntity_NamespaceFormAlone(t *testing.T) {
	built := buildNetpol(t, NewBuiltinTransformer(), routedApp(""), "none", nil, netpolEntry, netpolClasses)
	if _, names := docsNamed(t, built, "CiliumNetworkPolicy"); len(names) != 0 {
		t.Errorf("CiliumNetworkPolicies = %v, want none", names)
	}
	native, names := docsNamed(t, built, "NetworkPolicy")
	if want := []string{"web-allow-ingress-traffic", "legacy-svc-allow-ingress-traffic"}; !slices.Equal(names, want) {
		t.Fatalf("NetworkPolicies = %v, want %v", names, want)
	}
	wantSpec(t, native, "web-allow-ingress-traffic", namespaceSpec(namespacePods("web"), "8080"))
	wantSpec(t, native, "legacy-svc-allow-ingress-traffic", namespaceSpec("{app: legacy}", "8081"))
}

func TestCiliumIngressEntity_Metrics(t *testing.T) {
	doc := webWith(monitored + exposeAs(""))
	built := buildNetpol(t, NewBuiltinTransformer(), doc, "none", withMetrics, entityEntry, entityClasses)
	requireMetricsPolicy(t, built, "web", partSelector("web"), intstr.FromInt32(8080))

	_, err := packageBuildIn(t, "shop", NewBuiltinTransformer(), doc, packageProfile(t, entityEntry, entityClasses), nil)
	requireRefused(t, err, "component web carries monitoring", "has no metrics.trafficFrom")
}

// Under "unenforced" the Cilium policy is left out like the others, and no line
// says a Cilium policy may still block the scrape: the only one was launcher's.
func TestCiliumIngressEntity_Unenforced(t *testing.T) {
	// "unenforced" stands beside no NetworkPolicy entry.
	built := buildNetpol(t, NewBuiltinTransformer(), webWith(monitored+exposeAs("")), "none", withMetrics,
		netpolNone, "apis: [cilium.io/v2/CiliumNetworkPolicy]", entityClasses)
	if _, names := docsNamed(t, built, "CiliumNetworkPolicy"); len(names) != 0 {
		t.Errorf("CiliumNetworkPolicies = %v, want none", names)
	}
	requireNoNetworkPolicy(t, built)
	want := []oam.OmittedNetworkPolicy{
		{Name: "web-allow-ingress-entity", Component: "web", Reason: netpolOmission},
		{Name: "web-allow-metrics", Component: "web", Reason: netpolOmission},
	}
	if got := sortedOmissions(built.result); !slices.Equal(got, want) {
		t.Errorf("omitted = %+v, want %+v", got, want)
	}
	for _, warning := range built.warnings {
		if strings.Contains(warning, "Cilium policy") {
			t.Errorf("warning %q", warning)
		}
	}
}

func TestCiliumIngressEntity_ProfileRefusals(t *testing.T) {
	class := func(source string) string {
		return "classes: [{name: plain, type: networking.k8s.io/v1/IngressClass, default: true, trafficFrom: [" + source + "]}]"
	}
	for name, tc := range map[string]struct {
		spec []string
		want []string
	}{
		"api not listed": {[]string{netpolEntry, class("{ciliumEntity: ingress}")},
			[]string{"spec.classes[0].trafficFrom[0].ciliumEntity", `add "cilium.io/v2/CiliumNetworkPolicy" to spec.apis`}},
		"both forms in one entry": {[]string{entityEntry, class("{namespace: a, ciliumEntity: ingress}")},
			[]string{"spec.classes[0].trafficFrom[0].ciliumEntity", "namespace"}},
		"a pod selector beside it": {[]string{entityEntry, class("{ciliumEntity: ingress, podSelector: {matchLabels: {a: b}}}")},
			[]string{"spec.classes[0].trafficFrom[0].podSelector", "ciliumEntity"}},
		"another entity": {[]string{entityEntry, class("{ciliumEntity: world}")},
			[]string{"spec.classes[0].trafficFrom[0].ciliumEntity", `"ingress"`}},
		"neither form": {[]string{entityEntry, class("{}")},
			[]string{"spec.classes[0].trafficFrom[0].namespace", "needs a namespace or a ciliumEntity"}},
		"the metrics collector": {[]string{entityEntry, "metrics: {trafficFrom: [{ciliumEntity: ingress}]}"},
			[]string{"spec.metrics.trafficFrom[0].ciliumEntity"}},
		// A value written empty is a second form too, not a key left out.
		"an empty entity beside a namespace": {[]string{entityEntry, class(`{namespace: a, ciliumEntity: ""}`)},
			[]string{"spec.classes[0].trafficFrom[0].ciliumEntity", "empty"}},
		"an empty namespace beside the entity": {[]string{entityEntry, class(`{namespace: "", ciliumEntity: ingress}`)},
			[]string{"spec.classes[0].trafficFrom[0].namespace", "empty"}},
		"an empty entity on the metrics source": {[]string{entityEntry, `metrics: {trafficFrom: [{namespace: a, ciliumEntity: ""}]}`},
			[]string{"spec.metrics.trafficFrom[0].ciliumEntity", "empty"}},
	} {
		t.Run(name, func(t *testing.T) {
			doc := "apiVersion: launcher.gokure.dev/v1alpha1\nkind: ClusterProfile\nmetadata:\n  name: test-cluster\nspec:\n  " +
				strings.Join(tc.spec, "\n  ") + "\n"
			_, err := oam.ParseClusterProfile([]byte(doc))
			requireRefused(t, err, tc.want...)
		})
	}
}

// A Go caller's metrics source is checked where the profile's is.
func TestCiliumIngressEntity_CallerMetricsSource(t *testing.T) {
	app, err := oam.ParseWithExtraTypes([]byte(webWith(monitored+exposeAs(""))), nil, NewBuiltinTransformer().LowerableTypes())
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	_, _, err = NewBuiltinTransformer().TransformWithPolicy(app, oam.TransformContext{
		Classes: packageProfile(t, entityEntry, entityClasses).Spec.Classes,
		Domain:  kurelDomain,
		Metrics: &oam.ClusterMetrics{TrafficFrom: []oam.ClusterTrafficSource{{CiliumEntity: "ingress"}}},
	})
	requireRefused(t, err, "metrics.trafficFrom[0].ciliumEntity")
}
