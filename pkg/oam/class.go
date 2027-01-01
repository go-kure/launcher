package oam

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/internal/classrepair"
)

// This file resolves class aliases against the classes of a Cluster Profile
// (docs/kurel/design.md §6.3, go-kure/launcher#2074).

// ClassHow says how launcher came to a class.
type ClassHow string

const (
	// ClassServes: a class of the cluster serves the alias.
	ClassServes ClassHow = "serves"
	// ClassFellBack: no class serves the alias, and the default class stands in.
	ClassFellBack ClassHow = "fallback"
	// ClassDefaulted: no alias was written, and the default class was taken.
	ClassDefaulted ClassHow = "default"
	// ClassNamed: the property names the class by its name in the profile.
	ClassNamed ClassHow = "named"
	// ClassCopy: the StorageClass of the copy that the trait's snapshot class
	// names (copyStorageClass).
	ClassCopy ClassHow = "copyStorageClass"
	// ClassByDriver: the snapshot class of the storage driver of the volume,
	// where that is not the default class.
	ClassByDriver ClassHow = "driver"
)

// ClassResolution is one class launcher chose for one property.
type ClassResolution struct {
	Component string `json:"component" yaml:"component"`
	// Trait is the Trait Kind, empty for a property of the component itself.
	Trait string `json:"trait,omitempty" yaml:"trait,omitempty"`
	// Path addresses the property the class went to.
	Path string `json:"path" yaml:"path"`
	// Alias is the alias the property held, empty for ClassDefaulted.
	Alias string `json:"alias,omitempty" yaml:"alias,omitempty"`
	// Kind is the class's API kind, as group/version/Kind.
	Kind string `json:"kind" yaml:"kind"`
	// Class is the name of the class, empty where ClassFellBack found no
	// default: the property is then left out.
	Class string   `json:"class,omitempty" yaml:"class,omitempty"`
	How   ClassHow `json:"how" yaml:"how"`
}

const (
	sharedAlias         = "shared"
	accessModesKey      = "accessModes"
	storageClassNameKey = "storageClassName"
	readWriteManyValue  = "ReadWriteMany"
)

// CheckClassAlias checks a value of a class property: the schema first, then
// that the value is one of the aliases of the kinds the schema names, in exact
// lower case. It returns the alias; the error names path.
func CheckClassAlias(schema PropertySchema, value any, path string) (string, error) {
	aliases, err := ClassSchemaAliases(schema)
	if err != nil {
		return "", propertyErrorf(PropertyErrorSchema, path, "%s", err.Error())
	}
	if !isStringValue(value) {
		return "", propertyErrorf(PropertyErrorType, path, "expected string, got %T", value)
	}
	written, _ := unnamedScalar(value).(string)
	if slices.Contains(aliases, written) {
		return written, nil
	}
	for _, a := range aliases {
		if strings.EqualFold(a, written) {
			return "", propertyErrorf(PropertyErrorType, path, "unknown class alias %q: write %q", written, a)
		}
	}
	// The text does not write the alias: it may be the value of an input
	// (go-kure/launcher#2131). An empty string holds nothing, so it is named.
	refused := "unknown class alias"
	if written == "" {
		refused = `unknown class alias ""`
	}
	return "", propertyErrorf(PropertyErrorType, path,
		"%s: write one of %s; the Cluster Profile's classes say which class serves it",
		refused, strings.Join(aliases, ", "))
}

// ClassSchemaAliases returns the aliases a property of type class accepts, or
// what is wrong with its schema: `of` names at least one class type, every kind
// takes an alias, and all of them share one property set.
func ClassSchemaAliases(schema PropertySchema) ([]string, error) {
	if len(schema.Of) == 0 {
		return nil, errors.New("schema declares a class property without `of`")
	}
	var aliases []string
	set := ""
	for _, kind := range schema.Of {
		i := slices.IndexFunc(classTypes(), func(t classType) bool { return t.kind == kind })
		if i < 0 {
			return nil, errors.Errorf("schema declares a class property of %q, which is no class type", kind)
		}
		if set == "" {
			set = classTypes()[i].propertySet
		} else if set != classTypes()[i].propertySet {
			return nil, errors.Errorf("schema declares a class property of kinds that do not share a property set: %s", strings.Join(schema.Of, ", "))
		}
		takes := false
		for _, a := range ClassAliases() {
			if !slices.Contains(a.APIKinds, kind) {
				continue
			}
			takes = true
			if !slices.Contains(aliases, a.Name) {
				aliases = append(aliases, a.Name)
			}
		}
		if !takes {
			return nil, errors.Errorf("schema declares a class property of %q, which takes no alias", kind)
		}
	}
	return aliases, nil
}

// oneClassSet reports whether kinds are class types that share one property set,
// and at least one is named.
func oneClassSet(kinds []string) bool {
	set := ""
	for _, kind := range kinds {
		i := slices.IndexFunc(classTypes(), func(t classType) bool { return t.kind == kind })
		if i < 0 || (set != "" && classTypes()[i].propertySet != set) {
			return false
		}
		set = classTypes()[i].propertySet
	}
	return set != ""
}

