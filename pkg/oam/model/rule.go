package model

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/netpol"
)

const (
	// MaxComponents is the number of components and carrier traits one render may give together.
	// It counts after when and forEach, so a component that is skipped counts none.
	MaxComponents = 50
	// MaxNestingDepth is the length of the longest chain of models, each naming the next as
	// the type of an entry of spec.components. A model that names no model has depth 1.
	MaxNestingDepth = 4
)

// ErrLimit is wrapped by the failure of a render or a registration that breaks a limit.
var ErrLimit = errors.New("model: limit exceeded")

// Rule is the component lowering rule of one model: a component of the model's type lowers to
// the components of its spec.components. A Registry makes it. It is safe for concurrent use, and
// the model it was made from must not change.
type Rule struct {
	m     *Model
	t     *oam.Transformer
	depth int // 1 plus the depth of the deepest entry that is a model

	// c is the compiled model: set at registration, or at the first use for a lazy rule, which
	// names its source (Registry.RegisterLazy). once makes that one compile, whoever uses the
	// rule first.
	once   sync.Once
	c      *Compiled
	cerr   error
	source string
}

// compiled returns the compiled model, compiling it at the first use where registration did
// not, and making there the check of registration that needs the sites (checkClassWiring). A
// failure is kept, so every use reports it, and it names the lazy rule's source.
func (r *Rule) compiled() (*Compiled, error) {
	r.once.Do(func() {
		if r.c == nil {
			if r.c, r.cerr = Compile(r.m); r.cerr == nil {
				r.cerr = checkClassWiring(r.m, r.c, r.t)
			}
		}
	})
	if r.cerr != nil {
		return nil, errors.Wrapf(r.cerr, "model: %s (%s)", r.m.Key(), r.source)
	}
	return r.c, nil
}

// ComponentType is the registry key of the model.
func (r *Rule) ComponentType() string { return r.m.Key() }

// PropertySchema publishes the inputs of the model as the schema of its component.
func (r *Rule) PropertySchema() map[string]oam.PropertySchema { return r.m.Spec.Inputs }

// ContractMetadata (oam.ContractDescriber) states the contract of the model: a model composes
// other types and may add values of its own, so it is a composite type
// (oam.LevelComposite), and its family and version are the identity its metadata declares,
// with the version in the canonical form of its registry key (Model.Key), so the rule's identity
// in Origin.Rule names the version once (go-kure/launcher#1871).
func (r *Rule) ContractMetadata() oam.ContractMetadata {
	id := r.m.Identity().Canonical()
	return oam.ContractMetadata{Family: id.Name, Version: id.Version, Level: oam.LevelComposite}
}

// ExclusiveProperties (oam.ExclusivePropertiesProvider) publishes the groups of spec.exclusive.
// The engine refuses a component that sets two keys of one, on what the author wrote and before
// LowerComponent runs, so an input that only has a default does not count.
func (r *Rule) ExclusiveProperties() []oam.ExclusiveGroup { return r.m.Spec.Exclusive }

// EmitsAuthoredTraits (oam.AuthoredTraitEmitter) reports that the traits a model writes on
// its spec.components entries are authored in kind: the engine resolves their class, refuses a missing
// one and a platform-reserved value, and records the consumed class, as it does for
// a trait written in a document.
func (*Rule) EmitsAuthoredTraits() bool { return true }

// LowerComponent expands one component of the model's Kind into the components of its
// spec.components. A field the component does not set takes its default, or is null. An emitted component is
// named "<component>-<name>" by the allocator of the run, the name being its entry's name, or the
// id where the entry sets none, so a name that two entries want fails the build, and an entry is
// read as a record: `components.<id>.name` is the name the build gives its object and
// `components.<id>.<key>.name` the name of another output, under the Naming hook of the run where
// one is set. Component Kinds and Trait Kinds stay as the model wrote them: the engine lowers them
// in the next round.
func (r *Rule) LowerComponent(comp *oam.Component, lctx oam.LoweringContext) (oam.LoweringResult, error) {
	exp, budget, err := r.render(comp, lctx)
	if err != nil {
		return oam.LoweringResult{}, err
	}
	if err := r.emit(exp, budget, lctx); err != nil {
		return oam.LoweringResult{}, err
	}
	return oam.LoweringResult{Components: exp.comps}, nil
}

