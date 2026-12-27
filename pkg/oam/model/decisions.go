package model

import (
	"encoding/json"
	"reflect"
	"slices"
	"strconv"

	"github.com/go-kure/launcher/pkg/oam"
)

// This file is the record of an expansion of a package: what decided each
// condition of its components and traits, and which checks passed. Recording
// reads values after an expression ran; it adds no evaluation and no cost.

// Decisions is what the conditions of one expansion of a package read, and the
// checks that passed. Package.Expand fills it where PackageBuild.Decided is set.
type Decisions struct {
	// Components holds one record for each component built and one for each
	// entry that gave none.
	Components []DecidedComponent
	// Checks are the checks of the package, in document order.
	Checks []PassedCheck
}

// DecidedComponent is what decided one component.
type DecidedComponent struct {
	// ID is the entry and Name the component it gave, "" for an entry that gave
	// none.
	ID, Name string
	// Reads are those of the entry's `when` and `forEach`.
	Reads []ConditionRead
	// Traits are the traits of the component that have a `when`.
	Traits []DecidedTrait
}

// DecidedTrait is one trait with a `when`, added to its component or left out.
type DecidedTrait struct {
	// Type is as the package writes it. Nth is 0 where the entry has no other
	// trait of that type, else the number of this one among them, from 1.
	Type string
	Nth  int
	// When is the condition as written.
	When  string
	Added bool
	Reads []ConditionRead
}

// ConditionRead is one thing a condition read. Name is an input, a local, a
// member of either or a platform question, as the expression writes it. Value is
// how it prints: a boolean, a number, `not set`, what a platform question gave,
// its default included (`(none)` where it gave nothing), and a text that is one of the
// input's `enum` values or class aliases are printed; any other text is `(text)`
// or `(empty text)`, and a list or a map is its number of entries.
type ConditionRead struct{ Name, Value string }

// PassedCheck is a check that held.
type PassedCheck struct{ Path, Message string }

// decide is eval of a condition that appends to into, where given, what the
// expression read: its inputs, its locals, and the platform questions it asked.
// A name the expression holds is listed also where the evaluation did not reach
// it; a question is listed only where it was asked.
func (c *Compiled) decide(path string, sc Scope, keepNulls bool, into *[]ConditionRead) (any, error) {
	var asked []ConditionRead
	if into != nil {
		sc.asked = &asked
	}
	var val any
	var err error
	if keepNulls {
		val, _, err = c.eval(path, sc, true)
	} else {
		val, _, err = c.Eval(path, sc)
	}
	if err != nil || into == nil {
		return val, err
	}
	s := c.sites[path]
	// Two questions can be written alike, so a read is new by its name and value.
	add := func(r ConditionRead) {
		if !slices.Contains(*into, r) {
			*into = append(*into, r)
		}
	}
	for _, fields := range s.inputChains {
		add(c.inputRead(fields, sc.Inputs))
	}
	for _, fields := range s.localChains {
		add(ConditionRead{Name: "locals." + joinInputPath(fields), Value: printedValue(below(sc.Locals, fields), oam.PropertySchema{})})
	}
	for _, r := range asked {
		add(r)
	}
	return val, nil
}

// inputRead is the read of the input at fields, no field for `inputs` whole.
func (c *Compiled) inputRead(fields []string, inputs map[string]any) ConditionRead {
	value := below(inputs, fields)
	if len(fields) == 0 {
		return ConditionRead{Name: "inputs", Value: printedValue(value, oam.PropertySchema{})}
	}
	return ConditionRead{Name: inputsPrefix + joinInputPath(fields), Value: printedValue(value, inputSchema(fields, c.pkg.inputs))}
}

// below is the value of group at the field path fields, nil where there is none.
func below(group map[string]any, fields []string) any {
	var value any = group
	for _, field := range fields {
		inner, _ := value.(map[string]any)
		value = inner[field]
	}
	return value
}

// printedValue is how value, declared by schema, prints in a ConditionRead. A
// free text is not printed: it can be a password that the build writes nowhere.
func printedValue(value any, schema oam.PropertySchema) string {
	if oam.IsNullValue(value) {
		return "not set"
	}
	if number, ok := value.(json.Number); ok {
		return number.String()
	}
	v := reflect.ValueOf(value)
	switch {
	case v.Kind() == reflect.Bool:
		return strconv.FormatBool(v.Bool())
	case v.CanInt():
		return strconv.FormatInt(v.Int(), 10)
	case v.CanUint():
		return strconv.FormatUint(v.Uint(), 10)
	case v.CanFloat():
		return strconv.FormatFloat(v.Float(), 'g', -1, 64)
	case v.Kind() == reflect.String:
		switch text := v.String(); {
		case text == "":
			return "(empty text)"
		case declaredText(schema, text):
			return "'" + text + "'"
		}
	case v.Kind() == reflect.Map, v.Kind() == reflect.Slice && v.Type().Elem().Kind() != reflect.Uint8:
		if v.Len() == 1 {
			return "(1 entry)"
		}
		return "(" + strconv.Itoa(v.Len()) + " entries)"
	}
	return "(text)"
}

// declaredText says whether schema itself lists text: an `enum` value, or an
// alias of a class.
func declaredText(schema oam.PropertySchema, text string) bool {
	if slices.ContainsFunc(schema.Enum, func(v any) bool { return v == text }) {
		return true
	}
	if schema.Type != oam.PropertyTypeClass {
		return false
	}
	aliases, err := oam.ClassSchemaAliases(schema)
	return err == nil && slices.Contains(aliases, text)
}

// nthTrait is DecidedTrait.Nth of traits[j].
func nthTrait(traits []ComponentTrait, j int) int {
	nth, all := 0, 0
	for i, t := range traits {
		if t.Type != traits[j].Type {
			continue
		}
		all++
		if i <= j {
			nth++
		}
	}
	if all < 2 {
		return 0
	}
	return nth
}