// defaultClass returns the default class among those of kinds.
func defaultClass(classes []ClusterClass, kinds []string) (ClusterClass, bool) {
	for _, c := range classes {
		if c.Default && slices.Contains(kinds, c.Type) {
			return c, true
		}
	}
	return ClusterClass{}, false
}

// ambiguousAliasError says that a class of each of two types serves an alias
// and nothing picks the type.
type ambiguousAliasError struct {
	alias   string
	classes []ClusterClass
}

func (e *ambiguousAliasError) Error() string {
	// Only the two route types share a property set, so the texts name them.
	return e.ambiguity(fmt.Sprintf("%q", e.alias)) + ": mark one Gateway or IngressClass class `default: true`, or, on an `expose` trait, write `classType: ingress` or `classType: gateway`"
}

// ambiguity is the refusal without a remedy, with served as its name for the
// alias. It names the classes by type, whatever order the profile lists them in.
func (e *ambiguousAliasError) ambiguity(served string) string {
	classes := slices.SortedFunc(slices.Values(e.classes), func(a, b ClusterClass) int { return strings.Compare(a.Type, b.Type) })
	named := make([]string, len(classes))
	for i, c := range classes {
		named[i] = fmt.Sprintf("%s %q", kindNames([]string{c.Type}), c.Name)
	}
	return fmt.Sprintf("%s of the Cluster Profile both serve %s, and there is no default route class to pick the type",
		strings.Join(named, " and "), served)
}

// resolveClassAlias returns the class an alias of one of kinds resolves to. Where
// classes of two types serve it, the one of the default class's type is taken:
// every reader of the classes of a profile takes that answer. The class is the
// zero value where the default stands in and the cluster has none.
func resolveClassAlias(classes []ClusterClass, kinds []string, alias string) (ClusterClass, ClassHow, error) {
	var serving []ClusterClass
	for _, c := range classes {
		if slices.Contains(kinds, c.Type) && slices.Contains(c.Serves, alias) {
			serving = append(serving, c)
		}
	}
	switch {
	case len(serving) == 1:
		return serving[0], ClassServes, nil
	case len(serving) > 1:
		// A profile has at most one class of a type for an alias, so two of
		// them are of the two types, and kinds holds both.
		preferred, _ := defaultClass(classes, kinds)
		for _, c := range serving {
			if c.Type == preferred.Type {
				return c, ClassServes, nil
			}
		}
		return ClusterClass{}, "", &ambiguousAliasError{alias: alias, classes: serving}
	}
	for _, a := range ClassAliases() {
		if a.Name != alias || a.Fallback != FallbackError || !slices.ContainsFunc(a.APIKinds, func(k string) bool { return slices.Contains(kinds, k) }) {
			continue
		}
		listed := listedClasses(classes, kinds)
		refusal := errors.Errorf("no %s class of the Cluster Profile serves %q, and the default does not stand in: %s; %s",
			kindNames(kinds), alias, a.Refusal, listed)
		return ClusterClass{}, "", NewMissingClassError(kinds, alias, errors.WithHelp(refusal, unservedAliasHelp(classes, kinds, a, listed)))
	}
	c, _ := defaultClass(classes, kinds)
	return c, ClassFellBack, nil
}

// ClassUser is an optional interface for a TraitHandler whose output does not
// take every class its properties resolve to. PolicyResult.Classes leaves out
// the class of a property UsesClass answers false for (go-kure/launcher#2131).
// properties are the trait's, the resolved classes among them.
type ClassUser interface {
	UsesClass(property string, properties map[string]any) bool
}

// leaveUnusedClasses drops, from the resolutions from index from on, those
// handler says its output does not take.
func leaveUnusedClasses(handler any, resolutions *[]ClassResolution, from int, properties map[string]any) {
	user, ok := handler.(ClassUser)
	if !ok {
		return
	}
	used := slices.DeleteFunc((*resolutions)[from:], func(c ClassResolution) bool { return !user.UsesClass(c.Path, properties) })
	*resolutions = (*resolutions)[:from+len(used)]
}

// listedClassesMax bounds how many classes a refusal names.
const listedClassesMax = 5

// listedClasses says which classes of kinds the profile lists, in its order, and
// what each serves (go-kure/launcher#2131).
func listedClasses(classes []ClusterClass, kinds []string) string {
	named := classNotes(classes, kinds)
	if len(named) == 0 {
		return fmt.Sprintf("the Cluster Profile lists no %s class", kindNames(kinds))
	}
	var more string
	if len(named) > listedClassesMax {
		more = fmt.Sprintf(" and %d more", len(named)-listedClassesMax)
		named = named[:listedClassesMax]
	}
	return fmt.Sprintf("the Cluster Profile lists these %s classes: %s%s", kindNames(kinds), strings.Join(named, ", "), more)
}

