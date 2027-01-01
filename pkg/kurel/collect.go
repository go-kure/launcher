package kurel

import (
	"cmp"
	stderrors "errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/model"
)

// This file finds more than the first mistake of a build. What was refused is
// set aside and the rest is checked again, so that one run lists the mistakes
// that do not follow from another. Where it cannot tell, it leaves a refusal
// out: a second run costs less than a mistake that is none.

// maxRounds bounds the checks one build makes to list its refusals.
const maxRounds = 50

// refusals are the refusals of several mistakes, found in one run.
type refusals struct{ errs []error }

func (r *refusals) Error() string {
	texts := make([]string, len(r.errs))
	for i, err := range r.errs {
		texts[i] = err.Error()
	}
	return strings.Join(texts, "\n")
}

// Unwrap lets errors.Is and errors.As find each refusal.
func (r *refusals) Unwrap() []error { return r.errs }

// MoreMayShow says that a check may have been left out.
func (r *refusals) MoreMayShow() bool { return true }

// listed is errs as one error, each text once. It is the error itself where there
// is one and every check ran; skipped says that one may not have.
func listed(errs []error, skipped bool) error {
	var out []error
	seen := map[string]bool{}
	for _, err := range errs {
		members := []error{err}
		if join, ok := err.(interface{ Unwrap() []error }); ok && isJoin(err, join.Unwrap()) { //nolint:errorlint // only a list at the top is taken apart
			members = join.Unwrap()
		}
		for _, member := range members {
			if !seen[member.Error()] {
				seen[member.Error()] = true
				out = append(out, member)
			}
		}
	}
	if len(out) == 1 && !skipped {
		return out[0]
	}
	return &refusals{errs: out}
}

// inputRefusals are the refusals of the values tree, where first is that of the
// whole tree. skipped says that one may have been left out.
func inputRefusals(declared map[string]oam.PropertySchema, groups []oam.ExclusiveGroup, tree map[string]any, first error) (out []error, skipped bool) {
	var removed []string
	err := first
	for round := 0; err != nil && round < maxRounds; round++ {
		var pe *oam.PropertyError
		if !stderrors.As(err, &pe) || pe.Kind == oam.PropertyErrorSchema {
			break
		}
		if follows(pe, removed) {
			skipped = true
		} else {
			out = append(out, err)
		}
		next, gone, wide, ok := leaveOut(tree, pe.Field)
		switch _, input := declared[pe.Field]; {
		case ok:
			tree, skipped = next, skipped || wide || ruleNames(groups, gone)
		case input && pe.Kind == oam.PropertyErrorRequired:
			// An input no file writes has nothing to take out: without its
			// declaration the next one that is missing shows.
			declared, gone = maps.Clone(declared), pe.Field
			delete(declared, pe.Field)
		default:
			return out, true
		}
		removed = append(removed, gone)
		_, err = oam.ValidateInputValues(declared, groups, tree)
	}
	return out, skipped || err != nil
}

// leaveOut is tree without what is refused at field, and the path taken out: the
// key, or, where it is not written, the object that holds it. wide says that
// more than one plain value went, so a check may not have read some of it: also
// where field ends inside what one value gives, as in a list written as one
// expression. tree is not changed.
func leaveOut(tree map[string]any, field string) (out map[string]any, gone string, wide, ok bool) {
	if out, gone, value, ok := cut(tree, field); ok {
		switch value.(type) {
		case map[string]any, []any:
			return out, gone, true, true
		}
		return out, gone, len(gone) < len(field), true
	}
	i := strings.LastIndexByte(field, '.')
	if i < 0 {
		return nil, "", false, false
	}
	out, gone, _, ok = cut(tree, field[:i])
	return out, gone, ok, ok
}

// ruleNames says whether one of groups names the top-level key at path, or its
// switch. Such a rule is not judged as written once that key is taken out: a
// check of values runs it after them.
func ruleNames(groups []oam.ExclusiveGroup, path string) bool {
	path = strings.TrimSuffix(fold(path), ".enabled")
	return slices.ContainsFunc(groups, func(group oam.ExclusiveGroup) bool {
		return slices.ContainsFunc(group.Keys, func(key string) bool { return fold(key) == path })
	})
}

