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
	// configMap and secretPath name the mount the trait writes, envFrom the
	// reference it writes beside or instead of it.
	configMapPath, secretPath string
	envFrom                   bool
}

// wantReferences fails unless the pod holds exactly the references of the case.
func wantReferences(t *testing.T, pod corev1.PodSpec, tc mountCase) {
	t.Helper()
	c := pod.Containers[0]
	var mounted, envFrom []string
	for _, v := range pod.Volumes {
		object := ""
		switch {
		case v.ConfigMap != nil:
			object = "ConfigMap " + v.ConfigMap.Name
		case v.Secret != nil:
			object = "Secret " + v.Secret.SecretName
		}
		for _, m := range c.VolumeMounts {
			if m.Name == v.Name {
				mounted = append(mounted, object+" at "+m.MountPath)
			}
		}
	}
	for _, e := range c.EnvFrom {
		if e.SecretRef != nil {
			envFrom = append(envFrom, e.SecretRef.Name)
		}
	}
	var wantMounted, wantEnvFrom []string
	if tc.configMapPath != "" {
		wantMounted = []string{"ConfigMap app-cfg at " + tc.configMapPath}
	}
	if tc.secretPath != "" {
		wantMounted = []string{"Secret creds at " + tc.secretPath}
	}
	if tc.envFrom {
		wantEnvFrom = []string{"creds"}
	}
	if !reflect.DeepEqual(mounted, wantMounted) || !reflect.DeepEqual(envFrom, wantEnvFrom) {
		t.Errorf("mounted %q, envFrom %q; want %q and %q", mounted, envFrom, wantMounted, wantEnvFrom)
	}
}

func mountCases() []mountCase {
	configMap := oam.Trait{Type: "configmap", Properties: map[string]any{
		"name": "cfg", "data": map[string]any{"k": "v"}, "mountPath": "/etc/cfg", "container": "c",
	}}
	secret := func(extra map[string]any) oam.Trait {
		props := map[string]any{"secretName": "creds", "store": "vault-backend", "container": "c",
			"data": []any{map[string]any{"secretKey": "DB_PASSWORD"}}}
		for k, v := range extra {
			props[k] = v
		}
		return oam.Trait{Type: "external-secret", Properties: props}
	}
	const selectors = " (with any workload and container)"
	return []mountCase{
		{name: "configmap mountPath", trait: configMap,
			refusal:       []string{"configmap mountPath", `ConfigMap "app-cfg"`, "leave mountPath out" + selectors},
			configMapPath: "/etc/cfg"},
		{name: "external-secret envFrom", trait: secret(map[string]any{"envFrom": true}),
			refusal: []string{"external-secret envFrom:", `Secret "creds"`, "leave envFrom out" + selectors},
			envFrom: true},
		{name: "external-secret mountPath", trait: secret(map[string]any{"mountPath": "/etc/creds"}),
			refusal:    []string{"external-secret mountPath", `Secret "creds"`, "leave mountPath out" + selectors},
			secretPath: "/etc/creds"},
		{name: "external-secret both", trait: secret(map[string]any{"envFrom": true, "mountPath": "/etc/creds"}),
			refusal:    []string{"external-secret envFrom and mountPath", `Secret "creds"`, "leave envFrom and mountPath out" + selectors},
			secretPath: "/etc/creds", envFrom: true},
		// Under None the trait's ExternalSecret creates no Secret, and the pod
		// still reads the name in its own namespace only.
		{name: "external-secret creationPolicy None",
			trait:   secret(map[string]any{"envFrom": true, "target": map[string]any{"creationPolicy": "None"}}),
			refusal: []string{"external-secret envFrom:", `Secret "creds"`, "leave envFrom out" + selectors},
			envFrom: true},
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
	cluster, err := tr.Transform(mountApplication("manifests", map[string]any{"inline": inline}, trait), oam.TransformContext{Classes: []oam.ClusterClass{{Name: "vault-backend", Type: "external-secrets.io/v1/ClusterSecretStore", Default: true}}})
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
			t.Run("the remedy followed", func(t *testing.T) {
				trait := oam.Trait{Type: tc.trait.Type, Properties: map[string]any{}}
				for k, v := range tc.trait.Properties {
					if k != "mountPath" && k != "envFrom" && k != "container" {
						trait.Properties[k] = v
					}
				}
				if _, err := buildManifestsMount("jobs", trait); err != nil {
					t.Fatalf("build: %v", err)
				}
			})
			for name, namespace := range map[string]string{"the application's": "default", "none written": ""} {
				t.Run(name, func(t *testing.T) {
					dep, err := buildManifestsMount(namespace, tc.trait)
					if err != nil {
						t.Fatalf("build: %v", err)
					}
					wantReferences(t, dep.Spec.Template.Spec, tc)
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