// unservedAliasHelp is what a person is told beside the refusal of asked, which
// no class of kinds serves; listed is the part of the refusal that names them.
func unservedAliasHelp(classes []ClusterClass, kinds []string, asked ClassAlias, listed string) errors.Help {
	named := classNotes(classes, kinds)
	if len(named) == 0 {
		return errors.Help{Repair: fmt.Sprintf("add a %s class with serves: [%s] under spec.classes in the cluster profile.", kindNames(kinds), asked.Name)}
	}
	// The meaning of the alias is the condition: a class is not to be called
	// what it is not, to make a build pass.
	repair := fmt.Sprintf("if a class below is %s, add %q to its serves list in the cluster profile.",
		strings.ToLower(asked.Meaning[:1])+asked.Meaning[1:], asked.Name)
	// `shared` says how the storage is written, so no other alias stands for it.
	if served := servedAliases(classes, kinds, asked.Name); len(served) > 0 && asked.Name != sharedAlias {
		which := "which a class below serves"
		if len(served) > 1 {
			which = "each of which a class below serves"
		}
		repair = fmt.Sprintf("ask for %s, %s; or, %s", strings.Join(served, " or "), which, repair)
	}
	return errors.Help{Inline: "; " + listed, Repair: repair, ListLabel: "classes", Items: named}
}

// servedAliases is each alias of kinds but asked that a class of them serves
// and that a lookup gets a class for, quoted, in the order of the vocabulary.
func servedAliases(classes []ClusterClass, kinds []string, asked string) []string {
	var served []string
	for _, a := range ClassAliases() {
		name := fmt.Sprintf("%q", a.Name)
		if a.Name == asked || slices.Contains(served, name) ||
			!slices.ContainsFunc(classes, func(c ClusterClass) bool {
				return slices.Contains(kinds, c.Type) && slices.Contains(a.APIKinds, c.Type) && slices.Contains(c.Serves, a.Name)
			}) {
			continue
		}
		// Two classes that serve it, and neither the default, are refused in turn.
		if _, _, err := lookupClass(classes, kinds, a.Name); err != nil {
			continue
		}
		served = append(served, name)
	}
	return served
}

// classNotes is each class of kinds with what it serves, in the profile's order.
func classNotes(classes []ClusterClass, kinds []string) []string {
	var named []string
	for _, c := range classes {
		if !slices.Contains(kinds, c.Type) {
			continue
		}
		name := fmt.Sprintf("%q", c.Name)
		if len(kinds) > 1 {
			name = kindNames([]string{c.Type}) + " " + name
		}
		var notes []string
		if c.Default {
			notes = append(notes, "default")
		}
		if len(c.Serves) > 0 {
			serves := make([]string, len(c.Serves))
			for i, alias := range c.Serves {
				serves[i] = fmt.Sprintf("%q", alias)
			}
			notes = append(notes, "serves "+strings.Join(serves, ", "))
		}
		if len(notes) > 0 {
			name += " (" + strings.Join(notes, ", ") + ")"
		}
		named = append(named, name)
	}
	return named
}

// inProperty records on err's help that key is the property it refuses.
func inProperty(err error, key string) error {
	if _, help := errors.HelpOf(err); help != nil {
		help.Property = key
	}
	return errors.Wrapf(err, "property %q", key)
}

// namesClass reports whether a property names a class by its name: a string with
// `of`. A property of type class takes an alias instead.
func namesClass(s PropertySchema) bool {
	return s.Type == PropertyTypeString && len(s.Of) > 0
}

// CheckNamedClassSchema returns what is wrong with the schema of a string with
// `of`: it names exactly one class type, whose classes a written name is looked
// up in. Every other schema passes.
func CheckNamedClassSchema(schema PropertySchema) error {
	if !namesClass(schema) || (len(schema.Of) == 1 && oneClassSet(schema.Of)) {
		return nil
	}
	return errors.Errorf("schema declares `of` on a string for %s: a string takes exactly one class type", strings.Join(schema.Of, ", "))
}

