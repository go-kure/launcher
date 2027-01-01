package model

import (
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"

	"cel.dev/cel-go/cel"
	celast "cel.dev/cel-go/common/ast"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// componentRead is one read below `components.<id>` in a site: keys is the select chain after the
// id (`service`, `name` for `components.app.service.name`), and empty for a read of the entry
// itself. conditional is set for an entry that has a when.
type componentRead struct {
	componentID string
	keys        []string
	conditional bool
}

// text is the read as the document wrote it.
func (r componentRead) text() string {
	return strings.Join(append([]string{"components." + r.componentID}, r.keys...), ".")
}

// componentChain reads e as a chain of selects and literal-key indexes on an entry of
// spec.components: `components.db.key`, `components.db['key']` and the same below a record. The
// checker folds the qualified name of a declared variable into one identifier, so
// `components.db.key` is a select of `key` on the identifier `components.db`. A select that only
// tests presence is no read, and an index with a computed key is not part of a chain: it fails in
// CEL when the key is missing, so a read of its operand stops at the entry, which the check
// refuses.
func componentChain(e celast.Expr) (componentID string, keys []string, ok bool) {
	switch e.Kind() {
	case celast.IdentKind:
		// A leading dot names the global `components` even where a comprehension variable of that
		// name shadows it, so `.components.db` is the same read as `components.db`.
		if id := strings.TrimPrefix(e.AsIdent(), "."); strings.HasPrefix(id, "components.") {
			return strings.TrimPrefix(id, "components."), nil, true
		}
	case celast.SelectKind:
		sel := e.AsSelect()
		if sel.IsTestOnly() {
			return "", nil, false
		}
		if p, ks, ok := componentChain(sel.Operand()); ok {
			return p, append(ks, sel.FieldName()), true
		}
	case celast.CallKind:
		call := e.AsCall()
		if call.FunctionName() != "_[_]" || len(call.Args()) != 2 || call.Args()[1].Kind() != celast.LiteralKind {
			return "", nil, false
		}
		k, isString := call.Args()[1].AsLiteral().Value().(string)
		if !isString {
			return "", nil, false
		}
		if p, ks, ok := componentChain(call.Args()[0]); ok {
			return p, append(ks, k), true
		}
	case celast.UnspecifiedExprKind, celast.LiteralKind, celast.ListKind, celast.MapKind, celast.StructKind, celast.ComprehensionKind:
		// None of these is a select or an index on an entry.
	}
	return "", nil, false
}

// consumeChain marks e and the operands below it that componentChain walks, so that the read of a
// chain is recorded once, at its longest.
func consumeChain(e celast.Expr, seen map[int64]bool) {
	for {
		seen[e.ID()] = true
		switch e.Kind() {
		case celast.SelectKind:
			e = e.AsSelect().Operand()
		case celast.CallKind:
			args := e.AsCall().Args()
			if len(args) != 2 {
				return
			}
			e = args[0]
		default:
			return
		}
	}
}

// appendComponentReads adds each read below `components.<id>` in ast to reads, once, as the longest
// chain: `components.db.app_secret.name` is one read, and not also `components.db.app_secret`.
//
// A read of an entry in conds is marked conditional: the form scan proved that the component is
// emitted wherever the read is evaluated, so a scope that holds no outputs of it means the read is
// not reached.
func appendComponentReads(reads []componentRead, ast *cel.Ast, conds map[string]condComponent) []componentRead {
	seen := map[int64]bool{}
	celast.PreOrderVisit(ast.NativeRep().Expr(), celast.NewExprVisitor(func(e celast.Expr) {
		if seen[e.ID()] {
			return
		}
		if e.Kind() == celast.SelectKind && e.AsSelect().IsTestOnly() {
			consumeChain(e.AsSelect().Operand(), seen)
			return
		}
		componentID, keys, ok := componentChain(e)
		if !ok {
			return
		}
		consumeChain(e, seen)
		_, conditional := conds[componentID]
		r := componentRead{componentID: componentID, keys: keys, conditional: conditional}
		// Compared by segment: `components.db['a.b']` and `components.db.a.b` print alike and differ.
		for _, old := range reads {
			if old.componentID == r.componentID && slices.Equal(old.keys, r.keys) {
				return
			}
		}
		reads = append(reads, r)
	}))
	return reads
}

// recordNameField is the field of a record that a document reads: the name of the object.
const recordNameField = "name"

// isRecordNameRead tells whether ast is exactly one read of the name of a record: the name of
// a component's own object, `components.<id>.name`, or of one of its other outputs,
// `components.<id>.<key>.name`. The type of such a read is a string, though the checker types
// everything below an entry as dyn.
func isRecordNameRead(ast *cel.Ast) bool {
	return recordNameChain(ast.NativeRep().Expr())
}

// recordNameChain is isRecordNameRead on one expression.
func recordNameChain(e celast.Expr) bool {
	_, keys, ok := componentChain(e)
	return ok && (len(keys) == 1 || len(keys) == 2) && keys[len(keys)-1] == recordNameField
}

// isRecordText tells whether ast always gives a string because it is built only of record-name
// reads, string literals, `+` and `?:` over those: `components.a.name + components.b.name` and
// `c ? components.a.name : 'x'`. The checker types both as dyn, since it types a read of an entry
// as dyn, and a hole of text refuses dyn.
func isRecordText(ast *cel.Ast) bool {
	return recordText(ast.NativeRep().Expr())
}

func recordText(e celast.Expr) bool {
	if recordNameChain(e) {
		return true
	}
	switch e.Kind() {
	case celast.LiteralKind:
		_, isString := e.AsLiteral().Value().(string)
		return isString
	case celast.CallKind:
		call := e.AsCall()
		args := call.Args()
		switch call.FunctionName() {
		case "_+_":
			return len(args) == 2 && recordText(args[0]) && recordText(args[1])
		case "_?_:_":
			return len(args) == 3 && recordText(args[1]) && recordText(args[2])
		}
	case celast.UnspecifiedExprKind, celast.IdentKind, celast.SelectKind, celast.ListKind, celast.MapKind, celast.StructKind, celast.ComprehensionKind:
		// None of these is a string built from record names.
	}
	return false
}

// checkComponentReads refuses a read that is not the name of a record the component declares, and
// names the site, the read and what the component declares. CEL's own failure for a missing map key
// names none of the entry, and a read that gave an empty string would put a wrong object name into
// a document. The bound outputs of an entry are `name` (the component's own object) and one record,
// `{name}`, under the key of each other output.
func (s *site) checkComponentReads(path string, components map[string]map[string]any) error {
	for _, r := range s.reads {
		bound, ok := components[r.componentID]
		if !ok && r.conditional {
			// The form scan allowed the read only where the entry's when holds, so the component
			// was skipped and the branch that reads it is not evaluated.
			continue
		}
		if !ok {
			return errors.Errorf("model: evaluate %s: %s: the scope holds no outputs of spec.components entry %q", path, r.text(), r.componentID)
		}
		if len(r.keys) == 0 {
			return errors.Errorf("model: evaluate %s: components.%s: a component is read through its outputs, as components.%s.%s for its own object or components.%s.<key>.%s for another output (it declares: %s)",
				path, r.componentID, r.componentID, recordNameField, r.componentID, recordNameField, declaredFields(bound))
		}
		cur, owner := bound, "spec.components entry "+strconv.Quote(r.componentID)
		for i, k := range r.keys {
			v, ok := cur[k]
			if !ok {
				return errors.Errorf("model: evaluate %s: %s: %s declares no output %q (it declares: %s)", path, r.text(), owner, k, declaredFields(cur))
			}
			here := strings.Join(append([]string{"components." + r.componentID}, r.keys[:i+1]...), ".")
			switch x := v.(type) {
			case string:
				if i != len(r.keys)-1 {
					return errors.Errorf("model: evaluate %s: %s: %s is a name, which has no field %q", path, r.text(), here, r.keys[i+1])
				}
			case map[string]any:
				if i == len(r.keys)-1 {
					return errors.Errorf("model: evaluate %s: %s: %s is the record of an output: read its name, as %s.%s", path, r.text(), here, here, recordNameField)
				}
				cur, owner = x, "output "+strconv.Quote(k)+" of spec.components entry "+strconv.Quote(r.componentID)
			default:
				// A read of a name is typed as a string (isRecordText). A scope that binds
				// anything else makes that type false: `components.a.name + components.b.name`
				// would add numbers, join lists or fail, and give no text.
				return errors.Errorf("model: evaluate %s: %s: %s is a %T, and the output of a component is a name (a string) or a record", path, r.text(), here, v)
			}
		}
	}
	return nil
}

// declaredFields lists the keys of a bound map, sorted.
func declaredFields(m map[string]any) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return strings.Join(keys, ", ")
}

