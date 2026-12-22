package components

import (
	corev1 "k8s.io/api/core/v1"

	"github.com/go-kure/launcher/pkg/oam"
)

// EnforcePodSpecGates holds a pod spec to the environment policy gates every
// workload kind applies to its own pod: host namespaces, volume sources (hostPath,
// the storage maximum of a generic ephemeral volume, the registry of an image
// volume), the pod-level hostProcess and resources checks, and for each init and
// regular container the registry, the cpu and memory maxima, privileged and
// capabilities. label prefixes each refusal with the pod's path. The pod check
// after each trait (pkg/oam, RegisterPodCheck) calls it, so a container or a
// volume a trait wrote is held as one the component wrote.
func EnforcePodSpecGates(label string, ps *corev1.PodSpec, p oam.EnvironmentPolicy) error {
	return enforcePodGates(label, ps, p)
}

// EnforcePodSpecHeaderCredentials refuses, under a policy that forbids explicit
// secrets, a probe or lifecycle hook of a container that sends a credential header
// (go-kure/launcher#1860). It is the one gate EnforcePodSpecGates leaves out: a
// chart's rendered pod is held to the gates alone, so the pod check holds a
// credential header only in a container a trait added.
func EnforcePodSpecHeaderCredentials(label string, ps *corev1.PodSpec, p oam.EnvironmentPolicy) error {
	return enforcePodSpecHeaderCredentials(label, ps, p)
}
