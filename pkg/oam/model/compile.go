package model

import (
	"fmt"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"

	"cel.dev/cel-go/cel"
	celast "cel.dev/cel-go/common/ast"
	"cel.dev/cel-go/common/operators"
	"cel.dev/cel-go/common/types"
	"cel.dev/cel-go/ext"

	"github.com/go-kure/launcher/pkg/errors"
)

// compiledModel is the result of compiling the expressions of one model. In 2a it
// records the CEL types the expressions give. Evaluation comes later.
type compiledModel struct {
	// localTypes maps a local name to the type of its expression.
	localTypes map[string]*cel.Type
	// elemTypes maps the id of an entry of spec.components to the element type of its
	// forEach.in list.
	elemTypes map[string]*cel.Type
}

// localType returns the CEL type of a compiled local, as text. It is empty for an
// unknown local.
func (c *compiledModel) localType(name string) string {
	if t := c.localTypes[name]; t != nil {
		return t.String()
	}
	return ""
}

// elemType returns the CEL element type of an entry's forEach.in, as text. It is empty
// for an entry without forEach.
func (c *compiledModel) elemType(componentID string) string {
	if t := c.elemTypes[componentID]; t != nil {
		return t.String()
	}
	return ""
}

// compileModel compiles every expression of a loaded model in document order and
// returns the first failure, which wraps ErrInvalid and names the field. It does not
// evaluate anything.
//
// The scope of an expression is the inputs, `self.name` and `self.application`, and the
// locals that come before the expression in the document. The fields `when` and
// `forEach.in` see every local. They do not see a loop variable.
func compileModel(m *Model) (*compiledModel, error) {
	env, err := newEnv(scopeVariables(m)...)
	if err != nil {
		return nil, err
	}
	cm := &compiledModel{localTypes: map[string]*cel.Type{}, elemTypes: map[string]*cel.Type{}}

	declared := scopeTypes(m)
	notYet := make(map[string]bool, len(m.Spec.Locals))
	for _, v := range m.Spec.Locals {
		notYet[v.Name] = true
	}
	for i, v := range m.Spec.Locals {
		path := "spec.locals[" + strconv.Itoa(i) + "].expr"
		out, err := compileHole(env, path, v.Expr, notYet, declared)
		if err != nil {
			return nil, err
		}
		cm.localTypes[v.Name] = out
		declared["locals."+v.Name] = out
		delete(notYet, v.Name)
		if env, err = env.Extend(cel.Variable("locals."+v.Name, out)); err != nil {
			return nil, errors.Wrapf(err, "model: declare local %q", v.Name)
		}
	}

	for i, p := range m.Spec.Components {
		base := "spec.components[" + strconv.Itoa(i) + "]"
		if p.When != "" {
			out, err := compileHole(env, base+".when", p.When, nil, declared)
			if err != nil {
				return nil, err
			}
			if out.Kind() != types.BoolKind {
				return nil, invalid(base+".when", "must give a bool, got %s", out)
			}
		}
		if p.ForEach != nil {
			out, err := compileHole(env, base+".forEach.in", p.ForEach.In, nil, declared)
			if err != nil {
				return nil, err
			}
			if out.Kind() != types.ListKind {
				return nil, invalid(base+".forEach.in", "must give a list, got %s", out)
			}
			cm.elemTypes[p.ID] = out.Parameters()[0]
		}
		for j, t := range p.Traits {
			if t.When == "" {
				continue
			}
			path := base + ".traits[" + strconv.Itoa(j) + "].when"
			out, err := compileHole(env, path, t.When, nil, declared)
			if err != nil {
				return nil, err
			}
			if out.Kind() != types.BoolKind {
				return nil, invalid(path, "must give a bool, got %s", out)
			}
		}
	}
	return cm, nil
}