// resolveNamedClass returns the class of one of kinds that the property at key
// names: the one written, and the default where none is written. The trait
// cannot do without it, so where neither gives one class it is an error.
func resolveNamedClass(classes []ClusterClass, kinds []string, key string, written any) (ClusterClass, ClassHow, error) {
	path := "properties." + key
	var listed []ClusterClass
	var names []string
	for _, c := range classes {
		if slices.Contains(kinds, c.Type) {
			listed = append(listed, c)
			names = append(names, c.Name)
		}
	}
	list := strings.Join(names, ", ")
	if !isNullValue(written) {
		if !isStringValue(written) {
			return ClusterClass{}, "", propertyErrorf(PropertyErrorType, path, "expected string, got %T", written)
		}
		name, _ := unnamedScalar(written).(string)
		if i := slices.Index(names, name); i >= 0 {
			// Two Gateways may share a name in two namespaces: the profile's
			// order must not pick one.
			if slices.Contains(names[i+1:], name) {
				return ClusterClass{}, "", propertyErrorf(PropertyErrorType, path,
					"the Cluster Profile lists more than one %s class %q, so the name picks none", kindNames(kinds), name)
			}
			return listed[i], ClassNamed, nil
		}
		if list == "" {
			list = "none"
		}
		return ClusterClass{}, "", NewMissingClassError(kinds, name, propertyErrorf(PropertyErrorType, path,
			"the Cluster Profile lists no %s class %q; it lists %s", kindNames(kinds), name, list))
	}
	if c, ok := defaultClass(classes, kinds); ok {
		return c, ClassDefaulted, nil
	}
	if list == "" {
		told := fmt.Sprintf(": list the cluster's %ss under spec.classes", kindNames(kinds))
		missing := NewMissingClassError(kinds, "", propertyErrorf(PropertyErrorRequired, path,
			"the Cluster Profile lists no %s class%s", kindNames(kinds), told))
		// The help goes around the class error, whose Err stays the refusal itself.
		return ClusterClass{}, "", errors.WithHelp(missing, errors.Help{Inline: told, Repair: classrepair.AddDefault(kindNames(kinds)) + "."})
	}
	return ClusterClass{}, "", NewMissingClassError(kinds, "", propertyErrorf(PropertyErrorRequired, path,
		"the Cluster Profile has no default %s class: mark one `default: true`, or write `%s` (%s)", kindNames(kinds), key, list))
}

// refuseNestedNamedClass refuses a named-class property among what schema holds,
// at any depth, where nothing would resolve it: below the top level of a trait's
// properties, and anywhere in those of a ClassAliasReader. Nothing resolves a
// string with `of` of a component or a policy either. No built-in one declares
// such a property, so those are not checked.
func refuseNestedNamedClass(schema PropertySchema, path string) error {
	refuse := func(s PropertySchema, at string) error {
		if namesClass(s) {
			return propertyErrorf(PropertyErrorSchema, at, "schema declares `of` on a string where no class is resolved: only a top-level property of a trait that does not read class aliases takes a class by its name")
		}
		return refuseNestedNamedClass(s, at)
	}
	for _, key := range slices.Sorted(maps.Keys(schema.Properties)) {
		if err := refuse(schema.Properties[key], path+"."+key); err != nil {
			return err
		}
	}
	if schema.Items != nil {
		if err := refuse(*schema.Items, path+"[]"); err != nil {
			return err
		}
	}
	if schema.AdditionalPropertiesSchema != nil {
		return refuse(*schema.AdditionalPropertiesSchema, path+".*")
	}
	return nil
}

// lookupClass is the class a class property of kinds gets: the one that serves
// alias, else what stands in for it, and the default for "". The class is the
// zero value where the profile has none to give.
func lookupClass(classes []ClusterClass, kinds []string, alias string) (ClusterClass, ClassHow, error) {
	if alias == "" {
		c, _ := defaultClass(classes, kinds)
		return c, ClassDefaulted, nil
	}
	return resolveClassAlias(classes, kinds, alias)
}

// ClassFor returns the class a build of a document gives a class property of
// kinds that holds alias, or "" where the property is not written: a program
// that holds the classes of a profile gets the same answer a build does. The
// kinds are the `of` of the property's schema, and what no class property may
// name is refused. The class is the zero value where the profile has none to
// give; an alias that no class serves and nothing stands in for is an
// ErrMissingClass instead.
func ClassFor(classes []ClusterClass, kinds []string, alias string) (ClusterClass, ClassHow, error) {
	if !oneClassSet(kinds) {
		return ClusterClass{}, "", errors.Errorf("a class is asked of types of one property set, not of %s", strings.Join(kinds, ", "))
	}
	if _, err := ClassSchemaAliases(PropertySchema{Type: PropertyTypeClass, Of: kinds}); err != nil {
		return ClusterClass{}, "", err
	}
	if alias != "" {
		if _, err := CheckClassAlias(PropertySchema{Type: PropertyTypeClass, Of: kinds}, alias, "class"); err != nil {
			return ClusterClass{}, "", err
		}
	}
	return lookupClass(classes, kinds, alias)
}

// kindNames writes API kinds by their Kind alone.
func kindNames(kinds []string) string {
	names := make([]string, len(kinds))
	for i, k := range kinds {
		names[i] = k[strings.LastIndex(k, "/")+1:]
	}
	return strings.Join(names, " or ")
}

// listsClassOf reports whether the profile lists a class of one of kinds.
func listsClassOf(classes []ClusterClass, kinds []string) bool {
	return slices.ContainsFunc(classes, func(c ClusterClass) bool { return slices.Contains(kinds, c.Type) })
}

// Class returns the class the engine resolved for a class property, or a string
// property with `of`, of the trait a TraitHandler applies: the profile's own
// entry, read-only, with the settings of its type such as a ClusterSecretStore's
// keyPattern. It is false where the profile gave the property no class, on a
// trait no transform resolved, and on one a TraitLoweringRule is handed
// (LoweringContext.TraitClass).
func (t Trait) Class(property string) (ClusterClass, bool) {
	c, ok := t.classes[property]
	return c, ok
}

