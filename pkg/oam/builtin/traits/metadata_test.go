package traits_test

import (
	"encoding/json"
	stderrors "errors"
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/registry"
)

// The metadata trait stamps the labels and annotations an author chose on the
// objects its component generates, and on the pod template of the typed
// workloads (go-kure/launcher#1912). These tests run the whole transformer with
// every built-in registered, because the checks that refuse a reserved key or a
// foreign component label sit in the ownership wrapper, which wraps the trait's
// decorator last.

const mdImage = "ghcr.io/org/app:v1"

func metadataTrait(props map[string]any) oam.Trait {
	return oam.Trait{Type: "metadata", Properties: props}
}

// mdGenerate transforms comps under ctx and returns every object the bundle's
// applications generate, or the first error from the transform or a Generate.
func mdGenerate(t *testing.T, ctx oam.TransformContext, comps ...oam.Component) ([]client.Object, error) {
	t.Helper()
	if ctx.Namespace == "" {
		ctx.Namespace = "default"
	}
	app := &oam.Application{
		APIVersion: oam.SupportedAPIVersion,
		Kind:       "Application",
		Metadata:   oam.Metadata{Name: "pkg", Namespace: "default"},
		Spec:       oam.ApplicationSpec{Components: comps},
	}
	cluster, err := disruptionTransformer().Transform(app, ctx)
	if err != nil {
		return nil, err
	}
	apps, err := oam.GenerateApplications(cluster)
	if err != nil {
		return nil, err
	}
	var out []client.Object
	for _, a := range apps {
		for _, p := range a.Objects {
			out = append(out, *p)
		}
	}
	return out, nil
}

func mdWebservice(trs ...oam.Trait) oam.Component {
	return oam.Component{Name: "web", Type: "webservice", Properties: map[string]any{"image": mdImage, "port": 8080}, Traits: trs}
}

func mdDeployment(trs ...oam.Trait) oam.Component {
	return oam.Component{Name: "web", Type: "deployment", Properties: rawDeploymentProps("web", mdImage), Traits: trs}
}

func mdFind[T client.Object](objs []client.Object) []T {
	var out []T
	for _, o := range objs {
		if v, ok := o.(T); ok {
			out = append(out, v)
		}
	}
	return out
}

func mdOnly[T client.Object](t *testing.T, objs []client.Object) T {
	t.Helper()
	got := mdFind[T](objs)
	if len(got) != 1 {
		t.Fatalf("generated %d objects of the wanted type, want 1", len(got))
	}
	return got[0]
}

func strMap(m map[string]string) map[string]any {
	out := map[string]any{}
	for k, v := range m {
		out[k] = v
	}
	return out
}

// TestMetadata_StampsEveryObjectOfTheComponent: the labels and annotations land
// on the object metadata of every object the component generates, and each
// object has a map of its own.
func TestMetadata_StampsEveryObjectOfTheComponent(t *testing.T) {
	objs, err := mdGenerate(t, oam.TransformContext{}, mdWebservice(metadataTrait(map[string]any{
		"labels":      strMap(map[string]string{"team": "a"}),
		"annotations": strMap(map[string]string{"example.com/owner": "x"}),
	})))
	if err != nil {
		t.Fatalf("transform: %v", err)
	}
	svc := mdOnly[*corev1.Service](t, objs)
	dep := mdOnly[*appsv1.Deployment](t, objs)
	for _, o := range []client.Object{svc, dep} {
		if o.GetLabels()["team"] != "a" || o.GetAnnotations()["example.com/owner"] != "x" {
			t.Errorf("%T %q: labels %v annotations %v, want team=a and example.com/owner=x", o, o.GetName(), o.GetLabels(), o.GetAnnotations())
		}
	}
	if _, onPods := dep.Spec.Template.Labels["team"]; onPods {
		t.Errorf("pod template labels %v carry the object label; only podMetadata reaches the pod template", dep.Spec.Template.Labels)
	}
	svc.Labels["only-on-service"] = "1"
	if _, shared := dep.Labels["only-on-service"]; shared {
		t.Error("the Service and the Deployment share one label map")
	}
}

