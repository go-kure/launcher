package model

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"cel.dev/cel-go/cel"
	celast "cel.dev/cel-go/common/ast"

	"github.com/go-kure/launcher/pkg/oam"
)

// inputsPrefix starts the name of the variable that holds one input in a checked expression:
// the scope declares `inputs.<name>` as one qualified variable (scopeTypes).
const inputsPrefix = "inputs."

// inputReadsOf names the input of every read of `inputs.<name>` in a checked expression, once
// per read, in the order the walk meets them.
func inputReadsOf(ast *cel.Ast) []string {
	var names []string
	celast.PreOrderVisit(ast.NativeRep().Expr(), celast.NewExprVisitor(func(e celast.Expr) {
		if e.Kind() != celast.IdentKind {
			return
		}
		if name, ok := strings.CutPrefix(e.AsIdent(), inputsPrefix); ok {
			// The switch of a feature is a variable of its own, and a read of its input.
			name, _, _ = strings.Cut(name, ".")
			names = append(names, name)
		}
	}))
	return names
}

// inputPathOf names what a checked expression is exactly one read of: an input, as
// `${ inputs.x }` and `${ ( inputs.x ) }` are, or a field selected below one, as
// `${ inputs.x.y }` is, the input first. Any other expression gives nil.
func inputPathOf(ast *cel.Ast) []string { return inputPathOfExpr(ast.NativeRep().Expr()) }

// inputPathOfExpr is inputPathOf for an expression inside a checked one.
func inputPathOfExpr(e celast.Expr) []string {
	var fields []string
	for e.Kind() == celast.SelectKind {
		sel := e.AsSelect()
		if sel.IsTestOnly() {
			return nil
		}
		fields = append(fields, sel.FieldName())
		e = sel.Operand()
	}
	if e.Kind() != celast.IdentKind {
		return nil
	}
	name, ok := strings.CutPrefix(e.AsIdent(), inputsPrefix)
	if !ok {
		return nil
	}
	slices.Reverse(fields)
	// The name of a feature's switch holds its input and the field.
	return append(strings.Split(name, "."), fields...)
}

// derivedInputs returns the inputs of a trait as the rule publishes them: the inputs of the
// document, and on each input that is the whole value of one property of one entry of
// spec.components the classes the entry's type declares for that property
// (oam.PropertySchema.BoundedBy, go-kure/launcher#1922). A document cannot state a bound
// (validateSchema), so this is the only way an input carries one, and any other use of an input
// publishes none, which the contract allows: a property that declares none is not shown to be
// unbounded.
//
// An input takes the classes when all of these hold, read from the sites c compiled:
//   - it is read once in the whole document, so the property is the only place it flows to;
//   - that read is the whole value of a string of the entry's properties, one hole that is
//     exactly `inputs.<name>`, not text around it and not an expression;
//   - the string sits under map keys only, with no list between it and the entry, so it is the
//     value of the property and not of one element of a list;
//   - each key names a property the type declares, the first at the top level and each next
//     below the one before it, never a key an open object takes without declaring it.
//
// The classes are those of that property's own schema, copied onto the input's. The properties
// of an input that is an object publish none, whatever the keys of the type's schema carry. The
// trait t is not changed: the result is t.Spec.Inputs itself when nothing derived, and a copy of
// it with the derived inputs replaced otherwise.
func derivedInputs(t *Trait, c *Compiled, tr *oam.Transformer) map[string]oam.PropertySchema {
	uses := map[string]int{}
	for _, s := range c.sites {
		for _, name := range s.inputReads {
			uses[name]++
		}
	}
	out, copied := t.Spec.Inputs, false
	for i, p := range t.Spec.Components {
		schema := typeSchema(tr, p.Type)
		if schema == nil {
			continue
		}
		var walk func(path string, v any, keys []string)
		walk = func(path string, v any, keys []string) {
			switch x := v.(type) {
			case map[string]any:
				for k, e := range x {
					walk(path+"."+k, e, append(keys[:len(keys):len(keys)], k))
				}
			case string:
				s := c.sites[path]
				if s == nil || len(s.inputPath) != 1 || uses[s.inputPath[0]] != 1 {
					return
				}
				name := s.inputPath[0]
				classes := boundsAt(schema, keys)
				in, declared := t.Spec.Inputs[name]
				if len(classes) == 0 || !declared {
					return
				}
				if !copied {
					out, copied = maps.Clone(t.Spec.Inputs), true
				}
				in.BoundedBy = slices.Clone(classes)
				out[name] = in
			}
		}
		walk("spec.components["+strconv.Itoa(i)+"].properties", p.Properties, nil)
	}
	return out
}

// typeSchema returns the property schema of the Component Kind typ, whether a handler or a
// lowering rule holds it, or nil when the Kind declares none. typ is a full identity the loader
// pinned to a version, and the registry has checked that it is a declared Kind.
func typeSchema(tr *oam.Transformer, typ string) map[string]oam.PropertySchema {
	if h, ok := tr.ComponentHandlerFor(typ); ok {
		if p, ok := h.(oam.PropertySchemaProvider); ok {
			return oam.BuildSchema(p)
		}
	}
	if r, ok := tr.ComponentLoweringRuleFor(typ); ok {
		if p, ok := r.(oam.PropertySchemaProvider); ok {
			return oam.BuildSchema(p)
		}
	}
	return nil
}

// boundsAt returns the classes the schema declares at the property the map keys name: the
// first key at the top level, each next key among the declared properties of the node before.
// A key that is not declared there, which an open object takes without declaring, gives none.
func boundsAt(schema map[string]oam.PropertySchema, keys []string) []oam.RefusalClass {
	node, ok := schema[keys[0]]
	for _, k := range keys[1:] {
		if !ok {
			return nil
		}
		node, ok = node.Properties[k]
	}
	if !ok {
		return nil
	}
	return node.BoundedBy
}
