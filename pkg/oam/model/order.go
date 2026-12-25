package model

import (
	"cmp"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"

	"cel.dev/cel-go/cel"
)

// A package computes its locals and builds its entries in the order their reads
// give (go-kure/launcher#2073). A model keeps the order of the document.

// ComponentOrder says that an entry of spec.components reads another one, at Path
// in the package, itself or through a local, so it is built and written after it.
type ComponentOrder struct {
	Component, After, Path string
}

// buildStep is one local or one entry, by its index in the document.
type buildStep struct {
	local bool
	index int
}

// buildOrder is the order in which the locals are computed and the entries built.
type buildOrder struct {
	// early are the locals that read no entry, which the checks may read.
	early []int
	// rest are the other locals and the entries.
	rest []buildStep
	// ownReads names the entries whose traits read their own outputs.
	ownReads map[string]bool
	// edges are the reads between entries, sorted by document order.
	edges []ComponentOrder
}

// documentOrder is the order of a model: the locals, then the entries, as written.
func documentOrder(m *Model) buildOrder {
	var o buildOrder
	for i := range m.Spec.Locals {
		o.early = append(o.early, i)
	}
	for i := range m.Spec.Components {
		o.rest = append(o.rest, buildStep{index: i})
	}
	return o
}

// expressionAt is the text of one expression site. strict is the form that is
// exactly one hole, and trait is set for the sites of a trait.
type expressionAt struct {
	path, text    string
	strict, trait bool
}

// graphRead is the first site at which one node reads another.
type graphRead struct {
	to   int
	path string
}

// orderGraph has one node for each local, then one for each entry.
type orderGraph struct {
	env    *cel.Env
	m      *Model
	locals map[string]int
	ids    map[string]int
	reads  [][]graphRead
}

// readOrder orders the locals and entries of a package by their reads: each
// comes after what it reads, and where no read decides, in the order of the
// document with the locals first. A read that no order can serve is refused.
func readOrder(m *Model) (buildOrder, error) {
	env, err := newEnv()
	if err != nil {
		return buildOrder{}, err
	}
	nl, ne := len(m.Spec.Locals), len(m.Spec.Components)
	g := &orderGraph{env: env, m: m, locals: map[string]int{}, ids: map[string]int{}, reads: make([][]graphRead, nl+ne)}
	for i, v := range m.Spec.Locals {
		g.locals[v.Name] = i
	}
	for i, p := range m.Spec.Components {
		g.ids[p.ID] = nl + i
	}
	o := buildOrder{ownReads: map[string]bool{}}
	for i, v := range m.Spec.Locals {
		if err := g.add(i, expressionAt{path: "spec.locals[" + strconv.Itoa(i) + "].expr", text: v.Expr, strict: true}, o.ownReads); err != nil {
			return buildOrder{}, err
		}
	}
	for i, p := range m.Spec.Components {
		for _, at := range entryExpressions("spec.components["+strconv.Itoa(i)+"]", p) {
			if err := g.add(nl+i, at, o.ownReads); err != nil {
				return buildOrder{}, err
			}
		}
	}
	sorted, err := g.sort()
	if err != nil {
		return buildOrder{}, err
	}
	// late marks what reads an entry, itself or through a local.
	late := make([]bool, nl+ne)
	for _, n := range sorted {
		late[n] = n >= nl || slices.ContainsFunc(g.reads[n], func(r graphRead) bool { return late[r.to] })
		switch {
		case n >= nl:
			o.rest = append(o.rest, buildStep{index: n - nl})
		case late[n]:
			o.rest = append(o.rest, buildStep{local: true, index: n})
		default:
			o.early = append(o.early, n)
		}
	}
	if err := g.checkChecks(late); err != nil {
		return buildOrder{}, err
	}
	o.edges = g.edges()
	return o, nil
}

// readsOf is what the holes of one site read. A text that does not parse reads
// nothing here: the compile of the site refuses it.
func (g *orderGraph) readsOf(at expressionAt) scopeReads {
	var pieces []piece
	if at.strict {
		if inner, err := scanHole(at.text); err == nil {
			pieces = []piece{{text: inner, hole: true}}
		}
	} else {
		pieces, _ = splitTemplate(at.text)
	}
	var all scopeReads
	for _, p := range pieces {
		if !p.hole {
			continue
		}
		parsed, iss := g.env.Parse(p.text)
		if iss != nil && iss.Err() != nil {
			continue
		}
		r := scopeReadsOf(parsed.NativeRep().Expr())
		for _, name := range r.locals {
			all.locals = appendNew(all.locals, name)
		}
		for _, id := range r.components {
			all.components = appendNew(all.components, id)
		}
	}
	return all
}

// add notes what the site at reads for the node from. A name that is no local and
// no entry adds nothing: the compile of the site refuses it.
func (g *orderGraph) add(from int, at expressionAt, ownReads map[string]bool) error {
	r := g.readsOf(at)
	edge := func(to int) {
		if !slices.ContainsFunc(g.reads[from], func(old graphRead) bool { return old.to == to }) {
			g.reads[from] = append(g.reads[from], graphRead{to: to, path: at.path})
		}
	}
	for _, name := range r.locals {
		if to, ok := g.locals[name]; ok {
			edge(to)
		}
	}
	for _, id := range r.components {
		to, ok := g.ids[id]
		if !ok {
			continue
		}
		p := g.m.Spec.Components[to-len(g.m.Spec.Locals)]
		switch {
		case p.ForEach != nil:
			return invalid(at.path, "components.%s is not readable: the entry has forEach, so it has no one answer", id)
		case to != from:
			edge(to)
		case at.trait:
			ownReads[id] = true
		default:
			return invalid(at.path, "components.%s is not readable here: an entry reads itself only in its traits", id)
		}
	}
	return nil
}

