package oam

import (
	"maps"
	"slices"
	"strings"

	"github.com/go-kure/launcher/pkg/errors"
)

// typeIndex is the identity side of one position (components, traits or
// policies) of a Transformer: the registry of declared identities, and the plain
// type name each one is registered under. The handler and the rule stay in the
// Transformer maps under that name; an authored reference that is an identity
// is resolved to the name before anything dispatches on it.
type typeIndex struct {
	reg   *TypeRegistry
	keys  map[TypeID]string
	byKey map[string]TypeID
	// only holds the qualified names whose every version must be written in full: resolve
	// refuses a short name, or a name with no version, for one of them. A name is identity-only
	// in all its versions or in none, which with refuses to mix.
	only map[string]bool
}

func newTypeIndex() *typeIndex {
	return &typeIndex{reg: NewTypeRegistry(), keys: map[TypeID]string{}, byKey: map[string]TypeID{}, only: map[string]bool{}}
}

// with returns a copy of ix (a nil ix is empty) that also declares ids, keyed by
// plain type name, or the first refusal. ix itself is never changed, so a refused
// declaration leaves the Transformer as it was. registered says whether a
// handler or a rule is registered under a name. identityOnly marks each of ids as a
// type that must be written by its full identity.
func (ix *typeIndex) with(position string, ids map[string]TypeID, identityOnly bool, registered func(string) bool) (*typeIndex, error) {
	out := newTypeIndex()
	if ix != nil {
		// What ix declares was validated when it was declared, and ix never changes, so the
		// copy takes it as it is: only ids are validated. Every build declares each shipped
		// definition and model, so validating the whole index again on each was quadratic.
		out = &typeIndex{reg: ix.reg.clone(), keys: maps.Clone(ix.keys), byKey: maps.Clone(ix.byKey), only: maps.Clone(ix.only)}
	}
	for _, key := range sortedTypeKeys(ids) {
		if !registered(key) {
			return nil, errors.Errorf("%w: no %s handler or lowering rule is registered for %q", ErrTypeRegistration, position, key)
		}
		if prev, dup := out.byKey[key]; dup {
			return nil, errors.Errorf("%w: %s %q is already declared as %s", ErrTypeRegistration, kindNoun(position), key, prev)
		}
		if id := ids[key]; len(out.reg.versions[id.Name]) > 0 && out.only[id.Name] != identityOnly {
			return nil, errors.Errorf("%w: %s %q: another version of %s is declared with identityOnly=%t, so every version must be", ErrTypeRegistration, kindNoun(position), key, id.Name, out.only[id.Name])
		}
		if err := out.add(key, ids[key], identityOnly); err != nil {
			return nil, errors.Errorf("%s %q: %w", kindNoun(position), key, err)
		}
	}
	return out, nil
}

func (ix *typeIndex) add(key string, id TypeID, identityOnly bool) error {
	if err := ix.reg.Register(id); err != nil {
		return err
	}
	ix.keys[id] = key
	ix.byKey[key] = id
	if identityOnly {
		ix.only[id.Name] = true
	}
	return nil
}

func mapKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

func sortedTypeKeys[V any](m map[string]V) []string {
	keys := mapKeys(m)
	slices.Sort(keys)
	return keys
}

// declares reports whether any type is declared in this position. A nil index, and
// one built from an empty declaration, declare nothing: the position behaves as it
// did before type identities, a type is its plain registered name.
func (ix *typeIndex) declares() bool {
	return ix != nil && len(ix.byKey) > 0
}

// resolve resolves ref to a declared identity. A nil index declares nothing. A type
// declared identity-only resolves only from its full identity: its short name, a name
// with no version, and the registered key where that is none of these are refused with
// ErrTypeIdentityRequired. Every resolution goes through here, authored or by
// ResolveTraitType, so none can name such a type any other way.
func (ix *typeIndex) resolve(ref string) (TypeID, error) {
	if ix == nil {
		return TypeID{}, errors.Errorf("%w %q: no types are declared", ErrTypeReferenceUnknown, ref)
	}
	id, err := ix.reg.Resolve(ref)
	if err != nil {
		if name := ix.identityOnlyNamed(ref, err); name != "" {
			return TypeID{}, ix.identityRequired(ref, name)
		}
		return TypeID{}, err
	}
	if name, _, hasVersion := strings.Cut(ref, "@"); ix.only[id.Name] && (name != id.Name || !hasVersion) {
		return TypeID{}, ix.identityRequired(ref, id.Name)
	}
	return id, nil
}

