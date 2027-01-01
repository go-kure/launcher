package model

import (
	"bytes"
	stderrors "errors"
	"io"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// ErrInvalid wraps every failure of a decoded model document that breaks a rule
// of the format, and a mapping key that oam.ReadAuthored refuses. Another YAML failure, and an
// apiVersion or kind failure, does not wrap it.
var ErrInvalid = errors.New("invalid model")

// Load decodes one model document and checks its shape. It never compiles or
// evaluates an expression. Decoding is strict: an unknown field fails with its
// name and line, and so do YAML anchors, aliases to an anchor defined earlier and
// merge keys (`<<` as a mapping key; as a value it is the string `<<`). An alias
// whose anchor is not defined earlier in the document is refused
// by the YAML parser, with its own error and no line. A YAML type
// error, such as a list where a string belongs, names the line of the field and
// not its path. An explicit tag that does not fit its value, such as `!!bool notabool`,
// names its line when exactly one tagged value is at fault. A null entry in a list of
// strings or of objects with fixed fields
// fails with its path, and so do a mapping key that is null or has a tag and a mapping
// that holds two keys that read as one text (oam.ReadAuthored) or, in free-form content,
// as one value.
// Load returns the first failure, and a nil model with it. The YAML checks come first,
// those of the keys among them, then apiVersion and kind, then the null and duplicate-key
// checks, then the metadata, then the inputs in alphabetical order of their names
// (a Go map keeps no document order), then spec.exclusive, then the locals, the checks and
// the components in document order, then spec.traitsTo, then the output keys in
// alphabetical order.
func Load(data []byte) (*Model, error) {
	var m Model
	root, err := decodeDocument(data, &m)
	if err != nil {
		return nil, err
	}
	if err := checkEnvelope(root, m.APIVersion, m.Kind, Kind, reflect.TypeOf(m)); err != nil {
		return nil, err
	}
	if err := validate(&m); err != nil {
		return nil, err
	}
	return &m, nil
}

// decodeDocument is the front half of every document loader of this package: it checks that
// data holds exactly one YAML document, refuses anchors, aliases and merge keys, and decodes
// the document into v with unknown fields refused. It returns the node tree the checks of
// checkEnvelope read. The failures are the ones Load documents.
func decodeDocument(data []byte, v any) (*yaml.Node, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, errors.New("model: empty input")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))

	// Read the document as a node tree first. yaml.v3 does not see a duplicate key
	// when one key is an alias, and its error for a merge key next to a sequence key names no line.
	// The format has no use for either, so the tree is checked before the struct decode.
	var root yaml.Node
	if err := dec.Decode(&root); err != nil {
		if stderrors.Is(err, io.EOF) {
			return nil, errors.New("model: empty input")
		}
		return nil, errors.Errorf("model: %w", err)
	}
	var next yaml.Node
	switch err := dec.Decode(&next); {
	case err == nil:
		return nil, errors.New("model: the input holds more than one document, want one document")
	case !stderrors.Is(err, io.EOF):
		return nil, errors.Errorf("model: %w", err)
	}
	if err := refuseIndirection(&root); err != nil {
		return nil, err
	}
	// for the checks of the tree; the decoder below reads the bytes for itself
	if _, err := oam.ReadAuthored(&root); err != nil {
		// a key with a tag, or two keys that read as one text
		return nil, errors.Errorf("%w: %w", ErrInvalid, err)
	}

	if err := oam.NewAuthoredDecoder(data).Decode(v); err != nil {
		if located := locateTagError(&root, err); located != nil {
			return nil, located
		}
		return nil, errors.Errorf("model: %w", err)
	}
	return &root, nil
}

