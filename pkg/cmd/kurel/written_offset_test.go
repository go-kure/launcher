package kurel

import (
	"testing"
	"time"
)

// An unquoted YAML timestamp is read as a time of the zone of the machine where its offset is that
// zone's. An expression reads it at its written offset, so the package builds the same everywhere.
// The test sets the zone of the process, so it does not run in parallel.
func TestBuildCommand_UnquotedTimestampBuildsTheSameEverywhere(t *testing.T) {
	const model = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Model
metadata:
  name: settings.acme.example
  version: v1
spec:
  inputs:
    database:
      type: object
      additionalProperties: true
      default: {since: 2026-03-28T00:00:00+01:00}
  outputs: {}
  components:
    - id: cm
      type: configmap@v1
      properties:
        data:
          later: "${ string(('start' in inputs.database ? inputs.database.start : inputs.database.since) + duration('48h')) }"
          listed: "${ 'start' in inputs.database ? string([inputs.database][0].start + duration('48h')) : '-' }"
          found: "${ 'byDate' in inputs.database ? string(inputs.database.start in inputs.database.byDate) : '-' }"
`
	apps := map[string]string{
		"written": "{database: {start: 2026-03-28T00:00:00+01:00}}",
		"default": "{}",
		"keyed":   "{database: {start: 2026-03-28T00:00:00+01:00, byDate: {2026-03-28T00:00:00+05:30: true, 2026-03-28T00:00:00+01:00: true}}}",
	}
	machine := time.Local
	t.Cleanup(func() { time.Local = machine })
	for _, zone := range []string{"UTC", "Europe/Brussels"} {
		loaded, err := time.LoadLocation(zone)
		if err != nil {
			t.Fatalf("load %s: %v", zone, err)
		}
		time.Local = loaded
		for name, props := range apps {
			dir := modelPackage(t, modelApp("settings.acme.example@v1", props), map[string]string{"models/settings.yaml": model})
			out, err := buildModelPackage(t, dir)
			t.Log(zone, name)
			requireBuilt(t, out, err, `later: "2026-03-30T00:00:00+01:00"`)
			if name == "keyed" {
				requireBuilt(t, out, err, `found: "true"`)
			}
		}
	}
}
