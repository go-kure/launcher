package kurel

import (
	"strings"
	"testing"
)

// selectorApp is one daemonset component with the selector given, and podLabels
// as its authored pod template labels.
func selectorApp(selector, podLabels map[string]any, traits ...any) map[string]any {
	template := map[string]any{"spec": map[string]any{"containers": []any{
		map[string]any{"name": "agent", "image": "ghcr.io/example/agent:v1.0.0"},
	}}}
	if podLabels != nil {
		template["metadata"] = map[string]any{"labels": podLabels}
	}
	component := map[string]any{
		"name": "agent", "type": "daemonset",
		"properties": map[string]any{"selector": selector, "template": template},
	}
	if traits != nil {
		component["traits"] = traits
	}
	return map[string]any{
		"apiVersion": "launcher.gokure.dev/v1alpha1",
		"kind":       "Application",
		"metadata":   map[string]any{"name": "my-daemon", "namespace": "default"},
		"spec":       map[string]any{"components": []any{component}},
	}
}

// TestWorkloadSelectorMustSelectItsTemplate: launcher adds no `app` label, so a
// selector on one the author wrote nowhere selects no pod of the workload, and
// the build refuses it (go-kure/launcher#2075). A selector on a label the
// author, a trait or launcher itself puts on the pods builds.
func TestWorkloadSelectorMustSelectItsTemplate(t *testing.T) {
	app := map[string]any{"matchLabels": map[string]any{"app": "agent"}}

	_, err := renderLabelInvariantErr(t, selectorApp(app, nil))
	if err == nil || !strings.Contains(err.Error(), `does not match the pod template`) {
		t.Fatalf("selector on an unauthored label: err = %v, want a refusal", err)
	}
	// The refusal says what an author writes to repair it.
	for _, repair := range []string{"under the pod template's metadata.labels", "leave the selector out"} {
		if !strings.Contains(err.Error(), repair) {
			t.Errorf("refusal %q does not say %q", err, repair)
		}
	}

	for name, doc := range map[string]map[string]any{
		"authored on the template": selectorApp(app, map[string]any{"app": "agent"}),
		"added by the metadata trait": selectorApp(app, nil, map[string]any{
			"type":       "metadata",
			"properties": map[string]any{"podMetadata": map[string]any{"labels": map[string]any{"app": "agent"}}},
		}),
		"added by launcher": selectorApp(map[string]any{"matchLabels": map[string]any{"launcher.gokure.dev/component": "agent"}}, nil),
	} {
		t.Run(name, func(t *testing.T) {
			renderLabelInvariant(t, doc)
		})
	}
}
