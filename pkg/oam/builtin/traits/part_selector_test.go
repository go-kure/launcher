package traits_test

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/oam"
)

// These tests cover the part label (go-kure/launcher#2075): a selector that
// means one part's pods picks no other part of the same component.

// backupLowering is a trait lowering rule that emits a CronJob component beside
// the carrier, as a trait model that runs a nightly backup does.
type backupLowering struct{}

func (backupLowering) TraitType() string { return "backup-lowered" }

func (backupLowering) LowerTrait(_ *oam.Trait, _ oam.LoweringContext) (oam.LoweringResult, error) {
	return oam.LoweringResult{Components: []oam.Component{{
		Name:       "app-backup",
		Type:       "cronjob",
		Properties: rawCronjobProps("ghcr.io/org/backup:v1", map[string]any{"restartPolicy": "OnFailure"}),
	}}}, nil
}

// appObjects transforms comps as the application "pkg" and returns every
// object the bundle generates.
func appObjects(t *testing.T, tr *oam.Transformer, comps ...oam.Component) []client.Object {
	t.Helper()
	cluster, err := tr.Transform(&oam.Application{
		APIVersion: oam.SupportedAPIVersion,
		Kind:       "Application",
		Metadata:   oam.Metadata{Name: "pkg", Namespace: "default"},
		Spec:       oam.ApplicationSpec{Components: comps},
	}, oam.TransformContext{})
	if err != nil {
		t.Fatalf("transform: %v", err)
	}
	var out []client.Object
	var walk func(node *stack.Node)
	walk = func(node *stack.Node) {
		if node == nil {
			return
		}
		if node.Bundle != nil {
			for _, a := range node.Bundle.Applications {
				objs, err := a.Generate()
				if err != nil {
					t.Fatalf("generate %s: %v", a.Name, err)
				}
				for _, o := range objs {
					out = append(out, *o)
				}
			}
		}
		for _, child := range node.Children {
			walk(child)
		}
	}
	walk(cluster.Node)
	return out
}

// selectorsAndPods splits objs into the Service and budget selectors, keyed by
// "<kind>/<name>", and the pod labels of each workload, keyed by its name.
func selectorsAndPods(t *testing.T, objs []client.Object) (map[string]labels.Selector, map[string]labels.Set) {
	t.Helper()
	selectors, pods := map[string]labels.Selector{}, map[string]labels.Set{}
	for _, o := range objs {
		switch v := o.(type) {
		case *corev1.Service:
			selectors["Service/"+v.Name] = labels.SelectorFromSet(v.Spec.Selector)
		case *policyv1.PodDisruptionBudget:
			sel, err := metav1.LabelSelectorAsSelector(v.Spec.Selector)
			if err != nil {
				t.Fatalf("budget %s: %v", v.Name, err)
			}
			selectors["PodDisruptionBudget/"+v.Name] = sel
		case *appsv1.Deployment:
			pods[v.Name] = v.Spec.Template.Labels
		case *appsv1.StatefulSet:
			pods[v.Name] = v.Spec.Template.Labels
		case *batchv1.CronJob:
			pods[v.Name] = v.Spec.JobTemplate.Spec.Template.Labels
		}
	}
	return selectors, pods
}

// wantSelects fails unless every selector picks the pods of own and none of other.
func wantSelects(t *testing.T, selectors map[string]labels.Selector, pods map[string]labels.Set, own, other string) {
	t.Helper()
	for _, name := range []string{own, other} {
		if len(pods[name]) == 0 {
			t.Fatalf("no pod labels for %q, got %v", name, pods)
		}
	}
	if len(selectors) == 0 {
		t.Fatal("no selector to check")
	}
	for what, sel := range selectors {
		if !sel.Matches(pods[own]) {
			t.Errorf("%s (%s) misses its own pods %v", what, sel, pods[own])
		}
		if sel.Matches(pods[other]) {
			t.Errorf("%s (%s) selects the pods of %s: %v", what, sel, other, pods[other])
		}
	}
}

