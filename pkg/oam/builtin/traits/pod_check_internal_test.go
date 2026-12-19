package traits

import (
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/oam"
)

// The pod check reads what a trait added or changed in a pod (checkTraitPods),
// against the same workload before the trait.

type deltaPolicy struct{ oam.NoopPolicy }

func (*deltaPolicy) AllowedRegistries() []string { return []string{"ghcr.io"} }
func (*deltaPolicy) AllowExplicitSecrets() bool  { return false }

func deltaDeployment(name string, containers ...corev1.Container) []*client.Object {
	var obj client.Object = &appsv1.Deployment{Spec: appsv1.DeploymentSpec{Template: corev1.PodTemplateSpec{
		Spec: corev1.PodSpec{Containers: containers},
	}}}
	obj.SetName(name)
	return []*client.Object{&obj}
}

func credentialProbe() *corev1.Probe {
	return &corev1.Probe{ProbeHandler: corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{
		Path: "/", Port: intstr.FromInt32(80),
		HTTPHeaders: []corev1.HTTPHeader{{Name: "Authorization", Value: "x"}},
	}}}
}

func TestCheckTraitPods(t *testing.T) {
	app := corev1.Container{Name: "app", Image: "ghcr.io/org/app:v1"}
	chart := corev1.Container{Name: "app", Image: "ghcr.io/org/app:v1", LivenessProbe: credentialProbe()}
	chartMounted := chart
	chartMounted.VolumeMounts = []corev1.VolumeMount{{Name: "cfg", MountPath: "/etc/cfg"}}
	evil := corev1.Container{Name: "shipper", Image: "evil.example/shipper:1"}
	probing := corev1.Container{Name: "shipper", Image: "ghcr.io/org/shipper:1", LivenessProbe: credentialProbe()}
	p := &deltaPolicy{}

	cases := []struct {
		name          string
		before, after []*client.Object
		want          string // "" accepts
	}{
		{"a trait that changed nothing", deltaDeployment("web", app), deltaDeployment("web", app), ""},
		{"an entry the trait did not write is not its own: a forbidden image already there",
			deltaDeployment("web", evil), deltaDeployment("web", evil), ""},
		{"a forbidden image in a container the trait added, at its real index",
			deltaDeployment("web", app), deltaDeployment("web", app, evil), `containers[1] "shipper"`},
		{"a credential header in a container the trait added",
			deltaDeployment("web", app), deltaDeployment("web", app, probing), "Authorization"},
		{"a credential header in a chart container the trait only mounted into",
			deltaDeployment("web", chart), deltaDeployment("web", chartMounted), ""},
		{"a workload the trait added is the trait's whole",
			deltaDeployment("web", app), append(deltaDeployment("web", app), deltaDeployment("job", evil)...), "evil.example"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := checkTraitPods(tc.before, tc.after, p)
			switch {
			case tc.want == "" && err != nil:
				t.Fatalf("checkTraitPods refused: %v", err)
			case tc.want != "" && err == nil:
				t.Fatalf("checkTraitPods accepted, want a refusal naming %q", tc.want)
			case tc.want != "" && !strings.Contains(err.Error(), tc.want):
				t.Fatalf("error %q does not contain %q", err, tc.want)
			}
		})
	}

	t.Run("a pod-level field the trait changed", func(t *testing.T) {
		before, after := deltaDeployment("web", app), deltaDeployment("web", app)
		(*after[0]).(*appsv1.Deployment).Spec.Template.Spec.HostNetwork = true
		if err := checkTraitPods(before, after, p); err == nil {
			t.Fatal("checkTraitPods accepted hostNetwork written by a trait under a policy that forbids it")
		}
	})
	t.Run("a pod-level field the trait left alone", func(t *testing.T) {
		before, after := deltaDeployment("web", app), deltaDeployment("web", app)
		(*before[0]).(*appsv1.Deployment).Spec.Template.Spec.HostNetwork = true
		(*after[0]).(*appsv1.Deployment).Spec.Template.Spec.HostNetwork = true
		if err := checkTraitPods(before, after, p); err != nil {
			t.Fatalf("checkTraitPods refused a pod-level field the trait did not write: %v", err)
		}
	})
}
