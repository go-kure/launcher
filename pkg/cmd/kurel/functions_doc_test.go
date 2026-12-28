package kurel

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v3"

	libkurel "github.com/go-kure/launcher/pkg/kurel"
	"github.com/go-kure/launcher/pkg/oam/shipped"
)

// docs/functions.yaml says which component, trait and policy types and which commands stand behind each thing a
// person can do with launcher (go-kure/launcher#2019). These tests hold the list to the registered and shipped types
// and to the command tree: every one belongs to one function or stands under `internal`, and every function names a
// test that exists. They cannot tell that a sentence is wrong, or that the named test shows what the sentence says.
// DEVELOPMENT.md, "The list of functions", says what to do when one of them fails.

var updateSurfaces = flag.Bool("update-surfaces", false, "write docs/functions-surfaces.txt from the types and commands")

const (
	repositoryRoot = "../../.."
	functionsFile  = repositoryRoot + "/docs/functions.yaml"
	surfacesFile   = repositoryRoot + "/docs/functions-surfaces.txt"
	surfacesHeader = "# Every component, trait and policy type and every command of kurel. " +
		"Written by `mise run gen-functions`, not by hand.\n"
	longestDoes = 120
)

// kurelSurfaces is what the list is held to: a line for each type an application may use, with its position because
// one name can stand in two, and a line for each command. The types are those `kurel build` knows before it reads an
// application: the built-in handlers and lowering rules, and the definitions and models the binary ships.
func kurelSurfaces(t *testing.T) []string {
	t.Helper()
	transformer := libkurel.NewBuiltinTransformer()
	if _, err := shipped.Load(transformer); err != nil {
		t.Fatal(err)
	}
	var surfaces []string
	for _, entry := range transformer.TypeCatalog() {
		surfaces = append(surfaces, fmt.Sprintf("TYPE /%s/%s", entry.Position, entry.Key))
	}
	root := NewKurelCommand()
	root.InitDefaultHelpCmd() // cobra adds `help` only when the command runs
	return append(surfaces, commandSurfaces(root)...)
}

// commandSurfaces lists the commands below root that a person can run. It leaves out every hidden command, which a
// test that runs a command can add to the tree.
func commandSurfaces(root *cobra.Command) []string {
	var surfaces []string
	var walk func(cmd *cobra.Command, path string)
	walk = func(cmd *cobra.Command, path string) {
		for _, child := range cmd.Commands() {
			if child.Hidden {
				continue
			}
			below := path + "/" + child.Name()
			if child.Runnable() {
				surfaces = append(surfaces, "COMMAND "+below)
			}
			walk(child, below)
		}
	}
	walk(root, "")
	return surfaces
}

type functionsDocument struct {
	Version   any               `yaml:"version"` // not int: decoding would cut 1.5 to 1
	Component string            `yaml:"component"`
	Purpose   string            `yaml:"purpose"`
	Functions []functionEntry   `yaml:"functions"`
	Planned   []plannedFunction `yaml:"planned"`
	Internal  []string          `yaml:"internal"`
}

type functionEntry struct {
	ID       string   `yaml:"id"`
	Name     string   `yaml:"name"`
	Does     string   `yaml:"does"`
	Read     string   `yaml:"read"`
	Surfaces []string `yaml:"surfaces"`
	Proof    string   `yaml:"proof"`
	Next     []string `yaml:"next"`
}

type plannedFunction struct {
	ID    string `yaml:"id"`
	Name  string `yaml:"name"`
	Does  string `yaml:"does"`
	Issue string `yaml:"issue"`
}