// Expand evaluates the model in document order into the components spec.components emits, and binds
// `components.<id>` as it goes: after an entry that has no forEach is built, the
// Transformer is asked for its outputs (Transformer.ComponentOutputsNamed, with naming as the
// consumer's Naming hook) and each is bound as a record, `components.<id>.name` for the component's
// own object and `components.<id>.<key>.name` for another output, whose `name` is what a later entry
// reads. An entry whose when is false is not built, so it is not asked and binds nothing. An entry
// reads only an earlier entry with no forEach, and one with a when only where the when holds
// (Compile refuses any other read), and only a record the component declares (Expand refuses it,
// naming the site, the entry and the key).
//
// The locals are evaluated first, from sc.Inputs and sc.Self. sc.Locals, sc.Loop and sc.Components
// are not read. An entry whose when is false emits nothing. An entry with forEach emits one
// component for each element, and an entry without a name takes its id. tr must declare the
// type identities of the entries (registry.DeclareTypes for the built-in types): a type that
// does not resolve declares no output, so a read of it fails as an undeclared key.
//
// componentName turns the name of a component (its evaluated name, or the entry's id) into the
// name the component takes. A lowering rule passes the allocator here, so that a collision fails
// the build and the name a later entry reads is the one the build uses. A nil componentName keeps
// the name as it is. More than MaxComponents components and carrier traits together fail with
// ErrLimit, counted after when and forEach.
//
// It does not run the transform and does not resolve the traits' classes: the
// components are the input of a later step. A failure returns no component.
func (c *Compiled) Expand(tr *oam.Transformer, sc Scope, naming func(oam.NameRequest) (string, bool), componentName func(string) (string, error)) ([]oam.Component, error) {
	exp, err := c.expand(tr, sc, naming, componentName)
	if err != nil {
		return nil, err
	}
	return exp.comps, nil
}

