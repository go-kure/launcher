package kurel_test

import (
	"context"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	helmv2 "github.com/fluxcd/helm-controller/api/v2"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apiextv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/kure/pkg/stack"

	"github.com/go-kure/launcher/pkg/kurel"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/model"
	"github.com/go-kure/launcher/pkg/oam/netpol"
)

// These tests pin a `component` peer of a networkpolicy trait
// (go-kure/launcher#2077).

// peerApp is an Application "shop" whose component "api" carries a
// networkpolicy trait with the properties policy, beside the components others.
func peerApp(policy, others string) string {
	return `apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: shop
  namespace: shop
spec:
  components:
    - name: api
      type: webservice
      properties: {image: "registry.example.test/api:1", port: 8080}
      traits:
        - type: networkpolicy
          properties: ` + policy + "\n" + others
}

func peerComponent(name, typ, properties string) string {
	return "    - name: " + name + "\n      type: " + typ + "\n      properties: " + properties + "\n"
}

const fromOther = `{ingress: [{from: [{component: other}]}]}`

// transformPeers transforms and generates app with tr.
func transformPeers(t *testing.T, tr *oam.Transformer, appYAML string, ctx oam.TransformContext) ([]oam.GeneratedApplication, error) {
	t.Helper()
	app, err := oam.ParseWithExtraTypes([]byte(appYAML), nil, tr.LowerableTypes())
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	cluster, err := tr.Transform(app, ctx)
	if err != nil {
		return nil, err
	}
	apps, err := oam.GenerateApplications(cluster)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	return apps, nil
}

// apiPolicy returns the one NetworkPolicy of the component api.
func apiPolicy(t *testing.T, apps []oam.GeneratedApplication, component string) *networkingv1.NetworkPolicy {
	t.Helper()
	var found []*networkingv1.NetworkPolicy
	for _, app := range apps {
		if app.Component != component {
			continue
		}
		for _, object := range app.Objects {
			if policy, ok := (*object).(*networkingv1.NetworkPolicy); ok {
				found = append(found, policy)
			}
		}
	}
	if len(found) != 1 {
		t.Fatalf("NetworkPolicies of %q = %d, want one", component, len(found))
	}
	return found[0]
}

// peerSelectors are the matchLabels of peers, each of which must be a pod
// selector alone.
func peerSelectors(t *testing.T, peers []networkingv1.NetworkPolicyPeer) []map[string]string {
	t.Helper()
	var out []map[string]string
	for _, p := range peers {
		if p.PodSelector == nil || p.NamespaceSelector != nil || p.IPBlock != nil || len(p.PodSelector.MatchExpressions) != 0 || len(p.PodSelector.MatchLabels) == 0 {
			t.Fatalf("peer = %+v, want a pod selector with labels, alone", p)
		}
		out = append(out, p.PodSelector.MatchLabels)
	}
	return out
}

// componentLabels are the labels a component peer selects the pods of
// component by.
func componentLabels(component string) map[string]string {
	return map[string]string{
		oam.ApplicationLabelKeyForDomain(""): "shop",
		oam.ComponentLabelKeyForDomain(""):   component,
	}
}

func builtinPeers(t *testing.T, appYAML string) ([]map[string]string, error) {
	t.Helper()
	apps, err := transformPeers(t, kurel.NewBuiltinTransformer(), appYAML, oam.TransformContext{})
	if err != nil {
		return nil, err
	}
	policy := apiPolicy(t, apps, "api")
	if len(policy.Spec.Ingress) != 1 {
		t.Fatalf("ingress = %+v, want one rule", policy.Spec.Ingress)
	}
	return peerSelectors(t, policy.Spec.Ingress[0].From), nil
}

const (
	helmReleaseChart = `chart: {spec: {chart: app, sourceRef: {kind: HelmRepository, name: charts}}}`
	chartEndpoint    = `endpoints: [{port: 80, selector: {matchLabels: {app: chart}}}]`
	helmSource       = `source: {kind: HelmRepository, url: "https://charts.example.test"}, chart: app, version: "1.0.0"`
)

var chartLabels = map[string]string{"app": "chart"}

// releaseObject is a HelmRelease written into a manifests component, with more
// spec fields.
func releaseObject(more string) string {
	return `apiVersion: helm.toolkit.fluxcd.io/v2\nkind: HelmRelease\nmetadata: {name: rel}\nspec: {interval: 10m` + more + `, chart: {spec: {chart: app, sourceRef: {kind: HelmRepository, name: charts}}}}\n`
}

