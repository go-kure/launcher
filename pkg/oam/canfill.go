package oam

import (
	"maps"
	"slices"

	"github.com/go-kure/launcher/pkg/errors"
)

// FillGap is one thing a Cluster Profile lacks for a trait type.
type FillGap struct {
	// Property is the class property, or the string with `of`, that no class of
	// the profile can fill; "" for a platform need.
	Property string
	// Capability is what a platform need names (PlatformNeed.Capability); "" for
	// a property, and for a need that states kinds and no capability.
	Capability string
	// Kinds are API kinds as group/version/Kind. For a property, a class of
	// any one of them would fill it. For a need, the one kind the profile does
	// not serve; empty when the need states no kinds.
	Kinds []string
}

// CanFill reports what profile lacks for the trait type that traitType names,
// by any name an application may write for it (go-kure/launcher#2074).
//
// Each class property and each string with `of`, which names a class, at the top
// level of the type's properties needs a class of one of its kinds,
// and each platform need without a When needs every kind it states to be served
// (ClusterProfileSpec.ServesAPI). A need that states no kinds is met only by an
// `apis` entry that is its Capability as written; one that states neither asks
// for nothing.
//
// A built-in trait states every kind of a need it can write, not what one use
// writes, so a gap can be too strict: `monitoring` without rules, on a component
// with a Service, writes only a VMServiceScrape, yet a profile that lists only
// that kind gets VMRule and VMPodScrape as gaps. In the same way an `httproute`
// that names its Gateway in parentRefs takes no class (TraitRequiredClass).
//
// An empty answer covers those alone. A need with a When, which only one use of
// the type has, is not checked: today that is the built-in `expose`, which a
// profile without the Gateway API answers with nothing. Neither is a capability
// binding the type requires (ContractMetadata.RequiredCapabilityKeys).
//
// The gaps come by class property and then by need, in a fixed order. A name
// that resolves to no registered trait type is an error, and so is a top-level
// string property with `of` that CheckNamedClassSchema refuses.
func (t *Transformer) CanFill(traitType string, profile ClusterProfileSpec) ([]FillGap, error) {
	key, _, err := resolveRef(t.traitTypes, traitType, byKey)
	if err != nil {
		return nil, err
	}
	var registered any
	if rule, ok := t.traitLoweringRules[key]; ok {
		registered = rule
	} else if handler, ok := t.traitHandlers[key]; ok {
		registered = handler
	} else {
		return nil, errors.Errorf("no trait type %q is registered", traitType)
	}

	var gaps []FillGap
	if p, ok := registered.(PropertySchemaProvider); ok {
		schema := p.PropertySchema()
		for _, key := range slices.Sorted(maps.Keys(schema)) {
			s := schema[key]
			if err := CheckNamedClassSchema(s); err != nil {
				return nil, errors.Wrapf(err, "trait type %q property %q", traitType, key)
			}
			if (s.Type == PropertyTypeClass || namesClass(s) && !s.OfOptional) && !listsClassOf(profile.Classes, s.Of) {
				gaps = append(gaps, FillGap{Property: key, Kinds: slices.Clone(s.Of)})
			}
		}
	}
	d, ok := registered.(ContractDescriber)
	if !ok {
		return gaps, nil
	}
	for _, need := range d.ContractMetadata().PlatformNeeds {
		switch {
		case need.When != "":
		case len(need.Kinds) == 0:
			// A need that states nothing at all asks for nothing.
			if need.Capability != "" && !slices.Contains(profile.APIs, need.Capability) {
				gaps = append(gaps, FillGap{Capability: need.Capability})
			}
		default:
			for _, kind := range need.Kinds {
				if !profile.ServesAPI(kind) {
					gaps = append(gaps, FillGap{Capability: need.Capability, Kinds: []string{kind}})
				}
			}
		}
	}
	return gaps, nil
}
