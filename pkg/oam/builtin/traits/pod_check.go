package traits

import (
	"fmt"

	corev1 "k8s.io/api/core/v1"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

func init() { oam.RegisterPodCheck(checkTraitPods) }

// checkTraitPods is the pod check the engine runs after each trait that replaced
// its component's config (oam.RegisterPodCheck). For each typed workload in after
// (workloadRefs) it holds to the environment policy what the trait added or
// changed in the pod, read against the same workload in before:
//
//   - the policy gates (components.EnforcePodSpecGates) on every container, init
//     container and volume that is new or differs, and on the pod-level fields if
//     they differ;
//   - the credential header check on a container that is new, and on none a trait
//     only changed: a chart's rendered pod is held to the gates alone, so reading a
//     chart's own probe here would refuse a pod the trait never wrote, naming the
//     wrong trait.
//
// A workload in after and not in before is new, and wholly the trait's.
func checkTraitPods(before, after []*client.Object, p oam.Policy) error {
	prev := make(map[workloadKey]*corev1.PodSpec)
	for _, w := range workloadRefs(before) {
		prev[workloadKey{w.kind, w.name}] = w.podSpec
	}
	for _, w := range workloadRefs(after) {
		gates, added := podDelta(prev[workloadKey{w.kind, w.name}], w.podSpec)
		label := fmt.Sprintf("%s/%s", w.kind, w.name)
		if err := components.EnforcePodSpecGates(label, gates, p); err != nil {
			return err
		}
		if err := components.EnforcePodSpecHeaderCredentials(label, added, p); err != nil {
			return err
		}
	}
	return nil
}

type workloadKey struct{ kind, name string }

// podDelta returns two pods built from after, with every entry kept at its own
// index so a refusal's `containers[1]` is the real position:
//
//   - gates holds the containers, init containers and volumes that are new or differ
//     from before by name, and the pod-level fields only when they differ;
//   - added holds only the containers and init containers before has no name for.
//
// An entry left out is blanked to its name, which passes every gate. A nil before
// makes every entry new.
func podDelta(before, after *corev1.PodSpec) (gates, added *corev1.PodSpec) {
	gates = &corev1.PodSpec{}
	added = &corev1.PodSpec{}
	if before == nil {
		before = &corev1.PodSpec{}
		gates.SecurityContext, gates.Resources = after.SecurityContext, after.Resources
		gates.HostNetwork, gates.HostPID, gates.HostIPC = after.HostNetwork, after.HostPID, after.HostIPC
	} else if !podLevelEqual(before, after) {
		gates.SecurityContext, gates.Resources = after.SecurityContext, after.Resources
		gates.HostNetwork, gates.HostPID, gates.HostIPC = after.HostNetwork, after.HostPID, after.HostIPC
	}
	gates.Containers, added.Containers = deltaContainers(before.Containers, after.Containers)
	gates.InitContainers, added.InitContainers = deltaContainers(before.InitContainers, after.InitContainers)
	known := make(map[string]corev1.Volume, len(before.Volumes))
	for _, v := range before.Volumes {
		known[v.Name] = v
	}
	for _, v := range after.Volumes {
		if old, ok := known[v.Name]; ok && apiequality.Semantic.DeepEqual(old, v) {
			v = corev1.Volume{Name: v.Name}
		}
		gates.Volumes = append(gates.Volumes, v)
	}
	return gates, added
}

// deltaContainers returns, for the containers of after, the ones that are new or
// differ from before (the rest blanked to their name), and the new ones alone.
func deltaContainers(before, after []corev1.Container) (changed, added []corev1.Container) {
	known := make(map[string]corev1.Container, len(before))
	for _, c := range before {
		known[c.Name] = c
	}
	for _, c := range after {
		old, ok := known[c.Name]
		switch {
		case !ok:
			changed = append(changed, c)
			added = append(added, c)
		case apiequality.Semantic.DeepEqual(old, c):
			changed = append(changed, corev1.Container{Name: c.Name})
			added = append(added, corev1.Container{Name: c.Name})
		default:
			changed = append(changed, c)
			added = append(added, corev1.Container{Name: c.Name})
		}
	}
	return changed, added
}

// podLevelEqual reports whether a and b agree on every field a gate reads that is
// not one of the entry lists: host namespaces, the pod security context and the
// pod resources.
func podLevelEqual(a, b *corev1.PodSpec) bool {
	return a.HostNetwork == b.HostNetwork && a.HostPID == b.HostPID && a.HostIPC == b.HostIPC &&
		apiequality.Semantic.DeepEqual(a.SecurityContext, b.SecurityContext) &&
		apiequality.Semantic.DeepEqual(a.Resources, b.Resources)
}
