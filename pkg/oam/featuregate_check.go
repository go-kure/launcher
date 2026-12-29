package oam

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/go-kure/launcher/pkg/errors"
)

// ValidateAuthoredPropertiesForTarget is ValidateAuthoredProperties for a document built for a cluster at target, the evaluated ClusterProfile's
// spec.kubernetesVersion (ClusterProfileSpec.TargetVersion). Everything
// ValidateAuthoredProperties checks is checked first and reported first; then each authored
// value whose schema names a Gate (PropertySchema.Gate) that is off by default at
// target is refused, with the property's path, the gate, the release where it turns
// on and the target (go-kure/launcher#1183). It reads no spec.featureGates: a caller
// whose profile sets gates calls ValidateAuthoredPropertiesForTargetWithGates.
//
// A nil target is an unknown version: no gate is consulted, and the result is
// ValidateAuthoredProperties', so a document built without a version is judged as it was
// before the version existed. The gate pass reads the document and changes nothing.
// Like ValidateAuthoredProperties it returns the validated copy and never edits app.
func (t *Transformer) ValidateAuthoredPropertiesForTarget(app *Application, target *KubernetesVersion) (*Application, error) {
	return t.ValidateAuthoredPropertiesForTargetWithGates(app, target, nil)
}

// ValidateAuthoredPropertiesForTargetWithGates is ValidateAuthoredPropertiesForTarget
// for a profile that also sets gates, its spec.featureGates (go-kure/launcher#1231).
// A gate named in gates is on or off as it says, whatever release target implies;
// every other gate follows the release. nil or empty gates make this the plain
// variant, and a nil target still consults nothing, overrides or not.
func (t *Transformer) ValidateAuthoredPropertiesForTargetWithGates(app *Application, target *KubernetesVersion, gates map[string]bool) (*Application, error) {
	// The gate pass below looks schemas up by plain type name, so it reads the
	// resolved document too (a declared type identity becomes its plain name).
	own, resolved, err := t.validateAuthoredCopy(app)
	if err != nil || own == nil {
		return nil, err
	}
	if target == nil {
		return own, nil
	}
	gt := gateTarget{version: *target, overrides: gates}
	for i := range resolved.Spec.Components {
		comp := &resolved.Spec.Components[i]
		path := fmt.Sprintf("component %q (type %q): properties", comp.Name, comp.Type)
		if err := checkGatedProperties(t.componentSchemaOf(comp.Type), nil, false, comp.Properties, path, gt); err != nil {
			return nil, locate(err, path, PropertyError{Position: "component", Component: comp.Name})
		}
		for j := range comp.Traits {
			trait := &comp.Traits[j]
			path := fmt.Sprintf("component %q: trait %q: properties", comp.Name, trait.Type)
			if err := checkGatedProperties(t.traitSchemaOf(trait.Type), nil, false, trait.Properties, path, gt); err != nil {
				return nil, locate(err, path, PropertyError{Position: "trait", Component: comp.Name, Trait: trait.Type})
			}
		}
	}
	for i := range resolved.Spec.Policies {
		pol := &resolved.Spec.Policies[i]
		path := fmt.Sprintf("policy %q (type %q): properties", pol.Name, pol.Type)
		if err := checkGatedProperties(t.policySchemaOf(pol.Type), nil, false, pol.Properties, path, gt); err != nil {
			return nil, locate(err, path, PropertyError{Position: "policy", Policy: pol.Name})
		}
	}
	return own, nil
}

// componentSchemaOf returns the property schema the authored validation checks a
// component of type typ against: the terminal handler's, or the lowering rule's
// when no handler claims the type (validateAuthoredComponent's lookup). nil when
// neither declares one.
func (t *Transformer) componentSchemaOf(typ string) map[string]PropertySchema {
	if h, ok := t.componentHandlers[typ]; ok {
		return schemaOf(h)
	}
	if rule, ok := t.componentLoweringRules[typ]; ok {
		return schemaOf(rule)
	}
	return nil
}

