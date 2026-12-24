package traits

import (
	"maps"

	"github.com/go-kure/kure/pkg/stack"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

// SidecarHandler handles OAM sidecar traits (go-kure/launcher#102).
//
// The trait carries one entry of the component's own `sidecars` property, and adds the
// container it builds to the pod of each workload its `workload` property names. It takes
// no `container`: the container is the thing it adds. The entry is read and built with the
// component's own parser and builder, so it means what it means on a component.
//
// What the component checks across the pod it checks here again, against the pod the
// workload has: the container name, the port names and the volume modes. A trait writes no
// policy default, since Apply does not see the policy: it refuses a limit written
// `unlimited` and a `fileKeyRef` (components.ParseSidecarEntry), and the pod check after
// the trait (pod_check.go) holds the container to the policy, its image to the policy's
// reference level and its cpu to a limit where the policy defaults one.
//
// A Job and a CronJob refuse a regular sidecar: a container that never exits keeps the Job
// from completing, and the trait cannot know whether the image exits. The refusal names the
// native sidecar of the init-container trait, which Kubernetes stops when the main
// containers finish.
type SidecarHandler struct{}

// CanHandle returns true for the "sidecar" trait type.
func (h *SidecarHandler) CanHandle(traitType string) bool { return traitType == "sidecar" }

// PropertySchema declares the entry's own properties and the `workload` field.
func (h *SidecarHandler) PropertySchema() map[string]oam.PropertySchema {
	return containerEntryProperties(components.SidecarEntrySchema())
}

// ExclusiveProperties implements oam.ExclusivePropertiesProvider: the groups of the entry.
func (h *SidecarHandler) ExclusiveProperties() []oam.ExclusiveGroup {
	return components.SidecarEntrySchema().Exclusive
}

// Apply reads the target and the entry and wraps app.Config with a decorator that adds the
// container at Generate.
func (h *SidecarHandler) Apply(trait *oam.Trait, app *stack.Application, _ *stack.Bundle) error {
	return applyContainerTrait("sidecar", h, components.ParseSidecarEntry, false, trait, app)
}

// InitContainerHandler handles OAM init-container traits (go-kure/launcher#102).
//
// It is SidecarHandler for one entry of the component's `initContainers` property, added to
// the init containers of the pod. A regular init container runs to completion before the
// main containers; one with `restartPolicy: Always` is a native sidecar, and only then does
// it take ports, probes and lifecycle hooks. Every kind of workload takes either. The type is
// hyphenated, as every multi-word trait type is: a type is its own identity label, which has
// no capitals, so it is not the property's name.
type InitContainerHandler struct{}

// CanHandle returns true for the "init-container" trait type.
func (h *InitContainerHandler) CanHandle(traitType string) bool { return traitType == "init-container" }

// PropertySchema declares the entry's own properties and the `workload` field.
func (h *InitContainerHandler) PropertySchema() map[string]oam.PropertySchema {
	return containerEntryProperties(components.InitContainerEntrySchema())
}

// ExclusiveProperties implements oam.ExclusivePropertiesProvider: the groups of the entry.
func (h *InitContainerHandler) ExclusiveProperties() []oam.ExclusiveGroup {
	return components.InitContainerEntrySchema().Exclusive
}

// Apply reads the target and the entry and wraps app.Config with a decorator that adds the
// init container at Generate.
func (h *InitContainerHandler) Apply(trait *oam.Trait, app *stack.Application, _ *stack.Bundle) error {
	return applyContainerTrait("init-container", h, components.ParseInitContainerEntry, true, trait, app)
}

// containerEntryProperties is the schema of a container trait: the entry's own properties,
// the `workload` field and the classes of refusal the policy holds the entry by.
func containerEntryProperties(entry oam.PropertySchema) map[string]oam.PropertySchema {
	props := entry.Properties
	maps.Copy(props, targetProperties(false))
	return oam.DeclareBounds(props, components.ContainerEntryBounds())
}

func applyContainerTrait(name string, h entryTraitHandler, parse func(map[string]any) (*corev1.Container, []string, error),
	init bool, trait *oam.Trait, app *stack.Application) error {
	spec, entry, err := readEntryTrait(name, h, trait, false)
	if err != nil {
		return err
	}
	container, fills, err := parse(entry)
	if err != nil {
		return errors.Errorf("%s: %w", name, err)
	}
	app.Config = wrapIfAugmenter(&containerConfig{
		decoratorBase: decoratorBase{Inner: app.Config},
		trait:         name, spec: spec, componentType: trait.ComponentType(),
		container: container, init: init, fills: fills,
	}, app.Config)
	return nil
}

// containerConfig wraps an ApplicationConfig and adds one container to the pods its target
// names, after the inner config generated.
type containerConfig struct {
	decoratorBase
	trait         string
	spec          targetSpec
	componentType string
	container     *corev1.Container
	// init is whether the container goes to the init containers of the pod.
	init bool
	// fills are the paths of the entry the parser filled with a default (a port's protocol).
	fills []string
}

// BuiltinDefaults implements oam.BuiltinDefaultReporter: the values of the entry the parser
// filled where the author left them out.
func (c *containerConfig) BuiltinDefaults() []oam.BuiltinDefault {
	var out []oam.BuiltinDefault
	for _, path := range c.fills {
		out = append(out, oam.BuiltinDefault{Path: path, Ref: c.trait + "." + path})
	}
	return out
}

// Generate resolves the target among the objects the inner config generated, checks every
// workload the container goes to, and only then writes: a refusal leaves no pod half changed.
func (c *containerConfig) Generate(app *stack.Application) ([]*client.Object, error) {
	objs, err := c.Inner.Generate(app)
	if err != nil {
		return nil, err
	}
	ctx := targetContext{
		trait: c.trait, component: decoratedComponent(c.decoratorBase, app), componentType: c.componentType,
		mainContainer: app.Name, what: []string{c.trait},
	}
	targets, err := c.spec.resolve(ctx, objs)
	if err != nil {
		return nil, err
	}
	for _, t := range targets {
		if err := c.check(t.workload, objs); err != nil {
			return nil, errors.Errorf("%s: %w (workload %s/%s)", c.trait, err, t.workload.kind, t.workload.name)
		}
	}
	for _, t := range targets {
		added := c.container.DeepCopy()
		if c.init {
			t.workload.podSpec.InitContainers = append(t.workload.podSpec.InitContainers, *added)
		} else {
			t.workload.podSpec.Containers = append(t.workload.podSpec.Containers, *added)
		}
	}
	return objs, nil
}

// check refuses what would make the pod invalid, or the container not the one written: a
// regular container in a pod that runs to completion, a container or port name the pod
// already has, and a volume used in the wrong mode.
func (c *containerConfig) check(w workloadRef, objs []*client.Object) error {
	if !c.init && (w.kind == "Job" || w.kind == "CronJob") {
		return errors.New("a regular sidecar that never exits keeps a Job from completing; use an init-container trait with restartPolicy: Always, a native sidecar that Kubernetes stops when the main containers finish")
	}
	if err := components.CheckAddedContainerName(w.podSpec, c.container); err != nil {
		return err
	}
	if err := components.CheckAddedContainerPorts(w.podSpec, c.container); err != nil {
		return err
	}
	modes, unknown := podVolumeModes(w, objs)
	// A claim that is not among the objects and that no container mounts has a mode this build
	// does not see: a name that stands for one is left out of the check, never read as a
	// filesystem volume.
	checked := corev1.Container{Name: c.container.Name}
	for _, m := range c.container.VolumeMounts {
		if !unknown[m.Name] {
			checked.VolumeMounts = append(checked.VolumeMounts, m)
		}
	}
	for _, d := range c.container.VolumeDevices {
		if !unknown[d.Name] {
			checked.VolumeDevices = append(checked.VolumeDevices, d)
		}
	}
	if err := components.CheckContainerVolumeModes(modes, &checked); err != nil {
		return err
	}
	return components.CheckPodWithAddedContainer(w.podSpec, c.container, c.init, w.kind == "Pod")
}

// podVolumeModes maps each volume of the workload's pod to whether it is Block, read from
// what the component built: a volume a container of the pod attaches as a device, a claim it
// generated, a claim template of a StatefulSet and an ephemeral volume's template. A volume of
// any other source is a filesystem. A claim that is not among the objects is a filesystem where
// a container mounts it; else unknown names its volume, whose mode is not seen here.
func podVolumeModes(w workloadRef, objs []*client.Object) (modes, unknown map[string]bool) {
	// A claim is named in its namespace: two generated claims of one name in two namespaces
	// are two claims.
	claims := map[string]bool{}
	for _, o := range objs {
		if o == nil || isNilObject(*o) {
			continue
		}
		if pvc, ok := (*o).(*corev1.PersistentVolumeClaim); ok {
			claims[pvc.Namespace+"/"+pvc.Name] = isBlock(pvc.Spec.VolumeMode)
		}
	}
	modes, unknown = map[string]bool{}, map[string]bool{}
	attached, mounted := map[string]bool{}, map[string]bool{}
	for _, list := range [][]corev1.Container{w.podSpec.Containers, w.podSpec.InitContainers} {
		for _, c := range list {
			for _, d := range c.VolumeDevices {
				attached[d.Name] = true
			}
			for _, m := range c.VolumeMounts {
				mounted[m.Name] = true
			}
		}
	}
	for _, v := range w.podSpec.Volumes {
		switch {
		case attached[v.Name]:
			modes[v.Name] = true
		case v.PersistentVolumeClaim != nil:
			if block, generated := claims[w.namespace+"/"+v.PersistentVolumeClaim.ClaimName]; generated {
				modes[v.Name] = block
			} else if mounted[v.Name] {
				// A claim a container mounts has a filesystem. The pvc trait's
				// claim is one: its sub-application holds it, not objs.
				modes[v.Name] = false
			} else {
				unknown[v.Name] = true
			}
		case v.Ephemeral != nil && v.Ephemeral.VolumeClaimTemplate != nil:
			modes[v.Name] = isBlock(v.Ephemeral.VolumeClaimTemplate.Spec.VolumeMode)
		default:
			modes[v.Name] = false
		}
	}
	// A claim template of a StatefulSet replaces a pod volume of the same name, so it is read
	// last and its mode wins.
	if sts, ok := w.object.(*appsv1.StatefulSet); ok {
		for _, t := range sts.Spec.VolumeClaimTemplates {
			modes[t.Name] = isBlock(t.Spec.VolumeMode)
			delete(unknown, t.Name)
		}
	}
	return modes, unknown
}

func isBlock(mode *corev1.PersistentVolumeMode) bool {
	return mode != nil && *mode == corev1.PersistentVolumeBlock
}
