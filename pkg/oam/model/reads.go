package model

import (
	"slices"
	"strings"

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
	// localChains holds for each read of a local its name and the fields selected
	// below it, as written.
	localChains [][]string
}

// scopeReadsOf reads an expression, parsed or type-checked. In a checked one an
// input is a variable of its own, `inputs.<name>`, and so are the switch of a
// feature, a local and the record of an entry. A name that a comprehension or
// cel.bind binds is not a read.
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
		if scope, name, dotted := strings.Cut(root, "."); dotted {
			root, fields = scope, append(strings.Split(name, "."), fields...)
		}
		switch {
		case root == "inputs":
			if !slices.ContainsFunc(r.inputs, func(p []string) bool { return slices.Equal(p, fields) }) {
				r.inputs = append(r.inputs, fields)
			}
		case root == "locals" && len(fields) > 0:
			r.locals = appendNew(r.locals, fields[0])
			r.localChains = append(r.localChains, fields)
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
