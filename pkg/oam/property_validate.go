package oam

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam/internal/requiredfields"
)

// This file is the enforcement half of PropertySchema (schema.go). Until now the
// package only PUBLISHED handler schemas (Transformer.HandlerSchemas) for an
// out-of-process validator to consume; nothing inside launcher checked a property
// map against one. The lowering engine needs that check in-process (D4): an element
// a lowering rule EMITS was never seen by whatever validated the authored document,
// so without a check here a rule could silently produce properties its own target
// handler cannot accept, and the failure would surface far downstream — or not at
// all, as a silently missing field.
//
// THE NULL CONTRACT, stated once because "null" has seven readers this contract binds
// and each round so far aligned one and left the next round to find the one it had not
// touched:
//
//	A value that serializes to JSON null is absent, at every depth, on every path;
//	a null is never a member of any Items type, so a null array element is a type
//	error; reservation is about the KEY being written.
//
// Reservation is checked on the authored surface only. A component is checked before
// any rule can rewrite it, so before any strip; one a lowering rule synthesized
// (Component.synthesized) is exempt, as a synthesized trait (Trait.synthesized) is, so
// neither a reserved value a rule wrote nor a reserved null stripped from rule output
// is judged as authored.
//
// Two boundaries the sentence deliberately does not cross. An empty object is NOT a
// null and is NOT absent — an empty metav1.LabelSelector selects everything where an
// absent one selects nothing, so collapsing them would change what a NetworkPolicy
// admits (builtin/traits/networkpolicy.go). And an UNDECLARED key is outside every
// rule here: the strip reaches only keys a schema declares, the same horizon
// validation itself has.
//
// Scope note: validateProperties and its object walk run on EMITTED elements. The
// authored path has its own entry point, ValidateAuthoredProperties
// (property_validate_authored.go), which reaches the same validatePropertyValue for
// every authored key — so a declared string property written as `123` is a type
// error on either path (go-kure/launcher#325). It is a Transformer method rather
// than a call inside validate() because it needs the registered handlers' schemas,
// which the parser does not have; kurel build calls it right after parsing. A
// caller that invokes Transform without it gets only the handlers' own reads,
// which do not type-check every property.
//
// checkCapabilityValueType (capability.go) is NOT this: it validates a
// ClusterProfile capability rendering against the FLAT schema subset those call
// sites accept (string/integer/boolean, no enum/nested/items — see flatschema.go).
// This file covers the full handler vocabulary. The two are kept apart on purpose:
// merging them would either widen what the flat call sites accept or lose their
// call-site-specific messages. It is also outside the null contract above, by the
// scope sentence rather than by the vocabulary split: it reads a PRESENT null as a
// type error ("expected string, got <nil>") where the contract would read it as
// omission — loud rather than silent, so nothing is wrongly accepted, but it is a
// divergence and it is tracked, with the missing switch default, as
// go-kure/launcher#431.

// validateProperties checks props against schema — a handler's top-level declared
// property set — enforcing every Required field's presence and every present
// field's Type/Enum/nested Properties/Items/AdditionalProperties/AdditionalPropertiesSchema.
//
// The top level never tolerates an undeclared key: a handler declares its complete
// accepted property set, so there is no top-level AdditionalProperties or
// AdditionalPropertiesSchema escape — those apply only within a nested object field
// that declares them.
//
// It checks no top-level key groups; validateTopLevelProperties takes them.
func validateProperties(schema map[string]PropertySchema, props map[string]any, path string) error {
	return validateTopLevelProperties(schema, keyGroups{}, props, path)
}

// validateTopLevelProperties is validateProperties with the handler's top-level
// key groups (topGroups), held as a nested object's PropertySchema.Exclusive and
// AtLeastOne are. Every group the schema declares is checked for shape first
// (checkObjectGroups), so one under an object or array props leaves out is refused
// too.
func validateTopLevelProperties(schema map[string]PropertySchema, groups keyGroups, props map[string]any, path string) error {
	if err := checkObjectGroups(schema, groups, path); err != nil {
		return err
	}
	return validateObjectProperties(schema, groups, false, nil, false, props, path)
}

// validateObjectProperties is validateProperties widened with additionalAllowed and
// valueSchema, for recursing into a nested object field whose schema sets
// PropertySchema.AdditionalProperties or PropertySchema.AdditionalPropertiesSchema.
// A non-nil valueSchema opens the object and types every key it leaves open.
//
// Keys are visited in sorted order at both stages so a props map with several
// problems always reports the same one, rather than a different error per run. A
// malformed key group is reported first, as the schema's error rather than the
// document's; the groups are then checked with Required, before any value: both are
// rules of which keys are set.
//
// folds is foldsKeys of the object's node, false at the top level. Where it holds,
// a declared key written in another letter case sets that key and is held to its
// schema. Its value is checked on a copy and left as written: nothing is renamed,
// normalized or removed under it (go-kure/launcher#2044).
func validateObjectProperties(schema map[string]PropertySchema, groups keyGroups, additionalAllowed bool, valueSchema *PropertySchema, folds bool, props map[string]any, path string) error {
	if err := checkGroups(groups, schema, path); err != nil {
		return err
	}
	set := asDeclared(schema, props, folds)
	for _, key := range slices.Sorted(maps.Keys(schema)) {
		if !schema[key].Required {
			continue
		}
		// An explicit nil counts as absent, not as a present null: `size:` with no
		// value decodes to a nil entry, and a rule that assembles properties in Go
		// can leave a key mapped to nil the same way. Treating that as satisfying
		// Required would let a required field through empty. A bare `v == nil` only
		// catches the untyped case — a rule that assigns an uninitialized Go slice
		// or map (`[]any(nil)`, `map[string]any(nil)`) produces an `any` whose
		// interface value is non-nil even though the data it holds is, and that
		// value still serializes to JSON `null` — so isNullValue is needed here too.
		if v, present := set[key]; !present || isNullValue(v) {
			return requiredError(path, key, "")
		}
	}
	if err := checkExclusive(groups.exclusive, schema, set, true, path, ""); err != nil {
		return err
	}
	if err := checkAtLeastOne(groups.atLeastOne, schema, set, path, ""); err != nil {
		return err
	}
	// After the groups, as checkNestedRequired orders them: a document that sets both
	// members of a group is told that before it is told a conditional key is missing.
	if err := checkRequiredWhen(schema, set, path, ""); err != nil {
		return err
	}
	for _, key := range slices.Sorted(maps.Keys(props)) {
		name, ok := declaredName(schema, key, folds)
		field := schema[name]
		miscased := ok && name != key
		shown := key // key as a refusal writes it
		if !ok {
			switch {
			case valueSchema != nil:
				// A key the object leaves open but types (go-kure/launcher#1615) is
				// handled as a declared optional key from here: its null is stripped
				// and its value validated against the value schema.
				field = *valueSchema
				// The decode hides a key of a map of an API type, and this
				// check reads it first.
				if field.GoValue {
					shown = shownKey(key)
				}
			case additionalAllowed:
				continue
			default:
				return newUnsupportedField(path, key, schema)
			}
		}
		// Normalize an explicit null under an optional declared key to absence, so
		// the classification the Required loop above already makes is what a
		// downstream consumer actually sees. validatePropertyValue used to agree
		// that a null was absent and return it unchanged, but the write-back below
		// then materialized that "absent" value as a PRESENT key — and a handler
		// parser answers presence with a bare map lookup (`v, ok := props[key]`,
		// common.go:1718-1721), so it received a key validation had already decided
		// was not there. Deleting it is not a new rule; it is the existing rule
		// taking effect.
		//
		// Required keys cannot reach here holding a null: the loop above returns
		// %q is required for exactly that case, which is why this needs no Required
		// test of its own and why the order of the two loops is load bearing —
		// reversing them would strip a required null out from under its own check
		// and report a missing key instead of an empty one.
		//
		// No PlatformReserved exception, deliberately. Reservation governs what a user
		// WROTE, so reporting it names the line an author actually typed.
		//
		// On the component and trait surfaces the two rules never meet:
		// enforcePlatformReserved runs upstream of this strip, so what it sees is what
		// a user wrote. An authored component or trait is checked before the first
		// rule that could rewrite it or share its properties map
		// (enforceAuthoredReservations at the start of every lowerDocumentBody round
		// and before a document rule, lowerDocumentBody's pre-rule checks) and again
		// in createApplications or applyTraits; ValidateAuthoredProperties, which
		// strips a nested null here, in the copy it returns for Transform to take
		// (go-kure/launcher#1282), checks the document as authored first
		// (enforceDocumentReservations, go-kure/launcher#635). A component or trait a rule emitted,
		// whose properties are stripped here, is either synthesized and exempt, or —
		// output of a rule whose input was not checked — checked by
		// enforceEmittedComponentReservations or enforceEmittedTraitReservations
		// before this strip, so an explicit null it carries is still refused
		// (go-kure/launcher#609, go-kure/launcher#626). Emission validation runs
		// this on the element's own copy (validateEmittedProperties), so the strip
		// cannot reach another element sharing the map an element was emitted with.
		if isNullValue(props[key]) {
			if !miscased {
				delete(props, key)
			}
			continue
		}
		value := props[key]
		if miscased {
			value = copyPropertyMap(map[string]any{key: value})[key]
		}
		normalized, err := validatePropertyValue(field, value, path+"."+shown)
		if err != nil {
			return withUnsupportedFieldParent(err, key)
		}
		if !miscased {
			props[key] = normalized
		}
	}
	return nil
}

// foldsKeys reports whether the keys schema declares are read in any letter case:
// an open node derived from a Go API type, whose keys are that type's fields. The
// build decodes such an object into the type, which matches a field name ignoring
// case. A node with a value schema is a map, whose keys are data.
func foldsKeys(schema PropertySchema) bool {
	return schema.GoValue && schema.AdditionalProperties && schema.AdditionalPropertiesSchema == nil
}

// declaredName returns the key of schema that an authored key names: key itself,
// else, where folds, the first in sorted order that differs from it only in letter
// case. No built-in node declares two that do.
func declaredName(schema map[string]PropertySchema, key string, folds bool) (string, bool) {
	if _, ok := schema[key]; ok {
		return key, true
	}
	found, ok := "", false
	if folds {
		for name := range schema {
			if strings.EqualFold(name, key) && (!ok || name < found) {
				found, ok = name, true
			}
		}
	}
	return found, ok
}

// asDeclared returns props as the rules of which keys are set read it, and nothing
// else reads it. Where folds and props writes a declared key in another letter
// case, it is a copy that also holds that value under the declared key: the first
// non-null spelling in sorted order, and never in place of a non-null value under
// the declared one. Otherwise it is props itself.
func asDeclared(schema map[string]PropertySchema, props map[string]any, folds bool) map[string]any {
	if !folds {
		return props
	}
	var miscased []string
	for key, value := range props {
		if name, ok := declaredName(schema, key, true); ok && name != key && !isNullValue(value) {
			miscased = append(miscased, key)
		}
	}
	if len(miscased) == 0 {
		return props
	}
	slices.Sort(miscased)
	out := maps.Clone(props)
	for _, key := range miscased {
		name, _ := declaredName(schema, key, true)
		if v, present := out[name]; !present || isNullValue(v) {
			out[name] = props[key]
		}
	}
	return out
}

// checkNestedRequired reports the first Required key missing (absent, or a null as
// isNullValue reads it) from props at the top level, then from an object props holds
// under a declared object field, at any depth, the objects of an array whose Items
// declare them included.
//
// It is the after-merge half of Required (go-kure/launcher#765 for the nested keys,
// go-kure/launcher#1463 for the top level). Authored validation of a trait a
// capability binds clears Required (relaxObjectRequired), because the rendering
// merged in later may supply a key the author left out; applyTraits and the
// lowering fixpoint then call this on the merged properties. It checks presence
// only: a value's shape is validation's business, so a value of the wrong type is
// passed over here.
//
// capability is the matched binding's key, "" when none matched; it only words the
// error.
//
// groups are the top level's, of which only the exclusive ones are enforced, and
// only to at most one: the rendering may set a top-level key the author also set.
// Their Required is not checked and neither are the at-least-one groups, which are
// held to their shape alone; a nested object's groups are checked in full.
func checkNestedRequired(schema map[string]PropertySchema, groups keyGroups, props map[string]any, path, capability string) error {
	if err := checkGroups(groups, schema, path); err != nil {
		return err
	}
	if err := checkExclusive(groups.exclusive, schema, props, false, path, capability); err != nil {
		return err
	}
	if err := checkTopLevelRequired(schema, props, path, capability); err != nil {
		return err
	}
	for _, key := range slices.Sorted(maps.Keys(schema)) {
		v, present := props[key]
		if !present || isNullValue(v) {
			continue
		}
		if err := checkRequiredIn(schema[key], v, path+"."+key, capability); err != nil {
			return err
		}
	}
	return nil
}