// TestMetadata_StampsAnUnstructuredObject: an object passed through as raw
// output has object metadata too, which a pod-spec trait never reaches.
func TestMetadata_StampsAnUnstructuredObject(t *testing.T) {
	comp := oam.Component{Name: "raw", Type: "passthrough", Properties: map[string]any{"object": map[string]any{
		"apiVersion": "example.com/v1", "kind": "Widget", "metadata": map[string]any{"name": "w"},
	}}, Traits: []oam.Trait{metadataTrait(map[string]any{"labels": strMap(map[string]string{"team": "a"})})}}
	objs, err := mdGenerate(t, oam.TransformContext{}, comp)
	if err != nil {
		t.Fatalf("transform: %v", err)
	}
	u := mdOnly[*unstructured.Unstructured](t, objs)
	if u.GetLabels()["team"] != "a" {
		t.Errorf("labels = %v, want team=a", u.GetLabels())
	}
}

// TestMetadata_PodMetadataReachesThePodTemplateOnly: podMetadata goes on the pod
// template of each typed workload kind and not on the object.
func TestMetadata_PodMetadataReachesThePodTemplateOnly(t *testing.T) {
	pod := map[string]any{"podMetadata": map[string]any{
		"labels":      strMap(map[string]string{"sidecar": "off"}),
		"annotations": strMap(map[string]string{"example.com/scrape": "true"}),
	}}
	cases := map[string]oam.Component{
		"deployment":  mdDeployment(metadataTrait(pod)),
		"statefulset": {Name: "web", Type: "statefulset", Properties: rawStatefulsetProps("web", mdImage), Traits: []oam.Trait{metadataTrait(pod)}},
		"daemonset":   {Name: "web", Type: "daemonset", Properties: rawDaemonsetProps("web", mdImage), Traits: []oam.Trait{metadataTrait(pod)}},
		"job":         {Name: "web", Type: "job", Properties: rawJobProps(mdImage), Traits: []oam.Trait{metadataTrait(pod)}},
		"cronjob":     {Name: "web", Type: "cronjob", Properties: rawCronjobProps(mdImage, nil), Traits: []oam.Trait{metadataTrait(pod)}},
	}
	for name, comp := range cases {
		t.Run(name, func(t *testing.T) {
			objs, err := mdGenerate(t, oam.TransformContext{}, comp)
			if err != nil {
				t.Fatalf("transform: %v", err)
			}
			var tmpl metav1.ObjectMeta
			var obj client.Object
			switch name {
			case "deployment":
				d := mdOnly[*appsv1.Deployment](t, objs)
				tmpl, obj = d.Spec.Template.ObjectMeta, d
			case "statefulset":
				s := mdOnly[*appsv1.StatefulSet](t, objs)
				tmpl, obj = s.Spec.Template.ObjectMeta, s
			case "daemonset":
				s := mdOnly[*appsv1.DaemonSet](t, objs)
				tmpl, obj = s.Spec.Template.ObjectMeta, s
			case "job":
				j := mdOnly[*batchv1.Job](t, objs)
				tmpl, obj = j.Spec.Template.ObjectMeta, j
			case "cronjob":
				c := mdOnly[*batchv1.CronJob](t, objs)
				tmpl, obj = c.Spec.JobTemplate.Spec.Template.ObjectMeta, c
			}
			if tmpl.Labels["sidecar"] != "off" || tmpl.Annotations["example.com/scrape"] != "true" {
				t.Errorf("pod template labels %v annotations %v, want the podMetadata", tmpl.Labels, tmpl.Annotations)
			}
			if _, on := obj.GetLabels()["sidecar"]; on {
				t.Errorf("object labels %v carry a pod label", obj.GetLabels())
			}
		})
	}
}