// checkEnvelope is the check after the decode that every document loader makes: the
// apiVersion, the kind (wantKind), the null elements of the typed lists of the document,
// which doc is the Go type of, and the optional texts written as "". It runs before the rules of
// the document.
func checkEnvelope(root *yaml.Node, apiVersion, kind, wantKind string, doc reflect.Type) error {
	if apiVersion != oam.SupportedAPIVersion {
		return errors.Errorf("model: apiVersion %q, want %q", apiVersion, oam.SupportedAPIVersion)
	}
	if kind != wantKind {
		return errors.Errorf("model: kind %q, want %q", kind, wantKind)
	}
	if len(root.Content) == 1 {
		if err := refuseNullElements(root.Content[0], doc, ""); err != nil {
			return err
		}
		return refuseEmptyText(root.Content[0])
	}
	return nil
}

// refuseIndirection walks a YAML node tree and fails on the first anchor, alias or
// merge key, with its line. It reads the whole document, before the keys are read. The
// failure is a YAML-level one and does not wrap ErrInvalid. A merge key is `<<` as a
// mapping key. The same plain `<<` as a value is the string `<<`, although yaml.v3 gives
// it the !!merge tag in every position, so only the key positions of a mapping are tested.
func refuseIndirection(n *yaml.Node) error {
	switch {
	case n.Kind == yaml.AliasNode:
		return errors.Errorf("model: line %d: YAML anchors, aliases and merge keys are not supported", n.Line)
	case n.Anchor != "":
		return errors.Errorf("model: line %d: YAML anchors, aliases and merge keys are not supported", n.Line)
	}
	for i, c := range n.Content {
		isKey := n.Kind == yaml.MappingNode && i%2 == 0
		if isKey && c.Kind == yaml.ScalarNode && c.Value == "<<" && c.ShortTag() == "!!merge" {
			return errors.Errorf("model: line %d: YAML anchors, aliases and merge keys are not supported", c.Line)
		}
		if err := refuseIndirection(c); err != nil {
			return err
		}
	}
	return nil
}

// locateTagError adds a line to the failure of a YAML explicit tag that does not fit its
// value, such as `!!bool notabool`; a `!!binary` payload that is not base64 is refused
// by the authored decoder itself, with its path and line. yaml.v3
// reports such a failure with no position. The strict decode stops at the first failing
// node it reaches, and it never reaches a value it skips, such as the value under an
// unknown field. A walk cannot tell which nodes the decode reaches. So it
// names a line only when exactly one tagged scalar fails to decode, and that scalar's
// message is the message of the strict decode. With no such scalar, or with two or more,
// it returns nil and the caller keeps the error as it is. A type error of the strict
// decode already names its line and is left alone.
func locateTagError(root *yaml.Node, err error) error {
	var typeErr *yaml.TypeError
	if stderrors.As(err, &typeErr) {
		return nil
	}
	var failing []*yaml.Node
	var failure string
	var walk func(n *yaml.Node)
	walk = func(n *yaml.Node) {
		if n.Kind == yaml.ScalarNode && n.Style&yaml.TaggedStyle != 0 {
			var v any
			if derr := n.Decode(&v); derr != nil {
				failing = append(failing, n)
				failure = strings.TrimPrefix(derr.Error(), "yaml: ")
			}
		}
		for _, c := range n.Content {
			walk(c)
		}
	}
	walk(root)
	if len(failing) != 1 || failure != strings.TrimPrefix(err.Error(), "yaml: ") {
		return nil
	}
	return errors.Errorf("model: line %d: %s", failing[0].Line, failure)
}

// identRe is a CEL identifier. Input, local, component and loop-variable names are
// read in expressions as `inputs.<name>`, `locals.<name>` and `components.<id>`, so a
// hyphen or a leading digit would make them unreachable.
var identRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// versionRe is the version of a model: v<major>[.<minor>[.<patch>]]. The type
// grammar also allows a Kubernetes API version (v1beta1), which a model never takes.
var versionRe = regexp.MustCompile(`^v(0|[1-9][0-9]*)(\.(0|[1-9][0-9]*)){0,2}$`)

// celReserved holds the words CEL reserves. None may name an input, local, component
// or loop variable.
var celReserved = map[string]bool{
	"as": true, "break": true, "const": true, "continue": true, "else": true,
	"false": true, "for": true, "function": true, "if": true, "import": true,
	"in": true, "let": true, "loop": true, "namespace": true, "null": true,
	"package": true, "return": true, "true": true, "var": true, "void": true,
	"while": true,
}

