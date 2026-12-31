package kurel

import (
	"bytes"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The table of examples/README.md says which package builds on which shared
// profile. These tests hold the table to what kurel does
// (go-kure/launcher#2293). The commands under it run in TestExamplePages.

const (
	exampleProfiles = "examples/cluster-profiles"
	productionFile  = "examples/production.yaml"
)

var backticked = regexp.MustCompile("`([^`]+)`")

var exampleColumns = []string{"Package", "What it shows", "Builds on", "Builds on, when you add", "Does not build on"}

// A cell may say "all six" for every shared profile; the word is their number.
var (
	allProfiles = regexp.MustCompile(`^all ([a-z]+)(:|$)`)
	numberWords = []string{"no", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine", "ten"}
)

type exampleRow struct {
	name                        string
	plain, withValues, notBuilt []string
	values                      string // the file the values cell names
	// reasons holds, for each profile of the last cell, the words its reason
	// quotes from the build's own message.
	reasons map[string][]string
}

func sharedProfiles(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(exampleProfiles)
	if err != nil || len(entries) == 0 {
		t.Fatalf("no shared profile: %v", err)
	}
	var names []string
	for _, entry := range entries {
		name, ok := strings.CutSuffix(entry.Name(), ".yaml")
		if !ok {
			t.Fatalf("%s/%s: a shared profile is a .yaml file", exampleProfiles, entry.Name())
		}
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func examplePackages(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir("examples")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		if entry.IsDir() && entry.Name() != "cluster-profiles" {
			names = append(names, entry.Name())
		}
	}
	return names
}

// exampleTable reads the rows of the first table of examples/README.md: package,
// what it shows, builds on, builds on with a values file, does not build on.
func exampleTable(t *testing.T, profiles []string) []exampleRow {
	t.Helper()
	// In the last cell a word in backticks that is no profile is part of a
	// reason.
	named := func(cell string) []string {
		if m := allProfiles.FindStringSubmatch(strings.TrimSpace(cell)); m != nil {
			if slices.Index(numberWords, m[1]) != len(profiles) {
				t.Fatalf("a cell says %q, there are %d profiles", m[0], len(profiles))
			}
			return slices.Clone(profiles)
		}
		var out []string
		for _, m := range backticked.FindAllStringSubmatch(cell, -1) {
			if slices.Contains(profiles, m[1]) {
				out = append(out, m[1])
			}
		}
		return out
	}
	var rows []exampleRow
	inTable := false
	for line := range strings.Lines(readFile(t, "examples/README.md")) {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "|") {
			if inTable {
				break
			}
			continue
		}
		cells := strings.Split(strings.Trim(line, "|"), "|")
		if !inTable {
			inTable = true
			for i := range cells {
				cells[i] = strings.TrimSpace(cells[i])
			}
			if !slices.Equal(cells, exampleColumns) {
				t.Fatalf("the columns are %q, want %q", cells, exampleColumns)
			}
			continue
		}
		if strings.HasPrefix(strings.TrimSpace(cells[0]), "---") {
			continue
		}
		if len(cells) != 5 {
			t.Fatalf("a row has %d cells, want 5: %s", len(cells), line)
		}
		name := backticked.FindStringSubmatch(cells[0])
		if name == nil {
			t.Fatalf("a row names no package: %s", line)
		}
		// In the two columns of what builds, a word in backticks is a profile or
		// the values argument.
		for _, cell := range cells[2:4] {
			for _, m := range backticked.FindAllStringSubmatch(cell, -1) {
				if !slices.Contains(profiles, m[1]) && !strings.HasPrefix(m[1], "--values ") {
					t.Fatalf("%q is no shared profile: %s", m[1], line)
				}
			}
		}
		row := exampleRow{name: name[1], plain: named(cells[2]), withValues: named(cells[3]), notBuilt: named(cells[4])}
		for _, m := range backticked.FindAllStringSubmatch(cells[3], -1) {
			if file, ok := strings.CutPrefix(m[1], "--values "); ok {
				row.values = file
			}
		}
		// The last cell is one "profiles: reason" clause per sentence.
		row.reasons = map[string][]string{}
		for clause := range strings.SplitSeq(cells[4], ". ") {
			head, reason, _ := strings.Cut(clause, ": ")
			var words []string
			for _, m := range backticked.FindAllStringSubmatch(reason, -1) {
				words = append(words, m[1])
			}
			for _, profile := range named(head) {
				row.reasons[profile] = words
			}
		}
		rows = append(rows, row)
	}
	if len(rows) == 0 {
		t.Fatal("examples/README.md has no table")
	}
	return rows
}

func TestExamplesTable(t *testing.T) {
	t.Chdir("../../..")
	profiles := sharedProfiles(t)
	rows := exampleTable(t, profiles)

	var listed []string
	for _, row := range rows {
		listed = append(listed, row.name)
	}
	slices.Sort(listed)
	if packages := examplePackages(t); !slices.Equal(listed, packages) {
		t.Fatalf("the table lists %v, examples/ holds %v", listed, packages)
	}

	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			dir := "examples/" + row.name
			if _, stderr, err := run(t, "validate", dir); err != nil {
				t.Errorf("validate: %v\n%s", err, stderr)
			}
			all := slices.Concat(row.plain, row.withValues, row.notBuilt)
			slices.Sort(all)
			if !slices.Equal(all, profiles) {
				t.Fatalf("the row names %v, each of %v must stand in one cell", all, profiles)
			}
			if len(row.withValues) > 0 && row.values == "" {
				t.Fatal("the values cell names no `--values <file>`")
			}
			build := func(profile string, values ...string) error {
				args := []string{"build", dir, "--profile", exampleProfiles + "/" + profile + ".yaml"}
				for _, file := range values {
					args = append(args, "--values", file)
				}
				_, _, err := run(t, args...)
				return err
			}
			for _, profile := range row.plain {
				if err := build(profile); err != nil {
					t.Errorf("%s: the table says it builds: %v", profile, err)
				}
			}
			for _, profile := range row.withValues {
				if err := build(profile); err == nil {
					t.Errorf("%s: builds with no values file, the table says it needs one", profile)
				}
				if err := build(profile, row.values); err != nil {
					t.Errorf("%s with %s: the table says it builds: %v", profile, row.values, err)
				}
			}
			production := dir + "/" + productionFile
			_, statErr := os.Stat(production)
			for _, profile := range row.notBuilt {
				var said []string
				if err := build(profile); err == nil {
					t.Errorf("%s: builds, the table says it does not", profile)
				} else {
					said = append(said, err.Error())
				}
				if statErr == nil {
					if err := build(profile, production); err == nil {
						t.Errorf("%s: builds with %s, the table says it does not", profile, production)
					} else {
						said = append(said, err.Error())
					}
				}
				words := row.reasons[profile]
				if len(words) == 0 {
					t.Errorf("%s: the reason quotes no word of the build's message", profile)
				}
				for _, word := range words {
					if !strings.Contains(strings.Join(said, "\n"), word) {
						t.Errorf("%s: the reason quotes %q, the build says: %s", profile, word, said)
					}
				}
			}
		})
	}
}

