package traits_test

import (
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/traits"
)

// twoDeployments is a stub that returns the same two Deployments on every Generate, so a write
// that a refusal came after is still there to read.
func twoDeployments(secondUser *int64) *stubObjectsConfig {
	dep := func(name string, user *int64) client.Object {
		c := corev1.Container{Name: "app", Image: "registry.example/team/app:1"}
		if user != nil {
			c.SecurityContext = &corev1.SecurityContext{RunAsUser: user}
		}
		return &appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{Name: name},
			Spec: appsv1.DeploymentSpec{
				Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": name}},
				Template: corev1.PodTemplateSpec{
					ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app": name}},
					Spec:       corev1.PodSpec{Containers: []corev1.Container{c}},
				},
			},
		}
	}
	return &stubObjectsConfig{objects: []client.Object{dep("one", nil), dep("two", secondUser)}}
}

// security-context: a refusal on the second workload of a list leaves the first as it was.
func TestSecurityContext_ARefusedWorkloadListWritesNothing(t *testing.T) {
	other := int64(2000)
	inner := twoDeployments(&other)
	app := withSecurityContext(t, inner, "web", map[string]any{
		"psaLevel": "baseline", "runAsUser": 1000, "workload": []any{"Deployment/one", "Deployment/two"},
	})
	if _, err := app.Config.Generate(app); err == nil {
		t.Fatal("the second Deployment authors another runAsUser; want a refusal")
	}
	first := inner.objects[0].(*appsv1.Deployment)
	if first.Spec.Template.Spec.SecurityContext != nil || first.Spec.Template.Spec.Containers[0].SecurityContext != nil {
		t.Errorf("the first Deployment was written before the second was refused: %+v", first.Spec.Template.Spec)
	}
}

// metadata: a workload that does not exist is refused before any object is stamped.
func TestMetadata_AnUnknownWorkloadStampsNothing(t *testing.T) {
	inner := twoDeployments(nil)
	app := stack.NewApplication("web", "default", inner)
	err := (&traits.MetadataHandler{}).Apply(&oam.Trait{Type: "metadata", Properties: map[string]any{
		"labels":      map[string]any{"team": "a"},
		"podMetadata": map[string]any{"labels": map[string]any{"tier": "web"}},
		"workload":    "Deployment/missing",
	}}, app, newBundle())
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if _, err := app.Config.Generate(app); err == nil || !strings.Contains(err.Error(), "Deployment/missing") {
		t.Fatalf("Generate err = %v, want a refusal naming Deployment/missing", err)
	}
	for _, o := range inner.objects {
		if got := o.GetLabels(); got["team"] != "" {
			t.Errorf("%s was stamped (%v) before the target was refused", o.GetName(), got)
		}
	}
}

// external-secret: a refused trait leaves the bundle as it was.
func TestExternalSecret_ARefusedTargetRegistersNothing(t *testing.T) {
	app := stack.NewApplication("web", "default", twoDeployments(nil))
	bundle := newBundle()
	err := (&traits.ExternalSecretHandler{}).Apply(&oam.Trait{Type: "external-secret", Properties: map[string]any{
		"secretName": "creds", "provider": "vault-backend", "container": "app",
		"data": []any{map[string]any{"secretKey": "K", "remoteRef": map[string]any{"key": "k"}}},
	}}, app, bundle)
	if err == nil || !strings.Contains(err.Error(), "envFrom or mountPath") {
		t.Fatalf("Apply err = %v, want a refusal of a container with no envFrom or mountPath", err)
	}
	if len(bundle.Applications) != 0 {
		t.Errorf("the refused trait registered %d application(s)", len(bundle.Applications))
	}
}

// The exported constructors hold a Target to the rules a document's properties meet.
func TestMountDecorators_ATargetIsHeldToTheDocumentRules(t *testing.T) {
	for name, build := range map[string]func(traits.Target) stack.ApplicationConfig{
		"configmap": func(tg traits.Target) stack.ApplicationConfig {
			return traits.NewConfigMapDecorator(twoDeployments(nil), "cfg", "/etc/cfg", tg)
		},
		"external-secret": func(tg traits.Target) stack.ApplicationConfig {
			return traits.NewExternalSecretDecorator(twoDeployments(nil), "creds", "/etc/creds", false, tg)
		},
	} {
		t.Run(name+"/a name used twice", func(t *testing.T) {
			cfg := build(traits.Target{Workloads: []string{"Deployment/one"}, Containers: []string{"app", "app"}})
			_, err := cfg.Generate(newApp("web", "default"))
			wantTargetRefusal(t, err, `lists "app" twice`)
		})
		t.Run(name+"/a workload that is not Kind/name", func(t *testing.T) {
			cfg := build(traits.Target{Workloads: []string{"one"}, Containers: []string{"app"}})
			_, err := cfg.Generate(newApp("web", "default"))
			wantTargetRefusal(t, err, "<Kind>/<name>")
		})
	}
	t.Run("a target with nothing to write", func(t *testing.T) {
		cfg := traits.NewExternalSecretDecorator(twoDeployments(nil), "creds", "", false, inContainers("app"))
		_, err := cfg.Generate(newApp("web", "default"))
		wantTargetRefusal(t, err, "external-secret", "envFrom or mountPath")
	})
	t.Run("a mount set after construction is written", func(t *testing.T) {
		dec := traits.NewConfigMapDecorator(twoDeployments(nil), "cfg", "", traits.Target{Workloads: []string{"Deployment/one"}, Containers: []string{"app"}})
		cm, ok := dec.(*traits.ConfigMapDecorator)
		if !ok {
			t.Skipf("%T wraps the decorator", dec)
		}
		cm.MountPath = "/etc/cfg"
		if _, err := cm.Generate(newApp("web", "default")); err != nil {
			t.Fatalf("Generate: %v", err)
		}
	})
	t.Run("several targets are all read", func(t *testing.T) {
		inner := twoDeployments(nil)
		cfg := traits.NewConfigMapDecorator(inner, "cfg", "/etc/cfg",
			traits.Target{Workloads: []string{"Deployment/one"}}, traits.Target{Containers: []string{"app"}})
		if _, err := cfg.Generate(newApp("web", "default")); err != nil {
			t.Fatalf("Generate: %v", err)
		}
		one := inner.objects[0].(*appsv1.Deployment)
		two := inner.objects[1].(*appsv1.Deployment)
		if len(one.Spec.Template.Spec.Containers[0].VolumeMounts) != 1 {
			t.Errorf("Deployment/one mounts = %+v, want the one the merged target named", one.Spec.Template.Spec.Containers[0].VolumeMounts)
		}
		if len(two.Spec.Template.Spec.Volumes) != 0 {
			t.Errorf("Deployment/two was written, but only Deployment/one was named")
		}
	})
}