// scopeNames are the variables the CEL environment of a model defines. A loop
// variable may not hide one of them.
var scopeNames = map[string]bool{"inputs": true, "self": true, "locals": true, "components": true}

func invalid(path, msg string, args ...any) error {
	return &FieldError{Path: path, Err: errors.Errorf("%w: %s: %s", ErrInvalid, path, errors.Errorf(msg, args...))}
}

func checkIdent(path, name string) error {
	if !identRe.MatchString(name) {
		return invalid(path, "%q is not an identifier (letters, digits and underscores, not starting with a digit)", name)
	}
	if celReserved[name] {
		return invalid(path, "%q is a reserved CEL word", name)
	}
	return nil
}

func validate(m *Model) error {
	if err := validateMetadata(&m.Metadata); err != nil {
		return err
	}
	inputs, err := validateInputs(m.Spec.Inputs)
	if err != nil {
		return err
	}
	m.Spec.Inputs = inputs
	if err := validateExclusive(m.Spec.Exclusive, m.Spec.Inputs); err != nil {
		return err
	}
	if err := validateLocals(m.Spec.Locals); err != nil {
		return err
	}
	if err := validateChecks(m.Spec.Checks); err != nil {
		return err
	}
	if err := validateComponents(m.Spec.Components); err != nil {
		return err
	}
	if err := validateTraitsTo(m.Spec.TraitsTo, m.Spec.Components); err != nil {
		return err
	}
	return validateOutputs(m.Spec.Outputs)
}

// validateTraitsTo checks spec.traitsTo against spec.components. A null is the key left out,
// which decodes as nil. Every item is the id of one entry, listed once, and that entry does not
// repeat: the target of a trait is one component.
func validateTraitsTo(traitsTo []string, components []Component) error {
	if traitsTo == nil {
		return nil
	}
	if len(traitsTo) == 0 {
		return invalid("spec.traitsTo", "is empty: list the spec.components entries that take the component's traits, or leave it out")
	}
	seen := make(map[string]bool, len(traitsTo))
	for i, id := range traitsTo {
		path := "spec.traitsTo[" + strconv.Itoa(i) + "]"
		if seen[id] {
			return invalid(path, "%q is listed twice", id)
		}
		seen[id] = true
		j := slices.IndexFunc(components, func(c Component) bool { return c.ID == id })
		if j < 0 {
			return invalid(path, "%q is the id of no spec.components entry", id)
		}
		if components[j].ForEach != nil {
			return invalid(path, "spec.components entry %q repeats (forEach), and a target is one component", id)
		}
	}
	return nil
}

// validateOutputs checks the keys and the presence of the values of spec.outputs. A key is
// read as `components.<id>.<key>` by a document that emits the model, so it is one identifier and
// no field of a record (name, kind). The value is compiled with the model (Compile).
func validateOutputs(outputs map[string]string) error {
	keys := make([]string, 0, len(outputs))
	for k := range outputs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		path := "spec.outputs." + k
		switch k {
		case "name", "kind":
			return invalid(path, "%q is reserved: it is a field of a record, so a document reading it could not tell the field from the output", k)
		}
		if err := checkIdent(path, k); err != nil {
			return err
		}
		if outputs[k] == "" {
			return invalid(path, "is required, want ${ components.<id>.name } or ${ components.<id>.<key>.name }")
		}
	}
	return nil
}

func validateMetadata(md *Metadata) error {
	if md.Name == "" {
		return invalid("metadata.name", "is required")
	}
	// The name is checked alone first, so a failure names the right field.
	if _, err := oam.ValidateTypeIdentity(md.Name + "@v1"); err != nil {
		return invalid("metadata.name", "%w", err)
	}
	if !strings.Contains(md.Name, ".") {
		return invalid("metadata.name", "%q has no domain, want <name>.<domain>", md.Name)
	}
	if md.Version == "" {
		return invalid("metadata.version", "is required")
	}
	if !versionRe.MatchString(md.Version) {
		return invalid("metadata.version", "%q is not v<major>[.<minor>[.<patch>]]", md.Version)
	}
	if _, err := oam.ValidateTypeIdentity(md.Name + "@" + md.Version); err != nil {
		return invalid("metadata.version", "%w", err)
	}
	return nil
}