// SetStorageClassName gives a trait that a lowering rule builds the name of the
// StorageClass its claim takes, where the rule holds a real name rather than an
// alias. It is not a property: no document can write it, and a `class` property
// on the same trait takes precedence over it. "" asks for no class.
//
// The name is carried beside the properties, so copy the trait and do not rebuild
// it: a new Trait made from Type and Properties loses the name, and its claim
// takes the default class without a word.
func (t *Trait) SetStorageClassName(name string) { t.storageClass = &name }

// StorageClassName returns what SetStorageClassName set.
func (t Trait) StorageClassName() (string, bool) {
	if t.storageClass == nil {
		return "", false
	}
	return *t.storageClass, true
}

// DefaultStorageClass returns the name of the cluster's default StorageClass
// class. A component's class filler reads it for a claim that names no
// class, with path the property the name goes to.
func (l LoweringContext) DefaultStorageClass(path string) (string, bool) {
	c, ok := defaultClass(l.classes, []string{storageClassKind})
	if ok && l.defaulted != nil {
		*l.defaulted = append(*l.defaulted, ClassResolution{Path: path, Kind: c.Type, Class: c.Name, How: ClassDefaulted})
	}
	return c.Name, ok
}

// TraitClass returns the class the engine resolved for a class property, or a
// string property with `of`, of the trait a TraitLoweringRule is lowering: the
// entry, since the name the property now holds is not unique across the kinds it
// may have. It is false where the
// profile gave the property no class, and for a ClassAliasReader that answers
// true, which the engine resolves nothing for. The class is the profile's own,
// read-only.
func (l LoweringContext) TraitClass(property string) (ClusterClass, bool) {
	c, ok := l.traitClasses[property]
	return c, ok
}

// ResolveClass resolves an alias against the classes of kinds, for a rule that
// needs a class no property of its element names; "" asks for the default. It
// resolves as the engine does a class property: kinds share one property set, an
// alias is one of theirs in exact lower case, an alias with no stand-in that no
// class serves is an error (an ErrMissingClass), and a default that stands in is
// said in a warning.
// path is what the report names as the place the class went to. It is for a
// lowering rule; a ComponentClassFiller uses DefaultStorageClass.
//
// It is false, with no error and nothing reported, where the profile lists no
// class of kinds at all, also for an alias with no stand-in: the rule decides
// what that means. It is false too where no default is there to take or to
// stand in.
func (l LoweringContext) ResolveClass(path string, kinds []string, alias string) (ClusterClass, bool, error) {
	if oneClassSet(kinds) && !listsClassOf(l.classes, kinds) {
		if alias != "" {
			if _, err := CheckClassAlias(PropertySchema{Type: PropertyTypeClass, Of: kinds}, alias, path); err != nil {
				return ClusterClass{}, false, err
			}
		}
		return ClusterClass{}, false, nil
	}
	return l.ResolveClassProperty(path, kinds, alias)
}

// ResolveClassProperty resolves the alias of a class property of the element's
// own schema, for a lowering rule: the engine resolves none for a component. It
// differs from ResolveClass where the profile lists no class of kinds, and
// answers as the engine does for a trait there too: an alias with no stand-in
// is an error, and one that would fall back warns and is reported with no class.
func (l LoweringContext) ResolveClassProperty(path string, kinds []string, alias string) (ClusterClass, bool, error) {
	if !oneClassSet(kinds) {
		return ClusterClass{}, false, errors.Errorf("a class is asked of types of one property set, not of %s", strings.Join(kinds, ", "))
	}
	if alias != "" {
		if _, err := CheckClassAlias(PropertySchema{Type: PropertyTypeClass, Of: kinds}, alias, path); err != nil {
			return ClusterClass{}, false, err
		}
	}
	class, how, err := lookupClass(l.classes, kinds, alias)
	if err != nil {
		return ClusterClass{}, false, err
	}
	if alias == "" && class.Name == "" {
		return ClusterClass{}, false, nil
	}
	done := ClassResolution{Trait: l.trait, Path: path, Alias: alias, How: how}
	if l.Component != nil {
		done.Component = l.Component.Name
	}
	done.Class, done.Kind = class.Name, class.Type
	if done.Kind == "" {
		done.Kind = kinds[0]
	}
	if done.How == ClassFellBack {
		l.Warnf("%s", fellBack(kinds, done))
	}
	if l.resolutions != nil {
		*l.resolutions = append(*l.resolutions, done)
	}
	return class, done.Class != "", nil
}

// TraitAlias returns the alias written in a class property of the trait a
// TraitLoweringRule is lowering: the property itself holds the class's name by then. It is "" where neither
// wrote one, and always for a ClassAliasReader whose ReadsClassAliases is true,
// whose property the engine leaves as written.
func (l LoweringContext) TraitAlias(property string) string {
	return l.traitAliases[property]
}

