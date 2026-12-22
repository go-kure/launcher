package model

import (
	"slices"
	"sort"
	"strconv"
	"strings"

	"cel.dev/cel-go/cel"
	celast "cel.dev/cel-go/common/ast"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// partRead is one read below `parts.<part>` in a site: keys is the select chain after the
// part id (`service`, `name` for `parts.app.service.name`), and empty for a read of the part
// itself. conditional is set for a part that has a when.
type partRead struct {
	part        string
	keys        []string
	conditional bool
}

// text is the read as the document wrote it.
func (r partRead) text() string {
	return strings.Join(append([]string{"parts." + r.part}, r.keys...), ".")
}

// partChain reads e as a chain of selects and literal-key indexes on a part: `parts.db.key`,
// `parts.db['key']` and the same below a record. The checker folds the qualified name of a
// declared variable into one identifier, so `parts.db.key` is a select of `key` on the
// identifier `parts.db`. A select that only tests presence is no read, and an index with a
// computed key is not part of a chain: it fails in CEL when the key is missing, so a read of
// its operand stops at the part, which the check refuses.
func partChain(e celast.Expr) (part string, keys []string, ok bool) {
	switch e.Kind() {
	case celast.IdentKind:
		// A leading dot names the global `parts` even where a comprehension variable of that
		// name shadows it, so `.parts.db` is the same read as `parts.db`.
		if id := strings.TrimPrefix(e.AsIdent(), "."); strings.HasPrefix(id, "parts.") {
			return strings.TrimPrefix(id, "parts."), nil, true
		}
	case celast.SelectKind:
		sel := e.AsSelect()
		if sel.IsTestOnly() {
			return "", nil, false
		}
		if p, ks, ok := partChain(sel.Operand()); ok {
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
		if p, ks, ok := partChain(call.Args()[0]); ok {
			return p, append(ks, k), true
		}
	case celast.UnspecifiedExprKind, celast.LiteralKind, celast.ListKind, celast.MapKind, celast.StructKind, celast.ComprehensionKind:
		// None of these is a select or an index on a part.
	}
	return "", nil, false
}

// consumeChain marks e and the operands below it that partChain walks, so that the read of a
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

// appendPartReads adds each read below `parts.<part>` in ast to reads, once, as the longest
// chain: `parts.db.app_secret.name` is one read, and not also `parts.db.app_secret`.
//
// A read of a part in conds is marked conditional: the form scan proved that the part is emitted
// wherever the read is evaluated, so a scope that holds no outputs of it means the read is not reached.
func appendPartReads(reads []partRead, ast *cel.Ast, conds map[string]condPart) []partRead {
	seen := map[int64]bool{}
	celast.PreOrderVisit(ast.NativeRep().Expr(), celast.NewExprVisitor(func(e celast.Expr) {
		if seen[e.ID()] {
			return
		}
		if e.Kind() == celast.SelectKind && e.AsSelect().IsTestOnly() {
			consumeChain(e.AsSelect().Operand(), seen)
			return
		}
		part, keys, ok := partChain(e)
		if !ok {
			return
		}
		consumeChain(e, seen)
		_, conditional := conds[part]
		r := partRead{part: part, keys: keys, conditional: conditional}
		// Compared by segment: `parts.db['a.b']` and `parts.db.a.b` print alike and differ.
		for _, old := range reads {
			if old.part == r.part && slices.Equal(old.keys, r.keys) {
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
// a part's own object, `parts.<part>.name`, or of one of its other outputs,
// `parts.<part>.<key>.name`. The type of such a read is a string, though the checker types
// everything below a part as dyn.
func isRecordNameRead(ast *cel.Ast) bool {
	return recordNameChain(ast.NativeRep().Expr())
}

// recordNameChain is isRecordNameRead on one expression.
func recordNameChain(e celast.Expr) bool {
	_, keys, ok := partChain(e)
	return ok && (len(keys) == 1 || len(keys) == 2) && keys[len(keys)-1] == recordNameField
}

// isRecordText tells whether ast always gives a string because it is built only of record-name
// reads, string literals, `+` and `?:` over those: `parts.a.name + parts.b.name` and
// `c ? parts.a.name : 'x'`. The checker types both as dyn, since it types a read of a part as dyn,
// and a hole of text refuses dyn.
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

// checkPartReads refuses a read that is not the name of a record the part declares, and names
// the site, the read and what the part declares. CEL's own failure for a missing map key names
// none of the part, and a read that gave an empty string would put a wrong object name into
// a document. The part's bound outputs are `name` (the part's own object) and one record,
// `{name}`, under the key of each other output.
func (s *site) checkPartReads(path string, parts map[string]map[string]any) error {
	for _, r := range s.reads {
		bound, ok := parts[r.part]
		if !ok && r.conditional {
			// The form scan allowed the read only where the part's when holds, so the part was
			// skipped and the branch that reads it is not evaluated.
			continue
		}
		if !ok {
			return errors.Errorf("model: evaluate %s: %s: the scope holds no outputs of part %q", path, r.text(), r.part)
		}
		if len(r.keys) == 0 {
			return errors.Errorf("model: evaluate %s: parts.%s: a part is read through its outputs, as parts.%s.%s for its own object or parts.%s.<key>.%s for another output (it declares: %s)",
				path, r.part, r.part, recordNameField, r.part, recordNameField, declaredFields(bound))
		}
		cur, owner := bound, "part "+strconv.Quote(r.part)
		for i, k := range r.keys {
			v, ok := cur[k]
			if !ok {
				return errors.Errorf("model: evaluate %s: %s: %s declares no output %q (it declares: %s)", path, r.text(), owner, k, declaredFields(cur))
			}
			here := strings.Join(append([]string{"parts." + r.part}, r.keys[:i+1]...), ".")
			switch x := v.(type) {
			case string:
				if i != len(r.keys)-1 {
					return errors.Errorf("model: evaluate %s: %s: %s is a name, which has no field %q", path, r.text(), here, r.keys[i+1])
				}
			case map[string]any:
				if i == len(r.keys)-1 {
					return errors.Errorf("model: evaluate %s: %s: %s is the record of an output: read its name, as %s.%s", path, r.text(), here, here, recordNameField)
				}
				cur, owner = x, "output "+strconv.Quote(k)+" of part "+strconv.Quote(r.part)
			default:
				// A read of a name is typed as a string (isRecordText). A scope that binds
				// anything else makes that type false: `parts.a.name + parts.b.name` would add
				// numbers, join lists or fail, and give no text.
				return errors.Errorf("model: evaluate %s: %s: %s is a %T, and the output of a part is a name (a string) or a record", path, r.text(), here, v)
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

// Expand evaluates the model in document order into the components its parts emit, and binds
// `parts.<part>` as it goes: after a part that has no forEach is built, the
// Transformer is asked for its outputs (Transformer.ComponentOutputsNamed, with naming as the
// consumer's Naming hook) and each is bound as a record, `parts.<part>.name` for the part's own
// object and `parts.<part>.<key>.name` for another output, whose `name` is what a later part
// reads. A part whose when is false is not built, so it is not asked and binds nothing. A part
// reads only an earlier part with no forEach, and one with a when only where the when holds
// (Compile refuses any other read), and only a record the part declares (Expand refuses it,
// naming the site, the part and the key).
//
// The values are evaluated first, from sc.Inputs and sc.Self. sc.Values, sc.Loop and sc.Parts
// are not read. A part whose when is false emits nothing. A part with forEach emits one
// component for each element, and a part without a name takes its id. tr must declare the
// type identities of the parts (registry.DeclareTypes for the built-in types): a part type that
// does not resolve declares no output, so a read of it fails as an undeclared key.
//
// partName turns the name of a part (its evaluated name, or its id) into the name of the
// component. A lowering rule passes the allocator here, so that a collision fails the build and
// the name a later part reads is the one the build uses. A nil partName keeps the name as it is.
// More than MaxParts components fail with ErrLimit, counted after when and forEach.
//
// It does not run the transform and does not check the traits against a capability: the
// components are the input of a later step. A failure returns no component.
func (c *Compiled) Expand(tr *oam.Transformer, sc Scope, naming func(oam.NameRequest) (string, bool), partName func(string) (string, error)) ([]oam.Component, error) {
	exp, err := c.expand(tr, sc, naming, partName)
	if err != nil {
		return nil, err
	}
	return exp.comps, nil
}

// expansion is what one expand gives: the components, the id of the part that gave each, and
// for each part that is read, the name of its component with the outputs the Transformer
// answered for it (published), and what a document reads of them (parts).
type expansion struct {
	comps []oam.Component
	// traits are the carrier traits a trait document asked for, in document order.
	traits []oam.Trait
	ids    []string
	// ownTraits is the number of traits the model wrote on each component, set where the traits
	// of the model's own component were forwarded to them (Rule.forwardTraits), else nil.
	ownTraits []int
	parts     map[string]map[string]any
	published map[string]publishedPart
}

// publishedPart is the component a part gave and the outputs it publishes.
type publishedPart struct {
	component string
	outs      []oam.Output
}

// expand is Expand that also returns, for each component, the id of the part that gave it.
func (c *Compiled) expand(tr *oam.Transformer, sc Scope, naming func(oam.NameRequest) (string, bool), partName func(string) (string, error)) (*expansion, error) {
	sc.Values = make(map[string]any, len(c.values))
	sc.Parts = map[string]map[string]any{}
	sc.published = map[string]publishedPart{}
	sc.Loop = nil
	for i, v := range c.values {
		val, _, err := c.Eval("spec.values["+strconv.Itoa(i)+"].expr", sc)
		if err != nil {
			return nil, err
		}
		sc.Values[v.Name] = val
	}
	exp := &expansion{parts: sc.Parts, published: sc.published}
	for i, p := range c.parts {
		base := "spec.parts[" + strconv.Itoa(i) + "]"
		out, err := c.expandPart(tr, base, p, sc, naming, partName, len(exp.comps))
		if err != nil {
			return nil, err
		}
		exp.comps = append(exp.comps, out...)
		for range out {
			exp.ids = append(exp.ids, p.ID)
		}
	}
	// The carrier traits of a trait document come after the parts, so they read the outputs of
	// the parts that have them.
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
			return nil, errors.Errorf("%w: spec.parts: no part emitted a component and no carrier trait was asked for", ErrInvalid)
		}
		return nil, errNothingEmitted
	}
	return exp, nil
}

// errNothingEmitted is the refusal of an expansion that gives nothing. A model with a traitsTo
// says it in the terms of that list (Rule.render). There it can only be this model's own: a
// query renders a model only when it publishes outputs, and that one emits the part it publishes.
var errNothingEmitted = errors.Errorf("%w: spec.parts: no part emitted a component", ErrInvalid)

// buildCarrierTrait evaluates one carrier trait in sc: nil when its when is false, else the
// trait to put on the carrier. have is the number of components and traits already given: a
// carrier trait counts as one part against MaxParts and the budget of the build.
func (c *Compiled) buildCarrierTrait(base string, ct CarrierTrait, sc Scope, have int) (*oam.Trait, error) {
	if ct.When != "" && !sc.ignoreWhen {
		on, _, err := c.Eval(base+".when", sc)
		if err != nil {
			return nil, err
		}
		// A null reads as false, as the when of a part does.
		if b, _ := on.(bool); !b {
			return nil, nil
		}
	}
	if have+1 > MaxParts {
		return nil, errors.Errorf("%w: %s gives more than %d parts in one render", ErrLimit, base, MaxParts)
	}
	if err := sc.budget.chargeParts(1); err != nil {
		return nil, errors.Wrapf(err, "model: %s", base)
	}
	props, err := c.evalMap(base+".properties", ct.Properties, sc)
	if err != nil {
		return nil, err
	}
	return &oam.Trait{Type: ct.Type, Properties: props}, nil
}

// publish answers the outputs of the model after an expansion: each is the record of a part,
// forwarded under the key of the output, with the kind and the name the Transformer answered
// for that part. A read of a key the part does not declare is refused, naming the output, the
// part and what the part declares (checkPartReads).
func (c *Compiled) publish(exp *expansion) ([]oam.OutputDecl, error) {
	decls := make([]oam.OutputDecl, 0, len(c.outputs))
	for _, o := range c.outputs {
		path := "spec.outputs." + o.key
		read := &site{reads: []partRead{{part: o.part, keys: o.keys}}}
		if err := read.checkPartReads(path, exp.parts); err != nil {
			return nil, err
		}
		p := exp.published[o.part]
		for _, out := range p.outs {
			if out.Key == o.field {
				decls = append(decls, oam.OutputDecl{Key: o.key, Kind: out.Kind, Name: out.Name, ForwardOf: p.component, ForwardKey: o.field})
				break
			}
		}
	}
	return decls, nil
}

// expandPart builds the components of one part and, for a part that is read, binds its outputs
// in sc.Parts. have is the number of components the earlier parts gave.
func (c *Compiled) expandPart(tr *oam.Transformer, base string, p Part, sc Scope, naming func(oam.NameRequest) (string, bool), partName func(string) (string, error), have int) ([]oam.Component, error) {
	if p.When != "" && !sc.ignoreWhen {
		on, _, err := c.Eval(base+".when", sc)
		if err != nil {
			return nil, err
		}
		if b, _ := on.(bool); !b {
			return nil, nil
		}
	}
	instances := []any{nil}
	if p.ForEach != nil {
		in, _, err := c.Eval(base+".forEach.in", sc)
		if err != nil {
			return nil, err
		}
		list, _ := in.([]any)
		instances = list
	}
	if have+len(instances) > MaxParts {
		return nil, errors.Errorf("%w: %s gives more than %d parts in one render", ErrLimit, base, MaxParts)
	}
	if err := sc.budget.chargeParts(len(instances)); err != nil {
		return nil, errors.Wrapf(err, "model: %s", base)
	}
	var comps []oam.Component
	for _, el := range instances {
		is := sc
		is.Loop = el
		comp, err := c.buildComponent(base, p, is)
		if err != nil {
			return nil, err
		}
		if partName != nil {
			name, err := partName(comp.Name)
			if err != nil {
				return nil, errors.Wrapf(err, "model: %s: part %q", base, p.ID)
			}
			comp.Name = name
		}
		if p.ForEach == nil {
			query := sc.queryOutputs
			if query == nil {
				query = func(c *oam.Component, n func(oam.NameRequest) (string, bool)) ([]oam.Output, error) {
					return tr.ComponentOutputsNamed(sc.Self.Application, c, n)
				}
			}
			outs, err := query(&comp, naming)
			if err != nil {
				return nil, errors.Wrapf(err, "model: %s: part %q", base, p.ID)
			}
			// The part's own object is its `name`, and every other output is a record under
			// its key. The Go API keeps the whole Output, and a document reads the name.
			bound := make(map[string]any, len(outs))
			for _, o := range outs {
				if o.Key == oam.ObjectOutputKey {
					bound[recordNameField] = o.Name
					continue
				}
				bound[o.Key] = map[string]any{recordNameField: o.Name}
			}
			sc.Parts[p.ID] = bound
			sc.published[p.ID] = publishedPart{component: comp.Name, outs: outs}
		}
		comps = append(comps, comp)
	}
	return comps, nil
}

// buildComponent evaluates the name, the properties, the traits and the annotations of p in sc.
func (c *Compiled) buildComponent(base string, p Part, sc Scope) (oam.Component, error) {
	comp := oam.Component{Name: p.ID, Type: p.Type}
	if p.Name != "" {
		name, _, err := c.Eval(base+".name", sc)
		if err != nil {
			return comp, err
		}
		s, ok := name.(string)
		if !ok {
			return comp, errors.Errorf("%w: %s.name: must give a string, got %T", ErrInvalid, base, name)
		}
		comp.Name = s
	}
	props, err := c.evalMap(base+".properties", p.Properties, sc)
	if err != nil {
		return comp, err
	}
	comp.Properties = props
	for j, t := range p.Traits {
		tbase := base + ".traits[" + strconv.Itoa(j) + "]"
		if t.When != "" {
			on, _, err := c.Eval(tbase+".when", sc)
			if err != nil {
				return comp, err
			}
			// A null reads as false, as the when of a part does.
			if b, _ := on.(bool); !b {
				continue
			}
		}
		tp, err := c.evalMap(tbase+".properties", t.Properties, sc)
		if err != nil {
			return comp, err
		}
		comp.Traits = append(comp.Traits, oam.Trait{Type: t.Type, Properties: tp})
	}
	if len(p.Annotations) > 0 {
		comp.Annotations = make(map[string]string, len(p.Annotations))
		for k := range p.Annotations {
			val, _, err := c.Eval(base+".annotations."+k, sc)
			if err != nil {
				return comp, err
			}
			s, ok := val.(string)
			if !ok {
				return comp, errors.Errorf("%w: %s.annotations.%s: must give a string, got %T", ErrInvalid, base, k, val)
			}
			comp.Annotations[k] = s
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