// TestMetadata_PodMetadataWithoutATypedWorkloadIsRefused: a property that would
// apply to nothing is an error, and object metadata alone still works there.
func TestMetadata_PodMetadataWithoutATypedWorkloadIsRefused(t *testing.T) {
	cm := func(props map[string]any) oam.Component {
		return oam.Component{Name: "cfg", Type: "configmap", Properties: map[string]any{"data": map[string]any{"k": "v"}}, Traits: []oam.Trait{metadataTrait(props)}}
	}
	_, err := mdGenerate(t, oam.TransformContext{}, cm(map[string]any{"podMetadata": map[string]any{"labels": strMap(map[string]string{"a": "b"})}}))
	wantRefused(t, err, "metadata", `component "cfg"`, "podMetadata")
	objs, err := mdGenerate(t, oam.TransformContext{}, cm(map[string]any{"labels": strMap(map[string]string{"a": "b"})}))
	if err != nil {
		t.Fatalf("object labels alone on a component with no workload: %v", err)
	}
	if got := mdOnly[*corev1.ConfigMap](t, objs).Labels["a"]; got != "b" {
		t.Errorf("label a = %q, want b", got)
	}
}

// TestMetadata_ReservedKeysAreRefusedByTheOwnershipCheck: a key or prefix the
// consumer reserves is refused at generation on the object's metadata and on the
// pod template, with the existing refusal type. Controls: the same document
// builds without the list, and an unreserved key builds under it.
func TestMetadata_ReservedKeysAreRefusedByTheOwnershipCheck(t *testing.T) {
	reserved := oam.TransformContext{ReservedMetadataKeys: []string{"platform.example/owner", "reserved.example/"}}
	cases := []struct {
		name       string
		props      map[string]any
		key        string
		annotation bool
		holder     oam.ReservedKeyHolder
	}{
		{"object label, exact", map[string]any{"labels": strMap(map[string]string{"platform.example/owner": "x"})}, "platform.example/owner", false, oam.ReservedKeyInObjectMetadata},
		{"object annotation, prefix", map[string]any{"annotations": strMap(map[string]string{"reserved.example/any": "x"})}, "reserved.example/any", true, oam.ReservedKeyInObjectMetadata},
		{"pod label, exact", map[string]any{"podMetadata": map[string]any{"labels": strMap(map[string]string{"platform.example/owner": "x"})}}, "platform.example/owner", false, oam.ReservedKeyInPodTemplate},
		{"pod annotation, prefix", map[string]any{"podMetadata": map[string]any{"annotations": strMap(map[string]string{"reserved.example/any": "x"})}}, "reserved.example/any", true, oam.ReservedKeyInPodTemplate},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := mdGenerate(t, reserved, mdDeployment(metadataTrait(tc.props)))
			if !stderrors.Is(err, oam.ErrReservedMetadataKey) {
				t.Fatalf("err = %v, want ErrReservedMetadataKey", err)
			}
			var re *oam.ReservedMetadataKeyError
			if !stderrors.As(err, &re) {
				t.Fatalf("err %v is no *ReservedMetadataKeyError", err)
			}
			if re.Key != tc.key || re.Annotation != tc.annotation || re.Holder != tc.holder || re.Component != "web" {
				t.Errorf("refusal = %+v, want key %q annotation %v holder %q component web", re, tc.key, tc.annotation, tc.holder)
			}
			// Control: no reserved list, the same document builds.
			if _, err := mdGenerate(t, oam.TransformContext{}, mdDeployment(metadataTrait(tc.props))); err != nil {
				t.Errorf("without the reserved list: %v", err)
			}
		})
	}
	t.Run("an unreserved key builds under the list", func(t *testing.T) {
		if _, err := mdGenerate(t, reserved, mdDeployment(metadataTrait(map[string]any{"labels": strMap(map[string]string{"team": "a"})}))); err != nil {
			t.Fatalf("unreserved key: %v", err)
		}
	})
	t.Run("a platform annotation pair is not borrowed", func(t *testing.T) {
		ctx := oam.TransformContext{Capabilities: exposeCapability(), ReservedMetadataKeys: reservedIngressPrefixes}
		comp := mdWebservice(exposeEveryAnnotation(nil), metadataTrait(map[string]any{
			"annotations": strMap(map[string]string{kClusterIssuer: "letsencrypt-prod"}),
		}))
		_, err := mdGenerate(t, ctx, comp)
		if !stderrors.Is(err, oam.ErrReservedMetadataKey) {
			t.Fatalf("err = %v, want ErrReservedMetadataKey for the stamped pair on the component's own objects", err)
		}
	})
}

