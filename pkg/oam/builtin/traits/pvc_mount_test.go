package traits_test

import (
	"maps"
	"reflect"
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/traits"
)

// The pvc trait's mountPath mounts the claim the trait creates into the
// component's workload, and holds a Deployment it mounts a non-RWX claim into to
// one pod, as a component volume does (go-kure/launcher#2074).

func mountTrait(name string, extra map[string]any) oam.Trait {
	props := map[string]any{"name": name, "size": "1Gi", "mountPath": "/" + name}
	maps.Copy(props, extra)
	return oam.Trait{Type: "pvc", Properties: props}
}

func mountProps(extra map[string]any) map[string]any {
	props := map[string]any{"image": "ghcr.io/org/app:v1"}
	maps.Copy(props, extra)
	return props
}

func mountApplication(kind string, props map[string]any, trs ...oam.Trait) *oam.Application {
	return &oam.Application{
		APIVersion: oam.SupportedAPIVersion,
		Kind:       "Application",
		Metadata:   oam.Metadata{Name: "pkg", Namespace: "default"},
		Spec: oam.ApplicationSpec{Components: []oam.Component{{
			Name: "app", Type: kind, Properties: props, Traits: trs,
		}}},
	}
}

// buildMount transforms one component and generates every application.
func buildMount(kind string, props map[string]any, ctx oam.TransformContext, trs ...oam.Trait) ([]client.Object, error) {
	cluster, err := nonRWXScalerTransformer().Transform(mountApplication(kind, props, trs...), ctx)
	if err != nil {
		return nil, err
	}
	apps, err := oam.GenerateApplications(cluster)
	if err != nil {
		return nil, err
	}
	var out []client.Object
	for _, a := range apps {
		for _, o := range a.Objects {
			out = append(out, *o)
		}
	}
	return out, nil
}

func mustBuildMount(t *testing.T, kind string, props map[string]any, trs ...oam.Trait) []client.Object {
	t.Helper()
	objs, err := buildMount(kind, props, oam.TransformContext{}, trs...)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	return objs
}

func mountedDeployment(t *testing.T, objs []client.Object) *appsv1.Deployment {
	t.Helper()
	for _, o := range objs {
		if d, ok := o.(*appsv1.Deployment); ok {
			return d
		}
	}
	t.Fatalf("no Deployment among %d objects", len(objs))
	return nil
}

func wantError(t *testing.T, err error, wants ...string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected a refusal naming %q", wants)
	}
	for _, want := range wants {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not name %s", err, want)
		}
	}
}

// wantMounted asserts that pod holds one volume of claimName under volume, and
// that container mounts it at /volume.
func wantMounted(t *testing.T, pod corev1.PodSpec, container, volume, claimName string) {
	t.Helper()
	var volumes, mounts int
	for _, v := range pod.Volumes {
		if v.Name == volume && v.PersistentVolumeClaim != nil && v.PersistentVolumeClaim.ClaimName == claimName {
			volumes++
		}
	}
	for _, c := range pod.Containers {
		for _, m := range c.VolumeMounts {
			if c.Name == container && m.Name == volume && m.MountPath == "/"+volume {
				mounts++
			}
		}
	}
	if volumes != 1 || mounts != 1 {
		t.Errorf("volume %q of claim %q: %d volumes and %d mounts on container %q, want one each; pod: %+v",
			volume, claimName, volumes, mounts, container, pod)
	}
}

func TestPVCMount_Webservice(t *testing.T) {
	objs := mustBuildMount(t, "webservice", mountProps(nil), mountTrait("data", nil))
	wantMounted(t, mountedDeployment(t, objs).Spec.Template.Spec, "app", "data", "app-data")
	for _, o := range objs {
		if pvc, ok := o.(*corev1.PersistentVolumeClaim); ok && pvc.Name == "app-data" {
			return
		}
	}
	t.Error("no PersistentVolumeClaim app-data")
}

