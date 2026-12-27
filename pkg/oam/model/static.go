package model

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"cel.dev/cel-go/cel"
	celast "cel.dev/cel-go/common/ast"
	"cel.dev/cel-go/common/operators"
	"cel.dev/cel-go/common/types"

	"github.com/go-kure/launcher/pkg/oam"
)

// This file reads from the expressions of a package what can be said of them
// without running them (go-kure/launcher#2081).

// Question is one question that the expressions of a package ask the platform,
// read from their text.
type Question struct {
	// Function is hasAPI, hasClass, domain or fact, as in platform.<function>.
	Function string
	// Args are the literals the question names: an API; a class type and an
	// alias, "" for none; the alias of a domain; or a fact, a custom one as
	// custom/<name>. A default that the call gives is not part of them.
	Args []string
	// Input is the path of the input of type class that names the alias of a
	// domain, as Possible writes one, or "". Args then holds "".
	Input string
	// HasDefault says that every call of the question gives a default.
	HasDefault bool
}

func (q Question) key() string {
	return q.Function + "\x00" + strings.Join(q.Args, "\x00") + "\x00" + q.Input
}

// questionsOf reads the questions of an expression that platformCallsOf has
// accepted.
func questionsOf(ast *cel.Ast) []Question {
	var out []Question
	walkScope(ast.NativeRep().Expr(), func(e celast.Expr, _ globalName) bool {
		if e.Kind() != celast.CallKind {
			return true
		}
		name, ok := platformQuestion(e.AsCall().FunctionName())
		if !ok {
			return true
		}
		args := e.AsCall().Args()
		q := Question{Function: name, Args: make([]string, 1)}
		if literal, ok := stringLiteral(args[0]); ok {
			q.Args[0] = literal
		} else {
			q.Input = joinInputPath(inputPathOfExpr(args[0]))
		}
		switch name {
		case hasClassName:
			alias := ""
			if len(args) == 2 {
				alias, _ = stringLiteral(args[1])
			}
			q.Args = append(q.Args, alias)
		case domainName, factName:
			q.HasDefault = len(args) == 2
		}
		out = append(out, q)
		return true
	})
	return out
}

func stringLiteral(e celast.Expr) (string, bool) {
	if e.Kind() != celast.LiteralKind {
		return "", false
	}
	s, ok := e.AsLiteral().(types.String)
	return string(s), ok
}

// Questions are the questions the expressions of the package ask the platform,
// each once, by function and then by what they name. Those of an entry that a
// condition switches off are among them.
func (p *Package) Questions() []Question {
	found := map[string]Question{}
	for _, path := range slices.Sorted(maps.Keys(p.compiled.sites)) {
		for _, q := range p.compiled.sites[path].questions {
			if seen, ok := found[q.key()]; ok {
				q.HasDefault = q.HasDefault && seen.HasDefault
			}
			found[q.key()] = q
		}
	}
	var out []Question
	for _, key := range slices.Sorted(maps.Keys(found)) {
		q := found[key]
		q.Args = slices.Clone(q.Args)
		out = append(out, q)
	}
	return out
}

// possibility is what an expression can come to, as far as its shape says.
type possibility struct {
	values, inputs []string
	bounded        bool
}

// possibilityOf bounds three shapes: a string literal, a conditional of two
// bounded branches, and a read of a class input. The condition is not judged, so
// a branch that can never be taken counts. Every other expression is not bounded.
func possibilityOf(e celast.Expr, inputs map[string]oam.PropertySchema) possibility {
	if literal, ok := stringLiteral(e); ok {
		return possibility{values: []string{literal}, bounded: true}
	}
	if e.Kind() == celast.CallKind && e.AsCall().FunctionName() == operators.Conditional {
		args := e.AsCall().Args()
		then, other := possibilityOf(args[1], inputs), possibilityOf(args[2], inputs)
		if !then.bounded || !other.bounded {
			return possibility{}
		}
		return possibility{values: union(then.values, other.values), inputs: union(then.inputs, other.inputs), bounded: true}
	}
	if fields := inputPathOfExpr(e); fields != nil && inputSchema(fields, inputs).Type == oam.PropertyTypeClass {
		return possibility{inputs: []string{joinInputPath(fields)}, bounded: true}
	}
	return possibility{}
}