// traitSchemaOf is componentSchemaOf for a trait (validateAuthoredTrait's lookup).
func (t *Transformer) traitSchemaOf(typ string) map[string]PropertySchema {
	if h, ok := t.traitHandlers[typ]; ok {
		return schemaOf(h)
	}
	if rule, ok := t.traitLoweringRules[typ]; ok {
		return schemaOf(rule)
	}
	return nil
}

// policySchemaOf is componentSchemaOf for a policy (validateAuthoredPolicy's lookup).
func (t *Transformer) policySchemaOf(typ string) map[string]PropertySchema {
	if h, ok := t.policyHandlers[typ]; ok {
		return schemaOf(h)
	}
	if rule, ok := t.policyLoweringRules[typ]; ok {
		return schemaOf(rule)
	}
	return nil
}

func schemaOf(handler any) map[string]PropertySchema {
	if p, ok := handler.(PropertySchemaProvider); ok {
		return BuildSchema(p)
	}
	return nil
}

// checkGatedProperties walks props against schema and returns the first authored
// value, in sorted key order, whose Gate is off at target. A key the schema does not
// declare is held to valueSchema, the object's AdditionalPropertiesSchema, when it has
// one; with none it is not this check's business (the authored validation refused it
// already or, as an open key, left it as written), and neither is a value of the
// wrong shape. folds is foldsKeys of the object's node, false at the top level.
func checkGatedProperties(schema map[string]PropertySchema, valueSchema *PropertySchema, folds bool, props map[string]any, path string, target gateTarget) error {
	for _, key := range slices.Sorted(maps.Keys(props)) {
		name, ok := declaredName(schema, key, folds)
		field := schema[name]
		if !ok {
			// A key the object leaves open and types is held to its value schema.
			if valueSchema == nil {
				continue
			}
			field = *valueSchema
		}
		if err := checkGatedValue(field, props[key], path+"."+key, target); err != nil {
			return err
		}
	}
	return nil
}

func checkGatedValue(field PropertySchema, value any, path string, target gateTarget) error {
	// Everything below reads the value as the writer writes it, so a struct is read as
	// the map, array or scalar it encodes to, and one that encodes to null is absent.
	// The read comes before the null check: a nil named slice with its own MarshalJSON
	// is nil to the check and an array to the writer (go-kure/launcher#1450).
	value, ok, err := readWritten(value, path, func() (bool, error) { return fieldGateOff(field, target) })
	if err != nil || !ok {
		return err
	}
	// A null is absent at every depth (the null contract, property_validate.go),
	// so it uses no gate.
	if isNullValue(value) {
		return nil
	}
	if field.Gate != "" {
		if err := refuseGateBelow(field.Gate, path, target); err != nil {
			return err
		}
	}
	if err := checkGatedPaths(field.GatedPaths, value, path, target); err != nil {
		return err
	}
	if err := checkValueGatedPaths(field.ValueGatedPaths, value, path, target); err != nil {
		return err
	}
	if len(field.ValueGates) > 0 {
		if err := refuseValueGateBelow(field.ValueGates, value, path, target); err != nil {
			return err
		}
	}
	if len(field.Properties) > 0 || field.AdditionalPropertiesSchema != nil {
		if obj, ok := asObjectValue(value); ok {
			return checkGatedProperties(field.Properties, field.AdditionalPropertiesSchema, foldsKeys(field), obj, path, target)
		}
	}
	if items, ok := asArrayValue(value); ok && field.Items != nil {
		for i, item := range items {
			if err := checkGatedValue(*field.Items, item, fmt.Sprintf("%s[%d]", path, i), target); err != nil {
				return err
			}
		}
	}
	return nil
}