// identityOnlyNamed returns the identity-only qualified name that ref names, when the registry
// refused ref (err) for a reason that hides it: ref is the registered key of one of its versions,
// or a name with no version that its several versions share. It returns "" otherwise.
func (ix *typeIndex) identityOnlyNamed(ref string, err error) string {
	if id, ok := ix.byKey[ref]; ok && ix.only[id.Name] {
		return id.Name
	}
	name, _, hasVersion := strings.Cut(ref, "@")
	if hasVersion || !errors.Is(err, ErrTypeReferenceAmbiguous) {
		return ""
	}
	if qualified, nameErr := ix.reg.resolveName(name, ref); nameErr == nil && ix.only[qualified] {
		return qualified
	}
	return ""
}

// identityRequired is the refusal of ref for the identity-only type name: it names each full
// identity of that type, in version order.
func (ix *typeIndex) identityRequired(ref, name string) error {
	return ix.identityRequiredFor(ref, []string{name})
}

// identityRequiredFor is identityRequired for several identity-only types, which a short name
// that they share names at once: each full identity, by name and then in version order.
func (ix *typeIndex) identityRequiredFor(ref string, names []string) error {
	var written []string
	for _, name := range names {
		ids := slices.Collect(maps.Values(ix.reg.versions[name]))
		slices.SortFunc(ids, func(a, b TypeID) int {
			switch {
			case versionLess(a.Version, b.Version):
				return -1
			case versionLess(b.Version, a.Version):
				return 1
			}
			return 0
		})
		for _, id := range ids {
			written = append(written, id.String())
		}
	}
	return errors.Errorf("%w %q: the Trait Kind is identity-only, write its full identity %s", ErrTypeIdentityRequired, ref, strings.Join(written, " or "))
}

// identityOnlyClaimants returns, sorted, the qualified names of the identity-only types that
// claim the short name in ref (the part before any @). The policy list check asks it of a
// name resolve found ambiguous: an author's ambiguous reference stays ambiguous, but a list
// entry that an identity-only type could be the target of must not match nothing.
func (ix *typeIndex) identityOnlyClaimants(ref string) []string {
	if ix == nil {
		return nil
	}
	name, version, hasVersion := strings.Cut(ref, "@")
	// The registry reports an ambiguous name before it reads the version, so a version that
	// is none stays an unmatched string, as it does for a name with one claimant.
	if _, err := normalizeTypeVersion(version); hasVersion && err != nil {
		return nil
	}
	var out []string
	for qualified := range ix.reg.shorts[name] {
		if ix.only[qualified] {
			out = append(out, qualified)
		}
	}
	slices.Sort(out)
	return out
}

func (t *Transformer) isComponentKey(name string) bool {
	_, h := t.componentHandlers[name]
	_, r := t.componentLoweringRules[name]
	return h || r
}

func (t *Transformer) isTraitKey(name string) bool {
	_, h := t.traitHandlers[name]
	_, r := t.traitLoweringRules[name]
	return h || r
}

func (t *Transformer) isPolicyKey(name string) bool {
	_, h := t.policyHandlers[name]
	_, r := t.policyLoweringRules[name]
	return h || r
}

// DeclareComponentTypes declares the identity of Component Kinds already
// registered, a handler or a lowering rule, keyed by the plain type name each is
// registered under. registry.ComponentTypeIDs returns the built-ins'. It is
// refused as a whole, and the Transformer left as it was, for a name with no
// handler or rule, a name declared twice, an invalid identity, or one that
// conflicts with another (a version declared twice, a short name that equals
// another Kind's qualified name).
func (t *Transformer) DeclareComponentTypes(ids map[string]TypeID) error {
	ix, err := t.componentTypes.with("component", ids, false, t.isComponentKey)
	if err != nil {
		return err
	}
	t.componentTypes = ix
	return nil
}

// CheckComponentTypes returns the refusal DeclareComponentTypes would give ids, and nil when it
// would take them, for names whose handler or rule is not registered yet. It declares nothing.
func (t *Transformer) CheckComponentTypes(ids map[string]TypeID) error {
	_, err := t.componentTypes.with("component", ids, false, func(string) bool { return true })
	return err
}

// DeclareTraitTypes is DeclareComponentTypes for Trait Kinds.
func (t *Transformer) DeclareTraitTypes(ids map[string]TypeID) error {
	return t.declareTraitTypes(ids, false)
}