// emit holds the components of a render to the size and the time of the build, and gives each to
// the consumer hook. The hook sees the components only of a render that succeeded, in
// spec.components order.
func (r *Rule) emit(exp *expansion, budget *buildBudget, lctx oam.LoweringContext) error {
	size, err := propertyBytes(exp.comps, exp.traits)
	if err == nil {
		err = budget.chargeBytes(size)
	}
	if err == nil {
		err = budget.checkDeadline()
	}
	if err != nil {
		return errors.Wrapf(err, "model: %s", r.m.Key())
	}
	for i, c := range exp.comps {
		// The hook is told what the model emitted: a forwarded trait is on the component the
		// consumer authored.
		if exp.ownTraits != nil {
			c.Traits = c.Traits[:exp.ownTraits[i]]
		}
		if err := lctx.EmitModelComponent(r.m.Key(), exp.ids[i], c); err != nil {
			return err
		}
	}
	return nil
}

// Outputs (oam.OutputProvider) publishes the records the model names in spec.outputs: each is
// the record of one of the components it emits, forwarded under the key of the output. The query
// renders the model once, on the allocator it is given, to learn the name each component gets; the
// build holds the answer against the component each entry emitted (oam.OutputDecl, ForwardOf). A
// model that publishes nothing renders nothing here.
//
// The query answers names and is no validation of the component: the target rule of spec.traitsTo
// is enforced here only for a model that publishes outputs, and a trait forwarded into an entry that
// is itself a model is not checked, because the records of the entries are read before forwarding.
// The build and EndpointsNamed refuse both.
func (r *Rule) Outputs(comp *oam.Component, lctx oam.LoweringContext) ([]oam.OutputDecl, error) {
	c, err := r.compiled()
	if err != nil {
		return nil, err
	}
	if len(c.outputs) == 0 {
		return nil, nil
	}
	exp, budget, err := r.render(comp, lctx)
	if err == nil {
		err = budget.checkDeadline()
	}
	if err != nil {
		if refused := failedCheck(err, comp.Name, lctx); refused != nil {
			return nil, refused
		}
		return nil, errors.Wrapf(err, "model: %s", r.m.Key())
	}
	decls, err := c.publish(exp)
	if err != nil {
		return nil, errors.Wrapf(err, "model: %s", r.m.Key())
	}
	return decls, nil
}

// EndpointsNamed (oam.NamedEndpointProvider) forwards the endpoints of the emitted components as
// the endpoints of the model's own component, so a connection can name a model component as its
// target (go-kure/launcher#1829). The query renders the model once, on the allocator it is given,
// and asks the transformer for the endpoints of each component the render emitted, as a consumer
// would ask that component: it is named as the build names it and the Naming hook reaches it. They
// are returned in spec.components order, a component that declares none adds none, and a model
// whose components declare none declares none. Two entries that declare an endpoint of one name fail
// the query, naming the component, both entries and the name, as one component's repeated name
// does.
func (r *Rule) EndpointsNamed(comp *oam.Component, lctx oam.LoweringContext) ([]netpol.Endpoint, error) {
	exp, budget, err := r.render(comp, lctx)
	if err == nil {
		err = budget.checkDeadline()
	}
	if err != nil {
		if refused := failedCheck(err, comp.Name, lctx); refused != nil {
			return nil, refused
		}
		return nil, errors.Wrapf(err, "model: %s", r.m.Key())
	}
	var eps []netpol.Endpoint
	declaredBy := map[string]string{} // endpoint name -> the entry that declares it, as "<id> (<component>)"
	for i := range exp.comps {
		emitted := exp.comps[i]
		emittedEps, err := r.t.ComponentEndpointsWithin(lctx, &emitted, lctx.NamingHook())
		if err == nil {
			// The limit of the build holds for the query of the components too.
			err = budget.checkDeadline()
		}
		if err != nil {
			if refused := failedCheck(err, comp.Name, lctx); refused != nil {
				return nil, refused
			}
			return nil, errors.Wrapf(err, "model: %s: spec.components entry %q", r.m.Key(), exp.ids[i])
		}
		who := fmt.Sprintf("%q (component %q)", exp.ids[i], emitted.Name)
		for _, e := range emittedEps {
			if e.Name == "" {
				continue
			}
			if first, dup := declaredBy[e.Name]; dup {
				return nil, errors.Errorf("model: %s: component %q: the spec.components entries %s and %s both declare an endpoint named %q",
					r.m.Key(), comp.Name, first, who, e.Name)
			}
			declaredBy[e.Name] = who
		}
		eps = append(eps, emittedEps...)
	}
	return eps, nil
}