const workloadObject = `apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: raw}\nspec: {selector: {matchLabels: {app: raw}}, template: {metadata: {labels: {app: raw}}, spec: {containers: [{name: c, image: 'registry.example.test/raw:1'}]}}}\n`

func TestComponentPeer_Selectors(t *testing.T) {
	workload := func(namespace string) string {
		return `{inline: "apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: raw` + namespace + `}\nspec: {selector: {matchLabels: {app: raw}}, template: {metadata: {labels: {app: raw}}, spec: {containers: [{name: c, image: 'registry.example.test/raw:1'}]}}}\n"}`
	}
	for _, tc := range []struct {
		name  string
		other string
		want  []map[string]string
	}{
		{"manifests with a release", peerComponent("other", "manifests", `{inline: "`+releaseObject("")+`"}`), []map[string]string{componentLabels("other")}},
		{"a lowered component", peerComponent("other", "webservice", `{image: "registry.example.test/web:1", port: 8080}`), []map[string]string{componentLabels("other")}},
		{"a workload kind", peerComponent("other", "deployment", `{template: {spec: {containers: [{name: c, image: "registry.example.test/web:1"}]}}}`), []map[string]string{componentLabels("other")}},
		{"manifests with a workload", peerComponent("other", "manifests", workload("")), []map[string]string{componentLabels("other")}},
		{"manifests with a workload in the application namespace", peerComponent("other", "manifests", workload(", namespace: shop")), []map[string]string{componentLabels("other")}},
		{"helmrelease", peerComponent("other", "helmrelease", `{`+helmReleaseChart+`}`), []map[string]string{componentLabels("other")}},
		{"helmrelease with endpoints", peerComponent("other", "helmrelease", `{`+helmReleaseChart+`, `+chartEndpoint+`}`), []map[string]string{componentLabels("other"), chartLabels}},
		{"helm with endpoints", peerComponent("other", "helm", `{`+helmSource+`, `+chartEndpoint+`}`), []map[string]string{componentLabels("other"), chartLabels}},
		{"an operator's database", peerComponent("other", "postgresql", `{version: "16", storageSize: 1Gi}`), []map[string]string{{"cnpg.io/cluster": "other"}}},
		{"an operator's database with a pooler", peerComponent("other", "postgresql", `{version: "16", storageSize: 1Gi, pooler: {enabled: true}}`), []map[string]string{{"cnpg.io/cluster": "other"}, {"cnpg.io/poolerName": "other-pooler"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := builtinPeers(t, peerApp(fromOther, tc.other))
			if err != nil {
				t.Fatalf("Transform: %v", err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("peers = %v, want %v", got, tc.want)
			}
		})
	}
}

// The labels of a component peer are on the pods the named component runs.
func TestComponentPeer_SelectsThePods(t *testing.T) {
	apps, err := transformPeers(t, kurel.NewBuiltinTransformer(), peerApp(`{egress: [{to: [{component: other}]}]}`,
		peerComponent("other", "webservice", `{image: "registry.example.test/web:1", port: 8080}`)), oam.TransformContext{})
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	peers := peerSelectors(t, apiPolicy(t, apps, "api").Spec.Egress[0].To)
	checked := 0
	for _, app := range apps {
		for _, object := range app.Objects {
			deployment, ok := (*object).(*appsv1.Deployment)
			if !ok || app.Component != "other" {
				continue
			}
			checked++
			for k, v := range peers[0] {
				if got := deployment.Spec.Template.Labels[k]; got != v {
					t.Errorf("pod label %s = %q, the peer selects %q", k, got, v)
				}
			}
		}
	}
	if checked != 1 {
		t.Fatalf("checked %d Deployments, want one", checked)
	}
}

func TestComponentPeer_Itself(t *testing.T) {
	got, err := builtinPeers(t, peerApp(`{ingress: [{from: [{component: api}]}]}`, ""))
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	if want := []map[string]string{componentLabels("api")}; !reflect.DeepEqual(got, want) {
		t.Errorf("peers = %v, want %v", got, want)
	}
}

// A component a model emits pods for is named as the author wrote it, and one
// with both kinds of pods gives both peers.
func TestComponentPeer_Model(t *testing.T) {
	const doc = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Model
metadata:
  name: stack.example.test
  version: v1
spec:
  outputs: {}
  components:
    - id: front
      type: webservice@v1
      properties: {image: "registry.example.test/web:1", port: 8080}
    - id: db
      type: postgresql@v1
      properties: {version: "16", storageSize: 1Gi}
`
	tr := kurel.NewBuiltinTransformer()
	registry := model.NewRegistry(tr)
	m, err := model.Load([]byte(doc))
	if err != nil {
		t.Fatalf("model.Load: %v", err)
	}
	if err := registry.Register(m); err != nil {
		t.Fatalf("Register: %v", err)
	}
	apps, err := transformPeers(t, tr, peerApp(fromOther, peerComponent("other", "stack.example.test@v1", "{}")), oam.TransformContext{})
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	got := peerSelectors(t, apiPolicy(t, apps, "api").Spec.Ingress[0].From)
	if len(got) != 2 || !reflect.DeepEqual(got[0], componentLabels("other")) || len(got[1]["cnpg.io/cluster"]) == 0 {
		t.Errorf("peers = %v, want the component's labels and the database's", got)
	}
}

func TestComponentPeer_Refused(t *testing.T) {
	other := func(typ, properties string) string {
		return peerApp(fromOther, peerComponent("other", typ, properties))
	}
	manifest := func(inline string) string { return other("manifests", `{inline: "`+inline+`"}`) }
	const (
		noPods  = `component "other" runs no pods, so a peer that names it selects nothing`
		unknown = `launcher cannot tell which labels the pods of component "other" carry; write a podSelector`
		outside = `a peer by component reaches only pods of the application's namespace; write namespaceSelector and podSelector`
		remote  = `component "other" runs a workload on another cluster: a peer by component reaches only pods of this cluster; write ipBlock`
	)
	for _, tc := range []struct {
		name string
		app  string
		want string
	}{
		{"a service, whose ports declare endpoints", other("service", `{ports: [{port: 80}]}`), noPods},
		{"a service that selects other pods", other("service", `{ports: [{port: 80}], selector: {app: x}}`), noPods},
		{"a configmap", other("configmap", `{data: {a: b}}`), noPods},
		{"manifests with no pods", manifest(`apiVersion: v1\nkind: ConfigMap\nmetadata: {name: a}\n`), noPods},
		{"manifests with a custom resource", manifest(`apiVersion: example.test/v1\nkind: Widget\nmetadata: {name: a, namespace: shop}\n`), unknown},
		{"a workload in another namespace", manifest(`apiVersion: v1\nkind: Pod\nmetadata: {name: a, namespace: elsewhere}\nspec: {containers: [{name: c, image: 'registry.example.test/raw:1'}]}\n`), `component "other" runs a workload in namespace "elsewhere": ` + outside},
		{"a release in another namespace", other("helmrelease", `{`+helmReleaseChart+`, targetNamespace: elsewhere}`), `component "other" runs a workload in namespace "elsewhere": ` + outside},
		{"a release on another cluster", other("helmrelease", `{`+helmReleaseChart+`, kubeConfig: {secretRef: {name: remote}}}`), remote},
		{"a release object in another namespace, beside a workload", manifest(workloadObject + `---\n` + releaseObject(", targetNamespace: elsewhere")), `component "other" runs a workload in namespace "elsewhere": ` + outside},
		{"a release object on another cluster, beside a workload", manifest(workloadObject + `---\n` + releaseObject(", kubeConfig: {secretRef: {name: remote}}")), remote},
		{"an unknown name", peerApp(`{ingress: [{from: [{component: nobody}]}]}`, ""), `"nobody" is no component of the application`},
		{"beside a selector", peerApp(`{ingress: [{from: [{component: api, podSelector: {matchLabels: {a: b}}}]}]}`, ""), `component stands alone in a peer`},
		{"beside a block", peerApp(`{egress: [{to: [{component: api, ipBlock: {cidr: 10.0.0.0/8}}]}]}`, ""), `component stands alone in a peer`},
		{"empty", peerApp(`{ingress: [{from: [{component: ""}]}]}`, ""), `component`},
		{"no string", peerApp(`{ingress: [{from: [{component: 5}]}]}`, ""), `component`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := transformPeers(t, kurel.NewBuiltinTransformer(), tc.app, oam.TransformContext{})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want it to hold %q", err, tc.want)
			}
		})
	}
}