// checkTopLevelRequired reports the first Required key of schema that props leaves
// out, in sorted order, an explicit null counted as absent as validateObjectProperties
// counts it. It checks presence only. capability is the matched binding's key, ""
// when none matched, and only words the error.
func checkTopLevelRequired(schema map[string]PropertySchema, props map[string]any, path, capability string) error {
	for _, key := range slices.Sorted(maps.Keys(schema)) {
		if !schema[key].Required {
			continue
		}
		if v, present := props[key]; !present || isNullValue(v) {
			return requiredError(path, key, capability)
		}
	}
	return checkRequiredWhen(schema, props, path, capability)
}

// checkRequiredWhen reports the first property of schema whose RequiredWhen holds
// and that props leaves out (absent, or a null as isNullValue reads it), in sorted
// order. It is read wherever Required is, after it, and follows Required wherever
// that one is relaxed. The rules are checked for shape first, in checkExclusiveGroups.
func checkRequiredWhen(schema map[string]PropertySchema, props map[string]any, path, capability string) error {
	for _, key := range slices.Sorted(maps.Keys(schema)) {
		rule := schema[key].RequiredWhen
		if rule == nil {
			continue
		}
		if v, present := props[key]; present && !isNullValue(v) {
			continue
		}
		if !requiredWhenHolds(rule, schema, props) {
			continue
		}
		return requiredWhenError(path, key, rule, capability)
	}
	return nil
}

// requiredWhenHolds reports whether the rule's key is set, and set to Equals when
// that is given. A key is set when Required would count it present. A value is
// compared by kind, as validatePropertyValue reads it, so a named string type
// equals its string. Against Equals, a key nobody wrote holds its Default.
func requiredWhenHolds(rule *RequiredWhen, schema map[string]PropertySchema, props map[string]any) bool {
	v, present := props[rule.Key]
	if !present || isNullValue(v) {
		if rule.Equals == nil || isNullValue(schema[rule.Key].Default) {
			return false
		}
		v = schema[rule.Key].Default
	}
	rv := reflect.ValueOf(v)
	switch want := rule.Equals.(type) {
	case nil:
		return true
	case string:
		return rv.Kind() == reflect.String && rv.String() == want
	case bool:
		return rv.Kind() == reflect.Bool && rv.Bool() == want
	}
	return false
}

// requiredWhenError is the refusal of a property its RequiredWhen requires and the
// document leaves out, worded as requiredError is for a capability.
func requiredWhenError(path, key string, rule *RequiredWhen, capability string) error {
	var cond string
	switch want := rule.Equals.(type) {
	case nil:
		cond = fmt.Sprintf("%q is set", rule.Key)
	case string:
		cond = fmt.Sprintf("%q is %q", rule.Key, want)
	default:
		cond = fmt.Sprintf("%q is %v", rule.Key, want)
	}
	e := propertyErrorf(PropertyErrorRequired, path, "%q is required when %s", key, cond).withKey(key)
	if capability != "" {
		e.msg = fmt.Sprintf("%s; neither the trait nor capability %q's rendering sets it", e.msg, capability)
		return withCapability(capability, e)
	}
	return e
}

// checkRequiredWhenRules reports a malformed RequiredWhen among schema's
// properties, in sorted order: a key schema does not declare, the property itself, a
// property also Required, an Equals that is neither a string nor a boolean, one
// whose type is not the key's declared type, or one outside the key's Enum.
func checkRequiredWhenRules(schema map[string]PropertySchema, path string) error {
	for _, name := range slices.Sorted(maps.Keys(schema)) {
		field := schema[name]
		rule := field.RequiredWhen
		if rule == nil {
			continue
		}
		keyField, declared := schema[rule.Key]
		switch {
		case rule.Key == name:
			return propertyErrorf(PropertyErrorSchema, path, "schema declares requiredWhen on %q naming the property itself", name)
		case !declared:
			return propertyErrorf(PropertyErrorSchema, path, "schema declares requiredWhen on %q naming key %q, which is not a declared property", name, rule.Key)
		case field.Required:
			return propertyErrorf(PropertyErrorSchema, path, "schema declares %q Required and requiredWhen; a property is required always or conditionally, not both", name)
		case rule.Equals == nil:
			continue
		}
		var want PropertyType
		switch rule.Equals.(type) {
		case string:
			want = PropertyTypeString
		case bool:
			want = PropertyTypeBoolean
		default:
			return propertyErrorf(PropertyErrorSchema, path, "schema declares requiredWhen on %q with an equals of type %T; equals is a string or a boolean", name, rule.Equals)
		}
		// A union leaves Type empty and lists its members in Types.
		keyTypes := keyField.Types
		if keyField.Type != "" {
			keyTypes = []PropertyType{keyField.Type}
		}
		if len(keyTypes) > 0 && !slices.Contains(keyTypes, want) {
			names := make([]string, len(keyTypes))
			for i, kt := range keyTypes {
				names[i] = string(kt)
			}
			return propertyErrorf(PropertyErrorSchema, path, "schema declares requiredWhen on %q with a %s equals, but key %q is declared %s", name, want, rule.Key, strings.Join(names, "/"))
		}
		// enumContainsValue, as a value is held to the Enum: a member of a named
		// string type equals its string.
		if len(keyField.Enum) > 0 && !enumContainsValue(keyField.Enum, rule.Equals) {
			return propertyErrorf(PropertyErrorSchema, path, "schema declares requiredWhen on %q with equals %v, which is not one of key %q's enum values", name, quoteScalar(rule.Equals), rule.Key)
		}
	}
	return nil
}

// quoteScalar renders a string equals quoted and a boolean bare, as an error shows it.
func quoteScalar(v any) string {
	if s, ok := v.(string); ok {
		return strconv.Quote(s)
	}
	return fmt.Sprint(v)
}

// requiredError is the refusal of a missing Required key: the plain wording, or the
// wording that names the capability whose rendering did not supply it either.
func requiredError(path, key, capability string) error {
	return underCapability(propertyErrorf(PropertyErrorRequired, path, "%q is required", key).withKey(key), capability)
}

// underCapability words e for a key checkNestedRequired found missing under
// capability, and returns it as it is outside it, where capability is "".
func underCapability(e *PropertyError, capability string) error {
	if capability != "" {
		e.msg = fmt.Sprintf("%s; neither the trait nor capability %q's rendering sets it", e.msg, capability)
		return withCapability(capability, e)
	}
	return e
}

// checkRequiredIn is checkNestedRequired for one present value: an object's
// malformed groups, then its own Required keys, as validateObjectProperties orders
// them, then its fields; an array's elements in order.
func checkRequiredIn(field PropertySchema, value any, path, capability string) error {
	switch field.Type {
	case PropertyTypeObject:
		obj, ok := asObjectValue(value)
		if !ok {
			return nil
		}
		if err := checkGroups(field.groups(), field.Properties, path); err != nil {
			return err
		}
		if len(field.Properties) > 0 {
			obj = asDeclared(field.Properties, obj, foldsKeys(field))
			// Before the Required keys, so that a missing switch says what to write.
			if err := checkFeatureSwitch(field, obj, path, capability); err != nil {
				return err
			}
			for _, key := range slices.Sorted(maps.Keys(field.Properties)) {
				if !field.Properties[key].Required {
					continue
				}
				if v, present := obj[key]; !present || isNullValue(v) {
					return requiredError(path, key, capability)
				}
			}
			if err := checkExclusive(field.Exclusive, field.Properties, obj, true, path, capability); err != nil {
				return err
			}
			if err := checkAtLeastOne(field.AtLeastOne, field.Properties, obj, path, capability); err != nil {
				return err
			}
			if err := checkNestedRequired(field.Properties, keyGroups{}, obj, path, capability); err != nil {
				return err
			}
		}
		return checkOpenValuesRequired(field, obj, path, capability)
	case PropertyTypeArray:
		items, ok := asArrayValue(value)
		if !ok || field.Items == nil {
			return nil
		}
		for i, item := range items {
			if isNullValue(item) {
				continue
			}
			if err := checkRequiredIn(*field.Items, item, fmt.Sprintf("%s[%d]", path, i), capability); err != nil {
				return err
			}
		}
	case PropertyTypeString, PropertyTypeInteger, PropertyTypeBoolean, PropertyTypeNumber, PropertyTypeClass:
		// A scalar holds no keys. A union (Types) is checked member by member
		// against bare types (validateUnionValue), so it declares none either.
	}
	return nil
}

// checkOpenValuesRequired is checkRequiredIn for the keys an object leaves open and
// types with AdditionalPropertiesSchema: each present, non-null one is held to that
// schema, in sorted order. A declared key has its own schema and is not read here.
func checkOpenValuesRequired(field PropertySchema, obj map[string]any, path, capability string) error {
	if field.AdditionalPropertiesSchema == nil {
		return nil
	}
	for _, key := range slices.Sorted(maps.Keys(obj)) {
		if _, declared := field.Properties[key]; declared || isNullValue(obj[key]) {
			continue
		}
		if err := checkRequiredIn(*field.AdditionalPropertiesSchema, obj[key], path+"."+key, capability); err != nil {
			return err
		}
	}
	return nil
}

// boundCapability is the capability argument of checkNestedRequired: the matched
// key, or "" when no binding matched.
func boundCapability(matched bool, key string) string {
	if !matched {
		return ""
	}
	return key
}

// checkExclusive holds props to groups, the exclusive groups of the object schema
// declares: at most one key of a group set, and, with required, at least one of a
// Required group. A key is set when Required would count it present: present and not
// a null as isNullValue reads it. required is false where Required is not enforced
// either: an authored document's top level, and a top level after a capability merge.
//
// The groups are checked first, since it is the schema that is wrong when they fail.
// capability is checkNestedRequired's, "" outside it; it only words the error.
func checkExclusive(groups []ExclusiveGroup, schema map[string]PropertySchema, props map[string]any, required bool, path, capability string) error {
	if err := checkExclusiveGroups(groups, schema, path); err != nil {
		return err
	}
	for _, group := range groups {
		var set []string
		// unwritten names a key of set that counts though the document never
		// says so: a feature that is on by default.
		var unwritten string
		for _, key := range group.Keys {
			on, byDefault := setsExclusive(schema[key], props[key])
			if !on {
				continue
			}
			set = append(set, key)
			if byDefault {
				unwritten = fmt.Sprintf("; %q is on unless %s.enabled is false", key, key)
			}
		}
		if len(set) > 1 {
			if capability == "" {
				return propertyErrorf(PropertyErrorExclusive, path, "%s are mutually exclusive%s", quotedKeys(set), unwritten)
			}
			return withCapability(capability, propertyErrorf(PropertyErrorExclusive, path, "%s are mutually exclusive; the trait merged with capability %q's rendering sets them together", quotedKeys(set), capability))
		}
		if len(set) == 0 && required && group.Required {
			if capability == "" {
				return propertyErrorf(PropertyErrorExclusive, path, "exactly one of %s is required", quotedKeys(group.Keys))
			}
			return withCapability(capability, propertyErrorf(PropertyErrorExclusive, path, "exactly one of %s is required; neither the trait nor capability %q's rendering sets one", quotedKeys(group.Keys), capability))
		}
	}
	return nil
}

// setsExclusive reports whether v, what the document writes for the property
// field declares, sets its key for an exclusive group. A feature is set while it
// is on; byDefault says that nothing written made it so. Any other property is
// set when written and not null.
func setsExclusive(field PropertySchema, v any) (on, byDefault bool) {
	if field.EnabledByDefault == nil {
		return !isNullValue(v), false
	}
	if obj, ok := asObjectValue(v); ok {
		obj = asDeclared(field.Properties, obj, foldsKeys(field))
		// Only a boolean switches. Anything else leaves the default in force, and is
		// left to the check of the value's type.
		if rv := reflect.ValueOf(obj[featureSwitch]); rv.Kind() == reflect.Bool {
			return rv.Bool(), false
		}
	}
	return *field.EnabledByDefault, *field.EnabledByDefault
}

// checkFeatureSwitch refuses a feature that is written without the switch its
// schema requires, so that the message says both ways out before the plain
// "is required" does. capability is checkNestedRequired's, "" outside it.
func checkFeatureSwitch(field PropertySchema, obj map[string]any, path, capability string) error {
	if field.EnabledByDefault == nil || !field.Properties[featureSwitch].Required ||
		!isNullValue(asDeclared(field.Properties, obj, foldsKeys(field))[featureSwitch]) {
		return nil
	}
	return underCapability(propertyErrorf(PropertyErrorRequired, path, "%q is required: write enabled: true to use this group, or enabled: false to keep its settings while it is off", featureSwitch).withKey(featureSwitch), capability)
}

