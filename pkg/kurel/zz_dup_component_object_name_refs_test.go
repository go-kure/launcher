package kurel

import (
	"bytes"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

// buildWithProfile runs `kurel build` on appYAML with profile and returns the
// emitted objects.
func buildWithProfile(t *testing.T, appYAML, profile string) ([]map[string]any, error) {
	t.Helper()
	dir := t.TempDir()
	appPath := writeTempFile(t, dir, "app.yaml", appYAML)
	profilePath := writeTempFile(t, dir, "cluster.yaml", profile)

	var out, errOut bytes.Buffer
	if err := buildInto(&out, &errOut, appPath, profilePath, ""); err != nil {
		return nil, err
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
	return docs, nil
}
