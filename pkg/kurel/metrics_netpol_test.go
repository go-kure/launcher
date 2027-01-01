package kurel

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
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

// partSelector is the selector of the pods of the part a component's own name
// names, which is what the allowance of a component selects.
func partSelector(component string) metav1.LabelSelector {
	selector := componentSelector(component)
	selector.MatchLabels[kurelDomain+"/part"] = component
	return selector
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

// requireSelectsDeployment holds selector against the pod template of the
// component's Deployment.
func requireSelectsDeployment(t *testing.T, built netpolBuild, component string, selector metav1.LabelSelector) {
	t.Helper()
	for _, app := range built.apps {
		for _, object := range app.Objects {
			deployment, ok := (*object).(*appsv1.Deployment)
			if !ok || deployment.Name != component {
				continue
			}
			for key, want := range selector.MatchLabels {
				if got := deployment.Spec.Template.Labels[key]; got != want {
					t.Errorf("pods of %s carry %s = %q, the allowance wants %q", component, key, got, want)
				}
			}
			return
		}
	}
	t.Errorf("no Deployment %s", component)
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
	requireMetricsPolicy(t, built, "web", partSelector("web"), intstr.FromInt32(8080))
	requireSelectsDeployment(t, built, "web", partSelector("web"))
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

// A model's networkpolicy trait selects one part, so only that part is closed and
// gets an allowance: the other scraped part is selected by nothing
// (go-kure/launcher#2209).
func TestMetricsAllowance_ModelPart(t *testing.T) {
	part := func(id, traits string) string {
		return "    - id: " + id + "\n      type: webservice@v1\n      properties: " + webProps + "\n      traits:\n        - {type: monitoring@v1}\n" + traits
	}
	m, err := model.Load([]byte("apiVersion: launcher.gokure.dev/v1alpha1\nkind: Model\nmetadata:\n  name: site.example.test\n  version: v1\n" +
		"spec:\n  outputs: {}\n  components:\n" +
		part("web", "        - {type: networkpolicy@v1, properties: {ingress: [{from: [{podSelector: {matchLabels: {role: admin}}}]}]}}\n") +
		part("api", "")))
	if err != nil {
		t.Fatalf("model.Load: %v", err)
	}
	tr := NewBuiltinTransformer()
	if err := model.NewRegistry(tr).Register(m); err != nil {
		t.Fatalf("Register: %v", err)
	}
	built := buildNetpol(t, tr, packageApp("  components:\n"+componentWith("front", "site.example.test@v1", "{}", "")),
		"none", withMetrics, netpolClasses)
	selector := componentSelector("front")
	selector.MatchLabels[kurelDomain+"/part"] = "front-web"
	requireMetricsPolicy(t, built, "front-web", selector, intstr.FromInt32(8080))
	if policy := policyNamed(built.apps, "front-api-allow-metrics"); policy != nil {
		t.Errorf("front-api-allow-metrics was written: %+v", policy.Spec)
	}
}

func TestMetricsAllowance_AuthoredIngressTrait(t *testing.T) {
	for port, want := range map[string]intstr.IntOrString{"9090": intstr.FromInt32(9090), "metrics": intstr.FromString("metrics")} {
		t.Run(port, func(t *testing.T) {
			built := buildComponents(t, withMetrics,
				componentWith("jobs", "worker", `{image: "registry.example.test/jobs:1"}`, monitoredPort(port)+ingressTrait))
			requireMetricsPolicy(t, built, "jobs", partSelector("jobs"), want)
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
	// The line is owed under "unenforced" with or without a source.
	t.Run("unenforced", func(t *testing.T) {
		built := buildNetpol(t, NewBuiltinTransformer(), routedApp(monitored), "none", nil, netpolNone, netpolClasses)
		requireNoMetricsPolicy(t, built)
		want := []oam.OmittedNetworkPolicy{{Name: "web-allow-metrics", Component: "web", Reason: netpolOmission}}
		if got := metricsOmissions(built.result); !slices.Equal(got, want) {
			t.Errorf("omitted = %+v, want %+v", got, want)
		}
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
		requireMetricsPolicy(t, built, "web", partSelector("web"), intstr.FromInt32(8080))
	})
	t.Run("by the application label alone", func(t *testing.T) {
		built := buildComponents(t, withMetrics, web,
			guard("{podSelector: {matchLabels: {"+kurelDomain+"/application: shop}}}"))
		requireMetricsPolicy(t, built, "web", partSelector("web"), intstr.FromInt32(8080))
	})
	t.Run("under a metadata trait", func(t *testing.T) {
		built := buildComponents(t, withMetrics, web, componentWith("guard", "networkpolicy", "{podSelector: {}}",
			"        - type: metadata\n          properties: {labels: {team: ops}}\n"))
		requireMetricsPolicy(t, built, "web", partSelector("web"), intstr.FromInt32(8080))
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
		requireMetricsPolicy(t, built, "web", partSelector("web"), intstr.FromInt32(8080))
	})
}

// TestMetricsAllowance_RoutedServiceSelector: a routed Service's own selector
// can reach another component's pods, so its generated policy is one launcher
// cannot judge for them.
func TestMetricsAllowance_RoutedServiceSelector(t *testing.T) {
	front := componentWith("front", "service", "{selector: {tier: backend}, ports: [{port: 80, targetPort: 8080}]}",
		"        - type: expose\n          properties: {class: public, rules: [{host: web.example.test, paths: [{path: /}]}]}\n")
	jobs := componentWith("jobs", "worker", `{image: "registry.example.test/jobs:1"}`, monitoredPort("9090"))
	built := buildNetpol(t, NewBuiltinTransformer(), packageApp("  components:\n"+front+jobs), "none", withMetrics, netpolEntry, netpolClasses)
	requireCannotTell(t, built, "jobs", "front-allow-ingress-traffic")
}

// TestMetricsAllowance_SiblingPart: the allowance of one part of a component
// does not admit the collector to another part.
func TestMetricsAllowance_SiblingPart(t *testing.T) {
	const doc = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Model
metadata:
  name: pair.example.test
  version: v1
spec:
  outputs: {}
  components:
    - id: web
      type: webservice@v1
      properties: {image: "registry.example.test/web:1", port: 8080}
      traits:
        - type: monitoring@v1
    - id: jobs
      type: worker@v1
      properties: {image: "registry.example.test/jobs:1"}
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
	app := packageApp("  components:\n" + componentWith("orders", "pair.example.test@v1", "{}", "") +
		componentWith("all", "networkpolicy", "{podSelector: {}}", ""))
	built := buildNetpol(t, tr, app, "orders", withMetrics, netpolClasses)
	var allowances []*networkingv1.NetworkPolicy
	for _, policy := range policiesOf(built.apps) {
		if strings.HasSuffix(policy.Name, "-allow-metrics") {
			allowances = append(allowances, policy)
		}
	}
	if len(allowances) != 1 || allowances[0].Spec.PodSelector.MatchLabels[kurelDomain+"/part"] == "" {
		t.Fatalf("allowances = %+v, want one that selects a part's pods", allowances)
	}
}

func TestMetricsAllowance_NamedServicePort(t *testing.T) {
	all := componentWith("all", "networkpolicy", "{podSelector: {}}", "")
	t.Run("a TCP port by name", func(t *testing.T) {
		built := buildComponents(t, withMetrics, all, componentWith("db", "service",
			"{ports: [{name: metrics, port: 80, targetPort: 9090}, {name: admin, port: 81, targetPort: 8443}]}", monitored))
		// A Service with no pods beside it has no part to name.
		requireMetricsPolicy(t, built, "db", componentSelector("db"), intstr.FromInt32(9090))
	})
	t.Run("the name is no TCP port", func(t *testing.T) {
		built := buildComponents(t, withMetrics, all, componentWith("db", "service",
			"{ports: [{name: metrics, port: 80, targetPort: 9090, protocol: UDP}, {name: admin, port: 80, targetPort: 8443}]}", monitored))
		requireCannotTell(t, built, "db", "pod port")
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
	const rule = "ingress: [{fromEndpoints: [{matchLabels: {role: admin}}]}]"
	cilium := func(selector string) string {
		return "        - type: cilium-networkpolicy\n          properties: {name: allow, endpointSelector: " + selector + ", " + rule + "}\n"
	}
	web := componentWith("web", "webservice", webProps, monitored)
	guard := func(selector string) string {
		return componentWith("guard", "webservice", webProps, cilium(selector))
	}
	component := func(prefix, value string) string {
		return `{matchLabels: {"` + prefix + kurelDomain + `/component": ` + value + `}}`
	}

	for name, selector := range map[string]string{
		"every endpoint":         "{}",
		"its label":              component("", "web"),
		"its label from k8s":     component("k8s:", "web"),
		"a label not known":      "{matchLabels: {any:tier: backend}}",
		"another label source":   component("reserved:", "other"),
		"only a matchExpression": "{matchExpressions: [{key: tier, operator: Exists}]}",
	} {
		t.Run("may select: "+name, func(t *testing.T) {
			requireCannotTell(t, buildComponents(t, withMetrics, web, guard(selector)), "web", "allow")
		})
	}
	for name, selector := range map[string]string{
		"the guard's own":          component("", "guard"),
		"the guard's own from k8s": component("k8s:", "guard"),
		"the guard's own from any": component("any:", "guard"),
	} {
		t.Run("surely does not select: "+name, func(t *testing.T) {
			requireSilent(t, buildComponents(t, withMetrics, web, guard(selector)))
		})
	}
	t.Run("on the component itself", func(t *testing.T) {
		requireCannotTell(t, buildComponents(t, withMetrics,
			componentWith("web", "webservice", webProps, monitored+cilium("{}"))), "web", "allow")
	})

	other := `{endpointSelector: ` + component("", "other") + `, ` + rule + `}`
	for name, tc := range map[string]struct {
		spec string
		told bool
	}{
		"one rule of several may select": {"specs: [" + other + ", {endpointSelector: {}, " + rule + "}]", true},
		"no rule of several selects":     {"specs: [" + other + ", {endpointSelector: {}, egress: [{toEntities: [world]}]}]", false},
		"a node selector":                {"spec: {nodeSelector: {matchLabels: {role: admin}}, " + rule + "}", true},
	} {
		t.Run(name, func(t *testing.T) {
			raw := manifestsInline("raw", "apiVersion: cilium.io/v2\nkind: CiliumNetworkPolicy\nmetadata: {name: by-hand}\n"+tc.spec)
			built := buildComponents(t, plainWithMetrics, web, raw)
			if tc.told {
				requireCannotTell(t, built, "web", "by-hand")
				return
			}
			requireSilent(t, built)
		})
	}
}

// TestMetricsAllowance_CiliumDeny: an ingressDeny rule that may select the
// scraped pods is named beside the allowance it would override.
func TestMetricsAllowance_CiliumDeny(t *testing.T) {
	web := componentWith("web", "webservice", webProps, monitored)
	all := componentWith("all", "networkpolicy", "{podSelector: {}}", "")
	deny := func(selector string) netpolBuild {
		return buildComponents(t, plainWithMetrics, web, all, manifestsInline("raw",
			"apiVersion: cilium.io/v2\nkind: CiliumNetworkPolicy\nmetadata: {name: by-hand}\n"+
				"spec: {endpointSelector: "+selector+", ingressDeny: [{fromEntities: [cluster]}]}"))
	}
	named := func(built netpolBuild) bool {
		return slices.ContainsFunc(built.warnings, func(w string) bool {
			return strings.Contains(w, `Cilium policy "by-hand" has an ingressDeny rule`)
		})
	}
	selected := deny("{}")
	if policyNamed(selected.apps, "web-allow-metrics") == nil {
		t.Errorf("no web-allow-metrics among %v", policyNames(selected.apps))
	}
	if !named(selected) {
		t.Errorf("warnings = %q, want the denying policy named", selected.warnings)
	}
	if other := deny(`{matchLabels: {"` + kurelDomain + `/component": guard}}`); named(other) {
		t.Errorf("warnings = %q, want no line about a policy of other pods", other.warnings)
	}

	cilium := func(name, rule string) string {
		return manifestsInline(name, "apiVersion: cilium.io/v2\nkind: CiliumClusterwideNetworkPolicy\nmetadata: {name: "+name+"}\nspec: {"+rule+"}")
	}
	const refusing = "endpointSelector: {}, ingressDeny: [{fromEntities: [cluster]}]"
	t.Run("the only policy is the denying one", func(t *testing.T) {
		built := buildComponents(t, plainWithMetrics, web, cilium("by-hand", refusing))
		if !slices.ContainsFunc(built.warnings, func(w string) bool { return strings.Contains(w, "has an ingressDeny rule") }) {
			t.Errorf("warnings = %q, want the deny named beside the omitted allowance", built.warnings)
		}
	})
	t.Run("each denying policy", func(t *testing.T) {
		built := buildComponents(t, plainWithMetrics, web, all, cilium("first", refusing), cilium("second", refusing))
		for _, name := range []string{`"first"`, `"second"`} {
			if !slices.ContainsFunc(built.warnings, func(w string) bool { return strings.Contains(w, name) }) {
				t.Errorf("warnings = %q, want %s named", built.warnings, name)
			}
		}
	})
	t.Run("a policy of nodes", func(t *testing.T) {
		built := buildComponents(t, plainWithMetrics, web, all,
			cilium("nodes", "nodeSelector: {}, ingressDeny: [{fromEntities: [world]}]"))
		if slices.ContainsFunc(built.warnings, func(w string) bool { return strings.Contains(w, "ingressDeny") }) {
			t.Errorf("warnings = %q, want none about a policy of nodes", built.warnings)
		}
	})
}

// unreadableRender is a component whose rendered objects cannot be read.
type unreadableRender struct{}

func (unreadableRender) CanHandle(string) bool { return true }

func (u unreadableRender) ToApplicationConfig(*oam.Component, string) (stack.ApplicationConfig, error) {
	return u, nil
}

func (unreadableRender) Generate(*stack.Application) ([]*client.Object, error) { return nil, nil }

func (unreadableRender) RenderedObjects() (oam.RenderedObjects, bool, error) {
	return oam.RenderedObjects{}, false, errors.New("cannot be read")
}

// unreadableRule lowers an "odd" component into one whose objects cannot be read.
type unreadableRule struct{}

func (unreadableRule) ComponentType() string { return "odd" }

func (unreadableRule) LowerComponent(comp *oam.Component, _ oam.LoweringContext) (oam.LoweringResult, error) {
	return oam.LoweringResult{Components: []oam.Component{{Name: comp.Name, Type: "unread"}}}, nil
}

// TestMetricsAllowance_UnreadObjects: objects that cannot be read refuse no
// build whose written policy already says the pods are isolated.
func TestMetricsAllowance_UnreadObjects(t *testing.T) {
	tr := NewBuiltinTransformer()
	tr.RegisterComponentLowering(unreadableRule{})
	tr.RegisterComponent("unread", unreadableRender{})
	doc := packageApp("  components:\n" + componentWith("web", "webservice", webProps, monitored) +
		componentWith("all", "networkpolicy", "{podSelector: {}}", "") + componentWith("extra", "odd", "{}", ""))
	built := buildNetpol(t, tr, doc, "none", plainWithMetrics, netpolClasses)
	if policyNamed(built.apps, "web-allow-metrics") == nil {
		t.Errorf("no web-allow-metrics among %v", policyNames(built.apps))
	}
}

// splitRule is a caller's own lowering rule: the pods and their Service are
// separate members, and `monitoring` sits on the pods' member.
type splitRule struct{}

func (splitRule) ComponentType() string { return "split" }

func (splitRule) LowerComponent(comp *oam.Component, _ oam.LoweringContext) (oam.LoweringResult, error) {
	return oam.LoweringResult{Components: []oam.Component{
		{
			Name: comp.Name, Type: "role-deployment",
			Properties: map[string]any{"image": "registry.example.test/web:1"},
			Traits:     []oam.Trait{{Type: "monitoring", Properties: map[string]any{"port": 9090}}},
		},
		{Name: comp.Name, Type: "service", Properties: map[string]any{
			"selector": map[string]any{"tier": "database"},
			"ports":    []any{map[string]any{"port": 80, "targetPort": 8080}},
		}},
	}}, nil
}

// TestMetricsAllowance_PodScrapeBesideAService: a scrape of the pods is not
// moved to the pods of a Service that another member brings.
func TestMetricsAllowance_PodScrapeBesideAService(t *testing.T) {
	tr := NewBuiltinTransformer()
	tr.RegisterComponentLowering(splitRule{})
	doc := packageApp("  components:\n" + componentWith("web", "split", "{}", "") +
		componentWith("all", "networkpolicy", "{podSelector: {}}", ""))
	built := buildNetpol(t, tr, doc, "none", withMetrics, netpolClasses)
	requireMetricsPolicy(t, built, "web", partSelector("web"), intstr.FromInt32(9090))
}

// TestMetricsAllowance_GeneratedPolicyMaySelect: a generated policy of another
// component or of an external backend is judged like an authored one.
func TestMetricsAllowance_GeneratedPolicyMaySelect(t *testing.T) {
	const exposed = "        - type: expose\n          properties: {class: public, rules: [{host: web.example.test, paths: [{path: /}]}]}\n"
	jobs := componentWith("jobs", "worker", `{image: "registry.example.test/jobs:1"}`, monitoredPort("9090"))
	routed := func(t *testing.T, doc string) netpolBuild {
		t.Helper()
		return buildNetpol(t, NewBuiltinTransformer(), doc, "none", withMetrics, netpolEntry, netpolClasses)
	}
	t.Run("a Service selecting the component and a label more", func(t *testing.T) {
		front := componentWith("front", "service",
			"{selector: {"+kurelDomain+"/component: jobs, tier: backend}, ports: [{port: 80, targetPort: 8080}]}", exposed)
		requireCannotTell(t, routed(t, packageApp("  components:\n"+front+jobs)), "jobs", "front-allow-ingress-traffic")
	})
	t.Run("a scrape through a Service selecting by another label", func(t *testing.T) {
		web := componentWith("web", "webservice", webProps, exposed)
		scraped := componentWith("metrics", "service", "{selector: {tier: backend}, ports: [{port: 9090}]}", monitored)
		requireCannotTell(t, routed(t, packageApp("  components:\n"+web+scraped)), "metrics", "web-allow-ingress-traffic")
	})
	t.Run("an external backend", func(t *testing.T) {
		requireCannotTell(t, routed(t, routedApp(jobs)), "jobs", "legacy-svc-allow-ingress-traffic")
	})
}

// TestMetricsAllowance_CiliumUnenforced: "unenforced" speaks of NetworkPolicy,
// so a Cilium policy that may block the scrape is still named.
func TestMetricsAllowance_CiliumUnenforced(t *testing.T) {
	const cilium = "        - type: cilium-networkpolicy\n          properties: {name: allow, endpointSelector: {}, ingress: [{fromEndpoints: [{matchLabels: {role: admin}}]}]}\n"
	doc := packageApp("  components:\n" +
		componentWith("guard", "networkpolicy", "{podSelector: {matchLabels: {tier: backend}}}", "") +
		componentWith("web", "webservice", webProps, monitored+cilium))
	requireCannotTell(t, buildNetpol(t, NewBuiltinTransformer(), doc, "none", withMetrics, netpolNone, netpolClasses), "web", `Cilium policy "web-allow"`)
	// A generated NetworkPolicy that surely selects the pods does not stand in
	// for the line that names the Cilium one.
	requireCannotTell(t, buildNetpol(t, NewBuiltinTransformer(), routedApp(monitored+cilium), "none", withMetrics, netpolNone, netpolClasses),
		"web", `Cilium policy "web-allow"`)
}

// TestMetricsAllowance_RenamedPolicy: the line quotes a generated policy by the
// name the Naming hook gave it.
func TestMetricsAllowance_RenamedPolicy(t *testing.T) {
	rename := func(ctx *oam.TransformContext) {
		withMetrics(ctx)
		ctx.Naming = func(r oam.NameRequest) (string, bool) {
			return "legacy-access", r.Role == oam.NameRoleNetpolSynth && r.Default == "legacy-svc-allow-ingress-traffic"
		}
	}
	jobs := componentWith("jobs", "worker", `{image: "registry.example.test/jobs:1"}`, monitoredPort("9090"))
	built := buildNetpol(t, NewBuiltinTransformer(), routedApp(jobs), "none", rename, netpolEntry, netpolClasses)
	requireCannotTell(t, built, "jobs", `NetworkPolicy "legacy-access"`)
}

// TestMetricsAllowance_CiliumLabelTwice: one key asked for under two sources with
// two values is a selector launcher does not read.
func TestMetricsAllowance_CiliumLabelTwice(t *testing.T) {
	key := kurelDomain + "/component"
	raw := manifestsInline("raw", "apiVersion: cilium.io/v2\nkind: CiliumNetworkPolicy\nmetadata: {name: by-hand}\n"+
		"spec: {endpointSelector: {matchLabels: {\"any:"+key+"\": web, \"k8s:"+key+"\": other}}, ingress: [{}]}")
	requireCannotTell(t, buildComponents(t, plainWithMetrics, componentWith("web", "webservice", webProps, monitored), raw), "web", "by-hand")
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
		requireMetricsPolicy(t, built, "web", partSelector("web"), intstr.FromInt32(8080))
	})
	t.Run("another namespace", func(t *testing.T) {
		requireSilent(t, buildComponents(t, plainWithMetrics, web, raw(", namespace: elsewhere")))
	})
}