// CheckFeatureSwitches refuses, in sorted order, a feature of schema that props
// writes without the switch its schema requires, as no object, or with a switch
// that is no boolean, in the words of the document check. It is for a rule that
// reads properties no document check saw, so that settings are not dropped as
// those of a feature that is off. path names props in the refusal. It checks each
// feature of schema and its switch alone, not the other properties. It reads a Go
// value that says itself how it is written (GoValue) as it is, as a build does: one
// that is no map with string keys is refused, for no switch can be read from it.
func CheckFeatureSwitches(schema map[string]PropertySchema, props map[string]any, path string) error {
	for _, name := range slices.Sorted(maps.Keys(schema)) {
		field := schema[name]
		if field.EnabledByDefault == nil || isNullValue(props[name]) {
			continue
		}
		at := path + "." + name
		obj, ok := asObjectValue(props[name])
		if !ok {
			return propertyErrorf(PropertyErrorType, at, "expected object, got %T", props[name])
		}
		if err := checkFeatureSwitch(field, obj, at, ""); err != nil {
			return err
		}
		// A build reads anything but a boolean as off, whatever the default says.
		held := asDeclared(field.Properties, obj, foldsKeys(field))[featureSwitch]
		if !isNullValue(held) && reflect.ValueOf(held).Kind() != reflect.Bool {
			return propertyErrorf(PropertyErrorType, at+"."+featureSwitch, "expected boolean, got %T", held)
		}
	}
	return nil
}

// featureSwitch is the property that switches a feature
// (PropertySchema.EnabledByDefault).
const featureSwitch = "enabled"

// checkFeatureRules reports a property of schema that declares EnabledByDefault
// and is no object with a boolean switch, or whose switch has a default that says
// otherwise, in sorted order.
func checkFeatureRules(schema map[string]PropertySchema, path string) error {
	for _, name := range slices.Sorted(maps.Keys(schema)) {
		field := schema[name]
		if field.EnabledByDefault == nil {
			continue
		}
		if field.Type != PropertyTypeObject || field.Properties[featureSwitch].Type != PropertyTypeBoolean {
			return propertyErrorf(PropertyErrorSchema, path, "schema declares enabledByDefault on %q, which is not an object with a boolean property %q", name, featureSwitch)
		}
		// The published schema and the groups read EnabledByDefault, the build reads
		// the switch's own default.
		switch held := field.Properties[featureSwitch].Default; {
		case *field.EnabledByDefault && held != true:
			return propertyErrorf(PropertyErrorSchema, path, "schema declares enabledByDefault true on %q, whose %q needs default true", name, featureSwitch)
		case !*field.EnabledByDefault && held == true:
			return propertyErrorf(PropertyErrorSchema, path, "schema declares enabledByDefault false on %q, whose %q declares default true", name, featureSwitch)
		}
	}
	return nil
}

// checkAtLeastOne holds props to groups,the at-least-one groups of the object
// schema declares: at least one key of each group set (setsAtLeastOne). It is
// called only where ExclusiveGroup.Required is enforced.
//
// The groups are checked first, since it is the schema that is wrong when they fail.
// capability is checkNestedRequired's, "" outside it; it only words the error.
func checkAtLeastOne(groups []AtLeastOneGroup, schema map[string]PropertySchema, props map[string]any, path, capability string) error {
	if err := checkAtLeastOneGroups(groups, schema, path); err != nil {
		return err
	}
	for _, group := range groups {
		if slices.ContainsFunc(group.Keys, func(key string) bool {
			v, present := props[key]
			return present && setsAtLeastOne(v)
		}) {
			continue
		}
		if capability == "" {
			return propertyErrorf(PropertyErrorAtLeastOne, path, "at least one of %s is required", quotedKeys(group.Keys))
		}
		return withCapability(capability, propertyErrorf(PropertyErrorAtLeastOne, path, "at least one of %s is required; neither the trait nor capability %q's rendering sets one", quotedKeys(group.Keys), capability))
	}
	return nil
}

// setsAtLeastOne reports whether a present value sets its key for an
// AtLeastOneGroup: not a null and not an empty array.
func setsAtLeastOne(v any) bool {
	if isNullValue(v) {
		return false
	}
	items, isArray := asArrayValue(v)
	return !isArray || len(items) > 0
}

// checkGroups reports a malformed group of one object, of either kind, and a
// malformed RequiredWhen among schema's properties first (checkExclusiveGroups).
// Every object visit and CheckSchemaNodeGroups pass through it, so a rule is refused
// wherever a group would be, as the schema's error and before the document's.
func checkGroups(groups keyGroups, schema map[string]PropertySchema, path string) error {
	if err := checkExclusiveGroups(groups.exclusive, schema, path); err != nil {
		return err
	}
	return checkAtLeastOneGroups(groups.atLeastOne, schema, path)
}

// checkAtLeastOneGroups reports a malformed at-least-one group, by the rules of an
// exclusive one: fewer than two keys, a key schema does not declare, a key listed
// twice across the groups, or a key declared Required, which would leave the group
// nothing to say.
func checkAtLeastOneGroups(groups []AtLeastOneGroup, schema map[string]PropertySchema, path string) error {
	seen := make(map[string]bool)
	for i, group := range groups {
		if len(group.Keys) < 2 {
			return propertyErrorf(PropertyErrorSchema, path, "schema declares at-least-one group %d with %d key(s); a group needs at least two", i, len(group.Keys))
		}
		for _, key := range group.Keys {
			field, declared := schema[key]
			switch {
			case !declared:
				return propertyErrorf(PropertyErrorSchema, path, "schema declares at-least-one key %q, which is not a declared property", key)
			case seen[key]:
				return propertyErrorf(PropertyErrorSchema, path, "schema lists at-least-one key %q twice", key)
			case field.Required:
				return propertyErrorf(PropertyErrorSchema, path, "schema declares at-least-one key %q Required; a group's keys are optional, and the group says one is set", key)
			}
			seen[key] = true
		}
	}
	return nil
}

// checkExclusiveGroups reports a malformed group: fewer than two keys, a key schema
// does not declare, a key listed twice across the groups, or a key declared Required,
// which would make every other key of its group unsettable. It reports a malformed
// RequiredWhen among schema's properties first (checkRequiredWhenRules).
func checkExclusiveGroups(groups []ExclusiveGroup, schema map[string]PropertySchema, path string) error {
	if err := checkRequiredWhenRules(schema, path); err != nil {
		return err
	}
	if err := checkFeatureRules(schema, path); err != nil {
		return err
	}
	seen := make(map[string]bool)
	for i, group := range groups {
		if len(group.Keys) < 2 {
			return propertyErrorf(PropertyErrorSchema, path, "schema declares exclusive group %d with %d key(s); a group needs at least two", i, len(group.Keys))
		}
		for _, key := range group.Keys {
			field, declared := schema[key]
			switch {
			case !declared:
				return propertyErrorf(PropertyErrorSchema, path, "schema declares exclusive key %q, which is not a declared property", key)
			case seen[key]:
				return propertyErrorf(PropertyErrorSchema, path, "schema lists exclusive key %q twice", key)
			case field.Required:
				return propertyErrorf(PropertyErrorSchema, path, "schema declares exclusive key %q Required; a group's keys are optional, and the group's Required says one is set", key)
			}
			seen[key] = true
		}
	}
	return nil
}

// checkObjectGroups reports a malformed group of the top level, groups, or of any
// node the schema declares under it, through object fields and array Items alike: a
// capability rendering may supply a value there that validation of what the author
// wrote never visits, and relaxObjectRequired clears the Required that makes a group
// malformed. It reads schema as declared, so a caller that relaxes, fills or merges
// runs it first: a malformed group is refused, whatever the values, before the keys
// it names are checked.
func checkObjectGroups(schema map[string]PropertySchema, groups keyGroups, path string) error {
	if err := checkGroups(groups, schema, path); err != nil {
		return err
	}
	for _, key := range slices.Sorted(maps.Keys(schema)) {
		if err := checkFieldGroups(schema[key], path+"."+key); err != nil {
			return err
		}
	}
	return nil
}

// CheckSchemaNodeNotProperty reports a RequiredWhen or an EnabledByDefault on a node
// that is not a property of an object: a rule names a sibling key and a feature is a
// property of an object, and an array's items, the value schema of an open object and
// a model input are neither, so either would never be read. A
// caller that owns a walk calls it for those nodes (checkFieldGroups does, and the
// loader of a model for an input, its items and its value schema); the properties of
// an object are held to their rules by CheckSchemaNodeGroups on the object.
func CheckSchemaNodeNotProperty(field PropertySchema, path string) error {
	if field.RequiredWhen != nil {
		return propertyErrorf(PropertyErrorSchema, path, "schema declares requiredWhen on a node that is not a property of an object; a rule names a sibling key")
	}
	if field.EnabledByDefault != nil {
		return propertyErrorf(PropertyErrorSchema, path, "schema declares enabledByDefault on a node that is not a property of an object")
	}
	return nil
}

// CheckSchemaNodeGroups reports a malformed exclusive or at-least-one group on one
// declared node: an object node with fewer than two keys in a group, a key it does
// not declare, a key listed twice across its groups of one kind or a key declared
// Required, or any node that is not an object and still declares groups. An object
// node's properties are also held to the rules of RequiredWhen
// (checkRequiredWhenRules). It checks this node only and does not recurse: a caller
// that owns the walk, such as the loader of a model, calls it for each node it visits
// and spells the path itself. path prefixes the error.
func CheckSchemaNodeGroups(field PropertySchema, path string) error {
	if field.Type == PropertyTypeObject {
		return checkGroups(field.groups(), field.Properties, path)
	}
	return checkNoGroups(field, path)
}

// checkNoGroups refuses a group on a node that is not an object.
func checkNoGroups(field PropertySchema, path string) error {
	switch {
	case len(field.Exclusive) > 0:
		return propertyErrorf(PropertyErrorSchema, path, "schema declares exclusive groups on a non-object node; they name keys of an object")
	case len(field.AtLeastOne) > 0:
		return propertyErrorf(PropertyErrorSchema, path, "schema declares at-least-one groups on a non-object node; they name keys of an object")
	}
	return nil
}

// checkFieldGroups is checkObjectGroups for one declared node: an object's groups
// and fields, an array's Items, and no groups on any other node. Items are named "[]".
func checkFieldGroups(field PropertySchema, path string) error {
	if err := CheckSchemaNodeGroups(field, path); err != nil {
		return err
	}
	switch {
	case field.Type == PropertyTypeObject:
		for _, key := range slices.Sorted(maps.Keys(field.Properties)) {
			if err := checkFieldGroups(field.Properties[key], path+"."+key); err != nil {
				return err
			}
		}
		if field.AdditionalPropertiesSchema != nil {
			if err := CheckSchemaNodeNotProperty(*field.AdditionalPropertiesSchema, path+".*"); err != nil {
				return err
			}
			return checkFieldGroups(*field.AdditionalPropertiesSchema, path+".*")
		}
	// An array's elements, and what a union (Types) holds as a list.
	case (field.Type == PropertyTypeArray || len(field.Types) > 0) && field.Items != nil:
		if err := CheckSchemaNodeNotProperty(*field.Items, path+"[]"); err != nil {
			return err
		}
		return checkFieldGroups(*field.Items, path+"[]")
	}
	return nil
}

// quotedKeys renders keys for an error as "a" and "b", or "a", "b" and "c".
func quotedKeys(keys []string) string {
	quoted := make([]string, len(keys))
	for i, key := range keys {
		quoted[i] = strconv.Quote(key)
	}
	if len(quoted) < 2 {
		return strings.Join(quoted, "")
	}
	return strings.Join(quoted[:len(quoted)-1], ", ") + " and " + quoted[len(quoted)-1]
}

