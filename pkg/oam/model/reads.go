package model

import (
	"slices"

	celast "cel.dev/cel-go/common/ast"
)

// scopeReads is what one parsed expression reads of the inputs, the locals and the
// entries of spec.components, each once, in the order first read.
type scopeReads struct {
	// inputs holds for each read the longest chain of field selects below
	// `inputs`. Any other use ends the chain and reads everything under it: an
	// index, `in`, or the value passed whole, which for `inputs` itself is the
	// empty chain.
	inputs     [][]string
	locals     []string
	components []string
}

// scopeReadsOf reads a parsed expression, which need not be type-checked. A name
// that a comprehension or cel.bind binds is not a read.
func scopeReadsOf(e celast.Expr) scopeReads {
	var r scopeReads
	walkScope(e, func(x celast.Expr, global globalName) bool {
		var fields []string
		for x.Kind() == celast.SelectKind {
			fields = append(fields, x.AsSelect().FieldName())
			x = x.AsSelect().Operand()
		}
		root, ok := global(x)
		if !ok {
			return true
		}
		slices.Reverse(fields)
		switch {
		case root == "inputs":
			if !slices.ContainsFunc(r.inputs, func(p []string) bool { return slices.Equal(p, fields) }) {
				r.inputs = append(r.inputs, fields)
			}
		case root == "locals" && len(fields) > 0:
			r.locals = appendNew(r.locals, fields[0])
		case root == "components" && len(fields) > 0:
			r.components = appendNew(r.components, fields[0])
		default:
			return true
		}
		return false
	})
	return r
}

func appendNew(names []string, name string) []string {
	if slices.Contains(names, name) {
		return names
	}
	return append(names, name)
}
