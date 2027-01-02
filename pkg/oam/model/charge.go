package model

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"cel.dev/cel-go/cel"
	"cel.dev/cel-go/common/cost"
	"cel.dev/cel-go/common/types"
	"cel.dev/cel-go/common/types/ref"
	"cel.dev/cel-go/common/types/traits"
	"cel.dev/cel-go/ext"
	"cel.dev/cel-go/interpreter"

	"github.com/go-kure/launcher/pkg/errors"
)

// The class of this file is the one of equality.go: a cel-go path must be charged by the size
// of the value it walks or builds, not by the node that holds it (go-kure/launcher#1461).
// cel-go charges a call by the length of its operands and observes the cost after the call
// returns, so a value that many places share, or a call that builds a big output from small
// operands, ran below the cost limit.
//
// chargeDecorator closes the class with one rule. Every call result and every identifier read
// is charged against the budget of the comparisons: a string or bytes value costs one step for
// each 1,024 bytes, and no string, bytes value, list or map may hold more than maxValueSize
// bytes or elements. Reading a list or map costs nothing more, because cel-go charges a call by
// the element count of its operands where it knows the overload.
//
// Three calls copy what their operands hold and pay for it themselves (go-kure/launcher#1706).
// cel-go charges a sort or a reverse one step when the type does not pick one overload. A reverse
// of a list pays one step for each element. A sort of n keys pays n times the number of bits of n,
// about n log2 n, which is the number of comparisons it makes and each comparison reads values.
// The keys of sort and sortBy also cost the bytes of the string and bytes elements they hold: a
// sort compares them by content and cel-go counts each as one element. A format copies the strings
// inside its argument list, which no read has charged, so it pays the most it can print, one step
// for each 1,024 bytes. sort and format pay before they
// run, so a call that fails after it worked is paid for too. reverse pays after it ran: it cannot
// fail on a list, and one copy holds at most maxValueSize elements.
//
// The calls that build a big output from small operands check it before they build it: join
// (equality.go), replace and lists.range, which cel-go caps itself. indexOf, lastIndexOf and
// matches check the work of their loops before they run. testdata/celenv1-charges.txt names a
// class for every function of the pinned environment, and TestBudgetCoversEveryCallThatTakesAList
// runs each one that takes a list.
//
// `&&`, `||`, the conditional and a comprehension are no calls, so no node of them is wrapped and
// they stay lazy: a wrapped result is charged only when its node ran.

// maxValueSize is the largest string or bytes value in bytes, and the largest list or map in
// elements, that one value may hold. It is the cost limit of one hole.
const maxValueSize = maxExpressionCost

// chargeStopMessage is the text of a stop by the charge. siteError reads it.
const chargeStopMessage = "a value holds more than 1000000 bytes or elements, or the reads of values spent the budget"

// chargeStop ends the evaluation at once, as cel-go does for its own cost limit
// (interpreter/runtimecost.go: an EvalCancelledError raised from an observer). cel-go recovers
// the panic in (*prog).Eval (cel/program.go) and returns it as the error of Eval, so no panic
// leaves the evaluation. An error value would not stop it: all() keeps reading after an error.
func chargeStop() ref.Val {
	panic(interpreter.EvalCancelledError{Cause: interpreter.CostLimitExceeded, Message: chargeStopMessage})
}

// charge spends the size of v on the budget and stops the evaluation when v is too large or
// the budget is gone. scan adds the bytes of the string and bytes elements of a list.
func (b *compareBudget) charge(v ref.Val, scan bool) ref.Val {
	n := 0
	switch x := v.(type) {
	case types.String:
		n = len(x)
	case types.Bytes:
		n = len(x)
	case traits.Lister:
		sz, ok := x.Size().(types.Int)
		if !ok {
			return v
		}
		if sz > maxValueSize {
			return chargeStop()
		}
		if scan {
			for i := types.IntZero; i < sz; i++ {
				n += scalarSize(x.Get(i))
			}
		}
	case traits.Mapper:
		if sz, ok := x.Size().(types.Int); ok && sz > maxValueSize {
			return chargeStop()
		}
		return v
	default:
		return v
	}
	if n > maxValueSize && !scan {
		return chargeStop()
	}
	if b.left -= n / compareBytesPerStep; b.left < 0 {
		return chargeStop()
	}
	return v
}