// validatePropertyValue checks one value against its declared PropertySchema: the
// value matches schema.Type, an array's elements match schema.Items, an object's
// fields recurse through validateObjectProperties, and — after the type check — the
// value is a member of schema.Enum when one is declared.
//
// Type matching is by reflect.Kind, not by concrete Go type, because the values
// reaching here are not only YAML-decoded (string/bool/int/float64/[]any/
// map[string]any). A lowering rule builds its emitted element's properties in Go,
// where []string, map[string]string and named scalar types are the natural things
// to write; rejecting those would fail correct rule output on its Go
// representation alone.
//
// It returns the normalized value alongside the error: for an array or object,
// asArrayValue/asObjectValue may have built a fresh []any/map[string]any copy from a
// typed Go collection (a rule's own []string or map[string]string), and that copy —
// not the original typed value — is what nested validation actually checked. The
// caller (validateObjectProperties) writes the returned value back into the props
// map it holds, so a downstream consumer's type assertion (e.g. .(map[string]any))
// sees the same normalized shape validation itself checked, instead of the
// original, still-typed value silently surviving unassertable. Scalars are
// normalized the same way (go-kure/launcher#428): a named string, boolean or number
// type (`type Mode string`) is written back as its predeclared type (unnamedScalar),
// and an integer-typed value whose kind or name no reader asserts becomes int (see
// normalizeIntegerValue). An untyped schema (`case "":`) checks no type, so its
// value is left as supplied. A Types union (go-kure/launcher#383) also has an empty
// Type; validateUnionValue checks it against its members and normalizes it as the
// matching member would.
//
// A null reaches here as a whole property value on one path: validateAuthoredProperties
// (property_validate_authored.go) calls this function directly over every authored
// key, without the null-strip validateObjectProperties applies to its own callers —
// that strip is what makes "absent" and "explicit null" the same case for the
// EMITTED path (D4), but the AUTHORED path never goes through it. The early return
// below is what makes an optional field's authored null read as "constrains
// nothing" there too, matching Required's own treatment of it at the caller.
//
// It must NOT apply to an ARRAY ELEMENT, though: the handler parsers assert
// concrete element types (parseStringList's item.(string),
// builtin/components/podspec.go:644-646), so a null element has to fail rather than
// pass through. That case never reaches this early return — the PropertyTypeArray
// case below guards each element explicitly, before the recursive call into this
// function, so a null item is rejected at the array level and this function is
// never invoked on it. An earlier version of this early return had no such guard
// and let a null element through to a parser that then rejected it — a
// schema/parser divergence the schema itself could not express; the array-level
// guard is what closed that without reopening this one.
//
// The ordinary type switch is NOT sufficient to reject a null array element on its
// own, which is why the array case guards explicitly rather than relying on it. The
// switch does handle an UNTYPED nil reaching it directly: isStringValue(nil) is
// false, so `values: [null]` under Items{Type: string} reports "expected string,
// got <nil>". But a TYPED nil collection satisfies the plain type assertion each
// coercer tries first — asArrayValue([]any(nil)) and asObjectValue(map[string]any(nil))
// both return (nil, true) — and iterating the resulting empty collection rejects
// nothing, so `items: [null]` under Items{Type: object} passed on exactly that
// path. The `case "":` branch checks nothing at all, so an untyped Items schema
// accepted a null element too. Both are why the array-level guard is a guard and
// not a comment.
func validatePropertyValue(schema PropertySchema, value any, path string) (_ any, err error) {
	defer func() { describeWanted(err, schema) }()
	if isNullValue(value) {
		// Absent/null. Presence is enforced by Required at the caller; a nil under
		// an optional field constrains nothing. Never reached for an array element
		// — see the doc comment above.
		return value, nil
	}
	// Under a string with no Enum, or a union that lists string, Go bytes are
	// left to the decode as well: it writes them as base64. Under a list they
	// are read as their numbers.
	takesString := schema.Type == PropertyTypeString || slices.Contains(schema.Types, PropertyTypeString)
	if schema.GoValue && takesString && len(schema.Enum) == 0 && isByteSlice(value) {
		return value, nil
	}
	if schema.GoValue && isGoValue(value) {
		// A time.Time, which only a Go program gives, is written as a string that
		// no fixed set holds, so under an Enum it goes on to the type check.
		if _, date := value.(time.Time); !date || len(schema.Enum) == 0 {
			return value, nil
		}
	}

	if schema.Type != "" && len(schema.Types) > 0 {
		// A schema, not a document, is wrong here — the same loud failure as an
		// unsupported Type below.
		return value, propertyErrorf(PropertyErrorSchema, path, "schema declares both type %q and types %v; set exactly one", schema.Type, schema.Types)
	}
	if schema.Type != PropertyTypeObject {
		if err := checkNoGroups(schema, path); err != nil {
			return value, err
		}
	}
	if schema.AdditionalPropertiesSchema != nil && schema.Type != PropertyTypeObject {
		return value, propertyErrorf(PropertyErrorSchema, path, "schema declares a value schema for open keys on a non-object node; it types the keys of an object")
	}
	if len(schema.Of) > 0 && schema.Type != PropertyTypeClass && schema.Type != PropertyTypeString {
		return value, propertyErrorf(PropertyErrorSchema, path, "schema declares `of` on a node that is not of type class or string")
	}
	if err := CheckNamedClassSchema(schema); err != nil {
		return value, propertyErrorf(PropertyErrorSchema, path, "%v", err)
	}

	switch schema.Type {
	case PropertyTypeClass:
		alias, err := CheckClassAlias(schema, value, path)
		if err != nil {
			return value, err
		}
		value = alias
	case "":
		if len(schema.Types) > 0 {
			normalized, err := validateUnionValue(schema, value, path)
			if err != nil {
				return value, err
			}
			value = normalized
			break
		}
		// No declared type: nothing to check beyond Enum below. Reachable for a
		// schema built for a call site that leaves Type empty (flatschema.go).
	case PropertyTypeString:
		if !isStringValue(value) {
			// A boolean or a number here is most often a string written
			// without quotes. The text names the type, never the value: the
			// property may hold a secret.
			hint := ""
			if isBooleanValue(value) || isNumberValue(value) {
				hint = "; quote the value"
			}
			return value, propertyErrorf(PropertyErrorType, path, "expected string, got %T%s", value, hint)
		}
		value = unnamedScalar(value)
	case PropertyTypeBoolean:
		if !isBooleanValue(value) {
			return value, propertyErrorf(PropertyErrorType, path, "expected boolean, got %T", value)
		}
		value = unnamedScalar(value)
	case PropertyTypeInteger:
		if !isIntegerValue(value) {
			// A node derived from an API type reaches fields whose refusal came
			// from the decode, which writes no value: the text names the type
			// only, since a value put under the wrong key may be a secret.
			if schema.GoValue {
				return value, propertyErrorf(PropertyErrorType, path, "expected integer, got %T", value)
			}
			return value, propertyErrorf(PropertyErrorType, path, "expected integer, got %T (%v)", value, value)
		}
		// An unsigned value with no int form is left as written on a GoValue node:
		// the decode takes it into an unsigned field and refuses it for another.
		if schema.GoValue && isAboveMaxInt(value) {
			break
		}
		normalized, err := normalizeIntegerValue(value, path)
		if err != nil {
			return value, err
		}
		value = normalized
	case PropertyTypeNumber:
		if !isNumberValue(value) {
			return value, propertyErrorf(PropertyErrorType, path, "expected number, got %T", value)
		}
		value = unnamedScalar(value)
	case PropertyTypeArray:
		items, ok := asArrayValue(value)
		if !ok {
			return value, propertyErrorf(PropertyErrorType, path, "expected array, got %T", value)
		}
		for i, item := range items {
			elemPath := fmt.Sprintf("%s[%d]", path, i)
			// A null is never a member of any Items type. An element cannot be
			// "absent" the way an object key can — it is present by being in the
			// list, and deleting it would renumber its siblings — so the contract
			// makes it a type error instead. Guarded here rather than left to the
			// type switch below because a typed nil survives that switch; see the
			// doc comment above.
			//
			// Outside the schema.Items guard, deliberately: "no null elements" is a
			// property of the array contract itself, not of a declared element type.
			// An array schema with no Items says nothing about its members, but it
			// does not thereby license a member that no Items type could ever match —
			// and unlike an object's undeclared key with no value schema, whose null this
			// validator leaves alone because deleting it would exceed what the schema describes, an
			// array element cannot be left alone in that sense: it still reaches the
			// handler parser as a nil in a []any, which is the shape the contract
			// exists to keep out.
			if isNullValue(item) {
				return value, propertyErrorf(PropertyErrorNullElement, elemPath, "null is not a valid array element")
			}
			if schema.Items == nil {
				continue
			}
			normalized, err := validatePropertyValue(*schema.Items, item, elemPath)
			if err != nil {
				return value, err
			}
			items[i] = normalized
		}
		value = items
	case PropertyTypeObject:
		obj, ok := asObjectValue(value)
		if !ok {
			// A Go map keyed by integers is written with those numbers as its
			// keys, so a node derived from an API type leaves it to the decode.
			if schema.GoValue && isIntegerKeyedMap(value) {
				return value, nil
			}
			return value, propertyErrorf(PropertyErrorType, path, "expected object, got %T", value)
		}
		if err := checkFeatureSwitch(schema, obj, path, ""); err != nil {
			return value, err
		}
		// Run unconditionally, even when schema.Properties is nil: a nil map has no
		// declared keys, so every key in obj is "not declared" by definition, and
		// validateObjectProperties/AdditionalProperties (defaulting to false, i.e.
		// closed, and opened by a non-nil AdditionalPropertiesSchema) is exactly what
		// decides whether that is accepted. Skipping the call
		// here previously let AdditionalProperties:false silently accept anything when
		// a handler declared an object-typed field with no sub-schema at all.
		if err := validateObjectProperties(schema.Properties, schema.groups(), schema.AdditionalProperties, schema.AdditionalPropertiesSchema, foldsKeys(schema), obj, path); err != nil {
			return value, err
		}
		value = obj
	default:
		// A schema, not a document, is wrong here: some handler declared a type
		// outside the PropertyType vocabulary. Silently accepting it would make the
		// field unvalidated forever, so it fails loudly at the one place that reads
		// the schema.
		return value, propertyErrorf(PropertyErrorSchema, path, "schema declares unsupported property type %q", schema.Type)
	}

	if len(schema.Enum) > 0 {
		// A schema, not a document, is wrong here — same shape as the unsupported-type
		// failure above, and for the same reason: it fails at the one place that reads
		// the schema rather than silently mis-comparing forever.
		//
		// Enum members are compared against a value this function has already
		// NORMALIZED — an object's explicit nulls stripped, a typed collection copied
		// into []any/map[string]any — while the declared members are left exactly as
		// written. So a member holding a null where the value's own null would have
		// been stripped or rejected can never match a value that reached this line:
		// Enum{{"x": nil}} under a declared "x" stopped matching `{x: null}` the moment
		// the strip existed.
		//
		// Only THERE, though. The strip reaches exactly the keys a schema declares:
		// a key an object leaves to AdditionalProperties: true, with no value schema, is
		// skipped by validateObjectProperties untouched, as is everything inside an array element
		// with no Items schema and everything below a schema with no declared Type. A
		// value holding a null in one of those places reaches the comparison as
		// written, so a member holding the same null is matchable and refusing it
		// would refuse a working schema (go-kure/launcher#481). The member is
		// therefore walked alongside this schema, by enumMemberHoldsStrippedNull,
		// rather than scanned for a null anywhere.
		//
		// Refused per MEMBER, not per schema type. Refusing every Enum declared on an
		// array or object type would be simpler to state, but it also refuses the
		// null-free compound enums that keep matching perfectly well — and
		// PropertySchema is exported, so a handler outside this repo would see a schema
		// this validator used to accept start failing for a reason that does not apply
		// to it. Only the members that can never match are refused.
		//
		// Normalizing members instead was the other option, and is the expensive one:
		// it would make Enum one more reader of "null" that has to reproduce the strip
		// exactly, forever. enumMemberHoldsStrippedNull is still a null reader, but a
		// far cheaper one — it only answers "is there a null in this literal where the
		// strip would have removed one", and never rewrites the member.
		//
		// The comment this replaces cited TestBuiltinHandlerSchemaEnumsAreScalar as
		// asserting that no built-in schema declares an Enum on a non-scalar type. That
		// test existed — in package kurel, not here, which is why a grep of this package
		// missed it — and it asserted the rule this arm no longer implements. It has
		// been retargeted to the rule below and renamed
		// TestBuiltinHandlerSchemaEnumMembersHoldNoNull, walking the schemas that ship
		// for a member holding a null through CheckEnumMembersHoldNoNull — a stricter,
		// schema-less reading of this rule (go-kure/launcher#464). Nothing asserts the
		// per-TYPE property any more, and this arm does not need it to be true.
		for i, member := range schema.Enum {
			if enumMemberHoldsStrippedNull(schema, member, 0) {
				return value, propertyErrorf(
					PropertyErrorSchema, path,
					"schema declares Enum member %d holding a null, which no validated value can match", i)
			}
		}
		if !enumContainsValue(schema.Enum, value) {
			return value, propertyErrorf(PropertyErrorEnum, path, "value %v not in allowed set %v", shownEnumValue(value), schema.Enum)
		}
	}
	return value, nil
}

// shownEnumValue is how a refusal writes a value outside a fixed set: a number,
// a bool or a Readable string as it is, and anything else not at all, since a
// value pasted into the wrong field may be a credential (go-kure/launcher#1878).
func shownEnumValue(value any) any {
	v := reflect.ValueOf(value)
	switch {
	case v.Kind() == reflect.Bool || v.CanInt() || v.CanUint() || v.CanFloat():
		return value
	case v.Kind() == reflect.String && requiredfields.Readable(v.String()):
		return v.String()
	}
	return requiredfields.UnreadableValue
}

// shownKey is how a refusal writes the key of a map derived from an API type: as
// it is where it is Readable or a qualified name such as a label key, and not at
// all otherwise, since such a key is any text and can be a URL with a password
// (go-kure/launcher#1878).
func shownKey(key string) string {
	if requiredfields.Readable(key) || len(validation.IsQualifiedName(key)) == 0 {
		return key
	}
	return requiredfields.UnreadableKey
}

// isByteSlice reports a slice of bytes, named or not.
func isByteSlice(value any) bool {
	v := reflect.ValueOf(value)
	return v.Kind() == reflect.Slice && v.Type().Elem().Kind() == reflect.Uint8
}