// renderedOnly is a component of a rendered chart whose one object makes no pods
// and that yet declares an endpoint.
type renderedOnly struct{ object client.Object }

func (renderedOnly) CanHandle(typ string) bool { return typ == "rendered-only" }

func (r renderedOnly) ToApplicationConfig(*oam.Component, string) (stack.ApplicationConfig, error) {
	return r, nil
}

func (renderedOnly) Endpoints(*oam.Component) ([]netpol.Endpoint, error) {
	return []netpol.Endpoint{{PodSelector: &metav1.LabelSelector{MatchLabels: chartLabels}, Ports: []intstr.IntOrString{intstr.FromInt32(80)}}}, nil
}

func (renderedOnly) Generate(*stack.Application) ([]*client.Object, error) { return nil, nil }

func (r renderedOnly) RenderedObjects() (oam.RenderedObjects, bool, error) {
	object := r.object
	return oam.RenderedObjects{Objects: []*client.Object{&object}}, true, nil
}

// What a rendered component's peer is refused for: an endpoint does not make
// pods of a render that holds none, and a typed release is held to the
// namespace whatever its values hold.
func TestComponentPeer_Rendered(t *testing.T) {
	for name, tc := range map[string]struct {
		object client.Object
		want   string
	}{
		"a ConfigMap": {
			&corev1.ConfigMap{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "ConfigMap"}},
			`component "other" runs no pods`,
		},
		"a CustomResourceDefinition": {
			&apiextv1.CustomResourceDefinition{TypeMeta: metav1.TypeMeta{APIVersion: "apiextensions.k8s.io/v1", Kind: "CustomResourceDefinition"}},
			`component "other" runs no pods`,
		},
		"a release with a number no float holds": {
			&helmv2.HelmRelease{
				TypeMeta: metav1.TypeMeta{APIVersion: "helm.toolkit.fluxcd.io/v2", Kind: "HelmRelease"},
				Spec:     helmv2.HelmReleaseSpec{TargetNamespace: "elsewhere", Values: &apiextv1.JSON{Raw: []byte(`{"big":1e400}`)}},
			},
			`component "other" runs a workload in namespace "elsewhere"`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			tr := kurel.NewBuiltinTransformer()
			tr.RegisterComponent("rendered-only", renderedOnly{tc.object})
			// The parser knows no such type, so the component is named after it is read.
			app, err := oam.ParseWithExtraTypes([]byte(peerApp(fromOther, peerComponent("other", "configmap", "{}"))), nil, tr.LowerableTypes())
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			app.Spec.Components[1].Type = "rendered-only"
			_, err = tr.Transform(app, oam.TransformContext{})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

// runningRelease is a consumer's chart release on another cluster that also
// says it runs pods.
type runningRelease struct{}

func (runningRelease) CanHandle(typ string) bool { return typ == "running-release" }

func (r runningRelease) ToApplicationConfig(*oam.Component, string) (stack.ApplicationConfig, error) {
	return r, nil
}

func (runningRelease) Generate(*stack.Application) ([]*client.Object, error) { return nil, nil }

func (runningRelease) ServiceAccountName() (string, bool) { return "", true }

func (runningRelease) ReleasePlacement() (string, bool) { return "", true }

// Where a release runs is read whatever else its config says.
func TestComponentPeer_RunningReleaseElsewhere(t *testing.T) {
	tr := kurel.NewBuiltinTransformer()
	tr.RegisterComponent("running-release", runningRelease{})
	app, err := oam.ParseWithExtraTypes([]byte(peerApp(fromOther, peerComponent("other", "configmap", "{}"))), nil, tr.LowerableTypes())
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	app.Spec.Components[1].Type = "running-release"
	_, err = tr.Transform(app, oam.TransformContext{})
	if want := `component "other" runs a workload on another cluster`; err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("err = %v, want %q", err, want)
	}
}

// A null is a key left out only for a key a peer has; a misspelled one is
// refused in a package as in a document.
func TestExpand_ComponentPeerUnknownNullKey(t *testing.T) {
	got, err := expand(t, peerPackage(`{ingress: [{from: [{component: web, podSelectorr: null}]}]}`))
	if err == nil {
		_, err = kurel.NewBuiltinTransformer().Transform(got.Application, oam.TransformContext{PackageBuild: true})
	}
	if want := `unsupported key "podSelectorr"`; err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("err = %v, want %q", err, want)
	}
}

