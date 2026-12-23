package model

import (
	"math"
	"regexp"
	"regexp/syntax"
	"unicode/utf8"

	"cel.dev/cel-go/common/cost"
	"cel.dev/cel-go/interpreter"
)

// payMatch is the check of the work of matches and the three regex functions, before the work
// runs. cel-go prices a match by the length of the text times the length of the pattern, but the
// work is the length of the text times the size of the compiled program, and 12 characters such
// as (?:a?){1000} compile to more than 2,000 instructions. It stops the evaluation when the
// price by that size passes the cost limit, and pays on the step budget the part that the price
// of cel-go leaves out, which is nothing for a pattern that compiles to no more instructions than
// it has characters. extra is what cel-go adds to the length of the pattern. It returns the size
// of the program.
func (b *compareBudget) payMatch(str, pat string, extra int) int {
	length := utf8.RuneCountInString(pat)
	size := programSize(pat)
	strCost := math.Ceil(float64(1+utf8.RuneCountInString(str)) * cost.StringTraversalCostFactor)
	byLength := math.Ceil(float64(extra+length) * cost.RegexStringLengthCostFactor)
	bySize := math.Ceil(float64(extra+max(length, size)) * cost.RegexStringLengthCostFactor)
	if strCost*bySize > maxExpressionCost {
		panic(interpreter.EvalCancelledError{Cause: interpreter.CostLimitExceeded, Message: "a match over more characters than the cost limit allows"})
	}
	b.pay(int(strCost * (bySize - byLength)))
	return size
}

// bytesInstructionsPerStep is the number of characters times instructions that one step of the
// budget pays for in a search for all matches. One hole that spends the budget so took 4.7 s on a
// CI-sized runner.
const bytesInstructionsPerStep = 800

// countMatches is the number of matches of re in str, as regex.extractAll and regex.replace find
// them, and pays for their search before it runs. A search for all matches starts again after
// each one, and one search can read to the end of the text, as a*b|a does, so the work is up to
// matches x length x size. The number of matches is known only by searching, so it searches for
// 1, 2, 4, 8 and so on, and pays for that many before each pass: no pass runs unpaid, and the
// passes together cost at most about four times the last one.
func (b *compareBudget) countMatches(re *regexp.Regexp, str string, size int) int {
	length := utf8.RuneCountInString(str)
	for n := 1; ; n *= 2 {
		b.pay(n * length * max(size, 1) / bytesInstructionsPerStep)
		if found := len(re.FindAllStringIndex(str, n)); found < n {
			return found
		}
	}
}

// programSize is the number of instructions that pat compiles to, as regexp.Compile compiles it,
// without the two that every program has, for the failure and for the match. It is 0 for a
// pattern that does not compile, which cel-go refuses with its own message.
func programSize(pat string) int {
	re, err := syntax.Parse(pat, syntax.Perl)
	if err != nil {
		return 0
	}
	prog, err := syntax.Compile(re.Simplify())
	if err != nil {
		return 0
	}
	return len(prog.Inst) - 2
}