// isGoValue reports a value that says itself how it is written: a struct or a
// pointer, a json.Marshaler (a json.RawMessage among them) or a json.Number. A
// document decodes to none of these (ReadAuthored).
func isGoValue(value any) bool {
	switch value.(type) {
	case json.Marshaler, json.Number:
		return true
	}
	kind := reflect.ValueOf(value).Kind()
	return kind == reflect.Struct || kind == reflect.Pointer
}

// isIntegerKeyedMap reports a Go map whose keys are integers.
func isIntegerKeyedMap(value any) bool {
	v := reflect.ValueOf(value)
	if v.Kind() != reflect.Map {
		return false
	}
	k := v.Type().Key().Kind()
	return k >= reflect.Int && k <= reflect.Uintptr
}

// validateUnionValue checks value against a Types union (go-kure/launcher#383): it is
// accepted when it matches any member, and is normalized by exactly the single-Type
// path that member names, so a union leaf's reader sees the same shapes a
// single-typed leaf's reader does (an unsigned integer becomes int, a named string
// becomes string, and so on).
//
// Every member whose kind the value matches is tried, in declared order, and the
// first that validates decides the normalization — so acceptance never depends on
// the order members are listed in, only which member normalizes a value two of them
// accept (integer before number turns a uint16 into int; number first keeps it).
// A member can match by kind and still refuse the value: 2^63 as a uint64 is an
// integer with no int representation, which the number member still takes. Only
// when every kind-matching member refuses is the value rejected, with the FIRST
// such member's own error, since the "expected one of" message would hide the real
// reason.
//
// The member list itself is checked first, since it is the schema that is wrong
// when it fails: at least two distinct members, each a scalar type or array. An
// array member is checked as a Type: array leaf whose Items are the union node's own
// (nil Items say nothing about the elements, as for an array leaf), so a field that
// takes one name or a list of names is `Types: [string, array]` with string Items.
// An object member would need Properties of its own, and the node has one set of
// them for no member in particular, so it stays refused. A single member is just
// Type spelled differently.
func validateUnionValue(schema PropertySchema, value any, path string) (any, error) {
	types := schema.Types
	if len(types) < 2 {
		return value, propertyErrorf(PropertyErrorSchema, path, "schema declares types %v: a union needs at least two members (use type for one)", types)
	}
	seen := make(map[PropertyType]bool, len(types))
	for _, typ := range types {
		if _, ok := unionMemberMatches[typ]; !ok {
			return value, propertyErrorf(PropertyErrorSchema, path, "schema declares types member %q, but a union member is a scalar type (string, integer, number, boolean) or array", typ)
		}
		if seen[typ] {
			return value, propertyErrorf(PropertyErrorSchema, path, "schema declares types member %q more than once", typ)
		}
		seen[typ] = true
	}
	if seen[PropertyTypeArray] && schema.Items != nil && !IsScalarItems(*schema.Items) {
		return value, propertyErrorf(PropertyErrorSchema, path, "schema declares an array member of types whose items are not one scalar type (string, integer, number or boolean)")
	}
	var firstErr error
	for _, typ := range types {
		if !unionMemberMatches[typ](value) {
			continue
		}
		normalized, err := validatePropertyValue(PropertySchema{Type: typ, Items: schema.Items}, value, path)
		if err == nil {
			return normalized, nil
		}
		if firstErr == nil {
			firstErr = err
		}
	}
	if firstErr != nil {
		return value, firstErr
	}
	return value, propertyErrorf(PropertyErrorType, path, "expected one of %s, got %T", joinPropertyTypes(types), value)
}

// IsScalarItems reports whether an Items schema is a plain value: one scalar Type and
// no union of its own. A union's array member takes only such items, because the
// required-key, reserved-field and key-group walks below an array read a single
// array Type and so would never reach the items of a union member.
func IsScalarItems(items PropertySchema) bool {
	if len(items.Types) != 0 {
		return false
	}
	return items.Type == PropertyTypeString || items.Type == PropertyTypeInteger ||
		items.Type == PropertyTypeNumber || items.Type == PropertyTypeBoolean
}

// unionMemberMatches is the set of types a Types union may list, each with the kind
// test its single-Type case in validatePropertyValue applies first.
var unionMemberMatches = map[PropertyType]func(any) bool{
	PropertyTypeString:  isStringValue,
	PropertyTypeInteger: isIntegerValue,
	PropertyTypeNumber:  isNumberValue,
	PropertyTypeBoolean: isBooleanValue,
	PropertyTypeArray: func(value any) bool {
		_, ok := asArrayValue(value)
		return ok
	},
}

// joinPropertyTypes renders a union's members for a type-error message, in declared
// order.
func joinPropertyTypes(types []PropertyType) string {
	out := string(types[0])
	for _, typ := range types[1:] {
		out += ", " + string(typ)
	}
	return out
}

// enforcePlatformReserved rejects an AUTHORED value for any property the schema marks
// PropertySchema.PlatformReserved (D3). Callers run it on a props map before capability
// rendering is merged into it (before resolveCapability), so what it sees is exactly
// what a user wrote: a value the platform itself supplies through capability rendering
// arrives afterwards and is never visible here.
//
// Presence, not value, is the violation — including a key authored with an explicit
// null. This is deliberately the inverse of the Required rule above, where null counts
// as absent: there, an empty value fails to supply something mandatory; here, writing
// the key at all is the authorship attempt being refused, and reporting it names the
// line the user actually wrote instead of silently ignoring it.
//
// Emitted-property validation normalizes an explicit null to absence
// (validateObjectProperties, above) and does NOT exempt reserved keys from that.
//
// This runs upstream of emission validation, so what it sees is what a user wrote. On
// the component surface the callers keep that true by skipping a component a lowering
// rule synthesized (Component.synthesized) and by checking an authored one before any
// rule can rewrite it — enforceAuthoredReservations at the start of every
// lowerDocumentBody round and before a DocumentLoweringRule, lowerDocumentBody before
// a ComponentLoweringRule, createApplications otherwise. The output of a rule whose input was not checked stays
// authored, and enforceEmittedComponentReservations checks its components as they are
// emitted, before emission validation removes an explicit null
// (go-kure/launcher#609). rendered is the element's record of the reserved values a
// rule wrote with Component.RenderReserved or Trait.RenderReserved: a reserved key
// holding the value recorded at its own path is the rule's output, not authored, and
// is passed over; any other value in it, copied from anywhere or changed since, is
// refused as before. The trait surface works the same way: an unsealed trait is
// checked at the start of every round and before its capability merge, a sealed one
// only when a rule whose input was not checked emitted it (Trait.synthesized false),
// and then first by enforceEmittedTraitReservations as it is emitted
// (go-kure/launcher#626). No built-in component schema
// declares a reserved property today: all 11 PlatformReserved declarations are on
// trait schemas — 8 written literally (builtin/traits/expose_rule.go and ingress.go)
// plus the 3 schemaNetworkPolicy(true) calls in the ExposeRule, IngressHandler and
// HTTPRouteHandler PropertySchema methods — and every components-side
// schema*(reserved) call passes false, so the component-side checks are exercised by
// tests (platform_reserved_test.go), not by a built-in.
//
// A key the schema does not declare is passed over: it is validateProperties' business,
// and reporting it here would duplicate that message with a misleading reason.
//
// Nested declared objects are walked as well, and so are the items of a declared array
// of objects (enforceReservedValue), so a reservation on an inner field is enforced
// wherever it is declared rather than only at the top level (go-kure/launcher#635). No schema
// declares a nested reserved field today; the walk exists so declaring one later is
// enforcement, not documentation — the exact gap D3 was written to close.
//
// where is the position of the properties checked: an authored component or trait
// passes its Position and names, and the refusal is located there. A rule-emitted
// element passes the zero value, and its refusal carries the kind and no position,
// as every emission refusal does (go-kure/launcher#1469).
func enforcePlatformReserved(schema map[string]PropertySchema, props map[string]any, rendered renderedValues, path string, where PropertyError) error {
	err := enforceReservedObject(schema, nil, false, props, rendered, "", path)
	if err != nil && where.Position != "" {
		return locate(err, path, where)
	}
	return err
}

// enforceReservedObject is enforcePlatformReserved over one declared object. at is
// the object's own RenderReserved path below the properties map ("" at the top),
// tracked apart from path, which is the human-readable prefix a caller passes; a
// reserved key is exempt only while it holds the value rendered records at its path.
// valueSchema is the object's AdditionalPropertiesSchema, nil when it has none: a key
// the object leaves open is walked against it, and an undeclared key is otherwise
// validateProperties' business. folds, set for an open nested object with no value
// schema, derived from an API type or not, reserves a declared key in any letter
// case (go-kure/launcher#2044).
func enforceReservedObject(schema map[string]PropertySchema, valueSchema *PropertySchema, folds bool, props map[string]any, rendered renderedValues, at, path string) error {
	if (len(schema) == 0 && valueSchema == nil) || len(props) == 0 {
		return nil
	}
	// Sorted, like validateObjectProperties: a props map with several violations must
	// always report the same one rather than a different one per run.
	for _, key := range slices.Sorted(maps.Keys(props)) {
		name, ok := declaredName(schema, key, folds)
		field := schema[name]
		if !ok {
			if valueSchema == nil {
				continue
			}
			field = *valueSchema
		}
		keyRendered, keyAt := rendered.child(at, key)
		if field.PlatformReserved {
			if keyRendered.exempts(keyAt, field, props[key]) {
				continue
			}
			pe := propertyErrorf(PropertyErrorPlatformReserved, path,
				"%q is platform-reserved and may only be set via ClusterProfile capability rendering: %v", key, ErrPlatformReserved).withKey(key)
			pe.cause = ErrPlatformReserved
			return pe
		}
		if err := enforceReservedValue(field, props[key], keyRendered, keyAt, path+"."+key); err != nil {
			return err
		}
	}
	return nil
}

// enforceReservedValue is enforcePlatformReserved's descent into one declared value:
// a declared object's fields, and each item of a declared array whose Items schema
// can itself hold a reservation (an object, or an array of them), named by its index
// as validatePropertyValue names it. The walk follows the schema, not the value, so
// it ends at the schema's depth whatever the value holds. An array item has no
// RenderReserved path, so nothing below one is exempt.
func enforceReservedValue(field PropertySchema, value any, rendered renderedValues, at, path string) error {
	switch field.Type {
	case PropertyTypeObject:
		if len(field.Properties) == 0 && field.AdditionalPropertiesSchema == nil {
			return nil
		}
		obj, ok := asObjectValue(value)
		if !ok {
			// Not a map: validatePropertyValue reports the type mismatch, except for a
			// Go value on a GoValue node, which it takes as written and this walk
			// does not look inside.
			return nil
		}
		folds := field.AdditionalProperties && field.AdditionalPropertiesSchema == nil
		return enforceReservedObject(field.Properties, field.AdditionalPropertiesSchema, folds, obj, rendered, at, path)
	case PropertyTypeArray:
		if field.Items == nil {
			return nil
		}
		items, ok := asArrayValue(value)
		if !ok {
			// Not an array: validatePropertyValue reports the type mismatch.
			return nil
		}
		for i, item := range items {
			if err := enforceReservedValue(*field.Items, item, nil, "", fmt.Sprintf("%s[%d]", path, i)); err != nil {
				return err
			}
		}
	default:
		// A scalar declares nothing below itself to reserve.
	}
	return nil
}

// declaredFields renders a schema's key set for an unsupported-field message, so the
// error names what the handler does accept. Sorted for a stable message.
func declaredFields(schema map[string]PropertySchema) string {
	if len(schema) == 0 {
		return "(none)"
	}
	keys := slices.Sorted(maps.Keys(schema))
	out := keys[0]
	for _, k := range keys[1:] {
		out += ", " + k
	}
	return out
}

// isStringValue accepts any string-kinded value, including a named string type such
// as a rule's own enum-ish constant type.
func isStringValue(value any) bool {
	_, ok := asStringValue(value)
	return ok
}

func isBooleanValue(value any) bool {
	return reflect.ValueOf(value).Kind() == reflect.Bool
}

// isIntegerValue accepts any Go integer kind, plus a float with no fractional part —
// a YAML numeric literal decodes to float64 through interface{}, and a rule may
// construct either. NaN and ±Inf fail, since neither equals its own truncation.
func isIntegerValue(value any) bool {
	rv := reflect.ValueOf(value)
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return true
	case reflect.Float32, reflect.Float64:
		f := rv.Float()
		return f == math.Trunc(f) && !math.IsInf(f, 0)
	default:
		return false
	}
}

// isAboveMaxInt reports an unsigned integer too large for an int.
func isAboveMaxInt(value any) bool {
	rv := reflect.ValueOf(value)
	return rv.CanUint() && rv.Uint() > math.MaxInt
}