func TestPVCMount_LeftOutChangesNoWorkload(t *testing.T) {
	claimOnly := oam.Trait{Type: "pvc", Properties: map[string]any{"name": "data", "size": "1Gi"}}
	with := mountedDeployment(t, mustBuildMount(t, "webservice", mountProps(nil), claimOnly))
	without := mountedDeployment(t, mustBuildMount(t, "webservice", mountProps(nil)))
	if !reflect.DeepEqual(with.Spec, without.Spec) {
		t.Errorf("a pvc trait without mountPath changed the Deployment:\nwith:    %+v\nwithout: %+v", with.Spec, without.Spec)
	}
}

func TestPVCMount_TargetNeedsMountPath(t *testing.T) {
	for _, property := range []string{"workload", "container"} {
		t.Run(property, func(t *testing.T) {
			value := map[string]string{"workload": "Deployment/app", "container": "app"}[property]
			trait := oam.Trait{Type: "pvc", Properties: map[string]any{"name": "data", "size": "1Gi", property: value}}
			_, err := buildMount("webservice", mountProps(nil), oam.TransformContext{}, trait)
			wantError(t, err, property, "mountPath")
		})
	}
}

// applyMount applies the trait to a component whose config is given, and
// generates the component.
func applyMount(cfg stack.ApplicationConfig, componentName string, trait oam.Trait) ([]*client.Object, error) {
	app := stack.NewApplication(componentName, "default", cfg)
	if err := (&traits.PVCHandler{}).Apply(&trait, app, &stack.Bundle{}); err != nil {
		return nil, err
	}
	return app.Config.Generate(app)
}

func TestPVCMount_NamedContainerOfOtherKinds(t *testing.T) {
	t.Run("statefulset", func(t *testing.T) {
		objs, err := applyMount(&stubStatefulSetConfig{}, "db", mountTrait("data", map[string]any{"container": "db"}))
		if err != nil {
			t.Fatalf("build: %v", err)
		}
		wantMounted(t, *podSpecOf(t, objs), "db", "data", "db-data")
	})
	t.Run("job", func(t *testing.T) {
		objs, err := applyMount(newJobStubConfig(t), "task", mountTrait("data", map[string]any{"container": "main"}))
		if err != nil {
			t.Fatalf("build: %v", err)
		}
		wantMounted(t, *podSpecOf(t, objs), "main", "data", "task-data")
	})
}

func TestPVCMount_NoWorkload(t *testing.T) {
	_, err := applyMount(stubConfig{}, "app", mountTrait("data", nil))
	wantError(t, err, "pvc", "generates no workload", "mountPath")
}

// claimTemplateConfig is a StatefulSet with a claim template named data.
type claimTemplateConfig struct{ stubStatefulSetConfig }

func (c *claimTemplateConfig) Generate(app *stack.Application) ([]*client.Object, error) {
	objs, err := c.stubStatefulSetConfig.Generate(app)
	if err != nil {
		return nil, err
	}
	sts := (*objs[0]).(*appsv1.StatefulSet)
	sts.Spec.VolumeClaimTemplates = []corev1.PersistentVolumeClaim{{ObjectMeta: metav1.ObjectMeta{Name: "data"}}}
	return objs, nil
}

func TestPVCMount_Collisions(t *testing.T) {
	t.Run("volume name", func(t *testing.T) {
		props := mountProps(map[string]any{"volumes": []any{
			map[string]any{"name": "data", "type": "emptyDir", "mountPath": "/scratch"},
		}})
		_, err := buildMount("webservice", props, oam.TransformContext{}, mountTrait("data", nil))
		wantError(t, err, "pvc mountPath", `volume "data" already exists`)
	})
	t.Run("mountPath", func(t *testing.T) {
		_, err := buildMount("webservice", mountProps(nil), oam.TransformContext{},
			mountTrait("data", nil), mountTrait("logs", map[string]any{"mountPath": "/data"}))
		wantError(t, err, "pvc mountPath", `mountPath "/data" is already used`)
	})
	t.Run("claim template", func(t *testing.T) {
		_, err := applyMount(&claimTemplateConfig{}, "db", mountTrait("data", map[string]any{"container": "db"}))
		wantError(t, err, "pvc mountPath", "claim template")
	})
}

