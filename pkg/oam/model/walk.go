package model

import (
	"slices"
	"strings"

	celast "cel.dev/cel-go/common/ast"
)

// globalName answers the name of e where it is an identifier that names a variable
// of the scope, and not one that a comprehension or cel.bind around it binds.
type globalName func(e celast.Expr) (string, bool)

// walkScope calls visit on e and, while visit answers true, on what e holds. The
// range and the initial value of a comprehension are outside its variables, the
// condition and the step inside all of them, and the result inside the
// accumulator. The checker writes a name of the scope with a leading dot where a
// bound one hides it.
func walkScope(e celast.Expr, visit func(celast.Expr, globalName) bool) {
	var walk func(e celast.Expr, bound []string)
	walk = func(e celast.Expr, bound []string) {
		global := func(x celast.Expr) (string, bool) {
			if x.Kind() != celast.IdentKind {
				return "", false
			}
			if name, dotted := strings.CutPrefix(x.AsIdent(), "."); dotted {
				return name, true
			}
			return x.AsIdent(), !slices.Contains(bound, x.AsIdent())
		}
		if !visit(e, global) {
			return
		}
		all := func(exprs ...celast.Expr) {
			for _, x := range exprs {
				walk(x, bound)
			}
		}
		switch e.Kind() {
		case celast.SelectKind:
			all(e.AsSelect().Operand())
		case celast.CallKind:
			call := e.AsCall()
			if call.IsMemberFunction() {
				all(call.Target())
			}
			all(call.Args()...)
		case celast.ListKind:
			all(e.AsList().Elements()...)
		case celast.MapKind:
			for _, entry := range e.AsMap().Entries() {
				all(entry.AsMapEntry().Key(), entry.AsMapEntry().Value())
			}
		case celast.StructKind:
			for _, field := range e.AsStruct().Fields() {
				all(field.AsStructField().Value())
			}
		case celast.ComprehensionKind:
			c := e.AsComprehension()
			all(c.IterRange(), c.AccuInit())
			inside := append(slices.Clip(bound), c.IterVar(), c.IterVar2(), c.AccuVar())
			walk(c.LoopCondition(), inside)
			walk(c.LoopStep(), inside)
			walk(c.Result(), append(slices.Clip(bound), c.AccuVar()))
		case celast.IdentKind, celast.LiteralKind, celast.UnspecifiedExprKind:
			// they hold nothing
		}
	}
	walk(e, nil)
}