// normalizeIntegerValue rewrites an accepted integer whose Go type the property
// readers could not assert into a plain int (go-kure/launcher#418,
// go-kure/launcher#428). isIntegerValue matches by reflect.Kind, but the readers
// downstream used to type-switch on concrete types — toInt32/toInt64 in
// builtin/components/common.go on float64/int/int32/int64, toIngressPort on
// float64/int only — and treat anything else as "not an integer", so a uint32
// replicas passed validation and then rendered the schema default. Writing the
// value back as int, the type gopkg.in/yaml.v3 decodes an integer literal to, gave
// every reader a shape it handled. The builtin readers now all read through
// IntegerValue (go-kure/launcher#525) and accept every kind themselves; the
// rewrite stays so that a handler outside this repository, still switching on
// the decoder set, keeps receiving it.
//
// The decoder set is returned unchanged: a value whose type is exactly int, int32,
// int64 or float64. So is an integral value of the predeclared float32, which this
// function has never rewritten. Everything else that passed isIntegerValue is
// rewritten:
//
//   - int8, int16 and every unsigned kind, named or not, become int.
//   - A NAMED type of kind int, int32 or int64 (`type Replicas int32`) becomes int
//     too, not its underlying type: int is the one integer type a reader written
//     against the decoder set is sure to accept.
//   - A named float type becomes its underlying float64/float32 (unnamedScalar); an
//     integral float64 is already in the decoder set.
//
// A value with no int representation is an error rather than a truncation: an
// unsigned value above math.MaxInt, or (on a 32-bit platform) a named int64 outside
// the int range. The wrapped value would read as a real one.
func normalizeIntegerValue(value any, path string) (any, error) {
	rv := reflect.ValueOf(value)
	switch rv.Kind() {
	case reflect.Int, reflect.Int32, reflect.Int64:
		if !isNamedScalar(rv) {
			return value, nil
		}
		i := rv.Int()
		if int64(int(i)) != i {
			return value, propertyErrorf(PropertyErrorRange, path, "integer %d out of range (min %d, max %d)", i, math.MinInt, math.MaxInt)
		}
		return int(i), nil
	case reflect.Int8, reflect.Int16:
		return int(rv.Int()), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		u := rv.Uint()
		if u > math.MaxInt {
			return value, propertyErrorf(PropertyErrorRange, path, "integer %d out of range (max %d)", u, math.MaxInt)
		}
		return int(u), nil
	default:
		return unnamedScalar(value), nil
	}
}

// predeclaredScalarTypes maps each scalar reflect.Kind to the predeclared Go type of
// that kind — the type a named scalar type (`type Mode string`) is defined over.
var predeclaredScalarTypes = map[reflect.Kind]reflect.Type{
	reflect.String:  reflect.TypeFor[string](),
	reflect.Bool:    reflect.TypeFor[bool](),
	reflect.Int:     reflect.TypeFor[int](),
	reflect.Int8:    reflect.TypeFor[int8](),
	reflect.Int16:   reflect.TypeFor[int16](),
	reflect.Int32:   reflect.TypeFor[int32](),
	reflect.Int64:   reflect.TypeFor[int64](),
	reflect.Uint:    reflect.TypeFor[uint](),
	reflect.Uint8:   reflect.TypeFor[uint8](),
	reflect.Uint16:  reflect.TypeFor[uint16](),
	reflect.Uint32:  reflect.TypeFor[uint32](),
	reflect.Uint64:  reflect.TypeFor[uint64](),
	reflect.Uintptr: reflect.TypeFor[uintptr](),
	reflect.Float32: reflect.TypeFor[float32](),
	reflect.Float64: reflect.TypeFor[float64](),
}

// isNamedScalar reports whether rv holds a scalar of a named (defined) type rather
// than the predeclared type of its kind.
func isNamedScalar(rv reflect.Value) bool {
	t, ok := predeclaredScalarTypes[rv.Kind()]
	return ok && rv.Type() != t
}

// unnamedScalar converts a value of a named scalar type to the predeclared type of
// its kind — `Mode("rolling")` to `"rolling"` — so a reader's concrete type
// assertion (`.(string)`, `.(bool)`) accepts it (go-kure/launcher#428). Any other
// value, including one already of a predeclared type, is returned unchanged.
func unnamedScalar(value any) any {
	rv := reflect.ValueOf(value)
	if !isNamedScalar(rv) {
		return value
	}
	return rv.Convert(predeclaredScalarTypes[rv.Kind()]).Interface()
}

// isNumberValue accepts any Go integer or floating-point kind.
func isNumberValue(value any) bool {
	_, ok := asFloatValue(value)
	return ok
}

// isNullValue reports whether value is a bare nil interface OR a typed nil map,
// slice, pointer, channel or function — round-9 Codex regression (property_validate.go:63):
// asArrayValue/asObjectValue's type assertions succeed on a typed nil
// ([]any(nil), map[string]any(nil)) with ok=true, so a plain `value == nil` check
// lets one through as a present, validly-typed empty collection even though
// encoding/json marshals it as `null`, not `[]`/`{}` (see IsNullValue below on
// why the encoder has to be named). A rule that assigns an
// uninitialized Go slice or map to a Properties entry hits this by construction,
// with no unusual authoring required.
func isNullValue(value any) bool {
	if value == nil {
		return true
	}
	switch rv := reflect.ValueOf(value); rv.Kind() {
	// reflect.Interface is unreachable through this signature — reflect.ValueOf
	// unwraps the interface, so a nil one has already returned above and a non-nil
	// one reports the dynamic type's kind. It is listed for completeness against a
	// future caller that passes a reflect.Value through, not because it fires.
	case reflect.Map, reflect.Slice, reflect.Pointer, reflect.Chan, reflect.Func, reflect.Interface:
		return rv.IsNil()
	default:
		return false
	}
}

// IsNullValue reports whether value is nil — a bare nil interface, or a non-nil
// interface holding a nil map, slice, pointer, channel or function. It is the
// exported form of isNullValue above, and with it the null contract this package
// enforces: a value that is null is ABSENT, not present-and-empty.
//
// It is a NIL predicate, not a serialization oracle, and the difference is worth
// stating because the contract it serves is phrased in serialization terms — a
// phrasing that is ENCODER-SPECIFIC. Under encoding/json, and so under
// sigs.k8s.io/yaml which routes through it, a nil map or slice marshals to `null`
// where an allocated empty one marshals to `{}`/`[]`; that is the pairing the
// contract's wording comes from. gopkg.in/yaml.v3 — this package's own YAML
// library — does not agree: its encoder dispatches on reflect.Kind and sends a nil
// map to the mapping emitter and a nil slice to the sequence emitter
// (gopkg.in/yaml.v3@v3.0.1 encode.go:160-176), rendering `{}` and `[]`, so under
// that encoder the two shapes are indistinguishable in the output. Nil-ness is
// what this predicate reports either way, which is precisely why it is the right
// check: the encoder varies, the value does not.
//
// It also diverges from every encoder outside the shapes a decoded document
// produces: a nil channel or func is reported null here although encoding/json
// cannot marshal either at all, and a non-nil value with a custom MarshalJSON that
// emits `null` is reported not-null. Neither shape survives a round trip through a
// document, so neither reaches a property map by decoding.
//
// It exists because that contract has to hold in packages that cannot see
// isNullValue. A parser reading an optional property must classify a null with
// this rather than with `value == nil`: a TYPED nil (map[string]any(nil),
// []any(nil)) is a non-nil interface holding a nil value, so `== nil` is false
// and a `.(map[string]any)` assertion on it SUCCEEDS with ok=true and a nil map.
// The key then reads as an authored empty collection, which for a selector-shaped
// field is the widest possible value where the same input everywhere else means
// the narrowest. An uninitialized Go map or slice in a lowering rule produces
// that shape by construction, with no unusual authoring required.
func IsNullValue(value any) bool {
	return isNullValue(value)
}

// IntegerValue reports value as an int64 when it is a whole number: any Go integer
// kind, named or not, or a finite float with no fractional part — the shape a YAML
// numeric literal takes through interface{}. It is the one conversion every
// integer property reader shares (go-kure/launcher#525), so a reader accepts
// exactly the kinds isIntegerValue lets through validation instead of the subset
// its own type switch happens to list.
//
// A value int64 cannot hold is refused, never wrapped: an unsigned value above
// math.MaxInt64, or a float outside -2^63 <= f < 2^63. The caller still range-checks the
// result against its own target — a port, an int32 replica count — and refuses what
// does not fit rather than converting it.
func IntegerValue(value any) (int64, bool) {
	rv := reflect.ValueOf(value)
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return rv.Int(), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		u := rv.Uint()
		if u > math.MaxInt64 {
			return 0, false
		}
		return int64(u), true
	case reflect.Float32, reflect.Float64:
		f := rv.Float()
		if math.IsNaN(f) || math.IsInf(f, 0) || f != math.Trunc(f) {
			return 0, false
		}
		// -2^63 is exactly representable and in range; +2^63 (what math.MaxInt64
		// rounds to as a float) is not, hence ">=" on the upper bound only.
		if f < math.MinInt64 || f >= math.MaxInt64 {
			return 0, false
		}
		return int64(f), true
	default:
		return 0, false
	}
}

// IntegerInRange is IntegerValue bounded to lo..hi; its error names the true reason
// (not a number, not whole, not finite, or out of range — beyond int64 included).
func IntegerInRange(value any, lo, hi int64) (int64, error) {
	outside := "must be an integer between %d and %d, got %s"
	if n, ok := IntegerValue(value); ok {
		if n < lo || n > hi {
			return 0, errors.Errorf(outside, lo, hi, strconv.FormatInt(n, 10))
		}
		return n, nil
	}
	rv := reflect.ValueOf(value)
	switch rv.Kind() {
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return 0, errors.Errorf(outside, lo, hi, strconv.FormatUint(rv.Uint(), 10))
	case reflect.Float32, reflect.Float64:
		switch f := rv.Float(); {
		case math.IsNaN(f) || math.IsInf(f, 0):
			return 0, errors.Errorf("must be an integer, got %T %v (not finite)", value, value)
		case f != math.Trunc(f):
			return 0, errors.Errorf("must be an integer, got %T %v (not a whole number)", value, value)
		default:
			return 0, errors.Errorf(outside, lo, hi, strconv.FormatFloat(f, 'f', -1, 64))
		}
	default:
		return 0, errors.Errorf("must be an integer, got %T", value)
	}
}

// enumMemberMaxDepth bounds the walk over a declared Enum member
// (enumMemberHoldsStrippedNull and the helpers it falls back to). An Enum member is a
// schema literal, so nothing legitimate comes close; the cap exists only so a self-
// referential map handed in by a buggy handler cannot hang the validator — here, or
// in equalPropertyValues, whose recursion over a member only this cap bounds.
const enumMemberMaxDepth = 32

// enumMemberHoldsStrippedNull reports whether an Enum member declared on schema holds
// a null where validatePropertyValue would have stripped or rejected the value's own,
// so the member can never match anything that reaches the Enum comparison. It walks
// the member alongside schema, mirroring what validatePropertyValue normalizes:
//
//   - The member itself null: a null value returns before the comparison.
//   - An object schema: a DECLARED key holding a null is stripped from the value, and
//     a declared key's non-null value is walked against its own field schema. A key
//     left to AdditionalProperties: true is not normalized at all, so a null anywhere
//     under it is matchable and only the depth cap applies. A key typed by an
//     AdditionalPropertiesSchema is normalized like a declared one and walked against
//     that schema.
//   - An array schema: a null element is rejected whatever Items says; a non-null
//     element is walked against Items, or — with no Items — not normalized.
//   - No declared Type: nothing is normalized, so only the depth cap applies.
//
// Where the member cannot match regardless of nulls — a shape that is not the schema's
// type, or a key a closed object would refuse — containsNullValue's schema-less
// answer is kept, so those members are refused exactly as they were before the walk
// learned the schema (go-kure/launcher#481).
//
// Exceeding enumMemberMaxDepth counts as holding a null, for the reason
// containsNullValue gives.
func enumMemberHoldsStrippedNull(schema PropertySchema, member any, depth int) bool {
	if isNullValue(member) || depth >= enumMemberMaxDepth {
		return true
	}
	switch schema.Type {
	case "":
		// A union reads a list as Type array does, with the union's own Items.
		if _, isList := asArrayValue(member); isList && slices.Contains(schema.Types, PropertyTypeArray) {
			return enumMemberHoldsStrippedNull(PropertySchema{Type: PropertyTypeArray, Items: schema.Items}, member, depth)
		}
		return exceedsEnumMemberDepth(member, depth)
	case PropertyTypeArray:
		items, ok := asArrayValue(member)
		if !ok {
			return containsNullValue(member, depth)
		}
		for _, item := range items {
			if schema.Items == nil {
				if isNullValue(item) || exceedsEnumMemberDepth(item, depth+1) {
					return true
				}
				continue
			}
			if enumMemberHoldsStrippedNull(*schema.Items, item, depth+1) {
				return true
			}
		}
		return false
	case PropertyTypeObject:
		obj, ok := asObjectValue(member)
		if !ok {
			return containsNullValue(member, depth)
		}
		for key, val := range obj {
			field, declared := schema.Properties[key]
			var holds bool
			switch {
			case declared:
				holds = enumMemberHoldsStrippedNull(field, val, depth+1)
			case schema.AdditionalPropertiesSchema != nil:
				// A key typed by a value schema is normalized as a declared one.
				holds = enumMemberHoldsStrippedNull(*schema.AdditionalPropertiesSchema, val, depth+1)
			case schema.AdditionalProperties:
				holds = exceedsEnumMemberDepth(val, depth+1)
			default:
				holds = containsNullValue(val, depth+1)
			}
			if holds {
				return true
			}
		}
		return false
	default:
		return containsNullValue(member, depth)
	}
}

