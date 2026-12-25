package kurel

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/kure/pkg/stack"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
	"github.com/go-kure/launcher/pkg/oam/builtin/traits"
	"github.com/go-kure/launcher/pkg/oam/model"
)

// These tests pin the <component>-allow-metrics policy of a scraped component
// whose pods a NetworkPolicy of the build selects (go-kure/launcher#2077).

func metricsSource() *oam.ClusterMetrics {
	return &oam.ClusterMetrics{TrafficFrom: []oam.ClusterTrafficSource{{
		Namespace:   "monitoring",
		PodSelector: &oam.ClusterPodSelector{MatchLabels: map[string]string{"app.kubernetes.io/name": "vmagent"}},
	}}}
}

func withMetrics(ctx *oam.TransformContext) { ctx.Metrics = metricsSource() }

func plainWithMetrics(ctx *oam.TransformContext) { withMetrics(ctx); ctx.PackageBuild = false }

const monitored = "        - type: monitoring\n"

func monitoredPort(port string) string {
	return "        - type: monitoring\n          properties: {port: " + port + "}\n"
}

func componentWith(name, typ, props, traits string) string {
	out := "    - name: " + name + "\n      type: " + typ + "\n      properties: " + props + "\n"
	if traits != "" {
		out += "      traits:\n" + traits
	}
	return out
}

const webProps = `{image: "registry.example.test/web:1", port: 8080}`

const ingressTrait = `        - type: networkpolicy
          properties: {ingress: [{from: [{podSelector: {matchLabels: {role: admin}}}]}]}
`

// policiesOf returns the NetworkPolicies of apps in their order.
func policiesOf(apps []oam.GeneratedApplication) []*networkingv1.NetworkPolicy {
	var out []*networkingv1.NetworkPolicy
	for _, app := range apps {
		for _, object := range app.Objects {
			if policy, ok := (*object).(*networkingv1.NetworkPolicy); ok {
				out = append(out, policy)
			}
		}
	}
	return out
}

func policyNamed(apps []oam.GeneratedApplication, name string) *networkingv1.NetworkPolicy {
	for _, policy := range policiesOf(apps) {
		if policy.Name == name {
			return policy
		}
	}
	return nil
}

// wantMetricsSpec is the whole spec of an allowance for pods with selector.
func wantMetricsSpec(selector metav1.LabelSelector, ports ...intstr.IntOrString) networkingv1.NetworkPolicySpec {
	tcp := corev1.ProtocolTCP
	rule := networkingv1.NetworkPolicyIngressRule{From: []networkingv1.NetworkPolicyPeer{{
		NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": "monitoring"}},
		PodSelector:       &metav1.LabelSelector{MatchLabels: map[string]string{"app.kubernetes.io/name": "vmagent"}},
	}}}
	for _, p := range ports {
		port := p
		rule.Ports = append(rule.Ports, networkingv1.NetworkPolicyPort{Protocol: &tcp, Port: &port})
	}
	return networkingv1.NetworkPolicySpec{
		PodSelector: selector,
		PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress},
		Ingress:     []networkingv1.NetworkPolicyIngressRule{rule},
	}
}

func componentSelector(component string) metav1.LabelSelector {
	return metav1.LabelSelector{MatchLabels: map[string]string{
		kurelDomain + "/application": "shop",
		kurelDomain + "/component":   component,
	}}
}

func requireMetricsPolicy(t *testing.T, built netpolBuild, component string, selector metav1.LabelSelector, ports ...intstr.IntOrString) {
	t.Helper()
	name := component + "-allow-metrics"
	policy := policyNamed(built.apps, name)
	if policy == nil {
		t.Fatalf("no %s among %v; omitted %+v", name, policyNames(built.apps), built.result.OmittedNetworkPolicies)
	}
	if want := wantMetricsSpec(selector, ports...); !reflect.DeepEqual(policy.Spec, want) {
		t.Errorf("%s spec = %+v, want %+v", name, policy.Spec, want)
	}
	if len(built.result.OmittedNetworkPolicies) != 0 {
		t.Errorf("omitted = %+v, want none", built.result.OmittedNetworkPolicies)
	}
}

func requireNoMetricsPolicy(t *testing.T, built netpolBuild) {
	t.Helper()
	for _, name := range policyNames(built.apps) {
		if strings.HasSuffix(name, "-allow-metrics") {
			t.Errorf("%s was written", name)
		}
	}
}

