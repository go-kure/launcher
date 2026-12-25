package kurel

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/yaml"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/model"
	"github.com/go-kure/launcher/pkg/oam/netpol"
)

// These tests pin what a package build does with a NetworkPolicy on each kind of
// cluster profile (go-kure/launcher#2077).

const (
	netpolClasses  = "classes: [{name: plain, type: networking.k8s.io/v1/IngressClass, default: true, serves: [public, internal], trafficFrom: [{namespace: ingress-nginx}]}]"
	netpolEntry    = "apis: [networking.k8s.io/v1/NetworkPolicy]"
	netpolNone     = "networkPolicies: unenforced"
	netpolOmission = "the profile says networkPolicies: unenforced"
)

// routedApp is one webservice behind a route that also reaches an external
// Service, so launcher generates a policy for the component and one for that
// Service. extra is more of the component's traits.
func routedApp(extra string) string {
	return packageApp(`  components:
    - name: web
      type: webservice
      properties: {image: "registry.example.test/web:1", port: 8080}
      traits:
        - type: expose
          properties:
            class: public
            rules:
              - host: web.example.test
                paths:
                  - {path: /}
                  - {path: /legacy, backend: legacy-svc, port: 8081, backendSelector: {matchLabels: {app: legacy}}}
` + extra)
}

const authoredPolicyTrait = `        - type: networkpolicy
          properties: {ingress: [{from: [{podSelector: {matchLabels: {role: admin}}}]}]}
`

// platformPeers are the two peer inputs of a platform, keyed by component.
func platformPeers(component string) (map[string][]netpol.EgressPeer, map[string][]netpol.IngressPeer) {
	selector := func(app string) *metav1.LabelSelector {
		return &metav1.LabelSelector{MatchLabels: map[string]string{"app": app}}
	}
	ports := []intstr.IntOrString{intstr.FromInt32(5432)}
	return map[string][]netpol.EgressPeer{component: {{Namespace: "data", PodSelector: selector("db"), Ports: ports}}},
		map[string][]netpol.IngressPeer{component: {{
			Endpoint: netpol.Endpoint{PodSelector: selector("web"), Ports: ports, Protocol: corev1.ProtocolTCP},
			Sources:  []netpol.TrafficSource{{Namespace: "edge", PodSelector: selector("front")}},
		}}}
}

// omissionWarnings are the warnings about a left-out policy, sorted; a route's
// own warnings are not of this test.
func omissionWarnings(warnings []string) []string {
	var out []string
	for _, w := range warnings {
		if strings.Contains(w, netpolOmission) {
			out = append(out, w)
		}
	}
	slices.Sort(out)
	return out
}

type netpolBuild struct {
	apps     []oam.GeneratedApplication
	result   *oam.PolicyResult
	warnings []string
}

// buildNetpol transforms and generates app with the platform peers of peersOf;
// edit sets what the case is about.
func buildNetpol(t *testing.T, tr *oam.Transformer, appYAML, peersOf string, edit func(*oam.TransformContext), profile ...string) netpolBuild {
	t.Helper()
	var out netpolBuild
	tr.SetWarningHandler(func(s string) { out.warnings = append(out.warnings, s) })
	app, err := oam.ParseWithExtraTypes([]byte(appYAML), nil, tr.LowerableTypes())
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	parsed := packageProfile(t, profile...)
	egress, ingress := platformPeers(peersOf)
	ctx := oam.TransformContext{
		PackageBuild:    true,
		NetworkPolicies: parsed.Spec.NetworkPolicies,
		Classes:         parsed.Spec.Classes,
		Domain:          kurelDomain,
		EgressPeers:     egress,
		IngressPeers:    ingress,
	}
	if edit != nil {
		edit(&ctx)
	}
	cluster, result, err := tr.TransformWithPolicy(app, ctx)
	if err != nil {
		t.Fatalf("transform: %v", err)
	}
	out.result = result
	if out.apps, err = oam.GenerateApplications(cluster); err != nil {
		t.Fatalf("generate: %v", err)
	}
	return out
}

// policyNames returns the names of the NetworkPolicies among apps, sorted.
func policyNames(apps []oam.GeneratedApplication) []string {
	var names []string
	for _, app := range apps {
		for _, object := range app.Objects {
			if (*object).GetObjectKind().GroupVersionKind().Kind == "NetworkPolicy" {
				names = append(names, (*object).GetName())
			}
		}
	}
	slices.Sort(names)
	return names
}

