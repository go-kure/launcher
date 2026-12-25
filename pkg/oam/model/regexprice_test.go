package model

import (
	"regexp"
	"strings"
	"testing"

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

// A price reads the lengths of the pattern and of the text, the size of the pattern's program
// and the matches there are, never what a search takes. So a refusal is reached with a pattern
// whose search stops early, of the length and program size of one whose search is slow. The slow
// ones are in BenchmarkRegexWorstHole.
const (
	slowHole, quickHole       = "(?:a?){1000}b", "b(?:a?){1000}"
	slowMatches, quickMatches = "a*b|a", "a|xyz"
)

// samePrice fails where the two patterns are no longer priced alike: in length, in program size,
// or in what is charged on a text of only a's that is short enough to search with either. The
// text is charged as matches charges it, and as a search for all matches does (extractAll).
func samePrice(t *testing.T, slow, quick string) {
	t.Helper()
	if len(slow) != len(quick) || programSize(slow) != programSize(quick) {
		t.Fatalf("%q has length %d and program size %d, %q has %d and %d, want the same",
			slow, len(slow), programSize(slow), quick, len(quick), programSize(quick))
	}
	text := strings.Repeat("a", 1000)
	type charge struct{ matches, found, all int }
	charged := func(pat string) charge {
		one, every := newCompareBudget(), newCompareBudget()
		one.payMatch(text, pat, 0)
		size := every.payMatch(text, pat, 1)
		found := every.countMatches(regexp.MustCompile(pat), text, size)
		return charge{maxCompareSteps - one.left, found, maxCompareSteps - every.left}
	}
	if s, q := charged(slow), charged(quick); s != q || s.all == 0 {
		t.Fatalf("%q charges %+v, %q charges %+v, want the same, and a charge", slow, s, quick, q)
	}
}

type holeCase struct{ name, expr, text string }

// regexHoles are the most that one hole can search within the limits.
func regexHoles(hole, matches string) []holeCase {
	long, short := strings.Repeat("a", 19000), strings.Repeat("a", 8000)
	return []holeCase{
		{"matches a large program", "lists.range(40).all(i, inputs.image.matches('" + hole + "') || true)", long},
		{"replace a large program", "lists.range(40).all(i, regex.replace(inputs.image, '" + hole + "', 'x') != '' || true)", long},
		{"replace many matches", "lists.range(40).all(i, regex.replace(inputs.image, '" + matches + "', 'x') != '' || true)", short},
		{"extractAll many matches", "lists.range(40).all(i, regex.extractAll(inputs.image, '" + matches + "').size() > 0 || true)", short},
	}
}

// allMatches are the two searches for all matches of a pattern in a long text that are refused.
func allMatches(pat string) []holeCase {
	long := strings.Repeat("a", 100000)
	return []holeCase{
		{"extractAll a long text", "regex.extractAll(inputs.image, '" + pat + "').size() > 0", long},
		// cel-go searches every match, also where the count lets it use one
		{"replace once in a long text", "regex.replace(inputs.image, '" + pat + "', 'x', 1) != ''", long},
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
	samePrice(t, slowMatches, quickMatches)
	for _, tc := range append(allMatches(quickMatches),
		holeCase{expr: "regex.extractAll(inputs.image, '').size() > 0", text: long},
		holeCase{expr: "regex.replace(inputs.image, '', 'x') != ''", text: long},
	) {
		got, err := evalText(t, tc.expr, tc.text)
		if !errors.Is(err, ErrCostLimit) {
			t.Errorf("%s: got %v, %v, want ErrCostLimit", tc.expr, got, err)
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

// The most that one hole can search within the limits is refused.
func TestRegexOfOneHoleIsBounded(t *testing.T) {
	samePrice(t, slowHole, quickHole)
	samePrice(t, slowMatches, quickMatches)
	for _, tc := range regexHoles(quickHole, quickMatches) {
		t.Run(tc.name, func(t *testing.T) {
			got, err := evalText(t, tc.expr, tc.text)
			if !errors.Is(err, ErrCostLimit) {
				t.Errorf("got %v, %v, want ErrCostLimit", got, err)
			}
		})
	}
}

// What those refusals take where the search is slow. No CI step runs benchmarks: run this one
// after a Go upgrade or a change of the cost budget.
func BenchmarkRegexWorstHole(b *testing.B) {
	for _, tc := range append(regexHoles(slowHole, slowMatches), allMatches(slowMatches)...) {
		b.Run(tc.name, func(b *testing.B) {
			s := stdScope()
			s.Inputs["image"] = tc.text
			c := mustCompile(b, oneValue(b, "${"+tc.expr+"}"))
			for b.Loop() {
				if _, _, err := c.Eval("spec.locals[0].expr", s); !errors.Is(err, ErrCostLimit) {
					b.Fatalf("got %v, want ErrCostLimit", err)
				}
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
