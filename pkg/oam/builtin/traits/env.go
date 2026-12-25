package traits

import (
	"maps"
	"slices"

	"github.com/go-kure/kure/pkg/stack"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

// EnvHandler handles OAM env traits (go-kure/launcher#102).
//
// The trait carries one entry of the component's own `env` property, `name` and
// `value` or `valueFrom`, and writes it into each container its `workload` and
// `container` properties name (target.go). The entry is read with the component's own
// parser, so it means what it means on a component. `fileKeyRef` is refused: the
// entry reads a file from a volume the trait would have to check.
//
// A variable is set once. A name the container already has is refused, whether the
// component built it (a launcher kind, a manifests source or a chart) or an earlier env
// trait wrote it, and the refusal names both writers. Either order of the traits is
// refused alike. The check reads the names of the container's typed `env`; it never
// reads or prints a value. A trait writes no policy default: it adds no container, and
// the pod check after the trait (pkg/oam/builtin/traits/pod_check.go) applies none.
type EnvHandler struct{}

// CanHandle returns true for the "env" trait type.
func (h *EnvHandler) CanHandle(traitType string) bool { return traitType == "env" }

// PropertySchema declares the entry's own properties and the two target fields.
// `fileKeyRef` stays in the schema, as an object with no checked content and no feature
// gate, so a document that writes one reaches the refusal that says why.
func (h *EnvHandler) PropertySchema() map[string]oam.PropertySchema {
	props := components.EnvEntrySchema().Properties
	valueFrom := props["valueFrom"]
	valueFrom.Properties["fileKeyRef"] = oam.PropertySchema{
		Type:                 oam.PropertyTypeObject,
		AdditionalProperties: true,
		Description:          "Not supported in a trait: the trait would have to check the volume the file is read from. Set it on the component, or use a Secret or ConfigMap key.",
	}
	props["valueFrom"] = valueFrom
	maps.Copy(props, targetProperties(true))
	return props
}

// Apply reads the target and the entry and wraps app.Config with a decorator that writes
// the entry into the named containers at Generate.
func (h *EnvHandler) Apply(trait *oam.Trait, app *stack.Application, _ *stack.Bundle) error {
	spec, entry, err := readEntryTrait("env", h, trait, true)
	if err != nil {
		return err
	}
	if valueFrom, _ := entry["valueFrom"].(map[string]any); valueFrom["fileKeyRef"] != nil {
		return errors.New("env: valueFrom.fileKeyRef is not supported in a trait; set it on the component, or use a Secret or ConfigMap key")
	}
	variable, err := components.ParseEnvEntry(entry)
	if err != nil {
		return errors.Errorf("env: %w", err)
	}
	app.Config = wrapIfAugmenter(&envEntryConfig{
		decoratorBase: decoratorBase{Inner: app.Config},
		trait:         "env", spec: spec, componentType: trait.ComponentType(),
		variable: variable.Name,
		write:    func(c *corev1.Container) { c.Env = append(c.Env, *variable.DeepCopy()) },
	}, app.Config)
	return nil
}

// EnvFromHandler handles OAM envFrom traits (go-kure/launcher#102).
//
// The trait carries one entry of the component's own `envFrom` property, a `configMapRef`
// or a `secretRef` with an optional `prefix`, and appends it to the `envFrom` of each
// container its `workload` and `container` properties name. It makes no collision check:
// the keys a ConfigMap or Secret holds are not known when the document is built, and
// Kubernetes lets an explicit `env` variable win over an imported key of the same name.
type EnvFromHandler struct{}

// CanHandle returns true for the "env-from" trait type. The type is hyphenated, as every
// multi-word trait type is: a type is its own identity label, which has no capitals.
func (h *EnvFromHandler) CanHandle(traitType string) bool { return traitType == "env-from" }

// PropertySchema declares the entry's own properties and the two target fields.
func (h *EnvFromHandler) PropertySchema() map[string]oam.PropertySchema {
	props := components.EnvFromEntrySchema().Properties
	maps.Copy(props, targetProperties(true))
	return props
}

// ExclusiveProperties implements oam.ExclusivePropertiesProvider: the entry has exactly
// one of the two refs, as on the component.
func (h *EnvFromHandler) ExclusiveProperties() []oam.ExclusiveGroup {
	return components.EnvFromEntrySchema().Exclusive
}

// Apply reads the target and the entry and wraps app.Config with a decorator that appends
// the entry to the named containers at Generate.
func (h *EnvFromHandler) Apply(trait *oam.Trait, app *stack.Application, _ *stack.Bundle) error {
	spec, entry, err := readEntryTrait("env-from", h, trait, true)
	if err != nil {
		return err
	}
	source, err := components.ParseEnvFromEntry(entry)
	if err != nil {
		return errors.Errorf("env-from: %w", err)
	}
	app.Config = wrapIfAugmenter(&envEntryConfig{
		decoratorBase: decoratorBase{Inner: app.Config},
		trait:         "env-from", spec: spec, componentType: trait.ComponentType(),
		write: func(c *corev1.Container) { c.EnvFrom = append(c.EnvFrom, *source.DeepCopy()) },
	}, app.Config)
	return nil
}

// entryTraitHandler is a handler of a trait that carries one entry: it publishes the
// schema of the trait's properties, which readEntryTrait holds them to.
type entryTraitHandler interface {
	oam.TraitHandler
	PropertySchema() map[string]oam.PropertySchema
}

// readEntryTrait reads the target of a trait that carries one entry, and the entry: the
// properties that are not the target fields. A key that is neither a property of the trait
// nor engine-owned (oam.IsEngineTraitProperty) is refused by name, so a typo is not read as
// an entry with the field left out.
//
// The properties are then held to the handler's schema (oam.ValidateTraitProperties) and
// read from its normalised copy. They are the document's merged with a profile rendering,
// which the document check never saw, so a key the rendering put beside a selector would
// otherwise be dropped by the entry's parser (go-kure/launcher#102).
//
// takesContainer is whether the trait has a `container` property. A trait that adds a
// container (sidecar, init-container) takes a `workload` only, so `container` reaches the
// unknown-property refusal on it.
func readEntryTrait(name string, handler entryTraitHandler, trait *oam.Trait, takesContainer bool) (targetSpec, map[string]any, error) {
	known := handler.PropertySchema()
	for _, key := range slices.Sorted(maps.Keys(trait.Properties)) {
		if _, ok := known[key]; !ok && !oam.IsEngineTraitProperty(key) {
			return targetSpec{}, nil, errors.Errorf("%s: unknown property %q", name, key)
		}
	}
	props, err := oam.ValidateTraitProperties(handler, trait.Properties)
	if err != nil {
		return targetSpec{}, nil, errors.Errorf("%s: %w", name, err)
	}
	spec, err := parseTargets(name, props, takesContainer)
	if err != nil {
		return targetSpec{}, nil, err
	}
	entry := make(map[string]any, len(props))
	for key, value := range props {
		if key != "workload" && key != "container" && !oam.IsEngineTraitProperty(key) {
			entry[key] = value
		}
	}
	return spec, entry, nil
}

// envWriter records that a trait, env or secret, sets variable in the containers spec
// names. It is how a later trait tells its collision with an earlier trait from one with
// the component.
type envWriter struct {
	variable string
	spec     targetSpec
	trait    string
}

// envWriterReporter is implemented by the config an env or secret trait puts in place, and
// forwarded by decoratorBase, so the writers of every such trait inside a config are one
// call.
type envWriterReporter interface {
	EnvWriters() []envWriter
}

// envEntryConfig wraps an ApplicationConfig and writes one env or envFrom entry into the
// containers its target names, after the inner config generated.
type envEntryConfig struct {
	decoratorBase
	trait         string
	spec          targetSpec
	componentType string
	// variable is the env name the entry sets; "" for an envFrom entry, which has no
	// name to collide on.
	variable string
	// write adds a copy of the entry to a container.
	write func(*corev1.Container)
}

// EnvWriters adds this trait's variable to what the configs inside it report.
func (c *envEntryConfig) EnvWriters() []envWriter {
	writers := c.decoratorBase.EnvWriters()
	if c.variable == "" {
		return writers
	}
	return append(slices.Clone(writers), envWriter{variable: c.variable, spec: c.spec, trait: c.trait})
}

// Generate resolves the target among the objects the inner config generated and writes the
// entry into each container it names.
func (c *envEntryConfig) Generate(app *stack.Application) ([]*client.Object, error) {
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
		for _, container := range t.containers {
			if c.variable != "" && setsVariable(container, c.variable) {
				return nil, c.collision(ctx, objs, t.workload, container)
			}
			c.write(container)
		}
	}
	return objs, nil
}