// pay spends steps on the budget and stops the evaluation when the budget is gone.
func (b *compareBudget) pay(steps int) {
	if b.left -= steps; b.left < 0 {
		chargeStop()
	}
}

// chargeDecorator wraps every call and every identifier read, so that the result is charged.
func chargeDecorator(i interpreter.Interpretable) (interpreter.Interpretable, error) {
	switch x := i.(type) {
	case interpreter.InterpretableCall:
		var call interpreter.InterpretableCall = x
		switch x.Function() {
		case "replace":
			call = &budgetedReplace{InterpretableCall: x}
		case "sort", "@sortByAssociatedKeys":
			call = &budgetedSort{InterpretableCall: x}
		case "indexOf", "lastIndexOf":
			call = &budgetedSearch{InterpretableCall: x}
		case "matches":
			call = &budgetedMatches{InterpretableCall: x}
		case "format":
			call = &budgetedFormat{InterpretableCall: x}
		case "sha256":
			call = &budgetedHash{InterpretableCall: x}
		case "containsIP":
			if x.OverloadID() == "" {
				call = &budgetedContains{InterpretableCall: x, text: "cidr_contains_ip_string", call: celContainsIP}
			}
		case "containsCIDR":
			if x.OverloadID() == "" {
				call = &budgetedContains{InterpretableCall: x, text: "cidr_contains_cidr_string", call: celContainsCIDR}
			}
		case "json.encode", "yaml.encode":
			call = &budgetedEncode{InterpretableCall: x}
		case "json.parse", "yaml.parse":
			call = &budgetedParse{InterpretableCall: x}
		case "regex.extract", "regex.extractAll", "regex.replace":
			call = &budgetedRegex{InterpretableCall: x}
		case "math.@max", "math.@min":
			if len(x.Args()) == 1 {
				call = &budgetedExtremum{InterpretableCall: x}
			}
		case "timestamp":
			call = &writtenOffsetTime{InterpretableCall: x}
		case "getFullYear", "getMonth", "getDayOfYear", "getDate", "getDayOfMonth",
			"getDayOfWeek", "getHours", "getMinutes", "getSeconds", "getMilliseconds":
			// with one operand: the zone is UTC, or the value is a duration
			if len(x.Args()) == 2 {
				call = &fixedZoneGetter{InterpretableCall: x}
			}
		}
		return &chargedCall{InterpretableCall: call}, nil
	case interpreter.InterpretableAttribute:
		// The planner decorates a relative attribute twice: xs[0] hands the already decorated node
		// of xs to the decorator again. A second wrapper would charge the same read twice, so a
		// node that this decorator made is returned as it is. The guard is
		// TestChargeReadOfAnIndexedElementIsChargedOnce: without it 8,000 reads of a string of
		// 100,000 bytes spend 1,552,000 steps of the 1,000,000 budget and fail, and one wrapper
		// spends 776,000.
		if _, done := i.(*chargedAttr); done {
			return i, nil
		}
		return &chargedAttr{InterpretableAttribute: x, fac: interpreter.NewAttributeFactory(nil, x.Adapter(), nil)}, nil
	}
	// cel-go plans or and orValue as nodes of types it does not export, which are no calls and
	// report no cost. TestOptionalChoicesSpendTheBudget fails when the names change.
	switch fmt.Sprintf("%T", i) {
	case "*cel.evalOptionalOr", "*cel.evalOptionalOrValue":
		if node, ok := i.(interpreter.InterpretableV2); ok {
			return &chargedChoice{node}, nil
		}
	}
	return i, nil
}

