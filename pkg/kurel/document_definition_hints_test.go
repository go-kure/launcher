package kurel_test

import (
	"path/filepath"
	"strings"
	"testing"
)

// Registering a component definition reports its hints (go-kure/launcher#1833), one for each, and
// they change nothing a build produces.

func buildExampleBoth(t *testing.T, edit func(dir string)) (string, string, error) {
	t.Helper()
	dir := copyComponentDefinitionExample(t, edit)
	return runDocumentBoth(t, "build", dir, "--profile", filepath.Join(dir, "cluster.yaml"))
}

// The example's definition marks what its CRD holds, so building it prints no hint.
func TestDocumentBuild_ComponentDefinitionExampleDrawsNoHint(t *testing.T) {
	_, stderr, err := buildExampleBoth(t, nil)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if strings.Contains(stderr, "hint:") {
		t.Errorf("stderr holds a hint:\n%s", stderr)
	}
}

// A field of the CRD that no marker covers and whose name suggests a class is a hint on stderr, one line
// per hint in the order of the paths, and the build's output on stdout is the build's as without it.
func TestDocumentBuild_ComponentDefinitionHintsGoToStderr(t *testing.T) {
	plain, err := buildComponentDefinitionExample(t, nil)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	add := editCRD(t, "              parallelism:\n", "              dbPassword:\n                type: string\n              apiToken:\n                type: string\n              parallelism:\n")
	stdout, stderr, err := buildExampleBoth(t, add)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if stdout != plain {
		t.Errorf("a hint changed what the build wrote to stdout:\n%s\nwant\n%s", stdout, plain)
	}
	var hints []string
	for _, line := range strings.Split(strings.TrimSpace(stderr), "\n") {
		if strings.HasPrefix(line, "hint: ") {
			hints = append(hints, line)
		}
	}
	if len(hints) != 2 {
		t.Fatalf("stderr holds %d hint lines, want 2:\n%s", len(hints), stderr)
	}
	for i, path := range []string{"spec.apiToken", "spec.dbPassword"} {
		if !strings.HasPrefix(hints[i], "hint: batch-job: "+path+": ") {
			t.Errorf("hint %d = %q, want it to start with %q", i, hints[i], "hint: batch-job: "+path+": ")
		}
	}
}
