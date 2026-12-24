package oam

import (
	"maps"
	"slices"
	"strings"

	"github.com/go-kure/launcher/pkg/errors"
)

// FillGap is one thing a Cluster Profile lacks for a trait type.
type FillGap struct {
	// Property is the class property no class of the profile can fill; "" for a
	// platform need.
	Property string
	// Capability is what a platform need names (PlatformNeed.Capability); "" for
	// a class property.
	Capability string
	// Kinds are API kinds as group/version/Kind. For a class property, a class of
	// any one of them would fill it. For a need, the one kind the profile does
	// not serve; empty when the need states no kinds.
	Kinds []string
}

// CanFill reports what profile lacks for the trait type registered as
// traitType: nothing when the profile can fill it (go-kure/launcher#2074).
//
// Each class property of the type needs a class of one of its kinds, and each
// platform need without a When needs every kind it states to be served
// (ClusterProfileSpec.ServesAPI). A need that states no kinds is held to its
// Capability: an entry of `apis` for that group, or a class of it. A need that
// only one use of the type has is not asked about, and neither is a capability
// binding the type requires (ContractMetadata.RequiredCapabilityKeys).
//
// The gaps come by class property and then by need, in a fixed order. A trait
// type that is not registered is an error.
func (t *Transformer) CanFill(traitType string, profile ClusterProfileSpec) ([]FillGap, error) {
	var registered any
	if rule, ok := t.traitLoweringRules[traitType]; ok {
		registered = rule
	} else if handler, ok := t.traitHandlers[traitType]; ok {
		registered = handler
	} else {
		return nil, errors.Errorf("no trait type %q is registered", traitType)
	}

	var gaps []FillGap
	if p, ok := registered.(PropertySchemaProvider); ok {
		schema := p.PropertySchema()
		for _, key := range slices.Sorted(maps.Keys(schema)) {
			s := schema[key]
			if s.Type == PropertyTypeClass && !slices.ContainsFunc(profile.Classes, func(c ClusterClass) bool { return slices.Contains(s.Of, c.Type) }) {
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
		case need.When != "" || need.Capability == "":
		case len(need.Kinds) == 0:
			if !servesGroup(profile, need.Capability) {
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

// servesGroup reports whether the profile names the API group in `apis`, or has
// a class of it.
func servesGroup(profile ClusterProfileSpec, group string) bool {
	return slices.Contains(profile.APIs, group) ||
		slices.ContainsFunc(profile.Classes, func(c ClusterClass) bool { return strings.HasPrefix(c.Type, group+"/") })
}