// render expands one component of the model under the limits of the build lctx belongs to, and
// gives its traits to the emitted components (forwardTraits). It is the whole of a lowering but the check of
// the size and the emission to the consumer hook.
func (r *Rule) render(comp *oam.Component, lctx oam.LoweringContext) (*expansion, *buildBudget, error) {
	if err := r.needNamer(lctx); err != nil {
		return nil, nil, err
	}
	if len(r.m.Spec.TraitsTo) == 0 {
		if err := refuseTraits(comp, r.m.Key()); err != nil {
			return nil, nil, err
		}
	}
	exp, budget, err := r.renderFor(comp.Name, comp.Properties, selfOf(comp.Name, lctx.Application(), comp.SelectorLabels()), lctx)
	if err != nil {
		if len(r.m.Spec.TraitsTo) > 0 && errors.Is(err, errNothingEmitted) {
			return nil, nil, r.noTarget(comp.Name, 0)
		}
		return nil, nil, err
	}
	// Before forwardTraits: what it appends was written outside this model.
	r.scopeTraits(exp)
	if err := r.forwardTraits(comp, exp); err != nil {
		return nil, nil, err
	}
	return exp, budget, nil
}

// scopeTraits tells the traits the model wrote on its entries which model that
// is (oam.Trait.InModel, go-kure/launcher#2209), so that a peer by component in
// one names an entry of this model.
func (r *Rule) scopeTraits(exp *expansion) {
	entries := make(map[string][]string, len(r.m.Spec.Components))
	for _, c := range r.m.Spec.Components {
		entries[c.ID] = nil
	}
	for i, id := range exp.ids {
		entries[id] = append(entries[id], exp.comps[i].Name)
	}
	for i := range exp.comps {
		c := &exp.comps[i]
		for j, t := range c.Traits {
			c.Traits[j] = t.InModel(oam.ModelScope{Model: r.m.Key(), Entry: exp.ids[i], Component: c.Name, Entries: entries})
		}
	}
}

// needNamer refuses a lowering context that carries no name allocator.
func (r *Rule) needNamer(lctx oam.LoweringContext) error {
	if lctx.Namer == nil {
		return errors.Errorf("model: %s: no name allocator in the lowering context", r.m.Key())
	}
	return nil
}

// ModelScope is the Scope a lowering builds for m written with properties as the component named
// component, in the application named application, as TraitScope is for a trait: Inputs filled with
// the defaults at every depth, Self with its Selector nil (set it where the transform's domain is
// not the default) and Ctx nil. For a model that another model emits, the build takes the Selector
// from the component the document names, so set it to that component's labels. A caller of
// (*Compiled).ManifestInlines takes the scope of a model from here: a Scope built by hand is not
// filled, so a read of a declared field that the component did not write fails there. It validates
// nothing and resolves no class, and properties is not changed. properties holds what a
// decoded document holds, map[string]any and []any: a typed Go map or slice is not filled below.
func ModelScope(m *Model, properties map[string]any, component, application string) Scope {
	inputs, record := scopeInputs(m.Spec.Inputs, properties)
	return Scope{Inputs: inputs, Self: selfOf(component, application, nil), filled: record}
}

// selfOf is `self` in a model built for the component named name.
func selfOf(name, application string, selector map[string]string) Self {
	return Self{Name: name, Application: application, Selector: selector}
}

