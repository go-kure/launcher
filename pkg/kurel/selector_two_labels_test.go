package kurel

import (
	"bytes"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"sigs.k8s.io/yaml"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/netpol"
)

// These tests pin what go-kure/launcher#2075 asks: a selector launcher writes
// picks the pods of one component of one application, so two applications in one
// namespace with a component of the same name never select each other's pods.

const (
	applicationLabel = kurelDomain + "/application"
	componentLabel   = kurelDomain + "/component"
)

func twoLabelApp(application string, component map[string]any) map[string]any {
	return map[string]any{
		"apiVersion": "launcher.gokure.dev/v1alpha1",
		"kind":       "Application",
		"metadata":   map[string]any{"name": application, "namespace": "default"},
		"spec":       map[string]any{"components": []any{component}},
	}
}

func twoLabelWebComponent() map[string]any {
	trait := func(typ string, props map[string]any) map[string]any {
		return map[string]any{"type": typ, "properties": props}
	}
	return map[string]any{
		"name": "web",
		"type": "webservice",
		"properties": workloadProps(map[string]any{"port": 8080, "replicas": 3, "topologySpread": true,
			"affinity": map[string]any{"enablePodAntiAffinity": true}}),
		"traits": []any{
			trait("disruption", map[string]any{"minAvailable": 1}),
			trait("monitoring", map[string]any{}),
			trait("networkpolicy", map[string]any{"ingress": []any{map[string]any{
				"from":  []any{map[string]any{"podSelector": map[string]any{"matchLabels": map[string]any{"role": "frontend"}}}},
				"ports": []any{map[string]any{"port": 8080, "protocol": "TCP"}}}}}),
			trait("expose", map[string]any{"rules": []any{map[string]any{"host": "web.example.com",
				"paths": []any{map[string]any{"path": "/"}}}}}),
		},
	}
}

// ownLabels returns the labels of the pod templates and of the Services of one
// build: what a pod selector and what a service scrape select.
func ownLabels(docs []map[string]any) (pods, services []labels.Set) {
	for _, doc := range docs {
		if tl := podTemplateLabels(doc); tl != nil {
			pods = append(pods, labelSet(tl))
		}
		if doc["kind"] == "Service" {
			md, _ := doc["metadata"].(map[string]any)
			l, _ := md["labels"].(map[string]any)
			services = append(services, labelSet(l))
		}
	}
	return pods, services
}

// selectorsAndTargets returns every selector launcher wrote in docs, with the
// kind of thing it selects: "pods", or "services" for a VMServiceScrape.
func selectorsAndTargets(t *testing.T, docs []map[string]any) (out []struct {
	where, target string
	selector      *metav1.LabelSelector
},
) {
	t.Helper()
	add := func(where, target string, sel *metav1.LabelSelector) {
		out = append(out, struct {
			where, target string
			selector      *metav1.LabelSelector
		}{where, target, sel})
	}
	for _, doc := range docs {
		md, _ := doc["metadata"].(map[string]any)
		where := fmt.Sprintf("%v/%v", doc["kind"], md["name"])
		for _, ps := range podSelectors(doc) {
			if ps.err != nil {
				t.Fatalf("%s: %s: %v", where, ps.path, ps.err)
			}
			add(where+" "+ps.path, "pods", ps.selector)
		}
		if doc["kind"] == "VMServiceScrape" {
			spec, _ := doc["spec"].(map[string]any)
			m, _ := spec["selector"].(map[string]any)
			ls, err := decodeLabelSelector(m)
			if err != nil {
				t.Fatalf("%s: %v", where, err)
			}
			add(where+" spec.selector", "services", ls)
		}
	}
	return out
}

