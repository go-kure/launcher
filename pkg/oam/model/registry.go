package model

import (
	"strconv"
	"sync"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// Registry registers models on one Transformer. A model names the Component Kinds of its
// components by full identity, and every Component Kind and Trait Kind must already be declared on
// the Transformer, so a model can name only a model registered before it, and no cycle exists. It
// is safe for concurrent use.
type Registry struct {
	t      *oam.Transformer
	mu     sync.Mutex
	rules  map[string]*Rule
	traits map[string]*TraitRule
}

// NewRegistry returns a registry for t.
func NewRegistry(t *oam.Transformer) *Registry {
	return &Registry{t: t, rules: map[string]*Rule{}, traits: map[string]*TraitRule{}}
}

// Register compiles m, checks that its Kind is not declared yet, that every Component Kind and
// Trait Kind is declared (Load already pins each to a version), and that the models nest at most
// MaxNestingDepth deep. It then registers the rule and declares the Kind. A failure names the path
// of the entry, and nothing is registered unless every check passed.
func (g *Registry) Register(m *Model) error { return g.register(m, true, "") }

// RegisterLazy is Register for a model that ships with the program and is known to compile: it
// makes every other check now and compiles the expressions at the first use of the model, so a
// program that never builds a component of its type does not pay for them. source names where
// the model comes from (a shipped file), and the failure of a compile at first use carries it.
// The caller owns the proof that the model compiles: a test that compiles each one it ships.
func (g *Registry) RegisterLazy(m *Model, source string) error { return g.register(m, false, source) }

func (g *Registry) register(m *Model, eager bool, source string) (err error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	key := m.Key()
	if _, ok := g.rules[key]; ok {
		return errors.Errorf("model: %s is already registered", key)
	}
	if _, err := g.t.ResolveComponentType(key); err == nil {
		return errors.Errorf("model: the Component Kind %s is already declared", key)
	}
	// An identity resolves before a plain name, and a model is known by its qualified name and
	// by its short name, so a model of the name of a plain key that no declared type claims
	// would be built in the place of the type that holds the key (go-kure/launcher#1716).
	ident := m.Identity()
	names := []string{ident.Name}
	if short := ident.ShortName(); short != ident.Name {
		names = append(names, short)
	}
	for _, name := range names {
		if g.holdsUnclaimedPlainKey(name) {
			return errors.Errorf("model: %s: the name %q, which the model answers to, is the plain name of a registered Component Kind, and an identity resolves before a plain name, so the model would be built in that Kind's place; rename one of them", key, name)
		}
	}
	// The key is mandatory so that a model says what it publishes, even when it publishes
	// nothing: a model written before the outputs existed is refused, not read as silent.
	if m.Spec.Outputs == nil {
		return errors.Errorf("model: %s: spec.outputs is required: name the records the model publishes (${ components.<id>.name } or ${ components.<id>.<key>.name }), or write `outputs: {}` for none", key)
	}
	// A cache of its own for each model: a refused registration leaves no compiled site for a
	// later definition of the same identity to read.
	var c *Compiled
	if eager {
		if c, err = Compile(m); err != nil {
			return err
		}
	}
	depth, err := g.checkComponents(key, m.Spec.Components)
	if err != nil {
		return err
	}
	// A lazy model is checked at its first compile (Rule.compiled).
	if c != nil {
		if err := checkClassWiring(m, c, g.t); err != nil {
			return err
		}
	}
	// The Transformer cannot unregister a rule, so the declaration is checked before the rule
	// is registered, and it is the only step that can refuse after it.
	ids := map[string]oam.TypeID{key: m.Identity()}
	if err := g.t.CheckComponentTypes(ids); err != nil {
		return errors.Wrapf(err, "model: declare %s", key)
	}
	r := &Rule{m: m, c: c, t: g.t, depth: depth, source: source}
	// The Transformer panics on a type it cannot take, before it holds any of it.
	defer func() {
		if p := recover(); p != nil {
			err = errors.Errorf("model: register %s: %v", key, p)
		}
	}()
	g.t.RegisterComponentLowering(r)
	if err := g.t.DeclareComponentTypes(ids); err != nil {
		return errors.Wrapf(err, "model: declare %s", key)
	}
	g.rules[key] = r
	return nil
}

// checkComponents checks that the Kind of every entry of spec.components is a declared Component
// Kind and every Trait Kind on an entry is a declared Trait Kind, and returns the depth of the
// models the entries nest, 1 plus that of the deepest entry that is a model. A failure names the
// path of the entry. A document that nests more than MaxNestingDepth fails with ErrLimit.
func (g *Registry) checkComponents(key string, components []Component) (int, error) {
	depth := 1
	for i, p := range components {
		base := "spec.components[" + strconv.Itoa(i) + "]"
		id, err := g.t.ResolveComponentType(p.Type)
		if err != nil {
			return 0, &FieldError{Path: base + ".type", Err: errors.Errorf("model: %s.type: %w", base, err)}
		}
		// The depth is read from the rule the Transformer holds, so a model registered through
		// another Registry of the same Transformer counts too.
		if sub, ok := g.t.ComponentLoweringRuleFor(id.String()); ok {
			if mr, isModel := sub.(*Rule); isModel && mr.depth+1 > depth {
				depth = mr.depth + 1
			}
		}
		for j, t := range p.Traits {
			if _, err := g.t.ResolveTraitType(t.Type); err != nil {
				at := base + ".traits[" + strconv.Itoa(j) + "].type"
				return 0, &FieldError{Path: at, Err: errors.Errorf("model: %s: %w", at, err)}
			}
		}
	}
	if depth > MaxNestingDepth {
		return 0, errors.Errorf("%w: %s nests models %d deep, the limit is %d", ErrLimit, key, depth, MaxNestingDepth)
	}
	return depth, nil
}

// RegisterTrait is Register for a trait document: it compiles t, checks that its Kind is not
// declared or registered yet, that the Kind of every entry of spec.components is a declared
// Component Kind, every Trait Kind on an entry and every carrier trait a declared Trait Kind, and
// that the models its entries name nest at most MaxNestingDepth deep. It registers the rule as a
// trait lowering rule that is none of launcher's own, so the policy lists judge the traits it
// writes, and declares its Trait Kind identity-only: the trait is named by
// `<name>.<domain>@<version>` and by nothing shorter. A failure names the path of the entry or the
// carrier trait, and nothing is registered unless every check passed.
func (g *Registry) RegisterTrait(t *Trait) (err error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	key := t.Key()
	if _, ok := g.traits[key]; ok {
		return errors.Errorf("model: %s is already registered", key)
	}
	if _, err := g.t.ResolveTraitType(key); err == nil {
		return errors.Errorf("model: the Trait Kind %s is already declared", key)
	}
	// An identity resolves before a plain name, and it is the only name of an identity-only type,
	// so a trait of the name of a plain key that no declared type claims would take that key's
	// authored references away from it (go-kure/launcher#1716).
	ident := t.Identity()
	names := []string{ident.Name}
	if short := ident.ShortName(); short != ident.Name {
		names = append(names, short)
	}
	for _, name := range names {
		if g.holdsUnclaimedPlainTraitKey(name) {
			return errors.Errorf("model: %s: the name %q, which the trait answers to, is the plain name of a registered Trait Kind, and an identity resolves before a plain name, so the trait would take that Kind's place; rename one of them", key, name)
		}
	}
	m := traitModel(t)
	c, err := Compile(m)
	if err != nil {
		return err
	}
	depth, err := g.checkComponents(key, t.Spec.Components)
	if err != nil {
		return err
	}
	for i, ct := range t.Spec.CarrierTraits {
		if _, err := g.t.ResolveTraitType(ct.Type); err != nil {
			at := "spec.carrierTraits[" + strconv.Itoa(i) + "].type"
			return &FieldError{Path: at, Err: errors.Errorf("model: %s: %w", at, err)}
		}
	}
	if err := checkClassWiring(m, c, g.t); err != nil {
		return err
	}
	// The Transformer cannot unregister a rule, so the declaration is checked before the rule
	// is registered, and it is the only step that can refuse after it.
	ids := map[string]oam.TypeID{key: ident}
	if err := g.t.CheckIdentityOnlyTraitTypes(ids); err != nil {
		return errors.Wrapf(err, "model: declare %s", key)
	}
	r := &TraitRule{t: t, inputs: derivedInputs(t, c, g.t), r: &Rule{m: m, c: c, t: g.t, depth: depth}}
	// The Transformer panics on a type it cannot take, before it holds any of it.
	defer func() {
		if p := recover(); p != nil {
			err = errors.Errorf("model: register %s: %v", key, p)
		}
	}()
	g.t.RegisterTraitLowering(r)
	if err := g.t.DeclareIdentityOnlyTraitTypes(ids); err != nil {
		return errors.Wrapf(err, "model: declare %s", key)
	}
	g.traits[key] = r
	return nil
}

// TraitRule returns the trait rule registered under key, or nil.
func (g *Registry) TraitRule(key string) *TraitRule {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.traits[key]
}

// holdsUnclaimedPlainTraitKey reports whether a trait handler or a trait lowering rule is
// registered under name and no declared type claims name, by its qualified name or its short
// name.
func (g *Registry) holdsUnclaimedPlainTraitKey(name string) bool {
	if !g.t.TraitTypeRegistered(name) {
		return false
	}
	_, err := g.t.ResolveTraitType(name)
	return errors.Is(err, oam.ErrTypeReferenceUnknown)
}

// holdsUnclaimedPlainKey reports whether a handler or a lowering rule is registered under name
// and no declared type claims name, by its qualified name or its short name. A name a declared
// type claims resolves to that type, or is reported ambiguous, and so never reads as another's.
func (g *Registry) holdsUnclaimedPlainKey(name string) bool {
	_, handler := g.t.ComponentHandlerFor(name)
	_, rule := g.t.ComponentLoweringRuleFor(name)
	if !handler && !rule {
		return false
	}
	_, err := g.t.ResolveComponentType(name)
	return errors.Is(err, oam.ErrTypeReferenceUnknown)
}

// Rule returns the rule registered under key, or nil.
func (g *Registry) Rule(key string) *Rule {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.rules[key]
}