// A reader of the list takes version 1, at least one function, and ids of this form.
var idForm = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// checkFunctions returns what is wrong with a list of functions, one finding each, for the surfaces of the
// repository at root.
func checkFunctions(document []byte, patterns []string, root string, now time.Time) []string {
	var doc functionsDocument
	decoder := yaml.NewDecoder(bytes.NewReader(document))
	decoder.KnownFields(true)
	if err := decoder.Decode(&doc); err != nil {
		return []string{fmt.Sprintf("the list cannot be read, correct the key or the value it names: %v", err)}
	}
	if err := decoder.Decode(&yaml.Node{}); !errors.Is(err, io.EOF) {
		return []string{"the list holds a second YAML document, which nothing reads: remove the `---` and what follows it"}
	}
	if len(patterns) == 0 {
		return []string{"no type and no command is registered, so the list is held to nothing: repair the reading of them"}
	}

	var findings []string
	report := func(format string, args ...any) { findings = append(findings, fmt.Sprintf(format, args...)) }
	ids := map[string]bool{}
	claims := map[string]string{}
	var prefixes []string
	claim := func(owner, prefix string) {
		key := strings.TrimSuffix(prefix, "/")
		if !strings.HasPrefix(prefix, "/") || key == "" {
			report("%s claims %q: a prefix must start with / and name more than the root", owner, prefix)
			return
		}
		if first, taken := claims[key]; taken {
			report("%s and %s both claim %q: leave it with one of them", first, owner, prefix)
			return
		}
		claims[key] = owner
		prefixes = append(prefixes, prefix)
	}
	sentence := func(owner, does string) {
		n := utf8.RuneCountInString(does)
		if strings.TrimSpace(does) == "" {
			n = 0
		}
		if n == 0 || n > longestDoes {
			report("%s: `does` has %d characters, write one sentence of at most %d", owner, n, longestDoes)
		}
	}
	form := func(owner, id string) {
		if strings.TrimSpace(id) != "" && !idForm.MatchString(id) {
			report("%s: write the id %q with a-z, 0-9 and dashes, starting with a letter or a digit", owner, id)
		}
	}
	if doc.Version != 1 {
		report("`version` is %v: write 1, the only version there is", doc.Version)
	}
	if len(doc.Functions) == 0 {
		report("`functions` is empty: give at least one function")
	}
	unique := func(id string) {
		if ids[id] {
			report("the id %q stands twice: an id names one function and is never used again", id)
		}
		ids[id] = true
	}
	// Ahead of the UTC clock by 14 hours, the furthest a calendar day runs, so that a day written today passes.
	today := now.UTC().Add(14 * time.Hour).Format(time.DateOnly)

	for i, f := range doc.Functions {
		owner := fmt.Sprintf("function %q", f.ID)
		if strings.TrimSpace(f.ID) == "" || strings.TrimSpace(f.Name) == "" {
			report("function %d has no `id` or no `name`: give it both", i+1)
		}
		if f.ID != "" {
			unique(f.ID)
		}
		form(owner, f.ID)
		sentence(owner, f.Does)
		if _, err := time.Parse(time.DateOnly, f.Read); err != nil {
			report("%s: `read` is %q, write the day (YYYY-MM-DD) on which you compared the sentence with the product", owner, f.Read)
		} else if f.Read > today {
			report("%s: `read` is %s, a day that has not come", owner, f.Read)
		}
		if len(f.Surfaces) == 0 {
			report("%s has no `surfaces`: name the types and commands it covers", owner)
		}
		for _, prefix := range f.Surfaces {
			claim(owner, prefix)
		}
		if !slices.IsSorted(f.Surfaces) {
			report("%s: `surfaces` are not sorted: write them in order, one a line", owner)
		}
		if err := checkProof(root, f.Proof); err != nil {
			report("%s: `proof` %v: name a test that shows the function works, as path/file_test.go:TestName", owner, err)
		}
	}
	for _, p := range doc.Planned {
		owner := fmt.Sprintf("planned %q", p.ID)
		if strings.TrimSpace(p.ID) == "" || strings.TrimSpace(p.Name) == "" || strings.TrimSpace(p.Issue) == "" {
			report("%s: give it an `id`, a `name` and an `issue`", owner)
		}
		if p.ID != "" {
			unique(p.ID)
		}
		form(owner, p.ID)
		sentence(owner, p.Does)
	}
	// After every id is read, so that `next` may name a function or a planned one that stands further down.
	for _, f := range doc.Functions {
		for _, next := range f.Next {
			if !ids[next] {
				report("function %q: `next` names %q, which is no id in this list", f.ID, next)
			}
		}
	}
	findings = append(findings, checkWritten(document)...)
	for _, prefix := range doc.Internal {
		claim("`internal`", prefix)
	}

	owns := map[string]bool{}
	for _, pattern := range patterns {
		_, path, _ := strings.Cut(pattern, " ")
		winner, found := "", false
		for _, prefix := range prefixes {
			if underPrefix(path, prefix) && (!found || segmentCount(prefix) > segmentCount(winner)) {
				winner, found = prefix, true
			}
		}
		if !found {
			report("no function covers %q: add its path to the `surfaces` of a function, or under `internal` with the reason", pattern)
			continue
		}
		owns[winner] = true
	}
	for _, prefix := range prefixes {
		if !owns[prefix] {
			report("the prefix %q covers no type and no command: remove it, or correct it", prefix)
		}
	}
	return findings
}

