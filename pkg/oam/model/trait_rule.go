package model

import (
	"fmt"
	"slices"
	"strings"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// TraitRule is the trait lowering rule of one `kind: Trait` document: a trait of its type, on a
// component, lowers to the components of its spec.components and the traits of its carrier traits.
// A Registry makes it. It is safe for concurrent use, and the trait it was made from must not
// change.
//
// It builds the document with the machinery of a model rule (Rule.renderFor), so the limits of
// the build, the names of the components and the queries about them are those of a model. What
// differs is the element: the properties are those of the trait, and `self` is the component that
// carries the trait.
type TraitRule struct {
	t *Trait
	r *Rule // the model the trait is built as: its components, and its carrier traits (traitModel)
	// inputs is the published copy of the trait's inputs: the document's own, with the bounds
	// derived for an input that is the whole value of one property of one entry (derivedInputs).
	inputs map[string]oam.PropertySchema
}

// traitModel is the model a trait is built as. It has the inputs, locals and components of the
// trait, publishes nothing, and carries the carrier traits where the compile and the expansion read
// them. Its Kind is TraitKind.
func traitModel(t *Trait) *Model {
	return &Model{
		APIVersion: t.APIVersion,
		Kind:       TraitKind,
		Metadata:   t.Metadata,
		Spec: Spec{
			Inputs:        t.Spec.Inputs,
			Locals:        t.Spec.Locals,
			Checks:        t.Spec.Checks,
			Outputs:       map[string]string{},
			Exclusive:     t.Spec.Exclusive,
			Components:    t.Spec.Components,
			carrierTraits: t.Spec.CarrierTraits,
		},
	}
}

// CompileTrait compiles t as a Registry does, as the model it is built as, so that the result can be
// given to (*Compiled).ManifestInlines with a TraitScope. It registers nothing.
func CompileTrait(t *Trait) (*Compiled, error) { return Compile(traitModel(t)) }

// TraitScope is the Scope a lowering builds for t written with properties on the component named
// carrier, in the application named application: Inputs holds every input as properties writes
// it, filled with the defaults at every depth (an explicit null reads as absent and never
// overwrites a default; every declared field of a written object is there, null where it has
// neither a value nor a default), and Self names the carrier and the application, its Selector
// nil (set it where the transform's domain is not the default). Ctx is nil: set it to
// stop a call early. The limits of the build are those of the call that takes the scope.
//
// It validates nothing: not the properties against the inputs, not the exclusive groups, and not
// whether t supports the carrier's type. It merges no capability binding either, which the engine
// does before it lowers a trait, so an input that only a binding supplies reads as null here:
// pass the properties as the engine hands them to the rule where that matters. properties is not
// changed.
func TraitScope(t *Trait, properties map[string]any, carrier, application string) Scope {
	inputs, record := scopeInputs(t.Spec.Inputs, properties)
	return Scope{Inputs: inputs, Self: Self{Name: carrier, Application: application}, filled: record}
}

// TraitType is the registry key of the trait.
func (r *TraitRule) TraitType() string { return r.t.Key() }

// PropertySchema publishes the inputs of the trait as the schema of its properties. An input
// that is the whole value of one property of one entry of spec.components carries that property's
// boundedBy classes, and no other input carries any (go-kure/launcher#1922).
func (r *TraitRule) PropertySchema() map[string]oam.PropertySchema { return r.inputs }

// ExclusiveProperties (oam.ExclusivePropertiesProvider) publishes the groups of spec.exclusive.
func (r *TraitRule) ExclusiveProperties() []oam.ExclusiveGroup { return r.t.Spec.Exclusive }

// ReadsClassAliases (oam.ClassAliasReader) asks for the alias of a class input as the component
// writes it: the trait hands its inputs to the traits it emits, on its parts or as carrier
// traits, which resolve the alias.
func (*TraitRule) ReadsClassAliases() bool { return true }

// EmitsAuthoredTraits (oam.AuthoredTraitEmitter) reports that the traits a trait document
// writes, on its parts or as carrier traits, may not set a platform-reserved key.
func (*TraitRule) EmitsAuthoredTraits() bool { return true }

// ContractMetadata (oam.ContractDescriber) gives the family and the version the trait's metadata
// declares, with the version in the canonical form of its registry key, so the rule's identity in
// Origin.Rule names the version once. A trait states no Level.
func (r *TraitRule) ContractMetadata() oam.ContractMetadata {
	id := r.t.Identity().Canonical()
	return oam.ContractMetadata{Family: id.Name, Version: id.Version}
}

// supportsType reports whether the list names the carrier by one of its types: the entry
// SupportsAny names every carrier, and any other entry is a bare type name. An empty type names
// nothing. A versioned type (`name@version`, the key of a model) is named by its qualified name
// and by its short name, and never by its version.
func supportsType(supports []string, types ...string) bool {
	if slices.Contains(supports, SupportsAny) {
		return true
	}
	for _, typ := range types {
		name, _, _ := strings.Cut(typ, "@")
		if name == "" {
			continue
		}
		short := oam.TypeID{Name: name}.ShortName()
		if slices.Contains(supports, name) || slices.Contains(supports, short) {
			return true
		}
	}
	return false
}

// LowerTrait expands one trait into the components of its spec.components and the traits of its
// carrier traits. The carrier is lctx.Component: the component the trait is written on, as the
// engine holds it when it lowers the trait. An input the trait does not set takes its default. An
// emitted component is named "<carrier>-<name>" by the allocator of the run, as one of a model is.
// Component Kinds and Trait Kinds stay as the document wrote them: the engine lowers them in the
// next round, and the policy judges each trait the document writes
// (oam.Transformer.recordRuleTraits), because the rule is registered as no built-in of launcher's.
func (r *TraitRule) LowerTrait(trait *oam.Trait, lctx oam.LoweringContext) (oam.LoweringResult, error) {
	carrier := lctx.Component
	if carrier == nil {
		return oam.LoweringResult{}, errors.Errorf("model: %s: no carrier in the lowering context", r.t.Key())
	}
	// The type the author wrote and the member type the trait lands on are both named in the
	// refusal, so that an author reads the list in the names the author knows.
	authored := lctx.Origin.ComponentType
	if !supportsType(r.t.Spec.Supports, authored, carrier.Type) {
		shown, member := carrier.Type, ""
		if authored != "" {
			shown = authored
			if authored != carrier.Type {
				member = fmt.Sprintf(" (member %q)", carrier.Type)
			}
		}
		return oam.LoweringResult{}, errors.Errorf("model: %s: component %q of Component Kind %q%s does not support this trait; supported Component Kinds: %s",
			r.t.Key(), carrier.Name, shown, member, strings.Join(r.t.Spec.Supports, ", "))
	}
	self := Self{Name: carrier.Name, Application: lctx.Application(), Selector: carrier.SelectorLabels()}
	exp, budget, err := r.r.renderFor(carrier.Name, trait.Properties, self, lctx)
	if err != nil {
		return oam.LoweringResult{}, err
	}
	if err := r.r.emit(exp, budget, lctx); err != nil {
		return oam.LoweringResult{}, err
	}
	return oam.LoweringResult{Components: exp.comps, Traits: exp.traits}, nil
}
