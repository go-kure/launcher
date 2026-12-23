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

// yaml.v3 reads an unquoted date or time as a timestamp, and cel-go names a map key by the
// text Go prints for it, which names the time zone of the machine for an offset.
func TestTimestampKeyIsRefused(t *testing.T) {
	for _, key := range []string{
		"2026-01-01",
		"2026-01-01T00:00:00Z",
		"2026-01-01T00:00:00+00:00",
		"2026-01-01T00:00:00-05:00",
		"!!timestamp 2026-01-01",
		"{a: 1, 2026-01-01: 2}\n# ",
	} {
		text := key + ": x"
		got, err := evalText(t, "yaml.parse(inputs.image).orValue({}).size()", text)
		if err == nil || errors.Is(err, ErrCostLimit) || !strings.Contains(err.Error(), "quote it") {
			t.Errorf("%q: got %v, %v, want the refusal", text, got, err)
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

// A timestamp as a value keeps the offset of its text, whatever the zone of the machine is.
func TestTimestampValueDoesNotFollowTheZone(t *testing.T) {
	local := time.Local
	t.Cleanup(func() { time.Local = local })
	const text = "[2026-01-01T00:00:00-05:00, 2026-07-01T00:00:00+01:00, 2026-01-01T00:00:00+00:00, 2026-01-01]"
	want := `["2026-01-01T00:00:00-05:00","2026-07-01T00:00:00+01:00","2026-01-01T00:00:00Z","2026-01-01T00:00:00Z"]`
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
