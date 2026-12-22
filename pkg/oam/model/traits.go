package model

import (
	"slices"
	"strconv"
	"strings"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// The traits of a component whose type is a model go to the components of its parts
// (go-kure/launcher#2051). An object-wide trait (oam.IsObjectWideTrait) goes to every part of any
// model. Every other trait goes to the one part of spec.traitsTo that the build emits, and a model
// with no traitsTo refuses it: no part is the one such a trait belongs to, and dropping it would
// ignore what somebody wrote (go-kure/launcher#1528).
//
// Possible future extensions, not built: a table in the model that routes each kind of trait to a
// part of its own, and routing by the role of a component, as the role components (webservice,
// worker) route their traits.

// ErrTraitsUnsupported is wrapped by the refusal of a trait on a component of a model type that
// the model has no part for: a model with no traitsTo takes the object-wide traits only.
var ErrTraitsUnsupported = errors.New("model: traits on a model component are not supported")

// refuseTraits refuses the first trait of comp that a model with no traitsTo has no part for: one
// that is not object-wide, or a metadata trait that sets podMetadata or workload, which belong to
// the pods of one part. A null sets nothing. A trait that carries an origin was written by a rule,
// which for a model type is an outer model, and the error says so.
func refuseTraits(comp *oam.Component, model string) error {
	for _, t := range comp.Traits {
		var property string
		if oam.IsObjectWideTrait(t.Type) {
			dropped := podProperty(t)
			if dropped == "" {
				continue
			}
			property = " (" + dropped + ")"
		}
		by := "written in the document"
		if _, emitted := t.Origin(); emitted {
			by = "written by an outer model"
		}
		return errors.Errorf("component %q (type %q), trait %q%s, %s: %w", comp.Name, model, t.Type, property, by, ErrTraitsUnsupported)
	}
	return nil
}

// podProperty is the property of a metadata trait that says something about pods and is set,
// or "". A null is not set.
func podProperty(trait oam.Trait) string {
	if trait.Type != "metadata" {
		return ""
	}
	for _, name := range []string{"podMetadata", "workload"} {
		if v, ok := trait.Properties[name]; ok && !oam.IsNullValue(v) {
			return name
		}
	}
	return ""
}

// noTarget is the refusal of a render that emits other than one part of traitsTo.
func (r *Rule) noTarget(component string, emitted int) error {
	quoted := make([]string, len(r.m.Spec.TraitsTo))
	for i, id := range r.m.Spec.TraitsTo {
		quoted[i] = strconv.Quote(id)
	}
	return errors.Errorf("%w: component %q (type %q): exactly one of the parts traitsTo lists (%s) must be emitted, and this build emits %d",
		ErrInvalid, component, r.m.Key(), strings.Join(quoted, ", "), emitted)
}

// forwardTraits appends the traits of comp to the components of a render, after the traits the
// model wrote on each part, in the order comp has them. With a traitsTo it first holds the render
// to exactly one emitted part of that list, whether or not comp carries a trait. That part takes
// every trait as written; every other part takes the object-wide ones, without their podMetadata.
func (r *Rule) forwardTraits(comp *oam.Component, exp *expansion) error {
	target := -1
	if listed := r.m.Spec.TraitsTo; len(listed) > 0 {
		var emitted []int
		for i, id := range exp.ids {
			if slices.Contains(listed, id) {
				emitted = append(emitted, i)
			}
		}
		if len(emitted) != 1 {
			return r.noTarget(comp.Name, len(emitted))
		}
		target = emitted[0]
	}
	if len(comp.Traits) == 0 {
		return nil
	}
	exp.ownTraits = make([]int, len(exp.comps))
	for i := range exp.comps {
		exp.ownTraits[i] = len(exp.comps[i].Traits)
		traits := slices.Clone(exp.comps[i].Traits)
		for _, t := range comp.Traits {
			switch {
			case i == target:
				traits = append(traits, t)
			case oam.IsObjectWideTrait(t.Type):
				traits = append(traits, oam.TraitWithoutPodMetadata(t))
			}
		}
		exp.comps[i].Traits = traits
	}
	return nil
}