// partsLowering is a component lowering rule that emits the given parts, as a
// Component Model does.
type partsLowering struct{ parts []oam.Component }

func (partsLowering) ComponentType() string { return "parts" }

func (l partsLowering) LowerComponent(_ *oam.Component, _ oam.LoweringContext) (oam.LoweringResult, error) {
	return oam.LoweringResult{Components: slices.Clone(l.parts)}, nil
}

func partsTransformer(parts ...oam.Component) *oam.Transformer {
	tr := disruptionTransformer()
	tr.RegisterComponentLowering(partsLowering{parts: parts})
	tr.RegisterTraitLowering(backupLowering{})
	return tr
}

func apiPart(trs ...oam.Trait) oam.Component {
	return oam.Component{Name: "app-api", Type: "deployment", Properties: rawDeploymentProps("app-api", "ghcr.io/org/api:v1"), Traits: trs}
}

func dbPart() oam.Component {
	return oam.Component{Name: "app-db", Type: "statefulset", Properties: rawStatefulsetProps("app-db", "ghcr.io/org/db:v1")}
}

func servicePart() oam.Component {
	return oam.Component{Name: "app-client", Type: "service", Properties: map[string]any{"ports": []any{map[string]any{"port": 80}}}}
}

func passthroughPart() oam.Component {
	return oam.Component{Name: "app-raw", Type: "passthrough", Properties: map[string]any{"object": map[string]any{
		"apiVersion": "apps/v1", "kind": "Deployment", "metadata": map[string]any{"name": "app-raw"},
	}}}
}

func helmPart() oam.Component {
	return oam.Component{Name: "app-chart", Type: "helmrelease", Properties: map[string]any{"chart": map[string]any{
		"spec": map[string]any{"chart": "db", "sourceRef": map[string]any{"kind": "HelmRepository", "name": "charts"}},
	}}}
}

// The selector of a Service that names none is the one part with pods beside it;
// with nothing to name, or something launcher cannot see into, the component's.
func TestPartSelector_ServiceWithoutPods(t *testing.T) {
	cases := []struct {
		name  string
		parts []oam.Component
		part  string
	}{
		{"one pod part", []oam.Component{apiPart(), servicePart()}, "app-api"},
		{"a trait's job is not fronted", []oam.Component{apiPart(oam.Trait{Type: "backup-lowered"}), servicePart()}, "app-api"},
		{"no pod part", []oam.Component{servicePart()}, ""},
		{"a passthrough beside one pod part", []oam.Component{apiPart(), passthroughPart(), servicePart()}, ""},
		{"a Helm release beside a deployment part", []oam.Component{apiPart(), helmPart(), servicePart()}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			objs := appObjects(t, partsTransformer(c.parts...), oam.Component{Name: "app", Type: "parts"})
			want := map[string]string{"gokure.dev/application": "pkg", "gokure.dev/component": "app"}
			if c.part != "" {
				want["gokure.dev/part"] = c.part
			}
			for _, o := range objs {
				if svc, ok := o.(*corev1.Service); ok {
					if !maps.Equal(svc.Spec.Selector, want) {
						t.Errorf("selector = %v, want %v", svc.Spec.Selector, want)
					}
					if got := svc.Labels["gokure.dev/part"]; got != "app-client" {
						t.Errorf("part label of the Service = %q, want its own name", got)
					}
					return
				}
			}
			t.Fatal("no Service generated")
		})
	}
}

func TestPartSelector_TwoPodPartsAreRefused(t *testing.T) {
	tr := partsTransformer(apiPart(), dbPart(), servicePart())
	_, err := tr.Transform(&oam.Application{
		APIVersion: oam.SupportedAPIVersion,
		Kind:       "Application",
		Metadata:   oam.Metadata{Name: "pkg", Namespace: "default"},
		Spec:       oam.ApplicationSpec{Components: []oam.Component{{Name: "app", Type: "parts"}}},
	}, oam.TransformContext{})
	if err == nil {
		t.Fatal("transform succeeded, want an error naming both parts")
	}
	for _, name := range []string{`"app-client"`, `"app-api"`, `"app-db"`} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("error %q does not name %s", err, name)
		}
	}
}