// chargedChoice is or or orValue of an optional value. It runs one operand and, only where
// that has no value, the other, so a chain of them does work that no operand pays for: each
// node pays one step.
type chargedChoice struct{ interpreter.InterpretableV2 }

func (c *chargedChoice) Exec(f *interpreter.ExecutionFrame) ref.Val {
	budgetOf(f).pay(1)
	return c.InterpretableV2.Exec(f)
}

func (c *chargedChoice) Eval(a interpreter.Activation) ref.Val {
	return interpreter.EvalActivation(a, c.Exec)
}

// A wrapper embeds the node it wraps, and runs that node's own Exec, which reports the cost
// cel-go reports to the cost tracker of the frame. The replacement nodes below do not run cel-go's
// Exec, so each reports its own cost (execCall in equality.go).
type chargedCall struct {
	interpreter.InterpretableCall
}

func (c *chargedCall) Exec(f *interpreter.ExecutionFrame) ref.Val {
	v := c.InterpretableCall.Exec(f)
	b := budgetOf(f)
	// the reverse of a list, which cel-go charges one step where the receiver may be a string too;
	// the reverse of a string gives a string, which is charged by its bytes below
	if list, ok := v.(traits.Lister); ok && c.Function() == "reverse" {
		if sz, ok := list.Size().(types.Int); ok {
			b.pay(int(sz))
		}
	}
	return b.charge(v, false)
}

func (c *chargedCall) Eval(a interpreter.Activation) ref.Val {
	return interpreter.EvalActivation(a, c.Exec)
}

type chargedAttr struct {
	interpreter.InterpretableAttribute
	fac interpreter.AttributeFactory // makes the qualifier of a key; the type of the object is not read
}

func (c *chargedAttr) Exec(f *interpreter.ExecutionFrame) ref.Val {
	return budgetOf(f).charge(c.InterpretableAttribute.Exec(f), false)
}

// cel-go reads the key of an index, as in m[k], through the Qualify of the key attribute, and never
// through its Exec: attrQualify (interpreter/attributes.go) resolves the attribute, makes a qualifier
// of the value and applies it. The key is hashed at every lookup, so it is charged here, as Exec
// charges a read. This is the same three steps as attrQualify with one charge between them, so
// the key is resolved once and the cost cel-go reports does not change. Every attribute kind
// qualifies this way: an identifier, a conditional of attributes such as m[c ? k : k] (the planner
// builds it from the bare attributes of its branches, so no wrapper of a branch ever runs) and
// a relative attribute such as m[(xs + [])[0]] (the call wrapper charges the list, never the
// string that is picked from it).
func (c *chargedAttr) Qualify(vars interpreter.Activation, obj any) (any, error) {
	qual, err := c.keyQualifier(vars)
	if err != nil {
		return nil, err
	}
	return qual.Qualify(vars, obj)
}

func (c *chargedAttr) QualifyIfPresent(vars interpreter.Activation, obj any, presenceOnly bool) (any, bool, error) {
	qual, err := c.keyQualifier(vars)
	if err != nil {
		return nil, false, err
	}
	return qual.QualifyIfPresent(vars, obj, presenceOnly)
}

func (c *chargedAttr) keyQualifier(vars interpreter.Activation) (interpreter.Qualifier, error) {
	key, err := c.InterpretableAttribute.Resolve(vars)
	if err != nil {
		return nil, err
	}
	budgetOf(vars).charge(c.Adapter().NativeToValue(key), false)
	return c.fac.NewQualifier(nil, c.ID(), key, c.IsOptional())
}

func (c *chargedAttr) Eval(a interpreter.Activation) ref.Val {
	return interpreter.EvalActivation(a, c.Exec)
}