// requireSelectsOnlyOwn checks that every selector of the first build matches
// its own objects and none of the other application's.
func requireSelectsOnlyOwn(t *testing.T, own, other []map[string]any, wantKinds []string) {
	t.Helper()
	ownPods, ownServices := ownLabels(own)
	otherPods, otherServices := ownLabels(other)
	seen := map[string]bool{}
	for _, s := range selectorsAndTargets(t, own) {
		kind, _, _ := strings.Cut(s.where, "/")
		seen[kind] = true
		sel, err := metav1.LabelSelectorAsSelector(s.selector)
		if err != nil {
			t.Fatalf("%s: %v", s.where, err)
		}
		mine, theirs := ownPods, otherPods
		if s.target == "services" {
			mine, theirs = ownServices, otherServices
		}
		if !slices.ContainsFunc(mine, func(l labels.Set) bool { return sel.Matches(l) }) {
			t.Errorf("%s: selector %q matches nothing of its own application (%v)", s.where, sel, mine)
		}
		if slices.ContainsFunc(theirs, func(l labels.Set) bool { return sel.Matches(l) }) {
			t.Errorf("%s: selector %q also matches the other application's %s (%v)", s.where, sel, s.target, theirs)
		}
	}
	for _, kind := range wantKinds {
		if !seen[kind] {
			t.Errorf("no selector read on a %s; saw %v", kind, slices.Sorted(maps.Keys(seen)))
		}
	}
}

func TestTwoApplicationsSelectOnlyTheirOwnPods(t *testing.T) {
	shop := renderLabelInvariant(t, twoLabelApp("shop", twoLabelWebComponent()))
	blog := renderLabelInvariant(t, twoLabelApp("blog", twoLabelWebComponent()))
	kinds := []string{"Deployment", "Service", "PodDisruptionBudget", "NetworkPolicy", "VMServiceScrape"}
	requireSelectsOnlyOwn(t, shop, blog, kinds)
	requireSelectsOnlyOwn(t, blog, shop, kinds)
}

func TestTwoApplicationsDatastoresSelectOnlyTheirOwnPods(t *testing.T) {
	db := map[string]any{"name": "db", "type": "datastore@v1", "properties": map[string]any{
		"image": "reg/db:1", "ports": []any{map[string]any{"name": "db", "port": 3306}},
		"disruption": map[string]any{"enabled": true, "maxUnavailable": 1}}}
	shop := renderLabelInvariant(t, twoLabelApp("shop", db))
	blog := renderLabelInvariant(t, twoLabelApp("blog", db))
	kinds := []string{"StatefulSet", "Service", "PodDisruptionBudget"}
	requireSelectsOnlyOwn(t, shop, blog, kinds)
	requireSelectsOnlyOwn(t, blog, shop, kinds)
}

// TestSpreadOfAnAuthoredSelectorCountsItsOwnPodsOnly: the selector the
// topology-spread trait derives from a Deployment's authored one is launcher's,
// so it carries the two labels as well.
func TestSpreadOfAnAuthoredSelectorCountsItsOwnPodsOnly(t *testing.T) {
	tier := map[string]any{"tier": "frontend"}
	web := map[string]any{"name": "web", "type": "deployment",
		"properties": rawDeploymentPropsWith(map[string]any{
			"replicas": 3,
			"selector": map[string]any{"matchLabels": tier},
			"template": map[string]any{"metadata": map[string]any{"labels": tier},
				"spec": map[string]any{"containers": []any{map[string]any{"name": "app", "image": "reg/web:1"}}}}}),
		"traits": []any{map[string]any{"type": "topology-spread", "properties": map[string]any{}}}}
	shop := renderLabelInvariant(t, twoLabelApp("shop", web))
	blog := renderLabelInvariant(t, twoLabelApp("blog", web))
	ownPods, _ := ownLabels(shop)
	otherPods, _ := ownLabels(blog)
	spreads := 0
	for _, s := range selectorsAndTargets(t, shop) {
		if !strings.Contains(s.where, "topologySpreadConstraints") {
			continue
		}
		spreads++
		sel, err := metav1.LabelSelectorAsSelector(s.selector)
		if err != nil {
			t.Fatalf("%s: %v", s.where, err)
		}
		if !slices.ContainsFunc(ownPods, func(l labels.Set) bool { return sel.Matches(l) }) {
			t.Errorf("%s: selector %q matches nothing of its own application (%v)", s.where, sel, ownPods)
		}
		if slices.ContainsFunc(otherPods, func(l labels.Set) bool { return sel.Matches(l) }) {
			t.Errorf("%s: selector %q also counts the other application's pods (%v)", s.where, sel, otherPods)
		}
		if s.selector.MatchLabels["tier"] != "frontend" {
			t.Errorf("%s: selector %q lost the authored label", s.where, sel)
		}
	}
	if spreads == 0 {
		t.Fatal("no topology spread constraint was read")
	}
}