// A container added by a trait cannot attach the mounted claim as a raw block
// device, whichever of the two is listed first. The claim is built in the pvc
// trait's sub-application, so its mode is read off the pod's mounts.
func TestPVCMount_AnAddedContainerCannotAttachTheClaim(t *testing.T) {
	device := map[string]any{"volumeDevices": []any{map[string]any{"name": "data", "devicePath": "/dev/xvdb"}}}
	for _, added := range []oam.Trait{sidecarTrait(device), initTrait(device)} {
		for order, trs := range map[string][]oam.Trait{
			"mount first":     {mountTrait("data", nil), added},
			"container first": {added, mountTrait("data", nil)},
		} {
			t.Run(added.Type+" "+order, func(t *testing.T) {
				tr := nonRWXScalerTransformer()
				tr.RegisterBuiltinTrait("sidecar", &traits.SidecarHandler{})
				tr.RegisterBuiltinTrait("init-container", &traits.InitContainerHandler{})
				cluster, err := tr.Transform(mountApplication("webservice", mountProps(nil), trs...), oam.TransformContext{})
				if err == nil {
					_, err = oam.GenerateApplications(cluster)
				}
				wantError(t, err, `volume "data"`)
			})
		}
	}
}

// A sourced Deployment can write Recreate beside a rollingUpdate block, which the
// API server refuses. The single-pod rule refuses it too, and drops nothing.
func TestPVCMount_RecreateWithARollingUpdateIsRefused(t *testing.T) {
	labels := map[string]string{"app": "app"}
	surge := intstr.FromInt32(1)
	dep := &appsv1.Deployment{
		TypeMeta:   metav1.TypeMeta{APIVersion: "apps/v1", Kind: "Deployment"},
		ObjectMeta: metav1.ObjectMeta{Name: "app", Namespace: "default"},
		Spec: appsv1.DeploymentSpec{
			Selector: &metav1.LabelSelector{MatchLabels: labels},
			Strategy: appsv1.DeploymentStrategy{
				Type:          appsv1.RecreateDeploymentStrategyType,
				RollingUpdate: &appsv1.RollingUpdateDeployment{MaxSurge: &surge},
			},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels},
				Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "app", Image: "ghcr.io/org/app:v1"}}},
			},
		},
	}
	_, err := applyMount(&stubObjectsConfig{objects: []client.Object{dep}}, "app", mountTrait("data", map[string]any{"container": "app"}))
	wantError(t, err, "pvc mountPath", "strategy.rollingUpdate", "Recreate")
}

// namespacedConfig is a StatefulSet that writes its own namespace, as an object
// of a manifests source can.
type namespacedConfig struct {
	stubStatefulSetConfig
	namespace string
}

func (c *namespacedConfig) Generate(app *stack.Application) ([]*client.Object, error) {
	objs, err := c.stubStatefulSetConfig.Generate(app)
	if err != nil {
		return nil, err
	}
	(*objs[0]).SetNamespace(c.namespace)
	return objs, nil
}