// TestMetadata_ComponentLabel: the component label key with another value is
// refused by the ownership check, with its own value it is a no-op, and `app` is
// refused whatever its value, because the ownership check exempts that key.
func TestMetadata_ComponentLabel(t *testing.T) {
	ctx := oam.TransformContext{ComponentLabelKey: "example.com/component"}
	_, err := mdGenerate(t, ctx, mdDeployment(metadataTrait(map[string]any{"labels": strMap(map[string]string{"example.com/component": "other"})})))
	var cl *oam.ComponentLabelError
	if !stderrors.As(err, &cl) {
		t.Fatalf("foreign component label value: err = %v, want *ComponentLabelError", err)
	}
	if _, err := mdGenerate(t, ctx, mdDeployment(metadataTrait(map[string]any{"labels": strMap(map[string]string{"example.com/component": "web"})}))); err != nil {
		t.Errorf("the component's own value: %v", err)
	}
	for _, value := range []string{"web", "other"} {
		_, err := mdGenerate(t, ctx, mdDeployment(metadataTrait(map[string]any{"labels": strMap(map[string]string{"app": value})})))
		wantRefused(t, err, "metadata", `"app"`)
		_, err = mdGenerate(t, ctx, mdDeployment(metadataTrait(map[string]any{"podMetadata": map[string]any{"labels": strMap(map[string]string{"app": value})}})))
		wantRefused(t, err, "metadata", `"app"`)
	}
}