// expansion is what one expand gives: the components, the id of the entry that gave each, and
// for each entry that is read, the name of its component with the outputs the Transformer
// answered for it (published), and what a document reads of them (components).
type expansion struct {
	comps []oam.Component
	// traits are the carrier traits a trait document asked for, in document order.
	traits []oam.Trait
	ids    []string
	// ownTraits is the number of traits the model wrote on each component, set where the traits
	// of the model's own component were forwarded to them (Rule.forwardTraits), else nil.
	ownTraits  []int
	components map[string]map[string]any
	published  map[string]publishedComponent
}

// publishedComponent is the component an entry gave and the outputs it publishes.
type publishedComponent struct {
	component string
	outs      []oam.Output
}

// stopped is the error of the caller's context, nil while the caller has not
// stopped or where there is none.
func (sc Scope) stopped() error {
	if sc.caller == nil {
		return nil
	}
	return sc.caller.Err()
}

// expand is Expand that also returns, for each component, the id of the entry that gave it.
func (c *Compiled) expand(tr *oam.Transformer, sc Scope, naming func(oam.NameRequest) (string, bool), componentName func(string) (string, error)) (*expansion, error) {
	sc.Locals = make(map[string]any, len(c.locals))
	sc.Components = map[string]map[string]any{}
	sc.published = map[string]publishedComponent{}
	sc.Loop = nil
	if err := sc.filled.err(); err != nil {
		return nil, err
	}
	sc.filled = sc.filled.clone()
	// A local that fails does not hide the checks: it may fail for the very reason a check
	// states. The checks then run over the locals computed so far. A limit of the build ends
	// the run at once.
	var localErr error
	computeLocal := func(i int) error {
		val, _, err := c.eval("spec.locals["+strconv.Itoa(i)+"].expr", sc, true)
		if err == nil {
			sc.Locals[c.locals[i].Name] = val
		}
		return err
	}
	for _, i := range c.order.early {
		err := computeLocal(i)
		if isBuildLimit(err) {
			return nil, err
		}
		if err != nil {
			localErr = err
			break
		}
	}
	if !sc.ignoreWhen {
		if err := c.runChecks(sc, localErr); err != nil {
			return nil, err
		}
	}
	if localErr != nil {
		return nil, localErr
	}
	exp := &expansion{components: sc.Components, published: sc.published}
	for _, step := range c.order.rest {
		if step.local {
			if err := computeLocal(step.index); err != nil {
				return nil, err
			}
			continue
		}
		p := c.components[step.index]
		base := "spec.components[" + strconv.Itoa(step.index) + "]"
		out, err := c.expandComponent(tr, base, p, sc, naming, componentName, len(exp.comps))
		if err != nil {
			// A model asked about renders under the inner name, and its checks may fail there.
			// A package's self.name is the application, which is no component to name.
			if c.pkg == nil {
				// failedCheck renames the error, so it is not asked for a package
				if refused := failedCheck(err, sc.Self.Name, oam.LoweringContext{}); refused != nil {
					return nil, refused
				}
			}
			return nil, err
		}
		exp.comps = append(exp.comps, out...)
		for range out {
			exp.ids = append(exp.ids, p.ID)
		}
	}
	// The carrier traits of a trait document come after the components, so they read the outputs
	// of the entries that have them.
	for i, ct := range c.carriers {
		base := "spec.carrierTraits[" + strconv.Itoa(i) + "]"
		t, err := c.buildCarrierTrait(base, ct, sc, len(exp.comps)+len(exp.traits))
		if err != nil {
			return nil, err
		}
		if t != nil {
			exp.traits = append(exp.traits, *t)
		}
	}
	if len(exp.comps) == 0 && len(exp.traits) == 0 {
		if len(c.carriers) > 0 {
			return nil, errors.Errorf("%w: spec.components: no entry emitted a component and no carrier trait was asked for", ErrInvalid)
		}
		return nil, errNothingEmitted
	}
	return exp, nil
}