// A pod mounts a claim of its own namespace only, and the claim is built in the
// application's.
func TestPVCMount_WorkloadNamespace(t *testing.T) {
	trait := mountTrait("data", map[string]any{"container": "db"})
	t.Run("another", func(t *testing.T) {
		_, err := applyMount(&namespacedConfig{namespace: "jobs"}, "db", trait)
		wantError(t, err, "pvc mountPath", `namespace "jobs"`, `namespace "default"`, "leave mountPath out (with any workload and container)")
	})
	t.Run("another, the remedy followed", func(t *testing.T) {
		unmounted := oam.Trait{Type: "pvc", Properties: map[string]any{"name": "data", "size": "1Gi"}}
		if _, err := applyMount(&namespacedConfig{namespace: "jobs"}, "db", unmounted); err != nil {
			t.Fatalf("build: %v", err)
		}
	})
	for name, namespace := range map[string]string{"written out": "default", "empty": ""} {
		t.Run(name, func(t *testing.T) {
			objs, err := applyMount(&namespacedConfig{namespace: namespace}, "db", trait)
			if err != nil {
				t.Fatalf("build: %v", err)
			}
			wantMounted(t, *podSpecOf(t, objs), "db", "data", "db-data")
		})
	}
}

func TestPVCMount_RefusedClaims(t *testing.T) {
	cases := []struct {
		name  string
		trait oam.Trait
		wants []string
	}{
		{"block", mountTrait("data", map[string]any{"volumeMode": "Block"}),
			[]string{"volumeMode", "Block", "leave mountPath out (with any workload and container)"}},
		{"dotted name", mountTrait("da.ta", nil), []string{`"da.ta"`, "mountPath", "DNS-1123 label"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := buildMount("webservice", mountProps(nil), oam.TransformContext{}, tc.trait)
			wantError(t, err, tc.wants...)
		})
	}
	t.Run("block, the remedy followed", func(t *testing.T) {
		unmounted := oam.Trait{Type: "pvc", Properties: map[string]any{"name": "data", "size": "1Gi", "volumeMode": "Block"}}
		if _, err := buildMount("webservice", mountProps(nil), oam.TransformContext{}, unmounted); err != nil {
			t.Fatalf("build: %v", err)
		}
	})
}

func rwx() map[string]any { return map[string]any{"accessModes": []any{"ReadWriteMany"}} }

// A Deployment with a non-RWX claim mounted into it is replaced, not rolled.
func TestPVCMount_SinglePod(t *testing.T) {
	recreate := appsv1.DeploymentStrategy{Type: appsv1.RecreateDeploymentStrategyType}
	cases := []struct {
		name   string
		kind   string
		props  map[string]any
		traits []oam.Trait
		want   appsv1.DeploymentStrategy
	}{
		{"webservice", "webservice", mountProps(nil), []oam.Trait{mountTrait("data", nil)}, recreate},
		{"worker", "worker", mountProps(nil), []oam.Trait{mountTrait("data", nil)}, recreate},
		{"deployment", "deployment", rawDeploymentProps("app", "ghcr.io/org/app:v1"),
			[]oam.Trait{mountTrait("data", map[string]any{"container": "app"})}, recreate},
		{"authored Recreate", "webservice", mountProps(map[string]any{"strategy": map[string]any{"type": "Recreate"}}),
			[]oam.Trait{mountTrait("data", nil)}, recreate},
		{"shareable claim", "webservice", mountProps(map[string]any{"replicas": 3}),
			[]oam.Trait{mountTrait("data", rwx())}, appsv1.DeploymentStrategy{}},
		{"one shareable and one not", "webservice", mountProps(nil),
			[]oam.Trait{mountTrait("shared", rwx()), mountTrait("data", nil)}, recreate},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dep := mountedDeployment(t, mustBuildMount(t, tc.kind, tc.props, tc.traits...))
			if !reflect.DeepEqual(dep.Spec.Strategy, tc.want) {
				t.Errorf("strategy = %+v, want %+v", dep.Spec.Strategy, tc.want)
			}
		})
	}
}

func TestPVCMount_SinglePodRefusals(t *testing.T) {
	t.Run("two replicas", func(t *testing.T) {
		_, err := buildMount("webservice", mountProps(map[string]any{"replicas": 2}), oam.TransformContext{}, mountTrait("data", nil))
		wantError(t, err, `"app-data"`, "at most one replica, got 2")
	})
	t.Run("rolling update", func(t *testing.T) {
		props := mountProps(map[string]any{"strategy": map[string]any{"type": "RollingUpdate"}})
		_, err := buildMount("webservice", props, oam.TransformContext{}, mountTrait("data", nil))
		wantError(t, err, `"app-data"`, "strategy.type must be Recreate")
	})
}

