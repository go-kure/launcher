package model

import (
	"fmt"
	"strings"
	"testing"

	"cel.dev/cel-go/common/types"
	"cel.dev/cel-go/common/types/ref"
)

// A quantity exists only inside one expression: a document holds no such value, so a hole or a
// local whose type holds one is refused at compile.
func TestQuantityStaysInItsExpression(t *testing.T) {
	const cause = "write string("
	for _, expr := range []string{
		"${quantity('1Gi')}",
		"${[quantity('1Gi')]}",
		"${{'a': quantity('1Gi')}}",
		"${{quantity('1Gi'): 'a'}}",
	} {
		wantCompileRefusal(t, oneValue(t, expr), "spec.locals[0].expr", cause)
	}
	for _, tmpl := range []string{"${quantity('1Gi')}", "a-${quantity('1Gi')}"} {
		wantCompileRefusal(t, propModel(t, tmpl), propSite, cause)
	}
}

// The checked type of these says nothing about the quantity they hold, so the build refuses it.
func TestQuantityOfAnUnknownTypeHasNoPlaceInADocument(t *testing.T) {
	for _, expr := range []string{
		"[quantity('1'), 1]",
		"[quantity('1'), 1][0]",
		"{'a': quantity('1'), 'b': 1}",
		"json.encode(quantity('1'))",
		"json.encode({'a': quantity('1')})",
		"yaml.encode([quantity('1')])",
	} {
		got, err := evalValue(t, expr)
		if err == nil || !strings.Contains(err.Error(), "write string(value)") {
			t.Errorf("%s gave %#v, %v, want a refusal that names string(value)", expr, got, err)
		}
	}
}

// isQuantity is true exactly when quantity reads the text.
func TestIsQuantityAgreesWithQuantity(t *testing.T) {
	accepted := []string{
		"0", "-1", "+1.5", "1Gi", "1000m", "1e3", "1e-1000",
		"9223372036854775807", "-9223372036854775808",
		strings.Repeat("0", 99) + "1",
	}
	refused := []struct{ text, cause string }{
		{strings.Repeat("0", 100) + "1", "more than 100 characters"},
		{"9223372036854775808", "outside the signed 64-bit range"},
		{"16Ei", "outside the signed 64-bit range"},
		{"-8Ei", "outside the signed 64-bit range"},
		{"1e1001", "decimal exponent beyond 1000"},
		{"0." + strings.Repeat("0", 1001) + "1", "more than 100 characters"},
		{"abc", "quantities must match"},
		{"", "quantities must match"},
		{"1 Gi", "quantities must match"},
		{" 1", "quantities must match"},
	}
	for _, s := range accepted {
		if got, err := evalValue(t, fmt.Sprintf("isQuantity('%s')", s)); err != nil || got != true {
			t.Errorf("isQuantity(%.40q) gave %v, %v, want true", s, got, err)
		}
		if _, err := evalValue(t, fmt.Sprintf("sign(quantity('%s'))", s)); err != nil {
			t.Errorf("quantity(%.40q): %v", s, err)
		}
	}
	for _, tc := range refused {
		if got, err := evalValue(t, fmt.Sprintf("isQuantity('%s')", tc.text)); err != nil || got != false {
			t.Errorf("isQuantity(%.40q) gave %v, %v, want false", tc.text, got, err)
		}
		_, err := evalValue(t, fmt.Sprintf("sign(quantity('%s'))", tc.text))
		if err == nil || !strings.Contains(err.Error(), tc.cause) {
			t.Errorf("quantity(%.40q) gave %v, want %q", tc.text, err, tc.cause)
		}
	}
}

// The smallest int64 has no negation in an int64, so subtracting it is where an int64
// shortcut wraps.
func TestQuantitySubtractionOfTheSmallestIntIsExact(t *testing.T) {
	const min = "int('-9223372036854775808')"
	// -9223372036854775808m: the smallest int64 at another scale. A number of 19 digits is
	// held in the arbitrary-precision form from the start; a sum of shorter ones stays an int64.
	const minMilli = "quantity('0').add(quantity('-9223372036854775000m')).add(quantity('-808m'))"
	minMilliSummed := "quantity('0')" + strings.Repeat(".add(quantity('-999999999999999999m'))", 9) +
		".add(quantity('-223372036854775817m'))"
	for _, expr := range []string{
		"quantity('1').sub(" + min + ")",
		"quantity('0').sub(" + min + ")",
		"quantity('0').sub(quantity('0').add(" + min + "))",
	} {
		got, err := evalValue(t, "string("+expr+")")
		if err == nil || !strings.Contains(err.Error(), "outside the signed 64-bit range") {
			t.Errorf("%s gave %v, %v, want a range refusal", expr, got, err)
		}
	}
	for expr, want := range map[string]any{
		"string(quantity('-1').sub(" + min + "))":                 "9223372036854775807",
		"string(quantity('0').sub(" + minMilli + "))":             "9223372036854775808m",
		"string(quantity('0').sub(" + minMilliSummed + "))":       "9223372036854775808m",
		"string(quantity('0').add(" + min + "))":                  "-9223372036854775808",
		"quantity('0').add(" + min + ").compareTo(quantity('1'))": int64(-1),
		// a plain sum and difference keep their int form
		"quantity('1').add(quantity('1')).asInteger()": int64(2),
		"quantity('5').sub(1).asInteger()":             int64(4),
	} {
		if got, err := evalValue(t, expr); err != nil || got != want {
			t.Errorf("%s gave %#v, %v, want %#v", expr, got, err, want)
		}
	}
}