// ruled is ruleNames for the groups of the type written as typ, of a trait or
// else of a component.
func ruled(t *oam.Transformer, trait bool, typ, path string) bool {
	set := t.HandlerSchemas().Exclusive
	if set == nil {
		return false
	}
	types, resolve := set.Components, t.ResolveComponentType
	if trait {
		types, resolve = set.Traits, t.ResolveTraitType
	}
	want, err := resolve(typ)
	for name, groups := range types {
		got, gotErr := resolve(name)
		if (name == typ || err == nil && gotErr == nil && got == want) && ruleNames(groups, path) {
			return true
		}
	}
	return false
}

// cut is a copy of tree without the key at path, and the value of that key. A
// path into a list takes the list out. It is false where path does not name one
// key: a key may hold a dot.
func cut(tree map[string]any, path string) (map[string]any, string, any, bool) {
	var keys []string
	for key := range tree {
		if rest, ok := strings.CutPrefix(path, key); ok && (rest == "" || rest[0] == '.' || rest[0] == '[') {
			keys = append(keys, key)
		}
	}
	if len(keys) != 1 {
		return nil, "", nil, false
	}
	key := keys[0]
	rest := path[len(key):]
	out := maps.Clone(tree)
	if rest == "" || rest[0] == '[' {
		delete(out, key)
		return out, key, tree[key], true
	}
	held, ok := tree[key].(map[string]any)
	if !ok {
		return nil, "", nil, false
	}
	held, gone, value, ok := cut(held, rest[1:])
	if !ok {
		return nil, "", nil, false
	}
	out[key] = held
	return out, key + "." + gone, value, true
}

// follows says whether pe may only follow from what was taken out at removed.
func follows(pe *oam.PropertyError, removed []string) bool {
	// A key can be written in another case than its schema's.
	field := fold(pe.Field)
	object := field
	switch pe.Kind {
	case oam.PropertyErrorRequired:
		// A key that is required whatever else is written: it follows where the
		// key, what holds it or the switch of what holds it was taken out.
		if strings.HasSuffix(pe.Error(), " is required") {
			return slices.ContainsFunc(removed, func(path string) bool {
				path = strings.TrimSuffix(fold(path), ".enabled")
				return field == path || strings.HasPrefix(field, path+".")
			})
		}
		object = field[:max(strings.LastIndexByte(field, '.'), 0)]
	case oam.PropertyErrorExclusive, oam.PropertyErrorAtLeastOne:
	default:
		return false
	}
	// A rule over the keys of an object follows where one of them was taken out.
	return slices.ContainsFunc(removed, func(path string) bool {
		path = fold(path)
		return object == "" || path == object || strings.HasPrefix(path, object+".")
	})
}

// fold is s with the letters that strings.EqualFold takes for one made one, as
// validation reads a key.
func fold(s string) string { return strings.ToLower(strings.ToUpper(s)) }

// element is a component, a trait or a policy that a refusal names.
type element struct{ position, component, trait, policy string }

// expansionFound is what the expansion of a package refused before its
// application was made.
type expansionFound struct {
	found []refusedAt
	// aside are the ids of the entries whose components are not checked at all:
	// those switched off and those that read a refused one.
	aside map[string]bool
	// removed are the properties taken out of the refused entries, by id. The
	// rest of such a component is checked; it is not built.
	removed map[string][]string
	// names are what a later refusal may name a refused component by.
	names  map[string]bool
	rounds int
	// skipped says that a check may not have run.
	skipped bool
}

