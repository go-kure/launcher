package model

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/errors"
)

// One expression for each function of the encoders, math, regex and optional libraries.
var libraryCases = []struct {
	name, expr string
	want       any
}{
	{"base64.encode", "base64.encode(b'a')", "YQ=="},
	{"base64.decode", "base64.decode('YQ==')", []byte("a")},
	{"base64.encodeUrl", `base64.encodeUrl(b'\xfb\xff')`, "-_8="},
	{"base64.decodeUrl", `base64.decodeUrl('-_8=') == b'\xfb\xff'`, true},

	{"math.greatest", "math.greatest(1, 2)", int64(2)},
	{"math.least of a list", "math.least([3, 1, 2])", int64(1)},
	{"math.ceil", "math.ceil(1.5)", float64(2)},
	{"math.floor", "math.floor(1.5)", float64(1)},
	{"math.round", "math.round(1.5)", float64(2)},
	{"math.trunc", "math.trunc(1.5)", float64(1)},
	{"math.abs", "math.abs(-3)", int64(3)},
	{"math.sign", "math.sign(-3)", int64(-1)},
	{"math.sqrt", "math.sqrt(4.0)", float64(2)},
	{"math.isNaN", "math.isNaN(0.0 / 0.0)", true},
	{"math.isInf", "math.isInf(1.0 / 0.0)", true},
	{"math.isFinite", "math.isFinite(1.0)", true},
	{"math.bitAnd", "math.bitAnd(6, 3)", int64(2)},
	{"math.bitOr", "math.bitOr(6, 3)", int64(7)},
	{"math.bitXor", "math.bitXor(6, 3)", int64(5)},
	{"math.bitNot", "math.bitNot(0)", int64(-1)},
	{"math.bitShiftLeft", "math.bitShiftLeft(1, 3)", int64(8)},
	{"math.bitShiftRight", "math.bitShiftRight(8, 3)", int64(1)},

	{"regex.extract", `regex.extract('item-A', 'item-(\\w+)').orValue('')`, "A"},
	{"regex.extract without a match", "regex.extract('abc', 'x').hasValue()", false},
	{"regex.extractAll", `regex.extractAll('a1 b2', '\\d')`, []any{"1", "2"}},
	{"regex.replace", `regex.replace('foo bar', '(fo)o (ba)r', '\\2 \\1')`, "ba fo"},
	{"regex.replace with a count", "regex.replace('banana', 'a', 'x', 1)", "bxnana"},
	{"regex.replace with no replacement", "regex.replace('banana', 'a', 'x', 0)", "banana"},

	{
		"json.encode sorts keys at every depth",
		"json.encode({'b': [{'d': 1, 'c': 2}], 'a': 'x<'})",
		`{"a":"x<","b":[{"c":2,"d":1}]}`,
	},
	{"json.encode bytes", "json.encode(b'a')", `"YQ=="`},
	{"json.encode a whole double", "json.encode(2.0)", "2"},
	{"json.encode a large int", "json.encode(9007199254740993)", "9007199254740993"},
	{"json.encode null", "json.encode(null)", "null"},
	{"yaml.encode sorts keys", "yaml.encode({'b': 1, 'a': [{'d': 1, 'c': 2}]})", "a:\n  - c: 2\n    d: 1\nb: 1\n"},
	{"yaml.encode quotes look-alikes", "yaml.encode(['123', 'true', '2024-01-01'])", "- \"123\"\n- \"true\"\n- \"2024-01-01\"\n"},
	{"yaml.encode bytes", "yaml.encode(b'a')", "YQ==\n"},

	{"json.parse", `json.parse('{"a":1}').value().a == 1`, true},
	{"json.parse with a type", "json.parse('[5]', list).value()[0]", int64(5)},
	{"json.parse of two texts", `json.parse('"a","b"').hasValue()`, false},
	{"json.parse of a hex number", "json.parse('0x1p4').hasValue()", false},
	{"yaml.parse", "yaml.parse('a: 1').value().a == 1", true},
	{"yaml.parse with a type", "yaml.parse('a: 5', map).value().a", int64(5)},
	{"yaml.parse keeps a date", "yaml.parse('d: 2026-01-01').value().d", "2026-01-01"},
	{
		"yaml round trip keeps look-alike strings",
		"cel.bind(x, ['123', 'true', 'null', '1e3', '2024-01-01', 'a: b', ''], yaml.parse(yaml.encode(x)).value() == x)",
		true,
	},

	{"optional.of", "optional.of(1).value()", int64(1)},
	{"optional.none", "optional.none().orValue(2)", int64(2)},
	{"optional.ofNonZeroValue", "optional.ofNonZeroValue('').hasValue()", false},
	{"or", "optional.none().or(optional.of(3)).value()", int64(3)},
	{"optMap", "optional.of(1).optMap(v, v + 1).value()", int64(2)},
	{"== on optional values", "optional.of([1]) == optional.of([1])", true},
	{"!= on optional values", "optional.of([1]) != optional.of([2])", true},
	{"== of an optional and none", "optional.of(1) == optional.none()", false},

	{"sha256 of a string", "sha256('abc')", "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"},
	{"sha256 of bytes", "sha256(b'abc')", "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"},
	{"sha256 of nothing", "sha256('')", "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"},

	{"string of a quantity", "string(quantity('1000m'))", "1"},
	{"quantity add", "string(quantity('80Gi').add(quantity('80Gi')))", "160Gi"},
	{"quantity add to zero", "string(quantity('0').add(quantity('80Gi')))", "80Gi"},
	{"quantity add of an int", "string(quantity('1k').add(24))", "1024"},
	{"quantity sub", "string(quantity('1Gi').sub(quantity('512Mi')))", "512Mi"},
	{"quantity sub of an int", "string(quantity('1k').sub(1))", "999"},
	{
		"quantity add and sub leave the operand",
		"cel.bind(q, quantity('1000m'), [string(q), string(q.add(1)), string(q), string(q.sub(quantity('1'))), string(q)])",
		[]any{"1", "2", "1", "0", "1"},
	},
	{"quantity sign", "sign(quantity('-2'))", int64(-1)},
	{"quantity isGreaterThan", "quantity('1Gi').isGreaterThan(quantity('1G'))", true},
	{"quantity isLessThan", "quantity('1Gi').isLessThan(quantity('1G'))", false},
	{"quantity compareTo", "quantity('200m').compareTo(quantity('0.2'))", int64(0)},
	{"quantity asApproximateFloat", "quantity('1500m').asApproximateFloat()", float64(1.5)},
	{"quantity asInteger", "quantity('1Ki').asInteger()", int64(1024)},
	{"quantity isInteger", "[quantity('1Ki').isInteger(), quantity('1500m').isInteger()]", []any{true, false}},
	{"== on quantities", "quantity('1Gi') == quantity('1024Mi')", true},
	{"!= on lists of quantities", "[quantity('1Gi')] != [quantity('1G')]", true},
	{"type of a quantity", "type(quantity('1')) == type(quantity('2Gi'))", true},
	{"isQuantity", "[isQuantity('1Gi'), isQuantity('1GiB')]", []any{true, false}},
}