// mdStripMetadata returns obj as JSON with the metadata the trait writes
// removed: the object's labels and annotations and the pod template's metadata.
func mdStripMetadata(t *testing.T, obj client.Object) string {
	t.Helper()
	raw, err := json.Marshal(obj)
	if err != nil {
		t.Fatalf("marshal %T: %v", obj, err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if meta, ok := m["metadata"].(map[string]any); ok {
		delete(meta, "labels")
		delete(meta, "annotations")
	}
	if spec, ok := m["spec"].(map[string]any); ok {
		if tmpl, ok := spec["template"].(map[string]any); ok {
			delete(tmpl, "metadata")
		}
	}
	out, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

// TestMetadata_ChangesNothingButMetadata: with the trait on, every object of a
// component with a Service, a PodDisruptionBudget and the synthesized
// NetworkPolicies is the same as without it, apart from the object's labels and
// annotations and the pod template's metadata, so no selector moves.
func TestMetadata_ChangesNothingButMetadata(t *testing.T) {
	stamp := metadataTrait(map[string]any{
		"labels":      strMap(map[string]string{"tier": "frontend"}),
		"annotations": strMap(map[string]string{"example.com/owner": "x"}),
		"podMetadata": map[string]any{"labels": strMap(map[string]string{"tier": "frontend"})},
	})
	disruption := disruptionTrait(map[string]any{"minAvailable": 1})
	render := func(trs ...oam.Trait) map[string]string {
		objs, err := mdGenerate(t, oam.TransformContext{}, mdWebservice(trs...))
		if err != nil {
			t.Fatalf("transform: %v", err)
		}
		out := map[string]string{}
		for _, o := range objs {
			out[o.GetObjectKind().GroupVersionKind().Kind+"/"+o.GetName()+"/"+string(rune('a'+len(out)))] = mdStripMetadata(t, o)
		}
		return out
	}
	without := render(disruption)
	with := render(disruption, stamp)
	if len(without) == 0 || len(without) != len(with) {
		t.Fatalf("%d objects without the trait, %d with it", len(without), len(with))
	}
	for k, want := range without {
		if with[k] != want {
			t.Errorf("object %s differs beyond its metadata:\n without: %s\n with:    %s", k, want, with[k])
		}
	}
	objs, err := mdGenerate(t, oam.TransformContext{}, mdWebservice(disruption, stamp))
	if err != nil {
		t.Fatal(err)
	}
	dep := mdOnly[*appsv1.Deployment](t, objs)
	if dep.Spec.Template.Labels["tier"] != "frontend" {
		t.Errorf("pod template labels %v, want tier=frontend", dep.Spec.Template.Labels)
	}
	if _, inSelector := dep.Spec.Selector.MatchLabels["tier"]; inSelector {
		t.Errorf("selector %v carries the stamped label", dep.Spec.Selector.MatchLabels)
	}
}

// TestMetadata_SelectorStillMatchesTheTemplate: a stamped pod label that would
// take the pod template out of the workload's own selector is refused.
func TestMetadata_SelectorStillMatchesTheTemplate(t *testing.T) {
	comp := oam.Component{Name: "web", Type: "deployment", Properties: rawDeploymentProps("web", mdImage, map[string]any{
		"selector": map[string]any{"matchExpressions": []any{
			map[string]any{"key": "tier", "operator": "NotIn", "values": []any{"frontend"}},
		}},
	}), Traits: []oam.Trait{metadataTrait(map[string]any{"podMetadata": map[string]any{"labels": strMap(map[string]string{"tier": "frontend"})}})}}
	_, err := mdGenerate(t, oam.TransformContext{}, comp)
	wantRefused(t, err, "metadata", `Deployment "web"`, "selector")
}

// TestMetadata_ClashWithAKeyAlreadySet: the same value is a no-op, another value
// is refused, whoever set the key: the component's own kind or another trait.
func TestMetadata_ClashWithAKeyAlreadySet(t *testing.T) {
	podTier := func(v string) oam.Trait {
		return metadataTrait(map[string]any{"podMetadata": map[string]any{"labels": strMap(map[string]string{"tier": v})}})
	}
	objLabel := func(k, v string) oam.Trait {
		return metadataTrait(map[string]any{"labels": strMap(map[string]string{k: v})})
	}
	t.Run("a label the kind sets on its object", func(t *testing.T) {
		// A webservice labels its Deployment with app=<component>; `app` itself is
		// refused earlier, so the clash is exercised through a second trait.
		if _, err := mdGenerate(t, oam.TransformContext{}, mdDeployment(objLabel("k", "v"), objLabel("k", "v"))); err != nil {
			t.Fatalf("same value twice: %v", err)
		}
		_, err := mdGenerate(t, oam.TransformContext{}, mdDeployment(objLabel("k", "v"), objLabel("k", "w")))
		wantRefused(t, err, "metadata", `"k"`)
	})
	t.Run("a pod label two traits set", func(t *testing.T) {
		if _, err := mdGenerate(t, oam.TransformContext{}, mdDeployment(podTier("a"), podTier("a"))); err != nil {
			t.Fatalf("same value twice: %v", err)
		}
		for _, order := range [][2]string{{"a", "b"}, {"b", "a"}} {
			_, err := mdGenerate(t, oam.TransformContext{}, mdDeployment(podTier(order[0]), podTier(order[1])))
			wantRefused(t, err, "metadata", `"tier"`)
		}
	})
	t.Run("a pod label the component set", func(t *testing.T) {
		comp := oam.Component{Name: "web", Type: "deployment", Properties: rawDeploymentProps("web", mdImage, map[string]any{
			"template": map[string]any{"metadata": map[string]any{"labels": map[string]any{"tier": "a"}}},
		}), Traits: []oam.Trait{podTier("b")}}
		_, err := mdGenerate(t, oam.TransformContext{}, comp)
		wantRefused(t, err, "metadata", `"tier"`)
		comp.Traits = []oam.Trait{podTier("a")}
		if _, err := mdGenerate(t, oam.TransformContext{}, comp); err != nil {
			t.Errorf("the component's own value: %v", err)
		}
	})
}

// TestMetadata_RefusesWhatTheAPIServerRefuses: the property checks the kinds'
// `labels`, `annotations` and `podMetadata` make.
func TestMetadata_RefusesWhatTheAPIServerRefuses(t *testing.T) {
	cases := map[string]struct {
		props map[string]any
		want  []string
	}{
		"label key":        {map[string]any{"labels": map[string]any{"bad key!": "v"}}, []string{"labels", "bad key!"}},
		"label value":      {map[string]any{"labels": map[string]any{"k": "bad value!"}}, []string{"labels", "bad value!"}},
		"annotation key":   {map[string]any{"annotations": map[string]any{"bad key!": "v"}}, []string{"annotations", "bad key!"}},
		"annotation size":  {map[string]any{"annotations": map[string]any{"k": strings.Repeat("x", 300*1024)}}, []string{"annotations", "limit"}},
		"non-string value": {map[string]any{"labels": map[string]any{"k": 1}}, []string{"labels", "string"}},
		"pod label key":    {map[string]any{"podMetadata": map[string]any{"labels": map[string]any{"bad key!": "v"}}}, []string{"podMetadata.labels", "bad key!"}},
		"pod extra key":    {map[string]any{"podMetadata": map[string]any{"selector": map[string]any{}}}, []string{"podMetadata.selector"}},
		"unknown property": {map[string]any{"selector": map[string]any{}}, []string{"metadata", `"selector"`}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := mdGenerate(t, oam.TransformContext{}, mdDeployment(metadataTrait(tc.props)))
			wantRefused(t, err, tc.want...)
		})
	}
	t.Run("null entries read as absent", func(t *testing.T) {
		props := map[string]any{"labels": map[string]any{"k": nil}, "annotations": nil, "podMetadata": nil}
		if _, err := mdGenerate(t, oam.TransformContext{}, mdDeployment(metadataTrait(props))); err != nil {
			t.Fatalf("null entries: %v", err)
		}
	})
	t.Run("the engine-owned scope is let through", func(t *testing.T) {
		if _, err := mdGenerate(t, oam.TransformContext{}, mdDeployment(metadataTrait(map[string]any{"scope": "x", "labels": strMap(map[string]string{"k": "v"})}))); err != nil {
			t.Fatalf("scope: %v", err)
		}
	})
}

// podLabeledConfig is a component config that runs pods and reports the labels
// of its pod template (the interface a sibling group reads).
type podLabeledConfig struct {
	stubObjectsConfig
	labels map[string]string
}

func (p *podLabeledConfig) PodTemplateLabels() map[string]string { return p.labels }

// TestMetadata_PodTemplateLabelsIncludeTheStampedOnes: the decorator reports the
// pod template labels as they are after the trait, nil staying nil.
func TestMetadata_PodTemplateLabelsIncludeTheStampedOnes(t *testing.T) {
	h, ok := registry.TraitHandlers()["metadata"]
	if !ok {
		t.Fatal("no `metadata` trait handler registered")
	}
	apply := func(inner stack.ApplicationConfig) stack.ApplicationConfig {
		app := &stack.Application{Name: "web", Config: inner}
		trait := metadataTrait(map[string]any{"podMetadata": map[string]any{"labels": strMap(map[string]string{"tier": "frontend"})}})
		if err := h.Apply(&trait, app, &stack.Bundle{}); err != nil {
			t.Fatalf("Apply: %v", err)
		}
		return app.Config
	}
	dep := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "web"}}
	got := apply(&podLabeledConfig{stubObjectsConfig{objects: []client.Object{dep}}, map[string]string{"app": "web"}})
	labeler, ok := got.(interface{ PodTemplateLabels() map[string]string })
	if !ok {
		t.Fatalf("%T does not report pod template labels", got)
	}
	if l := labeler.PodTemplateLabels(); l["app"] != "web" || l["tier"] != "frontend" || len(l) != 2 {
		t.Errorf("PodTemplateLabels = %v, want app=web and tier=frontend", l)
	}
	none := apply(&stubObjectsConfig{objects: []client.Object{dep}})
	if l := none.(interface{ PodTemplateLabels() map[string]string }).PodTemplateLabels(); l != nil {
		t.Errorf("a config that runs no pods reports %v, want nil", l)
	}
}

