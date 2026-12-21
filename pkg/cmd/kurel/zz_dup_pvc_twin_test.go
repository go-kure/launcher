package kurel

import (
	"bytes"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

// buildPVCDocs runs `kurel build` on appYAML and returns stdout split into one
// decoded object per document. Stderr is kept apart, since a force-replace
// claim prints a data-loss warning there.
func buildPVCDocs(t *testing.T, appYAML string) ([]map[string]any, string, error) {
	t.Helper()
	return buildPVCDocsWithProfile(t, appYAML, testClusterYAML)
}

// buildPVCDocsWithProfile is buildPVCDocs against the ClusterProfile profileYAML.
func buildPVCDocsWithProfile(t *testing.T, appYAML, profileYAML string) ([]map[string]any, string, error) {
	t.Helper()
	dir := t.TempDir()
	appPath := writeTempFile(t, dir, "app.yaml", appYAML)
	profilePath := writeTempFile(t, dir, "cluster.yaml", profileYAML)

	cmd := NewKurelCommand()
	var out, errOut bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetArgs([]string{"build", appPath, "--profile", profilePath})
	if err := cmd.Execute(); err != nil {
		return nil, errOut.String(), err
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
	return docs, errOut.String(), nil
}

// jobOwnerProps is the properties of the job component that owns a twin's claim.
func jobOwnerProps() map[string]any { return rawJobProps("ghcr.io/example/job:v1.0.0") }

func labelOf(obj map[string]any, key string) string {
	md, _ := obj["metadata"].(map[string]any)
	labels, _ := md["labels"].(map[string]any)
	v, _ := labels[key].(string)
	return v
}
