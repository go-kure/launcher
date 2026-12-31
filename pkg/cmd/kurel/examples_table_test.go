package kurel

import (
	"bytes"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The table of examples/README.md says, for each package and shared profile,
// whether the package builds there: as it is, with a values file, or not. The
// package's page names the file and the reasons under "Cluster profiles". These
// tests hold both to what kurel does (go-kure/launcher#2293). The commands under
// the table run in TestExamplePages.

const (
	exampleProfiles = "examples/cluster-profiles"
	productionFile  = "examples/production.yaml"
	// In a page's list of reasons, this stands for every shared profile.
	everyProfile = "every shared profile"
)

var (
	backticked     = regexp.MustCompile("`([^`]+)`")
	valuesArgument = regexp.MustCompile(`--values (\S+)`)
)

// The columns before those of the profiles.
var exampleColumns = []string{"Package", "What it shows"}

type exampleRow struct {
	name                        string
	plain, withValues, notBuilt []string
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
// what it shows, then one column for each shared profile.
func exampleTable(t *testing.T, profiles []string) []exampleRow {
	t.Helper()
	var (
		rows    []exampleRow
		columns []string // the profiles, in the table's order
	)
	for line := range strings.Lines(readFile(t, examplesOverview)) {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "|") {
			if columns != nil {
				break
			}
			continue
		}
		cells := strings.Split(strings.Trim(line, "|"), "|")
		for i := range cells {
			cells[i] = strings.TrimSpace(cells[i])
		}
		if columns == nil {
			if len(cells) < len(exampleColumns) || !slices.Equal(cells[:len(exampleColumns)], exampleColumns) {
				t.Fatalf("the columns are %q, want %q and one for each profile", cells, exampleColumns)
			}
			columns = cells[len(exampleColumns):]
			if !slices.Equal(slices.Sorted(slices.Values(columns)), profiles) {
				t.Fatalf("the profile columns are %q, the shared profiles %q", columns, profiles)
			}
			continue
		}
		if strings.HasPrefix(cells[0], "---") {
			continue
		}
		if len(cells) != len(exampleColumns)+len(columns) {
			t.Fatalf("a row has %d cells, want %d: %s", len(cells), len(exampleColumns)+len(columns), line)
		}
		name := backticked.FindStringSubmatch(cells[0])
		if name == nil {
			t.Fatalf("a row names no package: %s", line)
		}
		row := exampleRow{name: name[1]}
		why := "](/examples/" + row.name + "/README.md#cluster-profiles)"
		for i, cell := range cells[len(exampleColumns):] {
			switch cell {
			case "yes":
				row.plain = append(row.plain, columns[i])
			case "[with values" + why:
				row.withValues = append(row.withValues, columns[i])
			case "[no" + why:
				row.notBuilt = append(row.notBuilt, columns[i])
			default:
				t.Fatalf("%s on %s: the cell %q is not `yes`, `[with values%s` or `[no%s`", row.name, columns[i], cell, why, why)
			}
		}
		rows = append(rows, row)
	}
	if len(rows) == 0 {
		t.Fatal("examples/README.md has no table")
	}
	return rows
}

// profileSection is the "Cluster profiles" section of a package's page.
func profileSection(t *testing.T, name string) string {
	t.Helper()
	page := "examples/" + name + "/README.md"
	_, rest, ok := strings.Cut(readFile(t, page), "\n## Cluster profiles\n")
	if !ok {
		t.Fatalf("%s: no `## Cluster profiles` section", page)
	}
	section, _, _ := strings.Cut(rest, "\n## ")
	return section
}

// reasonWords reads the list items "- `profile`, `profile`: reason" of a section
// and gives, for each profile, the words its reason quotes from the build's own
// message.
func reasonWords(section string, profiles []string) map[string][]string {
	var items []string
	inItem := false
	for line := range strings.Lines(section) {
		switch rest, ok := strings.CutPrefix(line, "- "); {
		case ok:
			items = append(items, strings.TrimSpace(rest))
			inItem = true
		case inItem && strings.HasPrefix(line, "  "):
			items[len(items)-1] += " " + strings.TrimSpace(line)
		default:
			inItem = false
		}
	}
	quoted := func(text string) []string {
		var words []string
		for _, m := range backticked.FindAllStringSubmatch(text, -1) {
			words = append(words, m[1])
		}
		return words
	}
	reasons := map[string][]string{}
	for _, item := range items {
		head, reason, _ := strings.Cut(item, ": ")
		named := quoted(head)
		if head == everyProfile {
			named = profiles
		}
		for _, profile := range named {
			reasons[profile] = quoted(reason)
		}
	}
	return reasons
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
			section := profileSection(t, row.name)
			var valuesFile string
			if len(row.withValues) > 0 {
				for _, m := range valuesArgument.FindAllStringSubmatch(section, -1) {
					if valuesFile != "" && m[1] != valuesFile {
						t.Fatalf("the page's section names two values files: %s and %s", valuesFile, m[1])
					}
					valuesFile = m[1]
				}
				if valuesFile == "" {
					t.Fatal("the page's section names no `--values <file>`")
				}
			}
			reasons := reasonWords(section, profiles)
			// The page gives a reason for no profile the table says builds.
			for _, profile := range profiles {
				if _, given := reasons[profile]; given && !slices.Contains(row.notBuilt, profile) {
					t.Errorf("%s: the page gives a reason it does not build, the table says it does", profile)
				}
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
				if err := build(profile, valuesFile); err != nil {
					t.Errorf("%s with %s: the table says it builds: %v", profile, valuesFile, err)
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
				words := reasons[profile]
				if len(words) == 0 {
					t.Errorf("%s: the page gives no reason that quotes a word of the build's message", profile)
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
		"ledger/examples/cluster-profile.yaml":       "prod",
		"search/examples/cluster-profile.yaml":       "prod",
		"shop/examples/cluster-profile.yaml":         "prod",
	} {
		shared := "cluster-profiles/" + profile + ".yaml"
		if !bytes.Equal([]byte(readFile(t, root+file)), []byte(readFile(t, root+shared))) {
			t.Errorf("%s differs from %s", file, shared)
		}
	}
}