// Warnf adds a line to the build report, through the handler of
// Transformer.SetWarningHandler. The line names the component and, for a trait
// lowering rule, the trait. Without a handler it does nothing.
func (l LoweringContext) Warnf(format string, args ...any) {
	if l.warn == nil {
		return
	}
	line := fmt.Sprintf(format, args...)
	switch {
	case l.Component == nil:
	case l.trait == "":
		line = fmt.Sprintf("component %q: %s", l.Component.Name, line)
	default:
		line = fmt.Sprintf("component %q trait %q: %s", l.Component.Name, l.trait, line)
	}
	l.warn(line)
}

// fellBack says that no class serves a resolution's alias and what stands in.
func fellBack(kinds []string, done ClassResolution) string {
	taken := fmt.Sprintf("the default class %q stands in", done.Class)
	if done.Class == "" {
		taken = "the profile has no default class, so none is named"
	}
	return fmt.Sprintf("no %s class of the Cluster Profile serves %q; %s", kindNames(kinds), done.Alias, taken)
}

// noClassToTake says that the profile has no class for a property a trait cannot
// do without (TraitRequiredClass), where no alias is written: an alias that no
// class serves is refused where it is looked up.
func noClassToTake(property string, schema PropertySchema) error {
	aliases, err := ClassSchemaAliases(schema)
	if err != nil {
		return errors.Wrapf(err, "property %q", property)
	}
	return NewMissingClassError(schema.Of, "", errors.Errorf(
		"no %s class to take: give the Cluster Profile a default %s class under spec.classes, or write a `%s` (%s) that one of its classes serves",
		kindNames(schema.Of), strings.Join(schema.Of, " or "), property, strings.Join(aliases, " or ")))
}

// CheckClassAliases holds every class value inside value to its aliases, at any
// depth schema describes: object fields, the values of open keys and list items.
// A null is not written and is not judged, except a list element, which is there
// by being listed. It checks nothing else of the value.
func CheckClassAliases(schema PropertySchema, value any, path string) error {
	if isNullValue(value) {
		return nil
	}
	if schema.Type == PropertyTypeClass {
		_, err := CheckClassAlias(schema, value, path)
		return err
	}
	if items, ok := asArrayValue(value); ok && schema.Items != nil {
		for i, item := range items {
			at := fmt.Sprintf("%s[%d]", path, i)
			if schema.Items.Type == PropertyTypeClass {
				if _, err := CheckClassAlias(*schema.Items, item, at); err != nil {
					return err
				}
			} else if err := CheckClassAliases(*schema.Items, item, at); err != nil {
				return err
			}
		}
		return nil
	}
	member := func(key string, v any) error {
		field, declared := schema.Properties[key]
		if !declared {
			if schema.AdditionalPropertiesSchema == nil {
				return nil
			}
			field = *schema.AdditionalPropertiesSchema
		}
		return CheckClassAliases(field, v, path+"."+key)
	}
	// yaml.v3 gives a map with a key that is no string as map[any]any. Each entry
	// is checked on its own: two keys may spell one path.
	if m, ok := value.(map[any]any); ok {
		byText := func(a, b any) int { return strings.Compare(fmt.Sprint(a), fmt.Sprint(b)) }
		for _, k := range slices.SortedFunc(maps.Keys(m), byText) {
			if err := member(fmt.Sprint(k), m[k]); err != nil {
				return err
			}
		}
		return nil
	}
	object, ok := asObjectValue(value)
	if !ok {
		return nil
	}
	for _, key := range slices.Sorted(maps.Keys(object)) {
		if err := member(key, object[key]); err != nil {
			return err
		}
	}
	return nil
}

// classOwner is the trait a class resolution is made for.
type classOwner struct {
	component string
	trait     string
	// volume is the claim the trait backs up, nil where its driver is not
	// known. copies and snapshots say what the backup does with that volume
	// (TraitClaimBackup), and takes whether an object takes the class of a
	// property. restore is the restore the trait writes and restoreName its
	// property (TraitClaimRestore), nil where none is written.
	volume            *claimVolume
	copies, snapshots bool
	takes             func(property string) bool
	restoreName       string
	restore           map[string]any
}

// restoreTakes reports whether a restore of the trait takes property from it.
func (o classOwner) restoreTakes(property string) bool {
	own, _ := o.restore[property].(string)
	return o.restore != nil && own == ""
}