// errNothingEmitted is the refusal of an expansion that gives nothing. A model with a traitsTo
// says it in the terms of that list (Rule.render). There it can only be this model's own: a
// query renders a model only when it publishes outputs, and that one emits the entry it publishes.
var errNothingEmitted = errors.Errorf("%w: spec.components: no entry emitted a component", ErrInvalid)

// buildCarrierTrait evaluates one carrier trait in sc: nil when its when is false, else the
// trait to put on the carrier. have is the number of components and traits already given: a
// carrier trait counts as one component against MaxComponents and the budget of the build.
func (c *Compiled) buildCarrierTrait(base string, ct CarrierTrait, sc Scope, have int) (*oam.Trait, error) {
	if ct.When != "" && !sc.ignoreWhen {
		on, _, err := c.Eval(base+".when", sc)
		if err != nil {
			return nil, err
		}
		// A null reads as false, as the when of an entry does.
		if b, _ := on.(bool); !b {
			return nil, nil
		}
	}
	if have+1 > MaxComponents {
		return nil, errors.Errorf("%w: %s gives more than %d components and carrier traits in one render", ErrLimit, base, MaxComponents)
	}
	if err := sc.budget.chargeComponents(1); err != nil {
		return nil, errors.Wrapf(err, "model: %s", base)
	}
	props, err := c.evalMap(base+".properties", ct.Properties, sc)
	if err != nil {
		return nil, err
	}
	return &oam.Trait{Type: ct.Type, Properties: props}, nil
}

