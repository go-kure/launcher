package oam

import (
	"fmt"
	"maps"
	"slices"

	"github.com/go-kure/launcher/pkg/errors"
)

// This file is the authored half of what property_validate.go does for emitted
// elements. Until now nothing checked an AUTHORED component's or trait's property
// map against the schema its handler declares: the document envelope decodes with
// KnownFields(true) (parser.go), but every Properties field is map[string]any, so
// strictness stopped at the envelope and each handler read the keys it knew and
// dropped the rest. A misspelled or stale property was accepted and silently
// discarded — see go-kure/launcher#408, and the seven individual instances
// go-kure/launcher#403 had to patch one key at a time for want of this general check.
//
// It also repairs the document-format lifecycle argument in
// docs/oam/design-gvk.md § Document-Format Lifecycle, which rests its additive test
// on a strictness that did not exist: while an undeclared key was accepted, every
// property ever added to an existing component kind was technically breaking,
// because a document could already have been authoring that key to no effect.

// ValidateAuthoredProperties checks every authored component's, trait's and
// policy's properties against the schema declared by whatever will consume them,
// so a property no handler declares is a build error rather than a silent no-op.
//
// Three positions are treated differently, each for a reason:
//
//   - Components and traits are checked. A type with no registered handler and no
//     lowering rule claiming it is passed over, exactly as validateEmittedComponent
//     passes one over: there is no schema to check against. That is not a hole —
//     an unknown type is rejected separately, by validate()'s type allowlists before
//     this runs and by validateSettled once the lowering fixpoint has settled.
//
//   - A policy is checked against the schema of the PolicyHandler registered for
//     its Kind, or of the PolicyLoweringRule claiming it — the same lookup
//     validateEmittedPolicy uses. The built-in policy handlers kurel registers
//     (pkg/oam/builtin/policies) each declare one, so a misspelt or wrongly typed
//     key on a `dependency` or `placement`
//     policy is a build error rather than a setting the handler silently never
//     reads. A handler that declares no schema accepts anything, as at the other
//     positions, and a Policy Kind with nothing registered for it is passed over
//     here: the transform rejects it ("no handler for Policy Kind").
//
// Returns the first error in a deterministic order (components in document order,
// each component's own properties before its traits, then policies in document
// order), so a document with several problems always reports the same one.
//
// It knows no ClusterProfile: a required key the author leaves out is refused,
// top level and nested. An optional object the author leaves out entirely is not
// checked.
//
// It returns the document it validated: a copy of app whose property trees carry
// what validation settled on (a nested null stripped, a named scalar or a typed
// collection normalized to the plain Go shape a handler reads). app itself is never
// edited. Hand the returned document to Transform: Transform does not strip or
// normalize authored properties itself, so the copy is the only form of the
// document that has been through the strip (go-kure/launcher#635, go-kure/launcher#1282). On an
// error the document is nil, and app is as it was authored.
func (t *Transformer) ValidateAuthoredProperties(app *Application) (*Application, error) {
	own, _, err := t.validateAuthoredCopy(app)
	return own, err
}

// validateAuthoredCopy validates a private copy of app and returns it, with the same
// copy resolved to plain type names. The two share their property maps, so what
// validation writes into the resolved form lands in the copy, whose Type fields
// stay as authored. app is not edited. A nil app is nil, nil, nil. On an error the
// copy is not returned.
func (t *Transformer) validateAuthoredCopy(app *Application) (own, resolved *Application, err error) {
	if app == nil {
		return nil, nil, nil
	}
	own = copyAuthoredDocument(app)
	resolved, err = t.resolveAuthoredTypes(own)
	if err != nil {
		return nil, nil, err
	}
	if err := t.validateResolvedAuthored(resolved); err != nil {
		return nil, nil, err
	}
	return own, resolved, nil
}