// exceedsEnumMemberDepth reports whether v nests past enumMemberMaxDepth, walking the
// same slices/arrays and string-keyed maps containsNullValue does but passing over a
// null: it is used on the parts of an Enum member the value's normalization leaves
// alone, where a null is matchable but the member's depth must still be bounded.
func exceedsEnumMemberDepth(v any, depth int) bool {
	if isNullValue(v) {
		return false
	}
	if depth >= enumMemberMaxDepth {
		return true
	}
	if items, ok := asArrayValue(v); ok {
		for _, item := range items {
			if exceedsEnumMemberDepth(item, depth+1) {
				return true
			}
		}
		return false
	}
	if obj, ok := asObjectValue(v); ok {
		for _, val := range obj {
			if exceedsEnumMemberDepth(val, depth+1) {
				return true
			}
		}
		return false
	}
	return false
}

// containsNullValue reports whether v is a null, or holds one at any depth, walking
// slices/arrays and string-keyed maps through the same coercions validatePropertyValue
// applies to a document value. It is the schema-less answer enumMemberHoldsStrippedNull
// falls back to where a member cannot match whatever its nulls — see the Enum arm above
// for why a member holding a null is a schema defect rather than a value that merely
// fails to match. CheckEnumMembersHoldNoNull applies it to every member, which is
// what makes that check stricter than the runtime arm.
//
// Exceeding enumMemberMaxDepth counts as "contains a null", not as clean: at that point
// the member cannot be shown null-free, and the two failure modes are a loud schema
// rejection versus an Enum that silently never matches. The loud one is the right side
// to fail on, and it is the same call the unsupported-type arm above makes.
func containsNullValue(v any, depth int) bool {
	if isNullValue(v) {
		return true
	}
	if depth >= enumMemberMaxDepth {
		return true
	}
	if items, ok := asArrayValue(v); ok {
		for _, item := range items {
			if containsNullValue(item, depth+1) {
				return true
			}
		}
		return false
	}
	if obj, ok := asObjectValue(v); ok {
		for _, val := range obj {
			if containsNullValue(val, depth+1) {
				return true
			}
		}
		return false
	}
	return false
}

// CheckEnumMembersHoldNoNull reports every Enum member declared on schema, or on any
// schema nested under its Properties or Items, that holds a null anywhere: an untyped
// nil, a typed nil (see IsNullValue), or either one at any depth inside a list or
// string-keyed map. It returns nil when no member does. It is a static reading of a
// schema a handler declares, for a caller — typically a test walking every schema it
// ships — that wants a defective member found without waiting for a document to
// validate against the property carrying it; it checks nothing else about the schema.
//
// It is deliberately STRICTER than the rule validatePropertyValue enforces at
// runtime. The runtime Enum arm walks each member alongside its schema and refuses it
// only for a null where the value's own null would have been stripped or rejected
// (go-kure/launcher#481): a null under a key left to AdditionalProperties, inside an
// element of an array with no Items, or below a schema with no Type is matchable
// there, and accepted. This check does not read the schema around a member at all —
// it applies containsNullValue, the runtime's schema-less fallback — so it reports
// those nulls too. A schema it passes is never refused by the runtime's null rule; a
// schema it fails may still validate. As at runtime, a member nesting past the
// validator's depth bound counts as holding a null.
//
// Properties keys are visited in sorted order, so the report is deterministic. Each
// member is named by its schema path — Properties keys joined by ".", "[]" for Items,
// "*" for the value schema of an open object, empty at schema itself — and its index in Enum. The walk over the schema is not
// depth-bounded: schema must be a finite tree (a cyclic Items pointer never ends).
func CheckEnumMembersHoldNoNull(schema PropertySchema) error {
	var found []string
	collectEnumMembersHoldingNull(schema, "", &found)
	switch len(found) {
	case 0:
		return nil
	case 1:
		return errors.Errorf("schema declares an Enum member holding a null: %s", found[0])
	default:
		return errors.Errorf("schema declares %d Enum members holding a null:\n  %s",
			len(found), strings.Join(found, "\n  "))
	}
}

// collectEnumMembersHoldingNull appends to found every Enum member of schema and of
// the schemas nested under it that containsNullValue reports, in the order
// CheckEnumMembersHoldNoNull documents.
func collectEnumMembersHoldingNull(schema PropertySchema, path string, found *[]string) {
	for i, member := range schema.Enum {
		if !containsNullValue(member, 0) {
			continue
		}
		if path == "" {
			*found = append(*found, fmt.Sprintf("Enum member %d", i))
		} else {
			*found = append(*found, fmt.Sprintf("%s: Enum member %d", path, i))
		}
	}
	for _, key := range slices.Sorted(maps.Keys(schema.Properties)) {
		child := key
		if path != "" {
			child = path + "." + key
		}
		collectEnumMembersHoldingNull(schema.Properties[key], child, found)
	}
	if schema.Items != nil {
		collectEnumMembersHoldingNull(*schema.Items, path+"[]", found)
	}
	if schema.AdditionalPropertiesSchema != nil {
		child := "*"
		if path != "" {
			child = path + ".*"
		}
		collectEnumMembersHoldingNull(*schema.AdditionalPropertiesSchema, child, found)
	}
}

// asArrayValue normalises any slice or array value to []any. A string is never an
// array here even though it is indexable, and neither is a map.
func asArrayValue(value any) ([]any, bool) {
	if s, ok := value.([]any); ok {
		return s, true
	}
	rv := reflect.ValueOf(value)
	switch rv.Kind() {
	case reflect.Slice, reflect.Array:
		out := make([]any, rv.Len())
		for i := range out {
			out[i] = rv.Index(i).Interface()
		}
		return out, true
	default:
		return nil, false
	}
}

// asObjectValue normalises any string-keyed map to map[string]any, so a rule that
// builds a nested field as map[string]string validates like the map[string]any a
// decoder would have produced.
func asObjectValue(value any) (map[string]any, bool) {
	if m, ok := value.(map[string]any); ok {
		return m, true
	}
	rv := reflect.ValueOf(value)
	if rv.Kind() != reflect.Map || rv.Type().Key().Kind() != reflect.String {
		return nil, false
	}
	out := make(map[string]any, rv.Len())
	iter := rv.MapRange()
	for iter.Next() {
		out[iter.Key().String()] = iter.Value().Interface()
	}
	return out, true
}

func asStringValue(value any) (string, bool) {
	rv := reflect.ValueOf(value)
	if rv.Kind() != reflect.String {
		return "", false
	}
	return rv.String(), true
}

// asFloatValue rejects NaN and ±Inf for a float-kinded value: neither is a valid
// PropertyTypeNumber value (isNumberValue is this function's only type-check caller),
// since both fail to round-trip through the YAML/JSON a validated property eventually
// serializes to. This mirrors isIntegerValue's existing !math.IsInf/NaN-via-Trunc
// checks just above, which only ever applied to the integer path.
//
// Every integer kind isIntegerValue accepts is a number here too, uintptr included:
// IntegerValue reads it, so a quantity parser takes it as a bare number, and a
// string/number union leaf would otherwise refuse a value its parser accepts.
func asFloatValue(value any) (float64, bool) {
	rv := reflect.ValueOf(value)
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return float64(rv.Int()), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return float64(rv.Uint()), true
	case reflect.Float32, reflect.Float64:
		f := rv.Float()
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, false
		}
		return f, true
	default:
		return 0, false
	}
}

// enumContainsValue reports whether value is one of enum's members.
//
// A plain reflect.DeepEqual is not enough: the enum literals come from a handler's
// Go schema while the value comes from a decoder or a rule, so int(80) vs
// float64(80), string vs named-string-type and bool vs named-bool-type comparisons
// are routine and are the same value by every meaning a user has. Arrays and
// objects are compared element by element under the same rule; anything else falls
// back to DeepEqual.
func enumContainsValue(enum []any, value any) bool {
	for _, e := range enum {
		if equalPropertyValues(e, value) {
			return true
		}
	}
	return false
}

// equalPropertyValues reports whether value b equals Enum member a. The order
// matters: a is always the declared member (enumContainsValue passes it first and
// the recursion below keeps the sides), b the validated value.
func equalPropertyValues(a, b any) bool {
	// A member's null equals a null value and nothing else, by the null contract
	// rather than by Go type. A member reaches here holding a null only where the
	// value's normalization leaves a null in place (enumMemberHoldsStrippedNull
	// admits it there), and a typed nil member would otherwise compare as the empty
	// collection its type assertion yields: a member's []any(nil) matching an
	// authored `[]`, or an authored null failing to match a member's
	// map[string]any(nil).
	//
	// The guard is one-sided on purpose. Where only the VALUE holds a null and the
	// member does not, comparison falls through unchanged: a value's typed nil under
	// an undeclared key is outside every normalization rule, and it has always
	// compared as its empty collection there, so it matches a member's `[]`/`{}`.
	// Refusing it would be a new policy for undeclared keys, not this fix.
	if isNullValue(a) {
		return isNullValue(b)
	}
	if sa, ok := asStringValue(a); ok {
		sb, ok := asStringValue(b)
		return ok && sa == sb
	}
	// A boolean is compared by kind like a string, so a member declared with a named
	// boolean type still matches a value validation has already unnamed.
	if ba := reflect.ValueOf(a); ba.Kind() == reflect.Bool {
		bb := reflect.ValueOf(b)
		return bb.Kind() == reflect.Bool && ba.Bool() == bb.Bool()
	}
	if na, ok := asExactNumber(a); ok {
		nb, ok := asExactNumber(b)
		return ok && na.equal(nb)
	}
	// Compound members are compared element by element with this same function
	// rather than by reflect.DeepEqual: validatePropertyValue normalizes the VALUE's
	// nested integers (normalizeIntegerValue, go-kure/launcher#418) and collections
	// before the Enum check, while members stay exactly as declared, so a member
	// holding uint16(80) must still equal a value whose 80 is now an int. The walk is
	// bounded by the member's own depth, which the Enum arm has already capped at
	// enumMemberMaxDepth through enumMemberHoldsStrippedNull.
	if aa, ok := asArrayValue(a); ok {
		ba, ok := asArrayValue(b)
		if !ok || len(aa) != len(ba) {
			return false
		}
		for i := range aa {
			if !equalPropertyValues(aa[i], ba[i]) {
				return false
			}
		}
		return true
	}
	if ao, ok := asObjectValue(a); ok {
		bo, ok := asObjectValue(b)
		if !ok || len(ao) != len(bo) {
			return false
		}
		for k, av := range ao {
			bv, present := bo[k]
			if !present || !equalPropertyValues(av, bv) {
				return false
			}
		}
		return true
	}
	return reflect.DeepEqual(a, b)
}

// exactNumber is a numeric value in a form that compares without loss: an integer
// of any Go kind as sign and magnitude, or a float as itself. Enum comparison used
// to go through float64, which makes distinct integers above 2^53 compare equal —
// harmless while only scalars were compared that way and a live admission of an
// out-of-Enum value once compound members are compared element by element (review
// of go-kure/launcher#418).
type exactNumber struct {
	isInt bool
	neg   bool   // integer only: value < 0
	mag   uint64 // integer only: |value|
	f     float64
}

// asExactNumber accepts any Go integer or floating-point kind. NaN and ±Inf are
// rejected, as asFloatValue rejects them.
func asExactNumber(value any) (exactNumber, bool) {
	rv := reflect.ValueOf(value)
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		i := rv.Int()
		if i < 0 {
			// -(i+1) cannot overflow, even for math.MinInt64.
			return exactNumber{isInt: true, neg: true, mag: uint64(-(i + 1)) + 1}, true //nolint:gosec // i < 0, so -(i+1) >= 0
		}
		return exactNumber{isInt: true, mag: uint64(i)}, true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return exactNumber{isInt: true, mag: rv.Uint()}, true
	case reflect.Float32, reflect.Float64:
		f := rv.Float()
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return exactNumber{}, false
		}
		return exactNumber{f: f}, true
	default:
		return exactNumber{}, false
	}
}