// publish answers the outputs of the model after an expansion: each is the record of a component,
// forwarded under the key of the output, with the kind and the name the Transformer answered
// for that component. A read of a key the component does not declare is refused, naming the
// output, the entry and what the component declares (checkComponentReads).
func (c *Compiled) publish(exp *expansion) ([]oam.OutputDecl, error) {
	decls := make([]oam.OutputDecl, 0, len(c.outputs))
	for _, o := range c.outputs {
		path := "spec.outputs." + o.key
		read := &site{reads: []componentRead{{componentID: o.componentID, keys: o.keys}}}
		if err := read.checkComponentReads(path, exp.components); err != nil {
			return nil, err
		}
		p := exp.published[o.componentID]
		for _, out := range p.outs {
			if out.Key == o.field {
				decls = append(decls, oam.OutputDecl{Key: o.key, Kind: out.Kind, Name: out.Name, ForwardOf: p.component, ForwardKey: o.field})
				break
			}
		}
	}
	return decls, nil
}

// expandComponent builds the components of one entry and, for an entry that is read, binds its
// outputs in sc.Components. have is the number of components the earlier entries gave.
func (c *Compiled) expandComponent(tr *oam.Transformer, base string, p Component, sc Scope, naming func(oam.NameRequest) (string, bool), componentName func(string) (string, error), have int) ([]oam.Component, error) {
	// What the when and the forEach of the entry read, for the record.
	var reads []ConditionRead
	var into *[]ConditionRead
	if sc.decided != nil {
		into = &reads
	}
	// gaveNone records an entry that gives no component.
	gaveNone := func() {
		if sc.decided != nil {
			sc.decided.Components = append(sc.decided.Components, DecidedComponent{ID: p.ID, Reads: reads})
		}
	}
	if p.When != "" && !sc.ignoreWhen {
		on, err := c.decide(base+".when", sc, false, into)
		if err != nil {
			return nil, err
		}
		if b, _ := on.(bool); !b {
			gaveNone()
			return nil, nil
		}
	}
	instances := []any{nil}
	if p.ForEach != nil {
		in, err := c.decide(base+".forEach.in", sc, true, into)
		if err != nil {
			return nil, err
		}
		list, _ := in.([]any)
		instances = list
	}
	if have+len(instances) > MaxComponents {
		return nil, errors.Errorf("%w: %s gives more than %d components and carrier traits in one render", ErrLimit, base, MaxComponents)
	}
	if err := sc.budget.chargeComponents(len(instances)); err != nil {
		return nil, errors.Wrapf(err, "model: %s", base)
	}
	query := sc.queryOutputs
	if query == nil {
		query = func(c *oam.Component, n func(oam.NameRequest) (string, bool)) ([]oam.Output, error) {
			placed := c.WithNamespace(sc.Self.Namespace)
			return tr.ComponentOutputsNamed(sc.Self.Application, &placed, n)
		}
	}
	// Once the caller stopped, from a callback of this expansion too, no further
	// output query starts.
	ask := func(comp *oam.Component) ([]oam.Output, error) {
		if err := sc.stopped(); err != nil {
			return nil, err
		}
		outs, err := query(comp, naming)
		if err != nil {
			if c.pkg != nil && sc.stopped() == nil {
				if at, checked := checkedProperties(tr, comp, err); checked != nil {
					if len(p.Properties) == 0 {
						at = ""
					}
					return nil, c.atPath(base+".properties"+at, checked)
				}
			}
			return nil, c.atPath(base, errors.Wrapf(err, "model: %s: spec.components entry %q", base, p.ID))
		}
		return outs, nil
	}
	rename := func(comp *oam.Component) error {
		if componentName == nil {
			return nil
		}
		if err := sc.stopped(); err != nil {
			return err
		}
		name, err := componentName(comp.Name)
		if err != nil {
			at := base
			if p.Name != "" {
				at += ".name"
			}
			return c.atPath(at, errors.Wrapf(err, "model: %s: spec.components entry %q", base, p.ID))
		}
		comp.Name = name
		return nil
	}
	var comps []oam.Component
	for _, el := range instances {
		if err := sc.stopped(); err != nil {
			return nil, err
		}
		is := sc
		is.Loop = el
		// The traits of a package's entry may read its outputs, so it is named and
		// asked for them before it has traits. Only such an entry is: any other is
		// named once it is built, so a trait that fails asks for no name.
		var early []oam.Output
		var beforeTraits func(*oam.Component) error
		if c.order.ownReads[p.ID] {
			beforeTraits = func(comp *oam.Component) error {
				if err := rename(comp); err != nil {
					return err
				}
				var err error
				early, err = ask(comp)
				sc.Components[p.ID] = boundOutputs(early)
				return err
			}
		}
		var traits []DecidedTrait
		if sc.decided != nil {
			is.decidedTraits = &traits
		}
		comp, err := c.buildComponent(base, p, is, beforeTraits)
		if err != nil {
			return nil, err
		}
		if beforeTraits == nil {
			if err := rename(&comp); err != nil {
				return nil, err
			}
		}
		if p.ForEach == nil {
			outs, err := ask(&comp)
			if err != nil {
				return nil, err
			}
			// What the traits read has to hold for the component that has them. No
			// output is named: a key can be made of a property's value.
			if beforeTraits != nil && !sameOutputs(early, outs) {
				return nil, errors.Errorf("%w: %s: spec.components entry %q: its traits read its own outputs, and they change its outputs", ErrInvalid, base, p.ID)
			}
			sc.Components[p.ID] = boundOutputs(outs)
			sc.published[p.ID] = publishedComponent{component: comp.Name, outs: outs}
		}
		comps = append(comps, comp)
		if sc.decided != nil {
			sc.decided.Components = append(sc.decided.Components, DecidedComponent{ID: p.ID, Name: comp.Name, Reads: reads, Traits: traits})
		}
	}
	if len(comps) == 0 {
		gaveNone()
	}
	return comps, nil
}

