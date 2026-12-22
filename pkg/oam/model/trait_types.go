package model

import (
	"github.com/go-kure/launcher/pkg/oam"
)

// TraitKind is the document kind of a configuration-defined trait.
const TraitKind = "Trait"

// SupportsAny is the one entry of spec.supports that names every Component Kind. It is
// alone in the list. No Component Kind can be written `*`, so it never names a real Kind.
const SupportsAny = "*"

// Trait is one configuration-defined trait: a YAML document that names the Component Kinds
// it supports, declares inputs, computes locals with CEL, and lists the components it expands
// to where a component carries it. It shares the metadata, the CEL environment, the inputs, the
// locals and the components with a Model, and has no outputs: a trait publishes no record for
// another component to read. A decoded Trait is plain data. Loading checks its shape and
// never evaluates an expression. Registry.RegisterTrait registers it, and TraitRule runs it.
type Trait struct {
	APIVersion string    `yaml:"apiVersion"`
	Kind       string    `yaml:"kind"`
	Metadata   Metadata  `yaml:"metadata"`
	Spec       TraitSpec `yaml:"spec"`
}

// Identity returns the identity of the trait as written in its metadata.
func (t *Trait) Identity() oam.TypeID {
	return oam.TypeID{Name: t.Metadata.Name, Version: t.Metadata.Version}
}

// Key returns the registry key of the trait: its identity with the version in the canonical
// form, as Model.Key gives, so `v2`, `v2.0` and `v2.0.0` are one trait.
func (t *Trait) Key() string {
	return t.Identity().Canonical().String()
}

// TraitSpec is the body of a trait. The fields are those of Spec, in document order, except
// that Supports is added and Outputs is not there, so a document that writes `outputs` is
// refused as an unknown field.
type TraitSpec struct {
	// CELEnv pins the CEL environment. It must be CELEnvV1.
	CELEnv string `yaml:"celEnv"`
	// Supports lists the Component Kinds the trait may be attached to, as the author writes
	// them in app.yaml (`webservice`) or as a member Component Kind (`role-deployment`):
	// bare type names with no version. It is required. A trait that fits every component
	// writes the one entry SupportsAny, alone.
	Supports []string `yaml:"supports"`
	// Inputs maps an input name to the schema of the trait property it declares. An input
	// may not state boundedBy, as an input of a model may not.
	Inputs map[string]oam.PropertySchema `yaml:"inputs,omitempty"`
	// Exclusive lists groups of top-level input names of which a component sets at most one,
	// with the shape and the rules of Spec.Exclusive.
	Exclusive []oam.ExclusiveGroup `yaml:"exclusive,omitempty"`
	// Locals are computed in order. A local reads inputs and earlier locals only.
	Locals []Local `yaml:"locals,omitempty"`
	// Components are the components the trait expands to. They are components only: an entry of
	// a Trait Kind is refused when the trait is registered.
	Components []Component `yaml:"components"`
	// CarrierTraits are the traits the trait asks for on the component that carries it, each of
	// a Trait Kind the way an entry of spec.components is of a Component Kind. A name that is
	// both a Component Kind and a Trait Kind (configmap, secret, certificate) is the component in
	// Components and the trait here. It may be left out when Components names at least one entry.
	CarrierTraits []CarrierTrait `yaml:"carrierTraits,omitempty"`
}

// CarrierTrait is one built-in or declared trait that a trait asks for on its carrier: the
// component the trait is attached to. It is built where a component is, with the same `when` and
// property expressions, and is not repeated: a carrier trait has no forEach, no name, no traits
// and no annotations, so a document that writes one is refused as an unknown field.
type CarrierTrait struct {
	// ID names the carrier trait. It is a CEL identifier, unique among the ids of the components
	// and of the carrier traits of the document, and it names the trait in an error.
	ID string `yaml:"id"`
	// Type is the full identity of the Trait Kind: `name@version`. It is resolved as a Trait
	// Kind only.
	Type string `yaml:"type"`
	// When is an optional expression. The trait is asked for only when it is true. It has the
	// grammar and the scope of Component.When.
	When string `yaml:"when,omitempty"`
	// Properties are the trait properties. Strings may hold `${ }` expressions.
	Properties map[string]any `yaml:"properties,omitempty"`
}