// An authored value under the part key that is not launcher's is refused.
func TestPartSelector_ForeignPartLabelIsRefused(t *testing.T) {
	part := apiPart()
	part.Properties = rawDeploymentProps("app-api", "ghcr.io/org/api:v1", map[string]any{
		"template": map[string]any{"metadata": map[string]any{"labels": map[string]any{"gokure.dev/part": "other"}}},
	})
	tr := partsTransformer(part)
	cluster, err := tr.Transform(&oam.Application{
		APIVersion: oam.SupportedAPIVersion,
		Kind:       "Application",
		Metadata:   oam.Metadata{Name: "pkg", Namespace: "default"},
		Spec:       oam.ApplicationSpec{Components: []oam.Component{{Name: "app", Type: "parts"}}},
	}, oam.TransformContext{})
	if err == nil {
		_, err = cluster.Node.Bundle.Applications[0].Generate()
	}
	var refusal *oam.ComponentLabelError
	if !errors.As(err, &refusal) || refusal.Part != "app-api" || refusal.Want != "app-api" {
		t.Fatalf("error = %v, want the part label of app-api refused", err)
	}
}

// Parts whose names are one label value are refused, as authored components are.
func TestPartSelector_PartsSharingALabelValueAreRefused(t *testing.T) {
	long := strings.Repeat("a", 80)
	first, second := apiPart(), dbPart()
	first.Name, second.Name = long, oam.ComponentLabelValue(long)
	tr := partsTransformer(first, second)
	_, err := tr.Transform(&oam.Application{
		APIVersion: oam.SupportedAPIVersion,
		Kind:       "Application",
		Metadata:   oam.Metadata{Name: "pkg", Namespace: "default"},
		Spec:       oam.ApplicationSpec{Components: []oam.Component{{Name: "app", Type: "parts"}}},
	}, oam.TransformContext{})
	if err == nil || !strings.Contains(err.Error(), "component label value") {
		t.Fatalf("error = %v, want the shared label value refused", err)
	}
}

// A NetworkPolicy opens the whole component, so an endpoint never names a part.
func TestPartSelector_EndpointsNameNoPart(t *testing.T) {
	comp := servicePart()
	endpoints, err := disruptionTransformer().ComponentEndpointsNamed("pkg", &comp, nil)
	if err != nil {
		t.Fatalf("endpoints: %v", err)
	}
	if len(endpoints) != 1 {
		t.Fatalf("endpoints = %v, want one", endpoints)
	}
	if _, has := endpoints[0].PodSelector.MatchLabels["gokure.dev/part"]; has {
		t.Errorf("endpoint selector names a part: %v", endpoints[0].PodSelector.MatchLabels)
	}
}

// Two parts of one component that both run pods: each Service and budget picks
// its own part and no other.
func TestPartSelector_PartsDoNotSelectEachOther(t *testing.T) {
	web := oam.Component{Name: "app-web", Type: "webservice", Properties: map[string]any{"image": "ghcr.io/org/web:v1", "port": 8080},
		Traits: []oam.Trait{disruptionTrait(map[string]any{"minAvailable": 1})}}
	db := dbPart()
	db.Traits = []oam.Trait{disruptionTrait(map[string]any{"minAvailable": 1})}

	selectors, pods := selectorsAndPods(t, appObjects(t, partsTransformer(web, db), oam.Component{Name: "app", Type: "parts"}))
	for name, own := range map[string]string{
		"Service/app-web":                 "app-web",
		"PodDisruptionBudget/app-web-pdb": "app-web",
		"PodDisruptionBudget/app-db-pdb":  "app-db",
	} {
		sel, ok := selectors[name]
		if !ok {
			t.Fatalf("no %s among %v", name, selectors)
		}
		other := map[string]string{"app-web": "app-db", "app-db": "app-web"}[own]
		wantSelects(t, map[string]labels.Selector{name: sel}, pods, own, other)
	}
}