// TestEndpointSelectorsUnderACustomDomain: a consumer that sets
// TransformContext.Domain builds its policy peers from ComponentEndpointsNamed
// for a component carrying that domain (Component.WithDomain), and the policy
// built from them selects the component's pods.
func TestEndpointSelectorsUnderACustomDomain(t *testing.T) {
	const domain = "example.org"
	web := map[string]any{"name": "web", "type": "webservice", "properties": workloadProps(map[string]any{"port": 8080})}
	raw, err := yaml.Marshal(twoLabelApp("shop", web))
	if err != nil {
		t.Fatal(err)
	}
	transformer := NewBuiltinTransformer()
	app, err := oam.ParseWithExtraTypes(raw, nil, transformer.LowerableTypes())
	if err != nil {
		t.Fatal(err)
	}
	comp := app.Spec.Components[0].WithDomain(domain)
	eps, err := transformer.ComponentEndpointsNamed("shop", &comp, nil)
	if err != nil || len(eps) == 0 {
		t.Fatalf("endpoints = %v, %v; want at least one", eps, err)
	}
	source := &metav1.LabelSelector{MatchLabels: map[string]string{"role": "frontend"}}
	cluster, err := transformer.Transform(app, oam.TransformContext{Domain: domain, IngressPeers: map[string][]netpol.IngressPeer{
		"web": {{Endpoint: eps[0], Sources: []netpol.TrafficSource{{Namespace: "edge", PodSelector: source}}}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	apps, err := oam.GenerateApplications(cluster)
	if err != nil {
		t.Fatal(err)
	}
	docs := generatedDocs(t, apps)
	pods, _ := ownLabels(docs)
	policies := 0
	for _, s := range selectorsAndTargets(t, docs) {
		if !strings.HasPrefix(s.where, "NetworkPolicy/") {
			continue
		}
		policies++
		sel, err := metav1.LabelSelectorAsSelector(s.selector)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(pods, func(l labels.Set) bool { return sel.Matches(l) }) {
			t.Errorf("%s: selector %q matches no pod (%v)", s.where, sel, pods)
		}
	}
	if policies == 0 {
		t.Fatal("no NetworkPolicy was built from the peers")
	}
}

// TestPlainLabels: an application built from a package carries the
// app.kubernetes.io labels, its pod templates only those a version change leaves
// alone, and no selector names one. A bare application carries none.
func TestPlainLabels(t *testing.T) {
	web := map[string]any{"name": "web", "type": "webservice", "properties": workloadProps(map[string]any{"port": 8080})}
	raw, err := yaml.Marshal(twoLabelApp("shop", web))
	if err != nil {
		t.Fatal(err)
	}
	build := func(t *testing.T, descriptor string) []map[string]any {
		t.Helper()
		dir := t.TempDir()
		appPath := writeTempFile(t, dir, "app.yaml", string(raw))
		profilePath := writeTempFile(t, dir, "cluster.yaml", labelInvariantProfile)
		if descriptor != "" {
			writeTempFile(t, dir, "kurel.yaml", descriptor)
		}
		var out, errOut bytes.Buffer
		if err := buildInto(&out, &errOut, appPath, profilePath, ""); err != nil {
			t.Fatalf("build: %v\n%s", err, errOut.String())
		}
		return decodeObjects(t, out.String())
	}
	plain := func(labels any) map[string]any {
		got := map[string]any{}
		m, _ := labels.(map[string]any)
		for k, v := range m {
			if strings.HasPrefix(k, "app.kubernetes.io/") {
				got[k] = v
			}
		}
		return got
	}

	onPods := map[string]any{
		"app.kubernetes.io/name":      "storefront",
		"app.kubernetes.io/instance":  "shop",
		"app.kubernetes.io/component": "web",
	}
	onObjects := maps.Clone(onPods)
	onObjects["app.kubernetes.io/version"] = "1.2.3_4"
	onObjects["app.kubernetes.io/managed-by"] = "kurel"

	docs := build(t, "apiVersion: launcher.gokure.dev/v1alpha1\nkind: Package\nmetadata:\n  name: storefront\n  version: v1.2.3+4\n")
	for _, doc := range docs {
		md, _ := doc["metadata"].(map[string]any)
		if got := plain(md["labels"]); !maps.Equal(got, onObjects) {
			t.Errorf("%v: labels %v, want %v", doc["kind"], got, onObjects)
		}
		if tl := podTemplateLabels(doc); tl != nil {
			if got := plain(tl); !maps.Equal(got, onPods) {
				t.Errorf("%v: pod template labels %v, want %v", doc["kind"], got, onPods)
			}
		}
	}
	for _, s := range selectorsAndTargets(t, docs) {
		if sel := metav1.FormatLabelSelector(s.selector); strings.Contains(sel, "app.kubernetes.io/") {
			t.Errorf("%s: selector %q names a plain label", s.where, sel)
		}
	}

	for _, doc := range build(t, "") {
		md, _ := doc["metadata"].(map[string]any)
		if got := plain(md["labels"]); len(got) != 0 {
			t.Errorf("%v of a bare application carries %v", doc["kind"], got)
		}
	}
}

// TestAuthoredValueUnderASelectorLabelIsRefused:both keys are launcher's, so a
// value an author writes under either is refused wherever it is written.
func TestAuthoredValueUnderASelectorLabelIsRefused(t *testing.T) {
	for _, key := range []string{applicationLabel, componentLabel} {
		foreign := map[string]any{key: "someone-else"}
		image := "ghcr.io/example/app:v1.0.0"
		cases := map[string]map[string]any{
			"metadata trait object label": {"name": "web", "type": "webservice",
				"properties": workloadProps(map[string]any{"port": 8080}),
				"traits":     []any{map[string]any{"type": "metadata", "properties": map[string]any{"labels": foreign}}}},
			"metadata trait pod label": {"name": "web", "type": "webservice",
				"properties": workloadProps(map[string]any{"port": 8080}),
				"traits": []any{map[string]any{"type": "metadata", "properties": map[string]any{
					"podMetadata": map[string]any{"labels": foreign}}}}},
			"labels property": {"name": "web", "type": "configmap",
				"properties": map[string]any{"data": map[string]any{"k": "v"}, "labels": foreign}},
			"passthrough object": {"name": "web", "type": "passthrough", "properties": map[string]any{
				"object": map[string]any{"apiVersion": "v1", "kind": "ConfigMap",
					"metadata": map[string]any{"labels": foreign}, "data": map[string]any{"k": "v"}}}},
			"pod template label": {"name": "web", "type": "deployment",
				"properties": rawDeploymentPropsWith(map[string]any{"template": map[string]any{
					"metadata": map[string]any{"labels": foreign},
					"spec":     map[string]any{"containers": []any{map[string]any{"name": "app", "image": image}}}}})},
			"workload selector": {"name": "web", "type": "deployment",
				"properties": rawDeploymentPropsWith(map[string]any{
					"selector": map[string]any{"matchLabels": foreign}})},
		}
		for _, name := range slices.Sorted(maps.Keys(cases)) {
			t.Run(key+"/"+name, func(t *testing.T) {
				_, err := renderLabelInvariantErr(t, twoLabelApp("shop", cases[name]))
				if err == nil || !strings.Contains(err.Error(), key) {
					t.Errorf("build error = %v, want a refusal naming %s", err, key)
				}
			})
		}
	}
}
