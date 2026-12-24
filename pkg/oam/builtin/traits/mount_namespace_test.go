package traits_test

import (
	"reflect"
	"testing"

	"github.com/go-kure/kure/pkg/stack"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
	"github.com/go-kure/launcher/pkg/oam/builtin/traits"
)

// A pod reads a ConfigMap or a Secret of its own namespace only. The configmap
// and external-secret traits build theirs where the application is, and a
// workload of a manifests source or a chart can write another namespace
// (go-kure/launcher#2118).

func namespacedDeployment(name, namespace string) *appsv1.Deployment {
	labels := map[string]string{"app": name}
	return &appsv1.Deployment{
		TypeMeta:   metav1.TypeMeta{APIVersion: "apps/v1", Kind: "Deployment"},
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
		Spec: appsv1.DeploymentSpec{
			Selector: &metav1.LabelSelector{MatchLabels: labels},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels},
				Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "c", Image: "ghcr.io/org/app:v1"}}},
			},
		},
	}
}

// mountCase is one trait and property that writes a reference into a pod.
type mountCase struct {
	name  string
	trait oam.Trait
	// refusal names the source, the object and what to leave out.
	refusal []string
}

func mountCases() []mountCase {
	configMap := oam.Trait{Type: "configmap", Properties: map[string]any{
		"name": "cfg", "data": map[string]any{"k": "v"}, "mountPath": "/etc/cfg", "container": "c",
	}}
	secret := func(extra map[string]any) oam.Trait {
		props := map[string]any{"secretName": "creds", "provider": "vault-backend", "container": "c",
			"data": []any{map[string]any{"secretKey": "DB_PASSWORD"}}}
		for k, v := range extra {
			props[k] = v
		}
		return oam.Trait{Type: "external-secret", Properties: props}
	}
	return []mountCase{
		{"configmap mountPath", configMap,
			[]string{"configmap mountPath", `ConfigMap "app-cfg"`, "leave mountPath out"}},
		{"external-secret envFrom", secret(map[string]any{"envFrom": true}),
			[]string{"external-secret envFrom:", `Secret "creds"`, "leave envFrom out"}},
		{"external-secret mountPath", secret(map[string]any{"mountPath": "/etc/creds"}),
			[]string{"external-secret mountPath", `Secret "creds"`, "leave mountPath out"}},
		{"external-secret both", secret(map[string]any{"envFrom": true, "mountPath": "/etc/creds"}),
			[]string{"external-secret envFrom and mountPath", `Secret "creds"`, "leave envFrom and mountPath out"}},
		// Under None the trait's ExternalSecret creates no Secret, and the pod
		// still reads the name in its own namespace only.
		{"external-secret creationPolicy None", secret(map[string]any{"envFrom": true, "target": map[string]any{"creationPolicy": "None"}}),
			[]string{"external-secret envFrom:", `Secret "creds"`, "leave envFrom out"}},
	}
}

// buildManifestsMount transforms one manifests component holding a Deployment
// in the given namespace, in an application of namespace default.
func buildManifestsMount(namespace string, trait oam.Trait) (*appsv1.Deployment, error) {
	meta := "  name: api\n"
	if namespace != "" {
		meta += "  namespace: " + namespace + "\n"
	}
	inline := "apiVersion: apps/v1\nkind: Deployment\nmetadata:\n" + meta +
		"spec:\n  selector:\n    matchLabels:\n      app: api\n  template:\n    metadata:\n      labels:\n        app: api\n" +
		"    spec:\n      containers:\n        - name: c\n          image: ghcr.io/org/app:v1\n"

	tr := oam.NewTransformer(map[string]oam.ComponentHandler{"manifests": &components.ManifestsHandler{}}, nil)
	tr.RegisterBuiltinTrait("configmap", &traits.ConfigMapHandler{})
	tr.RegisterBuiltinTrait("external-secret", &traits.ExternalSecretHandler{})
	cluster, err := tr.Transform(mountApplication("manifests", map[string]any{"inline": inline}, trait), oam.TransformContext{})
	if err != nil {
		return nil, err
	}
	apps, err := oam.GenerateApplications(cluster)
	if err != nil {
		return nil, err
	}
	for _, a := range apps {
		for _, o := range a.Objects {
			if d, ok := (*o).(*appsv1.Deployment); ok {
				return d, nil
			}
		}
	}
	return nil, nil
}