// renderApps is every application in order, with its component and whether it is
// forced, each followed by its objects in order as YAML; the applications named
// in without are left out.
func renderApps(t *testing.T, apps []oam.GeneratedApplication, without []string) []string {
	t.Helper()
	var out []string
	for _, app := range apps {
		if slices.Contains(without, app.Name) {
			continue
		}
		out = append(out, fmt.Sprintf("application %s of component %q, forced %t", app.Name, app.Component, app.Forced))
		for _, object := range app.Objects {
			raw, err := yaml.Marshal(*object)
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, string(raw))
		}
	}
	return out
}

// requireDirections holds each generated policy to its one direction, on the
// built object: egress for the component's egress allow, ingress for the rest.
func requireDirections(t *testing.T, apps []oam.GeneratedApplication) {
	t.Helper()
	checked := 0
	for _, app := range apps {
		for _, object := range app.Objects {
			policy, ok := (*object).(*networkingv1.NetworkPolicy)
			if !ok {
				continue
			}
			checked++
			want := networkingv1.PolicyTypeIngress
			if policy.Name == "web-allow-egress-traffic" {
				want = networkingv1.PolicyTypeEgress
			}
			ingress, egress := len(policy.Spec.Ingress) > 0, len(policy.Spec.Egress) > 0
			if !slices.Equal(policy.Spec.PolicyTypes, []networkingv1.PolicyType{want}) ||
				ingress != (want == networkingv1.PolicyTypeIngress) || egress != (want == networkingv1.PolicyTypeEgress) {
				t.Errorf("%s: policyTypes %v, ingress %t, egress %t; want %s alone",
					policy.Name, policy.Spec.PolicyTypes, ingress, egress, want)
			}
		}
	}
	if checked != len(generatedPolicies) {
		t.Errorf("checked %d NetworkPolicies, want %d", checked, len(generatedPolicies))
	}
}

func sortedOmissions(result *oam.PolicyResult) []oam.OmittedNetworkPolicy {
	omitted := slices.Clone(result.OmittedNetworkPolicies)
	slices.SortFunc(omitted, func(a, b oam.OmittedNetworkPolicy) int { return strings.Compare(a.Name, b.Name) })
	return omitted
}

// generatedPolicies are the four kinds launcher generates for routedApp with
// platformPeers("web"), and the component each is for.
var generatedPolicies = []oam.OmittedNetworkPolicy{
	{Name: "legacy-svc-allow-ingress-traffic", Reason: netpolOmission},
	{Name: "web-allow-egress-traffic", Component: "web", Reason: netpolOmission},
	{Name: "web-allow-endpoint-ingress", Component: "web", Reason: netpolOmission},
	{Name: "web-allow-ingress-traffic", Component: "web", Reason: netpolOmission},
}

func generatedPolicyNames() []string {
	names := make([]string, 0, len(generatedPolicies))
	for _, p := range generatedPolicies {
		names = append(names, p.Name)
	}
	return names
}

