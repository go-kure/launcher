package oam

// PropertyType is the constrained set of value types a handler property may
// declare. It mirrors the JSON-schema scalar/compound vocabulary that the
// downstream runtime's validator understands.
type PropertyType string

const (
	PropertyTypeString  PropertyType = "string"
	PropertyTypeInteger PropertyType = "integer"
	PropertyTypeBoolean PropertyType = "boolean"
	PropertyTypeNumber  PropertyType = "number"
	PropertyTypeArray   PropertyType = "array"
	PropertyTypeObject  PropertyType = "object"
	// PropertyTypeClass is a class alias of ClassAliases: a document writes one
	// of the aliases of the API kinds in PropertySchema.Of, and launcher resolves
	// it against the Cluster Profile's classes (go-kure/launcher#2074). The
	// engine resolves such a property at the top level of a trait's properties,
	// and the handler receives the class's name there; a class property anywhere
	// else reaches its handler as the alias.
	PropertyTypeClass PropertyType = "class"
)

// PropertySchema is the single constrained schema vocabulary describing one
// declared property across launcher: handler properties (via the
// PropertySchemaProvider interface, handler.go), kurel package parameters
// (ParameterDecl, package.go). Launcher-origin handlers expose it so
// the downstream runtime can validate a component/trait's user-facing properties before invoking
// the handler.
//
// The rich fields (Enum, Properties, Items, AdditionalProperties,
// AdditionalPropertiesSchema) express nested
// and constrained schemas. They are only meaningful for handler properties: the
// flat call site (kurel parameters) rejects them at
// decode time so unifying the type does not silently widen accepted behavior
// (see rejectUnsupportedSchemaKeys and flatschema.go).
//
// AdditionalProperties defaults to false: a handler that accepts arbitrary keys
// (an escape hatch, e.g. the passthrough component's `object`) sets it true.
type PropertySchema struct {
	// Type is the value type. Required unless Types is set; the two are mutually
	// exclusive.
	Type PropertyType `json:"type" yaml:"type"`
	// Types declares a union: the value is accepted when any one of the listed
	// types accepts it as a single Type would, whatever the order they are listed
	// in, and is normalized by the first listed type that accepts it. It is
	// how a Kubernetes int-or-string field (intstr.IntOrString, e.g. a rolling
	// update's maxUnavailable or a port) or a quantity (a string or a bare number)
	// is published (go-kure/launcher#383).
	//
	// Members must be at least two distinct types, each a scalar type (string,
	// integer, number, boolean) or array. An array member is checked as a Type:
	// array leaf whose Items are this node's own Items, so a field that takes one
	// name or a list of names is Types [string, array] with string Items (no Items
	// says nothing about the elements). Those Items must be one scalar type, because the
	// required-key, reserved-field and key-group walks read a single array Type and would
	// never reach the items of a union member. An object member would need to say which
	// Properties apply, which this vocabulary does not express, so it is refused.
	// Setting both Type and Types, or a malformed union, is a schema error that
	// validatePropertyValue reports as soon as a value reaches the leaf.
	//
	// Type stays empty on a union leaf, deliberately: a consumer that predates Types
	// reads an empty Type as "no declared type" and keeps accepting every member,
	// so the field is additive for it. Like Enum/Properties/Items, Types is only
	// meaningful for handler properties — the flat call site rejects the key
	// at decode time (flatschema.go's key allow-sets).
	Types []PropertyType `json:"types,omitempty" yaml:"types,omitempty"`
	// Description is human-facing prose for the property, surfaced in generated
	// API references (e.g. the downstream runtime's Handler API Reference). Optional.
	Description string `json:"description,omitempty" yaml:"description,omitempty"`
	// Required marks the property as mandatory.
	Required bool `json:"required,omitempty" yaml:"required,omitempty"`
	// Nullable says a null written here is a value: the property check keeps it and
	// does not count it as missing, and the handler answers it. A definition sets it
	// where its CRD says nullable: true, and at a node with no type below a property
	// and its list items. It is for a component's schema and for nodes below the
	// top level: a trait that declares it on a top-level property is refused.
	// With a set (Enum), a null is refused.
	Nullable bool `json:"nullable,omitempty" yaml:"nullable,omitempty"`
	// Default is the value applied when the property is absent.
	Default any `json:"default,omitempty" yaml:"default,omitempty"`
	// Enum, when non-empty, constrains the value to this set.
	Enum []any `json:"enum,omitempty" yaml:"enum,omitempty"`
	// Properties describes the fields of a Type==object value.
	Properties map[string]PropertySchema `json:"properties,omitempty" yaml:"properties,omitempty"`
	// Items describes the element schema of a Type==array value.
	Items *PropertySchema `json:"items,omitempty" yaml:"items,omitempty"`
	// Of lists the API kinds, as group/version/Kind, the property may name a
	// class of. It is allowed on two types. A Type==class property requires it,
	// and its kinds must take aliases and share one property set. A
	// Type==string property with it names exactly one class type
	// (CheckNamedClassSchema) and holds the name of a class as the profile lists
	// it: the engine resolves it at the top level of a trait's properties only,
	// refuses one below and one on a ClassAliasReader, and fails the build where
	// no class, or more than one, fits.
	Of []string `json:"of,omitempty" yaml:"of,omitempty"`
	// OfOptional marks a string with `of` that the trait can do without
	// (go-kure/launcher#2078): where the property is not written and the profile
	// lists no class of the kind, it stays out, and CanFill reports no gap. A
	// written name, and classes with no default, are held as without the mark.
	// It is allowed on a string with `of` only.
	OfOptional bool `json:"ofOptional,omitempty" yaml:"ofOptional,omitempty"`
	// AdditionalProperties allows keys beyond those in Properties (object types).
	// Defaults to false.
	AdditionalProperties bool `json:"additionalProperties,omitempty" yaml:"additionalProperties,omitempty"`
	// AdditionalPropertiesSchema types the values of the keys a Type==object node
	// leaves open: every key not named in Properties holds a value of this schema,
	// the way Items types the elements of an array. A non-nil schema opens the object
	// (undeclared keys are accepted) whatever AdditionalProperties says, so the bool
	// stays the shorthand for "any value" and this field is the typed form. Properties
	// and a value schema together are legal: a declared key uses its own schema, every
	// other key this one. A null under such a key is stripped, as a declared optional
	// key's null is, and the value that remains is validated. Meaningful only on a
	// Type==object node: elsewhere it is a schema error, as Exclusive is. Like
	// Enum/Properties/Items, only meaningful for handler properties — the flat call site
	// rejects the key at decode time (flatschema.go's key allow-sets).
	//
	// A consumer that predates it ignores the key and reads the node as it read it before
	// the field existed: the keys AdditionalProperties allows, and no more. A handler
	// that sets AdditionalProperties as well (the shorthand) keeps that consumer
	// accepting any value; one that sets only this field is closed for it.
	AdditionalPropertiesSchema *PropertySchema `json:"additionalPropertiesSchema,omitempty" yaml:"additionalPropertiesSchema,omitempty"`
	// PlatformReserved marks a property as platform-supplied only (D3): its value
	// is never authored inline. enforcePlatformReserved (property_validate.go)
	// rejects an authored value. Meaningful only for handler
	// properties, like Enum/Properties/Items/AdditionalProperties above — the two
	// flat call site (kurel parameters) rejects it at decode time (flatschema.go's
	// key allow-set).
	//
	// Reservation belongs to each SCHEMA DECLARATION, never to a shared schema
	// fragment: a fragment shared by several handler schemas takes reservation as an
	// explicit parameter — schemaNetworkPolicy(reserved bool), builtin/traits — so
	// every sharing schema states its own answer at its own call site. A default
	// baked into the shared fragment would reserve the property for callers that
	// deliberately do not want it reserved, and nothing would keep the sharers from
	// silently diverging as they evolve independently.
	PlatformReserved bool `json:"platformReserved,omitempty" yaml:"platformReserved,omitempty"`
	// Exclusive names groups of this object's Properties keys of which a value sets
	// exactly one (ExclusiveGroup.Required) or at most one: the published form of an
	// API's "exactly one of" (go-kure/launcher#790). Meaningful only on a Type==object
	// node; a handler's top-level keys take their groups from
	// ExclusivePropertiesProvider, since the top level is a map with no node of its
	// own. Like Enum/Properties/Items, Exclusive is only meaningful for handler
	// properties — the flat call site rejects the key at decode time
	// (flatschema.go's key allow-sets).
	//
	// A consumer that predates Exclusive reads each key as the optional key it is
	// declared as, so it accepts a value setting both or neither, as it did before
	// the field existed; the field is additive for it. A malformed group (fewer than
	// two keys, a key Properties does not declare, a key listed twice or declared
	// Required) is a schema error validatePropertyValue reports as soon as a value
	// reaches the object.
	Exclusive []ExclusiveGroup `json:"exclusive,omitempty" yaml:"exclusive,omitempty"`
	// AtLeastOne names groups of this object's Properties keys of which a value sets
	// at least one (AtLeastOneGroup): the published form of an API's "at least one
	// of", where every key may be set together (go-kure/launcher#1770). Meaningful
	// only on a Type==object node; a handler's top-level keys take their groups from
	// AtLeastOnePropertiesProvider. Like Exclusive, only meaningful for handler
	// properties: the flat call site rejects the key at decode time
	// (flatschema.go's key allow-sets leave it out).
	//
	// A consumer that predates AtLeastOne reads each key as the optional key it is
	// declared as, so it accepts a value setting none; the field is additive for it. A
	// malformed group (fewer than two keys, a key Properties does not declare, a key
	// listed twice or declared Required) is a schema error validatePropertyValue
	// reports as soon as a value reaches the object.
	AtLeastOne []AtLeastOneGroup `json:"atLeastOne,omitempty" yaml:"atLeastOne,omitempty"`
	// Gate names the Kubernetes feature gate (a row of the lifecycle table in
	// featuregates.go) the property needs on the cluster. When the ClusterProfile
	// states a target version (spec.kubernetesVersion) below the version where the
	// gate is on by default, an authored value is refused
	// (go-kure/launcher#1183), unless the profile's spec.featureGates sets the gate on
	// (go-kure/launcher#1231); a gate set off there refuses it at any version. With no
	// target version nothing is checked. Like
	// PlatformReserved, only meaningful for handler properties: the flat call site
	// rejects the key at decode time (flatschema.go's key allow-sets).
	//
	// A consumer that predates Gate ignores it and accepts the value, as it did
	// before the field existed; the field is additive for it.
	Gate string `json:"gate,omitempty" yaml:"gate,omitempty"`
	// GatedPaths names the feature gates of fields below this node that its schema
	// does not declare: a node left open (AdditionalProperties with no Properties)
	// takes its content from a strict decode into a Kubernetes type, so the gate
	// check cannot find a Gate there (go-kure/launcher#1245). A key is a path
	// relative to the node, dotted, with "[]" after the key of an array whose every
	// element is walked (`env[].valueFrom.fileKeyRef`) and which matches the authored
	// keys case-insensitively, as the decode does; the value is the gate, a row
	// of the lifecycle table in featuregates.go, with Gate's meaning. Only the gate
	// check reads it: property validation does not, so what a document is accepted
	// as, and the text of its other refusals, are the same with or without it. Like
	// Gate, only meaningful for handler properties: the flat call site rejects the
	// key at decode time (flatschema.go's key allow-sets).
	//
	// A consumer that predates GatedPaths ignores it and accepts the value, as it did
	// before the field existed; the field is additive for it.
	GatedPaths map[string]string `json:"gatedPaths,omitempty" yaml:"gatedPaths,omitempty"`
	// ValueGatedPaths is GatedPaths for a field of which only some values need a gate
	// (go-kure/launcher#1330): an open node's schema cannot declare ValueGates on a field
	// below it, so it names them here. The outer key is a path, written as in GatedPaths
	// ("[]" after the key of an array whose every element is walked, matched
	// case-insensitively against the authored keys); the inner key is a value of the
	// field and the inner value is its gate, a row of the lifecycle table in
	// featuregates.go. An authored string value listed there is refused below the release
	// where its gate is on by default, with the path, the value, the gate, the release and
	// the target, as ValueGates refuses it. The value match is exact. Any other value of
	// the field, a null and a value that is not a string are accepted. Like GatedPaths,
	// only the gate check reads it, so what a document is accepted as is the same with or
	// without it, and it is only meaningful for handler properties: the flat call site
	// rejects the key at decode time (flatschema.go's key allow-sets leave it out).
	//
	// A consumer that predates ValueGatedPaths ignores it and accepts the value, as it did
	// before the field existed; the field is additive for it.
	ValueGatedPaths map[string]map[string]string `json:"valueGatedPaths,omitempty" yaml:"valueGatedPaths,omitempty"`

	// ValueGates names, per Enum value, the Kubernetes feature gate (a row of the
	// lifecycle table in featuregates.go) that value alone needs on the cluster: the
	// property is accepted at every release, but an authored value listed here is
	// refused below the release where its gate is on by default, exactly as Gate
	// refuses the whole property (go-kure/launcher#1230). A key must be an Enum
	// value and a gate must name a row of the table; a handler's schema that breaks
	// either is a launcher defect. The schema tests report both; at run time the
	// gate pass reports only an unknown gate, and only when an authored value
	// reaches that key, and never checks a key against Enum.
	// Meaningful on a Type==string node with an Enum, and only for handler
	// properties: the flat call site rejects the key at decode time, as they do
	// Gate (flatschema.go's key allow-sets leave it out).
	//
	// A consumer that predates ValueGates ignores it and accepts the value, as it
	// did before the field existed; the field is additive for it.
	ValueGates map[string]string `json:"valueGates,omitempty" yaml:"valueGates,omitempty"`
	// BoundedBy names the classes of refusal by the environment policy that an
	// authored value at this property can cause (go-kure/launcher#1580): a
	// consumer that builds an input form reads here which properties the
	// environment limits. It names the class and never the limit, which is the
	// policy's. On an open node (an object that takes keys the schema does not
	// declare, or an array of such items) it lists every class a value at an
	// undeclared key below the node can cause, with no path; a property the node
	// does declare carries its own. For an array of open items the list is on the
	// array where its items declare no property, and on the items where they do.
	// The fields derived from a Kubernetes API type below a property that declares
	// a list are the exception: they declare none, and that list covers every
	// value below the property. A string property whose value is a document the handler reads object by object,
	// or the url that document is fetched from (`inline` and `url` of `manifests`),
	// lists the classes of the refusals of those objects. A property declares a
	// class when a value at it alone can cause it: the properties that name a chart
	// (`source.url`, `chart`, `version` of `helmtemplate`) declare none of the
	// classes of the objects it renders, which sit on its `values` and
	// `secretValues`.
	//
	// It is a published fact, not a rule: nothing reads it to accept or refuse a
	// value, so a document is accepted as it is with or without it. A built-in
	// type declares only what a test holds, in one direction: a declared class is
	// shown to refuse a value at that property, and a property that declares none
	// is not shown to be unbounded. A class that is about a type as a whole, not
	// about one property (RefusalTraitCapability, RefusalObjectKind), is declared
	// nowhere (RefusalMarkerClassUnstated is about a component definition as a whole too).
	// A component definition declares the classes of its podSpecs and markers on the
	// top-level property that holds a path (go-kure/launcher#1705, go-kure/launcher#1818).
	// The classes are listed in RefusalClasses order.
	//
	// Like PlatformReserved, it belongs to each schema declaration and never to a
	// shared schema fragment (DeclareBounds), and it is only meaningful for
	// handler properties: the flat call site rejects the key at decode time
	// (flatschema.go's key allow-sets leave it out), and an input of a model or of a
	// `kind: Trait` document may not declare it (pkg/oam/model). The schema a trait
	// document publishes does carry classes on an input, derived and not declared:
	// an input that is the whole value of one property of one entry of
	// spec.components takes that property's classes, and any other use of an
	// input publishes none (go-kure/launcher#1922). A test holds each derived
	// class as it holds a declared one.
	//
	// A consumer that predates BoundedBy ignores it; the field is additive for it.
	BoundedBy []RefusalClass `json:"boundedBy,omitempty" yaml:"boundedBy,omitempty"`
	// ComponentRef marks a string that names a component of the application: its
	// name, or in a package its id in spec.components (go-kure/launcher#2167). A
	// program that renames a component, or a form that offers the application's
	// components, reads here which strings those are. A name of an object the
	// component generates, a Service's for example, carries no mark.
	//
	// The convention: a field that names a component carries the mark, and its
	// description says "name of a component" (or "of the component", "of a
	// sibling component", "a component of the application"). A test holds each
	// built-in field worded so to the mark, and each mark to the refusal of an
	// absent name.
	//
	// The transform reads it on a policy handler's schema: the handler is told the
	// name of a component lowering left only parts of where a marked string holds
	// it, and on a handler that marks none such a name is unknown
	// (go-kure/launcher#2080). Only meaningful for handler properties: the flat
	// call site rejects the key at decode time (flatschema.go's key allow-sets
	// leave it out), and an input of a model or of a `kind: Trait` document may not
	// mark itself with it (pkg/oam/model).
	//
	// A consumer that predates ComponentRef ignores it; the field is additive for it.
	ComponentRef bool `json:"componentRef,omitempty" yaml:"componentRef,omitempty"`
	// Derived marks a property launcher computes from other input when it is left
	// out, and says how in one sentence for a person to read: the rule and what it
	// is computed from, the component name or another property for example
	// (go-kure/launcher#1956). A marked property is not read-only: it can still be
	// authored, and the authored value wins; where authoring it needs something
	// beside it, the sentence says so, and some handlers read an empty string as
	// left out. A property with a constant Default,
	// and one filled from the Cluster Profile or by the policy, carries no
	// mark.
	//
	// It is a published fact, not a rule: nothing reads it to accept or refuse a
	// value. A built-in type declares it only where a test shows the value. Only
	// meaningful for handler properties: the flat call site rejects the key at
	// decode time (flatschema.go's key allow-sets leave it out), and an input of a
	// model or of a `kind: Trait` document may not declare it (pkg/oam/model).
	//
	// A consumer that predates Derived ignores it; the field is additive for it.
	Derived string `json:"derived,omitempty" yaml:"derived,omitempty"`
	// DerivedKind says what a Derived property is, and is set exactly where
	// Derived is: DerivedName for the name of an object launcher, or the operator
	// it configures, creates for the component, so another value renames that
	// object (or the prefix of such names); DerivedValue for everything else, a reference to an object included,
	// even where the text is a name. A
	// property that names a created object in one mode and refers to an existing
	// one in another carries DerivedName. The flat call site and a model input reject
	// it as they reject Derived.
	DerivedKind DerivedKind `json:"derivedKind,omitempty" yaml:"derivedKind,omitempty"`
	// GoValue marks a node whose handler decodes it into a Kubernetes API type
	// (go-kure/launcher#1946): a Go struct, a pointer, a json.Marshaler or a
	// json.Number that a lowering rule or a program puts there is taken as written,
	// and the handler's strict decode of its JSON form is its check. A value read from a document is a map, a list or
	// a scalar and is validated as usual. No document writes it and the published
	// schema does not carry it.
	//
	// On an open object with no AdditionalPropertiesSchema it also reads the
	// declared Properties in any letter case, as that decode does: a key written
	// otherwise is held to the schema of the declared one (go-kure/launcher#2044).
	GoValue bool `json:"-" yaml:"-"`
	// RequiredWhen makes the property mandatory only while a sibling key of the
	// same object holds a given state, where Required makes it mandatory always
	// (go-kure/launcher#1625). It is enforced at every place Required is, and it
	// follows Required wherever that one is relaxed. A property carries at most
	// one rule and never both RequiredWhen and Required.
	RequiredWhen *RequiredWhen `json:"requiredWhen,omitempty" yaml:"requiredWhen,omitempty"`
	// EnabledByDefault makes an object property a feature: a group of settings
	// that its boolean property "enabled" switches (go-kure/launcher#2072). The
	// value is the switch while nobody writes it. An exclusive group counts a
	// feature while it is on, not while it is written. The schema declares the
	// switch itself: "enabled" with Required where the value is false, so that a
	// written group says it, and each field needed only while the feature is on
	// with a RequiredWhen on "enabled". Nil: no feature.
	EnabledByDefault *bool `json:"enabledByDefault,omitempty" yaml:"enabledByDefault,omitempty"`
}