// checkWritten returns what the typed decoding lets through: a number or a boolean where a reader of the file takes
// text, an empty list item, which the decoding drops, and an `internal` entry with no comment that says why.
func checkWritten(document []byte) []string {
	var doc yaml.Node
	if err := yaml.Unmarshal(document, &doc); err != nil {
		return []string{fmt.Sprintf("the list cannot be read: %v", err)}
	}
	var findings []string
	var walk func(node *yaml.Node, key string)
	walk = func(node *yaml.Node, key string) {
		switch node.Kind {
		case yaml.MappingNode:
			for i := 0; i+1 < len(node.Content); i += 2 {
				walk(node.Content[i+1], node.Content[i].Value)
				if node.Content[i].Value != "internal" {
					continue
				}
				for _, entry := range node.Content[i+1].Content {
					if strings.Trim(entry.HeadComment+entry.LineComment, "# \t\n") == "" {
						findings = append(findings, fmt.Sprintf("line %d: the `internal` entry %q has no reason: "+
							"say why in a comment above it or behind it", entry.Line, entry.Value))
					}
				}
			}
		case yaml.ScalarNode:
			// `version` is a number, and `read` may be written as a YAML date.
			if key != "version" && key != "read" && node.Tag != "!!str" && node.Tag != "!!null" {
				findings = append(findings, fmt.Sprintf("line %d: write %q in quotes: a reader of the file does "+
					"not take it as text", node.Line, node.Value))
			}
		default:
			for _, child := range node.Content {
				if child.Tag == "!!null" {
					findings = append(findings, fmt.Sprintf("line %d: an empty list item: write it or remove it", child.Line))
				}
				walk(child, key)
			}
		}
	}
	walk(&doc, "")
	return findings
}

// underPrefix reports whether path is the prefix or stands below it, by whole segments and whatever the trailing
// slash.
func underPrefix(path, prefix string) bool {
	path, prefix = strings.TrimSuffix(path, "/"), strings.TrimSuffix(prefix, "/")
	return path == prefix || strings.HasPrefix(path, prefix+"/")
}

func segmentCount(prefix string) int { return strings.Count(strings.TrimSuffix(prefix, "/"), "/") }

// checkProof parses the named file, so that a test that stands in a comment only is not one. A file with a build
// tag counts: it is parsed, not built.
func checkProof(root, proof string) error {
	file, name, ok := strings.Cut(proof, ":")
	if !ok || !strings.HasSuffix(file, "_test.go") || !isTestName(name) {
		return fmt.Errorf("%q does not name a test", proof)
	}
	if !filepath.IsLocal(file) {
		return fmt.Errorf("names %s, which is not a path inside the repository", file)
	}
	for _, part := range strings.Split(filepath.ToSlash(filepath.Clean(file)), "/") {
		if part == "testdata" || strings.HasPrefix(part, "_") || strings.HasPrefix(part, ".") {
			return fmt.Errorf("names %s, which Go leaves out of a test run", file)
		}
	}
	parsed, err := parser.ParseFile(token.NewFileSet(), filepath.Join(root, filepath.FromSlash(file)), nil, parser.SkipObjectResolution)
	if err != nil {
		return fmt.Errorf("names the file %s, which cannot be read", file)
	}
	for _, decl := range parsed.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == name && takesTestingT(fn.Type, testingT(parsed)) {
			return nil
		}
	}
	return fmt.Errorf("names %s, which %s does not declare as a test", name, file)
}