// TestMetadata_RoleComponentsStampEveryMember: on a webservice and a worker the
// rule forwards the trait to every member, so the Deployment, the Service and the
// ServiceAccount carry the labels and annotations; podMetadata reaches the
// Deployment's pod template and nothing else, and no member that runs no pods
// refuses it.
func TestMetadata_RoleComponentsStampEveryMember(t *testing.T) {
	trait := metadataTrait(map[string]any{
		"labels":      strMap(map[string]string{"team": "a"}),
		"annotations": strMap(map[string]string{"example.com/owner": "x"}),
		"podMetadata": map[string]any{"labels": strMap(map[string]string{"sidecar": "off"})},
	})
	worker := oam.Component{Name: "web", Type: "worker", Properties: map[string]any{"image": mdImage}, Traits: []oam.Trait{trait}}
	for name, comp := range map[string]oam.Component{"webservice": mdWebservice(trait), "worker": worker} {
		t.Run(name, func(t *testing.T) {
			objs, err := mdGenerate(t, oam.TransformContext{}, comp)
			if err != nil {
				t.Fatalf("transform: %v", err)
			}
			dep := mdOnly[*appsv1.Deployment](t, objs)
			sa := mdOnly[*corev1.ServiceAccount](t, objs)
			members := []client.Object{dep, sa}
			if name == "webservice" {
				members = append(members, mdOnly[*corev1.Service](t, objs))
			}
			for _, o := range members {
				if o.GetLabels()["team"] != "a" || o.GetAnnotations()["example.com/owner"] != "x" {
					t.Errorf("%T %q: labels %v annotations %v, want team=a and example.com/owner=x", o, o.GetName(), o.GetLabels(), o.GetAnnotations())
				}
				if _, onObject := o.GetLabels()["sidecar"]; onObject {
					t.Errorf("%T %q carries the pod label on its own metadata: %v", o, o.GetName(), o.GetLabels())
				}
			}
			if dep.Spec.Template.Labels["sidecar"] != "off" {
				t.Errorf("pod template labels %v, want sidecar=off", dep.Spec.Template.Labels)
			}
		})
	}
}

