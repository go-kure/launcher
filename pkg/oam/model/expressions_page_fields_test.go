package model_test

import (
	"os"
	"strings"
	"testing"
)

// The page shows how to give a key of an object input a value of one's own. The expression is
// right in each of the three states of the key: the object not written, the key not written and
// the key written.
func TestExpressionsPageObjectInputExample(t *testing.T) {
	const example = "inputs.database == null || inputs.database.size == null ? '10Gi' : inputs.database.size"
	const when = "${ inputs.database != null && inputs.database.enabled == true }"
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
      properties:
        size: {type: string}
        enabled: {type: boolean}
`
	doc := strings.Replace(modelHeader, "  components:\n", inputs+"  components:\n", 1) +
		dataPart(`          size: "${ `+example+` }"
          there: "${ inputs.database == null ? false : 'size' in inputs.database }"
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
		there bool
	}{
		{"nothing written", map[string]any{}, 1, "10Gi", false},
		{"key not written", map[string]any{"database": map[string]any{}}, 1, "10Gi", true},
		{"key written", map[string]any{"database": map[string]any{"size": "1Gi", "enabled": true}}, 2, "1Gi", true},
	}
	for _, state := range states {
		t.Run(state.name, func(t *testing.T) {
			got := emitted(t, doc, state.props, state.parts)
			wantData(t, got[0], map[string]any{"size": state.size, "there": state.there})
		})
	}
}
