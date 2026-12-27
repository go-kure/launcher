package kurel

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// packagedFixtures names the testdata scenarios that are built with package
// metadata, by directory name. Every test that renders the scenarios as a set
// passes it, so the plain labels are on the same scenarios in each.
var packagedFixtures = map[string]PackageMetadata{
	"webservice-packaged": {Name: "simple", Version: "1.0.0"},
}

// TestFixtures runs all scenario directories under testdata/.
// Each scenario directory must contain app.yaml and cluster.yaml.
// The expected output is compared against expected.yaml; it is what Render
// gives for the two files, the warnings and the manifests together (buildInto).
// A scenario listed in packagedFixtures is built as an application from a
// package of that name and version, so its output carries the plain labels.
// Set UPDATE_GOLDEN=1 to regenerate expected.yaml files.
func TestFixtures(t *testing.T) {
	scenarios, err := filepath.Glob("testdata/*/app.yaml")
	if err != nil {
		t.Fatalf("globbing fixture scenarios: %v", err)
	}
	if len(scenarios) == 0 {
		t.Fatal("no fixture scenarios found under testdata/*/app.yaml")
	}

	update := os.Getenv("UPDATE_GOLDEN") == "1"

	for _, appPath := range scenarios {
		dir := filepath.Dir(appPath)
		name := filepath.Base(dir)

		t.Run(name, func(t *testing.T) {
			profilePath := filepath.Join(dir, "cluster.yaml")
			expectedPath := filepath.Join(dir, "expected.yaml")

			var out bytes.Buffer
			if err := buildInto(&out, &out, appPath, profilePath, packagedFixtures[name]); err != nil {
				t.Fatalf("build failed: %v\noutput: %s", err, out.String())
			}
			got := out.String()

			if update {
				if err := os.WriteFile(expectedPath, []byte(got), 0644); err != nil {
					t.Fatalf("writing golden file %q: %v", expectedPath, err)
				}
				return
			}

			data, err := os.ReadFile(expectedPath)
			if err != nil {
				t.Fatalf("reading expected file %q: %v (run with UPDATE_GOLDEN=1 to generate)", expectedPath, err)
			}
			if strings.TrimSpace(got) != strings.TrimSpace(string(data)) {
				t.Errorf("fixture %q output mismatch:\nwant:\n%s\ngot:\n%s", name, data, got)
			}
		})
	}
}