func TestLibraryFunctionsEvaluate(t *testing.T) {
	for _, tc := range libraryCases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := evalValue(t, tc.expr)
			if err != nil || !reflect.DeepEqual(got, tc.want) {
				t.Errorf("%s gave %#v, %v, want %#v", tc.expr, got, err, tc.want)
			}
		})
	}
}

// Two builds of one expression give the same bytes, also over maps with many keys.
func TestLibraryFunctionsAreStable(t *testing.T) {
	many := "cel.bind(m, {" + mapLiteral(40) + "}, [json.encode(m), yaml.encode(m), base64.encode(bytes(json.encode(m)))])"
	exprs := []string{many}
	for _, tc := range libraryCases {
		exprs = append(exprs, tc.expr)
	}
	for _, expr := range exprs {
		first, err := evalValue(t, expr)
		if err != nil {
			t.Errorf("%s: %v", expr, err)
			continue
		}
		for range 5 {
			again, err := evalValue(t, expr)
			if err != nil || fmt.Sprintf("%#v", again) != fmt.Sprintf("%#v", first) {
				t.Errorf("%s gave %#v, then %#v, %v", expr, first, again, err)
				break
			}
		}
	}
}

func mapLiteral(n int) string {
	var entries []string
	for i := range n {
		entries = append(entries, fmt.Sprintf("'k%d': {'x%d': %d, 'a': 1}", i, i, i))
	}
	return strings.Join(entries, ", ")
}