// budgetedReplace is replace with the size of its result checked before it is built. cel-go calls
// strings.Replace and charges the result after it exists, so two operands of 100,000 and 2,000
// bytes built 200,000,000 bytes. The result has the length of the string plus, for each replaced
// occurrence, the length of the new text less the length of the old. The node evaluates its own
// operands, as budgetedJoin does, and gives the result that cel-go gives.
type budgetedReplace struct {
	interpreter.InterpretableCall
}

func (e *budgetedReplace) Eval(a interpreter.Activation) ref.Val {
	return interpreter.EvalActivation(a, e.Exec)
}

func (e *budgetedReplace) Exec(f *interpreter.ExecutionFrame) ref.Val {
	return execCall(f, e, e.run)
}

func (e *budgetedReplace) run(vals []ref.Val) ref.Val {
	str, ok1 := vals[0].(types.String)
	old, ok2 := vals[1].(types.String)
	repl, ok3 := vals[2].(types.String)
	n := types.Int(-1)
	ok4 := true
	if len(vals) == 4 {
		n, ok4 = vals[3].(types.Int)
	}
	if !ok1 || !ok2 || !ok3 || !ok4 {
		return types.NewErr("no such overload: %v.replace", vals[0].Type())
	}
	count := strings.Count(string(str), string(old))
	if n >= 0 && types.Int(count) > n {
		count = int(n)
	}
	if len(str)+count*(len(repl)-len(old)) > maxValueSize {
		return chargeStop()
	}
	return types.String(strings.Replace(string(str), string(old), string(repl), int(n)))
}

// budgetedSearch is indexOf and lastIndexOf with the work of the search checked before it runs.
// cel-go runs two nested loops over the runes of the string and of the search text and charges the
// product of the two lengths at a tenth of a step each, but it observes that cost only after the
// call returns, so a string of 1,000,000 bytes and a search text of 500,000 ran 250 billion
// comparisons before it stopped. The node evaluates its own operands, as budgetedReplace does,
// refuses the search that cel-go would refuse once it had run, and gives the result that cel-go
// gives (ext/strings.go, indexOfOffset and lastIndexOfOffset). It covers these two functions
// only.
type budgetedSearch struct {
	interpreter.InterpretableCall
}

func (e *budgetedSearch) Eval(a interpreter.Activation) ref.Val {
	return interpreter.EvalActivation(a, e.Exec)
}

func (e *budgetedSearch) Exec(f *interpreter.ExecutionFrame) ref.Val {
	return execCall(f, e, e.run)
}

func (e *budgetedSearch) run(vals []ref.Val) ref.Val {
	str, ok1 := vals[0].(types.String)
	sub, ok2 := vals[1].(types.String)
	last := e.Function() == "lastIndexOf"
	off := types.Int(0)
	ok3 := true
	if len(vals) == 3 {
		off, ok3 = vals[2].(types.Int)
	} else if last {
		off = types.Int(utf8.RuneCountInString(string(str)) - 1)
	}
	if !ok1 || !ok2 || !ok3 {
		return types.NewErr("no such overload: %v.%s", vals[0].Type(), e.Function())
	}
	runes, subrunes := utf8.RuneCountInString(string(str)), utf8.RuneCountInString(string(sub))
	if float64(runes)*float64(subrunes)*cost.StringTraversalCostFactor > maxExpressionCost {
		panic(interpreter.EvalCancelledError{Cause: interpreter.CostLimitExceeded, Message: "a search over more characters than the cost limit allows"})
	}
	if last && len(vals) == 2 {
		// without an offset, cel-go answers the empty text and a text longer than the string first
		if len(sub) == 0 {
			return types.Int(runes)
		}
		if len(str) < len(sub) {
			return types.IntNegOne
		}
	}
	return searchRunes([]rune(string(str)), []rune(string(sub)), int(off), last)
}

