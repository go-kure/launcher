package model

import (
	"github.com/go-kure/launcher/pkg/oam"
)

// Kind is the document kind of a configuration-defined component model.
const Kind = "Model"

// Model is one configuration-defined component model: a YAML document that
// declares inputs, computes locals with CEL, and lists the components (with their
// traits) it expands to. A decoded Model is plain data. Loading checks its shape
// and never evaluates an expression.
type Model struct {
	APIVersion string   `yaml:"apiVersion"`
	Kind       string   `yaml:"kind"`
	Metadata   Metadata `yaml:"metadata"`
	Spec       Spec     `yaml:"spec"`
}

// Metadata names the model. Name is `<name>.<domain>` and Version is
// `v<major>[.<minor>[.<patch>]]`, both under the type identity grammar of
// pkg/oam (oam.ValidateTypeIdentity).
type Metadata struct {
	Name    string `yaml:"name"`
	Version string `yaml:"version"`
}

// Spec is the body of a model.
type Spec struct {
	// Inputs maps an input name to the schema of the component property it
	// declares. The rule publishes it as its own property schema.
	Inputs map[string]oam.PropertySchema `yaml:"inputs,omitempty"`
	// Locals are computed in order. A local reads inputs and earlier locals only.
	Locals []Local `yaml:"locals,omitempty"`
	// Checks must each be true, or the build fails with their messages. A check reads inputs,
	// self and locals, and runs after the last local.
	Checks []Check `yaml:"checks,omitempty"`
	// Outputs maps an output key to the one read of the name of a record of an entry of
	// spec.components (`${ components.<id>.name }` or `${ components.<id>.<key>.name }`) the
	// model publishes under that key. The key is mandatory: nil (left out, or null) is refused when the model is
	// registered, and an empty mapping says the model publishes nothing.
	Outputs map[string]string `yaml:"outputs"`
	// Exclusive lists groups of top-level input names of which a component sets at most one.
	// It takes the shape and the rules of oam.PropertySchema.Exclusive, with one difference: a
	// group's Required is refused, because the engine enforces at most one at a top level and
	// leaves "at least one" to the document. A group is checked on what the author wrote, so an
	// input that only has a default does not count as set. The rule publishes the groups
	// (oam.ExclusivePropertiesProvider), so the engine refuses a component that sets two keys of
	// a group before any entry of spec.components is evaluated, naming both keys.
	Exclusive []oam.ExclusiveGroup `yaml:"exclusive,omitempty"`
	// Components are the components the model expands to, with their traits.
	Components []Component `yaml:"components"`
	// TraitsTo lists the ids of the entries of spec.components that take the traits of the
	// model component: one of them is emitted in any render, and it receives every trait that is
	// not object-wide (oam.IsObjectWideTrait). Left out, or null, the model takes the
	// object-wide traits only. An empty list, an id of no entry, a repeated id and a forEach
	// entry are refused.
	TraitsTo []string `yaml:"traitsTo,omitempty"`

	// carrierTraits are the carrier traits of a trait document, which the rule of a trait
	// builds its model from (traitModel). It is no field of the format: a model document never
	// decodes it, so a model that writes `carrierTraits` is refused as an unknown field.
	carrierTraits []CarrierTrait
}

// Local is one named, computed value.
type Local struct {
	Name string `yaml:"name"`
	// Expr is a `${ }` expression text. Loading does not compile it.
	Expr string `yaml:"expr"`
}

// Check is one condition of a document and what to tell the user when it does not hold.
type Check struct {
	// Expr is a `${ }` expression text that gives a bool. Loading does not compile it.
	Expr string `yaml:"expr"`
	// Message is plain text: it holds no `${ }`.
	Message string `yaml:"message"`
}

// Component is one entry of spec.components. It may repeat (ForEach), may be skipped
// (When), and carries the traits and annotations of the component it emits.
type Component struct {
	// ID names the entry inside the model. It is a CEL identifier, because other
	// entries read `components.<id>`.
	ID string `yaml:"id"`
	// Name is an optional expression for the component name.
	Name string `yaml:"name,omitempty"`
	// Type is the full identity of the emitted Component Kind: `name@version`.
	Type string `yaml:"type"`
	// When is an optional expression. The component is emitted only when it is true.
	When string `yaml:"when,omitempty"`
	// ForEach repeats the entry once per element of a list.
	ForEach *ForEach `yaml:"forEach,omitempty"`
	// Properties are the component properties. Strings may hold `${ }` expressions.
	Properties map[string]any   `yaml:"properties,omitempty"`
	Traits     []ComponentTrait `yaml:"traits,omitempty"`
	// Annotations are the component annotations.
	Annotations map[string]string `yaml:"annotations,omitempty"`
}

// ForEach repeats an entry of spec.components. In is an expression that yields a list. As
// names the loop variable inside the entry.
type ForEach struct {
	As string `yaml:"as"`
	In string `yaml:"in"`
}

// ComponentTrait is one trait on an emitted component. Type is the full identity of
// the Trait Kind: `name@version`.
type ComponentTrait struct {
	Type string `yaml:"type"`
	// When is an optional expression. The trait is emitted only when it is true. It has the
	// grammar and the scope of Component.When: one `${ }` hole that gives a bool, no loop
	// variable.
	When       string         `yaml:"when,omitempty"`
	Properties map[string]any `yaml:"properties,omitempty"`
}

// Identity returns the identity of the model as written in its metadata.
func (m *Model) Identity() oam.TypeID {
	return oam.TypeID{Name: m.Metadata.Name, Version: m.Metadata.Version}
}

// Key returns the registry key of the model: its identity with the version in the
// canonical form, so `v2`, `v2.0` and `v2.0.0` are one model. The type registry
// returns a version as it was registered (go-kure/launcher#1289), so any
// comparison or storage goes through this form.
func (m *Model) Key() string {
	return m.Identity().Canonical().String()
}