// scopeTypes maps `inputs.<name>`, `inputs.<feature>.enabled`, `self.name`,
// `self.application`, `self.selector` and `self.namespace` to their CEL types. A qualified name is one
// variable, so a comprehension over `inputs.tags` sees the type of the schema.
func scopeTypes(m *Model) map[string]*cel.Type {
	declared := make(map[string]*cel.Type, len(m.Spec.Inputs))
	for name, schema := range m.Spec.Inputs {
		declared["inputs."+name] = inputType(schema)
		if schema.EnabledByDefault != nil {
			// The switch of a feature is never null, so a `when` may be that read alone.
			declared["inputs."+name+"."+switchField] = cel.BoolType
		}
	}
	declared["self.name"] = cel.StringType
	declared["self.application"] = cel.StringType
	declared["self.selector"] = cel.MapType(cel.StringType, cel.StringType)
	declared["self.namespace"] = cel.StringType
	return declared
}

// scopeVariables declares the variables of scopeTypes. The names are sorted so the
// environment does not depend on map order.
func scopeVariables(m *Model) []cel.EnvOption {
	return variables(scopeTypes(m))
}

// variables declares each name of declared, in sorted order.
func variables(declared map[string]*cel.Type) []cel.EnvOption {
	names := make([]string, 0, len(declared))
	for name := range declared {
		names = append(names, name)
	}
	sort.Strings(names)
	vars := make([]cel.EnvOption, 0, len(names))
	for _, name := range names {
		vars = append(vars, cel.Variable(name, declared[name]))
	}
	return vars
}

// isNullLiteral reports whether e is the literal null.
func isNullLiteral(e celast.Expr) bool {
	return e.Kind() == celast.LiteralKind && e.AsLiteral() == types.NullValue
}

// compileHole compiles the one `${ }` hole in src and returns the type it gives.
// notYet holds the names of the locals that are not computed at this site. declared
// maps each variable name to its declared type.
//
// No site compiled here is a property, so none of them takes an optional value.
//
// The checker rebuilds a list or map type without its nullable wrapper, so the output
// type of `inputs.tags` is a plain list. An expression that is exactly one reference
// to a declared variable therefore gives the declared type, which keeps the null.
// Every other expression gives the type the checker reports.
func compileHole(env *cel.Env, path, src string, notYet map[string]bool, declared map[string]*cel.Type) (*cel.Type, error) {
	inner, err := scanHole(src)
	if err != nil {
		return nil, invalid(path, "%s", err)
	}
	_, out, err := checkHole(env, path, inner, &formScope{notYet: notYet}, declared, false)
	return out, err
}

// What a refusal says about leaving a property out.
const (
	nullBesideOptionalText = "one branch of a condition gives null and the other an optional value"
	optionalResultText     = "the result is an optional value, which a document cannot hold: write .orValue(x) to give it a default"
	nestedOptionalText     = "the result holds an optional value inside a list or a map, which a document cannot hold: write .orValue(x) there, or make the optional value the result of the whole hole"
	leaveOutHint           = "to leave the property out, write optional.none() in place of null, and optional.of(x) for the value, as in optional.of({...}) for a mapping"
)