// budgetedMatches is matches, in its member and its global form, with the work of the match
// checked before it runs. cel-go compiles the pattern and runs the match, and charges the length of
// the string, plus one, at a tenth of a step each, times the length of the pattern at a quarter of
// a step each, but it observes that cost only after the call returns. A pattern that an input
// holds is not charged when it is read, so a string of 100,000 bytes and a pattern of 40,000 ran
// for minutes before the evaluation stopped. The node refuses the match that cel-go would refuse
// once it had run, and runs the rest as cel-go does (common/types/string.go, Match).
type budgetedMatches struct {
	interpreter.InterpretableCall
}

func (e *budgetedMatches) Eval(a interpreter.Activation) ref.Val {
	return interpreter.EvalActivation(a, e.Exec)
}

func (e *budgetedMatches) Exec(f *interpreter.ExecutionFrame) ref.Val {
	return execCall(f, e, func(vals []ref.Val) ref.Val { return e.run(budgetOf(f), vals) })
}

func (e *budgetedMatches) run(b *compareBudget, vals []ref.Val) ref.Val {
	str, ok1 := vals[0].(types.String)
	pat, ok2 := vals[1].(types.String)
	if !ok1 || !ok2 {
		return types.NewErr("no such overload: %v.matches", vals[0].Type())
	}
	b.payMatch(string(str), string(pat), 0)
	return str.Match(pat)
}

// budgetedFormat is format with the size of its result checked before it is built. cel-go prints
// every clause into a string and charges the result after it exists, so a list of 150 references to
// a string of 400,000 bytes built 60,000,000 bytes, and a shared nested list printed once for each
// value it holds (go-kure/launcher#1462). The node evaluates its own operands once, as budgetedReplace
// does, adds the most each argument can print, and stops when that bound passes maxValueSize. It
// then pays the bound, before cel-go prints: cel-go copies each argument into the result clause by
// clause, so a format that fails on a later clause has copied and has no result to charge. The
// result is cel-go's own: the node runs `s.format(a)` as a program of the same environment, without
// this decorator, on the operands it already holds. The bound is loose, so a format whose result
// is within the slack of maxValueSize can be refused though it would fit (printer.bound).
type budgetedFormat struct {
	interpreter.InterpretableCall
}

func (e *budgetedFormat) Eval(a interpreter.Activation) ref.Val {
	return interpreter.EvalActivation(a, e.Exec)
}

func (e *budgetedFormat) Exec(f *interpreter.ExecutionFrame) ref.Val {
	return execCall(f, e, func(vals []ref.Val) ref.Val { return e.run(f, vals) })
}

func (e *budgetedFormat) run(f *interpreter.ExecutionFrame, vals []ref.Val) ref.Val {
	// Operands that are no string and list are given to cel-go as they are, which refuses them at once
	// with its own error text and builds nothing, so the cost it reports is its own.
	if str, ok := vals[0].(types.String); ok {
		if list, ok := vals[1].(traits.Lister); ok {
			b := budgetOf(f)
			bound, found := formatBound(str, list, b)
			b.pay(bound / compareBytesPerStep)
			// format prints no quantity and no address, cel-go prints no optional value and walks
			// a map in no fixed order, so a map that holds two of them would give one of two
			// errors. A quantity or an address is refused here, after the whole walk.
			if found.opaque != "" {
				return refusef("format: a %s value cannot be printed: write string(value)", found.opaque)
			}
			// cel-go prints any key, also a list, whose text it builds again at each map that
			// holds it, outside the budget. Only the key types of CEL are printed.
			if found.keyType != "" {
				return keyTypeError(found.keyType)
			}
			// cel-go sorts the entries of a map by the printed keys, so two keys that print
			// alike would keep the order in which the map was read.
			if found.alikeKeys {
				return refusef("format: a map holds two keys that print alike, so it has no one printed form")
			}
		}
	}
	prog, err := formatProgram()
	if err != nil {
		return types.NewErr("model: build the format program: %v", err)
	}
	out, _, err := prog.Eval(map[string]any{"s": vals[0], "a": vals[1]})
	if err != nil {
		return types.NewErr("%s", err.Error())
	}
	return out
}