// expansionRefusals lists the refusals of the expansion of pkg that are about one
// component, first being the first of them. The refused property, or else the
// whole entry, is taken out of a copy of pkg, which is expanded again, until it
// expands or is refused for something else. app is the application's name, reads
// are the reads between the entries, and ruledKey says whether a rule of a
// component type names a key. It returns also the expansion that came, nil where
// none did.
func expansionRefusals(pkg *Package, app string, first error, reads func() []model.ComponentOrder, ruledKey func(typ, path string) bool, expand func(*Package) (*expanded, error)) (expansionFound, *expanded) {
	before := expansionFound{aside: map[string]bool{}, removed: map[string][]string{}, names: map[string]bool{}}
	var order []model.ComponentOrder
	var got *expanded
	for work, err := pkg, first; err != nil && before.rounds < maxRounds; before.rounds++ {
		i, pe, ok := refusedEntry(err)
		if !ok || i >= len(work.Spec.Components) || before.aside[work.Spec.Components[i].ID] {
			break
		}
		if before.rounds == 0 {
			order = reads()
		}
		id := work.Spec.Components[i].ID
		// A component's own rule can follow from a property taken out of it.
		var field string
		follow := len(before.removed[id]) > 0
		if pe != nil {
			field, follow = pe.Field, follows(pe, before.removed[id])
		}
		if !follow {
			before.found = append(before.found, refusedAt{err: err, entry: i})
		}
		before.names[cmp.Or(work.Spec.Components[i].Name, app+"-"+id)] = true
		var gone string
		var wide bool
		work, gone, wide = withoutProperty(work, i, field)
		before.skipped = before.skipped || wide || gone != "" && ruledKey(work.Spec.Components[i].Type, gone)
		if gone == "" {
			before.aside[id] = true
		}
		before.removed[id] = append(before.removed[id], gone)
		// An entry that reads a refused one is not judged: what it takes from
		// it is not there. It is switched off, so that it claims no name.
		for _, reader := range readersOf(order, id) {
			before.aside[reader] = true
		}
		for j := range work.Spec.Components {
			if entry := &work.Spec.Components[j]; before.aside[entry.ID] {
				entry.When, entry.ForEach = "${ false }", nil
				before.names[cmp.Or(entry.Name, app+"-"+entry.ID)] = true
			}
		}
		got, err = expand(work)
	}
	return before, got
}

// refusedEntry is the entry of spec.components that err refuses: a property of
// it, with the refusal, or the component as a whole, with nil.
func refusedEntry(err error) (int, *oam.PropertyError, bool) {
	var field *model.FieldError
	if !stderrors.As(err, &field) {
		return 0, nil, false
	}
	rest, ok := strings.CutPrefix(field.Path, "spec.components[")
	number, rest, _ := strings.Cut(rest, "]")
	i, notNumber := strconv.Atoi(number)
	if !ok || notNumber != nil || i < 0 {
		return 0, nil, false //nolint:nilerr // a path of another shape is no refused entry, not a failure
	}
	var pe *oam.PropertyError
	if !stderrors.As(err, &pe) {
		// A rule of the component itself, or its name; not its `when`.
		return i, nil, rest == "" || rest == ".name"
	}
	return i, pe, pe.Position == "component" && pe.Kind != oam.PropertyErrorSchema && strings.HasPrefix(rest, ".properties")
}

// readersOf are the entries that read id, directly or through another.
func readersOf(order []model.ComponentOrder, id string) []string {
	seen := map[string]bool{}
	next := []string{id}
	var out []string
	for len(next) > 0 {
		read := next[0]
		next = next[1:]
		for _, edge := range order {
			if edge.After == read && !seen[edge.Component] {
				seen[edge.Component] = true
				out = append(out, edge.Component)
				next = append(next, edge.Component)
			}
		}
	}
	return out
}

// withoutProperty is a copy of pkg without the property at field of entry i, the
// path taken out, and whether that is more than one plain value, as leaveOut
// says. Where that cannot be taken out, the entry is switched off and the path is
// empty, so that the entries keep their places in the document. pkg is not
// changed.
func withoutProperty(pkg *Package, i int, field string) (*Package, string, bool) {
	out := *pkg
	out.Spec.Components = slices.Clone(pkg.Spec.Components)
	entry := &out.Spec.Components[i]
	props, gone, wide, ok := leaveOut(entry.Properties, field)
	// A trait can read its own component, and so what is taken out of it.
	if !ok || strings.Contains(fmt.Sprint(entry.Traits), "components") {
		entry.When, entry.ForEach = "${ false }", nil
		return &out, "", false
	}
	entry.Properties = props
	return &out, gone, wide
}

// err is the refusals of an expansion that did not come to an end.
func (e expansionFound) err() error { return listed(errorsOf(e.found), true) }

// errorsOf are the errors of found, in the order of their entries.
func errorsOf(found []refusedAt) []error {
	slices.SortStableFunc(found, func(a, b refusedAt) int { return cmp.Compare(a.entry, b.entry) })
	errs := make([]error, len(found))
	for i, f := range found {
		errs[i] = f.err
	}
	return errs
}

// collection gathers the refusals of the build of one application.
type collection struct {
	from  builtFrom
	found []refusedAt
	// aside are the components set aside, by name, and policies the policies.
	aside, policies map[string]bool
	// names are what a refusal may name a set-aside component by.
	names  map[string]bool
	rounds int
	// skipped says that a check may not have run.
	skipped bool
}

