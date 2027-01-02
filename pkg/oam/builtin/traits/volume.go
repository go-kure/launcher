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

// VolumeHandler handles OAM volume traits (go-kure/launcher#102).
//
// The trait carries one entry of the component's own `volumes` property, `name`, `type`,
// `mountPath` and the keys of the source, and adds it to each workload its `workload`
// property names: the volume once to the pod, and a mount of it in each container its
// `container` property names (target.go). The entry is read with the component's own
// parser, so it means what it means on a component.
//
// A volume is added once: check refuses a name or a mount path already in use. The trait
// adds no container, and the pod check after it (pod_check.go) holds the volume source to
// the policy.
//
// A `pvc` entry mounts an existing claim and generates none: a claim to make is the pvc
// trait's. An `image` entry is refused, because its reference level is the policy's, which
// a trait does not see.
type VolumeHandler struct{}

// CanHandle returns true for the "volume" trait type.
func (h *VolumeHandler) CanHandle(traitType string) bool { return traitType == "volume" }

// claimVolumeKeys replace the component's texts for the keys of a `pvc` entry where the
// trait differs. The keys it does not support stay declared, so that a document that writes
// one reaches the refusal that names the reason, and not an unknown-property refusal.
var claimVolumeKeys = map[string]oam.PropertySchema{
	"claimName":       {Type: oam.PropertyTypeString, Description: "pvc only, and required with it: the name of an existing claim to mount; the trait generates none. A claim with ReadWriteOnce or ReadWriteOncePod in accessModes, and no ReadWriteMany, holds a Deployment to one pod."},
	"volumeMode":      {Type: oam.PropertyTypeString, Enum: []any{"Filesystem", "Block"}, Description: "pvc only: Filesystem, the mode a trait mounts. Block is not supported in a trait: attach the claim with devicePath on the component."},
	"devicePath":      {Type: oam.PropertyTypeString, Description: "Not supported in a trait: a raw block device is attached on the component."},
	"size":            {Type: oam.PropertyTypeString, Description: "Not supported in a trait: it sizes a claim to generate, and this trait generates none."},
	"storageClass":    {Type: oam.PropertyTypeString, Description: "Not supported in a trait: it belongs to a claim to generate, and this trait generates none."},
	"claimObjectName": {Type: oam.PropertyTypeString, Description: "Not supported in a trait: it names a claim to generate, and this trait generates none."},
}

// PropertySchema declares the entry's own properties and the two target fields.
// `mountPath` is required, but Apply checks it after the refusals of a `pvc` entry and the
// schema does not mark it: a block device has none, and it must reach its own refusal.
func (h *VolumeHandler) PropertySchema() map[string]oam.PropertySchema {
	props := components.VolumeEntrySchema().Properties
	mountPath := props["mountPath"]
	mountPath.Description = "Required. Path where the volume is mounted in each named container. Apply checks it, after the refusals of a pvc volume, so a claim written with a devicePath instead is refused by that name."
	props["mountPath"] = mountPath
	maps.Copy(props, claimVolumeKeys)
	// Apply refuses an image volume, so nothing below the object is declared.
	props["image"] = oam.PropertySchema{
		Type:                 oam.PropertyTypeObject,
		AdditionalProperties: true,
		RequiredWhen:         props["image"].RequiredWhen,
		Description:          "Not supported in a trait: an image volume's reference is held to the policy's image reference level, which a trait does not see. Set it on the component.",
	}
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
		// Before claimName: the pvc trait mounts no block device either.
		if entry["devicePath"] != nil || entry["volumeMode"] == string(corev1.PersistentVolumeBlock) {
			return errors.New("volume: a raw block device (devicePath, volumeMode: Block) is not supported in a trait; attach the claim on the component")
		}
		if entry["claimName"] == nil {
			return errors.New("volume: type pvc needs claimName, an existing claim to mount; this trait generates none. To make a claim and mount it, use the pvc trait with mountPath")
		}
	case "image":
		return errors.New("volume: type image is not supported in a trait, because its reference is held to the policy's image reference level, which a trait does not see; set it on the component")
	}
	if _, ok := entry["mountPath"]; !ok {
		return errors.New("volume: mountPath is required: it is the path the volume is mounted at in each named container")
	}
	volume, mount, claim, err := components.ParseVolumeEntry(entry)
	if err != nil {
		return errors.Errorf("volume: %w", err)
	}
	config := &volumeConfig{
		decoratorBase: decoratorBase{Inner: app.Config},
		app:           app,
		spec:          spec, componentType: trait.ComponentType(),
		volume: volume, mount: mount,
		claim:             claim,
		accessModesFilled: claim != nil && components.ClaimAccessModesOmitted(entry),
	}
	app.Config = wrapIfAugmenter(config, app.Config)
	return nil
}