// formatProgram is `s.format(a)` in the environment of the model without the charge decorator. It
// is built once.
var formatProgram = sync.OnceValues(func() (cel.Program, error) {
	env, err := newEnv(cel.Variable("s", cel.DynType), cel.Variable("a", cel.DynType))
	if err != nil {
		return nil, err
	}
	ast, iss := env.Compile("s.format(a)")
	if iss.Err() != nil {
		return nil, iss.Err()
	}
	return env.Program(ast)
})

// formatBound gives the most that the clauses of str over the arguments in list can print, and
// stops the evaluation when that passes maxValueSize or the walk spends the budget. It is the length of the format string plus the
// most each argument can print (printer.bound). A %x or %X prints two characters for each byte of a
// string or bytes argument, so a format string that holds an x or an X counts those arguments twice,
// which is above the real size when the x is only text. A clause with a precision (cel-go allows up
// to 100 digits), %f (six decimals), %b or %o prints a number in up to 130 bytes, so a format
// string with such a clause counts every number that wide.
func formatBound(str types.String, list traits.Lister, budget *compareBudget) (total int, found unprintable) {
	factor := 1
	if strings.ContainsAny(string(str), "xX") {
		factor = 2
	}
	pr := printer{factor: factor, scalar: 20, budget: budget, found: &found}
	if hasWideClause(string(str)) {
		pr.scalar = 130
	}
	total = len(str)
	sz, ok := list.Size().(types.Int)
	if !ok {
		return total, found
	}
	for i := types.IntZero; i < sz; i++ {
		pr.bound(list.Get(i), &total)
	}
	return total, found
}

// unprintable is what the walk of bound finds that format does not print: a quantity or an
// address; a map key of a type that CEL does not allow for a key; and two keys of one map that
// print alike. opaque and keyType name one such type each, the first by name so that the order of
// a map does not choose it.
type unprintable struct {
	opaque    string
	keyType   string
	alikeKeys bool
}

// key records the type of a map key and reports whether the key is a string.
func (u *unprintable) key(k ref.Val) bool {
	switch k.(type) {
	case types.String:
		return true
	case types.Int, types.Uint, types.Bool:
	default:
		if name := k.Type().TypeName(); u.keyType == "" || name < u.keyType {
			u.keyType = name
		}
	}
	return false
}

// keyTypeError is the refusal of a map key of the type named.
func keyTypeError(name string) ref.Val {
	write := "use a string, an int, a uint or a bool as the key"
	switch name {
	case types.DoubleType.TypeName(), types.TimestampType.TypeName(), types.DurationType.TypeName():
		write = "write string(key)"
	}
	return refusef("format: a map key of type %s cannot be printed: %s", name, write)
}

// printAlike reports whether two of the keys of a map print as one text, as a string, an int, a
// uint and a bool can. format refuses a key of another type before this answer is read.
func printAlike(keys []ref.Val) bool {
	seen := make(map[string]bool, len(keys))
	for _, k := range keys {
		var text string
		switch x := k.(type) {
		case types.String:
			text = string(x)
		case types.Int:
			text = strconv.FormatInt(int64(x), 10)
		case types.Uint:
			text = strconv.FormatUint(uint64(x), 10)
		case types.Bool:
			text = strconv.FormatBool(bool(x))
		default:
			continue
		}
		if seen[text] {
			return true
		}
		seen[text] = true
	}
	return false
}

// add adds n to *total and stops the evaluation when that passes maxValueSize. The stop is after
// each addition, so the sum cannot wrap an int of 32 bits.
func (p printer) add(total *int, n int) {
	if *total += n; *total > maxValueSize {
		chargeStop()
	}
}