// A field that an author did not write is null, so optional syntax would read it as present.
func TestOptionalSyntaxAndOptionalResultsRefused(t *testing.T) {
	const syntax, result = "optional syntax", ".orValue("
	cases := []struct{ name, expr, cause string }{
		{"select", "{'a': 1}.?a.orValue(2)", syntax},
		{"select of an input", "inputs.config.?items.orValue([])", syntax},
		{"index of a map", "{'a': 1}[?'a'].orValue(2)", syntax},
		{"index of a list", "[1][?0].orValue(2)", syntax},
		{"list element", "[?optional.of(1)]", syntax},
		{"map entry", "{?'a': optional.of(1)}", syntax},
		{"inside a macro", "[1].map(x, {'a': x}.?a.orValue(0))", syntax},
		{"the result", "optional.of(1)", result},
		{"inside a list", "[optional.of(1)]", result},
		{"inside a map", "{'a': optional.none()}", result},
		{"a library result", "regex.extract(inputs.image, 'a')", result},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wantRefusal(t, oneValue(t, "${"+tc.expr+"}"), "spec.locals[0].expr", tc.cause)
		})
	}
}

// optMap expands to a bind, so it counts against the depth limit of a bind.
func TestOptMapCountsAsABind(t *testing.T) {
	nest := func(n int) string {
		return "${" + strings.Repeat("optional.of(1).optMap(x, ", n) + "x" + strings.Repeat(")", n) + ".hasValue()}"
	}
	mustCompile(t, oneValue(t, nest(maxBindDepth)))
	wantRefusal(t, oneValue(t, nest(maxBindDepth+1)), "spec.locals[0].expr", "nesting")
}

// A merge adds keys that the check of two keys with one text does not see, so it is refused:
// {1: a, <<: {"1": b}} would give a or b by the order of the Go map.
func TestYAMLMergeKeyRefused(t *testing.T) {
	for _, expr := range []string{
		`yaml.parse('{1: first, <<: {"1": second}}').hasValue()`,
		`yaml.parse('a: {<<: {b: 1}}').hasValue()`,
		`yaml.parse('<<: [{b: 1}]').hasValue()`,
		`yaml.parse('!!merge <<: {b: 1}').hasValue()`,
	} {
		if _, err := evalValue(t, expr); err == nil || !strings.Contains(err.Error(), "merge key") {
			t.Errorf("%s gave %v, want the merge key refusal", expr, err)
		}
	}
	// a quoted "<<" is a key like any other
	got, err := evalValue(t, `yaml.parse('"<<": 1').value()['<<']`)
	if err != nil || got != int64(1) {
		t.Errorf("got %v, %v, want 1", got, err)
	}
}

// The error names the first value in key order that has no place in a document.
func TestEncodeErrorIsStable(t *testing.T) {
	const expr = "json.encode({'b': timestamp('2026-01-01T00:00:00Z'), 'a': duration('1h'), 'c': 0.0 / 0.0})"
	for range 30 {
		if _, err := evalValue(t, expr); err == nil || !strings.Contains(err.Error(), "Duration") {
			t.Fatalf("got %v, want the refusal of the duration at key a", err)
		}
	}
}

