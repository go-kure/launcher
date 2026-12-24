package traits

import (
	"maps"

	"github.com/go-kure/kure/pkg/stack"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

// ConfigMapHandler handles OAM configmap traits. It is the configmap kind's
// twin (go-kure/launcher#741): data, binaryData and immutable are read and the
// ConfigMap is built by the kind's own components.ParseConfigMapProperties
// and GenerateConfigMap. The trait adds only what ownership means: the
// ConfigMap's name (its `name` property), the owner's labels and namespace,
// the owner's bundle, and the optional mount into the owner's workload.
type ConfigMapHandler struct{}

// CanHandle returns true for configmap trait type.
func (h *ConfigMapHandler) CanHandle(traitType string) bool {
	return traitType == "configmap"
}

// PropertySchema declares the configmap trait's user-facing properties: the
// configmap kind's, plus the ConfigMap's `name` and the optional `mountPath`.
func (h *ConfigMapHandler) PropertySchema() map[string]oam.PropertySchema {
	schema := maps.Clone((&components.ConfigMapHandler{}).PropertySchema())
	schema["name"] = oam.PropertySchema{Type: oam.PropertyTypeString, Required: true, Description: "Name of the trait's object: the ConfigMap is named <component>-<name>, and a reference writes that whole name. The volume it mounts is named <name>."}
	schema["mountPath"] = oam.PropertySchema{Type: oam.PropertyTypeString, Description: "Path at which the ConfigMap is mounted as a volume; when set, the named containers of the named workloads get the volume mount. workload and container say where; they apply only with mountPath, never to the ConfigMap itself."}
	maps.Copy(schema, targetProperties(true))
	return schema
}

// ValidateAndApplyDefaults rejects any rendering key for this no-rendering trait.
func (h *ConfigMapHandler) ValidateAndApplyDefaults(rendering map[string]any) (map[string]any, error) {
	if _, err := builtin.DecodeStrict[builtin.ConfigmapRendering](rendering); err != nil {
		return nil, errors.Wrap(err, "configmap rendering")
	}
	return rendering, nil
}

// Apply creates a ConfigMap resource and optionally wraps the component's config
// with a decorator that mounts the ConfigMap as a volume.
func (h *ConfigMapHandler) Apply(trait *oam.Trait, app *stack.Application, bundle *stack.Bundle) error {
	props := trait.Properties

	name, ok := props["name"].(string)
	if !ok || name == "" {
		return errors.New("required property 'name' missing or not a string")
	}
	if err := checkAuthoredObjectName("name", "the ConfigMap", name); err != nil {
		return err
	}
	objectName, err := traitObjectName(trait, app.Name, name)
	if err != nil {
		return err
	}
	// The name is claimed in the namespace the ConfigMap lands in: the Flux
	// namespace when the component's Flux object reads it (FluxNamespaceInput),
	// else the application's. The trait generates it.
	if err := trait.ClaimGeneratedObjectName(configMapKind, app.Namespace, objectName, "name", "ConfigMap", objectName); err != nil {
		return err
	}

	var mountPath string
	if mp, ok := props["mountPath"].(string); ok {
		mountPath = mp
	}
	spec, err := parseTargets("configmap", props, true)
	if err != nil {
		return err
	}
	if mountPath == "" {
		if err := refuseIdleTarget("configmap", spec, "mountPath"); err != nil {
			return err
		}
	}

	cm, err := components.ParseConfigMapProperties(props)
	if err != nil {
		return errors.Wrapf(err, "configmap trait %q", name)
	}
	cmConfig := &ConfigMapConfig{
		Name:           objectName,
		componentName:  app.Name,
		selectorLabels: trait.SelectorLabels(app.Name),
		ConfigMap:      cm,
	}
	subAppName, err := resolveSubApplicationName(trait, objectName)
	if err != nil {
		return err
	}
	cmApp := stack.NewApplication(subAppName, app.Namespace, cmConfig)
	bundle.Applications = append(bundle.Applications, cmApp)

	if mountPath != "" {
		app.Config = newConfigMapDecorator(app.Config, cmApp, objectName, name, mountPath, spec, trait.ComponentType(), nil)
	}

	return nil
}

// ConfigMapConfig implements stack.ApplicationConfig for configmap traits.
type ConfigMapConfig struct {
	// selectorLabels is oam.Trait.SelectorLabels, read at Apply.
	selectorLabels map[string]string
	// Name is the ConfigMap's name.
	Name          string
	componentName string
	// ConfigMap carries data, binaryData and immutable as the configmap kind
	// parses them; its Name and Namespace are unset.
	ConfigMap components.ConfigMapConfig
}

// ComponentName returns the OAM component this sub-app belongs to, for resource
// provenance attribution.
func (c *ConfigMapConfig) ComponentName() string { return c.componentName }

// FluxNamespaceInput names the ConfigMap, so it follows its component's Flux
// object to the Flux namespace when that object reads it (a helmrelease's
// valuesFrom). Satisfies pkg/oam.fluxNamespaceInput.
func (c *ConfigMapConfig) FluxNamespaceInput() (kind, name string) { return "ConfigMap", c.Name }

// ProducesFluxNamespaceInput is true: the trait creates the ConfigMap it
// names. Satisfies pkg/oam.fluxNamespaceProducer.
func (c *ConfigMapConfig) ProducesFluxNamespaceInput() bool { return true }

// IsFluxNamespaceInputObject is true: the ConfigMap is the trait's own object,
// with the content the author gave it, not one a controller makes.
// Satisfies pkg/oam.fluxNamespaceInputObject.
func (c *ConfigMapConfig) IsFluxNamespaceInputObject() bool { return true }

// Generate builds the ConfigMap through the kind's GenerateConfigMap, under
// the trait's name and with the owning component's labels. The name is Name,
// not the sub-application's: a consumer may name the sub-application apart
// (go-kure/launcher#787), and the mount and every reference go by Name. A
// config built directly without one is named after its application.
func (c *ConfigMapConfig) Generate(app *stack.Application) ([]*client.Object, error) {
	name := c.Name
	if name == "" {
		name = app.Name
	}
	return components.GenerateConfigMap(c.ConfigMap, name, app.Namespace, componentLabels(c.selectorLabels, c.componentName))
}

// ConfigMapDecorator wraps an ApplicationConfig to add a volume to the workloads its target names
// and a volumeMount to the containers it names.
type ConfigMapDecorator struct {
	decoratorBase
	ConfigMapName string
	MountPath     string
	// volumeName names the volume and its mounts when the ConfigMap's name does
	// not: the trait's `name`, where the ConfigMap is `<component>-<name>`.
	volumeName    string
	spec          targetSpec
	componentType string
	// specErr is a Target the constructor refused; Generate returns it.
	specErr error
	// objectApp is the trait's sub-application, whose namespace at Generate is
	// the ConfigMap's. nil on a decorator built by hand, which mounts an object
	// of a namespace it does not know.
	objectApp *stack.Application
}

// volume is the name of the volume the decorator adds.
func (d *ConfigMapDecorator) volume() string {
	if d.volumeName != "" {
		return d.volumeName
	}
	return d.ConfigMapName
}

// NewConfigMapDecorator wraps inner so the named ConfigMap is mounted at mountPath in the
// containers of the workloads target names. No target names none, which the omit rule accepts
// only for the one workload of a component and the main container of a webservice or worker
// (Target.ComponentType); several are read as one holding all their names. A target is held to
// the rules of a document's properties, and refused by Generate: a name used twice, or one with
// no mountPath to write. The namespace of the ConfigMap is not known here, so it is not
// compared with the workload's: a pod mounts a ConfigMap of its own namespace only.
func NewConfigMapDecorator(inner stack.ApplicationConfig, configMapName, mountPath string, target ...Target) stack.ApplicationConfig {
	t := mergeTargets(target)
	spec, err := t.spec("configmap", true)
	return newConfigMapDecorator(inner, nil, configMapName, "", mountPath, spec, t.ComponentType, err)
}

func newConfigMapDecorator(inner stack.ApplicationConfig, objectApp *stack.Application, configMapName, volumeName, mountPath string, spec targetSpec, componentType string, specErr error) stack.ApplicationConfig {
	dec := &ConfigMapDecorator{
		decoratorBase: decoratorBase{Inner: inner},
		objectApp:     objectApp,
		ConfigMapName: configMapName,
		volumeName:    volumeName,
		MountPath:     mountPath,
		spec:          spec,
		componentType: componentType,
		specErr:       specErr,
	}
	return wrapIfAugmenter(dec, inner)
}

// Generate calls the inner config's Generate, resolves the workloads and containers the
// target names among its objects, checks every one of them, and only then writes: a refusal
// leaves no pod half changed. A component that generates no workload is refused: the mount
// would otherwise apply to nothing.
func (d *ConfigMapDecorator) Generate(app *stack.Application) ([]*client.Object, error) {
	if d.specErr != nil {
		return nil, d.specErr
	}
	// Read now, not at construction: MountPath is a public field.
	if d.MountPath == "" {
		if err := refuseIdleTarget("configmap", d.spec, "mountPath"); err != nil {
			return nil, err
		}
	}
	objects, err := d.Inner.Generate(app)
	if err != nil {
		return nil, err
	}

	ctx := targetContext{
		trait: "configmap", component: decoratedComponent(d.decoratorBase, app), componentType: d.componentType,
		mainContainer: app.Name, what: []string{"mountPath"},
	}
	targets, err := d.spec.resolve(ctx, objects)
	if err != nil {
		return nil, err
	}
	for _, t := range targets {
		if err := d.check(app, t); err != nil {
			return nil, err
		}
	}
	for _, t := range targets {
		t.workload.podSpec.Volumes = append(t.workload.podSpec.Volumes, corev1.Volume{
			Name: d.volume(),
			VolumeSource: corev1.VolumeSource{
				ConfigMap: &corev1.ConfigMapVolumeSource{
					LocalObjectReference: corev1.LocalObjectReference{Name: d.ConfigMapName},
				},
			},
		})
		for _, container := range t.containers {
			container.VolumeMounts = append(container.VolumeMounts,
				corev1.VolumeMount{Name: d.volume(), MountPath: d.MountPath})
		}
	}

	return objects, nil
}

// check refuses what would make the pod invalid or the volume silently not the one written,
// for one workload and the containers of it the mount goes to.
func (d *ConfigMapDecorator) check(app *stack.Application, t resolvedTarget) error {
	if d.objectApp != nil && d.MountPath != "" {
		if err := checkPodNamespace(t, app.Namespace, d.objectApp.Namespace, "configmap mountPath", "mounts", "ConfigMap", d.ConfigMapName,
			"leave mountPath out (with any workload and container), or write the ConfigMap and its mount in the workload's own manifests"); err != nil {
			return err
		}
	}
	hint := "rename the configmap via the 'name' property"
	if err := checkStatefulSetClaimTemplate(t.workload.object, d.volume(), "configmap mountPath", hint); err != nil {
		return err
	}
	if err := checkVolumeCollision(t.workload.podSpec, d.volume(), "configmap mountPath", hint); err != nil {
		return err
	}
	for _, container := range t.containers {
		if err := checkContainerMountPath(container, d.MountPath,
			"configmap mountPath", "change the mountPath or the colliding volume's mount"); err != nil {
			return errors.Errorf("%w (container %q of %s/%s)", err, container.Name, t.workload.kind, t.workload.name)
		}
	}
	return nil
}
