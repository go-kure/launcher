package kurel

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

// The hints of a component definition (go-kure/launcher#1833) are written to stderr when `kurel build`
// loads it, one "hint:" line each, and change nothing a build produces.

// runKurelBoth runs kurel with args and returns what it wrote to stdout and to stderr.
func runKurelBoth(t *testing.T, args ...string) (string, string, error) {
	t.Helper()
	cmd := NewKurelCommand()
	var stdout, stderr bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return stdout.String(), stderr.String(), err
}

func buildExampleBoth(t *testing.T, edit func(dir string)) (string, string, error) {
	t.Helper()
	dir := copyComponentDefinitionExample(t, edit)
	return runKurelBoth(t, "build", dir, "--profile", filepath.Join(dir, "cluster.yaml"))
}

// The example's definition marks what its CRD holds, so building it prints no hint.
func TestBuildCommand_ComponentDefinitionExampleDrawsNoHint(t *testing.T) {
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
func TestBuildCommand_ComponentDefinitionHintsGoToStderr(t *testing.T) {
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