// The same holds for a map that a site gives as it is.
func TestResultErrorIsStable(t *testing.T) {
	const expr = "{'b': timestamp('2026-01-01T00:00:00Z'), 'a': duration('1h'), 'c': 0.0 / 0.0}"
	for range 30 {
		if _, err := evalValue(t, expr); err == nil || !strings.Contains(err.Error(), "Duration") {
			t.Fatalf("got %v, want the refusal of the duration at key a", err)
		}
	}
}

// cel-go plans or and orValue as a choice between the operands, a node that reports no cost, so
// each pays a step of the budget: a chain of them would run without any charge.
func TestOptionalChoicesSpendTheBudget(t *testing.T) {
	t.Run("or", func(t *testing.T) {
		chain := "o" + strings.Repeat(".or(o)", 40) + ".hasValue()"
		got, err := evalValue(t, "cel.bind(o, optional.of(1), lists.range(30000).all(i, "+chain+"))")
		wantCostLimit(t, got, err)
	})
	// orValue chains where the optional holds an optional
	t.Run("orValue", func(t *testing.T) {
		nest := []string{"1"}
		for range 20 {
			nest = append(nest, "optional.of("+nest[len(nest)-1]+")")
		}
		chain := "n"
		for k := len(nest) - 2; k >= 0; k-- {
			chain += ".orValue(" + nest[k] + ")"
		}
		got, err := evalValue(t, "cel.bind(n, "+nest[20]+", lists.range(60000).all(i, "+chain+" == 1))")
		wantCostLimit(t, got, err)
	})
}

// A parsed text that would give another value than it says is refused.
func TestParsedTextThatWouldChange(t *testing.T) {
	for _, tc := range []struct{ parser, text, want string }{
		{"yaml", `{a: first, "a": second}`, "same text"},
		{"yaml", "a: !!binary /w==", "not UTF-8"},
		{"yaml", "? !!binary /w==\n: 1", "has a tag"},
		// no value of a document, so the parse would give none and hide the whole text
		{"yaml", "a: .inf", "no number"},
		{"yaml", "[.NaN]", "no number"},
		{"json", `{"a": 1, "a": 2}`, "same name"},
		{"json", `[{"b": {"a": 1, "\u0061": 2}}]`, "same name"},
	} {
		got, err := evalValue(t, fmt.Sprintf("%s.parse(%q).hasValue()", tc.parser, tc.text))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s %q: got %v, %v, want an error with %q", tc.parser, tc.text, got, err, tc.want)
		}
	}
	for _, tc := range []struct{ parser, text, want string }{
		{"yaml", "a: !!binary aGk=", `{"a":"hi"}`},
		{"json", `[{"a": "\"a\": {"}, {"a": ["a", ":", {"a": 2}]}]`, `[{"a":"\"a\": {"},{"a":["a",":",{"a":2}]}]`},
	} {
		got, err := evalValue(t, fmt.Sprintf("json.encode(%s.parse(%q).value())", tc.parser, tc.text))
		if err != nil || got != tc.want {
			t.Errorf("%s %q: got %v, %v, want %s", tc.parser, tc.text, got, err, tc.want)
		}
	}
}

// What the two parsers give for the texts that README.md names.
func TestParseLimitsOfTheText(t *testing.T) {
	cases := []struct {
		name, expr string
		want       any
	}{
		// above int64, cel-go gives a double and the last digits are lost
		{"json above int64", "string(json.parse('18446744073709551615').value())", "1.8446744073709552e+19"},
		{"yaml above int64", "string(yaml.parse('18446744073709551615').value())", "1.8446744073709552e+19"},
		{"a date", `yaml.parse('d: 2026-01-01').value().d`, "2026-01-01"},
		{"a quoted date", `yaml.parse('d: "2026-01-01"').value().d`, "2026-01-01"},
		{"a second document", `yaml.parse('a: 1\n---\nb: 2').orValue('-')`, "-"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := evalValue(t, tc.expr)
			if err != nil || got != tc.want {
				t.Errorf("got %#v, %v, want %#v", got, err, tc.want)
			}
		})
	}
}

