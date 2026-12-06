package model

import (
	"github.com/go-kure/launcher/pkg/oam"
)

// TraitKind is the document kind of a configuration-defined trait.
const TraitKind = "Trait"

// SupportsAny is the one entry of spec.supports that names every component type. It is
// alone in the list. No component type can be written `*`, so it never names a real type.
const SupportsAny = "*"

// Trait is one configuration-defined trait: a YAML document that names the component types
// it supports, declares inputs, computes values with CEL, and lists the parts it expands to
// where a component carries it. It shares the metadata, the CEL environment, the inputs, the
// values and the parts with a Model, and has no outputs: a trait publishes no record for
// another component to read. A decoded Trait is plain data. Loading checks its shape and
// never evaluates an expression, and nothing registers or runs it yet.
type Trait struct {
	APIVersion string    `yaml:"apiVersion"`
	Kind       string    `yaml:"kind"`
	Metadata   Metadata  `yaml:"metadata"`
	Spec       TraitSpec `yaml:"spec"`
}

// TraitSpec is the body of a trait. The fields are those of Spec, in document order, except
// that Supports is added and Outputs is not there, so a document that writes `outputs` is
// refused as an unknown field.
type TraitSpec struct {
	// CELEnv pins the CEL environment. It must be CELEnvV1.
	CELEnv string `yaml:"celEnv"`
	// Supports lists the component types the trait may be attached to, as the author writes
	// them in app.yaml (`webservice`) or as a member type (`role-deployment`): bare type names
	// with no version. It is required. A trait that fits every component writes the one
	// entry SupportsAny, alone.
	Supports []string `yaml:"supports"`
	// Inputs maps an input name to the schema of the trait property it declares. An input
	// may not state boundedBy, as an input of a model may not.
	Inputs map[string]oam.PropertySchema `yaml:"inputs,omitempty"`
	// Exclusive lists groups of top-level input names of which a component sets at most one,
	// with the shape and the rules of Spec.Exclusive.
	Exclusive []oam.ExclusiveGroup `yaml:"exclusive,omitempty"`
	// Values are computed in order. A value reads inputs and earlier values only.
	Values []Value `yaml:"values,omitempty"`
	// Parts are the components and traits the trait expands to.
	Parts []Part `yaml:"parts"`
}