func TestTraitMount_ManifestsNamespace(t *testing.T) {
	for _, tc := range mountCases() {
		t.Run(tc.name, func(t *testing.T) {
			t.Run("another namespace", func(t *testing.T) {
				_, err := buildManifestsMount("jobs", tc.trait)
				wantError(t, err, append([]string{`Deployment/api is in namespace "jobs"`, `in namespace "default"`}, tc.refusal...)...)
			})
			for name, namespace := range map[string]string{"the application's": "default", "none written": ""} {
				t.Run(name, func(t *testing.T) {
					dep, err := buildManifestsMount(namespace, tc.trait)
					if err != nil {
						t.Fatalf("build: %v", err)
					}
					pod := dep.Spec.Template.Spec
					if len(pod.Volumes)+len(pod.Containers[0].EnvFrom) == 0 {
						t.Fatalf("no reference written into the pod: %+v", pod)
					}
				})
			}
		})
	}
}

// applyToDeployments applies the trait to a component of the given workloads and
// returns the sub-application that holds the trait's object.
func applyToDeployments(t *testing.T, trait oam.Trait, deps ...client.Object) (*stack.Application, *stack.Application) {
	t.Helper()
	app := stack.NewApplication("app", "default", &stubObjectsConfig{objects: deps})
	bundle := &stack.Bundle{}
	var err error
	switch trait.Type {
	case "configmap":
		err = (&traits.ConfigMapHandler{}).Apply(&trait, app, bundle)
	case "external-secret":
		err = (&traits.ExternalSecretHandler{}).Apply(&trait, app, bundle)
	}
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	return app, bundle.Applications[0]
}

// One workload of two in another namespace refuses the trait, and no pod is
// half written.
func TestTraitMount_OneOfTwoElsewhere(t *testing.T) {
	for _, tc := range mountCases() {
		t.Run(tc.name, func(t *testing.T) {
			near, far := namespacedDeployment("near", ""), namespacedDeployment("far", "jobs")
			trait := oam.Trait{Type: tc.trait.Type, Properties: map[string]any{}}
			for k, v := range tc.trait.Properties {
				trait.Properties[k] = v
			}
			trait.Properties["workload"] = []any{"Deployment/near", "Deployment/far"}
			app, _ := applyToDeployments(t, trait, near, far)
			_, err := app.Config.Generate(app)
			wantError(t, err, append([]string{`Deployment/far is in namespace "jobs"`}, tc.refusal...)...)
			for _, d := range []*appsv1.Deployment{near, far} {
				pod := d.Spec.Template.Spec
				if len(pod.Volumes) != 0 || len(pod.Containers[0].VolumeMounts) != 0 || len(pod.Containers[0].EnvFrom) != 0 {
					t.Errorf("Deployment/%s was written before the refusal: %+v", d.Name, pod)
				}
			}
		})
	}
}

// The object's namespace is the trait sub-application's at Generate: a Flux
// object of the component that reads it moves it to the Flux namespace.
func TestTraitMount_MovedObject(t *testing.T) {
	for _, tc := range mountCases() {
		t.Run(tc.name, func(t *testing.T) {
			t.Run("workload beside it", func(t *testing.T) {
				app, obj := applyToDeployments(t, tc.trait, namespacedDeployment("api", "flux-system"))
				obj.Namespace = "flux-system"
				if _, err := app.Config.Generate(app); err != nil {
					t.Fatalf("build: %v", err)
				}
			})
			t.Run("workload left in the application's", func(t *testing.T) {
				app, obj := applyToDeployments(t, tc.trait, namespacedDeployment("api", ""))
				obj.Namespace = "flux-system"
				_, err := app.Config.Generate(app)
				wantError(t, err, `Deployment/api is in namespace "default"`, `in namespace "flux-system"`)
			})
		})
	}
}

// A decorator built by hand mounts an object the trait did not create, whose
// namespace it does not know.
func TestTraitMount_PublicConstructorsDoNotCompare(t *testing.T) {
	target := traits.Target{Containers: []string{"c"}}
	for name, wrap := range map[string]func(stack.ApplicationConfig) stack.ApplicationConfig{
		"configmap": func(in stack.ApplicationConfig) stack.ApplicationConfig {
			return traits.NewConfigMapDecorator(in, "cfg", "/etc/cfg", target)
		},
		"external-secret": func(in stack.ApplicationConfig) stack.ApplicationConfig {
			return traits.NewExternalSecretDecorator(in, "creds", "/etc/creds", true, target)
		},
	} {
		t.Run(name, func(t *testing.T) {
			dep := namespacedDeployment("api", "jobs")
			cfg := wrap(&stubObjectsConfig{objects: []client.Object{dep}})
			app := stack.NewApplication("app", "default", cfg)
			if _, err := cfg.Generate(app); err != nil {
				t.Fatalf("build: %v", err)
			}
			if reflect.DeepEqual(dep.Spec.Template.Spec, namespacedDeployment("api", "jobs").Spec.Template.Spec) {
				t.Error("nothing was written into the pod")
			}
		})
	}
}