// Another trait of the same short name makes `networkpolicy` ambiguous; the
// built-in one, written in full, still has its ids read.
func TestExpand_ComponentPeersBesideAnotherTraitOfTheName(t *testing.T) {
	tr := kurel.NewBuiltinTransformer()
	tr.RegisterTrait("networkpolicy-next", nextPolicy{})
	if err := tr.DeclareTraitTypes(map[string]oam.TypeID{"networkpolicy-next": {Name: "networkpolicy.example.com", Version: "v1"}}); err != nil {
		t.Fatalf("DeclareTraitTypes: %v", err)
	}
	spec := peerPackage(`{ingress: [{from: [{component: web}, {component: store}]}]}`)
	spec = strings.Replace(spec, "networkpolicy@v1", "networkpolicy.launcher.gokure.dev@v1", 1)
	pkg := load(t, map[string]string{"package.yaml": packageHead + spec})
	got, err := kurel.Expand(context.Background(), tr, pkg, "shop", "apps", kurel.Values{}, kurel.ProfileSource{})
	if err != nil {
		t.Fatalf("Expand: %v", err)
	}
	if len(got.Omitted) != 1 {
		t.Errorf("omitted = %q, want the switched-off peer", got.Omitted)
	}
}

type nextPolicy struct{ oam.TraitHandler }