// copyAuthoredDocument returns app with its own component, trait and policy slices
// and its own copy of every property tree (copyPropertyMap), which is everything
// authored validation writes. Everything else is shared with app and only read,
// a pointer or a struct value in a property tree included: validation's own code reads
// through either and writes through neither, for a value under an open object
// (TestValidateAuthoredProperties_NeverWritesThroughAPointerOrStruct). A formatting
// method that a value supplies (String, Error or Format) runs when an error message
// formats the value, and that method is outside this promise. So the sharing concerns a caller who edits
// the returned copy, which the README states (go-kure/launcher#1365).
func copyAuthoredDocument(app *Application) *Application {
	out := *app
	out.Spec.Components = slices.Clone(app.Spec.Components)
	for i := range out.Spec.Components {
		comp := &out.Spec.Components[i]
		comp.Properties = copyPropertyMap(comp.Properties)
		comp.Traits = slices.Clone(comp.Traits)
		for j := range comp.Traits {
			comp.Traits[j].Properties = copyPropertyMap(comp.Traits[j].Properties)
		}
	}
	out.Spec.Policies = slices.Clone(app.Spec.Policies)
	for i := range out.Spec.Policies {
		out.Spec.Policies[i].Properties = copyPropertyMap(out.Spec.Policies[i].Properties)
	}
	return &out
}

// resolveAuthoredTypes returns app with every declared type identity (configmap@v1)
// replaced by the plain name its handler is registered under, as Transform does on
// entry; the Type fields of app are not changed. The authored checks look handlers
// up by that plain name, so they run on the result. The property maps are shared
// with app, so validation writes into them as it does for a plain-name component:
// the caller passes it a copy (validateAuthoredCopy). A reference that does not
// resolve is a ValidationError whose Cause is the resolver's error, so errors.Is
// sees through it.
func (t *Transformer) resolveAuthoredTypes(app *Application) (*Application, error) {
	resolved, err := t.resolveTypes(app)
	if err != nil {
		return nil, typeValidationError(err)
	}
	return resolved, nil
}

// validateResolvedAuthored is the body ValidateAuthoredProperties and
// ValidateAuthoredPropertiesForTarget share, on an app resolveAuthoredTypes
// has already resolved.
func (t *Transformer) validateResolvedAuthored(app *Application) error {
	if err := t.enforceDocumentReservations(app); err != nil {
		return err
	}
	for i := range app.Spec.Components {
		comp := &app.Spec.Components[i]
		if err := t.validateAuthoredComponent(comp); err != nil {
			return err
		}
		for j := range comp.Traits {
			if err := t.validateAuthoredTrait(comp.Name, &comp.Traits[j]); err != nil {
				return err
			}
		}
	}
	for i := range app.Spec.Policies {
		if err := t.validateAuthoredPolicy(&app.Spec.Policies[i]); err != nil {
			return err
		}
	}
	return nil
}

// enforceDocumentReservations runs Transform's first D3 check (enforcePlatformReserved)
// on app before ValidateAuthoredProperties validates it. It has to come first:
// validation normalizes an explicit null under a nested declared object to absence
// (validateObjectProperties), so a reserved key authored as {"config":{"locked":null}}
// would be gone before Transform's own check could see it, and the document would be
// accepted (go-kure/launcher#635).
//
// It reports exactly what Transform reports for a document whose only defect is one
// reserved key; with several, Transform may meet another one first (an ordered
// build applies traits group by group). With lowering rules registered, that is the check at the start of the
// first lowering round (enforceAuthoredReservations, before any rule ran, so the
// LoweringError carries no chain); a document of another kind is passed over, as
// runLowering passes it over. With none, it is createApplications' component
// check and then applyTraits' trait check, in that order, against the handlers they
// dispatch to. Policies reserve nothing on either path.
func (t *Transformer) enforceDocumentReservations(app *Application) error {
	if t.hasLoweringRules() {
		if app.Kind != terminalDocumentKind {
			return nil
		}
		// lower seeds the LoweringError's origin from the metadata, as the round's own
		// check does.
		origin := Origin{Document: app.Metadata.Name, DocumentKind: app.Kind, Namespace: app.Metadata.Namespace}
		if err := t.enforceAuthoredReservations(app, origin); err != nil {
			return loweringError(origin, nil, err)
		}
		return nil
	}
	// The exemptions are createApplications' and applyTraits': a synthesized
	// component, and a sealed trait a checked rule emitted.
	for i := range app.Spec.Components {
		comp := &app.Spec.Components[i]
		if comp.synthesized {
			continue
		}
		if err := t.enforceComponentReservations(comp, "properties", PropertyError{Position: "component", Component: comp.Name}); err != nil {
			return &TransformError{Message: fmt.Sprintf("component %q", comp.Name), Cause: err, Component: comp.Name}
		}
	}
	for i := range app.Spec.Components {
		comp := &app.Spec.Components[i]
		for j := range comp.Traits {
			if comp.Traits[j].sealed && comp.Traits[j].synthesized {
				continue
			}
			if err := t.enforceTraitReservations(&comp.Traits[j], "properties", PropertyError{Position: "trait", Component: comp.Name, Trait: comp.Traits[j].Type}); err != nil {
				return &TransformError{Message: fmt.Sprintf("component %q trait %q", comp.Name, comp.Traits[j].Type), Cause: err, Component: comp.Name, Trait: comp.Traits[j].Type}
			}
		}
	}
	return nil
}