// refusedAt is one refusal and where the entry it is about stands in the
// package, after all of them for none.
type refusedAt struct {
	err   error
	entry int
}

// buildRefusals is the refusals of the build of from.app, where before is what
// the expansion already refused and first the refusal of the build of the whole,
// nil where it was not tried. It returns one refusal alone where every check ran
// beside it, else a list. check
// is the check of the authored properties of an application, and build its whole
// build.
func buildRefusals(from builtFrom, before expansionFound, first error, check, build func(*oam.Application) error) error {
	c := &collection{
		from: from, found: before.found, rounds: before.rounds, skipped: before.skipped || len(before.aside) > 0,
		aside: map[string]bool{}, policies: map[string]bool{}, names: map[string]bool{},
	}
	for i, comp := range from.app.Spec.Components {
		if before.aside[from.ids[i]] {
			c.setAside(comp.Name)
		}
	}
	maps.Copy(c.names, before.names)
	removed := map[element][]string{}
	for i, comp := range from.app.Spec.Components {
		id := from.ids[i]
		removed[element{position: "component", component: comp.Name}] = before.removed[id]
		// An entry refused for repeating a name leaves it to the earlier one.
		if len(before.removed[id]) == 0 && !before.aside[id] {
			delete(c.names, comp.Name)
		}
	}
	rest := c.authored(check, removed)
	// A component a property was taken out of is not built: what the build
	// would say of it could follow from that.
	for i, comp := range from.app.Spec.Components {
		if len(before.removed[from.ids[i]]) > 0 {
			c.setAside(comp.Name)
		}
	}
	if rest {
		c.built(build)
	}
	if len(c.found) == 0 {
		return listed([]error{first}, true)
	}
	return listed(errorsOf(c.found), c.skipped)
}

// entry is where the entry of the component name stands in the package, after
// all of them for none.
func (c *collection) entry(name string) int {
	i := c.index(name)
	for j, declared := range c.from.pkg.Spec.Components {
		if i >= 0 && declared.ID == c.from.ids[i] {
			return j
		}
	}
	return len(c.from.pkg.Spec.Components)
}

// add lists err, a refusal about the component name, "" for none.
func (c *collection) add(err error, name string) {
	c.found = append(c.found, refusedAt{err: err, entry: c.entry(name)})
}

// index is that of the component name in the application, -1 for none.
func (c *collection) index(name string) int {
	return slices.IndexFunc(c.from.app.Spec.Components, func(comp oam.Component) bool { return comp.Name == name })
}

// authored lists the refusals of the authored properties, takes the refused
// elements aside, and says whether the rest can be built. removed are the
// properties already taken out, by element.
func (c *collection) authored(check func(*oam.Application) error, removed map[element][]string) bool {
	app := c.rest()
	for ; c.rounds < maxRounds; c.rounds++ {
		err := check(app)
		if err == nil {
			return true
		}
		var unknown *oam.TypeReferenceError
		if stderrors.As(err, &unknown) && unknown.Component < len(app.Spec.Components) {
			name := app.Spec.Components[unknown.Component].Name
			c.add(err, name)
			c.setAside(name)
			// The whole component goes: a later refusal counts its traits.
			out := *app
			out.Spec.Components = slices.Delete(slices.Clone(app.Spec.Components), unknown.Component, unknown.Component+1)
			app, c.skipped = &out, true
			continue
		}
		var pe *oam.PropertyError
		if !stderrors.As(err, &pe) || pe.Position == "" || pe.Kind == oam.PropertyErrorSchema {
			break
		}
		at := element{pe.Position, pe.Component, pe.Trait, pe.Policy}
		if !follows(pe, removed[at]) {
			c.add(err, pe.Component)
		}
		if pe.Position == "policy" {
			c.policies[pe.Policy] = true
		} else {
			c.setAside(pe.Component)
		}
		next, gone, ok := c.lessOf(app, pe)
		if !ok {
			break
		}
		app = next
		removed[at] = append(removed[at], gone)
	}
	c.skipped = true
	return false
}

// of is b for app, which holds some of the components of b.app: a refusal can
// name one by its index.
func (b builtFrom) of(app *oam.Application) builtFrom {
	ids := make([]string, len(app.Spec.Components))
	for i, comp := range app.Spec.Components {
		ids[i] = b.ids[slices.IndexFunc(b.app.Spec.Components, func(c oam.Component) bool { return c.Name == comp.Name })]
	}
	b.app, b.ids = app, ids
	return b
}

