package traits

import (
	"maps"

	"github.com/go-kure/kure/pkg/stack"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

// VolumeHandler handles OAM volume traits (go-kure/launcher#102).
//
// The trait carries one entry of the component's own `volumes` property, `name`, `type`,
// `mountPath` and the keys of the source, and adds it to each workload its `workload`
// property names: the volume once to the pod, and a mount of it in each container its
// `container` property names (target.go). The entry is read with the component's own
// parser, so it means what it means on a component.
//
// A volume is added once. A name the pod already has is refused, whether as a volume, a
// block device, a mount in its first container or a claim template of the target
// StatefulSet, and so is a mount path a named container already uses. A trait writes no
// policy default: it adds no container, and the pod check after the trait
// (pkg/oam/builtin/traits/pod_check.go) holds the volume source to the policy.
//
// Two kinds of entry are refused by name. `pvc` is a claim this trait would have to
// generate or reference (a later item adds it through the claim route); `image` is a
// source whose reference level is the policy's, which a trait does not see.
type VolumeHandler struct{}

// CanHandle returns true for the "volume" trait type.
func (h *VolumeHandler) CanHandle(traitType string) bool { return traitType == "volume" }

// pvcOnlyVolumeKeys are the keys of a `pvc` entry. The trait declares them so that a document
// that writes one reaches the refusal that names the route, and not an unknown-property
// refusal.
var pvcOnlyVolumeKeys = map[string]oam.PropertySchema{
	"devicePath":      {Type: oam.PropertyTypeString, Description: "Not supported in a trait: a raw block device is a claim, which this trait does not add."},
	"volumeMode":      {Type: oam.PropertyTypeString, Description: "Not supported in a trait: it belongs to a claim, which this trait does not add."},
	"size":            {Type: oam.PropertyTypeString, Description: "Not supported in a trait: it sizes a claim, which this trait does not add."},
	"storageClass":    {Type: oam.PropertyTypeString, Description: "Not supported in a trait: it belongs to a claim, which this trait does not add."},
	"accessModes":     {Type: oam.PropertyTypeArray, Items: &oam.PropertySchema{Type: oam.PropertyTypeString, Description: "An access mode of a claim."}, Description: "Not supported in a trait: it belongs to a claim, which this trait does not add."},
	"claimName":       {Type: oam.PropertyTypeString, Description: "Not supported in a trait: it references a claim, which this trait does not add."},
	"claimObjectName": {Type: oam.PropertyTypeString, Description: "Not supported in a trait: it names a claim, which this trait does not add."},
}

// PropertySchema declares the entry's own properties, the keys of a flat source that the
// component's schema leaves open, and the two target fields. `mountPath` is required, but
// Apply checks it after the refusal of a claim and the schema does not mark it: the only
// entry that has none is a block device, which is a claim, and it must reach that refusal.
// The keys of a claim are declared too, as not supported.
func (h *VolumeHandler) PropertySchema() map[string]oam.PropertySchema {
	props := components.VolumeEntrySchema().Properties
	mountPath := props["mountPath"]
	mountPath.Description = "Required. Path where the volume is mounted in each named container. Apply checks it, after the refusal of a claim, so a claim written with a devicePath instead is refused by that name."
	props["mountPath"] = mountPath
	delete(props, "devicePath")
	delete(props, "volumeMode")
	maps.Copy(props, pvcOnlyVolumeKeys)
	props["path"] = oam.PropertySchema{Type: oam.PropertyTypeString, Description: "hostPath only: the absolute path on the node. The environment policy decides whether a hostPath volume is allowed."}
	props["sizeLimit"] = oam.PropertySchema{Type: oam.PropertyTypeString, Description: "emptyDir only: the size limit, as a quantity."}
	props["configMapName"] = oam.PropertySchema{Type: oam.PropertyTypeString, Description: "configMap only: the name of the ConfigMap."}
	props["secretName"] = oam.PropertySchema{Type: oam.PropertyTypeString, Description: "secret only: the name of the Secret."}
	maps.Copy(props, targetProperties(true))
	// The classes the policy refuses a volume source by (the pod check, pod_check.go): the
	// component's own schema declares them on its `volumes` items, and the trait carries one
	// entry of the same form.
	return oam.DeclareBounds(props, map[string][]oam.RefusalClass{
		"type":      {oam.RefusalHostPath},
		"ephemeral": {oam.RefusalStorageMaximum},
	})
}

// Apply reads the target and the entry and wraps app.Config with a decorator that adds the
// volume and its mounts at Generate.
func (h *VolumeHandler) Apply(trait *oam.Trait, app *stack.Application, _ *stack.Bundle) error {
	spec, entry, err := readEntryTrait("volume", h, trait, true)
	if err != nil {
		return err
	}
	switch typ, _ := entry["type"].(string); typ {
	case "pvc":
		return errors.New("volume: type pvc is not supported in a trait, because it is a claim; set it on the component, with claimName naming an existing claim")
	case "image":
		return errors.New("volume: type image is not supported in a trait, because its reference is held to the policy's image reference level, which a trait does not see; set it on the component")
	}
	if _, ok := entry["mountPath"]; !ok {
		return errors.New("volume: mountPath is required: it is the path the volume is mounted at in each named container")
	}
	volume, mount, err := components.ParseVolumeEntry(entry)
	if err != nil {
		return errors.Errorf("volume: %w", err)
	}
	app.Config = wrapIfAugmenter(&volumeConfig{
		decoratorBase: decoratorBase{Inner: app.Config},
		spec:          spec, componentType: trait.ComponentType(),
		volume: volume, mount: mount,
	}, app.Config)
	return nil
}

// volumeConfig wraps an ApplicationConfig and adds one volume to the pods its target names,
// and its mount to the containers the target names, after the inner config generated.
type volumeConfig struct {
	decoratorBase
	spec          targetSpec
	componentType string
	volume        corev1.Volume
	mount         corev1.VolumeMount
}

// Generate resolves the target among the objects the inner config generated, checks every
// workload and container the volume goes to, and only then writes: a refusal leaves no pod
// half changed.
func (c *volumeConfig) Generate(app *stack.Application) ([]*client.Object, error) {
	objs, err := c.Inner.Generate(app)
	if err != nil {
		return nil, err
	}
	ctx := targetContext{
		trait: "volume", component: decoratedComponent(c.decoratorBase, app), componentType: c.componentType,
		mainContainer: app.Name, what: []string{"volume"},
	}
	targets, err := c.spec.resolve(ctx, objs)
	if err != nil {
		return nil, err
	}
	for _, t := range targets {
		if err := c.check(t); err != nil {
			return nil, err
		}
	}
	for _, t := range targets {
		t.workload.podSpec.Volumes = append(t.workload.podSpec.Volumes, *c.volume.DeepCopy())
		for _, container := range t.containers {
			container.VolumeMounts = append(container.VolumeMounts, *c.mount.DeepCopy())
		}
	}
	return objs, nil
}

// check refuses what would make the pod invalid or the volume silently not the one written:
// a volume of the name the pod already has (a claim template of this StatefulSet included),
// a mount path a named container already uses, and a Bidirectional mount in a container that
// is not privileged.
func (c *volumeConfig) check(t resolvedTarget) error {
	hint := "rename the volume of this volume trait, or drop one of the two"
	name := c.volume.Name
	if err := checkVolumeCollision(t.workload.podSpec, name, "volume", hint); err != nil {
		return err
	}
	if t.workload.object != nil {
		if err := checkStatefulSetClaimTemplate(t.workload.object, name, "volume", hint); err != nil {
			return err
		}
	}
	for _, container := range t.containers {
		if err := checkContainerMountPath(container, c.mount.MountPath, "volume", "change the mountPath of this volume trait, or drop one of the two"); err != nil {
			return errors.Errorf("%w (container %q of %s/%s)", err, container.Name, t.workload.kind, t.workload.name)
		}
		privileged := container.SecurityContext != nil && container.SecurityContext.Privileged != nil && *container.SecurityContext.Privileged
		if mp := c.mount.MountPropagation; mp != nil && *mp == corev1.MountPropagationBidirectional && !privileged {
			return errors.Errorf("volume %q: mountPropagation: Bidirectional is available only to a container with securityContext.privileged: true (container %q of %s/%s)",
				name, container.Name, t.workload.kind, t.workload.name)
		}
	}
	return nil
}