// yamlHole parses one text often enough to spend the whole cost limit on it.
const yamlHole = "${lists.range(1000).all(i, yaml.parse(inputs.image).hasValue())}"

// denseYAML is a list with one value in every two bytes, the densest text to parse.
func denseYAML() string { return "[" + strings.Repeat("1,", 499000) + "1]" }

// What the refusal of yamlHole takes on the densest text. No CI step runs benchmarks: run this
// one after a Go upgrade or a change of the cost budget.
func BenchmarkYAMLWorstHole(b *testing.B) {
	s := stdScope()
	s.Inputs["image"] = denseYAML()
	c := mustCompile(b, oneValue(b, yamlHole))
	for b.Loop() {
		if _, _, err := c.Eval("spec.locals[0].expr", s); !errors.Is(err, ErrCostLimit) {
			b.Fatalf("got %v, want ErrCostLimit", err)
		}
	}
}

// yaml.v3 compares the keys of a mapping in pairs, and makes one error for each pair of keys
// that are no scalars, and compares %TAG directives in pairs too.
func TestYAMLParseOfAHostileText(t *testing.T) {
	eval := func(t *testing.T, text string) (any, error) {
		t.Helper()
		s := stdScope()
		s.Inputs["image"] = text
		got, _, err := mustCompile(t, oneValue(t, "${yaml.parse(inputs.image).hasValue()}")).Eval("spec.locals[0].expr", s)
		return got, err
	}
	keys := func(n int) string {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, "k%d: 1\n", i)
		}
		return b.String()
	}
	t.Run("10,000 keys", func(t *testing.T) {
		if got, err := eval(t, keys(10000)); err != nil || got != true {
			t.Errorf("got %v, %v, want true", got, err)
		}
	})
	t.Run("30,000 keys", func(t *testing.T) {
		got, err := eval(t, keys(30000))
		wantCostLimit(t, got, err)
	})
	// One hole that spends the whole limit. A parse is priced by the length of its text, so a
	// list of one long string is priced as the densest list of the same length is, gives a list
	// too, and is read far sooner. The dense list is in BenchmarkYAMLWorstHole.
	t.Run("a dense text many times", func(t *testing.T) {
		text := `["` + strings.Repeat("a", 997999) + `"]`
		if len(text) != len(denseYAML()) {
			t.Fatalf("the text has %d bytes, the dense list %d, want the same", len(text), len(denseYAML()))
		}
		s := stdScope()
		s.Inputs["image"] = text
		got, _, err := mustCompile(t, oneValue(t, yamlHole)).Eval("spec.locals[0].expr", s)
		wantCostLimit(t, got, err)
	})
	t.Run("keys that are lists", func(t *testing.T) {
		var got any
		var err error
		mb := allocMB(func() { got, err = eval(t, strings.Repeat("? [1]\n: 1\n", 2000)) })
		if err != nil || got != false {
			t.Errorf("got %v, %v, want false", got, err)
		}
		if !raceEnabled && mb > 50 {
			t.Errorf("allocated %d MB, want at most 50", mb)
		}
	})
	// the parser copies the prefix of a %TAG directive into every node that uses its handle
	t.Run("a long tag prefix", func(t *testing.T) {
		text := "%TAG !a! x:" + strings.Repeat("y", 100000) + "\n---\n[" + strings.Repeat("!a!b 1,", 2000) + "]"
		var err error
		mb := allocMB(func() { _, err = eval(t, text) })
		if err == nil || !strings.Contains(err.Error(), "%TAG") {
			t.Errorf("got %v, want the refusal of the directive", err)
		}
		if !raceEnabled && mb > 50 {
			t.Errorf("allocated %d MB, want at most 50", mb)
		}
	})
	t.Run("a tag directive after other lines", func(t *testing.T) {
		for _, br := range []string{"\n", "\r", "\u0085", "\u2028", "\u2029"} {
			if _, err := eval(t, "# c"+br+"%TAG !a! x\n---\na: 1"); err == nil || !strings.Contains(err.Error(), "%TAG") {
				t.Errorf("line break %q: got %v, want the refusal of the directive", br, err)
			}
		}
	})
	t.Run("%TAG inside a line", func(t *testing.T) {
		if got, err := eval(t, "a: x %TAG y"); err != nil || got != true {
			t.Errorf("got %v, %v, want true", got, err)
		}
	})
}