// refuseGateBelow refuses the authored value at path when gate is off for
// target (its release default, or the profile's override), naming the path, the gate, the release where it turns on and the target.
func refuseGateBelow(gate, path string, target gateTarget) error {
	on, err := target.enabled(gate)
	if err != nil {
		return err
	}
	if on {
		return nil
	}
	if target.setOff(gate) {
		return propertyErrorf(PropertyErrorFeatureGate, path, "requires the Kubernetes feature gate %s, and the ClusterProfile's "+
			"spec.featureGates sets it to false; remove the field or set the gate to true", gate)
	}
	g, _ := lookupFeatureGate(gate)
	return propertyErrorf(PropertyErrorFeatureGate, path, "requires the Kubernetes feature gate %s, which is on by default from %s, "+
		"and the ClusterProfile's kubernetesVersion is %s; remove the field or raise spec.kubernetesVersion",
		g.Name, g.OnByDefault, target)
}

// refuseValueGateBelow refuses value at path when it is a string that gates names and
// that gate is off for target (its release default, or the profile's override), naming the path, the value, the gate, the
// release where it turns on and the target. Any other value is accepted: a value of
// another type, and a string no key names. The match is exact, as the Enum a
// ValueGates key is held to is (go-kure/launcher#1230).
func refuseValueGateBelow(gates map[string]string, value any, path string, target gateTarget) error {
	s, ok := value.(string)
	if !ok {
		return nil
	}
	gate, gated := gates[s]
	if !gated {
		return nil
	}
	on, err := target.enabled(gate)
	if err != nil {
		return err
	}
	if on {
		return nil
	}
	if target.setOff(gate) {
		return propertyErrorf(PropertyErrorFeatureGate, path, "value %q requires the Kubernetes feature gate %s, and the ClusterProfile's "+
			"spec.featureGates sets it to false; use another value or set the gate to true", s, gate)
	}
	g, _ := lookupFeatureGate(gate)
	return propertyErrorf(PropertyErrorFeatureGate, path, "value %q requires the Kubernetes feature gate %s, which is on by default from %s, "+
		"and the ClusterProfile's kubernetesVersion is %s; use another value or raise spec.kubernetesVersion",
		s, g.Name, g.OnByDefault, target)
}

// checkGatedPaths refuses the first authored value, in sorted path order, that sits at
// one of paths (PropertySchema.GatedPaths) below value and whose gate is off at target.
// A path whose key is absent, null or of the wrong shape on the way is not its
// business, as in checkGatedProperties.
func checkGatedPaths(paths map[string]string, value any, path string, target gateTarget) error {
	for _, p := range slices.Sorted(maps.Keys(paths)) {
		gate := paths[p]
		leaf := func(_ any, at string) error { return refuseGateBelow(gate, at, target) }
		if err := walkGatedPath(strings.Split(p, "."), value, path, []string{gate}, target, leaf); err != nil {
			return err
		}
	}
	return nil
}

// checkValueGatedPaths refuses the first authored value, in sorted path order, that
// sits at one of paths (PropertySchema.ValueGatedPaths) below value, is a string that
// the path's own table names, and whose gate is off at target (go-kure/launcher#1330).
// The walk is checkGatedPaths's, so a key matches case-insensitively and the path the
// refusal names carries the authored spelling. The value match is exact. A null, a
// value that is not a string and a string the table does not name use no gate.
func checkValueGatedPaths(paths map[string]map[string]string, value any, path string, target gateTarget) error {
	for _, p := range slices.Sorted(maps.Keys(paths)) {
		gates := paths[p]
		leaf := func(v any, at string) error { return refuseValueGateBelow(gates, v, at, target) }
		if err := walkGatedPath(strings.Split(p, "."), value, path, slices.Sorted(maps.Values(gates)), target, leaf); err != nil {
			return err
		}
	}
	return nil
}