// scrapeMatch returns the labels the one scrape of objs selects by.
func scrapeMatch(t *testing.T, objs []client.Object, kind string) map[string]string {
	t.Helper()
	for _, o := range objs {
		u, ok := o.(*unstructured.Unstructured)
		if !ok || u.GetKind() != kind {
			continue
		}
		match, found, err := unstructured.NestedStringMap(u.Object, "spec", "selector", "matchLabels")
		if err != nil || !found {
			t.Fatalf("%s selector: found %v, err %v", kind, found, err)
		}
		return match
	}
	t.Fatalf("no %s among %d objects", kind, len(objs))
	return nil
}

// A scrape selects the Service of the component it is on, by that component's
// own name; on pods beside a separate Service, it selects the pods.
func TestPartSelector_Monitoring(t *testing.T) {
	scraped := servicePart()
	scraped.Traits = []oam.Trait{{Type: "monitoring"}}
	cases := []struct {
		name  string
		parts []oam.Component
		kind  string
		part  string
	}{
		{"on the service", []oam.Component{apiPart(), scraped}, "VMServiceScrape", "app-client"},
		{"on a worker beside a service", []oam.Component{{
			Name: "app-api", Type: "worker", Properties: map[string]any{"image": "ghcr.io/org/api:v1"},
			Traits: []oam.Trait{{Type: "monitoring", Properties: map[string]any{"port": 9090}}},
		}, servicePart()}, "VMPodScrape", "app-api"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			objs := appObjects(t, partsTransformer(c.parts...), oam.Component{Name: "app", Type: "parts"})
			want := map[string]string{"gokure.dev/application": "pkg", "gokure.dev/component": "app", "gokure.dev/part": c.part}
			if got := scrapeMatch(t, objs, c.kind); !maps.Equal(got, want) {
				t.Errorf("selector = %v, want %v", got, want)
			}
		})
	}
}

// workerLowering emits a `worker`, which is lowered again, from a trait.
type workerLowering struct{}

func (workerLowering) TraitType() string { return "worker-lowered" }

func (workerLowering) LowerTrait(_ *oam.Trait, _ oam.LoweringContext) (oam.LoweringResult, error) {
	return oam.LoweringResult{Components: []oam.Component{{
		Name: "app-worker", Type: "worker", Properties: map[string]any{"image": "ghcr.io/org/worker:v1"},
	}}}, nil
}

// What a trait made stays trait-made however often it is lowered, so a Service
// beside the component's own part never counts it.
func TestPartSelector_TraitMadePartLoweredAgain(t *testing.T) {
	// The Service is its own lowering's only emission, so it finds no part
	// beside it and searches the component.
	tr := partsTransformer(apiPart(oam.Trait{Type: "worker-lowered"}), servicePart())
	tr.RegisterTraitLowering(workerLowering{})
	selectors, pods := selectorsAndPods(t, appObjects(t, tr, oam.Component{Name: "app", Type: "parts"}))
	wantSelects(t, selectors, pods, "app-api", "app-worker")
}

// emitLowering is a trait lowering rule of the type name that emits parts and
// traits.
type emitLowering struct {
	name   string
	parts  []oam.Component
	traits []oam.Trait
}

func (l emitLowering) TraitType() string { return l.name }

func (l emitLowering) LowerTrait(_ *oam.Trait, _ oam.LoweringContext) (oam.LoweringResult, error) {
	return oam.LoweringResult{Components: slices.Clone(l.parts), Traits: slices.Clone(l.traits)}, nil
}

// forwardLowering is a component lowering rule of the type "forwarding" that
// emits one config map and puts the traits it was handed on it.
type forwardLowering struct{}

func (forwardLowering) ComponentType() string { return "forwarding" }

func (forwardLowering) LowerComponent(c *oam.Component, _ oam.LoweringContext) (oam.LoweringResult, error) {
	return oam.LoweringResult{Components: []oam.Component{{
		Name: c.Name, Type: "configmap", Properties: map[string]any{"data": map[string]any{"a": "b"}}, Traits: c.Traits,
	}}}, nil
}