// union is a followed by what b adds, each once.
func union(a, b []string) []string {
	out := slices.Clone(a)
	for _, s := range b {
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

// inputSchema is the declaration of the input that fields names, the input first
// and then the fields below it, and the zero schema where there is none.
func inputSchema(fields []string, inputs map[string]oam.PropertySchema) oam.PropertySchema {
	schema := inputs[fields[0]]
	for _, field := range fields[1:] {
		// Only an object has fields: `properties` on another type declares nothing.
		if schema.Type != oam.PropertyTypeObject {
			return oam.PropertySchema{}
		}
		// A key that an open map does not declare has the map's entry schema.
		schema, _ = member(schema, field)
	}
	return schema
}

// joinInputPath writes an input and the fields below it with dots, a key that
// holds a dot or a bracket, or is "*", quoted in brackets, so that two inputs
// never share a path.
func joinInputPath(fields []string) string {
	if len(fields) == 0 {
		return ""
	}
	out := fields[0]
	for _, key := range fields[1:] {
		if key == "*" || strings.ContainsAny(key, ".[") {
			out += "[" + strconv.Quote(key) + "]"
		} else {
			out += "." + key
		}
	}
	return out
}

// splitInputPath undoes joinInputPath.
func splitInputPath(path string) []string {
	var fields []string
	for path != "" {
		if rest, ok := strings.CutPrefix(path, "["); ok {
			quoted, err := strconv.QuotedPrefix(rest)
			if err != nil {
				return nil
			}
			key, err := strconv.Unquote(quoted)
			if err != nil {
				return nil
			}
			fields = append(fields, key)
			path = strings.TrimPrefix(rest[len(quoted):], "]")
		} else {
			i := strings.IndexAny(path, ".[")
			if i < 0 {
				return append(fields, path)
			}
			fields = append(fields, path[:i])
			path = path[i:]
		}
		path = strings.TrimPrefix(path, ".")
	}
	return fields
}

// InputSchema is a copy of the declaration of the input at path, as Possible and
// Question write one. A key of an open map has the map's entry schema. It is the
// zero schema where nothing is declared there.
func (p *Package) InputSchema(path string) oam.PropertySchema {
	fields := splitInputPath(path)
	if len(fields) == 0 {
		return oam.PropertySchema{}
	}
	return inputSchema(fields, p.inputs).Clone()
}

// ClassInputs are copies of the declarations of type class among the inputs, at
// any depth, by path. The items of a list are written "[]" after it, and the
// entries of an open map ".*".
func (p *Package) ClassInputs() map[string]oam.PropertySchema {
	out := map[string]oam.PropertySchema{}
	var walk func(path string, s oam.PropertySchema)
	walk = func(path string, s oam.PropertySchema) {
		if s.Type == oam.PropertyTypeClass {
			out[path] = s.Clone()
			return
		}
		for key, child := range s.Properties {
			walk(joinInputPath([]string{path, key}), child)
		}
		if s.Items != nil {
			walk(path+"[]", *s.Items)
		}
		if s.AdditionalPropertiesSchema != nil {
			walk(path+".*", *s.AdditionalPropertiesSchema)
		}
	}
	for name, s := range p.inputs {
		walk(name, s)
	}
	return out
}

// Possible is what the expression at path can come to, as far as its shape says:
// the literal strings, and the class inputs, with the fields below them, whose
// value it can be. bounded is false, and both are empty, for a path that holds
// no expression and for one that is none of a string literal, a conditional of
// bounded branches and a read of a class input. A path is written as a refusal
// writes it, such as "spec.components[0].properties.storage.class".
func (p *Package) Possible(path string) (values, inputs []string, bounded bool) {
	s := p.compiled.sites[path]
	if s == nil {
		return nil, nil, false
	}
	return slices.Clone(s.possible.values), slices.Clone(s.possible.inputs), s.possible.bounded
}