// resolveTraitClasses replaces each class property at the top level of trait's
// properties with the name of the class it resolves to, and fills an unwritten
// one with the default class: a class property, which holds an alias, and a
// string with `of`, which holds a class name. It returns a copy and never edits
// the properties it was handed, the class each property got and the alias each
// one held. A non-nil narrower limits the types a class property takes.
func (t *Transformer) resolveTraitClasses(owner classOwner, trait Trait, schema map[string]PropertySchema, narrower ClassTypeNarrower, ctx TransformContext, rec *ownerRecorder) (Trait, map[string]ClusterClass, map[string]string, error) {
	resolved, aliases := map[string]ClusterClass{}, map[string]string{}
	var keys []string
	for _, key := range slices.Sorted(maps.Keys(schema)) {
		s := schema[key]
		if err := refuseNestedNamedClass(s, "properties."+key); err != nil {
			return trait, nil, nil, err
		}
		if err := CheckNamedClassSchema(s); err != nil {
			return trait, nil, nil, propertyErrorf(PropertyErrorSchema, "properties."+key, "%v", err)
		}
		if s.OfOptional && !namesClass(s) {
			return trait, nil, nil, propertyErrorf(PropertyErrorSchema, "properties."+key, "schema declares ofOptional where no class is taken by its name: it is for a string with `of`")
		}
		if s.Type == PropertyTypeClass || namesClass(s) {
			keys = append(keys, key)
		}
	}
	cloned := false
	clone := func() {
		if !cloned {
			if trait.Properties = maps.Clone(trait.Properties); trait.Properties == nil {
				trait.Properties = map[string]any{}
			}
			cloned = true
		}
	}
	set := func(key string, value any, source Source) {
		clone()
		trait.Properties[key] = value
		rec.replace(key, value, source)
	}
	report := func(path, kind, class string, how ClassHow) {
		if ctx.classResolutions != nil {
			*ctx.classResolutions = append(*ctx.classResolutions, ClassResolution{Component: owner.component, Trait: owner.trait,
				Path: path, Kind: kind, Class: class, How: how})
		}
	}
	// setRestore writes a class the restore takes otherwise than the trait does.
	setRestore := func(key, class, kind string, how ClassHow) {
		clone()
		restore, _ := trait.Properties[owner.restoreName].(map[string]any)
		restore = maps.Clone(restore)
		restore[key] = class
		trait.Properties[owner.restoreName] = restore
		path := owner.restoreName + "." + key
		rec.replace(path, class, Source{Kind: SourceClass, Detail: string(how)})
		report(path, kind, class, how)
	}
	for _, key := range keys {
		s := schema[key]
		done := ClassResolution{Component: owner.component, Trait: owner.trait, Path: key}
		written := trait.Properties[key]
		if namesClass(s) {
			if s.OfOptional && isNullValue(written) && !listsClassOf(ctx.Classes, s.Of) {
				// Left out, a written null too: the handler asks whether the
				// property is there.
				if _, present := trait.Properties[key]; present {
					set(key, nil, Source{Kind: SourceClass})
					delete(trait.Properties, key)
				}
				continue
			}
			var class ClusterClass
			var how ClassHow
			var err error
			byDriver := owner.volume != nil && slices.Equal(s.Of, []string{volumeSnapshotKind})
			if byDriver {
				class, how, err = t.snapshotClassFor(owner, ctx.Classes, s.Of, key, written)
			} else {
				class, how, err = resolveNamedClass(ctx.Classes, s.Of, key, written)
			}
			if err != nil {
				return trait, nil, nil, err
			}
			if class.Name == "" {
				// No object takes one: left out, as above.
				if _, present := trait.Properties[key]; present {
					set(key, nil, Source{Kind: SourceClass})
					delete(trait.Properties, key)
				}
				continue
			}
			resolved[key] = class
			done.Class, done.Kind, done.How = class.Name, class.Type, how
			set(key, class.Name, Source{Kind: SourceClass, Detail: string(how)})
			if ctx.classResolutions != nil {
				*ctx.classResolutions = append(*ctx.classResolutions, done)
			}
			// The snapshot class also says the StorageClass of the copy, for a
			// trait that declares storageClassName and writes none.
			_, declared := schema[storageClassNameKey]
			fills := declared && isNullValue(trait.Properties[storageClassNameKey])
			copyClass := ""
			if fills {
				copyClass = class.CopyStorageClass
			}
			restoreClass := copyClass
			// A restore takes a snapshot class chosen by driver only where its
			// volume is of that driver too. Else it gets the pair it gets where
			// no driver is stated.
			if how == ClassByDriver && owner.restore != nil &&
				!restoreOnOneDriver(owner, ctx.Classes, s.Of, key, trait.Properties, class.Name, copyClass) {
				def, hasDefault := defaultClass(ctx.Classes, s.Of)
				if owner.restoreTakes(key) {
					if !hasDefault {
						return trait, nil, nil, NewMissingClassError(s.Of, "", errors.Errorf(
							"the `%s` does not go into a StorageClass of the driver of %s %q, and no %s class of the Cluster Profile is the default: write `%s.%s`",
							owner.restoreName, kindNames(s.Of), class.Name, kindNames(s.Of), owner.restoreName, key))
					}
					setRestore(key, def.Name, def.Type, ClassDefaulted)
				}
				restoreClass = ""
				if fills {
					restoreClass = def.CopyStorageClass
				}
				// A restore with no StorageClass of its own would take the trait's.
				if restoreClass == "" && owner.restoreTakes(storageClassNameKey) {
					copyClass = ""
				}
			}
			// A copy of the claim's volume goes into no class of another driver.
			// A snapshot class of another driver keeps its pair where a snapshot is
			// taken with it: that backup has its warning already.
			if byDriver && owner.copies && copyClass != "" {
				if otherDriver(class.Driver, owner.volume.driver) {
					if !owner.snapshots {
						copyClass = ""
					}
				} else if otherDriver(storageDriver(ctx.Classes, copyClass), owner.volume.driver) {
					copyClass = ""
				}
			}
			if copyClass != "" {
				set(storageClassNameKey, copyClass, Source{Kind: SourceClass, Detail: string(ClassCopy)})
				report(storageClassNameKey, storageClassKind, copyClass, ClassCopy)
			}
			if restoreClass != "" && restoreClass != copyClass && owner.restoreTakes(storageClassNameKey) {
				setRestore(storageClassNameKey, restoreClass, storageClassKind, ClassCopy)
			}
			continue
		}
		if _, err := ClassSchemaAliases(s); err != nil {
			return trait, nil, nil, errors.Wrapf(err, "property %q", key)
		}
		// From here s.Of is the types this use of the property takes.
		all, by := s.Of, ""
		if narrower != nil {
			kinds, name, err := narrower.ClassTypes(key, trait.Properties)
			if err != nil {
				return trait, nil, nil, err
			}
			if name != "" {
				if len(kinds) == 0 || slices.ContainsFunc(kinds, func(k string) bool { return !slices.Contains(all, k) }) {
					return trait, nil, nil, propertyErrorf(PropertyErrorSchema, "properties."+key, "%q narrows the class types to %q, which `of` does not hold", name, kinds)
				}
				s.Of, by = kinds, name
			}
		}
		var class ClusterClass
		if isNullValue(written) {
			if _, named := trait.StorageClassName(); named && slices.Contains(s.Of, storageClassKind) {
				continue
			}
			var err error
			if class, done.How, err = lookupClass(ctx.Classes, s.Of, ""); err != nil {
				return trait, nil, nil, err
			}
			if class.Name == "" {
				continue
			}
		} else {
			alias, err := CheckClassAlias(s, written, "properties."+key)
			if err != nil {
				return trait, nil, nil, err
			}
			if class, done.How, err = lookupClass(ctx.Classes, s.Of, alias); err != nil {
				if by != "" {
					err = narrowedRefusal(err, ctx.Classes, all, s.Of, alias, by)
				}
				return trait, nil, nil, inProperty(err, key)
			}
			done.Alias, aliases[key] = alias, alias
		}
		if class.Name != "" {
			resolved[key] = class
		}
		done.Class, done.Kind = class.Name, class.Type
		if done.Kind == "" {
			done.Kind = s.Of[0]
		}
		source := Source{Kind: SourceClass, Ref: done.Alias, Detail: string(done.How)}
		if done.Class != "" {
			set(key, done.Class, source)
		} else {
			// No default to stand in: the property is left out, and so is a name
			// a rule set, which the written class took precedence over.
			set(key, nil, source)
			delete(trait.Properties, key)
			if slices.Contains(s.Of, storageClassKind) {
				trait.storageClass = nil
			}
		}
		if done.How == ClassFellBack && t.warnHandler != nil {
			t.warnHandler(fmt.Sprintf("component %q trait %q: %s", owner.component, owner.trait, fellBack(s.Of, done)))
		}
		if ctx.classResolutions != nil {
			*ctx.classResolutions = append(*ctx.classResolutions, done)
		}
		if err := shareAccess(schema, s, done, trait.Properties, set); err != nil {
			return trait, nil, nil, err
		}
	}
	return trait, resolved, aliases, nil
}