func (nextPolicy) CanHandle(typ string) bool { return typ == "networkpolicy-next" }

// A package build refuses the chart a helm component lowers to, so its peer
// meets that refusal.
func TestPackageBuild_ComponentPeerOnHelm(t *testing.T) {
	app := peerApp(fromOther, peerComponent("other", "helm", `{chart: podinfo, version: 1.0.0, source: {url: "https://charts.example.test"}}`))
	_, err := transformPeers(t, kurel.NewBuiltinTransformer(), app, oam.TransformContext{PackageBuild: true})
	if err == nil || !strings.Contains(err.Error(), `type "helmrelease" is refused in a package build`) {
		t.Errorf("err = %v, want the release refused in a package build", err)
	}
}

// peerPackage is the components of a package: api with a networkpolicy trait of
// the properties policy, web, and store, which the input on switches.
func peerPackage(policy string) string {
	return `  inputs:
    on:
      type: boolean
      default: false
  components:
    - id: api
      type: webservice@v1
      properties: {image: "registry.example.test/api:1", port: 8080}
      traits:
        - type: networkpolicy@v1
          properties: ` + policy + `
    - id: web
      type: webservice@v1
      properties: {image: "registry.example.test/web:1", port: 8080}
    - id: store
      type: webservice@v1
      when: "${ inputs.on }"
      properties: {image: "registry.example.test/store:1", port: 5432}
`
}

// builtPackage expands the package and returns the expansion and the policy of
// its api.
func builtPackage(t *testing.T, policy string, values ...string) (*kurel.Expansion, *networkingv1.NetworkPolicy) {
	t.Helper()
	got, err := expand(t, peerPackage(policy), values...)
	if err != nil {
		t.Fatalf("Expand: %v", err)
	}
	cluster, err := kurel.NewBuiltinTransformer().Transform(got.Application, oam.TransformContext{PackageBuild: true})
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	apps, err := oam.GenerateApplications(cluster)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	return got, apiPolicy(t, apps, "shop-api")
}

// ruleShape is a built rule as its ports and the components its peers select,
// "any" for a rule with no peer list.
func ruleShape(t *testing.T, peers []networkingv1.NetworkPolicyPeer, ports []networkingv1.NetworkPolicyPort) string {
	t.Helper()
	var names []string
	for _, labels := range peerSelectors(t, peers) {
		names = append(names, labels[oam.ComponentLabelKeyForDomain("")])
	}
	if len(peers) == 0 {
		names = []string{"any"}
	}
	for _, p := range ports {
		names = append(names, p.Port.String())
	}
	return strings.Join(names, " ")
}