// scopeInputs is what the inputs of a build read: every declared input as props writes it, filled
// with the defaults at every depth (filled.value). An explicit null reads as absent (the authored
// path keeps the key, the emitted path deletes it), so it never overwrites a default. An input
// that is null has no entry. A settings group that is not required is there when nobody wrote it
// (filled.group). It also gives the record of the keys that hold a filled null. props is not
// changed. All inputs together are filled with at most maxResultElements values; past that
// the record says so and the scope is refused (filled.err).
func scopeInputs(schemas map[string]oam.PropertySchema, props map[string]any) (map[string]any, *filled) {
	inputs := make(map[string]any, len(schemas))
	record := &filled{left: maxResultElements}
	for k, v := range props {
		if !oam.IsNullValue(v) {
			inputs[k] = v
		}
	}
	for key, s := range schemas {
		v := record.value(s, props[key], false)
		if isSettingsGroup(s) {
			v = record.group(s, v)
		}
		if v != nil {
			inputs[key] = v
		}
	}
	return inputs, record
}

// renderFor is render for the element a document names: the component, or for a trait the
// component that carries it. name is what the components are named under, props the properties the
// inputs are read from, and self what `self` holds. The limits of the build, the component names and
// the queries are the same for both.
func (r *Rule) renderFor(name string, props map[string]any, self Self, lctx oam.LoweringContext) (*expansion, *buildBudget, error) {
	if err := r.needNamer(lctx); err != nil {
		return nil, nil, err
	}
	// The build's at every depth, and on a query the queried component's.
	self.Namespace = lctx.Namespace()
	// A class input holds an alias. Transform alone does not run the authored check, and an input
	// may fill a plain string, where nothing later would refuse a real class name.
	written := oam.PropertySchema{Type: oam.PropertyTypeObject, Properties: r.m.Spec.Inputs}
	if err := oam.CheckClassAliases(written, props, "properties"); err != nil {
		return nil, nil, errors.Wrapf(err, "model: %s", r.m.Key())
	}
	// Transform alone does not run the authored check either, and settings written into a
	// feature nobody switched would be left out of the build. A feature is an input itself,
	// never a group below one.
	if err := oam.CheckFeatureSwitches(r.m.Spec.Inputs, props, "properties"); err != nil {
		return nil, nil, errors.Wrapf(err, "model: %s", r.m.Key())
	}
	inputs, record := scopeInputs(r.m.Spec.Inputs, props)
	// The limits of the build are kept by the run, so every model of one Transform spends from
	// the same budget. The context stops a long comprehension at the deadline of the build, or
	// once the caller's context is done.
	budget := lctx.RunState(budgetKey{}, func() any { return newBuildBudget(lctx.ModelBuildTimeout()) }).(*buildBudget)
	caller := lctx.Cancellation()
	if budget.caller != nil {
		caller = budget.caller
	}
	ctx, cancel := context.WithTimeout(caller, max(budget.remaining(), time.Nanosecond))
	defer cancel()
	// The application is the name a Naming hook is asked in the build.
	sc := Scope{Inputs: inputs, Self: self, Ctx: ctx, caller: caller, budget: budget, filled: record}
	// The queries about the components share the run of the build, so a chain of models that each ask
	// about the next spends from the one budget.
	sc.queryOutputs = func(c *oam.Component, naming func(oam.NameRequest) (string, bool)) ([]oam.Output, error) {
		return r.t.ComponentOutputsWithin(lctx, c, naming)
	}
	componentName := func(id string) (string, error) { return lctx.Namer.Name(name, id, lctx.Origin) }
	// These are components this rule emits, so ComponentOutputsWithin leaves the role object
	// to the build (a kind component is never named by the hook for it) and gives the hook whole to
	// a component that is itself a rule.
	c, err := r.compiled()
	if err != nil {
		return nil, nil, err
	}
	exp, err := c.expand(r.t, sc, lctx.NamingHook(), componentName)
	if err != nil {
		// An evaluation the caller stopped reads as one past the deadline; say which it was.
		if stopped := caller.Err(); stopped != nil {
			return nil, nil, errors.Wrapf(stopped, "model: %s", r.m.Key())
		}
		if refused := failedCheck(err, name, lctx); refused != nil {
			return nil, nil, refused
		}
		return nil, nil, errors.Wrapf(err, "model: %s", r.m.Key())
	}
	return exp, budget, nil
}