// TestMetadata_StampsTheMembersOfAListEnvelope: Flux applies the members of an
// unstructured list, not the envelope, so the labels and annotations reach every
// member, nested lists included, and the envelope beside them.
func TestMetadata_StampsTheMembersOfAListEnvelope(t *testing.T) {
	h, ok := registry.TraitHandlers()["metadata"]
	if !ok {
		t.Fatal("no `metadata` trait handler registered")
	}
	member := func(name string) map[string]any {
		return map[string]any{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": name}}
	}
	inner := map[string]any{"apiVersion": "v1", "kind": "List", "items": []any{member("deep")}}
	envelope := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1", "kind": "List", "items": []any{member("shallow"), inner},
	}}
	app := &stack.Application{Name: "web", Config: &stubObjectsConfig{objects: []client.Object{envelope}}}
	trait := metadataTrait(map[string]any{"labels": strMap(map[string]string{"team": "a"}), "annotations": strMap(map[string]string{"example.com/owner": "x"})})
	if err := h.Apply(&trait, app, &stack.Bundle{}); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if _, err := app.Config.Generate(app); err != nil {
		t.Fatalf("Generate: %v", err)
	}
	for _, m := range oam.AppliedSelfAndMembers(envelope) {
		if m.GetLabels()["team"] != "a" || m.GetAnnotations()["example.com/owner"] != "x" {
			t.Errorf("%q: labels %v annotations %v, want team=a and example.com/owner=x", m.GetName(), m.GetLabels(), m.GetAnnotations())
		}
	}
	if got := len(oam.AppliedSelfAndMembers(envelope)); got != 3 {
		t.Errorf("the envelope stands for %d objects with itself, want 3 (itself and two members)", got)
	}
}