// printer holds what the walk of bound needs about one format string: factor is how many
// characters a byte of a string or bytes argument prints, scalar is the most a number prints,
// budget is the steps of the evaluation, of which the walk spends one for each value it reads, and
// found records what the walk reads that format has no one text for.
type printer struct {
	factor, scalar int
	budget         *compareBudget
	found          *unprintable
}

// hasWideClause reports whether str holds a clause that prints a number in more than 20 bytes: a
// precision (%.100f, which prints 20 digits, a point and 100 more), %f (20 digits and 6 decimals),
// %b (64 digits and a sign) or %o (22 digits and a sign). The scan skips %% and reads only the
// clause that follows a %, so a point in plain text does not count.
func hasWideClause(str string) bool {
	for i := 0; i < len(str); i++ {
		if str[i] != '%' || i+1 == len(str) {
			continue
		}
		i++
		if c := str[i]; c == '.' || c == 'b' || c == 'f' || c == 'o' {
			return true
		}
	}
	return false
}

// bound adds to *total the most that v can print as one argument of format. A string or bytes
// value prints its own length (factor times it for %x), a double at most 420 bytes (%.100f of
// 1e308), a timestamp, a duration and a type at most 64, every other scalar at most scalar, and
// each element of a list or entry of a map 4 more for its separators, 6 for a map entry, whose
// value can be an empty list or map that prints its two brackets and holds nothing else.
// cel-go v0.31.0 and v0.32.0 print a value inside a list or map as they print it alone (stringFormatterV2,
// strings version 5), so the walk adds no quotes.
// A list or map is walked as a tree, and the walk spends one step of the budget of the evaluation
// for each value it reads and stops the evaluation when the budget is gone, so a shared nest, which
// holds many more values than it has elements, is never walked in full, and neither is a loop of
// calls that walk the same nest. The walk stops at the addition that passes maxValueSize (add).
// TestFormatBoundIsAnUpperBound compares the bound with what cel-go prints, so a cel-go that prints
// more fails it.
func (p printer) bound(v ref.Val, total *int) {
	if p.budget.left--; p.budget.left < 0 {
		chargeStop()
	}
	switch x := v.(type) {
	case types.String:
		p.add(total, p.factor*len(x))
	case types.Bytes:
		p.add(total, p.factor*len(x))
	case types.Double:
		p.add(total, 420)
	case quantityValue, ext.IP, ext.CIDR:
		if name := v.Type().TypeName(); p.found.opaque == "" || name < p.found.opaque {
			p.found.opaque = name
		}
		p.add(total, p.scalar)
	case types.Timestamp, types.Duration, *types.Type:
		p.add(total, 64)
	case traits.Lister:
		sz, ok := x.Size().(types.Int)
		if !ok {
			return
		}
		for i := types.IntZero; i < sz; i++ {
			p.add(total, 4)
			p.bound(x.Get(i), total)
		}
	case traits.Mapper:
		var keys []ref.Val
		strs := true // string keys are apart already; any other key can print as another does
		for it := x.Iterator(); it.HasNext() == types.True; {
			k := it.Next()
			p.add(total, 6)
			p.bound(k, total)
			p.bound(x.Get(k), total)
			keys = append(keys, k)
			strs = p.found.key(k) && strs
		}
		if !strs && len(keys) > 1 && printAlike(keys) {
			p.found.alikeKeys = true
		}
	default:
		p.add(total, p.scalar)
	}
}