func TestExpand_ComponentPeers(t *testing.T) {
	const (
		peerLine = ` is switched off; the peer is left out`
		ruleLine = `: every peer is switched off; the rule is left out`
		at       = `spec.components[0]: networkpolicy trait: `
	)
	peerOff := func(path string) string { return at + path + `.component: component "store"` + peerLine }
	ruleOff := func(path string) string { return at + path + ruleLine }
	in := networkingv1.PolicyTypeIngress
	eg := networkingv1.PolicyTypeEgress
	for _, tc := range []struct {
		name    string
		policy  string
		ingress []string
		egress  []string
		types   []networkingv1.PolicyType
		omitted []string
	}{
		{
			name:    "one peer of two is off",
			policy:  `{ingress: [{from: [{component: web}, {component: store}]}]}`,
			ingress: []string{"shop-web"},
			types:   []networkingv1.PolicyType{in},
			omitted: []string{peerOff("ingress[0].from[1]")},
		},
		{
			name:    "a rule of another peer kind keeps it",
			policy:  `{ingress: [{from: [{component: store}, {component: web}], ports: [{port: 8080}]}]}`,
			ingress: []string{"shop-web 8080"},
			types:   []networkingv1.PolicyType{in},
			omitted: []string{peerOff("ingress[0].from[0]")},
		},
		{
			name:    "one ingress rule of two is left with no peer",
			policy:  `{ingress: [{from: [{component: store}], ports: [{port: 1}]}, {from: [{component: web}], ports: [{port: 2}]}]}`,
			ingress: []string{"shop-web 2"},
			types:   []networkingv1.PolicyType{in},
			omitted: []string{peerOff("ingress[0].from[0]"), ruleOff("ingress[0]")},
		},
		{
			name:    "one egress rule of two is left with no peer",
			policy:  `{egress: [{to: [{component: store}], ports: [{port: 1}]}, {to: [{component: web}], ports: [{port: 2}]}]}`,
			egress:  []string{"shop-web 2"},
			types:   []networkingv1.PolicyType{eg},
			omitted: []string{peerOff("egress[0].to[0]"), ruleOff("egress[0]")},
		},
		{
			name:    "a rule that never had from is left as written",
			policy:  `{ingress: [{ports: [{port: 1}]}, {from: [{component: store}], ports: [{port: 2}]}]}`,
			ingress: []string{"any 1"},
			types:   []networkingv1.PolicyType{in},
			omitted: []string{peerOff("ingress[1].from[0]"), ruleOff("ingress[1]")},
		},
		{
			name:    "an empty from is left as written",
			policy:  `{ingress: [{from: [], ports: [{port: 1}]}]}`,
			ingress: []string{"any 1"},
			types:   []networkingv1.PolicyType{in},
		},
		{
			name:    "ingress alone is emptied",
			policy:  `{ingress: [{from: [{component: store}]}]}`,
			types:   []networkingv1.PolicyType{in},
			omitted: []string{peerOff("ingress[0].from[0]"), ruleOff("ingress[0]")},
		},
		{
			name:    "egress alone is emptied",
			policy:  `{egress: [{to: [{component: store}]}]}`,
			types:   []networkingv1.PolicyType{eg},
			omitted: []string{peerOff("egress[0].to[0]"), ruleOff("egress[0]")},
		},
		{
			name:    "both directions are emptied",
			policy:  `{ingress: [{from: [{component: store}]}], egress: [{to: [{component: store}]}]}`,
			types:   []networkingv1.PolicyType{in, eg},
			omitted: []string{peerOff("egress[0].to[0]"), ruleOff("egress[0]"), peerOff("ingress[0].from[0]"), ruleOff("ingress[0]")},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, policy := builtPackage(t, tc.policy)
			var ingress, egress []string
			for _, r := range policy.Spec.Ingress {
				ingress = append(ingress, ruleShape(t, r.From, r.Ports))
			}
			for _, r := range policy.Spec.Egress {
				egress = append(egress, ruleShape(t, r.To, r.Ports))
			}
			if !slices.Equal(ingress, tc.ingress) || !slices.Equal(egress, tc.egress) {
				t.Errorf("ingress %q, egress %q; want %q and %q", ingress, egress, tc.ingress, tc.egress)
			}
			if !slices.Equal(policy.Spec.PolicyTypes, tc.types) {
				t.Errorf("policyTypes = %v, want %v", policy.Spec.PolicyTypes, tc.types)
			}
			omitted := slices.Clone(got.Omitted)
			slices.Sort(omitted)
			want := slices.Clone(tc.omitted)
			slices.Sort(want)
			if !slices.Equal(omitted, want) {
				t.Errorf("omitted = %q, want %q", omitted, want)
			}
		})
	}

	t.Run("switched on", func(t *testing.T) {
		got, policy := builtPackage(t, `{ingress: [{from: [{component: store}]}]}`, "on: true\n")
		if len(got.Omitted) != 0 || len(policy.Spec.Ingress) != 1 {
			t.Fatalf("omitted %q, ingress %+v; want the rule and no line", got.Omitted, policy.Spec.Ingress)
		}
		want := maps.Clone(componentLabels("shop-store"))
		if selectors := peerSelectors(t, policy.Spec.Ingress[0].From); !reflect.DeepEqual(selectors, []map[string]string{want}) {
			t.Errorf("peers = %v, want %v", selectors, want)
		}
	})

	t.Run("an id that is no component", func(t *testing.T) {
		_, err := expand(t, peerPackage(`{ingress: [{from: [{component: nobody}]}]}`))
		want := `spec.components[0]: networkpolicy trait: ingress[0].from[0].component: not an id of spec.components`
		if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "nobody") {
			t.Errorf("err = %v, want %q and no value", err, want)
		}
		pkg := load(t, map[string]string{"package.yaml": packageHead + peerPackage(`{ingress: [{from: [{component: nobody}]}]}`)})
		if _, err := kurel.Images(context.Background(), kurel.NewBuiltinTransformer(), pkg, "shop", "apps", kurel.Values{}, kurel.ProfileSource{}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Images = %v, want the same refusal", err)
		}
	})

	// The package is the caller's: expanding it twice gives the same peers.
	t.Run("the package is not changed", func(t *testing.T) {
		pkg := load(t, map[string]string{"package.yaml": packageHead + peerPackage(`{ingress: [{from: [{component: web}, {component: store}]}]}`)})
		var got []*kurel.Expansion
		for range 2 {
			e, err := kurel.Expand(context.Background(), kurel.NewBuiltinTransformer(), pkg, "shop", "apps", kurel.Values{}, kurel.ProfileSource{})
			if err != nil {
				t.Fatalf("Expand: %v", err)
			}
			got = append(got, e)
		}
		if !reflect.DeepEqual(got[0], got[1]) {
			t.Errorf("second expansion differs: %+v, %+v", got[0], got[1])
		}
	})
}