// isTestName says whether Go runs a function of this name as a test: "Test", not followed by a lower-case letter.
func isTestName(name string) bool {
	rest, ok := strings.CutPrefix(name, "Test")
	first, _ := utf8.DecodeRuneInString(rest)
	return ok && !unicode.IsLower(first)
}

// testingT lists how a file writes testing.T, after what it calls the testing package in its imports.
func testingT(file *ast.File) []string {
	var written []string
	for _, spec := range file.Imports {
		if spec.Path.Value != `"testing"` {
			continue
		}
		switch {
		case spec.Name == nil:
			written = append(written, "*testing.T")
		case spec.Name.Name == ".":
			written = append(written, "*T")
		default:
			written = append(written, "*"+spec.Name.Name+".T")
		}
	}
	return written
}

// takesTestingT says whether a function of this type is one that Go runs as a test: it takes one *testing.T,
// written as the file imports it, under any parameter name, and returns nothing.
func takesTestingT(fn *ast.FuncType, testingT []string) bool {
	params := fn.Params.List
	return fn.TypeParams == nil && fn.Results.NumFields() == 0 && len(params) == 1 && len(params[0].Names) <= 1 &&
		slices.Contains(testingT, types.ExprString(params[0].Type))
}

// surfaceList is the content of docs/functions-surfaces.txt: one surface a line, by path and then by word.
func surfaceList(patterns []string) string {
	sorted := slices.SortedFunc(slices.Values(patterns), func(a, b string) int {
		aWord, aPath, _ := strings.Cut(a, " ")
		bWord, bPath, _ := strings.Cut(b, " ")
		if c := strings.Compare(aPath, bPath); c != 0 {
			return c
		}
		return strings.Compare(aWord, bWord)
	})
	var out strings.Builder
	out.WriteString(surfacesHeader)
	for _, pattern := range sorted {
		out.WriteString(pattern + "\n")
	}
	return out.String()
}

// surfaceDifference says how a list on disk differs from the one the code gives, and "" where it is current.
func surfaceDifference(got, want string) string {
	if got == want {
		return ""
	}
	difference := "docs/functions-surfaces.txt is stale: run `mise run gen-functions` and commit the result."
	has, wants := strings.Split(got, "\n"), strings.Split(want, "\n")
	for _, line := range wants {
		if !slices.Contains(has, line) {
			difference += "\n  missing: " + line
		}
	}
	for _, line := range has {
		if !slices.Contains(wants, line) {
			difference += "\n  too much: " + line
		}
	}
	return difference
}

func TestEveryTypeAndCommandBelongsToAFunction(t *testing.T) {
	document, err := os.ReadFile(functionsFile)
	if err != nil {
		t.Fatal(err)
	}
	for _, finding := range checkFunctions(document, kurelSurfaces(t), repositoryRoot, time.Now()) {
		t.Error(finding)
	}
}

func TestCommandSurfacesListsWhatAPersonCanRun(t *testing.T) {
	run := func(*cobra.Command, []string) {}
	root := &cobra.Command{Use: "made-up", Run: run}
	group := &cobra.Command{Use: "group"}
	group.AddCommand(&cobra.Command{Use: "leaf <file>", Run: run})
	root.AddCommand(group, &cobra.Command{Use: "top", Run: run}, &cobra.Command{Use: "help", Run: run},
		&cobra.Command{Use: "__complete", Hidden: true, Run: run})

	got := commandSurfaces(root)

	if want := []string{"COMMAND /group/leaf", "COMMAND /help", "COMMAND /top"}; !slices.Equal(got, want) {
		t.Errorf("commandSurfaces = %q, want %q", got, want)
	}
}

