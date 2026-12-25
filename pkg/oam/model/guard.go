package model

import (
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"cel.dev/cel-go/cel"
	celast "cel.dev/cel-go/common/ast"
	"cel.dev/cel-go/common/types"

	"github.com/go-kure/launcher/pkg/oam"
)

// An entry of spec.components that has a when is emitted only when the when is true, so a read of
// it is safe only where the when is known to hold. Two places know it: the true branch of a
// conditional whose test holds every top-level && term of the when, and any site of an entry whose
// own when holds them. The check is made when the model compiles, so a model that registers is safe
// for every input set.

// condComponent is an earlier entry with a when and no forEach, as the walker records it.
type condComponent struct {
	terms    []celast.Expr // the top-level && terms of its when
	nullable bool          // its when can give null: an optional input read as it is
	pure     bool          // its terms read only the variables of the model (pureTerms)
}

// The switch of a feature is guarded the same way (go-kure/launcher#2072). A field that a feature
// requires holds a value only while the feature is on, so it, and the group as a whole, is read only
// where inputs.<feature>.enabled is known to be true. The sets of guarded and allowed names hold the
// id of an entry whose when holds, and "inputs.<feature>" for a switch that is true; an id holds no
// dot, so the two never meet.

// formScope is what the form scan knows about the entries of spec.components: the names that are not
// readable yet, the entries that have a when, and the names that the reading entry's own when already
// holds. groups are the inputs that are settings groups.
type formScope struct {
	notYet  map[string]bool
	conds   map[string]condComponent
	allowed map[string]bool
	groups  map[string]settingsGroup
	// pkg is set for a package document, which calls the `platform.` functions.
	pkg bool
	// secrets are the secrets a package declares.
	secrets map[string]bool
}

// settingsGroup is what the form scan knows of one input that is a settings group: its declared
// keys, whether it is a feature, and the fields of it that hold a value only while it is on.
type settingsGroup struct {
	feature  bool
	declared map[string]bool
	required map[string]bool
}

func settingsGroups(inputs map[string]oam.PropertySchema) map[string]settingsGroup {
	out := map[string]settingsGroup{}
	for name, s := range inputs {
		if !isSettingsGroup(s) {
			continue
		}
		g := settingsGroup{feature: s.EnabledByDefault != nil, declared: map[string]bool{}, required: map[string]bool{}}
		for key, field := range s.Properties {
			g.declared[key] = true
			// Required is how a model built without Load writes it.
			when := field.RequiredWhen
			if g.feature && key != switchField && (field.Required || when != nil && when.Key == switchField && when.Equals == true) {
				g.required[key] = true
			}
		}
		out[name] = g
	}
	return out
}

// scanState is the position of the scan: hidesInputs, hidesLocals, hidesComponents and hidesSecrets
// are true inside the scope of a loop or bind variable of that name, which hides the model's own,
// inComp inside a comprehension or a bind, where such a variable can hide a name of a test, and
// guarded holds the names that hold here.
type scanState struct {
	hidesInputs     bool
	hidesLocals     bool
	hidesComponents bool
	hidesSecrets    bool
	inComp          bool
	guarded         map[string]bool
}

// groupRead names the settings group that e reads, as `inputs.<group>` does.
func (f *formScope) groupRead(e celast.Expr, st scanState) (string, settingsGroup, bool) {
	if e.Kind() != celast.SelectKind || e.AsSelect().IsTestOnly() || e.AsSelect().Operand().Kind() != celast.IdentKind {
		return "", settingsGroup{}, false
	}
	// A leading dot names the global even where a loop or bind variable hides it.
	if id := e.AsSelect().Operand().AsIdent(); id != ".inputs" && (st.hidesInputs || id != "inputs") {
		return "", settingsGroup{}, false
	}
	name := e.AsSelect().FieldName()
	g, ok := f.groups[name]
	return name, g, ok
}

