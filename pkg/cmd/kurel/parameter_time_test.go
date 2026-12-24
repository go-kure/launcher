package kurel

import (
	"fmt"
	"testing"
	"time"
)

// packageOf gives a kurel.yaml with one parameter p of the type, with the default where one is given.
func packageOf(typ, def string) string {
	if def != "" {
		def = "\n      default: " + def
	}
	return fmt.Sprintf(`apiVersion: launcher.gokure.dev/v1alpha1
kind: Package
metadata:
  name: shop
  version: "1.0.0"
spec:
  parameters:
    - name: p
      type: %s%s
`, typ, def)
}

// inBothZones runs the check with the zone of the process set to UTC and to Europe/Brussels, so the
// test does not run in parallel.
func inBothZones(t *testing.T, check func(zone string)) {
	t.Helper()
	machine := time.Local
	t.Cleanup(func() { time.Local = machine })
	for _, zone := range []string{"UTC", "Europe/Brussels"} {
		loaded, err := time.LoadLocation(zone)
		if err != nil {
			t.Fatalf("load %s: %v", zone, err)
		}
		time.Local = loaded
		check(zone)
	}
}

// buildParameter builds the package with the value from the default of p, or from a values file.
func buildParameter(t *testing.T, app, typ, value string, supplied bool, models map[string]string) (string, error) {
	t.Helper()
	files := map[string]string{}
	for name, content := range models {
		files[name] = content
	}
	if !supplied {
		files["kurel.yaml"] = packageOf(typ, value)
		return buildModelPackage(t, modelPackage(t, app, files))
	}
	files["kurel.yaml"] = packageOf(typ, "")
	files["values.yaml"] = "p: " + value + "\n"
	dir := modelPackage(t, app, files)
	return buildModelPackage(t, dir, "--values", dir+"/values.yaml")
}

// An array or object parameter is put into the application as YAML: a time as a value keeps its
// written offset, and a time as a key is its text, in a block and in a flow mapping.
func TestBuildCommand_TimeInAStructuredParameter(t *testing.T) {
	const model = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Model
metadata:
  name: settings.acme.example
  version: v1
spec:
  inputs:
    database: {type: object, additionalProperties: true}
  outputs: {}
  components:
    - id: cm
      type: configmap@v1
      properties:
        data:
          %s
`
	later := map[string]string{"models/settings.yaml": fmt.Sprintf(model,
		`later: "${ string(timestamp('all' in inputs.database ? inputs.database.all[0] : inputs.database.since) + duration('48h')) }"`)}
	whole := map[string]string{"models/settings.yaml": fmt.Sprintf(model, `whole: "${ json.encode(inputs.database) }"`)}
	cases := []struct{ typ, block, flow, value, keyed string }{
		{
			typ:   "object",
			block: "\n        database: \"${p}\"",
			flow:  `{database: "${p}"}`,
			value: "{since: 2026-03-28T00:00:00+01:00}",
			keyed: "{byDate: {2026-03-28T00:00:00+01:00: x}}",
		},
		{
			typ:   "array",
			block: "\n        database:\n          all: \"${p}\"",
			flow:  `{database: {all: "${p}"}}`,
			value: "[2026-03-28T00:00:00+01:00]",
			keyed: "[{2026-03-28T00:00:00+01:00: x}]",
		},
	}
	inBothZones(t, func(zone string) {
		for _, supplied := range []bool{false, true} {
			for _, tc := range cases {
				t.Log(zone, supplied, tc.typ)
				app := modelApp("settings.acme.example@v1", tc.block)
				out, err := buildParameter(t, app, tc.typ, tc.value, supplied, later)
				requireBuilt(t, out, err, `later: "2026-03-30T00:00:00+01:00"`)
				for _, props := range []string{tc.block, tc.flow} {
					app = modelApp("settings.acme.example@v1", props)
					out, err = buildParameter(t, app, tc.typ, tc.keyed, supplied, whole)
					requireBuilt(t, out, err, `"2026-03-28T00:00:00+01:00":"x"`)
				}
			}
		}
	})
}