// DeclareIdentityOnlyTraitTypes is DeclareTraitTypes for Trait Kinds that must be written
// by their full identity, `<name>.<domain>@<version>` (`@v1` still equals `@v1.0.0`). A
// document, ResolveTraitType and ResolveTypes refuse the short name, a name with no
// version, and the registered key where it is neither, with ErrTypeIdentityRequired
// naming the identity. Only the Kinds of ids are flagged: a Kind declared by
// DeclareTraitTypes, before or after, keeps its short name, but every version of one
// qualified name is flagged or none is: a declaration that mixes both is refused as
// ErrTypeRegistration. A plain registered name
// that a lowering rule emits stays as it is (resolveEmitted), as it does for any Kind.
func (t *Transformer) DeclareIdentityOnlyTraitTypes(ids map[string]TypeID) error {
	return t.declareTraitTypes(ids, true)
}

// CheckIdentityOnlyTraitTypes returns the refusal DeclareIdentityOnlyTraitTypes would give ids,
// and nil when it would take them, for names whose handler or rule is not registered yet. It
// declares nothing. A caller that must register a rule before it declares the type, and cannot
// take the rule back (RegisterTraitLowering panics and has no inverse), asks here first.
func (t *Transformer) CheckIdentityOnlyTraitTypes(ids map[string]TypeID) error {
	_, err := t.traitTypes.with("trait", ids, true, func(string) bool { return true })
	return err
}

// TraitTypeRegistered reports whether a trait handler or a trait lowering rule is registered
// under the plain key name, whether or not a type is declared for it.
func (t *Transformer) TraitTypeRegistered(name string) bool {
	return t.isTraitKey(name)
}

func (t *Transformer) declareTraitTypes(ids map[string]TypeID, identityOnly bool) error {
	ix, err := t.traitTypes.with("trait", ids, identityOnly, t.isTraitKey)
	if err != nil {
		return err
	}
	t.traitTypes = ix
	return nil
}

// DeclarePolicyTypes is DeclareComponentTypes for Policy Kinds.
func (t *Transformer) DeclarePolicyTypes(ids map[string]TypeID) error {
	ix, err := t.policyTypes.with("policy", ids, false, t.isPolicyKey)
	if err != nil {
		return err
	}
	t.policyTypes = ix
	return nil
}

// ResolveComponentType resolves ref, an authored type reference to a Component Kind, to the
// declared identity it names: `name`, or `name@version`, with a short or a qualified name
// (README.md "Type identity"). The result carries the exact version resolved to.
func (t *Transformer) ResolveComponentType(ref string) (TypeID, error) {
	return t.componentTypes.resolve(ref)
}

// ResolveTraitType is ResolveComponentType for Trait Kinds.
func (t *Transformer) ResolveTraitType(ref string) (TypeID, error) {
	return t.traitTypes.resolve(ref)
}

// ResolvePolicyType is ResolveComponentType for Policy Kinds.
func (t *Transformer) ResolvePolicyType(ref string) (TypeID, error) {
	return t.policyTypes.resolve(ref)
}

// componentKey returns the plain type name of the Component Kind that ref, an authored
// type reference, names, and whether there is one. A declared identity or short name
// resolves first, so a name that more than one Kind or version claims has no key
// even when a handler is registered under it. A plain name nobody declared an
// identity for, registered as it is, stays itself and behaves as it always did.
func (t *Transformer) componentKey(ref string) (string, bool) {
	id, err := t.componentTypes.resolve(ref)
	if err == nil {
		return t.componentTypes.keys[id], true
	}
	if errors.Is(err, ErrTypeReferenceAmbiguous) {
		return "", false
	}
	// Where a type is declared, a reference with a version can only be an identity,
	// and Transform refuses one that does not resolve, so it never falls back to a
	// handler registered under that text. Where nothing is declared a type is its
	// registered name, `@` included, and Transform dispatches on it as it always did.
	if t.isComponentKey(ref) && (!t.componentTypes.declares() || !strings.Contains(ref, "@")) {
		return ref, true
	}
	return "", false
}

// traitsByKey returns comp with each trait's type reference that resolves to a declared identity
// written as the plain name it is registered under, as the transform writes it before
// a component lowering rule reads it. A reference that does not resolve stays as written.
// comp and its traits are not changed.
func (t *Transformer) traitsByKey(comp *Component) *Component {
	var traits []Trait
	for i, trait := range comp.Traits {
		id, err := t.traitTypes.resolve(trait.Type)
		if err != nil || t.traitTypes.keys[id] == trait.Type {
			continue
		}
		if traits == nil {
			traits = slices.Clone(comp.Traits)
		}
		traits[i].Type = t.traitTypes.keys[id]
	}
	if traits == nil {
		return comp
	}
	resolved := *comp
	resolved.Traits = traits
	return &resolved
}

