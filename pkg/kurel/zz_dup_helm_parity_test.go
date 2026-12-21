package kurel

import (
	"bytes"
	"testing"
)

// buildManifests runs kurel build and returns its stdout.
func buildManifests(t *testing.T, appPath, profilePath string) string {
	t.Helper()
	var out, stderr bytes.Buffer
	if err := buildInto(&out, &stderr, appPath, profilePath, ""); err != nil {
		t.Fatalf("kurel build %s: %v\nstderr: %s", appPath, err, stderr.String())
	}
	return out.String()
}
