package kurel

import (
	"testing"
	"time"
)

// YAML reads an unquoted date or time as a time also where it is a map key, and a time key builds
// by the zone of the machine: two spellings of one time are one key on one machine and two on
// another, and a time key passed on to a model becomes text with the name of the zone. So the key
// is refused where the document is read. The test sets the zone of the process, so it does not run
// in parallel.
func TestBuildCommand_TimestampKeyIsRefusedEverywhere(t *testing.T) {
	const open = `apiVersion: launcher.gokure.dev/v1alpha1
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
          a: b
`
	const defaulted = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Model
metadata:
  name: settings.acme.example
  version: v1
spec:
  inputs:
    database:
      type: object
      additionalProperties: true
      default:
        byDate: {2026-01-01: one}
  outputs: {}
  components:
    - id: cm
      type: configmap@v1
      properties:
        data:
          a: b
`
	const outer = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Model
metadata:
  name: outer.acme.example
  version: v1
spec:
  outputs: {}
  components:
    - id: inner
      type: settings.acme.example@v1
      properties:
        database:
          byDate: {2026-03-28T00:00:00+01:00: 1, '2026-03-28 00:00:00 +0100 CET': 2}
`
	cases := []struct {
		name, app string
		models    map[string]string
		want      string
	}{
		{
			name:   "application",
			app:    modelApp("settings.acme.example@v1", "{database: {byDate: {2026-03-28T00:00:00+01:00: true}}}"),
			models: map[string]string{"models/settings.yaml": open},
			want:   `map key "2026-03-28T00:00:00+01:00" is a timestamp: write the key as a quoted string`,
		},
		{
			name:   "two spellings of one time",
			app:    modelApp("settings.acme.example@v1", "{database: {byDate: {2026-03-28T00:00:00+05:30: 1, 2026-03-28T00:00:00.0+05:30: 2}}}"),
			models: map[string]string{"models/settings.yaml": open},
			want:   `map key "2026-03-28T00:00:00+05:30" is a timestamp`,
		},
		{
			name:   "model default",
			app:    modelApp("settings.acme.example@v1", "{}"),
			models: map[string]string{"models/settings.yaml": defaulted},
			want:   `map key "2026-01-01" is a timestamp`,
		},
		{
			name:   "passed to a model",
			app:    modelApp("outer.acme.example@v1", "{}"),
			models: map[string]string{"models/settings.yaml": open, "models/outer.yaml": outer},
			want:   `map key "2026-03-28T00:00:00+01:00" is a timestamp`,
		},
	}
	machine := time.Local
	t.Cleanup(func() { time.Local = machine })
	for _, zone := range []string{"UTC", "Europe/Brussels", "Asia/Kolkata"} {
		loaded, err := time.LoadLocation(zone)
		if err != nil {
			t.Fatalf("load %s: %v", zone, err)
		}
		time.Local = loaded
		for _, tc := range cases {
			t.Run(zone+"/"+tc.name, func(t *testing.T) {
				_, err := buildModelPackage(t, modelPackage(t, tc.app, tc.models))
				requireRefused(t, err, tc.want)
			})
		}
	}
}
