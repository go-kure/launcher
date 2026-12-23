package model

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// expressionsPage is the page of the docs site that shows each function with an example.
const expressionsPage = "../../../docs/kurel/expressions.md"

// pageRows gives the rows of the tables of the page that say what an expression gives.
func pageRows(t *testing.T) [][2]string {
	t.Helper()
	page, err := os.ReadFile(expressionsPage)
	if err != nil {
		t.Fatalf("read the page: %v", err)
	}
	cell := regexp.MustCompile("^\\| `(.*)` \\| `(.*)` \\|$")
	var rows [][2]string
	inTable := false
	for _, line := range strings.Split(string(page), "\n") {
		switch {
		case line == "| Expression | Gives |":
			inTable = true
		case !strings.HasPrefix(line, "|"):
			inTable = false
		case inTable && line != "|---|---|":
			m := cell.FindStringSubmatch(line)
			if m == nil {
				t.Fatalf("test bug or page bug: row %q is not two code spans", line)
			}
			// a table writes a pipe inside a code span as \|
			rows = append(rows, [2]string{strings.ReplaceAll(m[1], `\|`, "|"), strings.ReplaceAll(m[2], `\|`, "|")})
		}
	}
	if len(rows) == 0 {
		t.Fatal("the page holds no example")
	}
	return rows
}

// Every example of the page gives what the page says it gives.
func TestExpressionsPageExamplesAreTrue(t *testing.T) {
	for _, row := range pageRows(t) {
		got, err := evalValue(t, "("+row[0]+") == ("+row[1]+")")
		if err != nil || got != true {
			t.Errorf("the page says %s gives %s: got %v, %v", row[0], row[1], got, err)
		}
	}
}

// Every function of the environment that an author can call has an example on the page.
func TestExpressionsPageShowsEveryFunction(t *testing.T) {
	golden, err := os.ReadFile(goldenFunctions)
	if err != nil {
		t.Fatalf("read %s: %v", goldenFunctions, err)
	}
	var examples strings.Builder
	for _, row := range pageRows(t) {
		examples.WriteString(row[0] + "\n")
	}
	// the names CEL source does not write as they are
	written := map[string]string{"math.@max": "math.greatest", "math.@min": "math.least"}
	for _, line := range strings.Split(strings.TrimSpace(string(golden)), "\n") {
		name, _, _ := strings.Cut(line, ": ")
		// operators, the functions of macros, disabled ones and dyn, which is refused
		if strings.ContainsAny(name[:1], "_!-@") || name == "cel.@block" || strings.HasSuffix(name, "[disabled]") || name == "dyn" {
			continue
		}
		if other, ok := written[name]; ok {
			name = other
		}
		if !regexp.MustCompile(`(^|[^A-Za-z0-9_])` + regexp.QuoteMeta(name) + `\(`).MatchString(examples.String()) {
			t.Errorf("the page shows no example of %s", name)
		}
	}
}