// volumeConfig wraps an ApplicationConfig and adds one volume to the pods its target names,
// and its mount to the containers the target names, after the inner config generated.
type volumeConfig struct {
	decoratorBase
	// app is the component's application: NonRWXClaim and BuiltinDefaults generate the
	// inner objects with it.
	app           *stack.Application
	spec          targetSpec
	componentType string
	volume        corev1.Volume
	mount         corev1.VolumeMount
	// claim is the existing claim of a `pvc` entry, else nil.
	claim             *components.PVCConfig
	accessModesFilled bool
}

func (c *volumeConfig) targets(app *stack.Application, objs []*client.Object) ([]resolvedTarget, error) {
	return c.spec.resolve(targetContext{
		trait: "volume", component: decoratedComponent(c.decoratorBase, app), componentType: c.componentType,
		mainContainer: app.Name, what: []string{"volume"},
	}, objs)
}

func (c *volumeConfig) singlePod() bool {
	return c.claim != nil && components.NonRWXClaim(*c.claim)
}

// Generate resolves the target among the objects the inner config generated, checks every
// workload and container the volume goes to, and only then writes: a refusal leaves no pod
// half changed.
func (c *volumeConfig) Generate(app *stack.Application) ([]*client.Object, error) {
	objs, err := c.Inner.Generate(app)
	if err != nil {
		return nil, err
	}
	targets, err := c.targets(app, objs)
	if err != nil {
		return nil, err
	}
	for _, t := range targets {
		if err := c.check(t, objs); err != nil {
			return nil, err
		}
	}
	for _, t := range targets {
		if dep, ok := t.workload.object.(*appsv1.Deployment); ok && c.singlePod() {
			if _, err := components.ApplyNonRWXConstraint(dep, *c.claim); err != nil {
				return nil, errors.Wrapf(err, "volume: claim %q allows one pod unless it is ReadWriteMany (write accessModes: [ReadWriteMany] when the existing claim has it)", c.claim.ClaimName)
			}
		}
		t.workload.podSpec.Volumes = append(t.workload.podSpec.Volumes, *c.volume.DeepCopy())
		for _, container := range t.containers {
			container.VolumeMounts = append(container.VolumeMounts, *c.mount.DeepCopy())
		}
	}
	return objs, nil
}

// check refuses what would make the pod invalid or the volume silently not the one written:
// a volume of the name the pod already has (a claim template of this StatefulSet included),
// a claim that is a block device, a mount path a named container already uses, and a
// Bidirectional mount in a container that is not privileged.
func (c *volumeConfig) check(t resolvedTarget, objs []*client.Object) error {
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
	if err := c.checkClaimHasFilesystem(t.workload, objs); err != nil {
		return err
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

// checkClaimHasFilesystem refuses to mount a claim that the build sees as a block device:
// the target pod already attaches it as one, or the component generated it in that mode. The
// mode of any other claim is not seen.
func (c *volumeConfig) checkClaimHasFilesystem(w workloadRef, objs []*client.Object) error {
	if c.claim == nil {
		return nil
	}
	block := false
	// A generated claim that no pod names yet is only among the objects.
	for _, o := range objs {
		if o == nil || isNilObject(*o) {
			continue
		}
		if pvc, ok := (*o).(*corev1.PersistentVolumeClaim); ok && pvc.Namespace == w.namespace && pvc.Name == c.claim.ClaimName {
			block = block || isBlock(pvc.Spec.VolumeMode)
		}
	}
	modes, _ := podVolumeModes(w, objs)
	for _, v := range w.podSpec.Volumes {
		if pvc := v.PersistentVolumeClaim; pvc != nil && pvc.ClaimName == c.claim.ClaimName {
			block = block || modes[v.Name]
		}
	}
	if block {
		return errors.Errorf("volume: claim %q is a block device in %s/%s or among the component's objects, and a block device has no filesystem to mount", c.claim.ClaimName, w.kind, w.name)
	}
	return nil
}

func (c *volumeConfig) deployments() []*appsv1.Deployment {
	return targetedDeployments(c.Inner, c.app, c.targets)
}

// NonRWXClaim is read by the scaler; the inner config's claim comes first.
func (c *volumeConfig) NonRWXClaim() string {
	if claim := c.decoratorBase.NonRWXClaim(); claim != "" {
		return claim
	}
	if !c.singlePod() || len(c.deployments()) == 0 {
		return ""
	}
	return c.claim.ClaimName
}

// BuiltinDefaults implements oam.BuiltinDefaultReporter.
func (c *volumeConfig) BuiltinDefaults() []oam.BuiltinDefault {
	var out []oam.BuiltinDefault
	if c.accessModesFilled {
		out = append(out, oam.BuiltinDefault{Path: "accessModes", Ref: "volume.accessModes"})
	}
	if c.singlePod() && setsRecreate(c.deployments(), *c.claim) {
		out = append(out, oam.BuiltinDefault{Path: "strategy.type", Ref: "volume.strategy.type"})
	}
	return out
}
