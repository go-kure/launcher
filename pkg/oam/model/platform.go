package model

import (
	"slices"
	"strconv"
	"strings"

	"cel.dev/cel-go/cel"
	celast "cel.dev/cel-go/common/ast"
	"cel.dev/cel-go/common/types"
	"cel.dev/cel-go/common/types/ref"
	"cel.dev/cel-go/interpreter"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// This file is the four questions an expression of a package asks of the cluster
// it is built for (docs/kurel/design.md §5.3, go-kure/launcher#2071). A model
// has none: it gets the answer as a property. Every argument is a literal string,
// so what a package asks is known without values; the one exception is the class
// input `platform.domain` takes, whose values are a closed list of aliases.

// Platform answers what an expression of a package asks of the cluster it is
// built for. Its answers do not change during an expansion. A nil Platform is a
// cluster that states nothing.
type Platform interface {
	// HasAPI says whether the cluster serves a group, group/version or
	// group/version/Kind.
	HasAPI(api string) bool
	// HasClass says whether it has a class of the type kind and, with an alias,
	// one that serves it.
	HasClass(kind, alias string) bool
	// Domain is the domain of the route class that an `expose` without `classType`
	// takes for alias, "" the default one. An error says the cluster cannot tell
	// which class that is, and stops the build also where the expression gives a
	// default.
	Domain(alias string) (string, bool, error)
	// Fact is what is stated for a fact, a custom one as "custom.<name>".
	Fact(name string) (string, bool)
}

const (
	platformName = "platform"
	hasAPIName   = "hasAPI"
	hasClassName = "hasClass"
	domainName   = "domain"
	factName     = "fact"

	customPrefix = "custom/"
)

// platformQuestion gives the name of the function an expression calls, when it is
// one of the four.
func platformQuestion(function string) (string, bool) {
	name, ok := strings.CutPrefix(function, platformName+".")
	return name, ok && questionName(name)
}

// questionName says whether name is that of one of the four questions.
func questionName(name string) bool {
	return name == hasAPIName || name == hasClassName || name == domainName || name == factName
}

// platformFunctions declares the four functions. They have no binding: the
// decorator of a program puts a node in the place of each call.
func platformFunctions() []cel.EnvOption {
	function := func(name string, out *cel.Type, arities ...int) cel.EnvOption {
		var overloads []cel.FunctionOpt
		for _, n := range arities {
			args := slices.Repeat([]*cel.Type{cel.StringType}, n)
			id := platformName + "_" + name + strings.Repeat("_string", n)
			overloads = append(overloads, cel.Overload(id, args, out))
		}
		return cel.Function(platformName+"."+name, overloads...)
	}
	return []cel.EnvOption{
		function(hasAPIName, cel.BoolType, 1),
		function(hasClassName, cel.BoolType, 1, 2),
		function(domainName, cel.StringType, 1, 2),
		function(factName, cel.StringType, 1, 2),
	}
}

// platformCallsOf returns, by the id of its node, the text of each question of
// the expression at path, or what is wrong with one. inputs are the declarations
// of the package.
func platformCallsOf(path string, ast *cel.Ast, inputs map[string]oam.PropertySchema) (map[int64]string, error) {
	calls := map[int64]string{}
	var refused error
	walkScope(ast.NativeRep().Expr(), func(e celast.Expr, _ globalName) bool {
		if refused != nil {
			return false
		}
		if e.Kind() != celast.CallKind {
			return true
		}
		name, ok := platformQuestion(e.AsCall().FunctionName())
		if !ok {
			return true
		}
		text, err := checkQuestion(name, e.AsCall().Args(), inputs)
		if err != nil {
			refused = invalid(path, "%s", err)
			return false
		}
		calls[e.ID()] = text
		return true
	})
	return calls, refused
}

// checkQuestion holds the arguments of one question to the lists they come from,
// and returns the call as it is written.
func checkQuestion(name string, args []celast.Expr, inputs map[string]oam.PropertySchema) (string, error) {
	call := platformName + "." + name
	written := make([]string, len(args))
	literals := make([]string, len(args))
	literal := make([]bool, len(args))
	for i, arg := range args {
		if arg.Kind() == celast.LiteralKind {
			s, ok := arg.AsLiteral().(types.String)
			literals[i], literal[i] = string(s), ok
		}
		written[i] = "'" + literals[i] + "'"
		if literal[i] {
			continue
		}
		if i > 0 || name != domainName {
			return "", errors.Errorf("%s: an argument is a literal string, so that what a package asks is known without its values", call)
		}
		input, err := routeClassInput(arg, inputs)
		if err != nil {
			return "", err
		}
		written[i] = input
	}
	text := call + "(" + strings.Join(written, ", ") + ")"
	switch name {
	case hasAPIName:
		if parts := strings.Split(literals[0], "/"); len(parts) > 3 || slices.Contains(parts, "") {
			return "", errors.Errorf("%s: %q is not a group, group/version or group/version/Kind", text, literals[0])
		}
	case hasClassName:
		if !slices.Contains(oam.ClassTypes(), literals[0]) {
			return "", errors.Errorf("%s: launcher has no class type %q; a class is one of %s", text, literals[0], strings.Join(oam.ClassTypes(), ", "))
		}
		if len(args) == 2 {
			return text, checkAliasOf(text, literals[1], literals[0])
		}
	case domainName:
		if literal[0] {
			return text, checkAliasOf(text, literals[0], oam.RouteClassTypes()...)
		}
	case factName:
		custom, isCustom := strings.CutPrefix(literals[0], customPrefix)
		wellKnown := slices.ContainsFunc(oam.WellKnownFacts(), func(f oam.WellKnownFact) bool { return f.Name == literals[0] })
		if !wellKnown && (!isCustom || custom == "") {
			return "", errors.Errorf("%s: there is no well-known fact %q; a fact of your own is custom/<name>", text, literals[0])
		}
	}
	return text, nil
}

// checkAliasOf refuses an alias that no class of the kinds takes.
func checkAliasOf(text, alias string, kinds ...string) error {
	var takes []string
	for _, a := range oam.ClassAliases() {
		if slices.ContainsFunc(a.APIKinds, func(k string) bool { return slices.Contains(kinds, k) }) {
			takes = append(takes, a.Name)
		}
	}
	if slices.Contains(takes, alias) {
		return nil
	}
	return errors.Errorf("%s: a class of %s takes no alias %q: write one of %s", text, strings.Join(kinds, " or "), alias, strings.Join(takes, ", "))
}

// routeClassInput returns e as written, when it is a read of an input of type
// class whose classes have a domain.
func routeClassInput(e celast.Expr, inputs map[string]oam.PropertySchema) (string, error) {
	fields := inputPathOfExpr(e)
	if fields == nil {
		return "", errors.New("platform.domain takes a literal alias or an input of type class")
	}
	written := inputsPrefix + strings.Join(fields, ".")
	schema := inputSchema(fields, inputs)
	if schema.Type != oam.PropertyTypeClass {
		return "", errors.Errorf("platform.domain(%s): %s is no input of type class", written, written)
	}
	if slices.ContainsFunc(schema.Of, func(kind string) bool { return !slices.Contains(oam.RouteClassTypes(), kind) }) {
		return "", errors.Errorf("platform.domain(%s): %s has no domain: a domain is that of a class of %s", written, written, strings.Join(oam.RouteClassTypes(), " or "))
	}
	return written, nil
}

// platformDecorator puts in the place of each question a node that asks the
// Platform of the evaluation. calls is the text of each question by the id of its
// node.
func platformDecorator(calls map[int64]string) interpreter.InterpretableDecorator {
	return func(i interpreter.Interpretable) (interpreter.Interpretable, error) {
		if call, ok := i.(interpreter.InterpretableCall); ok {
			if text, ok := calls[call.ID()]; ok {
				return &platformAsk{InterpretableCall: call, text: text}, nil
			}
		}
		return i, nil
	}
}

// platformAsk is one question of an expression. It is a replacement node, as
// those of charge.go.
type platformAsk struct {
	interpreter.InterpretableCall
	text string
}

func (e *platformAsk) Eval(a interpreter.Activation) ref.Val {
	return interpreter.EvalActivation(a, e.Exec)
}

func (e *platformAsk) Exec(f *interpreter.ExecutionFrame) ref.Val {
	return execCall(f, e, func(vals []ref.Val) ref.Val {
		budget := budgetOf(f)
		out := e.answer(budget.platform, vals)
		e.note(budget.asked, out)
		return out
	})
}

// note adds the question and its answer to asked, where that is given and does not
// hold them yet. A question with no answer, which an `||` can pass over, is
// "(none)".
func (e *platformAsk) note(asked *[]ConditionRead, answer ref.Val) {
	if asked == nil {
		return
	}
	read := ConditionRead{Name: e.text, Value: "(none)"}
	switch v := answer.(type) {
	case types.Bool:
		read.Value = strconv.FormatBool(bool(v))
	case types.String:
		read.Value = "'" + string(v) + "'"
	}
	if !slices.Contains(*asked, read) {
		*asked = append(*asked, read)
	}
}

// answer asks p, which is nil for a cluster that states nothing. A domain and a
// fact that p does not have are the default of the call, and a refusal without
// one.
func (e *platformAsk) answer(p Platform, vals []ref.Val) ref.Val {
	// A class input the values leave unset is null: the default class.
	arg := func(i int) string {
		if i >= len(vals) {
			return ""
		}
		s, _ := vals[i].(types.String)
		return string(s)
	}
	name, _ := platformQuestion(e.Function())
	switch name {
	case hasAPIName:
		return types.Bool(p != nil && p.HasAPI(arg(0)))
	case hasClassName:
		return types.Bool(p != nil && p.HasClass(arg(0), arg(1)))
	case domainName:
		if p != nil {
			domain, ok, err := p.Domain(arg(0))
			if err != nil {
				return refuse(errors.Wrap(err, e.text))
			}
			if ok {
				return types.String(domain)
			}
		}
		if len(vals) == 2 {
			return vals[1]
		}
		err := errors.Errorf("%s: the platform file has no domain for it: a Gateway or IngressClass class has one by its one wildcard hostname, or by `preferred`; or give a default as a second argument", e.text)
		// Where no route class serves the alias, the class is missing; one that
		// serves it and has no domain lacks a setting instead.
		alias := arg(0)
		// The lookup only picks the error: a Platform that records what the
		// expressions ask is asked past its record.
		quiet := p
		if recorder, ok := p.(interface{ Unrecorded() Platform }); ok {
			quiet = recorder.Unrecorded()
		}
		serves := func(kind string) bool { return quiet != nil && quiet.HasClass(kind, alias) }
		if alias != "" && !slices.ContainsFunc(oam.RouteClassTypes(), serves) {
			err = oam.NewMissingClassError(oam.RouteClassTypes(), alias, err)
		}
		return refuse(err)
	}
	if p != nil {
		custom, isCustom := strings.CutPrefix(arg(0), customPrefix)
		fact := arg(0)
		if isCustom {
			fact = "custom." + custom
		}
		if value, ok := p.Fact(fact); ok {
			return types.String(value)
		}
	}
	if len(vals) == 2 {
		return vals[1]
	}
	return refusef("%s: the platform file has no fact %s; or give a default as a second argument", e.text, arg(0))
}