// equal compares two numbers exactly: integers by sign and magnitude, floats by
// value, and a float against an integer only when the float is that integer
// exactly — an integral float within the uint64 magnitude range.
func (a exactNumber) equal(b exactNumber) bool {
	switch {
	case a.isInt && b.isInt:
		return a.neg == b.neg && a.mag == b.mag
	case !a.isInt && !b.isInt:
		return a.f == b.f
	case a.isInt:
		a, b = b, a
	}
	// a is the float, b the integer.
	f := a.f
	if f != math.Trunc(f) {
		return false
	}
	neg := f < 0
	if neg {
		f = -f
	}
	// 2^64 is exactly representable; every integral float below it converts to
	// uint64 without loss.
	if f >= 18446744073709551616.0 {
		return false
	}
	mag := uint64(f)
	if mag == 0 {
		return b.mag == 0
	}
	return neg == b.neg && mag == b.mag
}

// validateEmittedComponent checks an emitted component's Properties against its
// target's declared schema (D4): a terminal ComponentHandler when one is registered
// for its type, or else a ComponentLoweringRule claiming that type (an intermediate
// emission a later round will expand further) — whichever one declares a schema.
//
// A component whose type is claimed by neither is passed over on purpose: it is an
// unknown type, and there is no target schema to check it against. That case is not
// silently accepted overall — the post-fixpoint whole-document pass
// (Transformer.validateSettled) rejects a type that is still unclaimed once the
// fixpoint has settled. Checking the lowering-rule registry here, rather than only
// the terminal handler, closes the gap HandlerSchemas already closed for schema
// *publication* (transform.go): a rule-claimed type's schema was discoverable
// through HandlerSchemas but was never actually enforced against what a rule emits.
func (t *Transformer) validateEmittedComponent(comp *Component) error {
	return t.validateEmittedComponentAs(comp, true)
}

// validateEmittedComponentAs is validateEmittedComponent, told whether comp is a
// member a component or trait lowering rule emitted. One that is not is a
// component of a document a document rule or a raw document rule returned
// (validateEmittedDocument): authored input, forwarded or built. The two differ
// at a kind component's `objectName` only, which is the author's and never a
// member's:
//
//   - on a member it is refused, and said here, before the schema says only that
//     the key is unsupported;
//   - on a document's component it is checked as on the authored path, and left
//     for the transform to resolve.
//
// Both are checked against the handler's schema with the property folded in
// (withObjectProperties), so an explicit null is none on a member too, and is
// dropped as at any other optional key, where the handler's own schema would
// call the key unsupported.
func (t *Transformer) validateEmittedComponentAs(comp *Component, member bool) error {
	path := fmt.Sprintf("emitted component %q (type %q): properties", comp.Name, comp.Type)
	typ := emittedKey(t.componentTypes, t.isComponentKey, comp.Type)
	if h, ok := t.componentHandlers[typ]; ok {
		if _, takes := h.(ComponentObjectProvider); takes {
			if _, set := objectNameSet(comp.Properties); set && member {
				return errors.Errorf("%s: %w", path, emittedObjectNameError(nil))
			}
			if p, declares := h.(PropertySchemaProvider); declares {
				return validateEmittedAgainst(withObjectProperties(h, p.PropertySchema()), topGroups(h), &comp.Properties, path)
			}
		}
		return validateEmittedProperties(h, &comp.Properties, path)
	}
	if rule, ok := t.componentLoweringRules[typ]; ok {
		return validateEmittedProperties(rule, &comp.Properties, path)
	}
	return nil
}

// emittedKey is the registered name an emitted type reference dispatches on: a plain name a
// handler or rule is registered under as written, a declared identity as its registered name.
// A reference that does not resolve is returned as it is: an unknown versioned identity is
// refused by resolveEmitted after the round, and an unknown plain name by the validation that
// follows it.
func emittedKey(ix *typeIndex, registered func(string) bool, ref string) string {
	if registered(ref) {
		return ref
	}
	out, _, err := resolveRef(ix, ref, byKey)
	if err != nil {
		return ref
	}
	return out
}

// validateEmittedTrait is validateEmittedComponent for the trait position.
func (t *Transformer) validateEmittedTrait(trait *Trait) error {
	path := fmt.Sprintf("emitted trait %q: properties", trait.Type)
	typ := emittedKey(t.traitTypes, t.isTraitKey, trait.Type)
	if h, ok := t.traitHandlers[typ]; ok {
		return validateEmittedProperties(h, &trait.Properties, path)
	}
	if rule, ok := t.traitLoweringRules[typ]; ok {
		return validateEmittedProperties(rule, &trait.Properties, path)
	}
	return nil
}

// validateEmittedAuthoredTrait is validateEmittedTrait for a trait that goes on as an
// authored one (markNestedTraits with seal false): it is the authored check itself,
// validateAuthoredTraitAt, under the profile's bindings. Its Required keys, its
// required exclusive groups and its engine-owned keys are judged as an authored
// trait's are, and Required is checked on the properties as a matching binding would
// merge them (go-kure/launcher#765, go-kure/launcher#1463), here at emission as well
// as in applyTraits and the lowering fixpoint: a later rule that consumes the trait
// leaves those two with nothing to check.
func (t *Transformer) validateEmittedAuthoredTrait(trait *Trait, capabilities map[string]CapabilityBinding) error {
	path := fmt.Sprintf("emitted trait %q: properties", trait.Type)
	// The registered name, as validateEmittedTrait looks the handler up. A copy of the
	// properties, as validateEmittedAgainst takes: validation normalizes in place, and
	// the map the rule emitted may be held by other elements too.
	probe := *trait
	probe.Type = emittedKey(t.traitTypes, t.isTraitKey, trait.Type)
	probe.Properties = copyPropertyMap(trait.Properties)
	if err := t.validateAuthoredTraitAt(&probe, capabilities, path); err != nil {
		return err
	}
	trait.Properties = probe.Properties
	return nil
}

// validateEmittedPolicy is validateEmittedComponent for the policy position: falls
// back to policyLoweringRules when no terminal handler claims pol.Type, exactly as
// validateEmittedComponent/validateEmittedTrait already fall back to their own
// *LoweringRule registries. Round-9-batch-2 Codex finding: this fallback was missing
// here, so a PolicyLoweringRule implementing PropertySchemaProvider went unenforced —
// a component/trait/document-position rule emitting a malformed intermediate policy
// (one still claimed by another registered PolicyLoweringRule) bypassed emission-time
// validation and reached that rule next round, where an assertion on the malformed
// properties could mis-lower or panic.
func (t *Transformer) validateEmittedPolicy(pol *ApplicationPolicy) error {
	path := fmt.Sprintf("emitted policy %q (type %q): properties", pol.Name, pol.Type)
	typ := emittedKey(t.policyTypes, t.isPolicyKey, pol.Type)
	if h, ok := t.policyHandlers[typ]; ok {
		return validateEmittedProperties(h, &pol.Properties, path)
	}
	if rule, ok := t.policyLoweringRules[typ]; ok {
		return validateEmittedProperties(rule, &pol.Properties, path)
	}
	return nil
}

// validateEmittedProperties validates props against handler's schema, if handler
// declares one. PropertySchemaProvider is optional at every position, so a handler
// that declares nothing accepts anything — the same latitude it has on the authored
// path.
//
// It validates, and leaves in *props, a deep copy (copyPropertyMap): validation
// normalizes values and drops explicit nulls in place, and the map a rule emitted
// may be held by other elements too — its other output, a trait it forwarded, the
// element it lowered. Normalizing that map itself would strip a null from an
// element whose type does not declare the key, which can lower into one that
// reserves it a round later, or reach Transform from LowerRaws, without the null a
// user wrote (go-kure/launcher#626).
func validateEmittedProperties(handler any, props *map[string]any, path string) error {
	p, ok := handler.(PropertySchemaProvider)
	if !ok {
		return nil
	}
	return validateEmittedAgainst(p.PropertySchema(), topGroups(handler), props, path)
}

// validateEmittedAgainst is validateEmittedProperties for a schema and top-level
// key groups already in hand.
func validateEmittedAgainst(schema map[string]PropertySchema, groups keyGroups, props *map[string]any, path string) error {
	*props = copyPropertyMap(*props)
	return validateTopLevelProperties(schema, groups, *props, path)
}

// copyPropertyMap copies m and every map, slice and array in it, whatever its Go
// type, so that nothing validation edits in place is shared with another holder of
// m. Any other value is shared, every value keeps its Go type, and a nil map, slice
// or interface stays nil. A map or slice reached twice is copied once, so the copy
// has the same shape as m, cycles included: validating it fails, or loops, exactly
// as validating m would have.
func copyPropertyMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	return copyPropertyValue(reflect.ValueOf(m), map[propertyCopyKey]reflect.Value{}).Interface().(map[string]any)
}

// propertyCopyKey identifies a map or slice copyPropertyValue has already copied: two
// slices are the same only with the same backing array, length and type.
type propertyCopyKey struct {
	ptr uintptr
	len int
	typ reflect.Type
}

func copyPropertyValue(v reflect.Value, seen map[propertyCopyKey]reflect.Value) reflect.Value {
	switch v.Kind() {
	case reflect.Map:
		if v.IsNil() {
			return v
		}
		key := propertyCopyKey{ptr: v.Pointer(), typ: v.Type()}
		if out, ok := seen[key]; ok {
			return out
		}
		out := reflect.MakeMapWithSize(v.Type(), v.Len())
		seen[key] = out
		for iter := v.MapRange(); iter.Next(); {
			out.SetMapIndex(iter.Key(), copyPropertyValue(iter.Value(), seen))
		}
		return out
	case reflect.Slice:
		if v.IsNil() {
			return v
		}
		key := propertyCopyKey{ptr: v.Pointer(), len: v.Len(), typ: v.Type()}
		if out, ok := seen[key]; ok {
			return out
		}
		out := reflect.MakeSlice(v.Type(), v.Len(), v.Len())
		seen[key] = out
		for i := range v.Len() {
			out.Index(i).Set(copyPropertyValue(v.Index(i), seen))
		}
		return out
	case reflect.Array:
		out := reflect.New(v.Type()).Elem()
		for i := range v.Len() {
			out.Index(i).Set(copyPropertyValue(v.Index(i), seen))
		}
		return out
	case reflect.Interface:
		if v.IsNil() {
			return v
		}
		out := reflect.New(v.Type()).Elem()
		out.Set(copyPropertyValue(v.Elem(), seen))
		return out
	default:
		return v
	}
}

// validateEmittedDocument applies validateEmittedComponent/validateEmittedPolicy to
// every nested component and policy of a document a DocumentLoweringRule or
// RawDocumentLoweringRule just emitted — round-9 Codex regression (lowering.go:710):
// those rules hand back a whole *Application, and the only checks ever run against
// it are validatePositionResult (arity) and, once the fixpoint settles,
// validateSettled (identity/type allowlists only, no property schemas). A component
// that arrives already terminal-handler-typed inside such a document — rather than
// being emitted at its own component position — never passes through
// validateEmittedComponent at all: lowerDocumentBody's per-round component loop only
// calls it at the emission sites reached via componentLoweringRules dispatch, and a
// component whose type matches neither is carried forward via newComponents
// unchanged, at every round, forever. Calling this once, right after a document rule
// emits, closes that gap the same way emission-time validation already does at the
// component position itself.
//
// Deliberately does NOT validate traits (round-12-batch-2 Codex finding,
// lowering.go:717 as reviewed): at the point this runs, a document-rule branch has
// not yet determined which of comp.Traits are freshly built versus forwarded
// unchanged from an authored component (sealNestedTraitsInDocument, called
// immediately after this in lowerDocumentOnce, is what tells the two apart). A
// forwarded trait has not gone through capability rendering yet and is not meant to
// look complete against its handler's full PropertySchema — validating it here,
// before forwarding is known, rejected a capability-aware trait whose
// capability-supplied required property was still pending, with a spurious "is
// required" error. For a DocumentLoweringRule, trait validation instead happens in
// the forwarding-aware pass lowerDocumentOnce runs immediately after this:
// sealNestedTraits (via sealNestedTraitsInDocument) calls validateEmittedTrait on
// every trait it does NOT skip as forwarded, so a freshly built trait is still
// validated — just after forwarding is known, not before. For a
// RawDocumentLoweringRule (lowerRawOnce) there is no such pass: every trait it writes
// is authored input: the caller's ValidateAuthoredProperties checks its shape, and
// its later Transform merges capability rendering and enforces platform-reserved keys.
//
// Its components are authored input, not members a component or trait rule
// emitted, so a kind component's `objectName` is checked and kept, not refused
// (validateEmittedComponentAs).
func (t *Transformer) validateEmittedDocument(app *Application) error {
	for i := range app.Spec.Components {
		if err := t.validateEmittedComponentAs(&app.Spec.Components[i], false); err != nil {
			return err
		}
	}
	for i := range app.Spec.Policies {
		if err := t.validateEmittedPolicy(&app.Spec.Policies[i]); err != nil {
			return err
		}
	}
	return nil
}