// lessOf is app without the property pe refuses, or, where that cannot be taken
// out alone, without the element that holds it. app is not changed.
func (c *collection) lessOf(app *oam.Application, pe *oam.PropertyError) (*oam.Application, string, bool) {
	out := *app
	out.Spec.Components = slices.Clone(app.Spec.Components)
	out.Spec.Policies = slices.Clone(app.Spec.Policies)
	if pe.Position == "policy" {
		i := slices.IndexFunc(out.Spec.Policies, func(p oam.ApplicationPolicy) bool { return p.Name == pe.Policy })
		if i < 0 {
			return nil, "", false
		}
		out.Spec.Policies = slices.Delete(out.Spec.Policies, i, i+1)
		c.skipped = true
		return &out, "", true
	}
	i := slices.IndexFunc(out.Spec.Components, func(comp oam.Component) bool { return comp.Name == pe.Component })
	if i < 0 {
		return nil, "", false
	}
	comp := &out.Spec.Components[i]
	if pe.Position == "component" {
		props, gone, wide, ok := leaveOut(comp.Properties, pe.Field)
		c.skipped = c.skipped || wide || ok && ruled(c.from.t, false, comp.Type, gone)
		if !ok {
			out.Spec.Components = slices.Delete(out.Spec.Components, i, i+1)
			c.skipped = true
			return &out, "", true
		}
		comp.Properties = props
		return &out, gone, true
	}
	// Several traits of one kind are not told apart: each loses the property.
	var traits []oam.Trait
	var removed string
	matched := 0
	for _, trait := range comp.Traits {
		if c.from.sameTrait(trait.Type, pe.Trait) {
			matched++
			props, gone, wide, ok := leaveOut(trait.Properties, pe.Field)
			c.skipped = c.skipped || wide || ok && ruled(c.from.t, true, trait.Type, gone)
			if !ok {
				c.skipped = true
				continue
			}
			trait.Properties, removed = props, gone
		}
		traits = append(traits, trait)
	}
	comp.Traits = traits
	// One was refused: what the others write there is not read again.
	c.skipped = c.skipped || matched > 1
	return &out, removed, matched > 0
}

// setAside takes the component name out of the checks that follow, and keeps
// what a later refusal may name it by.
func (c *collection) setAside(name string) {
	i := c.index(name)
	if i < 0 {
		return
	}
	comp := c.from.app.Spec.Components[i]
	c.aside[name], c.names[name] = true, true
	if object, ok := comp.Properties["objectName"].(string); ok {
		c.names[object] = true
	}
	for _, trait := range comp.Traits {
		if named, ok := trait.Properties["name"].(string); ok {
			c.names[named] = true
		}
	}
}

// rest is the application without what was set aside, and without the
// dependency rules that name it.
func (c *collection) rest() *oam.Application {
	out := *c.from.app
	out.Spec.Components, out.Spec.Policies = nil, nil
	for _, comp := range c.from.app.Spec.Components {
		if !c.aside[comp.Name] {
			out.Spec.Components = append(out.Spec.Components, comp)
		}
	}
	for _, policy := range c.from.app.Spec.Policies {
		if c.policies[policy.Name] {
			continue
		}
		if rules, ok := policy.Properties["rules"].([]any); ok {
			kept := c.keptRules(rules)
			if len(kept) == 0 {
				continue
			}
			policy.Properties = maps.Clone(policy.Properties)
			policy.Properties["rules"] = kept
		}
		out.Spec.Policies = append(out.Spec.Policies, policy)
	}
	return &out
}

// keptRules are the dependency rules of rules between components that are left.
func (c *collection) keptRules(rules []any) []any {
	var kept []any
	for _, r := range rules {
		rule, ok := r.(map[string]any)
		if !ok {
			kept = append(kept, r)
			continue
		}
		component, _ := rule["component"].(string)
		dependsOn, _ := rule["dependsOn"].([]any)
		left := slices.DeleteFunc(slices.Clone(dependsOn), func(d any) bool {
			name, _ := d.(string)
			return c.aside[name]
		})
		if c.aside[component] || len(left) == 0 {
			continue
		}
		rule = maps.Clone(rule)
		rule["dependsOn"] = left
		kept = append(kept, rule)
	}
	return kept
}

