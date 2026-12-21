package kurel

import (
	"bytes"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/yaml"
)

// buildWithProfile runs `kurel build` on appYAML with profile and returns the
// emitted objects.
func buildWithProfile(t *testing.T, appYAML, profile string) ([]map[string]any, error) {
	t.Helper()
	dir := t.TempDir()
	appPath := writeTempFile(t, dir, "app.yaml", appYAML)
	profilePath := writeTempFile(t, dir, "cluster.yaml", profile)

	cmd := NewKurelCommand()
	var out, errOut bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetArgs([]string{"build", appPath, "--profile", profilePath})
	if err := cmd.Execute(); err != nil {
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

// kindNames returns the names of the emitted objects of kind.
func kindNames(docs []map[string]any, kind string) []string {
	var names []string
	for _, doc := range docs {
		if doc["kind"] != kind {
			continue
		}
		name, _, _ := unstructured.NestedString(doc, "metadata", "name")
		names = append(names, name)
	}
	return names
}

// namedDoc returns the emitted object of kind and name, failing the test when
// there is none.
func namedDoc(t *testing.T, docs []map[string]any, kind, name string) map[string]any {
	t.Helper()
	var have []string
	for _, doc := range docs {
		if doc["kind"] != kind {
			continue
		}
		got, _, _ := unstructured.NestedString(doc, "metadata", "name")
		if got == name {
			return doc
		}
		have = append(have, got)
	}
	t.Fatalf("no %s named %q; the %s objects are %v", kind, name, kind, have)
	return nil
}

// objectNameRouteProfile gives an `httproute` trait its traffic sources, so a
// route's backends get a synthesized ingress NetworkPolicy.
const objectNameRouteProfile = `apiVersion: launcher.gokure.dev/v1alpha1
kind: ClusterProfile
metadata:
  name: test-cluster
spec:
  capabilities:
    httproute:
      rendering:
        networkPolicy:
          trafficSources:
            - namespace: gateway-system
`

func wantNestedString(t *testing.T, doc map[string]any, want string, fields ...string) {
	t.Helper()
	got, found, err := unstructured.NestedString(doc, fields...)
	if err != nil || !found || got != want {
		t.Errorf("%s = %q (found %v, err %v), want %q", strings.Join(fields, "."), got, found, err, want)
	}
}