// cel-go selects a field of an optional value without syntax of its own, and gives no value
// for a key that is absent, so it has the silent default of .?key. It is refused on the type,
// wherever the value sits.
func TestSelectionFromOptionalRefused(t *testing.T) {
	const cause, parsed = ".orValue(x) or .value() first", `json.parse('{"name":"a"}')`
	cases := []struct{ name, expr string }{
		{"a field", parsed + ".nope.orValue('x')"},
		{"a field of a field", parsed + ".a.b.orValue('x')"},
		{"a key", parsed + "['nope'].orValue('x')"},
		{"a list element", "optional.of([1])[0].orValue(2)"},
		{"without orValue", parsed + ".nope"},
		{"a bind variable", "cel.bind(o, " + parsed + ", o.nope.orValue('x'))"},
		{"a loop variable", "[" + parsed + "].map(o, o.nope.orValue('x'))"},
		{"a loop variable in a test", "[" + parsed + "].all(o, o['nope'].orValue('x') == 'x')"},
		{"inside optMap", "optional.of(" + parsed + ").optMap(v, v.nope.orValue('x')).orValue('y')"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wantRefusal(t, oneValue(t, "${"+tc.expr+"}"), "spec.locals[0].expr", cause)
		})
	}
	// a local cannot hold an optional value, so no later site can select from one
	t.Run("a local", func(t *testing.T) {
		wantRefusal(t, oneValue(t, "${"+parsed+"}"), "spec.locals[0].expr", "the result is an optional value")
	})
	// the value taken first, a field of it is a field of data
	t.Run("after value", func(t *testing.T) {
		got, err := evalValue(t, parsed+".value().name")
		if err != nil || got != "a" {
			t.Errorf("got %v, %v, want a", got, err)
		}
	})
}

func TestLibraryFunctionRefusals(t *testing.T) {
	cases := []struct{ name, expr, cause string }{
		{"a timestamp", "json.encode(timestamp('2026-01-01T00:00:00Z'))", "write string("},
		{"a duration", "yaml.encode([duration('1h')])", "write string("},
		{"a type", "json.encode(type(1))", "no place in a document"},
		{"an optional in a mixed list", "json.encode([1, optional.of(1)])", "optional"},
		{"an integer key", "json.encode({1: 2})", "keys must be strings"},
		{"NaN", "yaml.encode(0.0 / 0.0)", "NaN"},
		{"a yaml alias", `yaml.parse('a: &x [1]\nb: *x').hasValue()`, "alias"},
		{"yaml keys with one text", `yaml.parse('{1: a, "1": b}').hasValue()`, "same text"},
		{"a bad pattern", "regex.extract('a', '(').hasValue()", "invalid regular expression"},
		{"two capture groups", "regex.extract('a', '(a)(b)').hasValue()", "capturing group"},
		{"a bad replacement", `regex.replace('a', 'a', '\\2')`, "invalid replacement string"},
		{"a bad base64 text", "base64.decode('!!')", "illegal base64"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := evalValue(t, tc.expr)
			if err == nil || !strings.Contains(err.Error(), tc.cause) {
				t.Errorf("%s gave %v, want an error with %q", tc.expr, err, tc.cause)
			}
		})
	}
}

// long1m is a text of 1,000,000 '[', built in the expression.
const long1m = "lists.range(100000).map(i, '[[[[[[[[[[').join('')"