func TestPVCMount_SharedClassIsNotOnePod(t *testing.T) {
	ctx := oam.TransformContext{Classes: []oam.ClusterClass{
		{Name: "nfs", Type: "storage.k8s.io/v1/StorageClass", Serves: []string{"shared"}},
	}}
	objs, err := buildMount("webservice", mountProps(map[string]any{"replicas": 2}), ctx,
		mountTrait("data", map[string]any{"class": "shared"}))
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if got := mountedDeployment(t, objs).Spec.Strategy.Type; got != "" {
		t.Errorf("strategy.type = %q, want none", got)
	}
}

// The scaler reads the claim when it generates, so the order of the two traits
// makes no difference.
func TestPVCMount_Scaler(t *testing.T) {
	mount := mountTrait("data", nil)
	configmap := oam.Trait{Type: "configmap", Properties: map[string]any{
		"name": "app-config", "mountPath": "/etc/config", "data": map[string]any{"k": "v"},
	}}
	five := scalerTrait(map[string]any{"minReplicas": 1, "maxReplicas": 5})
	for name, trs := range map[string][]oam.Trait{
		"pvc first":        {mount, five},
		"scaler first":     {five, mount},
		"behind decorator": {mount, configmap, five},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := buildMount("webservice", mountProps(nil), oam.TransformContext{}, trs...)
			wantError(t, err, `trait "scaler"`, "maxReplicas 5", `"app-data"`)
		})
	}
	t.Run("one pod", func(t *testing.T) {
		objs := mustBuildMount(t, "webservice", mountProps(nil),
			scalerTrait(map[string]any{"minReplicas": 1, "maxReplicas": 1}), mount)
		if got := mountedDeployment(t, objs).Spec.Strategy.Type; got != appsv1.RecreateDeploymentStrategyType {
			t.Errorf("strategy.type = %q, want Recreate", got)
		}
	})
	t.Run("shareable claim", func(t *testing.T) {
		mustBuildMount(t, "webservice", mountProps(nil), five, mountTrait("data", rwx()))
	})
}

// The strategy the trait sets is reported as the trait's fill, and only then.
func TestPVCMount_ReportsTheStrategyItSet(t *testing.T) {
	cases := []struct {
		name  string
		props map[string]any
		trait oam.Trait
		want  bool
	}{
		{"set by the trait", mountProps(nil), mountTrait("data", nil), true},
		{"authored", mountProps(map[string]any{"strategy": map[string]any{"type": "Recreate"}}), mountTrait("data", nil), false},
		{"shareable claim", mountProps(nil), mountTrait("data", rwx()), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, prov, err := nonRWXScalerTransformer().TransformWithProvenance(
				mountApplication("webservice", tc.props, tc.trait), oam.TransformContext{})
			if err != nil {
				t.Fatalf("TransformWithProvenance: %v", err)
			}
			var got oam.Source
			for _, e := range prov.Entries {
				if e.Trait == "pvc" && e.Path == "strategy.type" {
					got = e.Source
				}
			}
			want := oam.Source{}
			if tc.want {
				want = oam.Source{Kind: oam.SourceBuiltin, Ref: "pvc.strategy.type"}
			}
			if got != want {
				t.Errorf("strategy.type source = %+v, want %+v", got, want)
			}
		})
	}
}

func TestPVCMount_SchemaPublishesTheTarget(t *testing.T) {
	schema := (&traits.PVCHandler{}).PropertySchema()
	for _, property := range []string{"mountPath", "workload", "container"} {
		if _, ok := schema[property]; !ok {
			t.Errorf("the pvc trait publishes no %q property", property)
		}
	}
}