// A Service finds the job of a trait rule however it is reached from that rule.
// A trait the author wrote beside the rule's trait is not reached from it.
func TestPartSelector_ServiceReachedFromTheRuleOfAJob(t *testing.T) {
	data := map[string]any{"data": map[string]any{"a": "b"}}
	job := oam.Component{Name: "app-batch", Type: "cronjob", Properties: rawCronjobProps("ghcr.io/org/batch:v1", map[string]any{"restartPolicy": "OnFailure"})}
	first, second := oam.Trait{Type: "first-hop"}, oam.Trait{Type: "second-hop"}
	cases := []struct {
		name  string
		rules []emitLowering
		also  []oam.Trait // authored beside the rule's trait
		want  string
	}{
		{"directly", []emitLowering{{name: "bundle", parts: []oam.Component{job, servicePart()}}}, nil, "app-batch"},
		{"through an emitted trait", []emitLowering{
			{name: "bundle", parts: []oam.Component{job}, traits: []oam.Trait{first}},
			{name: "first-hop", parts: []oam.Component{servicePart()}},
		}, nil, "app-batch"},
		{"through two emitted traits", []emitLowering{
			{name: "bundle", parts: []oam.Component{job}, traits: []oam.Trait{first}},
			{name: "first-hop", traits: []oam.Trait{second}},
			{name: "second-hop", parts: []oam.Component{servicePart()}},
		}, nil, "app-batch"},
		{"through a forwarded trait", []emitLowering{
			{name: "bundle", parts: []oam.Component{job, {Name: "app-side", Type: "forwarding", Traits: []oam.Trait{first}}}},
			{name: "first-hop", parts: []oam.Component{servicePart()}},
		}, nil, "app-batch"},
		{"through a trait on an emitted component", []emitLowering{
			{name: "bundle", parts: []oam.Component{job, {Name: "app-side", Type: "configmap", Properties: data, Traits: []oam.Trait{first}}}},
			{name: "first-hop", parts: []oam.Component{servicePart()}},
		}, nil, "app-batch"},
		{"not through an authored trait", []emitLowering{
			{name: "bundle", parts: []oam.Component{job}},
			{name: "first-hop", parts: []oam.Component{servicePart()}},
		}, []oam.Trait{first}, "app-api"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			config := oam.Component{Name: "app-config", Type: "configmap", Properties: data, Traits: append([]oam.Trait{{Type: "bundle"}}, c.also...)}
			tr := partsTransformer(apiPart(), config)
			tr.RegisterComponentLowering(forwardLowering{})
			for _, r := range c.rules {
				tr.RegisterTraitLowering(r)
			}
			selectors, pods := selectorsAndPods(t, appObjects(t, tr, oam.Component{Name: "app", Type: "parts"}))
			other := map[string]string{"app-api": "app-batch", "app-batch": "app-api"}[c.want]
			wantSelects(t, selectors, pods, c.want, other)
		})
	}
}

// sharedSliceLowering is a trait lowering rule that returns one slice both as
// its traits and as the traits of a config map it emits beside a job.
type sharedSliceLowering struct{}

func (sharedSliceLowering) TraitType() string { return "bundle" }

func (sharedSliceLowering) LowerTrait(_ *oam.Trait, _ oam.LoweringContext) (oam.LoweringResult, error) {
	shared := []oam.Trait{{Type: "first-hop"}}
	return oam.LoweringResult{
		Components: []oam.Component{
			{Name: "app-batch", Type: "cronjob", Properties: rawCronjobProps("ghcr.io/org/batch:v1", map[string]any{"restartPolicy": "OnFailure"})},
			{Name: "app-side", Type: "configmap", Properties: map[string]any{"data": map[string]any{"a": "b"}}, Traits: shared},
		},
		Traits: shared,
	}, nil
}

// sideServiceLowering emits a Service from a trait on the config map, and a
// second config map from the one on any other component.
type sideServiceLowering struct{}

func (sideServiceLowering) TraitType() string { return "first-hop" }