// The page of notes shows the build with an existing database server on one
// profile, and says the same settings work on the three others that have no
// PostgreSQL operator.
func TestExamplesNotesOwnDatabase(t *testing.T) {
	t.Chdir("../../..")
	for _, profile := range []string{"minimal", "getting-started", "nginx-certmanager-vault", "gateway-certmanager-aws"} {
		if _, stderr, err := run(t, "build", "examples/notes",
			"--profile", exampleProfiles+"/"+profile+".yaml",
			"--set", "exposure=public", "--set", "database.enabled=false",
			"--set", "externalDatabase.enabled=true", "--set", "externalDatabase.host=db.example.com"); err != nil {
			t.Errorf("%s: %v\n%s", profile, err, stderr)
		}
	}
}

// A package stands alone, so it holds its own copy of each shared profile its
// examples name.
func TestExamplesProfileCopies(t *testing.T) {
	const root = "../../../examples/"
	for file, profile := range map[string]string{
		"hello-web/examples/production-profile.yaml": "prod",
		"notes/examples/production-profile.yaml":     "prod",
		"portal/examples/cluster-profile.yaml":       "getting-started",
		"portal/examples/dev-profile.yaml":           "dev",
		"mailer/examples/cluster-profile.yaml":       "getting-started",
		"report/examples/cluster-profile.yaml":       "minimal",
	} {
		shared := "cluster-profiles/" + profile + ".yaml"
		if !bytes.Equal([]byte(readFile(t, root+file)), []byte(readFile(t, root+shared))) {
			t.Errorf("%s differs from %s", file, shared)
		}
	}
}