func TestLibraryFunctionsAreBounded(t *testing.T) {
	aliases := `'a: &a [x,x,x,x,x,x,x,x,x]\nb: &b [*a,*a,*a,*a,*a,*a,*a,*a,*a]\nc: &c [*b,*b,*b,*b,*b,*b,*b,*b,*b]\nd: [*c,*c,*c,*c,*c,*c,*c,*c,*c]'`
	long := "'" + strings.Repeat("a", 3000) + "'"
	stopped := []struct{ name, expr string }{
		{"json.encode of a shared nest", nested4(60, "json.encode(d).size()")},
		{"yaml.encode of a shared nest", nested4(60, "yaml.encode(d).size()")},
		{"== on optional shared nests", nested4(60, "optional.of(d) == optional.of(d)")},
		{"in with optional shared nests", nested4(60, "optional.of(d) in [optional.of(d)]")},
		{"yaml.encode of a deep nest", "cel.bind(a, [[[[[[[[[[[[[[[[[[[[1]]]]]]]]]]]]]]]]]]]], cel.bind(b, lists.range(100).map(i, a), cel.bind(c, lists.range(100).map(i, b), yaml.encode(c).size())))"},
		{"json.encode of a long text many times", fmt.Sprintf("cel.bind(s, %s, json.encode(lists.range(20).map(i, s)).size())", long100k)},
		{"a long text and a long pattern", fmt.Sprintf("regex.extract(%s, %s).hasValue()", long100k, long)},
		{"replace with a large result", fmt.Sprintf("cel.bind(s, %s, regex.replace(s, 'x', %s).size())", long100k, long)},
		{"replace with many references", fmt.Sprintf("cel.bind(s, %s, regex.replace(s, '(x+)', %s).size())", long100k, "'"+strings.Repeat(`\\1`, 20)+"'")},
		{"json.parse in a loop", fmt.Sprintf("cel.bind(s, '\"' + %s + '\"', lists.range(1000).all(i, json.parse(s).hasValue()))", long100k)},
		{"yaml.parse in a loop", fmt.Sprintf("cel.bind(s, %s, lists.range(1000).all(i, yaml.parse(s).hasValue()))", long100k)},
		{"sha256 of a long text in a loop", fmt.Sprintf("cel.bind(s, %s, lists.range(1000).all(i, sha256(s) != ''))", long100k)},
		{"sha256 of long bytes in a loop", fmt.Sprintf("cel.bind(s, bytes(%s), lists.range(1000).all(i, sha256(s) != ''))", long100k)},
		// the checked type picks no overload, which cel-go prices as one step
		{"sha256 of a text of an unknown type in a loop", fmt.Sprintf("cel.bind(s, %s, lists.range(1000).all(i, sha256([s, 1][0]) != ''))", long100k)},
	}
	for _, tc := range stopped {
		t.Run(tc.name, func(t *testing.T) {
			got, err := evalValue(t, tc.expr)
			if !errors.Is(err, ErrCostLimit) {
				t.Errorf("gave %.100v, %v, want ErrCostLimit", got, err)
			}
		})
	}
	t.Run("an alias bomb", func(t *testing.T) {
		if _, err := evalValue(t, "yaml.parse("+aliases+").hasValue()"); err == nil || !strings.Contains(err.Error(), "alias") {
			t.Errorf("got %v, want an alias refusal", err)
		}
	})
	for _, fn := range []string{"json.parse", "yaml.parse"} {
		t.Run(fn+" of a deep text", func(t *testing.T) {
			got, err := evalValue(t, fmt.Sprintf("%s(%s).hasValue()", fn, long1m))
			if err == nil && got != false {
				t.Errorf("got %v, want an error or no value", got)
			}
		})
	}
	// cel-go has no text for an optional value, so format ends at it and walks nothing inside.
	// The conditional keeps cel-go from checking the arguments at compile.
	t.Run("format of an optional", func(t *testing.T) {
		got, err := evalValue(t, nested4(60, "'%s'.format(true ? [[1, optional.of(d)]] : [])"))
		if err == nil || !strings.HasSuffix(err.Error(), "format: an argument does not fit its clause") {
			t.Errorf("got %.100v, %v, want the format error for an optional", got, err)
		}
	})
}