// validateAuthoredPolicy is validateAuthoredComponent for the policy position, with
// validateEmittedPolicy's lookup: the registered PolicyHandler first, then a
// PolicyLoweringRule claiming the type. Top-level Required is enforced as written,
// as for a component (see validateAuthoredProperties).
func (t *Transformer) validateAuthoredPolicy(pol *ApplicationPolicy) error {
	path := fmt.Sprintf("policy %q (type %q): properties", pol.Name, pol.Type)
	return locate(t.validateAuthoredPolicyAt(pol, path), path, PropertyError{Position: "policy", Policy: pol.Name})
}

func (t *Transformer) validateAuthoredPolicyAt(pol *ApplicationPolicy, path string) error {
	if h, ok := t.policyHandlers[pol.Type]; ok {
		return validateAuthoredAgainst(h, pol.Properties, path)
	}
	if rule, ok := t.policyLoweringRules[pol.Type]; ok {
		return validateAuthoredAgainst(rule, pol.Properties, path)
	}
	return nil
}

// validateAuthoredComponent is validateEmittedComponent for an authored component:
// same schema lookup, including the fallback to a ComponentLoweringRule claiming the
// type when no terminal handler does, so an authored component of a lowerable type is
// checked against the rule that will consume it.
func (t *Transformer) validateAuthoredComponent(comp *Component) error {
	path := fmt.Sprintf("component %q (type %q): properties", comp.Name, comp.Type)
	return locate(t.validateAuthoredComponentAt(comp, path), path, PropertyError{Position: "component", Component: comp.Name})
}

func (t *Transformer) validateAuthoredComponentAt(comp *Component, path string) error {
	if h, ok := t.componentHandlers[comp.Type]; ok {
		return withUnsupportedFieldHint(h, validateAuthoredComponentAgainst(h, comp.Properties, path))
	}
	if rule, ok := t.componentLoweringRules[comp.Type]; ok {
		return withUnsupportedFieldHint(rule, validateAuthoredAgainst(rule, comp.Properties, path))
	}
	return nil
}

// validateAuthoredComponentAgainst is validateAuthoredAgainst for a terminal
// component handler: a kind component's schema is checked with `objectName`,
// `labels` and `annotations` folded in, which the engine reads off the
// component before the handler sees them (withObjectProperties). A handler that
// declares no schema accepts anything, `objectName` included; the transform
// still refuses it there on a type that takes none.
func validateAuthoredComponentAgainst(handler ComponentHandler, props map[string]any, path string) error {
	p, ok := handler.(PropertySchemaProvider)
	if !ok {
		return nil
	}
	return validateAuthoredTopLevel(withObjectProperties(handler, BuildSchema(p)), topGroups(handler), props, path)
}

// unsupportedFieldHinter is implemented by a component handler, a component
// lowering rule or a trait handler or lowering rule that adds a hint to the
// refusal of an undeclared top-level key: the helmchart terminal points a key
// of the composite that used to carry its name to `helm`, and a hand-parsed
// kind gives the reason it refuses a field of the Kubernetes type it projects.
// "" adds nothing. A key refused below the top level is never passed to it:
// see nestedUnsupportedFieldHinter.
type unsupportedFieldHinter interface {
	UnsupportedFieldHint(key string) string
}