func (sideServiceLowering) LowerTrait(_ *oam.Trait, lctx oam.LoweringContext) (oam.LoweringResult, error) {
	part := oam.Component{Name: "app-other", Type: "configmap", Properties: map[string]any{"data": map[string]any{"a": "b"}}}
	if lctx.Component.Name == "app-side" {
		part = servicePart()
	}
	return oam.LoweringResult{Components: []oam.Component{part}}, nil
}

// A rule that shares one trait slice marks its emitted traits once: the Service
// from the config map's trait still finds the job.
func TestPartSelector_TraitSliceSharedWithAnEmittedPart(t *testing.T) {
	tr := partsTransformer(apiPart(oam.Trait{Type: "bundle"}))
	tr.RegisterTraitLowering(sharedSliceLowering{})
	tr.RegisterTraitLowering(sideServiceLowering{})
	selectors, pods := selectorsAndPods(t, appObjects(t, tr, oam.Component{Name: "app", Type: "parts"}))
	wantSelects(t, selectors, pods, "app-batch", "app-api")
}

// A Service a trait rule emits takes the workload of a trait that rule emits, not
// the part its own trait is on. A workload the rule emits itself comes first.
func TestPartSelector_ServiceBesideTheWorkloadOfAnEmittedTrait(t *testing.T) {
	direct := oam.Component{Name: "app-batch", Type: "deployment", Properties: rawDeploymentProps("app-batch", "ghcr.io/org/batch:v1")}
	nested := oam.Component{Name: "app-worker", Type: "deployment", Properties: rawDeploymentProps("app-worker", "ghcr.io/org/worker:v1")}
	for name, c := range map[string]struct {
		parts []oam.Component
		want  string
	}{
		"only the emitted trait's": {[]oam.Component{servicePart()}, "app-worker"},
		"the rule's own first":     {[]oam.Component{servicePart(), direct}, "app-batch"},
	} {
		t.Run(name, func(t *testing.T) {
			tr := partsTransformer(apiPart(oam.Trait{Type: "bundle"}))
			tr.RegisterTraitLowering(emitLowering{name: "bundle", parts: c.parts, traits: []oam.Trait{{Type: "first-hop"}}})
			tr.RegisterTraitLowering(emitLowering{name: "first-hop", parts: []oam.Component{nested}})
			selectors, pods := selectorsAndPods(t, appObjects(t, tr, oam.Component{Name: "app", Type: "parts"}))
			wantSelects(t, selectors, pods, c.want, "app-api")
		})
	}
}

// A rule keeps the input's name for the workload and names a Service beside it.
// A trait on the workload makes pods too: the Service selects the workload.
func TestPartSelector_ServiceBesideThePartThatKeptTheName(t *testing.T) {
	workload := oam.Component{Name: "app", Type: "deployment", Properties: rawDeploymentProps("app", "ghcr.io/org/api:v1"),
		Traits: []oam.Trait{{Type: "backup-lowered"}}}
	tr := partsTransformer(workload, servicePart())
	selectors, pods := selectorsAndPods(t, appObjects(t, tr, oam.Component{Name: "app", Type: "parts"}))
	wantSelects(t, selectors, pods, "app", "app-backup")
}

// A part that a later rule lowers under its own name stays beside the Service
// that was emitted with it.
func TestPartSelector_ServiceBesideALoweredPart(t *testing.T) {
	web := oam.Component{Name: "app-web", Type: "webservice", Properties: map[string]any{"image": "ghcr.io/org/web:v1", "port": 8080},
		Traits: []oam.Trait{{Type: "backup-lowered"}}}
	tr := partsTransformer(web, servicePart())
	selectors, pods := selectorsAndPods(t, appObjects(t, tr, oam.Component{Name: "app", Type: "parts"}))
	wantSelects(t, selectors, pods, "app-web", "app-backup")
}

// typedLowering is a component lowering rule of the type typ that emits parts.
type typedLowering struct {
	typ   string
	parts []oam.Component
}

func (l typedLowering) ComponentType() string { return l.typ }

func (l typedLowering) LowerComponent(_ *oam.Component, _ oam.LoweringContext) (oam.LoweringResult, error) {
	return oam.LoweringResult{Components: slices.Clone(l.parts)}, nil
}

