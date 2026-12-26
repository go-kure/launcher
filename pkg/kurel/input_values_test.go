package kurel

import (
	"context"
	"reflect"
	"testing"
	"time"

	"sigs.k8s.io/yaml"
)

// A date or a time that a package input holds is its text, as a default, from a
// values file and from --set, in a list and in an object, as a value and as a
// key, whatever the zone of the process. The test sets that zone, so it does not
// run in parallel.
func TestBuild_DatesInInputsAreTheirText(t *testing.T) {
	const (
		written = "2026-03-28T00:00:00+01:00"
		day     = "2026-01-01"
		doc     = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Package
metadata: {name: shop.example.org, version: v1.0.0}
spec:
  inputs:
    day: {type: string, default: 2026-01-01}
    at: {type: string, default: 2026-03-28T00:00:00+01:00}
    since:
      type: object
      additionalProperties: true
      # a package document takes a key as text only, so the key is quoted here
      default: {at: 2026-03-28T00:00:00+01:00, byKey: {"2026-03-28T00:00:00+01:00": x}}
    all: {type: array, items: {type: string}, default: [2026-03-28T00:00:00+01:00]}
  components:
    - id: settings
      type: configmap@v1
      properties:
        data:
          day: "${ inputs.day }"
          at: "${ inputs.at }"
          later: "${ string(timestamp(inputs.since.at) + duration('48h')) }"
          first: "${ string(timestamp(inputs.all[0]) + duration('48h')) }"
          whole: "${ json.encode(inputs.since) }"
`
	)
	want := map[string]string{
		"day":   day,
		"at":    written,
		"later": "2026-03-30T00:00:00+01:00",
		"first": "2026-03-30T00:00:00+01:00",
		"whole": `{"at":"` + written + `","byKey":{"` + written + `":"x"}}`,
	}

	machine := time.Local
	t.Cleanup(func() { time.Local = machine })
	for _, zone := range []string{"UTC", "Europe/Brussels"} {
		loaded, err := time.LoadLocation(zone)
		if err != nil {
			t.Fatalf("load %s: %v", zone, err)
		}
		time.Local = loaded
		for from, values := range map[string]Values{
			"default": {},
			"values file": {Files: files("day: " + day + "\nat: " + written + "\nsince: {at: " + written +
				", byKey: {" + written + ": x}}\nall: [" + written + "]\n")},
			"--set": {Set: []string{"day=" + day, "at=" + written}},
		} {
			in := buildInput(t, doc)
			in.Values = values
			res, err := Build(context.Background(), in)
			if err != nil {
				t.Errorf("%s, %s: Build: %v", zone, from, err)
				continue
			}
			var got struct {
				Data map[string]string `json:"data"`
			}
			if err := yaml.Unmarshal(res.YAML, &got); err != nil {
				t.Fatalf("%s, %s: read the output: %v", zone, from, err)
			}
			if !reflect.DeepEqual(got.Data, want) {
				t.Errorf("%s, %s: data = %q, want %q", zone, from, got.Data, want)
			}
		}
	}
}

// A value that reaches a component through an input is checked by the component's
// schema, as a written one is.
func TestBuild_InputValueIsCheckedByTheComponent(t *testing.T) {
	in := buildInput(t, `apiVersion: launcher.gokure.dev/v1alpha1
kind: Package
metadata: {name: shop.example.org, version: v1.0.0}
spec:
  inputs:
    env: {type: array, items: {type: object, additionalProperties: true}}
  components:
    - id: web
      type: webservice@v1
      properties: {image: registry.example/web:v1, env: "${ inputs.env }"}
`)
	in.Values = Values{Files: files("env:\n- {name: LOG_LEVEL, value: 7}\n")}
	_, err := Build(context.Background(), in)
	requireRefusal(t, err, "env[0].value", "expected string")
}
