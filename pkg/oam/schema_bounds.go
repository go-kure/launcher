package oam

import (
	"maps"
	"slices"
	"strings"
)

// DeclareBounds returns schema with PropertySchema.BoundedBy set on the
// properties bounds names. A key of bounds is a path from the top of schema,
// dotted, with "[]" after the key of an array to step into its items
// (`volumes[].type`), as PropertySchema.GatedPaths writes one. The classes join
// any the property already declares, and are published in RefusalClasses order;
// a class outside that set follows, by name.
//
// It is how a schema declaration states its own bounds over fragments it shares
// with other declarations: the schema handed in is left as it was at every
// depth, so a bound never reaches a declaration that did not state it. A path
// the schema does not declare is declared nowhere.
func DeclareBounds(schema map[string]PropertySchema, bounds map[string][]RefusalClass) map[string]PropertySchema {
	out := maps.Clone(schema)
	for path, classes := range bounds {
		declareAt(out, strings.Split(path, "."), func(node *PropertySchema) {
			node.BoundedBy = joinRefusalClasses(node.BoundedBy, classes)
		})
	}
	return out
}

// DeclareDerived returns schema with PropertySchema.Derived and DerivedKind set
// on the properties names (DerivedName) and values (DerivedValue) list, each
// with its sentence. A key is a path as DeclareBounds takes one, and the schema
// handed in is left as it was at every depth, so a mark never reaches a
// declaration that did not state it. A path the schema does not declare is
// declared nowhere.
func DeclareDerived(schema map[string]PropertySchema, names, values map[string]string) map[string]PropertySchema {
	out := maps.Clone(schema)
	declare := func(kind DerivedKind, derived map[string]string) {
		for path, sentence := range derived {
			declareAt(out, strings.Split(path, "."), func(node *PropertySchema) {
				node.Derived, node.DerivedKind = sentence, kind
			})
		}
	}
	declare(DerivedName, names)
	declare(DerivedValue, values)
	return out
}

// declareAt applies set to the node at the path segs below props, a map the
// caller owns, and reports whether the path exists. A node on the way is copied
// before it is changed, and only once the path is known to exist.
func declareAt(props map[string]PropertySchema, segs []string, set func(*PropertySchema)) bool {
	key, items := strings.CutSuffix(segs[0], "[]")
	node, ok := props[key]
	if !ok {
		return false
	}
	if items {
		if node.Items == nil {
			return false
		}
		item, ok := nodeAt(*node.Items, segs[1:], set)
		if !ok {
			return false
		}
		node.Items = &item
	} else if node, ok = nodeAt(node, segs[1:], set); !ok {
		return false
	}
	props[key] = node
	return true
}

// nodeAt returns node with set applied at the path rest below it, and whether
// that path exists.
func nodeAt(node PropertySchema, rest []string, set func(*PropertySchema)) (PropertySchema, bool) {
	if len(rest) == 0 {
		set(&node)
		return node, true
	}
	props := maps.Clone(node.Properties)
	if !declareAt(props, rest, set) {
		return node, false
	}
	node.Properties = props
	return node, true
}

// joinRefusalClasses returns the classes of both lists, each once: the
// library's own in RefusalClasses order, then any other by name.
func joinRefusalClasses(a, b []RefusalClass) []RefusalClass {
	all := slices.Concat(a, b)
	var out []RefusalClass
	for _, c := range RefusalClasses() {
		if slices.Contains(all, c) {
			out = append(out, c)
		}
	}
	own := len(out)
	for _, c := range all {
		if !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	slices.Sort(out[own:])
	return out
}