// validateInputs checks the declared inputs and returns them as the engine reads them,
// with the settings groups expanded, in a new map. It leaves its argument alone: the same
// declarations may be checked again, or by two callers at once.
func validateInputs(inputs map[string]oam.PropertySchema) (map[string]oam.PropertySchema, error) {
	expanded := maps.Clone(inputs)
	names := make([]string, 0, len(inputs))
	for name := range inputs {
		names = append(names, name)
	}
	sort.Strings(names)
	left := maxResultElements
	for _, name := range names {
		path := "spec.inputs." + name
		if err := checkIdent(path, name); err != nil {
			return nil, err
		}
		if err := checkSettingsGroup(path, inputs[name]); err != nil {
			return nil, err
		}
		// An input may be a feature; validateSchema refuses the mark anywhere below.
		written := inputs[name]
		written.EnabledByDefault = nil
		if err := validateNonProperty(path, written); err != nil {
			return nil, err
		}
		expanded[name] = expandSettingsGroup(inputs[name])
		if err := checkDefaults(path, expanded[name], &left); err != nil {
			return nil, err
		}
	}
	return expanded, nil
}

// checkDefaults expands every default at and below s the way the filling does (filled.value). A
// required field that such a value leaves out would read as null, so it is refused. Nested
// defaults multiply, so what all of them expand to together is bounded by left.
func checkDefaults(path string, s oam.PropertySchema, left *int) error {
	if s.Default != nil {
		if err := expandDefault(path+".default", s, s.Default, left); err != nil {
			return err
		}
		if err := oam.ValidateInputDefault(s, s.Default, path+".default"); err != nil {
			return refused(path+".default", err)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(s.Properties)) {
		if err := checkDefaults(path+".properties."+k, s.Properties[k], left); err != nil {
			return err
		}
	}
	if s.AdditionalPropertiesSchema != nil {
		if err := checkDefaults(path+".additionalPropertiesSchema", *s.AdditionalPropertiesSchema, left); err != nil {
			return err
		}
	}
	if s.Items != nil {
		return checkDefaults(path+".items", *s.Items, left)
	}
	return nil
}

// expandDefault walks v, a default or a part of one, as a value of the schema s.
func expandDefault(path string, s oam.PropertySchema, v any, left *int) error {
	if *left--; *left < 0 {
		return invalid(path, "the defaults of the inputs expand to more than %d values", maxResultElements)
	}
	if oam.IsNullValue(v) {
		if v = s.Default; v == nil {
			return nil
		}
	}
	// A default is filled into the document as written, so a class default is
	// held to its aliases here and not only where the value is used.
	if s.Type == oam.PropertyTypeClass {
		if _, err := oam.CheckClassAlias(s, v, path); err != nil {
			return refused(path, err)
		}
		return nil
	}
	switch x := v.(type) {
	case map[string]any:
		for _, k := range slices.Sorted(maps.Keys(s.Properties)) {
			if s.Properties[k].Required && oam.IsNullValue(x[k]) {
				return invalid(path, "leaves out the required field %q: a required field always has a value", k)
			}
			if err := expandDefault(path+"."+k, s.Properties[k], x[k], left); err != nil {
				return err
			}
		}
		for _, k := range slices.Sorted(maps.Keys(x)) {
			if _, declared := s.Properties[k]; declared {
				continue
			}
			var ks oam.PropertySchema
			if s.AdditionalPropertiesSchema != nil {
				// The filling leaves out a null under a value schema, so it expands to nothing.
				if oam.IsNullValue(x[k]) {
					continue
				}
				ks = *s.AdditionalPropertiesSchema
			}
			if err := expandDefault(path+"."+k, ks, x[k], left); err != nil {
				return err
			}
		}
	case map[any]any:
		// A mapping with a key that is no string is not filled, so only a free-form one passes.
		if len(s.Properties) > 0 || s.AdditionalPropertiesSchema != nil {
			return invalid(path, "has a key that is not a string: an object with declared fields has string keys only")
		}
	case []any:
		var items oam.PropertySchema
		if s.Items != nil {
			items = *s.Items
		}
		for i, e := range x {
			// A list element is there by being listed, so a class one is never unwritten.
			if items.Type == oam.PropertyTypeClass && items.Default == nil && oam.IsNullValue(e) {
				return invalid(path+"["+strconv.Itoa(i)+"]", "a null is no class alias")
			}
			if err := expandDefault(path+"["+strconv.Itoa(i)+"]", items, e, left); err != nil {
				return err
			}
		}
	}
	return nil
}

// validateExclusive checks the groups of spec.exclusive with the rules pkg/oam holds a group of
// an object's properties to, the inputs being the properties of the top level: at least two
// keys, every key a declared input, no key twice and no key Required. A group's own required is
// refused: the engine enforces at most one at a top level, so it would be read by nothing.
func validateExclusive(groups []oam.ExclusiveGroup, inputs map[string]oam.PropertySchema) error {
	for i, g := range groups {
		if g.Required {
			return invalid("spec.exclusive["+strconv.Itoa(i)+"].required", "is not supported: a model's groups allow at most one key, and \"exactly one\" is not enforced at the top level of a component")
		}
	}
	for i, g := range groups {
		for _, key := range g.Keys {
			if s := inputs[key]; s.Required && isSettingsGroup(s) {
				return invalid("spec.exclusive["+strconv.Itoa(i)+"]", "%q must always be written, since it is required or has a required field, so it cannot be one of keys of which at most one is set", key)
			}
		}
	}
	node := oam.PropertySchema{Type: oam.PropertyTypeObject, Properties: inputs, Exclusive: groups}
	if err := oam.CheckSchemaNodeGroups(node, "spec.exclusive"); err != nil {
		return refused("spec.exclusive", err)
	}
	return nil
}

// validateNonProperty is validateSchema for a node that is no property of an object: an
// input, an array's items, the value schema of an open object. A requiredWhen names a
// sibling key, which such a node has none of, so it is refused there (pkg/oam
// CheckSchemaNodeNotProperty) rather than left unread. The properties of an object are
// walked by validateSchema itself, where CheckSchemaNodeGroups holds their rules.
func validateNonProperty(path string, s oam.PropertySchema) error {
	if err := oam.CheckSchemaNodeNotProperty(s, path); err != nil {
		return refused(path, err)
	}
	return validateSchema(path, s)
}

// validateSchema checks that a declared schema names a known type. It looks at
// the type vocabulary only. The value rules stay with pkg/oam. It walks the
// properties, the items and the value schema of an open object
// (additionalPropertiesSchema), which only an object may carry.
//
// It refuses boundedBy, an empty list included: a bound is published where a
// test holds it (oam.PropertySchema.BoundedBy), and nothing holds one a model
// document states (go-kure/launcher#1580). A null is the key left out. It
// refuses derived for the same reason (go-kure/launcher#1956), and componentRef,
// which no test holds on an input either (go-kure/launcher#2167), and nullable,
// which only a definition's CRD states (go-kure/launcher#2069).
// A node of type class holds an alias: its `of` must be one pkg/oam takes, and
// so must each value of its enum (go-kure/launcher#2074). No other type states
// `of`, and class is no member of types.
// A node sets a default or required, never both: a field has one of three
// states (go-kure/launcher#2072).
func validateSchema(path string, s oam.PropertySchema) error {
	if s.Of != nil && s.Type != oam.PropertyTypeClass {
		return invalid(path, "`of` is only for type: class, the type that names class kinds")
	}
	if s.OfOptional {
		return invalid(path, "ofOptional is for a string that takes a class by its name, which an input of a model or a trait cannot")
	}
	if s.Required && s.Default != nil {
		return invalid(path, "default and required are both set, want one: a field with a default is never missing")
	}
	if s.BoundedBy != nil {
		return invalid(path, "boundedBy is not supported on an input of a model or a trait: the document cannot declare which refusals by the environment policy bound its inputs")
	}
	if s.ComponentRef {
		return invalid(path, "componentRef is not supported on an input of a model or a trait: the document cannot declare which of its inputs name a component")
	}
	if s.Nullable {
		return invalid(path, "nullable is not supported on an input of a model or a trait: a null written for an input is the input left out")
	}
	if s.Derived != "" || s.DerivedKind != "" {
		return invalid(path, "derived and derivedKind are not supported on an input of a model or a trait: the document cannot declare which of its inputs launcher computes")
	}
	switch {
	case s.Type == "" && len(s.Types) == 0:
		return invalid(path, "type is required")
	case s.Type != "" && len(s.Types) > 0:
		return invalid(path, "type and types are both set, want one")
	}
	// Exactly one of type and types is set here. The single type field is empty when
	// types is used, which means "look at types". An entry of types has no such
	// meaning, so an empty entry is refused like any unknown name.
	declared := s.Types
	if s.Type != "" {
		declared = []oam.PropertyType{s.Type}
	}
	for _, t := range declared {
		switch t {
		case oam.PropertyTypeString, oam.PropertyTypeInteger, oam.PropertyTypeBoolean,
			oam.PropertyTypeNumber, oam.PropertyTypeArray, oam.PropertyTypeObject:
		case oam.PropertyTypeClass:
			if s.Type != t {
				return invalid(path, "types member %q: a class is stated as type, with `of`", t)
			}
		default:
			return invalid(path, "type %q is not string, integer, boolean, number, array, object or class", t)
		}
	}
	// A class takes aliases of the class types `of` names; its enum is checked below.
	if s.Type == oam.PropertyTypeClass {
		if _, err := oam.ClassSchemaAliases(s); err != nil {
			return invalid(path, "%s", err.Error())
		}
	}
	if err := validateUnion(path, s.Types, s.Items); err != nil {
		return err
	}
	// Before the groups, whose check would name this node and not the property.
	for _, k := range slices.Sorted(maps.Keys(s.Properties)) {
		if s.Properties[k].EnabledByDefault != nil {
			return invalid(path+".properties."+k, "enabledByDefault is only for an input itself: a group below an input is not a feature")
		}
	}
	// The key groups of this node follow the rules of pkg/oam, which checks one
	// node and leaves the walk to this function. Its error names the path it is given.
	if err := oam.CheckSchemaNodeGroups(s, path); err != nil {
		return refused(path, err)
	}
	// A value schema types the keys an object leaves open, so it needs an object.
	if s.AdditionalPropertiesSchema != nil && s.Type != oam.PropertyTypeObject {
		return invalid(path, "additionalPropertiesSchema is set on a node that is not an object; it types the keys of an object")
	}
	keys := make([]string, 0, len(s.Properties))
	for k := range s.Properties {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if err := validateSchema(path+".properties."+k, s.Properties[k]); err != nil {
			return err
		}
	}
	if s.AdditionalPropertiesSchema != nil {
		if err := validateNonProperty(path+".additionalPropertiesSchema", *s.AdditionalPropertiesSchema); err != nil {
			return err
		}
	}
	if s.Items != nil {
		if err := validateNonProperty(path+".items", *s.Items); err != nil {
			return err
		}
	}
	// An enum member is allowed as a whole value, so a class anywhere inside it is an alias.
	for i, v := range s.Enum {
		at := path + ".enum[" + strconv.Itoa(i) + "]"
		var err error
		if s.Type == oam.PropertyTypeClass {
			_, err = oam.CheckClassAlias(s, v, at) // a null member is no alias either
		} else {
			err = oam.CheckClassAliases(s, v, at)
		}
		if err != nil {
			return refused(at, err)
		}
	}
	if i, found := oam.EnumMemberNull(s); found {
		return invalid(path+".enum["+strconv.Itoa(i)+"]", "the member holds a null, or nests deeper than is read, so no value can match it; take the null out of it")
	}
	return nil
}

// validateUnion checks the shape of a types list the way pkg/oam does when a value
// reaches the schema: at least two members, no member twice, and only scalar or array
// members. An array member takes the Items of the node that lists it. An object member
// needs Properties of its own, which a union cannot carry. Without this check Load
// accepts a schema that rejects every value. An empty list means the schema uses type,
// which the caller has already checked.
func validateUnion(path string, types []oam.PropertyType, items *oam.PropertySchema) error {
	if len(types) == 0 {
		return nil
	}
	if len(types) < 2 {
		return invalid(path, "types lists %d member, want at least two (use type for one)", len(types))
	}
	seen := make(map[oam.PropertyType]bool, len(types))
	for _, t := range types {
		switch t {
		case oam.PropertyTypeString, oam.PropertyTypeInteger, oam.PropertyTypeNumber, oam.PropertyTypeBoolean, oam.PropertyTypeArray:
		default:
			return invalid(path, "types member %q is not a scalar type (string, integer, number or boolean) or array", t)
		}
		if seen[t] {
			return invalid(path, "types lists %q twice", t)
		}
		seen[t] = true
	}
	// A union's array member lists plain values: object items would need the required,
	// reserved and group walks that run below a single array type only.
	if seen[oam.PropertyTypeArray] && items != nil && !oam.IsScalarItems(*items) {
		return invalid(path, "an array member of types needs items of one scalar type (string, integer, number or boolean)")
	}
	return nil
}

func validateLocals(locals []Local) error {
	seen := make(map[string]bool, len(locals))
	for i, v := range locals {
		base := "spec.locals[" + strconv.Itoa(i) + "]"
		if err := checkIdent(base+".name", v.Name); err != nil {
			return err
		}
		if seen[v.Name] {
			return invalid(base+".name", "%q is used twice", v.Name)
		}
		seen[v.Name] = true
		if v.Expr == "" {
			return invalid(base+".expr", "is required")
		}
	}
	return nil
}

func validateChecks(checks []Check) error {
	for i, c := range checks {
		base := "spec.checks[" + strconv.Itoa(i) + "]"
		if c.Expr == "" {
			return invalid(base+".expr", "is required")
		}
		if strings.TrimSpace(c.Message) == "" {
			return invalid(base+".message", "is required")
		}
		if strings.Contains(c.Message, "${") {
			return invalid(base+".message", "is plain text and holds no ${ }")
		}
	}
	return nil
}

func validateComponents(components []Component) error {
	if len(components) == 0 {
		return invalid("spec.components", "at least one entry is required: a document that expands to nothing is an error")
	}
	seen := make(map[string]bool, len(components))
	for i, p := range components {
		base := "spec.components[" + strconv.Itoa(i) + "]"
		if err := checkIdent(base+".id", p.ID); err != nil {
			return err
		}
		if seen[p.ID] {
			return invalid(base+".id", "%q is used twice", p.ID)
		}
		seen[p.ID] = true
		if err := checkFullIdentity(base+".type", p.Type); err != nil {
			return err
		}
		if p.ForEach != nil {
			if err := checkIdent(base+".forEach.as", p.ForEach.As); err != nil {
				return err
			}
			if scopeNames[p.ForEach.As] {
				return invalid(base+".forEach.as", "%q hides a variable of the model environment", p.ForEach.As)
			}
			if p.ForEach.In == "" {
				return invalid(base+".forEach.in", "is required")
			}
		}
		for j, t := range p.Traits {
			if err := checkFullIdentity(base+".traits["+strconv.Itoa(j)+"].type", t.Type); err != nil {
				return err
			}
		}
	}
	return nil
}

// checkFullIdentity refuses a type that is not `name@version`. A short name and a
// missing version are both refused, so a model pins what it emits.
func checkFullIdentity(path, s string) error {
	if s == "" {
		return invalid(path, "is required, want name@version")
	}
	if _, err := oam.ValidateTypeIdentity(s); err != nil {
		return invalid(path, "%w", err)
	}
	return nil
}
