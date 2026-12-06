package model

import (
	"context"
	"time"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// ManifestInline is the evaluated inline of one component of a manifests part. Part is the id of
// the part. Index is the element of forEach.in the component was built for, and reads 0 for a part
// with no forEach. Inline is the text the part's `inline` property evaluates to.
type ManifestInline struct {
	Part   string
	Index  int
	Inline string
}

// ManifestInlines evaluates the `inline` property of every manifests part of the model, in part
// order and then element order, without emitting anything, and judges nothing: it returns the text
// and leaves what to make of it to the caller. A manifests part is one whose type tr resolves to
// the handler of the manifests component; a part with no inline (one that sets a url) gives no
// entry, and an inline that does not evaluate to a string is refused.
//
// The evaluation is the one an emit does (Expand), with the when of every part treated as true.
// A part whose when is false is evaluated and returned, and a later part that reads it
// (`parts.<id>.<key>`) finds it bound, so the text is what the part would emit were its when true.
// naming is the Naming hook of the build and partName turns the name of a part into the name of its
// component, as the allocator of a lowering does. The outputs of a part are asked as an emit asks
// them, about a member the model emits, so a read of `parts.<id>.name` holds the name an emit gives.
// It applies no image policy: an image reference is held to no level, so a part that an emit under a
// stricter level would refuse does not stop the call.
//
// The build limits of a render apply, from a budget of the call's own: MaxBuildParts, MaxBuildCost
// and MaxBuildPropertyBytes, and a deadline of timeout, or BuildTimeout where timeout is zero
// (a negative one is refused). They stop the call whatever sc.Ctx holds; sc.Ctx, where set, stops
// it too. Any failure returns no output, never a part of it.
//
// Three limits of that reading, each fail-closed:
//   - A when that guards its own expressions (`when: inputs.db != null` over `${ inputs.db.name }`)
//     makes the whole call fail when db is null, for the expression runs unguarded. What that
//     means is the caller's to decide.
//   - The limits count the parts whose when is false, so a model that emits within them can be
//     refused here.
//   - Index reads 0 for a part with no forEach.
func (c *Compiled) ManifestInlines(tr *oam.Transformer, sc Scope, naming func(oam.NameRequest) (string, bool), partName func(string) (string, error), timeout time.Duration) ([]ManifestInline, error) {
	if timeout < 0 {
		return nil, errors.Errorf("model: invalid build timeout %s: must not be negative", timeout)
	}
	parent := sc.Ctx
	if parent == nil {
		parent = context.Background()
	}
	if err := parent.Err(); err != nil {
		return nil, errors.Wrap(err, "model: manifest inlines")
	}
	budget := newBuildBudget(timeout)
	ctx, cancel := context.WithTimeout(parent, max(budget.remaining(), time.Nanosecond))
	defer cancel()
	sc.Ctx, sc.budget, sc.ignoreWhen = ctx, budget, true
	// The outputs of a part are asked as an emit asks them, about a member the model emits, from a
	// run that holds this call's budget. The call judges nothing, so it holds no image reference to
	// a level: the level only refuses, and never changes a name.
	lctx := oam.LoweringContext{Document: &oam.Application{Metadata: oam.Metadata{Name: sc.Self.Application}}, Namer: oam.NewNameAllocator()}.WithImageLevel(oam.ImageLevelAny)
	lctx.RunState(budgetKey{}, func() any { return budget })
	sc.queryOutputs = func(comp *oam.Component, naming func(oam.NameRequest) (string, bool)) ([]oam.Output, error) {
		return tr.ComponentOutputsWithin(lctx, comp, naming)
	}
	exp, err := c.expand(tr, sc, naming, partName)
	if err != nil {
		return nil, err
	}
	size, err := propertyBytes(exp.comps, exp.traits)
	if err == nil {
		err = budget.chargeBytes(size)
	}
	if err == nil {
		err = budget.checkDeadline()
	}
	if err == nil {
		err = parent.Err()
	}
	if err != nil {
		return nil, errors.Wrap(err, "model: manifest inlines")
	}

	manifests := make(map[string]bool, len(c.parts))
	site := make(map[string]int, len(c.parts))
	for i, p := range c.parts {
		h, ok := tr.ComponentHandlerFor(p.Type)
		manifests[p.ID] = ok && h.CanHandle("manifests")
		site[p.ID] = i
	}
	var out []ManifestInline
	element := map[string]int{}
	for i, comp := range exp.comps {
		id := exp.ids[i]
		if !manifests[id] {
			continue
		}
		index := element[id]
		element[id]++
		v := comp.Properties["inline"]
		if oam.IsNullValue(v) {
			continue
		}
		text, ok := v.(string)
		if !ok {
			return nil, errors.Errorf("%w: spec.parts[%d].properties.inline: must give a string, got %T", ErrInvalid, site[id], v)
		}
		out = append(out, ManifestInline{Part: id, Index: index, Inline: text})
	}
	return out, nil
}
