package components

import (
	"fmt"
	"slices"

	corev1 "k8s.io/api/core/v1"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// The env and envFrom traits (pkg/oam/builtin/traits) each carry one entry of the
// component's own `env` or `envFrom` property. They read that entry with the
// component's parser and publish its schema, so the two cannot drift: an entry means
// the same thing on a component and in a trait. This file is the whole of what the
// traits take from here.

// ParseEnvEntry parses one entry of the `env` property: {name, value, valueFrom}, as the
// component's own parser reads it. A refusal names the entry as env[0], the one entry
// the parser was given.
//
// The entry must already have been held to EnvEntrySchema, as a document's is: the parser
// reads a `value` that is not a string and a `valueFrom` that is not an object as absent,
// and drops a key the schema does not declare. A trait gets that check from
// oam.ValidateTraitProperties, which covers an entry a Go caller or a lowering rule built.
func ParseEnvEntry(entry map[string]any) (corev1.EnvVar, error) {
	vars, err := parseEnv(map[string]any{"env": []any{entry}})
	if err != nil {
		return corev1.EnvVar{}, err
	}
	return vars[0], nil
}

// ParseEnvFromEntry parses one entry of the `envFrom` property: {prefix, configMapRef,
// secretRef}, exactly one of the two refs, as the component's own parser reads it. A
// refusal names the entry as envFrom[0].
func ParseEnvFromEntry(entry map[string]any) (corev1.EnvFromSource, error) {
	sources, err := parseEnvFrom(map[string]any{"envFrom": []any{entry}})
	if err != nil {
		return corev1.EnvFromSource{}, err
	}
	return sources[0], nil
}

// ParseVolumeEntry parses one entry of the `volumes` property as the component's own parser
// reads it: the pod volume and the mount of it, with the keys of its source type. A refusal
// names the volume. A `pvc` entry that names an existing claim with claimName also returns
// that claim; every other entry returns a nil one. A claim to generate and a `devicePath`
// entry (a raw block device) are not an entry a trait carries, so they are refused whole here
// too; the trait refuses them first, by name.
//
// The entry must already have been held to the schema of the trait that carries it
// (oam.ValidateTraitProperties), as ParseEnvEntry's is.
func ParseVolumeEntry(entry map[string]any) (corev1.Volume, corev1.VolumeMount, *PVCConfig, error) {
	parsed, err := parseVolumesAt(map[string]any{"volumes": []any{entry}}, oam.ImageLevelTagged)
	if err != nil {
		return corev1.Volume{}, corev1.VolumeMount{}, nil, err
	}
	var claim *PVCConfig
	generated := false
	for i := range parsed.PVCs {
		if parsed.PVCs[i].ClaimName == "" {
			generated = true
			continue
		}
		claim = &parsed.PVCs[i]
	}
	if len(parsed.Volumes) != 1 || len(parsed.Mounts) != 1 || generated || len(parsed.Devices) != 0 {
		return corev1.Volume{}, corev1.VolumeMount{}, nil, errors.New("volumes[0]: a claim to generate or a raw block device is not an entry a trait carries")
	}
	return parsed.Volumes[0], parsed.Mounts[0], claim, nil
}

// VolumeEntrySchema is the schema of one entry of the `volumes` property, the keys of
// every type among them. Each call returns a new value.
func VolumeEntrySchema() oam.PropertySchema {
	return *schemaVolumes().Items
}

// The sidecar and init-container traits carry one entry of the component's own `sidecars`
// or `initContainers` property and add the container it builds to a pod. The entry is
// parsed and built with the component's parser and builder, at the reference level
// `any`: the level is the policy's, which a trait does not see, so the pod check holds
// each added image to it (pkg/oam/builtin/traits/pod_check.go).

// ParseSidecarEntry parses one entry of the `sidecars` property as the component's own
// parser reads it, and builds the container. A refusal names the entry as sidecars[0],
// the one entry the parser was given.
//
// A trait's container is refused two things the component's would take: a limit written
// `unlimited`, because the pod check reads limits off the built container and an
// unlimited one has none to compare with a maximum, and a `fileKeyRef`, which reads a
// file from a volume the trait would have to check.
//
// The entry must already have been held to SidecarEntrySchema, as ParseEnvEntry's is.
//
// fills are the paths of the entry the parser filled with a default the author left out
// (`ports[0].protocol`), for the trait to report.
func ParseSidecarEntry(entry map[string]any) (container *corev1.Container, fills []string, err error) {
	parsed, err := parseSidecarsAt(map[string]any{"sidecars": []any{entry}}, oam.ImageLevelAny)
	if err != nil {
		return nil, nil, err
	}
	sc := parsed[0]
	if err := refuseTraitContainer("sidecars[0]", sc.Resources, sc.Env); err != nil {
		return nil, nil, err
	}
	container, err = buildSidecarContainer(sc)
	return container, entryFills(sc.portFills, sc.Resources), err
}

// entryFills are the paths a container entry's build filled: the port protocols the parser
// filled, and the requests and memory limit buildResourceRequirements adds, as the component
// reports them for its own containers.
func entryFills(portFills []string, res ResourceRequirements) []string {
	fills := slices.Clone(portFills)
	for _, f := range builtinResourceFills(res) {
		fills = append(fills, f.path())
	}
	return fills
}

// ParseInitContainerEntry is ParseSidecarEntry for one entry of the `initContainers`
// property. An entry with `restartPolicy: Always` is a native sidecar, and only then does
// it take ports, probes and lifecycle hooks.
func ParseInitContainerEntry(entry map[string]any) (container *corev1.Container, fills []string, err error) {
	parsed, err := parseInitContainersAt(map[string]any{"initContainers": []any{entry}}, oam.ImageLevelAny)
	if err != nil {
		return nil, nil, err
	}
	ic := parsed[0]
	if err := refuseTraitContainer("initContainers[0]", ic.Resources, ic.Env); err != nil {
		return nil, nil, err
	}
	container, err = buildInitContainer(ic)
	return container, entryFills(ic.portFills, ic.Resources), err
}

// refuseTraitContainer is the two refusals above.
func refuseTraitContainer(label string, resources ResourceRequirements, env []corev1.EnvVar) error {
	if resources.NoCPULimit || resources.NoMemoryLimit {
		return errors.Errorf("%s: resources.limits: %q is not supported in a trait, because the policy's maxima are read off the limits of the built container; set it on the component", label, unlimitedLimit)
	}
	for _, ev := range env {
		if ev.ValueFrom != nil && ev.ValueFrom.FileKeyRef != nil {
			return errors.Errorf("%s: env %q: valueFrom.fileKeyRef is not supported in a trait, because the trait would have to check the volume the file is read from; set it on the component, or use a Secret or ConfigMap key", label, ev.Name)
		}
	}
	return nil
}

// SidecarEntrySchema is the schema of one entry of the `sidecars` property. Each call
// returns a new value.
func SidecarEntrySchema() oam.PropertySchema {
	s := *schemaSidecars().Items
	describeTraitRefusals(&s)
	return s
}

// InitContainerEntrySchema is the schema of one entry of the `initContainers` property.
// Each call returns a new value.
func InitContainerEntrySchema() oam.PropertySchema {
	s := *schemaInitContainers().Items
	describeTraitRefusals(&s)
	return s
}

// describeTraitRefusals rewrites the descriptions of the two inputs a trait refuses
// (refuseTraitContainer), so the schema a trait publishes does not offer them. Both keys stay
// declared: a document that writes one reaches the refusal that says why. s is a fresh tree,
// and its maps are changed in place.
func describeTraitRefusals(s *oam.PropertySchema) {
	if env, ok := s.Properties["env"]; ok && env.Items != nil {
		if from, ok := env.Items.Properties["valueFrom"]; ok {
			if f, ok := from.Properties["fileKeyRef"]; ok {
				f.Description = "Not supported in a trait, which would have to check the volume the file is read from: set it on the component, or use a Secret or ConfigMap key."
				from.Properties["fileKeyRef"] = f
			}
		}
	}
	if res, ok := s.Properties["resources"]; ok {
		if limits, ok := res.Properties["limits"]; ok {
			limits.Description = "Maximum resources the container may use. Additional named resources (e.g. ephemeral-storage, nvidia.com/gpu) beyond cpu/memory are also accepted. The string `unlimited` is not supported in a trait, because the policy's maxima are read off the limits of the built container: set it on the component."
			res.Properties["limits"] = limits
		}
	}
}

// ContainerEntryBounds are the bounds of one container entry the component declares on a
// `sidecars` item (containerBounds), with two differences, both from a trait applying no
// policy default. A request is never refused for being above the limit the policy
// defaults, since no limit is defaulted; instead a container with no cpu limit is refused
// under a policy that defaults one, so the class sits on the limit. The paths have no
// prefix.
func ContainerEntryBounds() map[string][]oam.RefusalClass {
	b := containerBounds("")
	maximum := []oam.RefusalClass{oam.RefusalResourceMaximum}
	b["resources.requests.cpu"] = maximum
	b["resources.requests.memory"] = maximum
	b["resources.limits.cpu"] = []oam.RefusalClass{oam.RefusalResourceMaximum, oam.RefusalResourceDefaultLimit}
	return b
}

// CheckAddedContainerName refuses the name of c when a container or init container of ps
// already has it, with the text the component's own check refuses with.
func CheckAddedContainerName(ps *corev1.PodSpec, c *corev1.Container) error {
	usedBy := map[string]string{}
	for i, other := range ps.Containers {
		usedBy[other.Name] = fmt.Sprintf("containers[%d] %q", i, other.Name)
	}
	for i, other := range ps.InitContainers {
		usedBy[other.Name] = fmt.Sprintf("initContainers[%d] %q", i, other.Name)
	}
	return claimContainerName(usedBy, fmt.Sprintf("the added container %q", c.Name), c.Name)
}

// CheckAddedContainerPorts refuses a port name of c that a container or init container of
// ps already declares, with the text the component's own check refuses with.
func CheckAddedContainerPorts(ps *corev1.PodSpec, c *corev1.Container) error {
	declaredBy := map[string]string{}
	for _, list := range [][]corev1.Container{ps.Containers, ps.InitContainers} {
		for _, other := range list {
			for _, p := range other.Ports {
				if p.Name != "" {
					declaredBy[p.Name] = fmt.Sprintf("container %q", other.Name)
				}
			}
		}
	}
	return claimPortNames(declaredBy, fmt.Sprintf("the added container %q", c.Name), c.Ports)
}

// CheckContainerVolumeModes refuses a mount of a Block volume and a device that is not
// one, in the volumeMounts and volumeDevices of c, as the component's own check does.
// modes maps a pod volume to whether it is Block, and a device naming a volume not in it
// is refused.
func CheckContainerVolumeModes(modes map[string]bool, c *corev1.Container) error {
	return checkContainerVolumeModes(modes, fmt.Sprintf("the added container %q", c.Name), c.VolumeMounts, c.VolumeDevices)
}

// CheckPodWithAddedContainer runs, on the pod as it is once c is added (to the init
// containers when init, else to the containers), the checks the component makes on its
// assembled pod and that no single container can answer: a Windows or Linux field the pod's
// os does not take, a resize policy a Never pod refuses, a lifecycle sleep longer than the
// grace period, and a runAsUser of 0 under runAsNonRoot. HostProcess in a pod of others is
// left out: the policy bound on it is the pod check's, which runs after the trait and must be
// the refusal a policy that forbids it gives. barePod marks a Pod object, whose negative grace
// period reads as 1. ps is not changed.
func CheckPodWithAddedContainer(ps *corev1.PodSpec, c *corev1.Container, init, barePod bool) error {
	pod := ps.DeepCopy()
	if init {
		pod.InitContainers = append(pod.InitContainers, *c.DeepCopy())
	} else {
		pod.Containers = append(pod.Containers, *c.DeepCopy())
	}
	if err := validateContainerOSFields(pod); err != nil {
		return err
	}
	if err := checkResizePolicyRestart(pod); err != nil {
		return err
	}
	if err := checkLifecycleSleep("", pod, barePod); err != nil {
		return err
	}
	return validateEffectiveRunAsUser(pod)
}

// EnvEntrySchema is the schema of one entry of the `env` property. Each call returns a
// new value.
func EnvEntrySchema() oam.PropertySchema {
	return *schemaEnv(false).Items
}

// EnvFromEntrySchema is the schema of one entry of the `envFrom` property, with the
// group that holds it to one of its two refs. Each call returns a new value.
func EnvFromEntrySchema() oam.PropertySchema {
	return *schemaEnvFrom(false).Items
}