// refuseClaimedComponentName panics when typeName, the plain name a handler or a rule is about
// to register under, already resolves to a declared type registered under another key: an
// identity resolves before a plain name, so what registers under typeName would never be reached
// by it (go-kure/launcher#1716). A name nobody declared, or the type's own key, passes.
func (t *Transformer) refuseClaimedComponentName(typeName string) {
	id, err := t.componentTypes.resolve(typeName)
	if err != nil {
		return
	}
	if key := t.componentTypes.keys[id]; key != typeName {
		panic("oam: the plain name \"" + typeName + "\" is the short name of the declared Component Kind " + id.String() + ", and an identity resolves before a plain name, so what registers under it would never be reached; rename one of them")
	}
}

// ComponentHandlerFor returns the handler of the Component Kind ref names, an
// authored plain name or identity (ResolveComponentType), and false when the
// Kind has none: unknown, ambiguous, or one a lowering rule claims.
func (t *Transformer) ComponentHandlerFor(ref string) (ComponentHandler, bool) {
	key, ok := t.componentKey(ref)
	if !ok {
		return nil, false
	}
	h, ok := t.componentHandlers[key]
	return h, ok
}

// ComponentLoweringRuleFor returns the lowering rule of the Component Kind ref
// names, and false when the Kind has none. A Kind is a handler or a rule, never
// both, so exactly one of this and ComponentHandlerFor answers for a Kind.
func (t *Transformer) ComponentLoweringRuleFor(ref string) (ComponentLoweringRule, bool) {
	key, ok := t.componentKey(ref)
	if !ok {
		return nil, false
	}
	r, ok := t.componentLoweringRules[key]
	return r, ok
}

// ComponentPropertySchema returns the property schema of the Component Kind ref names, an
// authored plain name or identity (ResolveComponentType), whether a handler or a lowering
// rule holds it, and nil when the Kind is unknown, ambiguous or declares none. It is what
// HandlerSchemas().Components holds under the name that Kind is registered under, which
// can differ from ref. It asks that Kind alone for its schema; one whose schema takes
// fields from a kind's (oci, for one) may build that kind's schema on the way.
//
// The caller must not change what it returns, which can be the provider's own map. The
// Kind's exclusive and at-least-one groups are in HandlerSchemas, under the registered
// name.
func (t *Transformer) ComponentPropertySchema(ref string) map[string]PropertySchema {
	key, ok := t.componentKey(ref)
	if !ok {
		return nil
	}
	schema, _ := t.componentSchema(key)
	return schema
}

// TraitPropertySchema returns the property schema of the Trait Kind ref names, an
// authored plain name or identity (ResolveTraitType), whether a handler or a
// lowering rule holds it, and nil when the Kind is unknown or declares none.
func (t *Transformer) TraitPropertySchema(ref string) map[string]PropertySchema {
	key, _, err := resolveRef(t.traitTypes, ref, byKey)
	if err != nil {
		return nil
	}
	var registered any = t.traitHandlers[key]
	if rule, ok := t.traitLoweringRules[key]; ok {
		registered = rule
	}
	if p, ok := registered.(PropertySchemaProvider); ok {
		return p.PropertySchema()
	}
	return nil
}

// TraitClassTypes returns the class types that the written properties of the
// trait ref narrow its class property to (ClassTypeNarrower), as `classType` of
// `expose` does, and nil where they narrow nothing. A narrowing property that is
// no legal value is refused.
func (t *Transformer) TraitClassTypes(ref, property string, properties map[string]any) ([]string, error) {
	key, _, err := resolveRef(t.traitTypes, ref, byKey)
	if err != nil {
		return nil, err
	}
	narrower, ok := t.traitLoweringRules[key].(ClassTypeNarrower)
	if !ok {
		return nil, nil
	}
	kinds, by, err := narrower.ClassTypes(property, properties)
	if err != nil || by == "" {
		return nil, err
	}
	return kinds, nil
}

// typeForm is the text a resolved type reference is rewritten to.
type typeForm int

const (
	// byKey is the plain name the handler or rule is registered under: what the
	// engine dispatches on.
	byKey typeForm = iota
	// byIdentity is the declared identity, `name@version`: text Transform resolves
	// again to the same type, so a result fed back to it still resolves.
	byIdentity
)

