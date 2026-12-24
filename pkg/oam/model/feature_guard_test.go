package model_test

import (
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam/model"
)

// A required field of a feature holds a value only while the feature is on, so a model reads
// it only where inputs.<feature>.enabled is known to be true (go-kure/launcher#2072).

// whenData is dataPart with the when.
func whenData(when, data string) string {
	return strings.Replace(dataPart(data), "      type: configmap@v1\n", "      type: configmap@v1\n      when: \""+when+"\"\n", 1)
}

func compile(t *testing.T, doc string) error {
	t.Helper()
	m, err := model.Load([]byte(doc))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	_, err = model.Compile(m)
	return err
}

func TestFeature_GuardRefuses(t *testing.T) {
	read := func(expr string) string { return dataPart("          x: \"${ " + expr + " }\"\n") }
	tests := []struct{ name, locals, parts string }{
		{"a field", "", read("inputs.smtp.host")},
		{"a key", "", read("inputs.smtp['host']")},
		{"the whole group", "", read("inputs.smtp")},
		{"a computed key", "", read("inputs.smtp[self.name]")},
		{"a computed in", "", read("self.name in inputs.smtp")},
		{"a comprehension", "", read("inputs.smtp.map(k, k)")},
		{"a local of the group", "  locals:\n    - name: s\n      expr: \"${ inputs.smtp }\"\n", read("locals.s")},
		{"a comparison with true", "", read("inputs.smtp.enabled == true ? inputs.smtp.host : ''")},
		{"a local that holds the switch", "  locals:\n    - name: on\n      expr: \"${ inputs.smtp.enabled }\"\n", read("locals.on ? inputs.smtp.host : ''")},
		{"another feature's switch", "", read("inputs.metrics.enabled ? inputs.smtp.host : ''")},
		{"the false branch", "", read("inputs.smtp.enabled ? '' : inputs.smtp.host")},
		{"left of the and", "", read("inputs.smtp.host == 'x' && inputs.smtp.enabled")},
		{"right of an or", "", read("inputs.smtp.enabled || inputs.smtp.host == 'x'")},
		{"right of an or of its negation's negation", "", read("!!inputs.smtp.enabled || inputs.smtp.host == 'x'")},
		{"a test inside a comprehension", "", read("[1].map(i, inputs.smtp.enabled ? inputs.smtp.host : '')")},
		{"a when with an or", "", whenData("${ inputs.smtp.enabled || inputs.metrics.enabled }", "          x: \"${ inputs.smtp.host }\"\n")},
		{"the next trait", "", dataPart("          x: \"y\"\n") + "      traits:\n" +
			"        - type: first.acme.example@v1\n          when: \"${ inputs.smtp.enabled }\"\n          properties: {}\n" +
			"        - type: second.acme.example@v1\n          properties:\n            x: \"${ inputs.smtp.host }\"\n"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := compile(t, inputsDoc(featureInputs+tc.locals, tc.parts))
			wantInvalid(t, err, "inputs.smtp.enabled")
		})
	}
}

// Each of the four places guards: a component's or a trait's when, the true branch of a
// conditional, the right of `!on ||` and the right of `on &&`.
func TestFeature_GuardAccepts(t *testing.T) {
	doc := inputsDoc(featureInputs, dataPart(`          branch: "${ inputs.smtp.enabled ? inputs.smtp.host : 'none' }"
          either: "${ !inputs.smtp.enabled || inputs.smtp.host != '' }"
          both: "${ inputs.smtp.enabled && inputs.smtp.host != '' }"
          chain: "${ inputs.smtp.enabled && inputs.smtp.port > 0 && inputs.smtp.host != '' }"
          alternatives: "${ !inputs.smtp.enabled || inputs.smtp.port == 0 || inputs.smtp.host == 'h' }"
          whole: "${ inputs.smtp.enabled ? inputs.smtp.host + inputs.smtp['host'] : '' }"
          optional: "${ inputs.smtp.port }"
          unrequired: "${ inputs.metrics }"
          undeclared: "${ 'zz' in inputs.api }"
          nested: "${ inputs.api.note == null }"
`))
	for name, tc := range map[string]struct {
		props map[string]any
		want  map[string]any
	}{
		"off": {nil, map[string]any{"branch": "none", "either": true, "both": false, "chain": false, "alternatives": true, "whole": "", "optional": int64(587)}},
		"on": {
			map[string]any{"smtp": map[string]any{"enabled": true, "host": "h"}},
			map[string]any{"branch": "h", "either": true, "both": true, "chain": true, "alternatives": true, "whole": "hh", "optional": int64(587)},
		},
	} {
		t.Run(name, func(t *testing.T) {
			wantData(t, emitted(t, doc, tc.props, 1)[0], tc.want)
		})
	}

	places := map[string]string{
		"a component's when": whenData("${ inputs.smtp.enabled }", "          x: \"${ inputs.smtp.host }\"\n"),
		"a when with more terms": whenData("${ inputs.smtp.enabled && inputs.smtp.host != '' }",
			"          x: \"${ inputs.smtp }\"\n"),
		"a trait's when": dataPart("          x: \"y\"\n") + "      traits:\n" +
			"        - type: first.acme.example@v1\n          when: \"${ inputs.smtp.enabled }\"\n" +
			"          properties:\n            x: \"${ inputs.smtp.host }\"\n",
		"an earlier component": whenData("${ inputs.smtp.enabled }", "          x: y\n") +
			"    - id: next\n      name: next\n      type: configmap@v1\n      properties:\n        data:\n" +
			"          x: \"${ inputs.smtp.enabled && components.cfg.name != '' }\"\n",
	}
	for name, parts := range places {
		t.Run(name, func(t *testing.T) {
			if err := compile(t, inputsDoc(featureInputs, parts)); err != nil {
				t.Fatalf("Compile: %v", err)
			}
		})
	}
}

// A settings group is always there, and so are its declared keys: a test for either is an
// error of the document, which says what to write instead.
func TestFeature_PresenceTestsRefused(t *testing.T) {
	tests := []struct{ name, expr, want string }{
		{"a feature is null", "inputs.smtp == null", "inputs.smtp.enabled"},
		{"a group is not null", "inputs.api != null", "always there"},
		{"null first", "null == inputs.api", "always there"},
		{"a feature's key", "'host' in inputs.smtp", "always there"},
		{"a group's key", "'cpu' in inputs.api", "always there"},
	}
	for _, tc := range tests {
		for place, parts := range map[string]string{
			"a property": dataPart("          x: \"${ " + tc.expr + " }\"\n"),
			"a when":     whenData("${ "+tc.expr+" }", "          x: y\n"),
		} {
			t.Run(tc.name+" in "+place, func(t *testing.T) {
				wantInvalid(t, compile(t, inputsDoc(featureInputs, parts)), tc.want)
			})
		}
	}
}
