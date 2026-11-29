package model_test

import (
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// TestAtLeastOne_ModelInput: a model input's `atLeastOne` is published with the
// input's schema, and an authored component is held to it (go-kure/launcher#1770).
func TestAtLeastOne_ModelInput(t *testing.T) {
	const inputs = `  inputs:
    cfg:
      type: object
      properties:
        a: {type: string}
        b: {type: array, items: {type: string}}
      atLeastOne:
        - keys: [a, b]
`
	const parts = `
    - id: p
      name: p
      type: configmap@v1
      properties: {}
`
	tr, _ := registered(t, traitWhenDoc(inputs, parts))
	validate := func(cfg map[string]any) error {
		return validateAuthored(tr, []oam.Component{{Name: "orders", Type: webappType, Properties: map[string]any{"cfg": cfg}}})
	}
	const want = `properties.cfg: at least one of "a" and "b" is required`
	for name, cfg := range map[string]map[string]any{"neither": {}, "an empty array": {"b": []any{}}} {
		t.Run(name, func(t *testing.T) {
			if err := validate(cfg); err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("error = %v, want it to contain %q", err, want)
			}
		})
	}
	t.Run("one set", func(t *testing.T) {
		if err := validate(map[string]any{"a": "x"}); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})
}
