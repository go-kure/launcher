package model

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/go-kure/launcher/pkg/errors"
)

// A parsed JSON number keeps its text, which every read converts again, so a long one is
// refused: a parse pays for it once and a loop could read it without end.
func TestLongJSONNumberIsRefused(t *testing.T) {
	long := "0." + strings.Repeat("0", 97) + "1" // 100 characters
	longer := "0." + strings.Repeat("0", 98) + "1"
	for _, text := range []string{longer, "[" + longer + "]", `{"a":` + longer + "}", "-" + long, " " + longer + " "} {
		got, err := evalText(t, "json.parse(inputs.image).orValue(0) == 0", text)
		if err == nil || !strings.Contains(err.Error(), "100 characters") {
			t.Errorf("%.20q: got %v, %v, want the refusal", text, got, err)
		}
	}
	got, err := evalText(t, "json.parse(inputs.image, list).hasValue()", "["+longer+"]")
	if err == nil || !strings.Contains(err.Error(), "100 characters") {
		t.Errorf("with a type: got %v, %v, want the refusal", got, err)
	}
	// 100 characters are read, and digits in a string are no number
	for _, text := range []string{long, "[" + long + "]", `"` + longer + `"`, `{"` + longer + `":1}`, `["\"",` + long + "]"} {
		got, err := evalText(t, "json.parse(inputs.image).hasValue()", text)
		if err != nil || got != true {
			t.Errorf("%.20q: got %v, %v, want a value", text, got, err)
		}
	}
}

// yaml.parse converts a number to its shortest form before cel-go keeps the text, so a long
// spelling costs one read.
func TestLongYAMLNumberIsReadOnce(t *testing.T) {
	number := "[0." + strings.Repeat("0", 999000) + "1]"
	start := time.Now()
	got, err := evalText(t,
		"cel.bind(xs, yaml.parse(inputs.image).value(), lists.range(1000).all(i, xs[0] >= 0.0))", number)
	if err != nil || got != true {
		t.Errorf("got %v, %v, want true", got, err)
	}
	if d := time.Since(start); d > 30*time.Second {
		t.Errorf("1000 reads took %s", d)
	}
}

// yaml.parse reads a date, and a map key that is a number or a boolean, as a document does: each
// is its text.
func TestParsedKeysAndDatesAreTheirText(t *testing.T) {
	for expr, text := range map[string]string{
		"'2026-01-01' in yaml.parse(inputs.image).value()":                      "2026-01-01: x",
		"'2026-01-01T00:00:00+00:00' in yaml.parse(inputs.image).value()":       "2026-01-01T00:00:00+00:00: x",
		"'2026-01-01T00:00:00-05:00' in yaml.parse(inputs.image).value()":       "2026-01-01T00:00:00-05:00: x",
		"'2026-01-02' in yaml.parse(inputs.image).value()":                      "!!timestamp 2026-01-02: x",
		"yaml.parse(inputs.image).value()['8080'] == 'x'":                       "8080: x",
		"yaml.parse(inputs.image).value()['0x10'] == 'x'":                       "0x10: x",
		"yaml.parse(inputs.image).value()['True'] == 'x'":                       "True: x",
		"yaml.parse(inputs.image).value()['1.0'] == 1":                          "1.0: 1.0",
		"yaml.parse(inputs.image).value()['-0.0'] == 'a'":                       "{-0.0: a, \"-0\": b}",
		"yaml.parse(inputs.image).value()['0x1'] == 'b'":                        "{1: a, 0x1: b}",
		"yaml.parse(inputs.image).value().size() == 2":                          "{-0.0: a, 0.0: b}",
		"yaml.parse(inputs.image).value().d == '2026-01-01'":                    "d: 2026-01-01",
		"yaml.parse(inputs.image).value()[1].l[0] == '2026-01-01'":              "[1, {l: [2026-01-01]}]",
		"yaml.parse(inputs.image, map).value().n == 8":                          "{n: 010, 2026-01-01: x}",
		"!yaml.parse(inputs.image).hasValue()":                                  "a: 2026-01-01\n---\nb: 2",
		"yaml.parse(inputs.image).value().s == 'a long  text\\nwith two lines'": "{1: x, s: \"a long  text\\nwith two lines\"}",
	} {
		got, err := evalText(t, expr, text)
		if err != nil || got != true {
			t.Errorf("%s of %q: got %v, %v, want true", expr, text, got, err)
		}
	}
	for expr, text := range map[string]string{
		"'2026-01-01' in yaml.parse(inputs.image).value()":                             "'2026-01-01': x",
		"'2026-01-01T00:00:00Z' in yaml.parse(yaml.encode({inputs.image: 1})).value()": "2026-01-01T00:00:00Z",
		"'2026-01-01' in yaml.parse(yaml.encode({inputs.image: 1})).value()":           "2026-01-01",
	} {
		got, err := evalText(t, expr, text)
		if err != nil || got != true {
			t.Errorf("%s: got %v, %v, want true", expr, got, err)
		}
	}
}

