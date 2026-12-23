package components_test

import (
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

// TestDirectGenerate_RefusesAForeignSelectorLabel: generated without the
// transform, a workload kind would emit a selector that misses its own pods if
// an authored template label replaced a selector label (go-kure/launcher#2075).
func TestDirectGenerate_RefusesAForeignSelectorLabel(t *testing.T) {
	const key = "gokure.dev/component"
	pod := func(restart string) string {
		return "metadata:\n  labels:\n    " + key + ": other\nspec:\n" + restart +
			"  containers:\n  - name: app\n    image: reg/web:1\n"
	}
	template := "template:\n" + htIndent(pod(""), "  ")
	for typ, tc := range map[string]struct {
		handler oam.ComponentHandler
		props   string
	}{
		"deployment":            {&components.DeploymentHandler{}, template},
		"statefulset":           {&components.StatefulsetHandler{}, template},
		"daemonset":             {&components.DaemonsetHandler{}, template},
		"replicaset":            {&components.ReplicaSetHandler{}, "selector:\n  matchLabels:\n    tier: front\n" + template},
		"replicationcontroller": {&components.ReplicationControllerHandler{}, template},
		"job":                   {&components.JobHandler{}, "template:\n" + htIndent(pod("  restartPolicy: Never\n"), "  ")},
		"cronjob": {&components.CronjobHandler{}, "schedule: \"0 1 * * *\"\njobTemplate:\n  spec:\n    template:\n" +
			htIndent(pod("  restartPolicy: Never\n"), "      ")},
	} {
		t.Run(typ, func(t *testing.T) {
			comp := &oam.Component{Name: "web", Type: typ, Properties: ptObject(t, tc.props)}
			cfg, err := tc.handler.ToApplicationConfig(comp, "default")
			if err == nil {
				_, err = cfg.Generate(stack.NewApplication("web", "default", cfg))
			}
			if err == nil || !strings.Contains(err.Error(), key) {
				t.Errorf("error = %v, want a refusal naming %s", err, key)
			}
		})
	}
}