// walkGatedPath walks the keys of one gated path down value and calls leaf with the
// value found at its end and the path that names it; a key ending in "[]" names an
// array whose every element is walked further. A key matches the authored keys
// case-insensitively (foldedKeys), and the path it builds names the spelling the author
// wrote. A null value ends the walk with no call. gates are the gates the walk reads:
// a struct below the path that does not encode is refused only where one of them is off
// at target, because where all are on nothing below it would be refused.
func walkGatedPath(keys []string, value any, path string, gates []string, target gateTarget, leaf func(value any, path string) error) error {
	off := func() (bool, error) { return anyGateOff(gates, target) }
	value, ok, err := readWritten(value, path, off)
	if err != nil || !ok {
		return err
	}
	if isNullValue(value) {
		return nil
	}
	if len(keys) == 0 {
		return leaf(value, path)
	}
	obj, ok := asObjectValue(value)
	if !ok {
		return nil
	}
	key, each := strings.CutSuffix(keys[0], "[]")
	for _, authored := range foldedKeys(obj, key) {
		next := obj[authored]
		here := path + "." + authored
		if !each {
			if err := walkGatedPath(keys[1:], next, here, gates, target, leaf); err != nil {
				return err
			}
			continue
		}
		next, ok, err := readWritten(next, here, off)
		if err != nil {
			return err
		}
		items, isArray := asArrayValue(next)
		if !ok || !isArray {
			continue
		}
		for i, item := range items {
			if err := walkGatedPath(keys[1:], item, fmt.Sprintf("%s[%d]", here, i), gates, target, leaf); err != nil {
				return err
			}
		}
	}
	return nil
}

// readWritten returns value as the writer writes it (go-kure/launcher#1320). A Go-built
// property value holds a struct where a decoded document holds a map, an array or a
// scalar (a runtime.RawExtension holds any of them), and asObjectValue and asArrayValue
// read a struct as a leaf, so a gated field or value inside it was never seen. A struct,
// or a pointer to one, is read through writtenForm; every other value is returned as it
// stands. A struct that does not encode cannot be read: it is refused with an error
// naming path where off reports a gate the read covers is off at target, and otherwise
// it ends the read (ok is false), because where every such gate is on nothing below it
// would be refused.
func readWritten(value any, path string, off func() (bool, error)) (written any, ok bool, err error) {
	if !isGoBuiltValue(value) {
		return value, true, nil
	}
	written, err = writtenForm(value)
	if err == nil {
		// A struct that encodes to null is absent, as a decoded null is.
		return written, !isNullValue(written), nil
	}
	isOff, gerr := off()
	if gerr != nil {
		return nil, false, gerr
	}
	if isOff {
		return nil, false, errors.Wrapf(err, "%s", path)
	}
	return nil, false, nil
}

// gateOffIn reports whether a gate the walk reads in schema, at any depth, is off at
// target: a field's Gate, a GatedPaths gate or a ValueGates gate.
func gateOffIn(schema map[string]PropertySchema, target gateTarget) (bool, error) {
	for _, key := range slices.Sorted(maps.Keys(schema)) {
		if off, err := fieldGateOff(schema[key], target); off || err != nil {
			return off, err
		}
	}
	return false, nil
}

// anyGateOff reports whether any of gates is off for target (default or override).
func anyGateOff(gates []string, target gateTarget) (bool, error) {
	for _, gate := range gates {
		on, err := target.enabled(gate)
		if err != nil {
			return false, err
		}
		if !on {
			return true, nil
		}
	}
	return false, nil
}

func fieldGateOff(field PropertySchema, target gateTarget) (bool, error) {
	var gates []string
	if field.Gate != "" {
		gates = append(gates, field.Gate)
	}
	gates = append(gates, slices.Sorted(maps.Values(field.GatedPaths))...)
	gates = append(gates, slices.Sorted(maps.Values(field.ValueGates))...)
	for _, p := range slices.Sorted(maps.Keys(field.ValueGatedPaths)) {
		gates = append(gates, slices.Sorted(maps.Values(field.ValueGatedPaths[p]))...)
	}
	if off, err := anyGateOff(gates, target); off || err != nil {
		return off, err
	}
	if off, err := gateOffIn(field.Properties, target); off || err != nil {
		return off, err
	}
	if field.AdditionalPropertiesSchema != nil {
		if off, err := fieldGateOff(*field.AdditionalPropertiesSchema, target); off || err != nil {
			return off, err
		}
	}
	if field.Items != nil {
		return fieldGateOff(*field.Items, target)
	}
	return false, nil
}