// switchOf gives "inputs.<feature>" for a term that is that feature's switch read alone. A
// comparison with true, or a local that holds the switch, is another term and guards nothing.
func (f *formScope) switchOf(term celast.Expr) (string, bool) {
	if term.Kind() != celast.SelectKind || term.AsSelect().IsTestOnly() || term.AsSelect().FieldName() != switchField {
		return "", false
	}
	name, g, ok := f.groupRead(term.AsSelect().Operand(), scanState{})
	return inputsPrefix + name, ok && g.feature
}

// guardText says where a value that the feature name requires may be read.
func guardText(name string) string {
	on := inputsPrefix + name + "." + switchField
	return "read it only where " + on + " is true: in the true branch of " + on + " ? a : b, right of !" + on +
		" || or of " + on + " &&, or below a when of a component or a trait that holds " + on
}

// refuseFieldRead says why a read of a field of a settings group is refused at st, or returns the
// empty string.
func (f *formScope) refuseFieldRead(name string, g settingsGroup, field string, st scanState) string {
	key := inputsPrefix + name
	if !g.required[field] || st.guarded[key] || f.allowed[key] {
		return ""
	}
	return key + "." + field + " is required only while the feature is on, so " + guardText(name)
}

// refuseGroupRead is refuseFieldRead for the group as a whole, which a read can take any field of.
func (f *formScope) refuseGroupRead(name string, g settingsGroup, st scanState) string {
	key := inputsPrefix + name
	if len(g.required) == 0 || st.guarded[key] || f.allowed[key] {
		return ""
	}
	return key + " as a whole holds " + strings.Join(slices.Sorted(maps.Keys(g.required)), ", ") +
		", required only while the feature is on, so " + guardText(name)
}

// refuseNullTest says why `inputs.<group> == null` is refused.
func refuseNullTest(name string, g settingsGroup) string {
	repair := "compare one of its keys with null"
	if g.feature {
		repair = "test " + inputsPrefix + name + "." + switchField
	}
	return inputsPrefix + name + " is always there, so it is never null: " + repair
}

// refuseKeyTest says why a test for the declared key of a group is refused.
func refuseKeyTest(name string, g settingsGroup, key string) string {
	repair := "compare " + inputsPrefix + name + "." + key + " with null"
	if g.feature {
		repair = "test " + inputsPrefix + name + "." + switchField
	}
	return strconv.Quote(key) + " is a declared key of " + inputsPrefix + name + ", which is always there: " + repair
}

// refuseComponentRead says why a read of components.<id> is refused at st, or returns the empty
// string.
func (f *formScope) refuseComponentRead(id string, st scanState) string {
	if f.notYet["components."+id] {
		return "components." + id + " is not readable here: a component reads only an earlier component, and never one with forEach"
	}
	c, ok := f.conds[id]
	if !ok {
		return ""
	}
	if !c.pure {
		return "components." + id + " is not readable here: its when reads a name other than inputs, self, locals and components, so no test can be shown to be the same condition"
	}
	if !st.guarded[id] && !f.allowed[id] {
		return "components." + id + " is not readable here: it has a when, so read it only in the true branch of a conditional whose test holds that when, or in a component whose own when holds it: for a whole value write (cond ? components." + id + ".name : null), and for text around a hole write (cond ? components." + id + ".name : 'none'), which gives 'none' when the component is skipped, because null in text is an error"
	}
	if c.nullable {
		return "components." + id + " has a when that can be null (an optional input): write it as a comparison, such as inputs.x == true, so the test is true or false"
	}
	return ""
}

// guardedBy returns guarded with every name added that holds where the test is true.
func (f *formScope) guardedBy(guarded map[string]bool, test celast.Expr) map[string]bool {
	out := f.allowedBy(andTerms(test))
	if out == nil {
		return guarded
	}
	maps.Copy(out, guarded)
	return out
}

// guardedByFalse is guardedBy for what runs only where the test is false, the right side of
// `test ||`: each term `!x` of the test is false, so x is true.
func (f *formScope) guardedByFalse(guarded map[string]bool, test celast.Expr) map[string]bool {
	for _, t := range operands(test, "_||_") {
		if t.Kind() == celast.CallKind && t.AsCall().FunctionName() == "!_" {
			guarded = f.guardedBy(guarded, t.AsCall().Args()[0])
		}
	}
	return guarded
}