// nestedUnsupportedFieldHinter is unsupportedFieldHinter for a key refused
// below the top level, inside an object the type declares. parents are the
// declared keys from the top level down to that object, array items unnamed:
// `initContainers[0].probes` is parents ["initContainers"], key "probes". A
// hand-parsed kind gives the reason the parser of that object refuses the key
// with. "" adds nothing. It is a method of its own so that a hinter written
// for top-level keys is never asked about a nested key of the same name.
type nestedUnsupportedFieldHinter interface {
	NestedUnsupportedFieldHint(parents []string, key string) string
}

// newUnsupportedField is the refusal of an undeclared key, at any depth:
// validateAuthoredProperties' at the top level, validateObjectProperties'
// below it. Its parents are the declared keys above the refused one, nil at the
// top level; each object level that returns the error prepends its own key
// (withUnsupportedFieldParent).
func newUnsupportedField(path, key string, schema map[string]PropertySchema) *PropertyError {
	allowed := declaredFields(schema)
	e := propertyErrorf(PropertyErrorUnsupportedField, path, "unsupported field %q (allowed: %s)", key, allowed).withKey(key)
	e.allowed = allowed
	// The text lists every declared name; the names offered to a person are
	// those an author may write.
	for _, name := range slices.Sorted(maps.Keys(schema)) {
		if !schema[name].PlatformReserved {
			e.allowedKeys = append(e.allowedKeys, name)
		}
	}
	return e
}

// withUnsupportedFieldParent records key as the parent of the undeclared key
// err refuses, when it refuses one, and returns err.
func withUnsupportedFieldParent(err error, key string) error {
	var uerr *PropertyError
	if errors.As(err, &uerr) && uerr.Kind == PropertyErrorUnsupportedField {
		uerr.parents = append([]string{key}, uerr.parents...)
	}
	return err
}

// withUnsupportedFieldHint appends handler's hint to err when err refuses an
// undeclared key and handler has a hint for that key: UnsupportedFieldHint for
// a top-level key, NestedUnsupportedFieldHint for one below it. Any other err
// is returned unchanged.
func withUnsupportedFieldHint(handler any, err error) error {
	var uerr *PropertyError
	if !errors.As(err, &uerr) || uerr.Kind != PropertyErrorUnsupportedField {
		return err
	}
	var hint string
	if len(uerr.parents) == 0 {
		if h, ok := handler.(unsupportedFieldHinter); ok {
			hint = h.UnsupportedFieldHint(uerr.key)
		}
	} else if h, ok := handler.(nestedUnsupportedFieldHinter); ok {
		hint = h.NestedUnsupportedFieldHint(slices.Clone(uerr.parents), uerr.key)
	}
	if hint != "" {
		return errors.Errorf("%w; %s", err, hint)
	}
	return err
}

// validateAuthoredTrait is validateAuthoredComponent for the trait position. The
// component name is carried into the path because a trait has no name of its own and
// the same Trait Kind may appear on several components.
func (t *Transformer) validateAuthoredTrait(componentName string, trait *Trait) error {
	path := fmt.Sprintf("component %q: trait %q: properties", componentName, trait.Type)
	return locate(t.validateAuthoredTraitAt(trait, path), path, PropertyError{Position: "trait", Component: componentName, Trait: trait.Type})
}

func (t *Transformer) validateAuthoredTraitAt(trait *Trait, path string) error {
	var handler any
	if h, ok := t.traitHandlers[trait.Type]; ok {
		handler = h
	} else if rule, ok := t.traitLoweringRules[trait.Type]; ok {
		handler = rule
	} else {
		return nil
	}
	return withUnsupportedFieldHint(handler, validateAuthoredAgainst(handler, trait.Properties, path))
}