// narrowedRefusal adds to a refusal for alias that the property named by asked
// for the types kinds, and names a class of the other types of all that serves
// the alias.
func narrowedRefusal(err error, classes []ClusterClass, all, kinds []string, alias, by string) error {
	for _, c := range classes {
		if slices.Contains(all, c.Type) && !slices.Contains(kinds, c.Type) && slices.Contains(c.Serves, alias) {
			return errors.Errorf("%w; %s %q serves it, and `%s` asks for a %s", err, kindNames([]string{c.Type}), c.Name, by, kindNames(kinds))
		}
	}
	return errors.Errorf("%w; `%s` asks for a %s", err, by, kindNames(kinds))
}

// shareAccess holds a claim's accessModes to its storage alias: `shared` is
// ReadWriteMany where the document writes no mode, and ReadWriteMany under any
// other alias is refused. A claim that names no alias is left as written.
func shareAccess(schema map[string]PropertySchema, class PropertySchema, done ClassResolution, props map[string]any, set func(string, any, Source)) error {
	if _, declared := schema[accessModesKey]; !declared || done.Alias == "" || !slices.Contains(class.Of, storageClassKind) {
		return nil
	}
	modes := props[accessModesKey]
	if done.Alias == sharedAlias {
		if isNullValue(modes) {
			set(accessModesKey, []any{readWriteManyValue}, Source{Kind: SourceClass, Ref: done.Alias, Detail: string(done.How)})
		}
		return nil
	}
	items, _ := asArrayValue(modes)
	for _, item := range items {
		if mode, _ := unnamedScalar(item).(string); mode == readWriteManyValue {
			return errors.Errorf("accessModes %s needs `class: %q`, not %q", readWriteManyValue, sharedAlias, done.Alias)
		}
	}
	return nil
}