// allowedBy returns the names that the terms have hold: the entries whose when they hold, and the
// switches among them. For the terms of a reading entry's own when, the reading entry is emitted only
// when they hold.
func (f *formScope) allowedBy(have []celast.Expr) map[string]bool {
	out := map[string]bool{}
	for id, c := range f.conds {
		if holdsAll(have, c.terms) {
			out[id] = true
		}
	}
	for _, term := range have {
		if key, ok := f.switchOf(term); ok {
			out[key] = true
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// andTerms is the top-level && terms of e: the operands of a chain of &&, whatever its shape.
func andTerms(e celast.Expr) []celast.Expr { return operands(e, "_&&_") }

// operands is the operands of a chain of the operator op, whatever its shape, and e itself where it
// is no such chain.
func operands(e celast.Expr, op string) []celast.Expr {
	if e.Kind() == celast.CallKind && e.AsCall().FunctionName() == op {
		var out []celast.Expr
		for _, a := range e.AsCall().Args() {
			out = append(out, operands(a, op)...)
		}
		return out
	}
	return []celast.Expr{e}
}

// holdsAll tells whether every want has an equal term in have.
func holdsAll(have, want []celast.Expr) bool {
	for _, w := range want {
		found := false
		for _, h := range have {
			if sameExpr(h, w) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// sameExpr tells whether two parsed expressions are the same text of CEL, ignoring ids and
// parentheses. Only identifiers, literals, selects, calls and lists compare; a comprehension, a map
// or a struct never equals anything, so a when built from one is no guard. The check stays on the
// side of refusing.
func sameExpr(a, b celast.Expr) bool {
	if a.Kind() != b.Kind() {
		return false
	}
	switch a.Kind() {
	case celast.IdentKind:
		return a.AsIdent() == b.AsIdent()
	case celast.LiteralKind:
		// 1 and 1.0 are equal in CEL and are not the same text: the type decides what an operator does.
		// The same holds for 0.0 and -0.0, which divide to different infinities.
		x, y := a.AsLiteral(), b.AsLiteral()
		if x.Type().TypeName() != y.Type().TypeName() {
			return false
		}
		if fx, ok := x.Value().(float64); ok {
			fy, _ := y.Value().(float64)
			return math.Float64bits(fx) == math.Float64bits(fy)
		}
		return x.Equal(y) == types.True
	case celast.SelectKind:
		x, y := a.AsSelect(), b.AsSelect()
		return x.FieldName() == y.FieldName() && x.IsTestOnly() == y.IsTestOnly() && sameExpr(x.Operand(), y.Operand())
	case celast.CallKind:
		x, y := a.AsCall(), b.AsCall()
		if x.FunctionName() != y.FunctionName() || x.IsMemberFunction() != y.IsMemberFunction() || len(x.Args()) != len(y.Args()) {
			return false
		}
		if x.IsMemberFunction() && !sameExpr(x.Target(), y.Target()) {
			return false
		}
		return sameExprs(x.Args(), y.Args())
	case celast.ListKind:
		x, y := a.AsList(), b.AsList()
		return len(x.OptionalIndices()) == 0 && len(y.OptionalIndices()) == 0 && sameExprs(x.Elements(), y.Elements())
	case celast.UnspecifiedExprKind, celast.MapKind, celast.StructKind, celast.ComprehensionKind:
		// Never equal: see above.
	}
	return false
}

func sameExprs(a, b []celast.Expr) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !sameExpr(a[i], b[i]) {
			return false
		}
	}
	return true
}

// nullScope is what mayBeNull knows of the names an expression reads: the declared type of each
// variable, and for a local of the model whether its own expression can give null. The checker types
// `inputs.db ? true : inputs.opt` as a plain bool, so the type of a local says nothing about null.
type nullScope struct {
	declared map[string]*cel.Type
	locals   map[string]bool
}

// mayBeNull tells whether the value of e can be null, which a build reads as false for a when and
// a conditional cannot read at all. It fails closed: only a bool literal, a required or defaulted
// input of a declared non-null type, a local whose expression is not null, a conditional of such,
// and an operator or a string test that always gives a bool are known not to be null. A comparison
// with null is such an operator.
func (n nullScope) mayBeNull(e celast.Expr) bool {
	switch e.Kind() {
	case celast.LiteralKind:
		return e.AsLiteral() == types.NullValue
	case celast.IdentKind, celast.SelectKind:
		name, ok := qualifiedName(e)
		if null, isLocal := n.locals[name]; isLocal {
			return null
		}
		t := n.declared[name]
		return !ok || t == nil || t.IsAssignableType(cel.NullType)
	case celast.CallKind:
		call := e.AsCall()
		args := call.Args()
		switch call.FunctionName() {
		case "_?_:_":
			return len(args) != 3 || n.mayBeNull(args[1]) || n.mayBeNull(args[2])
		case "_&&_", "_||_", "!_", "_==_", "_!=_", "_<_", "_<=_", "_>_", "_>=_", "@in",
			"startsWith", "endsWith", "contains", "matches",
			// platform.hasAPI and platform.hasClass of a package.
			hasAPIName, hasClassName:
			return false
		}
	case celast.UnspecifiedExprKind, celast.ListKind, celast.MapKind, celast.StructKind, celast.ComprehensionKind:
		// Not known to give a bool that is never null.
	}
	return true
}

// qualifiedName reads an identifier, or a chain of selects on one, as the dotted name the checker
// declares a variable under: `inputs.db`.
func qualifiedName(e celast.Expr) (string, bool) {
	switch e.Kind() {
	case celast.IdentKind:
		return strings.TrimPrefix(e.AsIdent(), "."), true
	case celast.SelectKind:
		sel := e.AsSelect()
		if sel.IsTestOnly() {
			return "", false
		}
		op, ok := qualifiedName(sel.Operand())
		return op + "." + sel.FieldName(), ok
	case celast.UnspecifiedExprKind, celast.CallKind, celast.LiteralKind, celast.ListKind, celast.MapKind, celast.StructKind, celast.ComprehensionKind:
		// Not a name.
	}
	return "", false
}

// holeRoot parses the one hole of src and returns its expression, as the form scan reads it.
func holeRoot(env *cel.Env, src string) (celast.Expr, error) {
	inner, err := scanHole(src)
	if err != nil {
		return nil, err
	}
	parsed, iss := env.Parse(inner)
	if iss != nil && iss.Err() != nil {
		return nil, iss.Err()
	}
	return parsed.NativeRep().Expr(), nil
}

// pureTerms tells whether every name the terms read is a variable of the model: inputs, self, locals
// or components, which a loop variable may not hide. A term that reads any other name, such as `bool`,
// which CEL reads as the type unless a loop variable of that name hides it, may mean one thing in the
// entry that owns the when and another in a reader, so no test can be shown to be the same condition.
func pureTerms(terms []celast.Expr) bool {
	pure := true
	for _, t := range terms {
		celast.PreOrderVisit(t, celast.NewExprVisitor(func(e celast.Expr) {
			switch e.Kind() {
			case celast.IdentKind:
				// `platform` of a package is the target of a question, which has one
				// answer in a build; no loop variable may take the name.
				name := strings.SplitN(strings.TrimPrefix(e.AsIdent(), "."), ".", 2)[0]
				// `secrets` of a package holds one value in a build, as an input does.
				if !scopeNames[name] && name != platformName && name != secretsName {
					pure = false
				}
			case celast.ComprehensionKind, celast.MapKind, celast.StructKind, celast.UnspecifiedExprKind:
				pure = false
			case celast.LiteralKind, celast.SelectKind, celast.CallKind, celast.ListKind:
			}
		}))
	}
	return pure
}
