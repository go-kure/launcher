package traits

import (
	"testing"

	"github.com/go-kure/kure/pkg/stack"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// objectsStub generates the same objects on every call, so a test can read them after a
// refusal.
type objectsStub struct{ objs []*client.Object }

func (s objectsStub) Generate(*stack.Application) ([]*client.Object, error) { return s.objs, nil }

func asObject(o client.Object) *client.Object { return &o }

func blockMode() *corev1.PersistentVolumeMode {
	m := corev1.PersistentVolumeBlock
	return &m
}

func claim(namespace, name string, mode *corev1.PersistentVolumeMode) *client.Object {
	return asObject(&corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
		Spec:       corev1.PersistentVolumeClaimSpec{VolumeMode: mode},
	})
}

func claimVolume(name, claimName string) corev1.Volume {
	return corev1.Volume{Name: name, VolumeSource: corev1.VolumeSource{
		PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: claimName}}}
}

// Two generated claims of one name in two namespaces are two claims: the pod reads the one of
// its own namespace, whichever comes last.
func TestPodVolumeModes_AClaimIsReadInTheNamespaceOfThePod(t *testing.T) {
	w := workloadRef{kind: "Deployment", name: "api", namespace: "a",
		podSpec: &corev1.PodSpec{Volumes: []corev1.Volume{claimVolume("data", "data")}}}
	for name, objs := range map[string][]*client.Object{
		"block first":      {claim("a", "data", blockMode()), claim("b", "data", nil)},
		"filesystem first": {claim("b", "data", nil), claim("a", "data", blockMode())},
	} {
		modes, unknown := podVolumeModes(w, objs)
		if !modes["data"] || unknown["data"] {
			t.Errorf("%s: modes = %v, unknown = %v, want data as a Block volume", name, modes, unknown)
		}
	}
}

// A claim template of a StatefulSet replaces a pod volume of the same name, so its mode is the
// one the pod sees.
func TestPodVolumeModes_AClaimTemplateWinsOverAPodVolume(t *testing.T) {
	sts := &appsv1.StatefulSet{Spec: appsv1.StatefulSetSpec{VolumeClaimTemplates: []corev1.PersistentVolumeClaim{
		{ObjectMeta: metav1.ObjectMeta{Name: "data"}}}}}
	w := workloadRef{kind: "StatefulSet", name: "db", namespace: "default", object: sts,
		podSpec: &corev1.PodSpec{Volumes: []corev1.Volume{claimVolume("data", "data"), claimVolume("other", "elsewhere")}}}
	modes, unknown := podVolumeModes(w, []*client.Object{claim("default", "data", blockMode())})
	if block, present := modes["data"]; !present || block || unknown["data"] {
		t.Errorf("modes = %v, unknown = %v, want data present as the filesystem claim template", modes, unknown)
	}
	if !unknown["other"] {
		t.Errorf("unknown = %v, want a claim that is not generated left unread", unknown)
	}
	// A template also settles a name whose claim is not among the objects: the pod volume is
	// the template's, so there is nothing unread.
	modes, unknown = podVolumeModes(w, nil)
	if block, present := modes["data"]; !present || block || unknown["data"] {
		t.Errorf("with no claim generated: modes = %v, unknown = %v, want data present as the filesystem claim template and not unknown", modes, unknown)
	}
}

// A list of workloads is checked whole before any pod is written: the Deployment is named
// first and would take the container, then the Job refuses it, and the Deployment is left as it
// was.
func TestContainerConfig_ARefusalOnALaterWorkloadWritesNoEarlierPod(t *testing.T) {
	deploy := &appsv1.Deployment{
		TypeMeta:   metav1.TypeMeta{APIVersion: "apps/v1", Kind: "Deployment"},
		ObjectMeta: metav1.ObjectMeta{Name: "api", Namespace: "default"},
		Spec: appsv1.DeploymentSpec{Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{
			Containers: []corev1.Container{{Name: "main", Image: "ghcr.io/org/main:v1"}},
		}}},
	}
	job := &batchv1.Job{
		TypeMeta:   metav1.TypeMeta{APIVersion: "batch/v1", Kind: "Job"},
		ObjectMeta: metav1.ObjectMeta{Name: "migrate", Namespace: "default"},
		Spec: batchv1.JobSpec{Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{
			RestartPolicy: corev1.RestartPolicyNever,
			Containers:    []corev1.Container{{Name: "run", Image: "ghcr.io/org/run:v1"}},
		}}},
	}
	cfg := &containerConfig{
		decoratorBase: decoratorBase{Inner: objectsStub{objs: []*client.Object{asObject(deploy), asObject(job)}}},
		trait:         "sidecar",
		spec:          targetSpec{workloads: []string{"Deployment/api", "Job/migrate"}},
		container:     &corev1.Container{Name: "shipper", Image: "ghcr.io/org/shipper:v1"},
	}
	if _, err := cfg.Generate(&stack.Application{Name: "store"}); err == nil {
		t.Fatal("accepted a regular sidecar on a Job")
	}
	if got := len(deploy.Spec.Template.Spec.Containers); got != 1 {
		t.Errorf("the Deployment has %d containers after the refusal, want its 1: the pod was written before the Job refused", got)
	}
}