// metricsOmissions are the omissions of allowances, sorted by name.
func metricsOmissions(result *oam.PolicyResult) []oam.OmittedNetworkPolicy {
	return slices.DeleteFunc(sortedOmissions(result), func(o oam.OmittedNetworkPolicy) bool {
		return !strings.HasSuffix(o.Name, "-allow-metrics")
	})
}

func requireCannotTell(t *testing.T, built netpolBuild, component, policy string) {
	t.Helper()
	requireNoMetricsPolicy(t, built)
	got := metricsOmissions(built.result)
	if len(got) != 1 || got[0].Name != component+"-allow-metrics" || got[0].Component != component ||
		!strings.Contains(got[0].Reason, "cannot tell") || !strings.Contains(got[0].Reason, policy) {
		t.Errorf("omitted = %+v, want one line for %s naming %q", got, component, policy)
	}
}

func requireSilent(t *testing.T, built netpolBuild) {
	t.Helper()
	requireNoMetricsPolicy(t, built)
	if got := metricsOmissions(built.result); len(got) != 0 {
		t.Errorf("omitted = %+v, want no line about an allowance", got)
	}
}

func buildComponents(t *testing.T, edit func(*oam.TransformContext), components ...string) netpolBuild {
	t.Helper()
	return buildNetpol(t, NewBuiltinTransformer(), packageApp("  components:\n"+strings.Join(components, "")), "none", edit, netpolClasses)
}

func TestMetricsAllowance_RoutedComponent(t *testing.T) {
	built := buildNetpol(t, NewBuiltinTransformer(), routedApp(monitored), "none", withMetrics, netpolEntry, netpolClasses)
	routed := policyNamed(built.apps, "web-allow-ingress-traffic")
	if routed == nil {
		t.Fatalf("no web-allow-ingress-traffic among %v", policyNames(built.apps))
	}
	requireMetricsPolicy(t, built, "web", routed.Spec.PodSelector, intstr.FromInt32(8080))
	var order []string
	for _, policy := range policiesOf(built.apps) {
		if strings.HasPrefix(policy.Name, "web-") {
			order = append(order, policy.Name)
		}
	}
	if want := []string{"web-allow-ingress-traffic", "web-allow-metrics"}; !slices.Equal(order, want) {
		t.Errorf("policies of web in order = %v, want %v", order, want)
	}
}

func TestMetricsAllowance_AuthoredIngressTrait(t *testing.T) {
	for port, want := range map[string]intstr.IntOrString{"9090": intstr.FromInt32(9090), "metrics": intstr.FromString("metrics")} {
		t.Run(port, func(t *testing.T) {
			built := buildComponents(t, withMetrics,
				componentWith("jobs", "worker", `{image: "registry.example.test/jobs:1"}`, monitoredPort(port)+ingressTrait))
			// A scrape of pods selects the part's, so the allowance does too.
			pods := componentSelector("jobs")
			pods.MatchLabels[kurelDomain+"/part"] = "jobs"
			requireMetricsPolicy(t, built, "jobs", pods, want)
		})
	}
}

func TestMetricsAllowance_NothingIsolates(t *testing.T) {
	for name, traits := range map[string]string{
		"no policy": monitored,
		"egress only": monitored + `        - type: networkpolicy
          properties: {egress: [{}]}
`,
	} {
		t.Run(name, func(t *testing.T) {
			requireSilent(t, buildComponents(t, withMetrics, componentWith("web", "webservice", webProps, traits)))
		})
	}
}

func TestMetricsAllowance_NoSource(t *testing.T) {
	doc := packageApp("  components:\n" + componentWith("web", "webservice", webProps, monitored+ingressTrait))

	t.Run("package build", func(t *testing.T) {
		_, err := packageBuildIn(t, "shop", NewBuiltinTransformer(), doc, packageProfile(t, netpolClasses), nil)
		requireRefused(t, err, "component web carries monitoring", "has no metrics.trafficFrom")
	})
	t.Run("outside a package build", func(t *testing.T) {
		requireSilent(t, buildNetpol(t, NewBuiltinTransformer(), doc, "none",
			func(ctx *oam.TransformContext) { ctx.PackageBuild = false }, netpolClasses))
	})
	t.Run("unenforced", func(t *testing.T) {
		built := buildNetpol(t, NewBuiltinTransformer(), routedApp(monitored), "none", nil, netpolNone, netpolClasses)
		requireSilent(t, built)
	})
}

