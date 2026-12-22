package oam

import "github.com/go-kure/launcher/pkg/errors"

// ModelEmit is what TransformContext.EmitHook is told about one component that a
// configuration-defined model emitted (go-kure/launcher#1261).
type ModelEmit struct {
	// Model is the registry key of the model: its name and canonical version.
	Model string
	// ComponentID is the id of the entry of the model's spec.components that gave the component.
	// A forEach entry gives one component for each element, all with the same ComponentID.
	ComponentID string
	// Type is the component type as the model wrote it, before the next lowering round
	// resolves it.
	Type string
	// Name is the name the build gave the component.
	Name string
	// Properties are the evaluated properties of the component. Every map, slice and array
	// in them is copied, so a change to one does not reach the build. A pointer or a struct
	// in them is not followed: what it refers to is shared, so a hook must not change that.
	Properties map[string]any
	// Traits are the traits the model emitted the component with, in the order of the
	// spec.components entry: each has the type as the model wrote it and the evaluated
	// properties, and a trait whose when is false is not among them. A trait forwarded from the
	// model component is not among them either: it is on the component the consumer authored. A
	// trait here holds its Type and Properties only. It is nil where there are none. The list and
	// the trait properties are copied, and other values in them shared, as for Properties.
	Traits []Trait
}

// EmitModelComponent tells the EmitHook of the run about one component that the model rule of
// model emitted for an entry of spec.components. It reports that entry's component, never the
// model component, the one whose type is the model: componentID is the id of the entry. It
// returns the hook's error wrapped with the model and the entry, and does nothing where no hook
// is set. Only a model rule calls it: a Go rule is never reported to the hook.
func (l LoweringContext) EmitModelComponent(model, componentID string, comp Component) error {
	if l.Namer == nil || l.Namer.emit == nil {
		return nil
	}
	var traits []Trait
	for _, t := range comp.Traits {
		traits = append(traits, Trait{Type: t.Type, Properties: copyPropertyMap(t.Properties)})
	}
	err := l.Namer.emit(ModelEmit{
		Model:       model,
		ComponentID: componentID,
		Type:        comp.Type,
		Name:        comp.Name,
		Properties:  copyPropertyMap(comp.Properties),
		Traits:      traits,
	})
	if err != nil {
		return errors.Wrapf(err, "emit hook: %s: spec.components entry %q", model, componentID)
	}
	return nil
}