// built lists the refusals of the build of what is left, one component at a
// time. The first one found is always listed. A later one is listed only where
// neither it nor its component names what was set aside.
func (c *collection) built(build func(*oam.Application) error) {
	for ; c.rounds < maxRounds; c.rounds++ {
		app := c.rest()
		// Nothing left is no mistake of its own.
		if len(app.Spec.Components) == 0 {
			return
		}
		err := build(app)
		if err == nil {
			return
		}
		if c.packageRefused(err) {
			continue
		}
		name := refusedComponent(err)
		i := c.index(name)
		known := i >= 0 && !c.aside[name]
		switch {
		case len(c.found) == 0:
			c.add(err, name)
		case known && !namesAny(wrongAt(err), c.names) && !componentNamesAny(c.from.app.Spec.Components[i], c.names):
			c.add(err, name)
		default:
			c.skipped = true
		}
		if !known {
			c.skipped = true
			return
		}
		c.setAside(name)
	}
	c.skipped = true
}

// wrongAt is the text of err without the file and line it is placed at, whose
// words are no names of components.
func wrongAt(err error) string {
	var at interface{ Place() (string, int, string) }
	if stderrors.As(err, &at) {
		_, _, message := at.Place()
		return message
	}
	return err.Error()
}

// packageRefused lists the refusals of err where a package build refused
// components or traits, sets their components aside and says whether it did. Each
// is judged on what its own component writes, so none follows from what was set
// aside before. What a later check would say of these components is not known.
func (c *collection) packageRefused(err error) bool {
	var refused *oam.PackageBuildRefusalError
	if !stderrors.As(err, &refused) {
		return false
	}
	for _, member := range joinedIn(err) {
		var of *oam.PackageBuildRefusalError
		var name string
		if stderrors.As(member, &of) {
			name = of.Component
		}
		c.add(member, name)
		c.setAside(name)
	}
	c.skipped = true
	return true
}

// refusedComponent is the component err refuses, "" where it refuses none or
// several.
func refusedComponent(err error) string {
	for e := err; e != nil; e = stderrors.Unwrap(e) {
		// Several refusals of one check: they are listed together as they are.
		if join, ok := e.(interface{ Unwrap() []error }); ok && isJoin(e, join.Unwrap()) { //nolint:errorlint // each link of the chain is read
			return ""
		}
	}
	var lowering *oam.LoweringError
	var violation *oam.ViolationError
	var transform *oam.TransformError
	var property *oam.PropertyError
	switch {
	case errors.As(err, &lowering):
		return lowering.Origin.Component
	case errors.As(err, &violation):
		// What the policy says of the traits of the whole application.
		if violation.Class == oam.RefusalTraitCapability {
			return ""
		}
		return violation.Component
	case errors.As(err, &transform) && transform.Component != "":
		return transform.Component
	case errors.As(err, &property):
		return property.Component
	}
	return ""
}

// isJoin tells whether err lists members, one line each.
func isJoin(err error, members []error) bool {
	texts := make([]string, len(members))
	for i, member := range members {
		texts[i] = member.Error()
	}
	return len(members) > 1 && err.Error() == strings.Join(texts, "\n")
}

// componentNamesAny tells whether a property of comp, or of a trait of it, holds
// one of names as a whole name.
func componentNamesAny(comp oam.Component, names map[string]bool) bool {
	var holds func(v any) bool
	holds = func(v any) bool {
		switch v := v.(type) {
		case string:
			return namesAny(v, names)
		case []any:
			return slices.ContainsFunc(v, holds)
		case map[string]any:
			for key, value := range v {
				if namesAny(key, names) || holds(value) {
					return true
				}
			}
		}
		return false
	}
	return holds(comp.Properties) || slices.ContainsFunc(comp.Traits, func(t oam.Trait) bool { return holds(t.Properties) })
}

// namesAny tells whether text holds one of names as a whole name: not as a part
// of a longer word or of a name with a hyphen.
func namesAny(text string, names map[string]bool) bool {
	words := strings.FieldsFuncSeq(text, func(r rune) bool {
		return r != '-' && r != '_' && !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	for word := range words {
		if names[word] {
			return true
		}
	}
	// A name that holds a dot is no one word.
	for name := range names {
		if strings.Contains(name, ".") && strings.Contains(text, name) {
			return true
		}
	}
	return false
}
