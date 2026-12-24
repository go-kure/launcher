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

// A string parameter prints its value into the application, and a time would print with the name of
// the zone of the machine. So a time, and a map with a time key, are refused.
func TestBuildCommand_TimeForAStringParameterIsRefused(t *testing.T) {
	app := modelApp("configmap@v1", `{data: {greeting: "${p}"}}`)
	values := []string{
		"2026-03-28T00:00:00+01:00",
		"2026-03-28",
		"{2026-03-28T00:00:00+01:00: x}",
	}
	inBothZones(t, func(zone string) {
		for _, supplied := range []bool{false, true} {
			for _, value := range values {
				t.Log(zone, supplied, value)
				_, err := buildParameter(t, app, "string", value, supplied, nil)
				requireRefused(t, err, `parameter "p" (type string)`, "write the value in quotes")
			}
			out, err := buildParameter(t, app, "string", `"2026-03-28T00:00:00+01:00"`, supplied, nil)
			requireBuilt(t, out, err, `greeting: "2026-03-28T00:00:00+01:00"`)
		}
	})
}

// An array or object parameter is put into the application as YAML: a time as a value keeps its
// written offset, and a time as a key is refused. Inside a flow mapping the YAML writer quotes a
// time, so the key is refused at the substitution and not left to the check of the application.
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
          later: "${ string(('all' in inputs.database ? inputs.database.all[0] : inputs.database.since) + duration('48h')) }"
`
	models := map[string]string{"models/settings.yaml": model}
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
				out, err := buildParameter(t, app, tc.typ, tc.value, supplied, models)
				requireBuilt(t, out, err, `later: "2026-03-30T00:00:00+01:00"`)
				for _, props := range []string{tc.block, tc.flow} {
					app = modelApp("settings.acme.example@v1", props)
					_, err = buildParameter(t, app, tc.typ, tc.keyed, supplied, models)
					requireRefused(t, err, `is a timestamp: write the key as a quoted string, without a !!timestamp tag`)
				}
			}
		}
	})
}
