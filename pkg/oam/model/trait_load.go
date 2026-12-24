package model

import (
	"reflect"
	"strconv"
	"strings"

	"github.com/go-kure/launcher/pkg/oam"
)

// LoadTrait decodes one trait document and checks its shape. It never compiles or evaluates
// an expression, and it registers nothing. It decodes and refuses as Load does: strictly, with
// an unknown field refused with its name and line (so `outputs`, which a trait does not have, is
// refused), and with the same refusals of a second document, anchors, aliases, merge keys, null
// entries and duplicate keys. LoadTrait returns the first failure, and a nil trait with it. The
// failure of a decoded document wraps ErrInvalid and names the field. The checks run in this
// order: the YAML, apiVersion and kind checks, the null and duplicate-key checks, the metadata,
// spec.supports, the inputs in alphabetical order of their names, the exclusive groups, the
// locals and the checks in document order, then that the document has an entry of spec.components or a carrier
// trait, then the components and the carrier traits in document order.
func LoadTrait(data []byte) (*Trait, error) {
	var t Trait
	root, err := decodeDocument(data, &t)
	if err != nil {
		return nil, err
	}
	if err := checkEnvelope(root, t.APIVersion, t.Kind, TraitKind, reflect.TypeOf(t)); err != nil {
		return nil, err
	}
	if err := validateTrait(&t); err != nil {
		return nil, err
	}
	return &t, nil
}

func validateTrait(t *Trait) error {
	if err := validateMetadata(&t.Metadata); err != nil {
		return err
	}
	if err := validateSupports(t.Spec.Supports); err != nil {
		return err
	}
	inputs, err := validateInputs(t.Spec.Inputs)
	if err != nil {
		return err
	}
	t.Spec.Inputs = inputs
	if err := validateExclusive(t.Spec.Exclusive, t.Spec.Inputs); err != nil {
		return err
	}
	if err := validateLocals(t.Spec.Locals); err != nil {
		return err
	}
	if err := validateChecks(t.Spec.Checks); err != nil {
		return err
	}
	if len(t.Spec.Components) == 0 && len(t.Spec.CarrierTraits) == 0 {
		return invalid("spec.components", "at least one entry or one carrier trait is required: a document that expands to nothing is an error")
	}
	if len(t.Spec.Components) > 0 {
		if err := validateComponents(t.Spec.Components); err != nil {
			return err
		}
	}
	return validateCarrierTraits(t.Spec.CarrierTraits, t.Spec.Components)
}

// validateCarrierTraits checks spec.carrierTraits: each id is an identifier that no entry of
// spec.components and no other carrier trait has, and each `type` is a full identity. Whether it
// names a declared Trait Kind is for the registration, as for an entry.
func validateCarrierTraits(carriers []CarrierTrait, components []Component) error {
	seen := make(map[string]bool, len(components)+len(carriers))
	for _, p := range components {
		seen[p.ID] = true
	}
	for i, c := range carriers {
		base := "spec.carrierTraits[" + strconv.Itoa(i) + "]"
		if err := checkIdent(base+".id", c.ID); err != nil {
			return err
		}
		if seen[c.ID] {
			return invalid(base+".id", "%q is used twice: the ids of the spec.components entries and the carrier traits share one namespace", c.ID)
		}
		seen[c.ID] = true
		if err := checkFullIdentity(base+".type", c.Type); err != nil {
			return err
		}
	}
	return nil
}

// validateSupports checks spec.supports. The list is required, so a trait that fits every
// component says so with the one entry SupportsAny. Any other entry is a bare Component Kind
// name, written as a type name is in app.yaml, with no version, and no name twice. The loader
// does not look a name up: the rule that matches the list to a carrier does (work item 5 of
// docs/oam/plan-config-trait.md).
func validateSupports(supports []string) error {
	if len(supports) == 0 {
		return invalid("spec.supports", "is required: list the Component Kinds the trait supports, or write [%q] for every Kind", SupportsAny)
	}
	seen := make(map[string]bool, len(supports))
	for i, s := range supports {
		path := "spec.supports[" + strconv.Itoa(i) + "]"
		if s == SupportsAny {
			if len(supports) > 1 {
				return invalid(path, "%q names every Component Kind, so it must be the only entry", SupportsAny)
			}
			continue
		}
		if strings.Contains(s, "@") {
			return invalid(path, "%q is a Component Kind name with a version, want the name alone", s)
		}
		if _, err := oam.ValidateTypeIdentity(s + "@v1"); err != nil {
			return invalid(path, "%q is not a Component Kind name: %w", s, err)
		}
		if seen[s] {
			return invalid(path, "%q is listed twice", s)
		}
		seen[s] = true
	}
	return nil
}
