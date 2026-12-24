package model

import (
	"strings"
	"testing"
	"time"

	"cel.dev/cel-go/common/types"
	"cel.dev/cel-go/common/types/traits"
)

// A map with a key that is no string, as YAML gives for `{1: a, at: <time>}`, has its values read
// at their written offset as any map does.
func TestAdapterReadsTheValuesOfAnyMap(t *testing.T) {
	at := time.Date(2026, 3, 28, 0, 0, 0, 0, time.FixedZone("one", 3600))
	got := offsetAdapter{types.DefaultTypeAdapter}.NativeToValue(map[any]any{1: "a", "at": at})
	value, ok := got.(traits.Mapper).Find(types.String("at"))
	if !ok {
		t.Fatalf("no value at %v", got)
	}
	read, ok := value.(types.Timestamp)
	if !ok || read.Location() == at.Location() {
		t.Fatalf("got %v, want the time in the zone of its offset", value)
	}
}

// inZone makes name the time zone of the machine for the rest of the test. cel-go reads it, so no
// test that calls this runs in parallel.
func inZone(t *testing.T, name string) {
	t.Helper()
	zone, err := time.LoadLocation(name)
	if err != nil {
		t.Fatalf("load %s: %v", name, err)
	}
	machine := time.Local
	time.Local = zone
	t.Cleanup(func() { time.Local = machine })
}

// A timestamp keeps the offset its text was written with, whatever the zone of the machine is.
func TestTimestampKeepsItsWrittenOffset(t *testing.T) {
	rows := []struct{ expr, want string }{
		// the clocks of Brussels go forward between the two days
		{"string(timestamp('2026-03-28T00:00:00+01:00') + duration('48h'))", "2026-03-30T00:00:00+01:00"},
		{"string(timestamp('2026-03-30T00:00:00+02:00') - duration('48h'))", "2026-03-28T00:00:00+02:00"},
		{"string(timestamp([1, '2026-03-28T00:00:00+01:00'][1]) + duration('48h'))", "2026-03-30T00:00:00+01:00"},
		{"string(timestamp('2026-03-28T00:00:00Z') + duration('48h'))", "2026-03-30T00:00:00Z"},
		{"string(timestamp('2026-03-28T00:00:00.5-05:30'))", "2026-03-28T00:00:00.5-05:30"},
		{"string(timestamp('2026-03-28T00:00:00+01:00').getHours())", "23"},
	}
	for _, machine := range []string{"UTC", "Europe/Brussels"} {
		inZone(t, machine)
		for _, row := range rows {
			if got, err := evalValue(t, row.expr); err != nil || got != row.want {
				t.Errorf("%s: %s gave %v, %v, want %s", machine, row.expr, got, err, row.want)
			}
		}
	}
}

// A timestamp is a map key at run time. timestamp() of a timestamp, and a second reading of one
// text, find it again.
func TestTimestampStaysTheSameMapKey(t *testing.T) {
	for _, machine := range []string{"UTC", "Europe/Brussels"} {
		inZone(t, machine)
		for _, at := range []string{"2026-03-28T00:00:00Z", "2026-03-28T00:00:00+01:00", "2026-03-28T00:00:00+05:30"} {
			for _, expr := range []string{
				"cel.bind(a, timestamp('" + at + "'), timestamp(a) in {a: true})",
				"timestamp('" + at + "') in {timestamp('" + at + "'): true}",
			} {
				if got, err := evalValue(t, expr); err != nil || got != true {
					t.Errorf("%s: %s gave %v, %v, want true", machine, expr, got, err)
				}
			}
		}
	}
}