// TestMetadata_JobWithItsOwnSelector: a Job whose selector is its own
// (manualSelector) is held to it like any workload; a Job with the generated
// selector has none to hold.
func TestMetadata_JobWithItsOwnSelector(t *testing.T) {
	pod := metadataTrait(map[string]any{"podMetadata": map[string]any{"labels": strMap(map[string]string{"tier": "frontend"})}})
	job := func(props map[string]any, trs ...oam.Trait) oam.Component {
		return oam.Component{Name: "web", Type: "job", Properties: props, Traits: trs}
	}
	manual := rawJobProps(mdImage, map[string]any{
		"manualSelector": true,
		"selector": map[string]any{"matchExpressions": []any{
			map[string]any{"key": "tier", "operator": "NotIn", "values": []any{"frontend"}},
		}},
	})
	_, err := mdGenerate(t, oam.TransformContext{}, job(manual, pod))
	wantRefused(t, err, "metadata", `Job "web"`, "selector")
	if _, err := mdGenerate(t, oam.TransformContext{}, job(rawJobProps(mdImage), pod)); err != nil {
		t.Errorf("a Job with the generated selector: %v", err)
	}
}

// TestMetadata_OCIComponent: the own source and the Kustomization of an oci
// component both carry the labels; podMetadata, which an oci component has no
// workload for, is refused and not ignored.
func TestMetadata_OCIComponent(t *testing.T) {
	oci := func(props map[string]any) oam.Component {
		return oam.Component{Name: "base", Type: "oci", Traits: []oam.Trait{metadataTrait(props)},
			Properties: map[string]any{"source": map[string]any{"url": "oci://registry.example.com/org/platform"}, "version": "1.4.0"}}
	}
	objs, err := mdGenerate(t, oam.TransformContext{}, oci(map[string]any{"labels": strMap(map[string]string{"team": "a"})}))
	if err != nil {
		t.Fatalf("transform: %v", err)
	}
	stamped := 0
	for _, o := range objs {
		if o.GetLabels()["team"] == "a" {
			stamped++
		}
	}
	if stamped < 2 {
		t.Errorf("%d objects carry the label, want the source and the Kustomization at least", stamped)
	}
	_, err = mdGenerate(t, oam.TransformContext{}, oci(map[string]any{"podMetadata": map[string]any{"labels": strMap(map[string]string{"a": "b"})}}))
	wantRefused(t, err, "metadata", `component "base"`, "podMetadata")
}

// freshConfigMapConfig builds a new ConfigMap on every Generate, as a launcher
// kind does, so an edit of one result cannot reach the next through the config.
type freshConfigMapConfig struct{}

func (freshConfigMapConfig) Generate(*stack.Application) ([]*client.Object, error) {
	var obj client.Object = &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "c"}}
	return []*client.Object{&obj}, nil
}

// TestMetadata_GenerateTwiceSharesNothing: two Generate calls on one config
// return objects that share no map (go-kure/launcher#1163).
func TestMetadata_GenerateTwiceSharesNothing(t *testing.T) {
	h, ok := registry.TraitHandlers()["metadata"]
	if !ok {
		t.Fatal("no `metadata` trait handler registered")
	}
	app := &stack.Application{Name: "web", Config: freshConfigMapConfig{}}
	trait := metadataTrait(map[string]any{"labels": strMap(map[string]string{"k": "v"}), "annotations": strMap(map[string]string{"a": "b"})})
	if err := h.Apply(&trait, app, &stack.Bundle{}); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	first, err := app.Config.Generate(app)
	if err != nil {
		t.Fatal(err)
	}
	(*first[0]).GetLabels()["k"] = "changed"
	(*first[0]).GetAnnotations()["a"] = "changed"
	second, err := app.Config.Generate(app)
	if err != nil {
		t.Fatal(err)
	}
	if (*second[0]).GetLabels()["k"] != "v" || (*second[0]).GetAnnotations()["a"] != "b" {
		t.Errorf("a later Generate sees the edit: labels %v annotations %v", (*second[0]).GetLabels(), (*second[0]).GetAnnotations())
	}
}