// isGoBuiltValue reports whether value's type is a struct, a pointer chain to one, or a
// slice of either: the Go-built form of an object, or a list of objects, that a decoded
// document holds as a map or a list of maps. asObjectValue reads a struct as a leaf. The
// type decides, never the value, so a pointer to a nil pointer is converted and written
// as null. A slice is converted whole, never element by element, because the writer
// marshals its elements in place, where a MarshalJSON on the pointer type applies, and a
// copy of an element would lose it. A pointer type can be its own element type
// (`type P *P`), so the walk keeps the types it has passed and, on a repeat, reports true
// and leaves the value to the writer: it writes null for an acyclic one, and for a value
// that points at itself it fails, which readWritten refuses (go-kure/launcher#1450).
func isGoBuiltValue(value any) bool {
	t := reflect.TypeOf(value)
	if t == nil {
		return false
	}
	if t.Kind() == reflect.Slice {
		t = t.Elem()
	}
	seen := map[reflect.Type]bool{}
	for t.Kind() == reflect.Pointer {
		if seen[t] {
			return true
		}
		seen[t] = true
		t = t.Elem()
	}
	return t.Kind() == reflect.Struct
}

// writtenForm returns value as the writer writes it: a struct read back from its JSON
// as a map, every number kept as its text (json.Number), so a 64-bit integer survives
// and the walk reads the same keys a decoded document has. The error is non-nil when
// value does not encode. value is not edited. A value whose pointer chain returns to
// itself is refused before the encoder sees it: the encoder follows such a chain until
// the stack is gone, which no caller can recover from.
func writtenForm(value any) (any, error) {
	if pointerCycle(reflect.ValueOf(value)) {
		return nil, errors.New("the value points at itself")
	}
	data, err := json.Marshal(value)
	if err != nil {
		return nil, errors.Wrap(err, "the value does not encode as JSON")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var out any
	if err := dec.Decode(&out); err != nil {
		return nil, errors.Wrap(err, "the value does not decode from its JSON")
	}
	return out, nil
}

// pointerCycle reports whether v is a chain of pointers that comes back to a pointer it
// has passed: `type P *P` holding its own address. A pointer is the same one only when
// its type and its address both repeat, because a struct and its first field share an
// address and are not a cycle. It follows the value's own pointer chain only, so each
// step adds one pointer to the set and the walk ends after at most as many steps as the
// chain has distinct pointers. A pointer type has no methods, so the encoder follows this
// chain with no marshaler in the way. A cycle further down, through a slice element or a
// struct field, is left to the encoder, as it was before.
func pointerCycle(v reflect.Value) bool {
	type pointer struct {
		typ  reflect.Type
		addr uintptr
	}
	seen := map[pointer]bool{}
	for v.Kind() == reflect.Pointer && !v.IsNil() {
		p := pointer{v.Type(), v.Pointer()}
		if seen[p] {
			return true
		}
		seen[p] = true
		v = v.Elem()
	}
	return false
}

// foldedKeys returns, in sorted order, every key of obj that equals key ignoring case.
// An open object is decoded by encoding/json, which matches field names
// case-insensitively, so `HostnameOverride` sets the field `hostnameOverride` does
// (go-kure/launcher#1245). The document may spell one field twice, and which spelling
// the decode keeps is not the author's order, so the check walks all of them: a
// refusal then names an authored spelling whichever one the decode keeps.
func foldedKeys(obj map[string]any, key string) []string {
	var out []string
	for k := range obj {
		if strings.EqualFold(k, key) {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return out
}