// A time function reads 'UTC' and an offset. A zone name would be read from the files of the
// machine, so it is refused.
func TestTimeFunctionTakesNoZoneName(t *testing.T) {
	getters := []string{
		"getFullYear", "getMonth", "getDayOfYear", "getDate", "getDayOfMonth",
		"getDayOfWeek", "getHours", "getMinutes", "getSeconds", "getMilliseconds",
	}
	const at = "timestamp('2026-03-04T05:06:07.008Z')."
	for _, getter := range getters {
		for _, name := range []string{"Europe/Brussels", "Local", "utc", "No/Such"} {
			expr := at + getter + "('" + name + "')"
			got, err := evalValue(t, expr)
			if err == nil || !strings.Contains(err.Error(), "write 'UTC' or an offset such as '+01:00'") {
				t.Errorf("%s gave %v, %v, want a refusal that says what to write", expr, got, err)
			}
		}
		for _, zone := range []string{"UTC", "", "+01:00", "-02:30"} {
			expr := at + getter + "('" + zone + "')"
			if got, err := evalValue(t, expr); err != nil {
				t.Errorf("%s gave %v, %v", expr, got, err)
			}
		}
	}
	// a name whose type is not known when the expression is checked
	for _, expr := range []string{
		at + "getHours([1, 'Europe/Brussels'][1])",
		"[1, " + at[:len(at)-1] + "][1].getHours('Europe/Brussels')",
	} {
		if got, err := evalValue(t, expr); err == nil {
			t.Errorf("%s gave %v, want a refusal", expr, got)
		}
	}
	if got, err := evalValue(t, at+"getHours('+01:00')"); err != nil || got != int64(6) {
		t.Errorf("an offset gave %v, %v, want 6", got, err)
	}
	if got, err := evalValue(t, "duration('90m').getHours()"); err != nil || got != int64(1) {
		t.Errorf("a duration gave %v, %v, want 1", got, err)
	}
}

// format takes the key types of CEL only. cel-go prints a key of another type too, and builds
// the text of a list key again at each map that holds it. NaN, a double, is no key that can be
// looked up, so cel-go refused it, or the value of another entry, whichever it read first.
func TestFormatTakesTheKeyTypesOfCEL(t *testing.T) {
	const scalar, other = "write string(key)", "use a string, an int, a uint or a bool as the key"
	rows := []struct{ key, kind, write string }{
		{"[1.5, 'x'][0]", "double", scalar},
		{"double('NaN')", "double", scalar},
		{"timestamp('2026-01-01T00:00:00Z')", "google.protobuf.Timestamp", scalar},
		{"duration('1s')", "google.protobuf.Duration", scalar},
		{"[1]", "list", other},
		{"{1: 2}", "map", other},
		{"[null, 'x'][0]", "null_type", other},
	}
	for _, row := range rows {
		expr := "'%s'.format([[{" + row.key + ": optional.none(), 1: optional.none()}, 0][0]])"
		want := "a map key of type " + row.kind + " cannot be printed: " + row.write
		for range 20 {
			if got, err := evalValue(t, expr); err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("%s gave %v, %v, want %q", expr, got, err, want)
			}
		}
	}
	// two such types in one map: the name that sorts first is the one named, in every run
	const two = "'%s'.format([[{[1]: 1, double(2): 2}, 0][0]])"
	for range 100 {
		if got, err := evalValue(t, two); err == nil || !strings.Contains(err.Error(), "of type double ") {
			t.Fatalf("%s gave %v, %v, want the refusal of double", two, got, err)
		}
	}
}

// cel-go sorts the entries of a map by the printed keys and reads the map in no fixed order, so two
// keys that print alike would give two texts.
func TestFormatRefusesKeysThatPrintAlike(t *testing.T) {
	refused := []string{
		"'%s'.format([{1: 'a', '1': 'b'}])",
		"'%s'.format([{1: 'a', 1u: 'b'}])",
		"'%s'.format([{true: 'a', 'true': 'b'}])",
		"'%s'.format([[{'in': {1u: 'a', '1': 'b'}}]])",
	}
	for _, expr := range refused {
		seen := map[string]bool{}
		for range 100 {
			got, err := evalValue(t, expr)
			if err == nil {
				t.Fatalf("%s gave %v, want a refusal", expr, got)
			}
			seen[err.Error()] = true
		}
		if len(seen) != 1 {
			t.Errorf("%s gave %d error texts: %v", expr, len(seen), seen)
		}
		for text := range seen {
			if !strings.Contains(text, "two keys that print") {
				t.Errorf("%s was refused for another reason: %s", expr, text)
			}
		}
	}
	printed := map[string]string{
		"'%s'.format([{1: 'a', '2': 'b'}])":     "{1: a, 2: b}",
		"'%s'.format([{true: 'a', 2u: 'b'}])":   "{2: b, true: a}",
		"'%s'.format([[{1: 'a'}, {'1': 'b'}]])": "[{1: a}, {1: b}]",
	}
	for expr, want := range printed {
		if got, err := evalValue(t, expr); err != nil || got != want {
			t.Errorf("%s gave %v, %v, want %s", expr, got, err, want)
		}
	}
}