// checkHole parses, form-checks and type-checks the CEL source inner of one hole. It
// returns the checked expression, for a program, and the type as compileHole defines it.
//
// property says the hole is the whole value of a property. Only there may it give an
// optional value, and the type returned is then the type of what that value holds.
func checkHole(env *cel.Env, path, inner string, forms *formScope, declared map[string]*cel.Type, property bool) (*cel.Ast, *cel.Type, error) {
	parsed, iss := env.Parse(inner)
	if iss != nil && iss.Err() != nil {
		return nil, nil, invalid(path, "%s", iss.Err())
	}
	if msg := refuseForm(parsed, forms); msg != "" {
		return nil, nil, invalid(path, "%s", msg)
	}
	checked, iss := env.Check(parsed)
	if iss != nil && iss.Err() != nil {
		if msg := unknownInput(parsed, declared); msg != "" {
			return nil, nil, invalid(path, "%s", msg)
		}
		if property && refusesNullBranch(iss) {
			return nil, nil, invalid(path, "%s\n%s", iss.Err(), leaveOutHint)
		}
		return nil, nil, invalid(path, "%s", iss.Err())
	}
	if selectsFromOptional(checked.NativeRep()) {
		return nil, nil, invalid(path, "a field or a key of an optional value is not available in expressions: take the value with .orValue(x) or .value() first")
	}
	if nullBesideOptional(checked.NativeRep()) {
		say := optionalResultText
		if property {
			say = "write optional.none() to leave the property out and optional.of({...}) for the value"
		}
		return nil, nil, invalid(path, "%s: %s", nullBesideOptionalText, say)
	}
	out := checked.OutputType()
	if property && isOptional(out) && !holdsOptional(out.Parameters()[0]) {
		out = out.Parameters()[0]
	}
	if holdsOptional(out) {
		if property && !isOptional(out) {
			return nil, nil, invalid(path, "%s", nestedOptionalText)
		}
		return nil, nil, invalid(path, "%s", optionalResultText)
	}
	if kind := holdsOpaque(out); kind != "" {
		return nil, nil, invalid(path, "the result is or holds %s, which a document cannot hold: write string(value)", kind)
	}
	if parsesAsOtherType(checked.NativeRep()) {
		return nil, nil, invalid(path, "the type given to json.parse and yaml.parse is list or map, written as such: for another type, parse the text without it and convert the value, as in int(json.parse(x).value())")
	}
	if root := checked.NativeRep().Expr(); root.Kind() == celast.IdentKind {
		if t := declared[root.AsIdent()]; t != nil {
			return checked, t, nil
		}
	}
	return checked, out, nil
}

// refusesNullBranch reports whether iss refuses a conditional one branch of which is null.
func refusesNullBranch(iss *cel.Issues) bool {
	for _, e := range iss.Errors() {
		args, ok := strings.CutPrefix(e.Message, "found no matching overload for '"+operators.Conditional+"' applied to '(")
		if !ok {
			continue
		}
		// The first argument is the condition.
		_, branches, _ := strings.Cut(args, ", ")
		if strings.HasPrefix(branches, "null, ") || strings.HasSuffix(branches, ", null)'") {
			return true
		}
	}
	return false
}

// nullBesideOptional reports whether a conditional of the checked expression, at any
// depth, has one branch of type null and one of an optional type. CEL takes that, and
// where the null comes first types the whole as null, so nothing later sees that the
// other branch gives a value a document cannot hold.
func nullBesideOptional(checked *celast.AST) bool {
	found := false
	celast.PreOrderVisit(checked.Expr(), celast.NewExprVisitor(func(e celast.Expr) {
		if e.Kind() != celast.CallKind || e.AsCall().FunctionName() != operators.Conditional {
			return
		}
		args := e.AsCall().Args()
		a, b := checked.GetType(args[1].ID()), checked.GetType(args[2].ID())
		found = found || a.Kind() == types.NullTypeKind && isOptional(b) || b.Kind() == types.NullTypeKind && isOptional(a)
	}))
	return found
}

// maxNamedInputs is how many inputs a refusal of an unknown one lists.
const maxNamedInputs = 8