// DerivedKind is the class of a derived property (PropertySchema.DerivedKind).
type DerivedKind string

const (
	// DerivedName is the name of an object created for the component.
	DerivedName DerivedKind = "name"
	// DerivedValue is any other computed value.
	DerivedValue DerivedKind = "value"
)

// RequiredWhen is the condition of PropertySchema.RequiredWhen: the property is
// required when the sibling Key is set (Equals nil) or set to Equals. A key counts
// as set when the Required check would count it present: not absent and not a
// null. Equals is a string or a boolean and must match the declared type of Key
// (and be one of its Enum values when Key declares any).
type RequiredWhen struct {
	// Key is a property of the same object as the conditionally required one.
	Key string `json:"key" yaml:"key"`
	// Equals is the value Key must hold for the rule to apply; nil means Key is
	// merely set.
	Equals any `json:"equals,omitempty" yaml:"equals,omitempty"`
}

// ExclusiveGroup is one group of PropertySchema.Exclusive: keys of one object, at
// most one of which a value sets, and exactly one when Required. A key counts as set
// when the Required check would count it present — not absent and not a null.
//
// Required follows PropertySchema.Required wherever that one is relaxed: it is not
// enforced on an authored document's top level. At most one is enforced at every
// level.
type ExclusiveGroup struct {
	// Keys are the group's keys, at least two.
	Keys []string `json:"keys" yaml:"keys"`
	// Required makes the group exactly one of Keys rather than at most one.
	Required bool `json:"required,omitempty" yaml:"required,omitempty"`
}

// AtLeastOneGroup is one group of PropertySchema.AtLeastOne: keys of one object, at
// least one of which a value sets. A key is set when it is present, not a null and
// not an empty array. That differs from ExclusiveGroup, where an empty array counts
// as set: the three built-in kinds that declare such a group refuse an empty list as
// none set, and the schema says what the build enforces. An empty object and an empty
// string set their key.
//
// The group is enforced where ExclusiveGroup.Required is: not on an authored
// document's top level. Emitted properties are held to it at every level, except
// the top level of a trait a rule writes under AuthoredTraitEmitter, which is checked
// as an authored trait is.
type AtLeastOneGroup struct {
	// Keys are the group's keys, at least two.
	Keys []string `json:"keys" yaml:"keys"`
}
