package kurel

import (
	"flag"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// examples/README.md and the README of each example package are pages of the
// repository and of the website. These tests hold what a page shows of a file or
// a build equal to it, and run every kurel command a page gives
// (go-kure/launcher#2293). Commands run from the repository root, as the pages
// write them.
//
// The words after a fence's language say where its text comes from. GitHub and
// the website show neither:
//
//	{file="path"}      the file
//	{shows="stdout"}   what the last kurel command above writes
//	{shows="messages"} what that command says beside the manifests
//	{shows="part"}     lines of that output which the page's first build has not
//
// A block of any other kind than a command has one of them.

var updateExamples = flag.Bool("update-examples", false, "renew the file and output blocks of the example pages")

const (
	examplesOverview = "examples/README.md"
	// A longer YAML block is folded, so the text around it stays in sight.
	foldAbove = 60
)

var (
	pageFence   = regexp.MustCompile("^```([a-z]*)(?: \\{(file|shows)=\"([^\"]*)\"\\})?$")
	writtenKind = regexp.MustCompile(`(?m)^kind: (\S+)$`)
	mainLink    = regexp.MustCompile(`https://github\.com/go-kure/launcher/(?:blob|tree)/main/([^)\s#]+)`)
	rootLink    = regexp.MustCompile(`\]\((/[^)\s#]+)`)
)

// examplePage is what a page was seen to hold.
type examplePage struct {
	built, files  []string
	output, kinds bool
}

func TestExamplePages(t *testing.T) {
	t.Chdir("../../..")
	docsMap := readFile(t, "site/docs-map.yaml")
	overview := readFile(t, examplesOverview)
	pages := []string{examplesOverview}
	for _, name := range examplePackages(t) {
		page := "examples/" + name + "/README.md"
		pages = append(pages, page)
		if !strings.Contains(overview, "[`"+name+"`](/"+page+")") {
			t.Errorf("%s: no link to %s", examplesOverview, page)
		}
	}

	for _, page := range pages {
		t.Run(page, func(t *testing.T) {
			if !strings.Contains(docsMap, "{source: "+page+", ") {
				t.Errorf("site/docs-map.yaml mounts no page from %s", page)
			}
			seen := checkExamplePage(t, page)
			if page == examplesOverview {
				return
			}
			dir := path.Dir(page)
			if !slices.Contains(seen.built, dir) {
				t.Errorf("no `kurel build %s` command", dir)
			}
			if !slices.Contains(seen.files, dir+"/package.yaml") {
				t.Errorf("no block shows %s/package.yaml", dir)
			}
			if !seen.output {
				t.Error("no block shows what a build writes")
			}
			if !seen.kinds {
				t.Error("no `It writes: ` line names the kinds")
			}
		})
	}
}

// checkExamplePage holds one page, and renews its blocks under
// -update-examples.
func checkExamplePage(t *testing.T, page string) examplePage {
	t.Helper()
	text := readFile(t, page)
	for _, link := range slices.Concat(mainLink.FindAllStringSubmatch(text, -1), rootLink.FindAllStringSubmatch(text, -1)) {
		if _, err := os.Stat("./" + link[1]); err != nil {
			t.Errorf("a link names no file: %v", err)
		}
	}

	var (
		seen                  examplePage
		out, kinds            []string
		stdout, stderr, first string
		folded                bool
	)
	lines := strings.Split(text, "\n")
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		out = append(out, line)
		switch {
		case strings.HasPrefix(line, "<details>"):
			folded = true
		case line == "</details>":
			folded = false
		}
		if list, ok := strings.CutPrefix(line, "It writes: "); ok {
			for _, m := range backticked.FindAllStringSubmatch(list, -1) {
				kinds = append(kinds, m[1])
			}
		}
		if !strings.HasPrefix(line, "```") {
			continue
		}
		open := pageFence.FindStringSubmatch(line)
		if open == nil {
			t.Fatalf("line %d: %q is no fence this test reads", i+1, line)
		}
		end := i + 1
		for end < len(lines) && lines[end] != "```" {
			end++
		}
		if end == len(lines) {
			t.Fatalf("line %d: the block does not end", i+1)
		}
		lang, mark, value := open[1], open[2], open[3]
		body := strings.Join(lines[i+1:end], "\n") + "\n"

		// want is the whole text of a block that a file or a build gives.
		var want string
		switch {
		case mark == "" && lang == "bash":
			commands := strings.ReplaceAll(body, "\\\n", " ")
			for command := range strings.Lines(commands) {
				args, ok := strings.CutPrefix(strings.TrimSpace(command), "kurel ")
				if !ok {
					continue
				}
				fields := strings.Fields(args)
				var err error
				if stdout, stderr, err = run(t, fields...); err != nil {
					t.Errorf("kurel %s: %v\n%s", args, err, stderr)
				}
				if len(fields) > 1 && fields[0] == "build" {
					seen.built = append(seen.built, fields[1])
					if first == "" {
						first = stdout
					}
				}
			}
		case mark == "file":
			seen.files = append(seen.files, value)
			want = readFile(t, value)
		case value == "stdout":
			seen.output = true
			want = stdout
			if kinds != nil {
				var written []string
				for _, m := range writtenKind.FindAllStringSubmatch(stdout, -1) {
					if !slices.Contains(written, m[1]) {
						written = append(written, m[1])
					}
				}
				if !slices.Equal(kinds, written) {
					t.Errorf("line %d: the page says it writes %v, the build writes %v", i+1, kinds, written)
				}
				seen.kinds, kinds = true, nil
			}
		case value == "messages":
			want = stderr
		case value == "part":
			if !strings.Contains("\n"+stdout, "\n"+body) {
				t.Errorf("line %d: the build above does not write:\n%s", i+1, body)
			}
			if strings.Contains("\n"+first, "\n"+body) {
				t.Errorf("line %d: the page's first build writes these lines too:\n%s", i+1, body)
			}
		default:
			t.Errorf("line %d: the block is no command and names no file or output it is taken from", i+1)
		}
		if (mark == "file" || value == "stdout" || value == "messages") && body != want {
			if *updateExamples && want != "" {
				body = want
			} else {
				t.Errorf("line %d: the block differs from its source; renew with\n"+
					"go test ./pkg/cmd/kurel -run TestExamplePages -update-examples", i+1)
			}
		}
		if lang == "yaml" && !folded && strings.Count(body, "\n") > foldAbove {
			t.Errorf("line %d: more than %d lines of YAML stand open; fold them in <details>", i+1, foldAbove)
		}
		out = append(out, strings.Split(strings.TrimSuffix(body, "\n"), "\n")...)
		out = append(out, "```")
		i = end
	}
	if kinds != nil {
		t.Error("an `It writes: ` line has no output block after it")
	}
	if renewed := strings.Join(out, "\n"); *updateExamples && renewed != text {
		if err := os.WriteFile(page, []byte(renewed), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return seen
}