// The entries of a map are walked in no fixed order, so format must not give the refusal of
// whichever value it meets first.
func TestFormatRefusesTheSameValueInEveryRun(t *testing.T) {
	values := []string{"quantity('1')", "quantity('2')", "optional.none()", "optional.of(1)"}
	exprs := []string{
		"'%s'.format([[{'a': [optional.none()], 'b': {'c': quantity('1')}}, 1][0]])",
		"'%s %s'.format([[{'a': optional.none()}, 1][0], [{'b': quantity('1')}, 1][0]])",
	}
	for _, a := range values {
		for _, b := range values {
			exprs = append(exprs, fmt.Sprintf("'%%s'.format([[{'a': %s, 'b': %s}, 1][0]])", a, b))
		}
	}
	for _, expr := range exprs {
		seen := map[string]bool{}
		for range 100 {
			got, err := evalValue(t, expr)
			if err == nil {
				t.Fatalf("%s gave %v, want a refusal", expr, got)
			}
			seen[err.Error()] = true
		}
		if len(seen) != 1 {
			t.Errorf("%s gave %d different errors", expr, len(seen))
		}
	}
}

// An argument over maxValueSize is refused for its cost, also where it holds a quantity: the size
// does not depend on the order of a map.
func TestFormatRefusesALargeValueWithAQuantityForItsCost(t *testing.T) {
	const expr = "cel.bind(s, lists.range(20000).map(i, 'xxxxxxxxxx').join(''), " +
		"'%s'.format([[{'a': quantity('1'), 'b': lists.range(6).map(i, s)}, 1][0]]))"
	for range 100 {
		got, err := evalValue(t, expr)
		if err == nil || !strings.Contains(err.Error(), chargeStopMessage) {
			t.Fatalf("got %v, %v, want %q", got, err, chargeStopMessage)
		}
	}
}

// The walk of format stops at the value that passes maxValueSize, inside a list too, so no later
// addition can wrap an int of 32 bits.
func TestFormatBoundStopsAtTheLimit(t *testing.T) {
	text := types.String(strings.Repeat("x", maxValueSize/2))
	inner := types.NewRefValList(types.DefaultTypeAdapter, []ref.Val{text, text, text, text, text})
	list := types.NewRefValList(types.DefaultTypeAdapter, []ref.Val{inner})
	budget := newCompareBudget()
	before := budget.left
	defer func() {
		if recover() == nil {
			t.Fatal("formatBound did not stop the evaluation")
		}
		// the inner list and two of its texts
		if read := before - budget.left; read != 3 {
			t.Errorf("the walk read %d values, want 3", read)
		}
	}()
	formatBound("%s", list, budget)
}

// A zero is 0 as a float, whatever exponent it is held with.
func TestQuantityZeroAsApproximateFloat(t *testing.T) {
	for _, expr := range []string{
		"quantity('0e999')",
		"quantity('0e999').add(0)",
		"quantity('0e999').sub(0)",
		"quantity('0e999').sub(quantity('0e999'))",
	} {
		got, err := evalValue(t, expr+".asApproximateFloat()")
		if err != nil || got != float64(0) {
			t.Errorf("%s gave %v, %v, want 0", expr, got, err)
		}
	}
}

// add and sub refuse a result that quantity would not read back.
func TestQuantityArithmeticStaysInInt64(t *testing.T) {
	const cause = "outside the signed 64-bit range"
	for _, expr := range []string{
		"quantity('9E').add(quantity('9E'))",
		"quantity('-9E').add(quantity('-9E'))",
		"quantity('-9E').sub(quantity('9E'))",
		"quantity('9E').sub(quantity('-9E'))",
		"quantity('7Ei').add(quantity('7Ei'))",
		"quantity('-7Ei').sub(quantity('7Ei'))",
		"quantity('-4Ei').add(quantity('-4Ei'))",
		"quantity('9223372036854775807').add(1)",
		"quantity('-9223372036854775808').sub(1)",
		"quantity('0').sub(quantity('-9223372036854775808'))",
		// the step that leaves the range is refused, also where a later one returns into it
		"quantity('5E').add(quantity('5E')).sub(quantity('5E'))",
	} {
		got, err := evalValue(t, "string("+expr+")")
		if err == nil || !strings.Contains(err.Error(), cause) {
			t.Errorf("%s gave %v, %v, want %q", expr, got, err, cause)
		}
	}
	// what add and sub give, quantity reads back
	for _, expr := range []string{
		"quantity('9223372036854775807').sub(1)",
		"quantity('-9223372036854775808').add(1)",
		"quantity('9223372036854775806').add(1)",
		"quantity('4Ei').add(quantity('3Ei'))",
		"quantity('-4Ei').sub(quantity('3Ei'))",
		"quantity('5E').add(quantity('4E'))",
	} {
		got, err := evalValue(t, fmt.Sprintf("cel.bind(q, %s, quantity(string(q)) == q)", expr))
		if err != nil || got != true {
			t.Errorf("%s gave %v, %v, want a quantity that reads back", expr, got, err)
		}
	}
}