// sort puts each node after what it reads, the lowest ready node first.
func (g *orderGraph) sort() ([]int, error) {
	done := make([]bool, len(g.reads))
	waits := func(r graphRead) bool { return !done[r.to] }
	sorted := make([]int, 0, len(g.reads))
	for len(sorted) < len(g.reads) {
		next := -1
		for n := range g.reads {
			if !done[n] && !slices.ContainsFunc(g.reads[n], waits) {
				next = n
				break
			}
		}
		if next < 0 {
			return nil, g.cycle(done, waits)
		}
		done[next] = true
		sorted = append(sorted, next)
	}
	return sorted, nil
}

// cycle names the reads of one cycle among the nodes that are not done. Each of
// them waits for another, so following those reads comes back on itself.
func (g *orderGraph) cycle(done []bool, waits func(graphRead) bool) error {
	n := slices.Index(done, false)
	var walk []int
	var reads []graphRead
	for !slices.Contains(walk, n) {
		r := g.reads[n][slices.IndexFunc(g.reads[n], waits)]
		walk, reads = append(walk, n), append(reads, r)
		n = r.to
	}
	start := slices.Index(walk, n)
	said := make([]string, 0, len(walk)-start)
	for i := start; i < len(walk); i++ {
		said = append(said, g.reader(walk[i])+" reads "+g.target(reads[i].to)+" ("+reads[i].path+")")
	}
	return invalid("spec", "components cannot be ordered: %s", strings.Join(said, ", "))
}

func (g *orderGraph) reader(n int) string {
	if nl := len(g.m.Spec.Locals); n >= nl {
		return strconv.Quote(g.m.Spec.Components[n-nl].ID)
	}
	return g.target(n)
}

func (g *orderGraph) target(n int) string {
	if nl := len(g.m.Spec.Locals); n >= nl {
		return "components." + g.m.Spec.Components[n-nl].ID
	}
	return "locals." + g.m.Spec.Locals[n].Name
}

// checkChecks refuses a check that reads an entry: the checks run before any
// component is built.
func (g *orderGraph) checkChecks(late []bool) error {
	for i, c := range g.m.Spec.Checks {
		path := "spec.checks[" + strconv.Itoa(i) + "].expr"
		r := g.readsOf(expressionAt{text: c.Expr, strict: true})
		for _, id := range r.components {
			if _, ok := g.ids[id]; ok {
				return invalid(path, "components.%s is not readable here: a check runs before any component", id)
			}
		}
		for _, name := range r.locals {
			if n, ok := g.locals[name]; ok && late[n] {
				return invalid(path, "locals.%s is not readable here: it reads a component, and a check runs before any component", name)
			}
		}
	}
	return nil
}

// edges is the reads between entries, a read through locals included, each pair
// once with the first site of the reading entry that leads there.
func (g *orderGraph) edges() []ComponentOrder {
	nl := len(g.m.Spec.Locals)
	var out []ComponentOrder
	for i, p := range g.m.Spec.Components {
		found := map[int]string{}
		seen := map[int]bool{}
		var follow func(to int, path string)
		follow = func(to int, path string) {
			if to >= nl {
				if _, ok := found[to]; !ok {
					found[to] = path
				}
				return
			}
			if seen[to] {
				return
			}
			seen[to] = true
			for _, r := range g.reads[to] {
				follow(r.to, path)
			}
		}
		for _, r := range g.reads[nl+i] {
			follow(r.to, r.path)
		}
		for _, to := range slices.SortedFunc(maps.Keys(found), cmp.Compare[int]) {
			out = append(out, ComponentOrder{Component: p.ID, After: g.m.Spec.Components[to-nl].ID, Path: found[to]})
		}
	}
	return out
}

// entryExpressions is every expression site of an entry, at the path the compile
// gives it.
func entryExpressions(base string, p Component) []expressionAt {
	var out []expressionAt
	if p.When != "" {
		out = append(out, expressionAt{path: base + ".when", text: p.When, strict: true})
	}
	if p.ForEach != nil {
		out = append(out, expressionAt{path: base + ".forEach.in", text: p.ForEach.In, strict: true})
	}
	if p.Name != "" {
		out = append(out, expressionAt{path: base + ".name", text: p.Name})
	}
	var walk func(path string, v any, trait bool)
	walk = func(path string, v any, trait bool) {
		switch x := v.(type) {
		case string:
			out = append(out, expressionAt{path: path, text: x, trait: trait})
		case map[string]any:
			keys := slices.Collect(maps.Keys(x))
			sort.Strings(keys)
			for _, k := range keys {
				walk(path+"."+k, x[k], trait)
			}
		case map[any]any:
			// Two keys can have one text, the integer 1 and the string "1", so
			// every value is walked: a map by text would keep one of them.
			entries := make([]entry, 0, len(x))
			for k, e := range x {
				entries = append(entries, entry{keyText(k), e})
			}
			slices.SortStableFunc(entries, func(a, b entry) int { return cmp.Compare(a.key, b.key) })
			for _, e := range entries {
				walk(path+"."+e.key, e.val, trait)
			}
		case []any:
			for i, e := range x {
				walk(path+"["+strconv.Itoa(i)+"]", e, trait)
			}
		}
	}
	walk(base+".properties", p.Properties, false)
	for j, t := range p.Traits {
		tbase := base + ".traits[" + strconv.Itoa(j) + "]"
		if t.When != "" {
			out = append(out, expressionAt{path: tbase + ".when", text: t.When, strict: true, trait: true})
		}
		walk(tbase+".properties", t.Properties, true)
	}
	notes := make(map[string]any, len(p.Annotations))
	for k, v := range p.Annotations {
		notes[k] = v
	}
	walk(base+".annotations", notes, false)
	return out
}
