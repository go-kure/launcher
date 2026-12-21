package kurel

import (
	"fmt"
	"sort"
)

func gateAppYAML(kind, props string) string {
	return fmt.Sprintf(`apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: gates
  namespace: default
spec:
  components:
    - name: web
      type: %s
      properties:%s%s`, kind, gateBase(kind), props)
}

// profileWithSpec is a ClusterProfile whose spec is the given YAML mapping body.
func profileWithSpec(spec string) string {
	return "apiVersion: launcher.gokure.dev/v1alpha1\nkind: ClusterProfile\nmetadata:\n  name: test-cluster\nspec:" + spec
}

// summarize names the kinds and names of docs, for a readable failure.
func summarize(docs []map[string]any) []string {
	var out []string
	for _, d := range docs {
		meta, _ := d["metadata"].(map[string]any)
		out = append(out, fmt.Sprintf("%v/%v", d["kind"], meta["name"]))
	}
	sort.Strings(out)
	return out
}

// gateBase is the one property a component of the kind needs besides the gated one
// under test: a workload takes an image, a service takes a port.
func gateBase(kind string) string {
	if kind == "service" {
		return "\n        ports:\n          - port: 80"
	}
	return "\n        image: ghcr.io/example/web:v1.0.0"
}
