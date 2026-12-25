package kurel

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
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

// split returns the names of the NetworkPolicies among apps, sorted, and every
// other object as YAML, sorted.
func split(t *testing.T, apps []oam.GeneratedApplication) (policies, others []string) {
	t.Helper()
	for _, app := range apps {
		for _, object := range app.Objects {
			if (*object).GetObjectKind().GroupVersionKind().Kind == "NetworkPolicy" {
				policies = append(policies, (*object).GetName())
				continue
			}
			raw, err := yaml.Marshal(*object)
			if err != nil {
				t.Fatal(err)
			}
			others = append(others, string(raw))
		}
	}
	slices.Sort(policies)
	slices.Sort(others)
	return policies, others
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
	listedPolicies, listedOthers := split(t, listed.apps)
	if want := generatedPolicyNames(); !slices.Equal(listedPolicies, want) {
		t.Fatalf("policies with the entry = %v, want %v", listedPolicies, want)
	}

	t.Run("listed", func(t *testing.T) {
		spec := packageProfile(t, netpolEntry, netpolClasses).Spec
		requireAccepted(t, NewBuiltinTransformer().CheckPackageObjects(listed.apps, "shop", spec))
		if got := omissionWarnings(listed.warnings); len(listed.result.OmittedNetworkPolicies) != 0 || len(got) != 0 {
			t.Errorf("omitted %v, warnings %v; want none", listed.result.OmittedNetworkPolicies, got)
		}
	})

	t.Run("unenforced", func(t *testing.T) {
		built := buildNetpol(t, NewBuiltinTransformer(), routedApp(""), "web", nil, netpolNone, netpolClasses)
		policies, others := split(t, built.apps)
		if len(policies) != 0 {
			t.Errorf("policies = %v, want none", policies)
		}
		if !reflect.DeepEqual(others, listedOthers) {
			t.Errorf("the other objects changed:\n%s\nwant:\n%s", strings.Join(others, "---\n"), strings.Join(listedOthers, "---\n"))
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
		if policies, _ := split(t, built.apps); !slices.Equal(policies, listedPolicies) {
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
		policies, _ := split(t, built.apps)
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