// refusedProperty is the property check's refusal of a component whose output query
// failed: its text is the check's, and errors.Is and errors.As find both errors.
type refusedProperty struct{ checked, asked error }

func (e *refusedProperty) Error() string   { return e.checked.Error() }
func (e *refusedProperty) Unwrap() []error { return []error{e.checked, e.asked} }

// checkedProperties holds comp, without its traits, to its property schema after its
// output query failed with asked. A component words its own refusal in plain text, which
// names no field; where the check refuses a property too, checkedProperties returns that
// refusal and its path below the properties, so the caller can name its line. Else the
// error it returns is nil. comp is not written to.
func checkedProperties(tr *oam.Transformer, comp *oam.Component, asked error) (string, error) {
	bare := *comp
	bare.Traits = nil
	_, err := tr.ValidateAuthoredProperties(&oam.Application{Spec: oam.ApplicationSpec{Components: []oam.Component{bare}}})
	var pe *oam.PropertyError
	if !errors.As(err, &pe) || pe.Position != "component" {
		return "", nil
	}
	at := ""
	if pe.Field != "" {
		at = "." + pe.Field
	}
	return at, &refusedProperty{checked: err, asked: asked}
}

// boundOutputs is what a document reads of the outputs of a component. The component's own
// object is its `name`, and every other output is a record under its key. The Go API keeps the
// whole Output, and a document reads the name.
func boundOutputs(outs []oam.Output) map[string]any {
	bound := make(map[string]any, len(outs))
	for _, o := range outs {
		if o.Key == oam.ObjectOutputKey {
			bound[recordNameField] = o.Name
			continue
		}
		bound[o.Key] = map[string]any{recordNameField: o.Name}
	}
	return bound
}

// sameOutputs tells whether a and b hold the same outputs, in any order.
func sameOutputs(a, b []oam.Output) bool {
	set := func(outs []oam.Output) map[oam.Output]bool {
		m := make(map[oam.Output]bool, len(outs))
		for _, o := range outs {
			m[o] = true
		}
		return m
	}
	return maps.Equal(set(a), set(b))
}