// ValidateTraitProperties holds props to the schema handler publishes for a trait, as the
// document check does, and returns the normalised copy: a named string type becomes a string,
// a null is absent, and a key the schema does not declare is refused by name. props is never
// changed.
//
// A trait handler that parses an entry of its own calls it in Apply, on the properties it is
// given. Those are the document's properties with what the transform filled into them, which
// the document check never saw (go-kure/launcher#102). A handler that declares no schema
// accepts anything, as in a document. Required is enforced, and so are the top level's key
// groups in full: a Required exclusive group and an at-least-one group.
func ValidateTraitProperties(handler TraitHandler, props map[string]any) (map[string]any, error) {
	out := copyPropertyMap(props)
	if err := validateAuthoredAgainst(handler, out, "properties"); err != nil {
		return nil, err
	}
	if p, ok := handler.(PropertySchemaProvider); ok {
		schema, groups := BuildSchema(p), topGroups(handler)
		if err := checkExclusive(groups.exclusive, schema, out, true, "properties"); err != nil {
			return nil, err
		}
		if err := checkAtLeastOne(groups.atLeastOne, schema, out, "properties"); err != nil {
			return nil, err
		}
	}
	for key, value := range out {
		if isNullValue(value) {
			delete(out, key)
		}
	}
	return out, nil
}

// ValidateInputValues holds values, what a user gives a package, to the input
// declarations schema and their exclusive groups, and returns the normalised copy,
// as ValidateTraitProperties does for a trait: Required and a Required group are
// enforced, and a null is absent. values is never changed.
//
// A refusal is a *PropertyError whose path starts at "inputs" and whose Field is
// the path below it. Its text holds no value: a user may write a credential in the
// wrong place, and a refusal reaches logs (go-kure/launcher#1878).
func ValidateInputValues(schema map[string]PropertySchema, groups []ExclusiveGroup, values map[string]any) (map[string]any, error) {
	const prefix = "inputs"
	out := copyPropertyMap(values)
	err := validateAuthoredTopLevel(schema, keyGroups{exclusive: groups}, out, prefix)
	if err == nil {
		err = checkExclusive(groups, schema, out, true, prefix)
	}
	if err != nil {
		withoutValue(err)
		return nil, locate(err, prefix, PropertyError{})
	}
	for _, key := range slices.Sorted(maps.Keys(out)) {
		if err := checkIntegerRange(schema[key], out[key], prefix+"."+key); err != nil {
			return nil, locate(err, prefix, PropertyError{})
		}
		if isNullValue(out[key]) {
			delete(out, key)
		}
	}
	return out, nil
}

// ValidateInputDefault holds value, the default a declaration states, to the types
// of schema and to the 64-bit range of an integer, each value by the rule a
// written one is held to. It does not ask what else a written value must be: a
// default may stand outside its enum, and may hold keys its schema does not
// declare and a null in a list. path is where the default stands. value is never
// changed, and the refusal holds no part of it.
func ValidateInputDefault(schema PropertySchema, value any, path string) error {
	if err := checkIntegerRange(schema, value, path); err != nil {
		return err
	}
	return checkDefaultTypes(schema, value, path)
}

// checkDefaultTypes holds value, and each value in it that schema declares, to
// its type.
func checkDefaultTypes(schema PropertySchema, value any, path string) error {
	takes := func(t PropertyType) bool { return schema.Type == t || slices.Contains(schema.Types, t) }
	if items, ok := asArrayValue(value); ok && takes(PropertyTypeArray) {
		for i, item := range items {
			if schema.Items == nil {
				break
			}
			if err := checkDefaultTypes(*schema.Items, item, fmt.Sprintf("%s[%d]", path, i)); err != nil {
				return err
			}
		}
		return nil
	}
	// A mapping with a key that is no string is free-form content: the load
	// refuses one under declared fields.
	if _, ok := value.(map[any]any); ok && takes(PropertyTypeObject) && len(schema.Properties) == 0 && schema.AdditionalPropertiesSchema == nil {
		return nil
	}
	if object, ok := asObjectValue(value); ok && takes(PropertyTypeObject) {
		for _, key := range slices.Sorted(maps.Keys(object)) {
			field, declared := schema.Properties[key]
			if !declared {
				if schema.AdditionalPropertiesSchema == nil {
					continue
				}
				field = *schema.AdditionalPropertiesSchema
			}
			if err := checkDefaultTypes(field, object[key], path+"."+key); err != nil {
				return err
			}
		}
		return nil
	}
	schema.Enum, schema.Items, schema.Properties, schema.AdditionalPropertiesSchema = nil, nil, nil, nil
	if _, err := validatePropertyValue(schema, value, path); err != nil {
		withoutValue(err)
		return err
	}
	return nil
}

