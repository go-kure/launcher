package oam

import (
	"reflect"
	"testing"
)

// keyedComponentRule is targetComponentRule with a key map.
type keyedComponentRule struct {
	targetComponentRule
	keys map[string][]LoweredKey
}

func (r keyedComponentRule) LoweringKeys() map[string][]LoweredKey { return r.keys }

// A rule that declares a key map publishes it under its component type; a rule
// that declares none is left out, and the result is never nil.
func TestComponentLoweringKeys_PublishesDeclaredMapsOnly(t *testing.T) {
	tr := NewTransformer(nil, nil)
	if got := tr.ComponentLoweringKeys(); got == nil || len(got) != 0 {
		t.Fatalf("ComponentLoweringKeys() with no rule = %#v, want an empty non-nil map", got)
	}

	keys := map[string][]LoweredKey{
		"image": {{Member: "kind-a", Path: "image", Unchanged: true}},
		"port":  {{Member: "kind-a", Path: "ports[0].containerPort"}, {Member: "kind-b", Path: "ports[0].port"}},
		"mode":  {{Member: "kind-a", Path: "mode", When: []LoweredWhen{{Key: "delivery", Values: []string{"", "flux"}}}}},
		"name":  nil,
	}
	tr.RegisterComponentLowering(keyedComponentRule{
		targetComponentRule: targetComponentRule{typ: "role", emit: []string{"kind-a", "kind-b"}},
		keys:                keys,
	})
	tr.RegisterComponentLowering(undeclaredComponentRule{typ: "silent", emit: "kind-a"})

	got := tr.ComponentLoweringKeys()
	if want := map[string]map[string][]LoweredKey{"role": keys}; !reflect.DeepEqual(got, want) {
		t.Errorf("ComponentLoweringKeys() = %#v\nwant %#v", got, want)
	}
}

// The result is the caller's own: writing to it, its conditions included, reaches
// neither the rule's map nor the next caller's result.
func TestComponentLoweringKeys_ResultIsTheCallersOwn(t *testing.T) {
	keys := func() map[string][]LoweredKey {
		return map[string][]LoweredKey{
			"image": {{Member: "kind-a", Path: "image", Unchanged: true, When: []LoweredWhen{{Key: "delivery", Values: []string{"flux"}}}}},
			"name":  nil,
		}
	}
	tr := NewTransformer(nil, nil)
	tr.RegisterComponentLowering(keyedComponentRule{
		targetComponentRule: targetComponentRule{typ: "role", emit: []string{"kind-a"}},
		keys:                keys(),
	})

	first := tr.ComponentLoweringKeys()
	first["role"]["image"][0].When[0].Values[0] = "changed"
	first["role"]["image"][0].When[0].Key = "changed"
	first["role"]["image"][0].Path = "changed"
	delete(first["role"], "name")
	first["role"]["added"] = nil

	want := map[string]map[string][]LoweredKey{"role": keys()}
	if got := tr.ComponentLoweringKeys(); !reflect.DeepEqual(got, want) {
		t.Errorf("ComponentLoweringKeys() after a caller wrote to an earlier result = %#v\nwant %#v", got, want)
	}
}

// ownedComponentRule is a keyedComponentRule that also declares its plain owners.
type ownedComponentRule struct {
	keyedComponentRule
	owners []PlainOwner
}

func (r ownedComponentRule) PlainOwners() []PlainOwner { return r.owners }

// A rule that declares plain owners publishes them under its component type, a
// rule that declares none is left out, and the result is never nil and the
// caller's own: writing to it, its conditions included, reaches neither the rule
// nor the next caller's result.
func TestComponentPlainOwners_PublishesDeclaredOwnersAsACopy(t *testing.T) {
	tr := NewTransformer(nil, nil)
	if got := tr.ComponentPlainOwners(); got == nil || len(got) != 0 {
		t.Fatalf("ComponentPlainOwners() with no rule = %#v, want an empty non-nil map", got)
	}

	owners := func() []PlainOwner {
		return []PlainOwner{
			{Member: "kind-a", When: []LoweredWhen{{Key: "delivery", Values: []string{"", "flux"}}}},
			{Member: "kind-b", When: []LoweredWhen{{Key: "delivery", Values: []string{"template"}}}},
		}
	}
	tr.RegisterComponentLowering(ownedComponentRule{
		keyedComponentRule: keyedComponentRule{targetComponentRule: targetComponentRule{typ: "role", emit: []string{"kind-a", "kind-b"}}},
		owners:             owners(),
	})
	// A rule with a key map and no owners, and one with neither, are left out.
	tr.RegisterComponentLowering(keyedComponentRule{targetComponentRule: targetComponentRule{typ: "keyed", emit: []string{"kind-a"}}})
	tr.RegisterComponentLowering(undeclaredComponentRule{typ: "silent", emit: "kind-a"})

	want := map[string][]PlainOwner{"role": owners()}
	first := tr.ComponentPlainOwners()
	if !reflect.DeepEqual(first, want) {
		t.Fatalf("ComponentPlainOwners() = %#v\nwant %#v", first, want)
	}
	first["role"][0].Member = "changed"
	first["role"][0].When[0].Key = "changed"
	first["role"][0].When[0].Values[0] = "changed"
	first["role"] = append(first["role"], PlainOwner{Member: "added"})
	if got := tr.ComponentPlainOwners(); !reflect.DeepEqual(got, want) {
		t.Errorf("ComponentPlainOwners() after a caller wrote to an earlier result = %#v\nwant %#v", got, want)
	}
}

