package model

import (
	"fmt"
	"strings"
	"testing"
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