// A part that a later rule renames, or splits under new names, stays beside the
// Service that was emitted with it.
func TestPartSelector_ServiceBesideARenamedPart(t *testing.T) {
	job := oam.Component{Name: "app-backup-run", Type: "cronjob", Properties: rawCronjobProps("ghcr.io/org/backup:v1", map[string]any{"restartPolicy": "OnFailure"})}
	other := oam.Component{Name: "app-backup-config", Type: "configmap", Properties: map[string]any{"data": map[string]any{"a": "b"}}}
	for name, into := range map[string][]oam.Component{"renamed": {job}, "split": {job, other}} {
		t.Run(name, func(t *testing.T) {
			tr := partsTransformer(apiPart(oam.Trait{Type: "job-lowered"}))
			tr.RegisterTraitLowering(emitLowering{name: "job-lowered", parts: []oam.Component{{Name: "app-backup", Type: "later"}, servicePart()}})
			tr.RegisterComponentLowering(typedLowering{typ: "later", parts: into})
			selectors, pods := selectorsAndPods(t, appObjects(t, tr, oam.Component{Name: "app", Type: "parts"}))
			wantSelects(t, selectors, pods, "app-backup-run", "app-api")
		})
	}
}

// What one trait rule made is no part of what another made.
func TestPartSelector_ServiceOfOneTraitBesideTheJobOfAnother(t *testing.T) {
	tr := partsTransformer(apiPart(oam.Trait{Type: "expose-lowered"}, oam.Trait{Type: "backup-lowered"}))
	tr.RegisterTraitLowering(emitLowering{name: "expose-lowered", parts: []oam.Component{servicePart()}})
	selectors, pods := selectorsAndPods(t, appObjects(t, tr, oam.Component{Name: "app", Type: "parts"}))
	wantSelects(t, selectors, pods, "app-api", "app-backup")
}

// Nor where the search goes on past the trait's own emission: to the split its
// part came out of, or to the trait rule that made the part.
func TestPartSelector_TwoTraitsOfASplitPart(t *testing.T) {
	expose, backup := oam.Trait{Type: "expose-lowered"}, oam.Trait{Type: "backup-lowered"}
	config := oam.Component{Name: "app-config", Type: "configmap", Properties: map[string]any{"data": map[string]any{"a": "b"}}}
	backedUp := config
	backedUp.Traits = []oam.Trait{backup}
	made := apiPart()
	made.Traits = []oam.Trait{expose, backup}
	cases := []struct {
		name  string
		parts []oam.Component
	}{
		{"a config map beside", []oam.Component{apiPart(expose, backup), config}},
		{"the backup on the other part", []oam.Component{apiPart(expose), backedUp}},
		{"both traits on a trait-made part", []oam.Component{config, {Name: "app-seed", Type: "configmap", Properties: config.Properties, Traits: []oam.Trait{{Type: "api-lowered"}}}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tr := partsTransformer(c.parts...)
			tr.RegisterTraitLowering(emitLowering{name: "expose-lowered", parts: []oam.Component{servicePart()}})
			tr.RegisterTraitLowering(emitLowering{name: "api-lowered", parts: []oam.Component{made}})
			selectors, pods := selectorsAndPods(t, appObjects(t, tr, oam.Component{Name: "app", Type: "parts"}))
			wantSelects(t, selectors, pods, "app-api", "app-backup")
		})
	}
}