func TestMetricsAllowance_Unenforced(t *testing.T) {
	built := buildNetpol(t, NewBuiltinTransformer(), routedApp(monitored), "none", withMetrics, netpolNone, netpolClasses)
	requireNoMetricsPolicy(t, built)
	want := []oam.OmittedNetworkPolicy{{Name: "web-allow-metrics", Component: "web", Reason: netpolOmission}}
	if got := metricsOmissions(built.result); !slices.Equal(got, want) {
		t.Errorf("omitted = %+v, want %+v", got, want)
	}
}

func TestMetricsAllowance_PolicyKind(t *testing.T) {
	web := componentWith("web", "webservice", webProps, monitored)
	guard := func(spec string) string { return componentWith("guard", "networkpolicy", spec, "") }
	t.Run("every pod", func(t *testing.T) {
		built := buildComponents(t, withMetrics, web, guard("{podSelector: {}}"))
		requireMetricsPolicy(t, built, "web", componentSelector("web"), intstr.FromInt32(8080))
	})
	t.Run("by the application label alone", func(t *testing.T) {
		built := buildComponents(t, withMetrics, web,
			guard("{podSelector: {matchLabels: {"+kurelDomain+"/application: shop}}}"))
		requireMetricsPolicy(t, built, "web", componentSelector("web"), intstr.FromInt32(8080))
	})
	t.Run("another component", func(t *testing.T) {
		requireSilent(t, buildComponents(t, withMetrics, web,
			guard("{podSelector: {matchLabels: {"+kurelDomain+"/component: other}}}")))
	})
	t.Run("a label launcher does not know", func(t *testing.T) {
		built := buildComponents(t, withMetrics, web, guard("{podSelector: {matchLabels: {tier: backend}}}"))
		requireCannotTell(t, built, "web", "guard")
	})
	t.Run("one policy that surely selects settles it", func(t *testing.T) {
		built := buildComponents(t, withMetrics, web, guard("{podSelector: {matchLabels: {tier: backend}}}"),
			componentWith("all", "networkpolicy", "{podSelector: {}}", ""))
		requireMetricsPolicy(t, built, "web", componentSelector("web"), intstr.FromInt32(8080))
	})
}

// TestMetricsAllowance_NoPodsBehindTheService: a Service that selects no pods
// has nothing to let the collector into.
func TestMetricsAllowance_NoPodsBehindTheService(t *testing.T) {
	requireSilent(t, buildComponents(t, withMetrics,
		componentWith("db", "service", "{type: ExternalName, externalName: db.example.test}", monitoredPort("5432")),
		componentWith("all", "networkpolicy", "{podSelector: {}}", "")))
}

