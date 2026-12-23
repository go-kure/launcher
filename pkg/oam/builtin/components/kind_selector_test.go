package components_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

// selectorKindHandler is a handler of a kind whose selector launcher derives.
type selectorKindHandler interface {
	oam.ComponentHandler
	PropertySchema() map[string]oam.PropertySchema
}

func selectorKinds() map[string]selectorKindHandler {
	return map[string]selectorKindHandler{
		"deployment":  &components.DeploymentHandler{},
		"statefulset": &components.StatefulsetHandler{},
		"daemonset":   &components.DaemonsetHandler{},
		"replicaset":  &components.ReplicaSetHandler{},
	}
}

// generatedSelector builds the component and returns its config, the emitted
// selector and the emitted pod template labels.
func generatedSelector(t *testing.T, kind string, h selectorKindHandler, name string, props map[string]any) (stack.ApplicationConfig, *metav1.LabelSelector, map[string]string) {
	t.Helper()
	cfg, err := h.ToApplicationConfig(&oam.Component{Name: name, Type: kind, Properties: props}, coreKindNamespace)
	if err != nil {
		t.Fatalf("ToApplicationConfig: %v", err)
	}
	selector, labels := emittedSelector(t, cfg, name)
	return cfg, selector, labels
}

// emittedSelector generates cfg and returns the workload's selector and pod
// template labels.
func emittedSelector(t *testing.T, cfg stack.ApplicationConfig, name string) (*metav1.LabelSelector, map[string]string) {
	t.Helper()
	objects, err := cfg.Generate(stack.NewApplication(name, coreKindNamespace, cfg))
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if len(objects) != 1 {
		t.Fatalf("objects = %d, want one", len(objects))
	}
	switch o := (*objects[0]).(type) {
	case *appsv1.Deployment:
		return o.Spec.Selector, o.Spec.Template.Labels
	case *appsv1.StatefulSet:
		return o.Spec.Selector, o.Spec.Template.Labels
	case *appsv1.DaemonSet:
		return o.Spec.Selector, o.Spec.Template.Labels
	case *appsv1.ReplicaSet:
		return o.Spec.Selector, o.Spec.Template.Labels
	default:
		t.Fatalf("object = %T, want a workload", o)
		return nil, nil
	}
}

// configSelector is the selector the config itself holds.
func configSelector(t *testing.T, cfg stack.ApplicationConfig) *metav1.LabelSelector {
	t.Helper()
	switch c := cfg.(type) {
	case *components.DeploymentConfig:
		return c.Spec.Selector
	case *components.StatefulsetConfig:
		return c.Spec.Selector
	case *components.DaemonsetConfig:
		return c.Spec.Selector
	case *components.ReplicaSetConfig:
		return c.Spec.Selector
	default:
		t.Fatalf("config = %T, want a workload config", c)
		return nil
	}
}

// TestKindSelector_DerivedWhenUnauthored: with no selector, or a null one, each
// kind emits one over the component label it adds to the pod template, valued as
// that label is (shortened beyond 63 characters). The config keeps no selector
// of its own.
func TestKindSelector_DerivedWhenUnauthored(t *testing.T) {
	template := "template:\n  spec:\n" + htIndent(htPlainPod, "    ")
	for kind, h := range selectorKinds() {
		for _, name := range []string{"web", "web-" + strings.Repeat("a", 63)} {
			for form, doc := range map[string]string{"absent": template, "null": "selector: null\n" + template} {
				t.Run(kind+"/"+form+"/"+name, func(t *testing.T) {
					cfg, selector, labels := generatedSelector(t, kind, h, name, ptObject(t, doc))
					app := map[string]string{clComponentKey: oam.ComponentLabelValue(name)}
					if want := (&metav1.LabelSelector{MatchLabels: app}); !reflect.DeepEqual(selector, want) {
						t.Errorf("selector = %+v, want %+v", selector, want)
					}
					if !reflect.DeepEqual(labels, app) {
						t.Errorf("template labels = %v, want %v", labels, app)
					}
					if got := configSelector(t, cfg); got != nil {
						t.Errorf("config selector = %+v, want it left unset", got)
					}
				})
			}
		}
	}
}

// TestKindSelector_AuthoredIsEmittedUnchanged: an authored selector gains no
// component label and loses none of its own.
func TestKindSelector_AuthoredIsEmittedUnchanged(t *testing.T) {
	doc := "selector:\n  matchLabels:\n    tier: web\n  matchExpressions:\n    - key: track\n      operator: Exists\n" +
		"template:\n  metadata:\n    labels:\n      tier: web\n      track: stable\n  spec:\n" + htIndent(htPlainPod, "    ")
	want := &metav1.LabelSelector{
		MatchLabels:      map[string]string{"tier": "web"},
		MatchExpressions: []metav1.LabelSelectorRequirement{{Key: "track", Operator: metav1.LabelSelectorOpExists}},
	}
	for kind, h := range selectorKinds() {
		t.Run(kind, func(t *testing.T) {
			_, selector, _ := generatedSelector(t, kind, h, "web", ptObject(t, doc))
			if !reflect.DeepEqual(selector, want) {
				t.Errorf("selector = %+v, want %+v", selector, want)
			}
		})
	}
}

// TestKindSelector_ConfigBuiltInGo: a config built without a parse gets the
// same derived selector from Generate.
func TestKindSelector_ConfigBuiltInGo(t *testing.T) {
	template := corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{
		{Name: "app", Image: "registry.example/team/app:1.2.3"},
	}}}
	for kind, cfg := range map[string]stack.ApplicationConfig{
		"deployment":  &components.DeploymentConfig{Name: "web", Spec: appsv1.DeploymentSpec{Template: template}},
		"statefulset": &components.StatefulsetConfig{Name: "web", Spec: appsv1.StatefulSetSpec{Template: template}},
		"daemonset":   &components.DaemonsetConfig{Name: "web", Spec: appsv1.DaemonSetSpec{Template: template}},
		"replicaset":  &components.ReplicaSetConfig{Name: "web", Spec: appsv1.ReplicaSetSpec{Template: template}},
	} {
		t.Run(kind, func(t *testing.T) {
			selector, _ := emittedSelector(t, cfg, "web")
			if want := (&metav1.LabelSelector{MatchLabels: map[string]string{clComponentKey: "web"}}); !reflect.DeepEqual(selector, want) {
				t.Errorf("selector = %+v, want %+v", selector, want)
			}
		})
	}
}

// TestKindSelector_NotRequiredBySchema: the published schema does not ask for a
// selector.
func TestKindSelector_NotRequiredBySchema(t *testing.T) {
	for kind, h := range selectorKinds() {
		if h.PropertySchema()["selector"].Required {
			t.Errorf("%s: schema requires selector", kind)
		}
	}
}