// setsVariable reports whether the container's env holds a variable of that name.
func setsVariable(container *corev1.Container, name string) bool {
	return slices.ContainsFunc(container.Env, func(e corev1.EnvVar) bool { return e.Name == name })
}

// collision is the refusal of a variable the container already has.
func (c *envEntryConfig) collision(ctx targetContext, objs []*client.Object, w workloadRef, container *corev1.Container) error {
	first := firstWriter(ctx, objs, c.decoratorBase.EnvWriters(), c.variable, container)
	return errors.Errorf("env: variable %s is set by %s and by this env trait in container %q of %s/%s; a variable is set once, so rename one of them or drop one",
		c.variable, first, container.Name, w.kind, w.name)
}

// firstWriter names who set variable in the container before this trait: an earlier trait
// among writers that targets the container, else the component, whose launcher kind,
// manifests source or chart built it. Each earlier trait's target is resolved against the
// same objects, so a match is the same container, not the same name.
func firstWriter(ctx targetContext, objs []*client.Object, writers []envWriter, variable string, container *corev1.Container) string {
	for _, w := range writers {
		if w.variable != variable {
			continue
		}
		targets, err := w.spec.resolve(ctx, objs)
		if err != nil {
			continue
		}
		for _, t := range targets {
			if slices.Contains(t.containers, container) {
				return "an earlier " + w.trait + " trait"
			}
		}
	}
	return "the component"
}