// unknownInput says which `inputs.<name>` of parsed names no input, and which inputs
// there are. It is "" where parsed reads no such name. CEL says of one only that
// `inputs` is undeclared, because every input is one variable with a dotted name.
func unknownInput(parsed *cel.Ast, declared map[string]*cel.Type) string {
	unknown, hidden := "", false
	celast.PreOrderVisit(parsed.NativeRep().Expr(), celast.NewExprVisitor(func(e celast.Expr) {
		// A macro such as cel.bind may name a variable of its own `inputs`.
		if e.Kind() == celast.ComprehensionKind {
			c := e.AsComprehension()
			hidden = hidden || slices.Contains([]string{c.IterVar(), c.IterVar2(), c.AccuVar()}, "inputs")
		}
		if unknown != "" || e.Kind() != celast.SelectKind {
			return
		}
		operand, name := e.AsSelect().Operand(), e.AsSelect().FieldName()
		if operand.Kind() == celast.IdentKind && operand.AsIdent() == "inputs" && declared["inputs."+name] == nil {
			unknown = name
		}
	}))
	if unknown == "" || hidden {
		return ""
	}
	var names []string
	for _, variable := range slices.Sorted(maps.Keys(declared)) {
		// `inputs.<feature>.enabled` is the switch of an input, not an input.
		if name, ok := strings.CutPrefix(variable, "inputs."); ok && !strings.Contains(name, ".") {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return fmt.Sprintf("%q is no input of this document, which declares none", unknown)
	}
	more := ""
	if len(names) > maxNamedInputs {
		more = fmt.Sprintf(" and %d more", len(names)-maxNamedInputs)
		names = names[:maxNamedInputs]
	}
	return fmt.Sprintf("%q is no input of this document: the inputs are %s%s", unknown, strings.Join(names, ", "), more)
}

// holdsOptional reports whether a value of type t is or holds an optional value.
func holdsOptional(t *cel.Type) bool {
	return isOptional(t) || slices.ContainsFunc(t.Parameters(), holdsOptional)
}

// holdsOpaque names what a value of type t is or holds that lives inside one expression: a
// quantity or an address. It is "" where t holds neither.
func holdsOpaque(t *cel.Type) string {
	if t.Kind() == types.OpaqueKind {
		switch t.TypeName() {
		case quantityType.TypeName():
			return "a quantity"
		case ext.IPType.TypeName():
			return "an IP address"
		case ext.CIDRType.TypeName():
			return "a CIDR"
		}
	}
	for _, p := range t.Parameters() {
		if kind := holdsOpaque(p); kind != "" {
			return kind
		}
	}
	return ""
}

func isOptional(t *cel.Type) bool {
	return t.Kind() == types.OpaqueKind && t.TypeName() == "optional_type"
}

// selectsFromOptional reports whether the checked expression reads .field or [k] of a value
// whose type is optional. cel-go gives no value there for a key that is absent, so it has the
// silent default of the optional syntax that scanForm refuses. It is decided on the type, so it
// holds for a variable of a bind or a loop too. A value of type dyn is not known to be optional.
func selectsFromOptional(checked *celast.AST) bool {
	found := false
	celast.PreOrderVisit(checked.Expr(), celast.NewExprVisitor(func(e celast.Expr) {
		var operand celast.Expr
		switch {
		case e.Kind() == celast.SelectKind:
			operand = e.AsSelect().Operand()
		case e.Kind() == celast.CallKind && e.AsCall().FunctionName() == operators.Index:
			operand = e.AsCall().Args()[0]
		default:
			return
		}
		found = found || isOptional(checked.GetType(operand.ID()))
	}))
	return found
}

// parsesAsOtherType reports whether the checked expression gives json.parse or yaml.parse a
// second argument that is not list or map written as such. No text parses to the other types
// that cel-go takes there, such as a timestamp, and the number 1 has one type by its text.
func parsesAsOtherType(checked *celast.AST) bool {
	found := false
	celast.PreOrderVisit(checked.Expr(), celast.NewExprVisitor(func(e celast.Expr) {
		if e.Kind() != celast.CallKind {
			return
		}
		call := e.AsCall()
		if fn := call.FunctionName(); (fn != "json.parse" && fn != "yaml.parse") || len(call.Args()) != 2 {
			return
		}
		found = found || !namesListOrMap(checked, call.Args()[1])
	}))
	return found
}

// namesListOrMap reports whether e is the name list or map and stands for that type, which it
// does not where a bind or loop variable of that name hides it.
func namesListOrMap(checked *celast.AST, e celast.Expr) bool {
	if e.Kind() != celast.IdentKind {
		return false
	}
	kinds := map[string]types.Kind{"list": types.ListKind, "map": types.MapKind}
	kind, ok := kinds[e.AsIdent()]
	t := checked.GetType(e.ID())
	return ok && t.Kind() == types.TypeKind && len(t.Parameters()) == 1 && t.Parameters()[0].Kind() == kind
}

// optionalSyntax is the refusal of .?key, [?key], [?x] and {?k: v}.
const optionalSyntax = "optional syntax (.?key, [?key]) is not available in expressions: a field that nobody wrote is null, so write x.key == null ? 'x' : x.key, and for a key of parsed data 'key' in m ? m.key : 'x'"

// refuseForm reads a parsed expression for the forms that the type check cannot name.
// It returns the first reason, or the empty string.
//
// The optional syntax is refused. It reads a field as absent only when the map lacks the key,
// and an input field that nobody wrote is present and null, so it would give null where the
// author wrote a default, and the default for a misspelled key.
//
// has() is refused. An input is a qualified variable and not a map field, so has() has
// nothing to test. A model tests an optional input and a declared field of an object with
// `== null`, and a key an object does not declare with `'key' in inputs.obj`.
//
// A read of a local that is not computed yet (a later local, or the local itself) would
// otherwise fail as an undeclared `locals`, which hides the cause. The walk follows the
// scope of a bind or comprehension variable named `locals`, which hides the model's
// locals the way the checker does: the range and the initializer of a comprehension are
// outside it, the condition, the step and (for the accumulator) the result are inside.
//
// A read of an earlier entry of spec.components that has a when is refused unless the when
// holds there (guard.go).
func refuseForm(parsed *cel.Ast, forms *formScope) string {
	return scanForm(parsed.NativeRep().Expr(), scanState{}, forms)
}

// scanForm walks e from the position st.
func scanForm(e celast.Expr, st scanState, forms *formScope) string {
	if e == nil {
		return ""
	}
	first := func(exprs ...celast.Expr) string {
		for _, x := range exprs {
			if msg := scanForm(x, st, forms); msg != "" {
				return msg
			}
		}
		return ""
	}
	switch e.Kind() {
	case celast.SelectKind:
		if forms.pkg && !e.AsSelect().IsTestOnly() && forms.declaredSecretRead(e, st) {
			return ""
		}
		sel := e.AsSelect()
		if sel.IsTestOnly() {
			return "has() is not available in expressions: compare an optional input or a declared field of an object input with null (inputs.x == null, inputs.obj.key == null), and test a key the object does not declare with 'key' in inputs.obj"
		}
		op := sel.Operand()
		if !st.hidesLocals && op.Kind() == celast.IdentKind && op.AsIdent() == "locals" && forms.notYet[sel.FieldName()] {
			return "locals." + sel.FieldName() + " is not computed yet: a local reads inputs and earlier locals only"
		}
		// A leading dot names the global even where a loop or bind variable hides it.
		if op.Kind() == celast.IdentKind && (op.AsIdent() == ".components" || !st.hidesComponents && op.AsIdent() == "components") {
			if msg := forms.refuseComponentRead(sel.FieldName(), st); msg != "" {
				return msg
			}
		}
		if name, g, ok := forms.groupRead(op, st); ok {
			// A field of the group: the group itself is not read.
			return forms.refuseFieldRead(name, g, sel.FieldName(), st)
		}
		if name, g, ok := forms.groupRead(e, st); ok {
			return forms.refuseGroupRead(name, g, st)
		}
		return first(op)
	case celast.CallKind:
		call := e.AsCall()
		if fn := call.FunctionName(); fn == operators.OptSelect || fn == operators.OptIndex {
			return optionalSyntax
		}
		if call.IsMemberFunction() {
			if t := call.Target(); !forms.pkg && t.Kind() == celast.IdentKind && t.AsIdent() == platformName && questionName(call.FunctionName()) {
				return platformName + "." + call.FunctionName() + " is read only by a package: a model gets the answer as a property"
			}
			if msg := first(call.Target()); msg != "" {
				return msg
			}
		}
		if args := call.Args(); call.FunctionName() == "_?_:_" && len(args) == 3 {
			// The true branch runs only when the test is true, so it may read every component whose
			// when the test holds. A test inside the body of a comprehension or a bind grants
			// none: a loop or bind variable there can hide a name the test reads. The range and the initial
			// value (a bind's initializer) run outside that scope and grant as usual.
			yes := st
			if !st.inComp {
				yes.guarded = forms.guardedBy(st.guarded, args[0])
			}
			if msg := scanForm(args[0], st, forms); msg != "" {
				return msg
			}
			if msg := scanForm(args[1], yes, forms); msg != "" {
				return msg
			}
			return scanForm(args[2], st, forms)
		}
		args := call.Args()
		switch fn := call.FunctionName(); {
		case (fn == "_&&_" || fn == "_||_") && len(args) == 2:
			// The right side runs only where the left one has not decided the result. As above, a
			// test inside the body of a comprehension or a bind grants nothing.
			right := st
			if !st.inComp {
				if fn == "_&&_" {
					right.guarded = forms.guardedBy(st.guarded, args[0])
				} else {
					right.guarded = forms.guardedByFalse(st.guarded, args[0])
				}
			}
			if msg := scanForm(args[0], st, forms); msg != "" {
				return msg
			}
			return scanForm(args[1], right, forms)
		case (fn == "_==_" || fn == "_!=_") && len(args) == 2:
			for i := range args {
				if name, g, ok := forms.groupRead(args[i], st); ok && isNullLiteral(args[1-i]) {
					return refuseNullTest(name, g)
				}
			}
		case (fn == operators.In || fn == operators.Index) && len(args) == 2:
			// `'key' in inputs.g` and `inputs.g['key']` name one field where the key is written.
			of, keyed := args[0], args[1]
			if fn == operators.In {
				of, keyed = args[1], args[0]
			}
			name, g, ok := forms.groupRead(of, st)
			if !ok || keyed.Kind() != celast.LiteralKind {
				break
			}
			key, isString := keyed.AsLiteral().(types.String)
			if !isString {
				break
			}
			if fn == operators.Index {
				return forms.refuseFieldRead(name, g, string(key), st)
			}
			if g.declared[string(key)] {
				return refuseKeyTest(name, g, string(key))
			}
			return ""
		}
		return first(args...)
	case celast.ListKind:
		if len(e.AsList().OptionalIndices()) > 0 {
			return optionalSyntax
		}
		return first(e.AsList().Elements()...)
	case celast.MapKind:
		for _, entry := range e.AsMap().Entries() {
			me := entry.AsMapEntry()
			if me.IsOptional() {
				return optionalSyntax
			}
			if msg := first(me.Key(), me.Value()); msg != "" {
				return msg
			}
		}
	case celast.StructKind:
		for _, field := range e.AsStruct().Fields() {
			f := field.AsStructField()
			if f.IsOptional() {
				return optionalSyntax
			}
			if msg := first(f.Value()); msg != "" {
				return msg
			}
		}
	case celast.IdentKind:
		// Every use of secrets but the read of a declared name ends here.
		if forms.pkg && isSecrets(e, st) {
			return forms.refuseSecrets()
		}
	case celast.UnspecifiedExprKind, celast.LiteralKind:
		// A leaf holds no sub-expression to scan.
	case celast.ComprehensionKind:
		c := e.AsComprehension()
		if msg := first(c.IterRange(), c.AccuInit()); msg != "" {
			return msg
		}
		hides := func(name string) bool { return c.IterVar() == name || c.IterVar2() == name || c.AccuVar() == name }
		inLoop := scanState{hidesInputs: st.hidesInputs || hides("inputs"), hidesLocals: st.hidesLocals || hides("locals"), hidesComponents: st.hidesComponents || hides("components"), hidesSecrets: st.hidesSecrets || hides(secretsName), inComp: true, guarded: st.guarded}
		inResult := scanState{hidesInputs: st.hidesInputs || c.AccuVar() == "inputs", hidesLocals: st.hidesLocals || c.AccuVar() == "locals", hidesComponents: st.hidesComponents || c.AccuVar() == "components", hidesSecrets: st.hidesSecrets || c.AccuVar() == secretsName, inComp: true, guarded: st.guarded}
		if msg := scanForm(c.LoopCondition(), inLoop, forms); msg != "" {
			return msg
		}
		if msg := scanForm(c.LoopStep(), inLoop, forms); msg != "" {
			return msg
		}
		return scanForm(c.Result(), inResult, forms)
	}
	return ""
}