// searchRunes is the result of indexOf, or of lastIndexOf when last is set, from the offset off,
// and the errors that cel-go gives.
func searchRunes(runes, subrunes []rune, off int, last bool) ref.Val {
	if off < 0 {
		return types.NewErr("index out of range: %d", off)
	}
	if len(subrunes) == 0 {
		// the empty text matches at the offset, clamped to the end of the string
		if off > len(runes) {
			return types.Int(len(runes))
		}
		return types.Int(off)
	}
	if off >= len(runes) {
		return types.IntNegOne
	}
	matches := func(i int) bool {
		for j, r := range subrunes {
			if runes[i+j] != r {
				return false
			}
		}
		return true
	}
	if last {
		for i := min(off, len(runes)-len(subrunes)); i >= 0; i-- {
			if matches(i) {
				return types.Int(i)
			}
		}
		return types.IntNegOne
	}
	for i := off; i < len(runes)-(len(subrunes)-1); i++ {
		if matches(i) {
			return types.Int(i)
		}
	}
	return types.IntNegOne
}

// budgetedSort is sort and sortBy with the keys charged before they are compared. cel-go
// compares the keys by content until it finds one that cannot be compared and then fails, and
// the charge of a result never sees a sort that failed, so `xs.sort() == [] || true` on a list
// of two long strings and an int compared both strings for no step. The node evaluates its own
// operands, as budgetedJoin does, pays for the comparisons of the keys and for their bytes, and
// sorts as cel-go does
// (ext/lists.go, sortListByAssociatedKeys). For sort the keys are the list itself, and for
// sortBy they are the second operand.
type budgetedSort struct {
	interpreter.InterpretableCall
}

func (e *budgetedSort) Eval(a interpreter.Activation) ref.Val {
	return interpreter.EvalActivation(a, e.Exec)
}

func (e *budgetedSort) Exec(f *interpreter.ExecutionFrame) ref.Val {
	return execCall(f, e, func(vals []ref.Val) ref.Val { return e.run(f, vals) })
}

func (e *budgetedSort) run(f *interpreter.ExecutionFrame, vals []ref.Val) ref.Val {
	list, ok := vals[0].(traits.Lister)
	keys := list
	if len(vals) == 2 {
		keys, ok = vals[1].(traits.Lister)
		if _, first := vals[0].(traits.Lister); !first {
			ok = false
		}
	}
	if !ok {
		return types.NewErr("no such overload: %v.%s", vals[0].Type(), e.Function())
	}
	b := budgetOf(f)
	if sz, ok := keys.Size().(types.Int); ok {
		// n times the number of bits of n, one n for each halving of a copy of n
		for k := int(sz); k > 0; k >>= 1 {
			b.pay(int(sz))
		}
	}
	b.charge(keys, true)
	return sortByKeys(list, keys)
}

// sortByKeys gives the list in the order of its keys and the errors that cel-go gives.
func sortByKeys(list, keys traits.Lister) ref.Val {
	listLength := list.Size().(types.Int)
	keysLength := keys.Size().(types.Int)
	if listLength != keysLength {
		return types.NewErr("@sortByAssociatedKeys() expected a list of the same size as the associated keys list, but got %d and %d elements respectively", listLength, keysLength)
	}
	if listLength == 0 {
		return list
	}
	elem := keys.Get(types.IntZero)
	if _, ok := elem.(traits.Comparer); !ok {
		return refusef("list elements must be comparable")
	}
	sortedIndices := make([]ref.Val, 0, listLength)
	for i := types.IntZero; i < listLength; i++ {
		sortedIndices = append(sortedIndices, i)
	}
	var err error
	sort.Slice(sortedIndices, func(i, j int) bool {
		iKey := keys.Get(sortedIndices[i])
		jKey := keys.Get(sortedIndices[j])
		if iKey.Type() != elem.Type() || jKey.Type() != elem.Type() {
			err = errors.New("list elements must have the same type")
			return false
		}
		return iKey.(traits.Comparer).Compare(jKey) == types.IntNegOne
	})
	if err != nil {
		return refuse(err)
	}
	sorted := make([]ref.Val, 0, listLength)
	for _, sortedIdx := range sortedIndices {
		sorted = append(sorted, list.Get(sortedIdx))
	}
	return types.DefaultTypeAdapter.NativeToValue(sorted)
}