// The text that cel-go reads in place of a text with a date can be far longer, since a block is
// indented: it is held to the size of a value.
func TestParsedTextWrittenAgainIsBounded(t *testing.T) {
	// maps inside one another, indented by one space, which the written text indents by two
	nest := func(depth int, value string) string {
		var b strings.Builder
		for i := range depth {
			b.WriteString(strings.Repeat(" ", i) + "a:\n")
		}
		b.WriteString(strings.Repeat(" ", depth) + "d: " + value + "\n")
		return b.String()
	}
	for _, tc := range []struct {
		name, expr, text string
		stops            bool
	}{
		{"the written text is too long", "yaml.parse(inputs.image).hasValue()", nest(1200, "2026-01-01"), true},
		{"and is not written for a string", "yaml.parse(inputs.image).hasValue()", nest(1200, "x"), false},
		// the price of the call counts the text of the expression, half as long as what is read
		{"the written text is paid for", "lists.range(15).all(i, yaml.parse(inputs.image).hasValue())", nest(600, "2026-01-01"), true},
		{"and a string alone is not", "lists.range(15).all(i, yaml.parse(inputs.image).hasValue())", nest(600, "x"), false},
		// two documents give no value, so nothing is written again
		{"nor for two documents", "!yaml.parse(inputs.image).hasValue()", "d: 2026-01-01\n---\n'" + strings.Repeat(`\`, 500_000) + "'\n", false},
		{"nor before a document that does not parse", "!yaml.parse(inputs.image).hasValue()",
			"d: 2026-01-01\ne: '" + strings.Repeat(`\`, 600_000) + "'\n...\n---\n[\n", false},
	} {
		got, err := evalText(t, tc.expr, tc.text)
		if stopped := errors.Is(err, ErrCostLimit); stopped != tc.stops || !tc.stops && (err != nil || got != true) {
			t.Errorf("%s: got %v, %v", tc.name, got, err)
		}
	}
}

// The text written again changes no other string: each has the value it has without a date
// beside it. The encoder does not write every block as it read it.
func TestParsedTextWrittenAgainChangesNoString(t *testing.T) {
	for name, block := range map[string]string{
		"a literal block that starts with blank lines": "k: |\n\n\n  after blank\n",
		"a folded block with a line indented further":  "k: >\n  a\n    more\n  b\n",
		"a block that keeps its end, with a comment":   "k: |+\n  a\n\n\n# end\n",
		"a folded block that keeps its end":            "k: >+\n  a\n\n  b\n\n",
		"a string of many lines in a list":             "k: [\"a\\n\\n  b \\n\", 'c\n\n  d']\n",
		"a long plain string with comments":            "# head\nk: " + strings.Repeat("word ", 40) + "end # line\n# foot\n",
		"characters that need an escape":               "k: \"\\t\\x01 \\u2028 é\"\n",
	} {
		plain, err := evalText(t, "json.encode(yaml.parse(inputs.image).value().k)", block)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, beside := range []string{"d: 2026-01-01\n", "1: x\n"} {
			got, err := evalText(t, "json.encode(yaml.parse(inputs.image).value().k)", beside+block)
			if err != nil || got != plain {
				t.Errorf("%s, beside %q: got %#v, %v, want %#v", name, beside, got, err, plain)
			}
		}
	}
}

// A date or a time as a value keeps its text, whatever the zone of the machine is.
func TestTimestampValueDoesNotFollowTheZone(t *testing.T) {
	local := time.Local
	t.Cleanup(func() { time.Local = local })
	const text = "[2026-01-01T00:00:00-05:00, 2026-07-01T00:00:00+01:00, 2026-01-01T00:00:00+00:00, 2026-01-01]"
	want := `["2026-01-01T00:00:00-05:00","2026-07-01T00:00:00+01:00","2026-01-01T00:00:00+00:00","2026-01-01"]`
	for _, name := range []string{"America/New_York", "Europe/London"} {
		zone, err := time.LoadLocation(name)
		if errors.Is(err, os.ErrNotExist) {
			t.Skipf("no time zone data: %v", err)
		}
		if err != nil {
			t.Fatal(err)
		}
		time.Local = zone
		got, err := evalText(t, "json.encode(yaml.parse(inputs.image).value())", text)
		if err != nil || got != want {
			t.Errorf("%s: got %v, %v, want %s", name, got, err, want)
		}
	}
}

// cel-go's typed parse reads a list or a map with every number as a double, so the text is
// parsed without the type: a large whole number keeps its digits.
func TestTypedParseKeepsWholeNumbers(t *testing.T) {
	for _, expr := range []string{
		"string(json.parse('[9007199254740993]', list).value()[0]) == '9007199254740993'",
		`string(json.parse('{"n": 9007199254740993}', map).value().n) == '9007199254740993'`,
		"string(yaml.parse('[9007199254740993]', list).value()[0]) == '9007199254740993'",
		"string(yaml.parse('n: 9007199254740993', map).value().n) == '9007199254740993'",
		"!json.parse('{}', list).hasValue()",
		"!json.parse('[]', map).hasValue()",
		"!json.parse('5', list).hasValue()",
		"!yaml.parse('text', map).hasValue()",
	} {
		got, err := evalText(t, expr, "")
		if err != nil || got != true {
			t.Errorf("%s: got %v, %v, want true", expr, got, err)
		}
	}
}

// The type of a parse is list or map, written as such. A text parses to no other type that
// cel-go takes, such as a timestamp, and a number has one type from the text alone.
func TestParseTypeIsListOrMap(t *testing.T) {
	for _, expr := range []string{
		"json.parse(inputs.image, int).value()",
		"yaml.parse(inputs.image, double).value()",
		"json.parse(inputs.image, google.protobuf.Timestamp).value()",
		"json.parse(inputs.image, type([1])).value()",
		"json.parse(inputs.image, true ? list : map).value()",
		"cel.bind(list, int, json.parse(inputs.image, list).value())",
		"cel.bind(list, map, json.parse(inputs.image, list).value())",
		".json.parse(inputs.image, int).value()",
	} {
		_, err := Compile(oneValue(t, "${"+expr+"}"))
		if err == nil || !strings.Contains(err.Error(), "list or map") {
			t.Errorf("%s: got %v, want the refusal", expr, err)
		}
	}
}

// A struct is a message of protobuf, whose optional field is left out like an optional
// element of a list.
func TestOptionalStructFieldIsRefused(t *testing.T) {
	_, err := Compile(oneValue(t, "${string(google.protobuf.Timestamp{?seconds: optional.of(1)})}"))
	if err == nil || !strings.Contains(err.Error(), "optional syntax") {
		t.Errorf("got %v, want the refusal of the optional syntax", err)
	}
}