// TestMetricsAllowance_ModelComponent: the allowance is named for the component
// a model emits, like the other generated policies.
func TestMetricsAllowance_ModelComponent(t *testing.T) {
	const doc = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Model
metadata:
  name: front.example.test
  version: v1
spec:
  outputs: {}
  components:
    - id: inner
      type: webservice@v1
      properties: {image: "registry.example.test/web:1", port: 8080}
      traits:
        - type: monitoring@v1
        - type: networkpolicy@v1
          properties: {ingress: [{from: [{podSelector: {matchLabels: {role: admin}}}]}]}
`
	tr := NewBuiltinTransformer()
	registry := model.NewRegistry(tr)
	m, err := model.Load([]byte(doc))
	if err != nil {
		t.Fatalf("model.Load: %v", err)
	}
	if err := registry.Register(m); err != nil {
		t.Fatalf("Register: %v", err)
	}
	built := buildNetpol(t, tr, oneComponent("orders", "front.example.test@v1", "{}"), "orders", withMetrics, netpolClasses)
	var written []string
	for _, name := range policyNames(built.apps) {
		if strings.HasSuffix(name, "-allow-metrics") {
			written = append(written, name)
		}
	}
	if len(written) != 1 || !strings.HasPrefix(written[0], "orders") {
		t.Errorf("allowances = %v, want one named for a component of orders", written)
	}
}

func TestMetricsAllowance_ScrapeComponentBringsNone(t *testing.T) {
	built := buildComponents(t, withMetrics,
		componentWith("web", "webservice", webProps, ingressTrait),
		manifestsInline("scrape", "apiVersion: operator.victoriametrics.com/v1beta1\nkind: VMServiceScrape\nmetadata: {name: web, namespace: shop}\nspec: {selector: {}, endpoints: [{port: http}]}"))
	requireSilent(t, built)
}

// TestMetricsAllowance_NoSourceAndCannotTell: a package build without a source
// does not stay silent about a policy launcher cannot judge.
func TestMetricsAllowance_NoSourceAndCannotTell(t *testing.T) {
	built := buildComponents(t, nil, componentWith("web", "webservice", webProps, monitored),
		componentWith("guard", "networkpolicy", "{podSelector: {matchLabels: {tier: backend}}}", ""))
	requireCannotTell(t, built, "web", "guard")
	if got := metricsOmissions(built.result); len(got) == 1 && !strings.Contains(got[0].Reason, "metrics.trafficFrom") {
		t.Errorf("reason = %q, want it to say that the profile has no metrics.trafficFrom", got[0].Reason)
	}
}

// numberlessPortHandler is a caller's own "service", one of the kinds monitoring
// is admitted on: its Service port is known by name alone.
type numberlessPortHandler struct{}

func (numberlessPortHandler) CanHandle(componentType string) bool {
	return componentType == "service"
}

func (numberlessPortHandler) ToApplicationConfig(*oam.Component, string) (stack.ApplicationConfig, error) {
	return numberlessPort{}, nil
}

type numberlessPort struct{}

func (numberlessPort) Generate(*stack.Application) ([]*client.Object, error) { return nil, nil }

func (numberlessPort) ServicePortName() (string, bool) { return "http", true }

// TestMetricsAllowance_UnknownPodPort: a scrape of a port launcher has no number
// for is reported, not dropped, when a policy isolates the pods.
func TestMetricsAllowance_UnknownPodPort(t *testing.T) {
	// The built-in transformer has a "service" already, so this one is bare.
	tr := oam.NewTransformer(map[string]oam.ComponentHandler{
		"service":       numberlessPortHandler{},
		"networkpolicy": &components.NetworkPolicyHandler{},
	}, map[string]oam.TraitHandler{"monitoring": &traits.MonitoringHandler{}})
	doc := "  components:\n" + componentWith("web", "service", "{}", monitoredPort("http")) +
		componentWith("all", "networkpolicy", "{podSelector: {}}", "")
	app, err := oam.ParseWithExtraTypes([]byte(packageApp(doc)), nil, tr.LowerableTypes())
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	ctx := oam.TransformContext{Namespace: "shop", Domain: kurelDomain, Metrics: metricsSource()}
	_, result, err := tr.TransformWithPolicy(app, ctx)
	if err != nil {
		t.Fatalf("transform: %v", err)
	}
	requireCannotTell(t, netpolBuild{result: result}, "web", "pod port")
}

func TestMetricsAllowance_CiliumPolicy(t *testing.T) {
	cilium := `        - type: cilium-networkpolicy
          properties: {name: allow, endpointSelector: {}, ingress: [{fromEndpoints: [{matchLabels: {role: admin}}]}]}
`
	built := buildComponents(t, withMetrics, componentWith("web", "webservice", webProps, monitored+cilium))
	requireCannotTell(t, built, "web", "allow")
}

const rawPolicy = `
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata: {name: by-hand%s}
spec: {podSelector: {}}
`

func TestMetricsAllowance_RawPolicy(t *testing.T) {
	web := componentWith("web", "webservice", webProps, monitored)
	raw := func(metadata string) string {
		return manifestsInline("raw", strings.Replace(rawPolicy, "%s", metadata, 1))
	}
	t.Run("the same namespace", func(t *testing.T) {
		built := buildComponents(t, plainWithMetrics, web, raw(""))
		requireMetricsPolicy(t, built, "web", componentSelector("web"), intstr.FromInt32(8080))
	})
	t.Run("another namespace", func(t *testing.T) {
		requireSilent(t, buildComponents(t, plainWithMetrics, web, raw(", namespace: elsewhere")))
	})
}