// An owner is live when all of its conditions hold, as a place of a key map is:
// the same reading of an empty string, of a key's letter case and of a value that
// is no string.
func TestPlainOwner_LiveFor(t *testing.T) {
	flux := PlainOwner{Member: "a", When: []LoweredWhen{{Key: "delivery", Values: []string{"", "flux"}}}}
	for name, tc := range map[string]struct {
		owner PlainOwner
		props map[string]any
		want  bool
	}{
		"no condition":        {PlainOwner{Member: "a"}, map[string]any{"delivery": "template"}, true},
		"key left out":        {flux, nil, true},
		"listed value":        {flux, map[string]any{"delivery": "flux"}, true},
		"other value":         {flux, map[string]any{"delivery": "template"}, false},
		"not a string":        {flux, map[string]any{"delivery": 1}, false},
		"key in another case": {flux, map[string]any{"Delivery": "template"}, false},
	} {
		if got := tc.owner.LiveFor(tc.props); got != tc.want {
			t.Errorf("%s: LiveFor(%v) = %v, want %v", name, tc.props, got, tc.want)
		}
	}
}

// keyedTraitRule is a trait lowering rule with a key map. Only its claimed type
// and its map are read here.
type keyedTraitRule struct {
	TraitLoweringRule
	typ  string
	keys map[string][]LoweredKey
}

func (r keyedTraitRule) TraitType() string                     { return r.typ }
func (r keyedTraitRule) LoweringKeys() map[string][]LoweredKey { return r.keys }

// A trait rule's map is published under the trait type it claims, by
// TraitLoweringKeys alone, as a copy.
func TestTraitLoweringKeys_PublishesACopyOfDeclaredMaps(t *testing.T) {
	tr := NewTransformer(nil, nil)
	if got := tr.TraitLoweringKeys(); got == nil || len(got) != 0 {
		t.Fatalf("TraitLoweringKeys() with no rule = %#v, want an empty non-nil map", got)
	}

	keys := func() map[string][]LoweredKey {
		return map[string][]LoweredKey{
			"host": {{Trait: "kind-t", Path: "host", When: []LoweredWhen{{Key: "controller", Values: []string{"a"}}}}},
			"name": nil,
		}
	}
	tr.RegisterTraitLowering(keyedTraitRule{typ: "routed", keys: keys()})

	first := tr.TraitLoweringKeys()
	want := map[string]map[string][]LoweredKey{"routed": keys()}
	if !reflect.DeepEqual(first, want) {
		t.Fatalf("TraitLoweringKeys() = %#v\nwant %#v", first, want)
	}
	if got := tr.ComponentLoweringKeys(); len(got) != 0 {
		t.Errorf("ComponentLoweringKeys() = %#v, want no trait rule in it", got)
	}
	first["routed"]["host"][0].When[0].Values[0] = "changed"
	first["routed"]["host"][0].Path = "changed"
	if got := tr.TraitLoweringKeys(); !reflect.DeepEqual(got, want) {
		t.Errorf("TraitLoweringKeys() after a caller wrote to an earlier result = %#v\nwant %#v", got, want)
	}
}

// A place applies when all of its conditions hold. An empty string in a
// condition's values matches a property left out or written null, and a key
// matches a property in any letter case.
func TestLoweredKey_LiveFor(t *testing.T) {
	delivery := LoweredWhen{Key: "delivery", Values: []string{"", "flux"}}
	mode := LoweredWhen{Key: "valuesMode", Values: []string{"configMap"}}
	var typedNil *string
	for name, tc := range map[string]struct {
		when  []LoweredWhen
		props map[string]any
		want  bool
	}{
		"no condition":          {nil, map[string]any{"delivery": "template"}, true},
		"key left out":          {[]LoweredWhen{delivery}, nil, true},
		"key null":              {[]LoweredWhen{delivery}, map[string]any{"delivery": nil}, true},
		"key typed null":        {[]LoweredWhen{delivery}, map[string]any{"delivery": typedNil}, true},
		"listed value":          {[]LoweredWhen{delivery}, map[string]any{"delivery": "flux"}, true},
		"other value":           {[]LoweredWhen{delivery}, map[string]any{"delivery": "template"}, false},
		"not a string":          {[]LoweredWhen{delivery}, map[string]any{"delivery": 1}, false},
		"left out, not listed":  {[]LoweredWhen{mode}, nil, false},
		"both hold":             {[]LoweredWhen{delivery, mode}, map[string]any{"valuesMode": "configMap"}, true},
		"only the first holds":  {[]LoweredWhen{delivery, mode}, map[string]any{"delivery": "flux"}, false},
		"only the second holds": {[]LoweredWhen{delivery, mode}, map[string]any{"delivery": "template", "valuesMode": "configMap"}, false},
		"key in another case":   {[]LoweredWhen{delivery}, map[string]any{"Delivery": "template"}, false},
		"another case, listed":  {[]LoweredWhen{mode}, map[string]any{"ValuesMode": "configMap"}, true},
	} {
		if got := (LoweredKey{When: tc.when}).LiveFor(tc.props); got != tc.want {
			t.Errorf("%s: LiveFor(%v) = %v, want %v", name, tc.props, got, tc.want)
		}
	}
}
