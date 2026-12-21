package kurel

import (
	"slices"
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"
)

// assertSourcesInApplicationBundle checks the shape a generated source gives an
// application (go-kure/launcher#783): the application bundle shop holds exactly
// the sources as its own applications, ahead of its groups, and no group holds
// one.
func assertSourcesInApplicationBundle(t *testing.T, cluster *stack.Cluster, sources ...string) {
	t.Helper()
	root := cluster.Node.Bundle
	if root == nil || root.Name != "shop" || len(cluster.Node.Children) != 0 {
		t.Fatalf("root bundle = %v with %d child nodes, want the one application bundle shop", root, len(cluster.Node.Children))
	}
	var own []string
	for _, a := range root.Applications {
		own = append(own, a.Name)
	}
	if !slices.Equal(own, sources) {
		t.Errorf("application bundle's own applications = %v, want the generated sources %v", own, sources)
	}
	for _, group := range root.Children {
		for _, a := range group.Applications {
			if slices.Contains(sources, a.Name) {
				t.Errorf("group %s holds generated source %s", group.Name, a.Name)
			}
		}
	}
}

// groupNames returns the application bundle's groups in order, each as
// "<name>: <applications>", and fails when a group does not depend on exactly
// the group before it.
func groupNames(t *testing.T, cluster *stack.Cluster) []string {
	t.Helper()
	var out []string
	var previous *stack.Bundle
	for _, group := range cluster.Node.Bundle.Children {
		var apps []string
		for _, a := range group.Applications {
			apps = append(apps, a.Name)
		}
		out = append(out, group.Name+": "+strings.Join(apps, " "))
		var want []*stack.Bundle
		if previous != nil {
			want = []*stack.Bundle{previous}
		}
		if !slices.Equal(group.DependsOn, want) {
			t.Errorf("group %s depends on %d bundle(s), want exactly the group before it", group.Name, len(group.DependsOn))
		}
		previous = group
	}
	return out
}

// helmAppHeader is an application of two helm components sharing one Helm
// repository URL, followed by an open policies list.
const helmAppHeader = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: shop
  namespace: default
spec:
  components:
    - name: api
      type: helm
      properties:
        chart: api
        version: 1.0.0
        source:
          url: https://charts.example.com
    - name: web
      type: helm
      properties:
        chart: web
        version: 2.0.0
        source:
          url: https://charts.example.com
`