func TestPackageBuild_GeneratedPoliciesByProfile(t *testing.T) {
	listed := buildNetpol(t, NewBuiltinTransformer(), routedApp(""), "web", nil, netpolEntry, netpolClasses)
	listedPolicies := policyNames(listed.apps)
	if want := generatedPolicyNames(); !slices.Equal(listedPolicies, want) {
		t.Fatalf("policies with the entry = %v, want %v", listedPolicies, want)
	}

	t.Run("listed", func(t *testing.T) {
		spec := packageProfile(t, netpolEntry, netpolClasses).Spec
		requireAccepted(t, NewBuiltinTransformer().CheckPackageObjects(listed.apps, "shop", spec))
		requireDirections(t, listed.apps)
		if got := omissionWarnings(listed.warnings); len(listed.result.OmittedNetworkPolicies) != 0 || len(got) != 0 {
			t.Errorf("omitted %v, warnings %v; want none", listed.result.OmittedNetworkPolicies, got)
		}
	})

	t.Run("unenforced", func(t *testing.T) {
		built := buildNetpol(t, NewBuiltinTransformer(), routedApp(""), "web", nil, netpolNone, netpolClasses)
		if policies := policyNames(built.apps); len(policies) != 0 {
			t.Errorf("policies = %v, want none", policies)
		}
		got, want := renderApps(t, built.apps, nil), renderApps(t, listed.apps, generatedPolicyNames())
		if !slices.Equal(got, want) {
			t.Errorf("more than the policy applications changed:\n%s\nwant:\n%s", strings.Join(got, "---\n"), strings.Join(want, "---\n"))
		}
		if got := sortedOmissions(built.result); !reflect.DeepEqual(got, generatedPolicies) {
			t.Errorf("omitted = %+v, want %+v", got, generatedPolicies)
		}
		wantWarnings := make([]string, 0, len(generatedPolicies))
		for _, p := range generatedPolicies {
			wantWarnings = append(wantWarnings, p.Name+" omitted: "+netpolOmission)
		}
		if got := omissionWarnings(built.warnings); !slices.Equal(got, wantWarnings) {
			t.Errorf("warnings = %q, want %q", got, wantWarnings)
		}
		spec := packageProfile(t, netpolNone, netpolClasses).Spec
		requireAccepted(t, NewBuiltinTransformer().CheckPackageObjects(built.apps, "shop", spec))
	})

	t.Run("unenforced outside a package build", func(t *testing.T) {
		built := buildNetpol(t, NewBuiltinTransformer(), routedApp(""), "web",
			func(ctx *oam.TransformContext) { ctx.PackageBuild = false }, netpolNone, netpolClasses)
		if policies := policyNames(built.apps); !slices.Equal(policies, listedPolicies) {
			t.Errorf("policies = %v, want %v", policies, listedPolicies)
		}
		if len(built.result.OmittedNetworkPolicies) != 0 {
			t.Errorf("omitted = %v, want none", built.result.OmittedNetworkPolicies)
		}
	})

	t.Run("unenforced stated to the check only", func(t *testing.T) {
		built := buildNetpol(t, NewBuiltinTransformer(), routedApp(""), "web",
			func(ctx *oam.TransformContext) { ctx.NetworkPolicies = "" }, netpolNone, netpolClasses)
		spec := packageProfile(t, netpolNone, netpolClasses).Spec
		err := NewBuiltinTransformer().CheckPackageObjects(built.apps, "shop", spec)
		requireRefused(t, err, `"web-allow-ingress-traffic"`, "networkPolicies: unenforced", "only the policies it generates", "only when the transform is told")
	})

	t.Run("neither", func(t *testing.T) {
		built := buildNetpol(t, NewBuiltinTransformer(), routedApp(""), "web", nil, netpolClasses)
		spec := packageProfile(t, netpolClasses).Spec
		err := NewBuiltinTransformer().CheckPackageObjects(built.apps, "shop", spec)
		requireRefused(t, err, append(generatedPolicyNames(), "neither")...)
	})

	t.Run("both, in a spec no parser read", func(t *testing.T) {
		spec := packageProfile(t, netpolEntry, netpolClasses).Spec
		spec.NetworkPolicies = "unenforced"
		for name, apps := range map[string][]oam.GeneratedApplication{"with policies": listed.apps, "with none": nil} {
			err := NewBuiltinTransformer().CheckPackageObjects(apps, "shop", spec)
			if err == nil || !strings.Contains(err.Error(), "contradict") {
				t.Errorf("%s: err = %v, want the two settings refused as contradicting", name, err)
			}
		}
	})

	t.Run("an authored policy under unenforced", func(t *testing.T) {
		built := buildNetpol(t, NewBuiltinTransformer(), routedApp(authoredPolicyTrait), "web", nil, netpolNone, netpolClasses)
		policies := policyNames(built.apps)
		if len(policies) != 1 || slices.Contains(generatedPolicyNames(), policies[0]) {
			t.Fatalf("policies = %v, want the authored one alone", policies)
		}
		if got := sortedOmissions(built.result); !reflect.DeepEqual(got, generatedPolicies) {
			t.Errorf("omitted = %+v, want %+v", got, generatedPolicies)
		}
		spec := packageProfile(t, netpolNone, netpolClasses).Spec
		requireRefused(t, NewBuiltinTransformer().CheckPackageObjects(built.apps, "shop", spec),
			`"`+policies[0]+`"`, "networkPolicies: unenforced", "`when`")
	})
}

// TestPackageBuild_OmittedPolicyNamesTheAuthoredComponent: a policy of a
// component a model emits is reported under the component the author wrote.
func TestPackageBuild_OmittedPolicyNamesTheAuthoredComponent(t *testing.T) {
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
	built := buildNetpol(t, tr, oneComponent("orders", "front.example.test@v1", "{}"), "orders", nil, netpolNone)
	omitted := sortedOmissions(built.result)
	if len(omitted) != 2 {
		t.Fatalf("omitted = %+v, want the egress and the endpoint policy", omitted)
	}
	for _, o := range omitted {
		if o.Component != "orders" || o.Name == "orders-allow-egress-traffic" {
			t.Errorf("omitted = %+v, want the name of the emitted component and component %q", o, "orders")
		}
	}
}