func TestFunctionSurfacesAreCurrent(t *testing.T) {
	want := surfaceList(kurelSurfaces(t))
	if *updateSurfaces {
		if err := os.WriteFile(surfacesFile, []byte(want), 0o644); err != nil { //nolint:gosec // a committed document
			t.Fatal(err)
		}
		return
	}
	got, err := os.ReadFile(surfacesFile)
	if err != nil {
		t.Fatal(err)
	}
	if difference := surfaceDifference(string(got), want); difference != "" {
		t.Error(difference)
	}
}

const madeUpList = `version: 1
component: made-up
purpose: A made-up list.
functions:
  - id: first
    name: First
    does: Does the first thing.
    read: 2026-01-02
    surfaces: ["/a"]
    proof: x/made_test.go:TestReal
  - id: second
    name: Second
    does: Does the second thing.
    read: 2026-01-02
    surfaces: ["/b"]
    proof: x/made_test.go:TestReal
    next: [later]
planned:
  - {id: later, name: Later, does: Will do something., issue: group/other#1}
internal:
  # Not for a person.
  - /c/
`

const madeUpTests = `package x

import "testing"

// func TestInAComment(t *testing.T) {}
func TestReal(t *testing.T) {}

func TestWithoutT() {}

func TestOtherName(tb *testing.T) {}

func Testhelper(t *testing.T) {}
`