// An id of a looped entry stands for each component it gave.
func TestExpand_ComponentPeerOfALoop(t *testing.T) {
	spec := `  inputs:
    n:
      type: integer
      default: 2
  components:
    - id: api
      type: webservice@v1
      properties: {image: "registry.example.test/api:1", port: 8080}
      traits:
        - type: networkpolicy@v1
          properties: {ingress: [{from: [{component: worker}]}]}
    - id: worker
      name: "${ 'worker-' + string(i) }"
      type: webservice@v1
      forEach:
        as: i
        in: "${ lists.range(inputs.n) }"
      properties: {image: "registry.example.test/worker:1", port: 8080}
`
	for values, want := range map[string]int{"n: 2\n": 2, "n: 0\n": 0} {
		got, err := expand(t, spec, values)
		if err != nil {
			t.Fatalf("Expand: %v", err)
		}
		cluster, err := kurel.NewBuiltinTransformer().Transform(got.Application, oam.TransformContext{PackageBuild: true})
		if err != nil {
			t.Fatalf("Transform: %v", err)
		}
		apps, err := oam.GenerateApplications(cluster)
		if err != nil {
			t.Fatalf("generate: %v", err)
		}
		policy := apiPolicy(t, apps, "shop-api")
		peers := 0
		for _, r := range policy.Spec.Ingress {
			peers += len(r.From)
		}
		if peers != want || (want == 0 && len(policy.Spec.Ingress) != 0) {
			t.Errorf("%q: ingress = %+v, want %d peers", values, policy.Spec.Ingress, want)
		}
	}
}

// A peer is no read, so it makes no order: api lets web in while web reads api.
func TestExpand_ComponentPeerMakesNoOrder(t *testing.T) {
	got, err := expand(t, `  components:
    - id: api
      type: webservice@v1
      properties: {image: "registry.example.test/api:1", port: 8080}
      traits:
        - type: networkpolicy@v1
          properties: {ingress: [{from: [{component: web}]}]}
    - id: web
      type: webservice@v1
      properties:
        image: "registry.example.test/web:1"
        port: 8080
        env:
          - name: API
            value: "${ components.api.service.name }"
`)
	if err != nil {
		t.Fatalf("Expand: %v", err)
	}
	policies := got.Application.Spec.Policies
	want := []any{map[string]any{"component": "shop-web", "dependsOn": []any{"shop-api"}}}
	if len(policies) != 1 || !reflect.DeepEqual(policies[0].Properties["rules"], want) {
		t.Errorf("policies = %+v, want the one rule %v", policies, want)
	}
}