// checkIntegerRange refuses a whole number that int64 does not hold, at any depth
// of value where schema takes an integer and no number. Validation takes such a
// float, and a text would then write it in its exponent form.
func checkIntegerRange(schema PropertySchema, value any, path string) error {
	takes := func(t PropertyType) bool { return schema.Type == t || slices.Contains(schema.Types, t) }
	if takes(PropertyTypeInteger) && !takes(PropertyTypeNumber) && isIntegerValue(value) {
		if _, ok := IntegerValue(value); !ok {
			return propertyErrorf(PropertyErrorRange, path, "is a whole number outside the 64-bit range of an integer")
		}
	}
	if items, ok := asArrayValue(value); ok && schema.Items != nil {
		for i, item := range items {
			if err := checkIntegerRange(*schema.Items, item, fmt.Sprintf("%s[%d]", path, i)); err != nil {
				return err
			}
		}
	}
	object, _ := asObjectValue(value)
	for _, key := range slices.Sorted(maps.Keys(object)) {
		field, declared := schema.Properties[key]
		if !declared {
			if schema.AdditionalPropertiesSchema == nil {
				continue
			}
			field = *schema.AdditionalPropertiesSchema
		}
		if err := checkIntegerRange(field, object[key], path+"."+key); err != nil {
			return err
		}
	}
	return nil
}

// validateAuthoredAgainst validates props against handler's schema, if handler
// declares one. PropertySchemaProvider is optional at every position, so a handler
// that declares nothing accepts anything — unchanged from what validateEmittedProperties
// allows on the emission side.
func validateAuthoredAgainst(handler any, props map[string]any, path string) error {
	p, ok := handler.(PropertySchemaProvider)
	if !ok {
		return nil
	}
	return validateAuthoredTopLevel(BuildSchema(p), topGroups(handler), props, path)
}

// validateAuthoredProperties is validateProperties for an authored document: it
// rejects a key the schema does not declare, checks the shape of every key it does,
// then reports the first declared Required key the document omits, at the top level
// and nested (go-kure/launcher#1463). A null counts as absent.
//
// Required is enforced as written. A key an author leaves out is refused here,
// naming the key, before a handler could refuse it with its own message at
// transform time.
//
// At the top level the undeclared-key half is checked first, so a misspelt key is
// reported with the allowed list before the key it should have been is reported
// missing. Inside a nested object the order is the other way, as on the emitted path:
// validateObjectProperties reports a missing Required key first. The undeclared-key
// rule applies at every level: nested objects are covered by validateObjectProperties
// through validatePropertyValue, under the same AdditionalProperties rule the emitted
// path uses.
//
// Values are written back for the same reason validateObjectProperties writes them
// back: validatePropertyValue may normalize an array or object into a fresh
// []any/map[string]any, and the handler downstream must see the shape validation
// actually checked.
//
// It checks no top-level key groups; validateAuthoredTopLevel takes them.
func validateAuthoredProperties(schema map[string]PropertySchema, props map[string]any, path string) error {
	return validateAuthoredTopLevel(schema, keyGroups{}, props, path)
}

// validateAuthoredTopLevel is validateAuthoredProperties with the handler's top-level
// key groups (topGroups). A malformed group anywhere in the schema, under an object
// or array props leaves out included, is reported first, as the schema's error
// (checkObjectGroups); then every key is checked, then Required
// (checkTopLevelRequired); the exclusive groups are held to at most one last. Their
// Required is not enforced and neither are the at-least-one groups, which the
// handler holds its properties to.
func validateAuthoredTopLevel(schema map[string]PropertySchema, groups keyGroups, props map[string]any, path string) error {
	if err := checkObjectGroups(schema, groups, path); err != nil {
		return err
	}
	for _, key := range slices.Sorted(maps.Keys(props)) {
		field, ok := schema[key]
		if !ok {
			return newUnsupportedField(path, key, schema)
		}
		normalized, err := validatePropertyValue(field, props[key], path+"."+key)
		if err != nil {
			return withUnsupportedFieldParent(err, key)
		}
		props[key] = normalized
	}
	if err := checkTopLevelRequired(schema, props, path); err != nil {
		return err
	}
	return checkExclusive(groups.exclusive, schema, props, false, path)
}
