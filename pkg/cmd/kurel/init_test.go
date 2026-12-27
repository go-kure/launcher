package kurel

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// entries are the names below dir, sorted.
func entries(t *testing.T, dir string) []string {
	t.Helper()
	found, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range found {
		names = append(names, entry.Name())
	}
	return names
}

// What init writes into a directory it makes is a package that validates, and
// builds with the values file it names.
func TestInit_WritesAPackageThatBuilds(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "new", "hello")
	values := filepath.Join(dir, "values.yaml")

	stdout, stderr, err := run(t, "init", dir, "--name", "hello.example.org")
	if err != nil {
		t.Fatalf("init: %v", err)
	}
	if stdout != "" {
		t.Errorf("stdout = %q, want nothing", stdout)
	}
	requireHolds(t, stderr,
		filepath.Join(dir, "package.yaml"), values, filepath.Join(dir, "profile.yaml"),
		"kurel validate "+dir+"\n",
		"kurel build "+dir+" --values "+values+"\n",
	)
	if got, want := entries(t, dir), []string{"package.yaml", "profile.yaml", "values.yaml"}; !slices.Equal(got, want) {
		t.Errorf("files = %v, want %v", got, want)
	}

	_, stderr, err = run(t, "validate", dir)
	if err != nil {
		t.Fatalf("validate: %v\n%s", err, stderr)
	}
	requireHolds(t, stderr, "example default: ok, 3 objects")
	requireNoFindings(t, stderr)

	stdout, stderr, err = run(t, "build", dir, "--values", values)
	if err != nil {
		t.Fatalf("build: %v\n%s", err, stderr)
	}
	requireHolds(t, stdout, "kind: Deployment", "kind: Service", "name: hello-web", "image: example.org/hello:1.0.0")
}

// The directory written into is the one that was checked, the one the system
// reads: "link/../new" is beside the target of link, not beside link.
func TestInit_WritesWhereItLooked(t *testing.T) {
	root := writeFiles(t, map[string]string{"other/sub/a": "mine\n", "new/b": "mine\n"})
	if err := os.Symlink(filepath.Join(root, "other", "sub"), filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}

	if _, stderr, err := run(t, "init", root+"/link/../new", "--name", "hello.example.org"); err != nil {
		t.Fatalf("init: %v\n%s", err, stderr)
	}

	if got, want := entries(t, filepath.Join(root, "new")), []string{"b"}; !slices.Equal(got, want) {
		t.Errorf("new holds %v, want %v", got, want)
	}
	if got, want := entries(t, filepath.Join(root, "other", "new")), []string{"package.yaml", "profile.yaml", "values.yaml"}; !slices.Equal(got, want) {
		t.Errorf("other/new holds %v, want %v", got, want)
	}
}

// "a/missing/.." is nothing until missing is made, and then it is a.
func TestInit_RefusesWhatTheDirectoryTurnsOutToBe(t *testing.T) {
	dir := writeFiles(t, map[string]string{"notes.md": "mine\n"})

	_, _, err := run(t, "init", dir+"/missing/..", "--name", "hello.example.org")

	requireError(t, err, "init writes into an empty directory")
	if got := entries(t, dir); slices.Contains(got, "package.yaml") {
		t.Errorf("files = %v", got)
	}
}

// The commands init prints can be copied, whatever the directory is called.
func TestInit_QuotesTheCommandsItPrints(t *testing.T) {
	root := t.TempDir()

	_, stderr, err := run(t, "init", root+"/it's new", "--name", "hello.example.org")
	if err != nil {
		t.Fatalf("init: %v\n%s", err, stderr)
	}

	quoted := "'" + root + `/it'\''s new`
	requireHolds(t, stderr,
		"kurel validate "+quoted+"'\n",
		"kurel build "+quoted+"' --values "+quoted+"/values.yaml'\n",
	)
}

// A directory whose name starts with a dash is printed as a path, not a flag.
func TestInit_PrintsADashDirectoryAsAPath(t *testing.T) {
	t.Chdir(t.TempDir())

	_, stderr, err := run(t, "init", "--name", "hello.example.org", "--", "-demo")
	if err != nil {
		t.Fatalf("init: %v\n%s", err, stderr)
	}

	requireHolds(t, stderr, "kurel validate ./-demo\n", "kurel build ./-demo --values ./-demo/values.yaml\n")
}

// A shell reads more than a space: zsh takes a leading "=" for a command's path.
func TestInit_QuotesAWordAShellWouldExpand(t *testing.T) {
	t.Chdir(t.TempDir())

	_, stderr, err := run(t, "init", "=demo", "--name", "hello.example.org")
	if err != nil {
		t.Fatalf("init: %v\n%s", err, stderr)
	}

	requireHolds(t, stderr, "kurel validate '=demo'\n", "kurel build '=demo' --values '=demo/values.yaml'\n")
}

// Hidden entries, such as those of a new repository, are no reason to refuse.
func TestInit_DirectoryWithOnlyHiddenEntries(t *testing.T) {
	dir := writeFiles(t, map[string]string{".git/HEAD": "ref: refs/heads/main\n", ".gitignore": "out\n"})

	if _, stderr, err := run(t, "init", dir, "--name", "hello.example.org"); err != nil {
		t.Fatalf("init: %v\n%s", err, stderr)
	}
	if got := readFile(t, filepath.Join(dir, ".gitignore")); got != "out\n" {
		t.Errorf(".gitignore = %q", got)
	}
}

// Init refuses before it writes anything, and never over a file that is there.
func TestInit_Refuses(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		args  []string
		want  []string
	}{
		{"no name", nil, nil, []string{"--name"}},
		{"name without a domain", nil, []string{"--name", "hello"}, []string{`"hello" has no domain`}},
		{"name that is no name", nil, []string{"--name", "Hello.example.org"}, []string{"metadata.name"}},
		{"name that is more than a name", nil, []string{"--name", "hello.example.org # x"}, []string{"--name"}},
		{"file of the package", map[string]string{"package.yaml": "mine\n"}, []string{"--name", "hello.example.org"}, []string{`holds "package.yaml"`}},
		{"other file", map[string]string{"notes.md": "mine\n"}, []string{"--name", "hello.example.org"}, []string{`holds "notes.md"`}},
		{"directory", map[string]string{"src/a": "mine\n"}, []string{"--name", "hello.example.org"}, []string{`holds "src"`}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := writeFiles(t, c.files)
			before := entries(t, dir)

			stdout, _, err := run(t, append([]string{"init", dir}, c.args...)...)

			requireError(t, err, c.want...)
			if stdout != "" {
				t.Errorf("stdout = %q", stdout)
			}
			if got := entries(t, dir); !slices.Equal(got, before) {
				t.Errorf("files = %v, were %v", got, before)
			}
			for path, content := range c.files {
				if got := readFile(t, filepath.Join(dir, path)); got != content {
					t.Errorf("%s = %q, was %q", path, got, content)
				}
			}
		})
	}
}

// A directory that is not there is not made for a refused name, and a file is
// no directory.
func TestInit_Target(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "new")
	_, _, err := run(t, "init", missing, "--name", "hello")
	requireError(t, err, "has no domain")
	if _, statErr := os.Lstat(missing); statErr == nil {
		t.Errorf("%s was made for a refused name", missing)
	}

	file := filepath.Join(writeFiles(t, map[string]string{"app.yaml": "mine\n"}), "app.yaml")
	_, _, err = run(t, "init", file, "--name", "hello.example.org")
	requireError(t, err, "not a directory")
	if got := readFile(t, file); got != "mine\n" {
		t.Errorf("app.yaml = %q", got)
	}
}
