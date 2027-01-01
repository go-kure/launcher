package components

import (
	"slices"

	monitoringv1 "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// MonitoringPodSpec returns the pod view of obj where obj is the object of a
// monitoring workload kind, one from which the Prometheus operator builds pods
// (go-kure/launcher#974): the fields of its spec that the operator copies into
// the pod template of the StatefulSet it builds, under the pod spec's own
// names: those the kind's policy checks read, and hostUsers
// (monitoringWorkload.pod). The second result is the prefix the view's paths
// sit under in obj, "spec": a field at containers[0].securityContext in the
// view is at spec.containers[0].securityContext in obj. The third says whether
// obj is such an object; where it is not, the view is nil and the prefix empty.
//
// The view holds what the author wrote, and only that: containers,
// initContainers, volumes, securityContext, hostNetwork where the kind's spec
// has it (a ThanosRuler's has none), hostUsers, dnsPolicy, and the nameservers
// of dnsConfig. A listed container named for one the operator generates is a
// patch the operator merges into that container, and is in the view as
// written. The containers the operator generates are not in the view: their
// images, arguments and security context are the operator's, and are not read
// here.
//
// The view is a deep copy: a change to it does not reach obj. It covers the
// typed operator objects, by pointer; an unstructured object is converted to
// its typed object first. Each monitoring workload kind adds its case here
// from the same mapping its policy checks use, so the view and the checks
// cannot differ; TestMonitoringPodSpec_CoversEveryRegisteredWorkloadKind
// (pkg/oam/builtin/registry) fails on a registered kind without one.
//
// MonitoringGeneratedContainers names the containers left out of the view.
func MonitoringPodSpec(obj client.Object) (*corev1.PodSpec, string, bool) {
	w, ok := monitoringWorkloadOf(obj)
	if !ok {
		return nil, "", false
	}
	return w.pod.DeepCopy(), "spec", true
}

// MonitoringGeneratedContainers returns the names of the containers and of the
// init containers the Prometheus operator generates in the pods it builds from
// obj, for the objects MonitoringPodSpec covers (go-kure/launcher#2322). The
// third result says whether obj is such an object; where it is not, both lists
// are nil. A listed container named for one of these, in the list of the same
// kind, is a patch the operator merges into its own container.
//
// The names are those of obj: a Prometheus has thanos-sidecar only with
// spec.thanos set, so a container of that name in one without it is the
// author's own. The slices are the caller's to change.
func MonitoringGeneratedContainers(obj client.Object) (containers, initContainers []string, ok bool) {
	w, ok := monitoringWorkloadOf(obj)
	if !ok {
		return nil, nil, false
	}
	return slices.Clone(w.generated["containers"]), slices.Clone(w.generated["initContainers"]), true
}

// monitoringWorkloadOf returns the workload of obj where obj is the object of a
// monitoring workload kind, and false where it is not.
func monitoringWorkloadOf(obj client.Object) (monitoringWorkload, bool) {
	switch o := obj.(type) {
	case *monitoringv1.Alertmanager:
		if o != nil {
			return alertmanagerWorkload(&o.Spec), true
		}
	case *monitoringv1.Prometheus:
		if o != nil {
			return prometheusWorkload(&o.Spec), true
		}
	case *monitoringv1.ThanosRuler:
		if o != nil {
			return thanosRulerWorkload(&o.Spec), true
		}
	}
	return monitoringWorkload{}, false
}
