package model

import (
	"github.com/go-kure/launcher/pkg/oam"
)

// Kind is the document kind of a configuration-defined component model.
const Kind = "Model"

// CELEnvV1 is the only CEL environment a model may pin in release one. The value
// names a fixed function set: the CEL standard library plus the strings (version 5),
// lists (version 3) and bindings (version 1) extensions of cel-go. A golden file pins
// the function list, so a model written today means the same later.
const CELEnvV1 = "1"

// Model is one configuration-defined component model: a YAML document that
// declares inputs, computes values with CEL, and lists the parts (components and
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
	// CELEnv pins the CEL environment. It must be CELEnvV1.
	CELEnv string `yaml:"celEnv"`
	// Inputs maps an input name to the schema of the component property it
	// declares. The rule publishes it as its own property schema.
	Inputs map[string]oam.PropertySchema `yaml:"inputs,omitempty"`
	// Values are computed in order. A value reads inputs and earlier values only.
	Values []Value `yaml:"values,omitempty"`
	// Outputs maps an output key to the one read of the name of a record of a part
	// (`${ parts.<id>.name }` or `${ parts.<id>.<key>.name }`) the model publishes under
	// that key. The key is mandatory: nil (left out, or null) is refused when the model is
	// registered, and an empty mapping says the model publishes nothing.
	Outputs map[string]string `yaml:"outputs"`
	// Exclusive lists groups of top-level input names of which a component sets at most one.
	// It takes the shape and the rules of oam.PropertySchema.Exclusive, with one difference: a
	// group's Required is refused, because the engine enforces at most one at a top level and
	// leaves "at least one" to the document. A group is checked on what the author wrote, so an
	// input that only has a default does not count as set. The rule publishes the groups
	// (oam.ExclusivePropertiesProvider), so the engine refuses a component that sets two keys of
	// a group before any part is evaluated, naming both keys.
	Exclusive []oam.ExclusiveGroup `yaml:"exclusive,omitempty"`
	// Parts are the components and traits the model expands to.
	Parts []Part `yaml:"parts"`
	// TraitsTo lists the ids of the parts that take the traits of the model's component: one of
	// them is emitted in any render, and it receives every trait that is not object-wide
	// (oam.IsObjectWideTrait). Left out, or null, the model takes the object-wide traits only.
	// An empty list, an id of no part, a repeated id and a forEach part are refused.
	TraitsTo []string `yaml:"traitsTo,omitempty"`

	// carrierTraits are the carrier traits of a trait document, which the rule of a trait
	// builds its model from (traitModel). It is no field of the format: a model document never
	// decodes it, so a model that writes `carrierTraits` is refused as an unknown field.
	carrierTraits []CarrierTrait
}

// Value is one named, computed value.
type Value struct {
	Name string `yaml:"name"`
	// Expr is a `${ }` expression text. Loading does not compile it.
	Expr string `yaml:"expr"`
}

// Part is one emitted component. A part may repeat (ForEach), may be skipped
// (When), and carries the traits and annotations of the component it emits.
type Part struct {
	// ID names the part inside the model. It is a CEL identifier, because other
	// parts read `parts.<id>`.
	ID string `yaml:"id"`
	// Name is an optional expression for the component name.
	Name string `yaml:"name,omitempty"`
	// Type is the full identity of the emitted component type: `name@version`.
	Type string `yaml:"type"`
	// When is an optional expression. The part is emitted only when it is true.
	When string `yaml:"when,omitempty"`
	// ForEach repeats the part once per element of a list.
	ForEach *ForEach `yaml:"forEach,omitempty"`
	// Properties are the component properties. Strings may hold `${ }` expressions.
	Properties map[string]any `yaml:"properties,omitempty"`
	Traits     []PartTrait    `yaml:"traits,omitempty"`
	// Annotations are the component annotations.
	Annotations map[string]string `yaml:"annotations,omitempty"`
}

// ForEach repeats a part. In is an expression that yields a list. As names the
// loop variable inside the part.
type ForEach struct {
	As string `yaml:"as"`
	In string `yaml:"in"`
}

// PartTrait is one trait on an emitted component. Type is the full identity of
// the trait type: `name@version`.
type PartTrait struct {
	Type string `yaml:"type"`
	// When is an optional expression. The trait is emitted only when it is true. It has the
	// grammar and the scope of Part.When: one `${ }` hole that gives a bool, no loop variable.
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