// An object a trait emits takes the part the trait is on, whatever sits beside
// that part. On a part that runs no pods the search goes on outwards.
func TestPartSelector_TraitOnAnAuthoredPart(t *testing.T) {
	expose := oam.Trait{Type: "expose-lowered"}
	config := oam.Component{Name: "app-config", Type: "configmap", Properties: map[string]any{"data": map[string]any{"a": "b"}}, Traits: []oam.Trait{expose}}
	cases := []struct {
		name    string
		parts   []oam.Component
		refused bool
	}{
		{"a second workload beside", []oam.Component{apiPart(expose), dbPart()}, false},
		{"a Helm release beside", []oam.Component{apiPart(expose), helmPart()}, false},
		{"on a part without pods, one workload beside", []oam.Component{config, apiPart()}, false},
		{"on a part without pods, two workloads beside", []oam.Component{config, apiPart(), dbPart()}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tr := partsTransformer(c.parts...)
			tr.RegisterTraitLowering(emitLowering{name: "expose-lowered", parts: []oam.Component{servicePart()}})
			app := oam.Component{Name: "app", Type: "parts"}
			if c.refused {
				_, err := tr.Transform(&oam.Application{
					APIVersion: oam.SupportedAPIVersion,
					Kind:       "Application",
					Metadata:   oam.Metadata{Name: "pkg", Namespace: "default"},
					Spec:       oam.ApplicationSpec{Components: []oam.Component{app}},
				}, oam.TransformContext{})
				if err == nil || !strings.Contains(err.Error(), "more than one part") {
					t.Fatalf("error = %v, want both workloads named", err)
				}
				return
			}
			want := map[string]string{"gokure.dev/application": "pkg", "gokure.dev/component": "app", "gokure.dev/part": "app-api"}
			for _, o := range appObjects(t, tr, app) {
				if svc, ok := o.(*corev1.Service); ok {
					if !maps.Equal(svc.Spec.Selector, want) {
						t.Errorf("selector = %v, want %v", svc.Spec.Selector, want)
					}
					return
				}
			}
			t.Fatal("no Service generated")
		})
	}
}

// A trait on a part a trait made takes that part where its own output holds no
// pods, also when what was emitted beside the part may run pods.
func TestPartSelector_TraitOnATraitMadePart(t *testing.T) {
	worker := oam.Component{Name: "app-worker", Type: "deployment", Properties: rawDeploymentProps("app-worker", "ghcr.io/org/worker:v1"), Traits: []oam.Trait{{Type: "expose-lowered"}}}
	for name, beside := range map[string]oam.Component{"a Helm release beside": helmPart(), "a second workload beside": dbPart()} {
		t.Run(name, func(t *testing.T) {
			tr := partsTransformer(apiPart(oam.Trait{Type: "bundle-lowered"}))
			tr.RegisterTraitLowering(emitLowering{name: "expose-lowered", parts: []oam.Component{servicePart()}})
			tr.RegisterTraitLowering(emitLowering{name: "bundle-lowered", parts: []oam.Component{worker, beside}})
			selectors, pods := selectorsAndPods(t, appObjects(t, tr, oam.Component{Name: "app", Type: "parts"}))
			wantSelects(t, selectors, pods, "app-worker", "app-api")
		})
	}
}

// A Service and a Job that one trait rule emits together find each other.
func TestPartSelector_ServiceAndJobOfOneTrait(t *testing.T) {
	job := oam.Component{Name: "app-batch", Type: "cronjob", Properties: rawCronjobProps("ghcr.io/org/batch:v1", map[string]any{"restartPolicy": "OnFailure"})}
	tr := partsTransformer(apiPart(oam.Trait{Type: "batch-lowered"}))
	tr.RegisterTraitLowering(emitLowering{name: "batch-lowered", parts: []oam.Component{job, servicePart()}})
	selectors, pods := selectorsAndPods(t, appObjects(t, tr, oam.Component{Name: "app", Type: "parts"}))
	wantSelects(t, selectors, pods, "app-batch", "app-api")
}

func TestPartSelector_TraitMadePodIsNotSelected(t *testing.T) {
	tr := disruptionTransformer()
	tr.RegisterTraitLowering(backupLowering{})
	comp := disruptionComponent("app", "webservice",
		oam.Trait{Type: "backup-lowered"},
		disruptionTrait(map[string]any{"minAvailable": 1}))
	comp.Properties["port"] = 8080

	selectors, pods := selectorsAndPods(t, appObjects(t, tr, comp))
	if len(selectors) != 2 {
		t.Fatalf("selectors = %v, want the Service and the budget", selectors)
	}
	wantSelects(t, selectors, pods, "app", "app-backup")
}
