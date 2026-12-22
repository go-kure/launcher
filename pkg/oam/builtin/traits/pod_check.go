package traits

import (
	"fmt"

	corev1 "k8s.io/api/core/v1"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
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
func checkTraitPods(before, after []*client.Object, p oam.EnvironmentPolicy) error {
	prev := make(map[workloadKey]*corev1.PodSpec)
	for _, w := range workloadRefs(before) {
		prev[workloadKey{w.kind, w.namespace, w.name}] = w.podSpec
	}
	for i, w := range workloadRefs(after) {
		gates, added := podDelta(prev[workloadKey{w.kind, w.namespace, w.name}], w.podSpec)
		// The label counts the workloads and does not name one: a chart can derive
		// a workload's name from a secret value, and a refusal must not print it.
		label := fmt.Sprintf("%s %d", w.kind, i+1)
		if err := components.EnforcePodSpecGates(label, gates, p); err != nil {
			return err
		}
		if err := components.EnforcePodSpecHeaderCredentials(label, added, p); err != nil {
			return err
		}
		if err := checkAddedContainers(label, added, p); err != nil {
			return err
		}
	}
	return nil
}

// checkAddedContainers holds each container a trait added, which no component parse saw,
// to two rules the component's own containers meet at parse and default time:
//
//   - the image reference level of the policy (oam.CheckImageReference), which a trait
//     parses at level any because Apply does not see the policy;
//   - a cpu limit, where the policy defaults one: a trait applies no default, so a container
//     it adds with none would run without the limit the component's own containers get
//     (go-kure/launcher#102).
//
// added holds only containers the trait added, the rest blanked to a name with no image.
func checkAddedContainers(label string, added *corev1.PodSpec, p oam.EnvironmentPolicy) error {
	level := oam.ImageReferenceLevelOf(p)
	cpuLimit := p != nil && p.DefaultCPULimit() != ""
	for _, list := range []struct {
		field      string
		containers []corev1.Container
	}{{"containers", added.Containers}, {"initContainers", added.InitContainers}} {
		for i, c := range list.containers {
			if c.Image == "" {
				continue
			}
			if err := oam.CheckImageReference(c.Image, level); err != nil {
				return errors.Errorf("%s: %s[%d] %q: %w", label, list.field, i, c.Name, err)
			}
			// A zero limit is no cap: the kubelet turns it into no CFS quota.
			if q, ok := c.Resources.Limits[corev1.ResourceCPU]; cpuLimit && (!ok || q.IsZero()) {
				return oam.NewPolicyRefusal(oam.RefusalResourceDefaultLimit, fmt.Sprintf(
					"%s: %s[%d] %q has no cpu limit, or a zero one, and the policy defaults one that a trait does not apply: set resources.limits.cpu to a positive quantity",
					label, list.field, i, c.Name))
			}
		}
	}
	return nil
}

type workloadKey struct{ kind, namespace, name string }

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
	}
	// Each pod-level field a gate reads is carried only when the trait changed it.
	if before.HostNetwork != after.HostNetwork {
		gates.HostNetwork = after.HostNetwork
	}
	if before.HostPID != after.HostPID {
		gates.HostPID = after.HostPID
	}
	if before.HostIPC != after.HostIPC {
		gates.HostIPC = after.HostIPC
	}
	if !apiequality.Semantic.DeepEqual(before.SecurityContext, after.SecurityContext) {
		gates.SecurityContext = after.SecurityContext
	}
	if !apiequality.Semantic.DeepEqual(before.Resources, after.Resources) {
		gates.Resources = after.Resources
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