// resolveRef returns the text an authored reference is rewritten to (the plain
// name it is registered under, or its identity, per form), and whether that is a
// change. A reference that resolves is resolved
// first, so a name more than one type or version claims is refused as ambiguous
// even when a handler is registered under it. An empty type, any type in a position
// where nothing is declared (its registered name stays what it is, `@` included),
// and a plain name, one
// without a version, that no declared identity names or that is not a valid
// identity (a custom trait such as custom_metrics, or an unknown one) pass through
// unchanged, so the refusal the later stage gives them (the allowlist, "no handler")
// stays what it was. A reference with a version, which can only be an identity,
// that does not resolve is refused here in the resolver's words.
func resolveRef(ix *typeIndex, ref string, form typeForm) (string, bool, error) {
	if ref == "" || !ix.declares() {
		return ref, false, nil
	}
	id, err := ix.resolve(ref)
	if err != nil {
		plain := !strings.Contains(ref, "@")
		if plain && (errors.Is(err, ErrTypeReferenceUnknown) || errors.Is(err, ErrTypeIdentityInvalid)) {
			return ref, false, nil
		}
		return "", false, err
	}
	out := ix.keys[id]
	if form == byIdentity {
		out = id.String()
	}
	return out, out != ref, nil
}

// typeIdentities is what resolving an application's authored type references
// reads: the declared identities of each position. A Transformer reads its own
// (live), and LowerableTypes carries a snapshot of them to Parse, which has no
// Transformer.
type typeIdentities struct {
	components, traits, policies *typeIndex
	// keep, when set, names a reference that stays as written: a plain name a handler or a
	// rule is registered under, per position. Resolving what a lowering rule emitted sets it,
	// because dispatch has always taken such a name as it stands, where an authored reference
	// is refused when more than one declared type claims it.
	keep *keptTypes
}

// keptTypes says, for each position, whether a reference is registered as it is written.
type keptTypes struct{ component, trait, policy func(string) bool }

func (t *Transformer) identities() *typeIdentities {
	return &typeIdentities{components: t.componentTypes, traits: t.traitTypes, policies: t.policyTypes}
}

// snapshotIdentities is identities frozen at this call: a type declared on t later
// does not reach the result (a declaration replaces the index, it does not change
// it). It is nil when nothing is declared.
func (t *Transformer) snapshotIdentities() *typeIdentities {
	if t.componentTypes == nil && t.traitTypes == nil && t.policyTypes == nil {
		return nil
	}
	return t.identities()
}

// resolveTypes returns app with every authored type reference resolved to the
// plain type name its handler or rule is registered under, so that the engine
// dispatches on one name. It returns app itself, not a copy, when nothing needs
// resolving, and always when no type identity was declared; otherwise a copy that
// shares everything but the types it rewrote, and never changes app.
func (t *Transformer) resolveTypes(app *Application) (*Application, error) {
	return t.identities().resolve(app, byKey)
}

// resolveEmitted is resolveTypes for the output of a lowering round: a plain name that a
// handler or a rule is registered under stays as written, so only an identity a rule wrote
// changes, and a name that dispatch took before still dispatches.
func (t *Transformer) resolveEmitted(app *Application) (*Application, error) {
	out, ref, err := t.resolveEmittedAt(app)
	if err != nil {
		return nil, refPrefixed(app, ref, err)
	}
	return out, nil
}

// resolveEmittedAt is resolveEmitted that returns the element a failure is about and the
// resolver's own error, with no element named in its text.
func (t *Transformer) resolveEmittedAt(app *Application) (*Application, elemRef, error) {
	ids := t.identities()
	ids.keep = &keptTypes{component: t.isComponentKey, trait: t.isTraitKey, policy: t.isPolicyKey}
	return ids.resolveAt(app, byKey)
}

// resolve is resolveAt with the failing element named in the error text, as Parse,
// Transform and ResolveTypes return it.
func (ids *typeIdentities) resolve(app *Application, form typeForm) (*Application, error) {
	out, ref, err := ids.resolveAt(app, form)
	if err != nil {
		return nil, refPrefixed(app, ref, err)
	}
	return out, nil
}

// TypeReferenceError is the refusal of the type of a component or of a trait,
// with where it stands in the Application that was read. Its text and what it
// wraps are Err's. Find one with errors.As.
type TypeReferenceError struct {
	// Component is the index of the component in spec.components.
	Component int
	// Trait is the index of the trait on it, -1 for the component's own type.
	Trait int
	Err   error
}

