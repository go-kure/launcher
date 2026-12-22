package oam

import (
	"maps"
	"slices"
)

// TypeCatalogEntry is one registered Kind as a client lists it
// (go-kure/launcher#1631): the qualified name to show, never the short name
// alone, and the level of a Component Kind, so that a base and a
// composite Component Kind that share a kind's short name read as two things.
type TypeCatalogEntry struct {
	// Position is the position the type is written at: "component", "trait" or
	// "policy".
	Position Position `json:"position"`
	// Key is the plain name the type is registered under, and the name a handler
	// or a lowering rule claims.
	Key string `json:"key"`
	// QualifiedName is the declared identity, `name@version`
	// (`certificate.cert-manager.io@v1`), or the plain Key for a type that
	// declared none.
	QualifiedName string `json:"qualifiedName"`
	// ShortName is the leading label of the identity, which an author may write
	// where it names exactly one type.
	ShortName string `json:"shortName"`
	// Level is ContractMetadata.Level: "base" or "composite" where the
	// registered Component or Trait Kind states one, and empty for any other,
	// every Policy Kind and built-in trait included.
	Level TypeLevel `json:"level,omitempty"`
}

// TypeCatalog lists every registered Component, Trait and Policy Kind, in that
// order and by Key within one position. A Kind's identity is the one declared
// (DeclareComponentTypes and its trait and policy forms); a Kind with none is
// listed under its plain name. The Level is read from the contract of the handler
// or lowering rule the Kind is registered as (ContractDescriber). It changes
// nothing and reads no document.
func (t *Transformer) TypeCatalog() []TypeCatalogEntry {
	var out []TypeCatalogEntry
	add := func(pos Position, ix *typeIndex, keys []string, level func(string) TypeLevel) {
		for _, key := range keys {
			e := TypeCatalogEntry{Position: pos, Key: key, QualifiedName: key, ShortName: key, Level: level(key)}
			if ix != nil {
				if id, ok := ix.byKey[key]; ok {
					e.QualifiedName, e.ShortName = id.String(), id.ShortName()
				}
			}
			out = append(out, e)
		}
	}
	add(PositionComponent, t.componentTypes, registeredKeys(t.componentHandlers, t.componentLoweringRules),
		func(key string) TypeLevel {
			md, _ := t.componentContract(key)
			return md.Level
		})
	add(PositionTrait, t.traitTypes, registeredKeys(t.traitHandlers, t.traitLoweringRules),
		func(key string) TypeLevel {
			md, _ := t.traitContract(key)
			return md.Level
		})
	add(PositionPolicy, t.policyTypes, registeredKeys(t.policyHandlers, t.policyLoweringRules),
		func(string) TypeLevel { return "" })
	return out
}

// registeredKeys is the sorted union of the keys of a handler map and a lowering
// rule map.
func registeredKeys[H, R any](handlers map[string]H, rules map[string]R) []string {
	keys := slices.Collect(maps.Keys(handlers))
	for key := range rules {
		if _, dup := handlers[key]; !dup {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	return keys
}
