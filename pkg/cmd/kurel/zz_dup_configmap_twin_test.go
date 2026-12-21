package kurel

import (
	"testing"

	"sigs.k8s.io/yaml"
)

// kindTraitTwinApp is configMapTwinApp for any type that is both a kind
// component and a trait taking the kind's properties beside `name`.
func kindTraitTwinApp(t *testing.T, typ string, viaTrait bool, name string, props map[string]any, ownerTraits ...string) string {
	t.Helper()
	var decs []any
	for _, d := range ownerTraits {
		decs = append(decs, map[string]any{"type": d})
	}
	var comp map[string]any
	if viaTrait {
		traitProps := map[string]any{"name": name}
		for k, v := range props {
			traitProps[k] = v
		}
		comp = map[string]any{
			"name":       "owner",
			"type":       "job",
			"properties": jobOwnerProps(),
			"traits":     append([]any{map[string]any{"type": typ, "properties": traitProps}}, decs...),
		}
	} else {
		comp = map[string]any{"name": name, "type": typ, "properties": props}
		if len(decs) > 0 {
			comp["traits"] = decs
		}
	}
	app := map[string]any{
		"apiVersion": "launcher.gokure.dev/v1alpha1",
		"kind":       "Application",
		"metadata":   map[string]any{"name": "my-app", "namespace": "default"},
		"spec":       map[string]any{"components": []any{comp}},
	}
	out, err := yaml.Marshal(app)
	if err != nil {
		t.Fatalf("marshal app: %v", err)
	}
	return string(out)
}