func TestTheFunctionListCheckRefuses(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "repository")
	for name, content := range map[string]string{
		// Beside the repository, not in it.
		"beside_test.go":                  "package x\n\nimport \"testing\"\n\nfunc TestBeside(t *testing.T) {}\n",
		"repository/x/made_test.go":       madeUpTests,
		"repository/x/alias_test.go":      "package x\n\nimport tt \"testing\"\n\nfunc TestAliased(t *tt.T) {}\n",
		"repository/x/dot_test.go":        "package x\n\nimport . \"testing\"\n\nfunc TestDotImported(t *T) {}\n",
		"repository/x/impostor_test.go":   "package x\n\nimport testing \"example.com/other\"\n\nfunc TestImpostor(t *testing.T) {}\n",
		"repository/x/nothing_test.go":    "package x\n\ntype T struct{}\n\nfunc TestLocalType(t *T) {}\n",
		"repository/x/broken/bad_test.go": "package x\n\nfunc TestBroken(\n",
		"repository/x/_retired_test.go":   madeUpTests,
		"repository/x/.hidden_test.go":    madeUpTests,
		"repository/x/testdata/t_test.go": madeUpTests,
		"repository/_old/t_test.go":       madeUpTests,
		"repository/x/empty_test.go":      "package x\n\nimport \"testing\"\n\nfunc TestEmpty(t *testing.T) () {}\n",
	} {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	surfaces := []string{"TYPE /a", "COMMAND /a/sub", "TYPE /b", "TYPE /c/"}
	now := time.Date(2026, time.December, 18, 12, 0, 0, 0, time.UTC)
	const last = "TestReal\n    next"
	const lastFile = "made_test.go:TestReal\n    next"

	// Each case changes one place of the made-up list, or adds surfaces. want is a part of the one finding that it
	// must give, and "" where it must give none.
	for name, c := range map[string]struct {
		old, new string
		more     []string
		without  []string
		want     string
	}{
		"nothing changed":           {},
		"another version":           {old: "version: 1", new: "version: 2", want: "write 1"},
		"a version with a fraction": {old: "version: 1", new: "version: 1.5", want: "write 1"},
		"no function": {
			old: madeUpList[strings.Index(madeUpList, "functions:"):strings.Index(madeUpList, "planned:")],
			new: "functions: []\n", without: []string{"TYPE /a", "COMMAND /a/sub", "TYPE /b"}, want: "at least one function",
		},
		"an id with a capital and a space":        {old: "id: second", new: "id: Second one", want: "write the id"},
		"a planned id that starts with a dash":    {old: "internal:", new: "  - {id: -x, name: X, does: D., issue: o#2}\ninternal:", want: "write the id"},
		"a day that has begun east of here":       {old: "read: 2026-01-02", new: "read: 2026-12-19"},
		"a sentence of 120 characters":            {old: "Does the first thing.", new: strings.Repeat("é", 120)},
		"a surface without a function":            {more: []string{"TYPE /d"}, want: `no function covers "TYPE /d"`},
		"a name that only starts like a prefix":   {more: []string{"TYPE /ab"}, want: `no function covers "TYPE /ab"`},
		"a prefix of two functions":               {old: `["/b"]`, new: `["/a/", "/b"]`, want: `both claim "/a/"`},
		"a prefix of a function and of internal":  {old: "- /c/", new: "- /c/\n  - /a # why", want: `both claim "/a"`},
		"a prefix without a surface":              {old: "- /c/", new: "- /c/\n  - /nowhere # why", want: `"/nowhere" covers no type`},
		"a prefix whose surfaces all go further":  {old: "- /c/", new: "- /c/\n  - /d # why\n  - /d/e # why", more: []string{"TYPE /d/e"}, want: `"/d" covers no type`},
		"surfaces that are not sorted":            {old: `["/b"]`, new: `["/e", "/b"]`, more: []string{"TYPE /e"}, want: "not sorted"},
		"surfaces that are sorted":                {old: `["/b"]`, new: `["/b", "/e"]`, more: []string{"TYPE /e"}},
		"a next that names no function":           {old: "[later]", new: "[later, nowhere]", want: `names "nowhere"`},
		"a next that names another function":      {old: "[later]", new: "[first, later]"},
		"a proof file that is not there":          {old: lastFile, new: "gone_test.go:TestReal\n    next", want: "x/gone_test.go, which cannot be read"},
		"a proof file that does not parse":        {old: "x/" + lastFile, new: "x/broken/bad_test.go:TestBroken\n    next", want: "cannot be read"},
		"a proof outside the repository":          {old: "x/" + lastFile, new: "../beside_test.go:TestBeside\n    next", want: "a path inside the repository"},
		"a proof test that stands in a comment":   {old: last, new: "TestInAComment\n    next", want: "does not declare"},
		"a proof that is no test function":        {old: last, new: "TestWithoutT\n    next", want: "as a test"},
		"a proof with another name for t":         {old: last, new: "TestOtherName\n    next"},
		"a proof that Go skips for its name":      {old: last, new: "Testhelper\n    next", want: "does not name a test"},
		"a proof with testing under another name": {old: lastFile, new: "alias_test.go:TestAliased\n    next"},
		"a proof with testing dot-imported":       {old: lastFile, new: "dot_test.go:TestDotImported\n    next"},
		"a proof of another package's T":          {old: lastFile, new: "impostor_test.go:TestImpostor\n    next", want: "as a test"},
		"a proof of a local T":                    {old: lastFile, new: "nothing_test.go:TestLocalType\n    next", want: "as a test"},
		"a number where text is read":             {old: "id: second", new: "id: 2", want: "write \"2\" in quotes"},
		"a sentence that is a boolean":            {old: "Does the second thing.", new: "false", want: "write \"false\" in quotes"},
		"an internal entry without a reason":      {old: "  # Not for a person.\n", new: "", want: "has no reason"},
		"a reason on the entry's own line":        {old: "  # Not for a person.\n  - /c/", new: "  - /c/ # Not for a person."},
		"a comment with no words":                 {old: "  # Not for a person.\n  - /c/", new: "  - /c/ #", want: "has no reason"},
		"an empty item in next":                   {old: "[later]", new: "[later, null]", want: "an empty list item"},
		"an empty item in surfaces":               {old: `["/b"]`, new: `["/b", ~]`, want: "an empty list item"},
		"a proof file that starts with _":         {old: lastFile, new: "_retired_test.go:TestReal\n    next", want: "Go leaves out"},
		"a proof file that starts with a dot":     {old: lastFile, new: ".hidden_test.go:TestReal\n    next", want: "Go leaves out"},
		"a proof file under testdata":             {old: lastFile, new: "testdata/t_test.go:TestReal\n    next", want: "Go leaves out"},
		"a proof file in a directory with _":      {old: "x/" + lastFile, new: "_old/t_test.go:TestReal\n    next", want: "Go leaves out"},
		"a proof path that starts with ./":        {old: "x/" + lastFile, new: "./x/made_test.go:TestReal\n    next"},
		"a proof with an empty result list":       {old: lastFile, new: "empty_test.go:TestEmpty\n    next"},
		"an unknown key":                          {old: "component: made-up", new: "component: made-up\nstate: done", want: "field state not found"},
		"a part of another repository's function": {old: "id: second", new: "part_of: group/other:second\n    id: second", want: "field part_of not found"},
		"an id twice":                             {old: "internal:", new: "  - {id: first, name: F, does: D., issue: o#2}\ninternal:", want: `the id "first" stands twice`},
		"no id":                                   {old: "- id: first\n    name", new: "- name", want: "no `id` or no `name`"},
		"no name":                                 {old: "    name: First\n", new: "", want: "no `id` or no `name`"},
		"an empty sentence":                       {old: "Does the first thing.", new: `""`, want: "has 0 characters"},
		"a sentence of 121 characters":            {old: "Does the first thing.", new: strings.Repeat("é", 121), want: "has 121 characters"},
		"no read day":                             {old: "    read: 2026-01-02\n", new: "", want: "`read` is \"\""},
		"a read day that has not come":            {old: "read: 2026-01-02", new: "read: 2026-12-20", want: "a day that has not come"},
		"no surfaces":                             {old: `["/b"]`, new: "[]", without: []string{"TYPE /b"}, want: "has no `surfaces`"},
		"nothing registered":                      {without: surfaces, want: "no type and no command is registered"},
		"a planned id of spaces":                  {old: "internal:", new: "  - {id: \"  \", name: X, does: D., issue: o#2}\ninternal:", want: "give it an `id`"},
		"a planned name of spaces":                {old: "name: Later", new: `name: "  "`, want: "give it an `id`"},
		"a prefix that is empty":                  {old: "- /c/", new: "- /c/\n  - \"\" # why", want: "must start with /"},
		"a prefix of the root":                    {old: "- /c/", new: "- /c/\n  - / # why", want: "must start with /"},
		"a sentence of spaces":                    {old: "Does the first thing.", new: `"  "`, want: "has 0 characters"},
		"a name of spaces":                        {old: "name: First", new: `name: "  "`, want: "no `id` or no `name`"},
		"a second document":                       {old: "  - /c/\n", new: "  - /c/\n---\nstate: done\n", want: "second YAML document"},
	} {
		t.Run(name, func(t *testing.T) {
			if !strings.Contains(madeUpList, c.old) {
				t.Fatalf("the made-up list holds no %q", c.old)
			}
			document := madeUpList
			if c.old != "" {
				document = strings.Replace(document, c.old, c.new, 1)
			}
			patterns := slices.DeleteFunc(append(slices.Clone(surfaces), c.more...), func(p string) bool {
				return slices.Contains(c.without, p)
			})

			findings := checkFunctions([]byte(document), patterns, root, now)

			switch {
			case c.want == "" && len(findings) != 0:
				t.Errorf("findings = %q, want none", findings)
			case c.want != "" && (len(findings) != 1 || !strings.Contains(findings[0], c.want)):
				t.Errorf("findings = %q, want one with %q", findings, c.want)
			}
		})
	}
}

func TestAStaleSurfaceListIsNamed(t *testing.T) {
	current := surfaceList([]string{"TYPE /b", "COMMAND /c", "COMMAND /b"})
	if want := surfacesHeader + "COMMAND /b\nTYPE /b\nCOMMAND /c\n"; current != want {
		t.Fatalf("surfaceList = %q, want %q", current, want)
	}
	difference := surfaceDifference(surfaceList([]string{"COMMAND /c", "COMMAND /b", "TYPE /gone"}), current)
	for _, want := range []string{"mise run gen-functions", "missing: TYPE /b", "too much: TYPE /gone"} {
		if !strings.Contains(difference, want) {
			t.Errorf("difference = %q, want it to hold %q", difference, want)
		}
	}
}
