package jsonschema

import (
	"bytes"
	"encoding/json"
	"maps"
	"slices"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// Dialect is the "$schema" of a whole type's schema.
const Dialect = "https://json-schema.org/draft/2020-12/schema"

// The extension keys carry the facts launcher holds that no JSON Schema keyword
// states. A validator ignores them.
const (
	// KeyType holds a type's qualified "name" and, where it states one, its
	// "level": "base" or "composite".
	KeyType = "x-launcher-type"
	// KeyContract holds a type's contract "family", "version" and
	// "deprecationMessage", each where stated.
	KeyContract = "x-launcher-contract"
	// KeyAPIKinds lists, on a type, the API kinds its needs state, as
	// group/version/Kind: the PlatformNeed.Kinds of the needs without a When. A
	// built-in trait states every kind it can write outside Kubernetes' own
	// groups, so one use of it may write fewer.
	KeyAPIKinds = "x-launcher-api-kinds"
	// KeyPlatformReserved is PropertySchema.PlatformReserved: true where the
	// property is the platform's to write.
	KeyPlatformReserved = "x-launcher-platform-reserved"
	// KeyGate is PropertySchema.Gate.
	KeyGate = "x-launcher-gate"
	// KeyGatedPaths is PropertySchema.GatedPaths.
	KeyGatedPaths = "x-launcher-gated-paths"
	// KeyValueGatedPaths is PropertySchema.ValueGatedPaths.
	KeyValueGatedPaths = "x-launcher-value-gated-paths"
	// KeyValueGates is PropertySchema.ValueGates.
	KeyValueGates = "x-launcher-value-gates"
	// KeyBoundedBy is PropertySchema.BoundedBy.
	KeyBoundedBy = "x-launcher-bounded-by"
	// KeyComponentRef is PropertySchema.ComponentRef: true where the string names
	// a component of the application.
	KeyComponentRef = "x-launcher-component-ref"
	// KeyDerived is PropertySchema.Derived.
	KeyDerived = "x-launcher-derived"
	// KeyDerivedKind is PropertySchema.DerivedKind.
	KeyDerivedKind = "x-launcher-derived-kind"
	// KeyOf is PropertySchema.Of: the API kinds the property may name a class
	// of. A class property is a string whose enum is the aliases of those
	// kinds; a string property with the key holds a class name of the Cluster
	// Profile and has no such enum.
	KeyOf = "x-launcher-of"
	// KeyOfOptional is PropertySchema.OfOptional: the trait can do without the
	// class the property names.
	KeyOfOptional = "x-launcher-of-optional"
	// KeyEnabledByDefault is PropertySchema.EnabledByDefault: the object is a
	// feature that its "enabled" property switches, and the value is the switch
	// while nobody writes it.
	KeyEnabledByDefault = "x-launcher-enabled-by-default"
)

// TypeSchemas holds the schema of every registered type, by registered key.
type TypeSchemas struct {
	Components, Traits, Policies map[string]map[string]any
}

// Property returns the schema of one property as it stands under its parent's
// "properties". What the parent holds about it (Required, RequiredWhen) is not
// in the result: use Object for a set of properties.
func Property(schema oam.PropertySchema) (map[string]any, error) {
	return convert(schema)
}

// Object returns the schema of a type's properties from its declared top-level
// properties and key groups, as HandlerSchemaSet holds them.
func Object(properties map[string]oam.PropertySchema, exclusive []oam.ExclusiveGroup, atLeastOne []oam.AtLeastOneGroup) (map[string]any, error) {
	out, err := convert(oam.PropertySchema{
		Type:       oam.PropertyTypeObject,
		Properties: properties,
		Exclusive:  exclusive,
		AtLeastOne: atLeastOne,
	})
	if err != nil {
		return nil, err
	}
	out["$schema"] = Dialect
	return out, nil
}

// Types returns the schema of every type registered on t, the types of its
// TypeCatalog, each with KeyType, KeyContract and "deprecated". A type that
// declares no property schema is an open object, as launcher checks none of its
// keys. The maps and lists of the result are new and the caller's to change.
func Types(t *oam.Transformer) (TypeSchemas, error) {
	schemas, contracts := t.HandlerSchemas(), t.HandlerContracts()
	var exclusive oam.HandlerExclusiveSet
	if schemas.Exclusive != nil {
		exclusive = *schemas.Exclusive
	}
	var atLeastOne oam.HandlerAtLeastOneSet
	if schemas.AtLeastOne != nil {
		atLeastOne = *schemas.AtLeastOne
	}
	type source struct {
		schemas    map[string]map[string]oam.PropertySchema
		exclusive  map[string][]oam.ExclusiveGroup
		atLeastOne map[string][]oam.AtLeastOneGroup
		contracts  map[string]oam.ContractMetadata
		out        map[string]map[string]any
	}
	result := TypeSchemas{Components: map[string]map[string]any{}, Traits: map[string]map[string]any{}, Policies: map[string]map[string]any{}}
	sources := map[oam.Position]source{
		oam.PositionComponent: {schemas.Components, exclusive.Components, atLeastOne.Components, contracts.Components, result.Components},
		oam.PositionTrait:     {schemas.Traits, exclusive.Traits, atLeastOne.Traits, contracts.Traits, result.Traits},
		oam.PositionPolicy:    {schemas.Policies, exclusive.Policies, atLeastOne.Policies, contracts.Policies, result.Policies},
	}
	for _, entry := range t.TypeCatalog() {
		from := sources[entry.Position]
		schema := map[string]any{"$schema": Dialect, "type": "object"}
		if properties, declared := from.schemas[entry.Key]; declared {
			var err error
			schema, err = Object(properties, from.exclusive[entry.Key], from.atLeastOne[entry.Key])
			if err != nil {
				return TypeSchemas{}, errors.Wrapf(err, "%s %q", entry.Position, entry.Key)
			}
		}
		facts(schema, entry, from.contracts[entry.Key])
		from.out[entry.Key] = schema
	}
	return result, nil
}

// facts writes what launcher holds about a type itself.
func facts(out map[string]any, entry oam.TypeCatalogEntry, contract oam.ContractMetadata) {
	typ := map[string]any{}
	setString(typ, "name", entry.QualifiedName)
	setString(typ, "level", entry.Level)
	out[KeyType] = typ

	held := map[string]any{}
	setString(held, "family", contract.Family)
	setString(held, "version", contract.Version)
	setString(held, "deprecationMessage", contract.DeprecationMessage)
	if len(held) > 0 {
		out[KeyContract] = held
	}
	if contract.Deprecated {
		out["deprecated"] = true
	}

	var kinds []string
	for _, need := range contract.PlatformNeeds {
		if need.When == "" {
			kinds = append(kinds, need.Kinds...)
		}
	}
	if len(kinds) > 0 {
		slices.Sort(kinds)
		out[KeyAPIKinds] = list(slices.Compact(kinds))
	}
}

// convert builds the schema of one node out of new maps and lists.
func convert(s oam.PropertySchema) (map[string]any, error) {
	out := map[string]any{}
	if s.Type != "" && len(s.Types) > 0 {
		return nil, errors.Errorf("declares both type %q and types %v; set exactly one", s.Type, s.Types)
	}
	if err := oam.CheckNamedClassSchema(s); err != nil {
		return nil, err
	}
	switch {
	case s.Type == oam.PropertyTypeClass:
		if err := writeClass(out, s); err != nil {
			return nil, err
		}
	case s.Type != "":
		out["type"] = string(s.Type)
	case len(s.Types) > 0:
		out["type"] = list(s.Types)
	}
	if s.Nullable {
		allowNull(out)
	}
	setString(out, "description", s.Description)
	if err := writeValues(out, s); err != nil {
		return nil, err
	}
	if err := writeProperties(out, s); err != nil {
		return nil, err
	}
	if err := writeAdditional(out, s); err != nil {
		return nil, err
	}
	if err := writeItems(out, s); err != nil {
		return nil, err
	}
	rules, err := rules(s)
	if err != nil {
		return nil, err
	}
	switch {
	case len(rules) == 0:
	case s.Nullable:
		// A rule about keys holds of a null, which has none, and could refuse it.
		out["if"] = map[string]any{"type": "object"}
		out["then"] = map[string]any{"allOf": rules}
	default:
		out["allOf"] = rules
	}
	writeFacts(out, s)
	return out, nil
}

// allowNull adds "null" to the types a node states; one that states none accepts
// it already.
func allowNull(out map[string]any) {
	switch types := out["type"].(type) {
	case string:
		out["type"] = []any{types, "null"}
	case []any:
		out["type"] = append(types, "null")
	}
}

// writeClass writes a class property as the string it is in a document: one of
// the aliases of its kinds (oam.ClassSchemaAliases), whose refusal of the
// schema it passes on.
func writeClass(out map[string]any, s oam.PropertySchema) error {
	aliases, err := oam.ClassSchemaAliases(s)
	if err != nil {
		return err
	}
	out["type"] = string(oam.PropertyTypeString)
	members := list(aliases)
	if s.Nullable {
		// allowNull adds the type; the set has to hold the null too.
		members = append(members, nil)
	}
	out["enum"] = members
	return nil
}

func writeValues(out map[string]any, s oam.PropertySchema) error {
	if s.Default != nil {
		value, err := plain(s.Default)
		if err != nil {
			return errors.Wrap(err, "default")
		}
		out["default"] = value
	}
	if len(s.Enum) > 0 {
		members := make([]any, len(s.Enum))
		for i, member := range s.Enum {
			value, err := plain(member)
			if err != nil {
				return errors.Wrapf(err, "enum[%d]", i)
			}
			members[i] = value
		}
		out["enum"] = members
	}
	return nil
}

func writeProperties(out map[string]any, s oam.PropertySchema) error {
	if len(s.Properties) == 0 {
		return nil
	}
	properties, required := map[string]any{}, []any{}
	for _, key := range slices.Sorted(maps.Keys(s.Properties)) {
		field := s.Properties[key]
		schema, err := convert(field)
		if err != nil {
			return errors.Wrapf(err, "property %q", key)
		}
		if field.Required {
			required = append(required, key)
			refuseNull(schema, field)
		}
		properties[key] = schema
	}
	out["properties"] = properties
	if len(required) > 0 {
		out["required"] = required
	}
	return nil
}

func writeAdditional(out map[string]any, s oam.PropertySchema) error {
	switch {
	case s.AdditionalPropertiesSchema != nil:
		schema, err := convert(*s.AdditionalPropertiesSchema)
		if err != nil {
			return errors.Wrap(err, "additionalProperties")
		}
		out["additionalProperties"] = schema
	case s.Type == oam.PropertyTypeObject || s.AdditionalProperties:
		out["additionalProperties"] = s.AdditionalProperties
	}
	return nil
}

func writeItems(out map[string]any, s oam.PropertySchema) error {
	switch {
	case s.Items != nil:
		element := *s.Items
		// Nothing enforces a reservation on an element itself.
		element.PlatformReserved = false
		schema, err := convert(element)
		if err != nil {
			return errors.Wrap(err, "items")
		}
		refuseNull(schema, element)
		out["items"] = schema
	case s.Type == oam.PropertyTypeArray || slices.Contains(s.Types, oam.PropertyTypeArray):
		out["items"] = notNull()
	}
	return nil
}

// writeFacts writes the extension keys of one node.
func writeFacts(out map[string]any, s oam.PropertySchema) {
	if s.PlatformReserved {
		out[KeyPlatformReserved] = true
	}
	setString(out, KeyGate, s.Gate)
	if len(s.Of) > 0 {
		out[KeyOf] = list(s.Of)
	}
	if s.OfOptional {
		out[KeyOfOptional] = true
	}
	if s.EnabledByDefault != nil {
		out[KeyEnabledByDefault] = *s.EnabledByDefault
	}
	if len(s.GatedPaths) > 0 {
		out[KeyGatedPaths] = stringMap(s.GatedPaths)
	}
	if len(s.ValueGatedPaths) > 0 {
		paths := map[string]any{}
		for path, gates := range s.ValueGatedPaths {
			paths[path] = stringMap(gates)
		}
		out[KeyValueGatedPaths] = paths
	}
	if len(s.ValueGates) > 0 {
		out[KeyValueGates] = stringMap(s.ValueGates)
	}
	if len(s.BoundedBy) > 0 {
		out[KeyBoundedBy] = list(s.BoundedBy)
	}
	if s.ComponentRef {
		out[KeyComponentRef] = true
	}
	setString(out, KeyDerived, s.Derived)
	setString(out, KeyDerivedKind, s.DerivedKind)
}

// rules returns what s says about keys together: its key groups and the
// RequiredWhen of its properties.
func rules(s oam.PropertySchema) ([]any, error) {
	var out []any
	for _, group := range s.Exclusive {
		if rule := exclusive(group, s.Properties); rule != nil {
			out = append(out, rule)
		}
	}
	for _, group := range s.AtLeastOne {
		alternatives := []any{}
		for _, key := range group.Keys {
			empty := []any{map[string]any{"type": "array", "maxItems": 0}}
			if !s.Properties[key].Nullable {
				empty = append([]any{map[string]any{"type": "null"}}, empty...)
			}
			alternatives = append(alternatives, requires(key, map[string]any{"not": map[string]any{"anyOf": empty}}))
		}
		if len(alternatives) > 0 {
			out = append(out, map[string]any{"anyOf": alternatives})
		}
	}
	for _, key := range slices.Sorted(maps.Keys(s.Properties)) {
		when := s.Properties[key].RequiredWhen
		if when == nil {
			continue
		}
		condition := set(when.Key, s.Properties[when.Key])
		if when.Equals != nil {
			value, err := plain(when.Equals)
			if err != nil {
				return nil, errors.Wrapf(err, "property %q: requiredWhen", key)
			}
			condition = requires(when.Key, map[string]any{"const": value})
			if held := s.Properties[when.Key].Default; held != nil {
				fallback, err := plain(held)
				if err != nil {
					return nil, errors.Wrapf(err, "property %q: default", when.Key)
				}
				// A key nobody wrote holds its default, and so does one written null
				// unless it is Nullable, so where that is the value the rule names,
				// only another written value turns it off.
				if fallback == value {
					members := []any{value, nil}
					if s.Properties[when.Key].Nullable {
						members = []any{value}
					}
					condition = map[string]any{"properties": map[string]any{when.Key: map[string]any{"enum": members}}}
				}
			}
		}
		out = append(out, map[string]any{"if": condition, "then": set(key, s.Properties[key])})
	}
	return out, nil
}

// exclusive returns the rule of one group of the keys of properties: exactly one
// key set where the group is required, else no two. A feature is set while it is
// on.
func exclusive(group oam.ExclusiveGroup, properties map[string]oam.PropertySchema) map[string]any {
	counts := func(key string) map[string]any {
		onByDefault := properties[key].EnabledByDefault
		if onByDefault == nil {
			return set(key, properties[key])
		}
		switched := func(to bool) map[string]any {
			return requires(key, map[string]any{
				"type":       "object",
				"required":   []any{"enabled"},
				"properties": map[string]any{"enabled": map[string]any{"const": to}},
			})
		}
		if *onByDefault {
			return map[string]any{"not": switched(false)}
		}
		return switched(true)
	}
	alternatives := []any{}
	if group.Required {
		for _, key := range group.Keys {
			alternatives = append(alternatives, counts(key))
		}
		if len(alternatives) == 0 {
			return nil
		}
		return map[string]any{"oneOf": alternatives}
	}
	for i := range group.Keys {
		for j := i + 1; j < len(group.Keys); j++ {
			alternatives = append(alternatives, map[string]any{"allOf": []any{counts(group.Keys[i]), counts(group.Keys[j])}})
		}
	}
	if len(alternatives) == 0 {
		return nil
	}
	return map[string]any{"not": map[string]any{"anyOf": alternatives}}
}

// requires holds where key is written and its value passes schema.
func requires(key string, schema map[string]any) map[string]any {
	return map[string]any{"required": []any{key}, "properties": map[string]any{key: schema}}
}

// set holds where key is written, and not null unless field is Nullable.
func set(key string, field oam.PropertySchema) map[string]any {
	if field.Nullable {
		return map[string]any{"required": []any{key}}
	}
	return requires(key, notNull())
}

func notNull() map[string]any { return map[string]any{"not": map[string]any{"type": "null"}} }

// refuseNull refuses null where s states no type that would, unless s is Nullable.
func refuseNull(out map[string]any, s oam.PropertySchema) {
	if s.Type == "" && len(s.Types) == 0 && !s.Nullable {
		out["not"] = map[string]any{"type": "null"}
	}
}

// plain copies a value a schema holds into new maps, lists and scalars, as JSON
// reads it back. A number comes out as a json.Number with its exact text.
func plain(v any) (any, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return nil, errors.Wrap(err, "the value has no JSON form")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var out any
	if err := decoder.Decode(&out); err != nil {
		return nil, errors.Wrap(err, "read the value back")
	}
	return out, nil
}

func setString[S ~string](out map[string]any, key string, value S) {
	if value != "" {
		out[key] = string(value)
	}
}

func list[S ~string](values []S) []any {
	out := make([]any, len(values))
	for i, value := range values {
		out[i] = string(value)
	}
	return out
}

func stringMap(values map[string]string) map[string]any {
	out := make(map[string]any, len(values))
	for key, value := range values {
		out[key] = value
	}
	return out
}