// buildComponent evaluates the name, the properties, the traits and the annotations of mc in sc.
// Where beforeTraits is given, it is called on the component with its annotations and before its
// traits.
func (c *Compiled) buildComponent(base string, mc Component, sc Scope, beforeTraits func(*oam.Component) error) (oam.Component, error) {
	comp := oam.Component{Name: mc.ID, Type: mc.Type}
	if c.pkg != nil {
		comp.Name = sc.Self.Name + "-" + mc.ID
	}
	if mc.Name != "" {
		name, _, err := c.Eval(base+".name", sc)
		if err != nil {
			return comp, err
		}
		s, ok := name.(string)
		if !ok {
			return comp, c.atPath(base+".name", errors.Errorf("%w: %s.name: must give a string, got %T", ErrInvalid, base, name))
		}
		comp.Name = s
	}
	props, err := c.evalMap(base+".properties", mc.Properties, sc)
	if err != nil {
		return comp, err
	}
	comp.Properties = props
	annotate := func() error {
		if len(mc.Annotations) == 0 {
			return nil
		}
		comp.Annotations = make(map[string]string, len(mc.Annotations))
		for k := range mc.Annotations {
			val, _, err := c.Eval(base+".annotations."+k, sc)
			if err != nil {
				return err
			}
			s, ok := val.(string)
			if !ok {
				return errors.Errorf("%w: %s.annotations.%s: must give a string, got %T", ErrInvalid, base, k, val)
			}
			comp.Annotations[k] = s
		}
		return nil
	}
	if beforeTraits != nil {
		if err := annotate(); err != nil {
			return comp, err
		}
		if err := beforeTraits(&comp); err != nil {
			return comp, err
		}
	}
	for j, t := range mc.Traits {
		tbase := base + ".traits[" + strconv.Itoa(j) + "]"
		if t.When != "" {
			var reads []ConditionRead
			var into *[]ConditionRead
			if sc.decidedTraits != nil {
				into = &reads
			}
			on, err := c.decide(tbase+".when", sc, false, into)
			if err != nil {
				return comp, err
			}
			// A null reads as false, as the when of an entry does.
			added, _ := on.(bool)
			if sc.decidedTraits != nil {
				*sc.decidedTraits = append(*sc.decidedTraits, DecidedTrait{Type: t.Type, Nth: nthTrait(mc.Traits, j), When: t.When, Added: added, Reads: reads})
			}
			if !added {
				continue
			}
		}
		tp, err := c.evalMap(tbase+".properties", t.Properties, sc)
		if err != nil {
			return comp, err
		}
		comp.Traits = append(comp.Traits, oam.Trait{Type: t.Type, Properties: tp})
	}
	if beforeTraits == nil {
		if err := annotate(); err != nil {
			return comp, err
		}
	}
	return comp, nil
}

// evalMap evaluates every string below m, at the site path the compile gave it.
func (c *Compiled) evalMap(path string, m map[string]any, sc Scope) (map[string]any, error) {
	out := make(map[string]any, len(m))
	for k, v := range m {
		r, err := c.evalTree(path+"."+k, v, sc)
		if err != nil {
			return nil, err
		}
		out[k] = r
	}
	return out, nil
}

// evalTree is walk of eval.go for a value: a string is its site, a map or a list is its
// elements, and any other value is itself.
func (c *Compiled) evalTree(path string, v any, sc Scope) (any, error) {
	switch x := v.(type) {
	case string:
		r, _, err := c.Eval(path, sc)
		return r, err
	case map[string]any:
		return c.evalMap(path, x, sc)
	case map[any]any:
		m := make(map[string]any, len(x))
		for k, e := range x {
			m[keyText(k)] = e
		}
		return c.evalMap(path, m, sc)
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			r, err := c.evalTree(path+"["+strconv.Itoa(i)+"]", e, sc)
			if err != nil {
				return nil, err
			}
			out[i] = r
		}
		return out, nil
	}
	return v, nil
}
