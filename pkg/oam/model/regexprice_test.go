package model

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/go-kure/launcher/pkg/errors"
)

func evalText(t *testing.T, expr, text string) (any, error) {
	t.Helper()
	s := stdScope()
	s.Inputs["image"] = text
	got, _, err := mustCompile(t, oneValue(t, "${"+expr+"}")).Eval("spec.locals[0].expr", s)
	return got, err
}

// A pattern is priced by the size of its program: 12 characters that compile to 2,000
// instructions cannot read the text that a plain 12 characters can.
func TestRegexPriceFollowsTheProgram(t *testing.T) {
	const big = "'(?:a?){1000}b'"
	text := strings.Repeat("a", 30000)
	for _, expr := range []string{
		"inputs.image.matches(" + big + ")",
		"regex.extract(inputs.image, " + big + ").hasValue()",
		"regex.extractAll(inputs.image, " + big + ").size() == 0",
		"regex.replace(inputs.image, " + big + ", 'x') == ''",
	} {
		got, err := evalText(t, expr, text)
		if !errors.Is(err, ErrCostLimit) {
			t.Errorf("%s: got %v, %v, want ErrCostLimit", expr, got, err)
		}
	}
	// an ordinary pattern pays nothing beyond the cost that cel-go reports
	for _, pat := range []string{"^[a-z0-9-]+$", "^v[0-9]+[.][0-9]+$", "(https?)://([^/]+)", ".*"} {
		b := newCompareBudget()
		b.payMatch(strings.Repeat("a", 100000), pat, 0)
		if spent := maxCompareSteps - b.left; spent != 0 {
			t.Errorf("%s: paid %d steps, want none", pat, spent)
		}
	}
}

// A search for all matches is paid by the matches there are.
func TestRegexPriceOfAllMatches(t *testing.T) {
	// 50,000 characters with 100 matches and a program of size 6: about 100,000 steps
	b := newCompareBudget()
	text := strings.Repeat(strings.Repeat("y", 499)+"x", 100)
	found := b.countMatches(regexp.MustCompile("x"), text, 6)
	if spent := maxCompareSteps - b.left; found != 100 || spent < 90000 || spent > 110000 {
		t.Errorf("got %d matches for %d steps, want 100 for about 100,000", found, spent)
	}
	long := strings.Repeat("a", 100000)
	for _, expr := range []string{
		"regex.extractAll(inputs.image, 'a*b|a').size() > 0",
		// cel-go searches every match, also where the count lets it use one
		"regex.replace(inputs.image, 'a*b|a', 'x', 1) != ''",
		"regex.extractAll(inputs.image, '').size() > 0",
		"regex.replace(inputs.image, '', 'x') != ''",
	} {
		got, err := evalText(t, expr, long)
		if !errors.Is(err, ErrCostLimit) {
			t.Errorf("%s: got %v, %v, want ErrCostLimit", expr, got, err)
		}
	}
	for _, tc := range []struct{ expr, text string }{
		{"regex.replace(inputs.image, '', '-') == '-a-b-'", "ab"},
		{"regex.replace(inputs.image, '', 'x', 0) == inputs.image", long},
		{"regex.extractAll(inputs.image, 'x').size() == 10", strings.Repeat(strings.Repeat("y", 1199)+"x", 10)},
		{"regex.replace(inputs.image, 'x', 'z').size() == 12000", strings.Repeat(strings.Repeat("y", 1199)+"x", 10)},
	} {
		got, err := evalText(t, tc.expr, tc.text)
		if err != nil || got != true {
			t.Errorf("%s: got %v, %v, want true", tc.expr, got, err)
		}
	}
}

// The most that one hole can search within the limits, for the time it takes.
func TestRegexOfOneHoleIsBounded(t *testing.T) {
	for _, tc := range []struct{ name, expr, text string }{
		{"matches a large program", "lists.range(40).all(i, inputs.image.matches('(?:a?){1000}b') || true)", strings.Repeat("a", 19000)},
		{"replace a large program", "lists.range(40).all(i, regex.replace(inputs.image, '(?:a?){1000}b', 'x') != '' || true)", strings.Repeat("a", 19000)},
		{"replace many matches", "lists.range(40).all(i, regex.replace(inputs.image, 'a*b|a', 'x') != '' || true)", strings.Repeat("a", 8000)},
		{"extractAll many matches", "lists.range(40).all(i, regex.extractAll(inputs.image, 'a*b|a').size() > 0 || true)", strings.Repeat("a", 8000)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start := time.Now()
			got, err := evalText(t, tc.expr, tc.text)
			t.Logf("one hole took %v", time.Since(start))
			if !errors.Is(err, ErrCostLimit) {
				t.Errorf("got %v, %v, want ErrCostLimit", got, err)
			}
		})
	}
}

// json.encode writes <, > and & as they are.
func TestJSONEncodeKeepsHTMLCharacters(t *testing.T) {
	got, err := evalValue(t, "json.encode({'u': 'http://x?a=1&b=<2>'})")
	if err != nil || got != `{"u":"http://x?a=1&b=<2>"}` {
		t.Errorf("got %v, %v", got, err)
	}
}
