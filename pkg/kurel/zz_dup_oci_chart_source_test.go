package kurel

import (
	"bytes"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

// buildStdoutDocs is buildDocs with stderr kept apart, so the warning a
// deprecated type prints does not land among the manifests.
func buildStdoutDocs(t *testing.T, appYAML string) ([]map[string]any, string) {
	t.Helper()
	dir := t.TempDir()
	appPath := writeTempFile(t, dir, "app.yaml", appYAML)
	profilePath := writeTempFile(t, dir, "cluster.yaml", testClusterYAML)

	var out, errOut bytes.Buffer
	if err := buildInto(&out, &errOut, appPath, profilePath, ""); err != nil {
		t.Fatalf("build failed: %v\nstderr: %s", err, errOut.String())
	}

	var docs []map[string]any
	for _, raw := range strings.Split(out.String(), "\n---\n") {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		var obj map[string]any
		if err := yaml.Unmarshal([]byte(raw), &obj); err != nil {
			t.Fatalf("decoding output document: %v\n%s", err, raw)
		}
		docs = append(docs, obj)
	}
	return docs, out.String()
}
