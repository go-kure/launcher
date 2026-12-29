package kurel

import (
	"maps"
	"slices"
	"strconv"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/registry"
	"github.com/go-kure/launcher/pkg/oam/model"
)

// A networkpolicy peer of a package names a component by the id of its entry
// (`component: <id>`, go-kure/launcher#2077). Once the values decided which
// entries are on, the id is turned into the names of the components its entry
// gave, as a policy rule's is (namedPolicies). A peer whose entry gave none is
// left out, and a rule left with no peer is left out with it: a rule without
// peers allows every source, or every destination. The direction's key stays,
// so what the trait isolates it still isolates.

// networkPolicyType is the trait a package peer is written on.
const networkPolicyType = "networkpolicy"

// peerDirections are the rule list of each direction and the peer list of a
// rule of it.
var peerDirections = [2]struct{ rules, peers string }{{"ingress", "from"}, {"egress", "to"}}

// peerResolver turns the ids of the peers of one package's components into
// names. names holds the components each id gave, at is each id's path in
// spec.components, and omitted collects what was left out, once each.
type peerResolver struct {
	names   map[string][]string
	at      map[string]string
	omitted []string
}

// namedPeers replaces, in every networkpolicy trait of components, each peer
// written by id with one by name, and returns what it left out. ids holds each
// component's entry id. It changes copies: properties can be the package's.
func namedPeers(t *oam.Transformer, pkg *Package, components []oam.Component, ids []string, names map[string][]string) ([]string, error) {
	r := &peerResolver{names: names, at: map[string]string{}}
	for i, c := range pkg.Spec.Components {
		r.at[c.ID] = indexed("spec.components", i)
	}
	// The built-in trait by its identity: another of the same short name makes
	// that name ambiguous and leaves the identity.
	builtin := registry.TraitTypeIDs()[networkPolicyType].Canonical()
	for i := range components {
		for j, trait := range components[i].Traits {
			if got, err := t.ResolveTraitType(trait.Type); trait.Type != networkPolicyType && (err != nil || got.Canonical() != builtin) {
				continue
			}
			properties, changed, err := r.trait(trait.Properties, r.at[ids[i]]+": "+networkPolicyType+" trait: ")
			if err != nil {
				return nil, &model.FieldError{Path: r.at[ids[i]], Err: err}
			}
			if !changed {
				continue
			}
			traits := slices.Clone(components[i].Traits)
			traits[j].Properties = properties
			components[i].Traits = traits
		}
	}
	return r.omitted, nil
}

// trait is the properties of one trait with its peers named. Anything that is
// not the shape of a rule is left as written, for the trait to refuse.
func (r *peerResolver) trait(properties map[string]any, at string) (map[string]any, bool, error) {
	out, changed := properties, false
	for _, direction := range peerDirections {
		rules, ok := properties[direction.rules].([]any)
		if !ok {
			continue
		}
		kept := make([]any, 0, len(rules))
		touched := false
		for i, raw := range rules {
			rulePath := indexed(direction.rules, i)
			rule, ok := raw.(map[string]any)
			peers, isList := rule[direction.peers].([]any)
			if !ok || !isList {
				kept = append(kept, raw)
				continue
			}
			named, renamed, err := r.peers(peers, at, rulePath+"."+direction.peers)
			if err != nil {
				return nil, false, err
			}
			if !renamed {
				kept = append(kept, raw)
				continue
			}
			touched = true
			if len(named) == 0 {
				r.omit(at + rulePath + ": every peer is switched off; the rule is left out")
				continue
			}
			rule = maps.Clone(rule)
			rule[direction.peers] = named
			kept = append(kept, rule)
		}
		if !touched {
			continue
		}
		if !changed {
			out, changed = maps.Clone(properties), true
		}
		out[direction.rules] = kept
	}
	return out, changed, nil
}

// peers is one peer list with its ids turned into names, and whether any peer
// named an id.
func (r *peerResolver) peers(peers []any, at, path string) ([]any, bool, error) {
	out := make([]any, 0, len(peers))
	renamed := false
	for i, raw := range peers {
		id, ok := peerID(raw)
		if !ok {
			out = append(out, raw)
			continue
		}
		renamed = true
		peerPath := at + indexed(path, i) + ".component"
		if _, known := r.at[id]; !known {
			// The value is not quoted: an input may have gone into it.
			return nil, false, errors.Errorf("%s: not an id of spec.components", peerPath)
		}
		if len(r.names[id]) == 0 {
			r.omit(peerPath + ": component " + strconv.Quote(id) + " is switched off; the peer is left out")
			continue
		}
		for _, name := range r.names[id] {
			out = append(out, map[string]any{"component": name})
		}
	}
	return out, renamed, nil
}

// peerID is the id a peer names, when component is all it holds; a null is a
// key left out. Any other peer is the trait's to read.
func peerID(raw any) (string, bool) {
	peer, ok := raw.(map[string]any)
	if !ok {
		return "", false
	}
	id, ok := peer["component"].(string)
	if !ok || id == "" {
		return "", false
	}
	for key, value := range peer {
		switch key {
		case "component":
		case "podSelector", "namespaceSelector", "ipBlock":
			if !oam.IsNullValue(value) {
				return "", false
			}
		default:
			return "", false
		}
	}
	return id, true
}

func (r *peerResolver) omit(line string) {
	if !slices.Contains(r.omitted, line) {
		r.omitted = append(r.omitted, line)
	}
}