func (e *TypeReferenceError) Error() string { return e.Err.Error() }

// Unwrap returns Err.
func (e *TypeReferenceError) Unwrap() error { return e.Err }

// refPrefixed names in err's text the element of app that ref refers to: the component, the
// trait of a component, or the policy. A component's and a trait's refusal is a
// *TypeReferenceError. A zero ref returns err as it is.
func refPrefixed(app *Application, ref elemRef, err error) error {
	switch ref.position {
	case PositionComponent:
		return &TypeReferenceError{Component: ref.index, Trait: -1,
			Err: errors.Errorf("component %q: %w", app.Spec.Components[ref.index].Name, err)}
	case PositionTrait:
		return &TypeReferenceError{Component: ref.index, Trait: ref.trait,
			Err: errors.Errorf("component %q trait[%d]: %w", app.Spec.Components[ref.index].Name, ref.trait, err)}
	case PositionPolicy:
		return errors.Errorf("policy %q: %w", app.Spec.Policies[ref.index].Name, err)
	case PositionDocument, "":
		return err
	}
	return err
}

// resolveAt resolves the type references of app. A reference that does not resolve returns
// the resolver's error with the element it is about, and no element named in its text.
func (ids *typeIdentities) resolveAt(app *Application, form typeForm) (*Application, elemRef, error) {
	if ids == nil || (ids.components == nil && ids.traits == nil && ids.policies == nil) {
		return app, elemRef{}, nil
	}
	resolveRef := func(ix *typeIndex, keep func(string) bool, ref string, form typeForm) (string, bool, error) {
		if keep != nil && keep(ref) {
			return ref, false, nil
		}
		return resolveRef(ix, ref, form)
	}
	var keepComponent, keepTrait, keepPolicy func(string) bool
	if ids.keep != nil {
		keepComponent, keepTrait, keepPolicy = ids.keep.component, ids.keep.trait, ids.keep.policy
	}
	var out *Application
	own := func() {
		if out == nil {
			cp := *app
			cp.Spec.Components = slices.Clone(app.Spec.Components)
			cp.Spec.Policies = slices.Clone(app.Spec.Policies)
			out = &cp
		}
	}
	for i := range app.Spec.Components {
		c := &app.Spec.Components[i]
		key, changed, err := resolveRef(ids.components, keepComponent, c.Type, form)
		if err != nil {
			return nil, elemRef{position: PositionComponent, index: i}, err
		}
		if changed {
			own()
			out.Spec.Components[i].Type = key
		}
		for j := range c.Traits {
			key, changed, err := resolveRef(ids.traits, keepTrait, c.Traits[j].Type, form)
			if err != nil {
				return nil, elemRef{position: PositionTrait, index: i, trait: j}, err
			}
			if changed {
				own()
				traits := slices.Clone(out.Spec.Components[i].Traits)
				traits[j].Type = key
				out.Spec.Components[i].Traits = traits
			}
		}
	}
	for i := range app.Spec.Policies {
		p := &app.Spec.Policies[i]
		key, changed, err := resolveRef(ids.policies, keepPolicy, p.Type, form)
		if err != nil {
			return nil, elemRef{position: PositionPolicy, index: i}, err
		}
		if changed {
			own()
			out.Spec.Policies[i].Type = key
		}
	}
	if out == nil {
		return app, elemRef{}, nil
	}
	return out, elemRef{}, nil
}

// ResolveTypes is the type resolution Transform and TransformWithPolicy run
// first, with each declared Kind written as its identity (`name@version`, the
// version as declared) rather than the plain name the engine dispatches on: app
// with every Component, Trait and Policy Kind that a declaration names resolved,
// as a copy when anything changed. A Kind nobody declared an identity for stays
// as written. A caller that reads Component.Type itself, rather than going through
// a handler lookup, resolves first. The result is valid input to Transform, which
// resolves an identity again to the same Kind.
//
// A reference that does not resolve is a ValidationError whose Cause is the
// resolver's error, as Parse and Transform return it, so errors.Is still matches
// ErrTypeReferenceUnknown and ErrTypeReferenceAmbiguous.
func (t *Transformer) ResolveTypes(app *Application) (*Application, error) {
	resolved, err := t.identities().resolve(app, byIdentity)
	if err != nil {
		return nil, typeValidationError(err)
	}
	return resolved, nil
}
