package model_test

import (
	"os"
	"strings"
	"testing"
)

// The page shows how to give a key of a group of settings a value of one's own, and how a
// feature's switch gates a part. Both are right in each state of the group: not written,
// switched off and switched on.
func TestExpressionsPageObjectInputExample(t *testing.T) {
	const example = "inputs.database.size == null ? '10Gi' : inputs.database.size"
	const when = "${ inputs.database.enabled }"
	page, err := os.ReadFile("../../../docs/kurel/expressions.md")
	if err != nil {
		t.Fatalf("read the page: %v", err)
	}
	for _, shown := range []string{example, when} {
		if !strings.Contains(string(page), "`"+shown+"`") {
			t.Fatalf("the page does not show %s", shown)
		}
	}

	const inputs = `  inputs:
    database:
      type: object
      enabledByDefault: false
      properties:
        size: {type: string}
`
	doc := strings.Replace(modelHeader, "  components:\n", inputs+"  components:\n", 1) +
		dataPart(`          size: "${ `+example+` }"
`) + `    - id: on
      name: "on"
      type: configmap@v1
      when: "` + when + `"
      properties:
        data:
          a: b
`
	states := []struct {
		name  string
		props map[string]any
		parts int
		size  string
	}{
		{"not written", map[string]any{}, 1, "10Gi"},
		{"switched off", map[string]any{"database": map[string]any{"enabled": false}}, 1, "10Gi"},
		{"switched on", map[string]any{"database": map[string]any{"enabled": true, "size": "1Gi"}}, 2, "1Gi"},
	}
	for _, state := range states {
		t.Run(state.name, func(t *testing.T) {
			got := emitted(t, doc, state.props, state.parts)
			wantData(t, got[0], map[string]any{"size": state.size})
		})
	}
}
