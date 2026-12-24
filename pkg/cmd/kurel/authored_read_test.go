package kurel

import (
	"testing"
)

// An unquoted date or time in a document an author writes is its text, and a number key is its text,
// so a package builds what is written and builds the same everywhere. Tests that set the zone of the
// process do not run in parallel.

// webApp gives an application of one webservice with the trait and its properties.
func webApp(trait, props string) string {
	return modelApp("webservice@v1", "{image: nginx:1.27, port: 8080}") + `      traits:
        - type: ` + trait + `
          properties: ` + props + "\n"
}

// A trait that prints a free value printed a time with the name of the zone of the machine.
func TestBuildCommand_DateInATraitIsItsText(t *testing.T) {
	const at = "2026-03-28T00:00:00+01:00"
	cases := []struct {
		name, app string
		want      []string
	}{
		{
			name: "ingress annotation",
			app:  webApp("ingress", "{rules: [{host: shop.example.com, paths: [{path: /}]}], annotations: {since: "+at+"}}"),
			want: []string{`since: "` + at + `"`},
		},
		{
			name: "httproute annotation",
			app:  webApp("httproute", "{parentRefs: [{name: gw}], rules: [{matches: [{path: {type: PathPrefix, value: /}}]}], annotations: {since: "+at+"}}"),
			want: []string{`since: "` + at + `"`},
		},
		{
			name: "external secret template data",
			app:  webApp("external-secret", "{secretName: creds, secretStoreRef: {name: store}, data: [{secretKey: A, remoteRef: {key: a}}], target: {template: {data: {since: "+at+"}}}}"),
			want: []string{`since: "` + at + `"`},
		},
		{
			name: "external secret tags",
			app:  webApp("external-secret", "{secretName: creds, secretStoreRef: {name: store}, dataFrom: [{find: {tags: {day: 2026-01-01}}}]}"),
			want: []string{`day: "2026-01-01"`},
		},
		{
			name: "network policy label",
			app:  webApp("networkpolicy", "{ingress: [{from: [{podSelector: {matchLabels: {day: 2026-01-01}}}]}]}"),
			want: []string{`day: "2026-01-01"`},
		},
	}
	inBothZones(t, func(zone string) {
		for _, tc := range cases {
			t.Run(zone+"/"+tc.name, func(t *testing.T) {
				out, err := buildModelPackage(t, modelPackage(t, tc.app, nil))
				requireBuilt(t, out, err, tc.want...)
			})
		}
	})
}

// A date is a map key like any other string, in an application, in a model default and in a value
// passed on to a model.
func TestBuildCommand_DateKeyIsItsText(t *testing.T) {
	const open = `apiVersion: launcher.gokure.dev/v1alpha1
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
        byDate: {2026-01-01: default}
  outputs: {}
  components:
    - id: cm
      type: configmap@v1
      properties:
        data:
          found: "${ inputs.database.byDate.map(k, k + '=' + string(inputs.database.byDate[k])).join(' ') }"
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
          byDate: {2026-03-28T00:00:00+01:00: passed}
`
	models := map[string]string{"models/settings.yaml": open, "models/outer.yaml": outer}
	cases := []struct{ name, app, want string }{
		{"written", modelApp("settings.acme.example@v1", "{database: {byDate: {2026-03-28T00:00:00+01:00: written}}}"), "found: 2026-03-28T00:00:00+01:00=written"},
		{"default", modelApp("settings.acme.example@v1", "{}"), "found: 2026-01-01=default"},
		{"passed to a model", modelApp("outer.acme.example@v1", "{}"), "found: 2026-03-28T00:00:00+01:00=passed"},
	}
	inBothZones(t, func(zone string) {
		for _, tc := range cases {
			t.Run(zone+"/"+tc.name, func(t *testing.T) {
				out, err := buildModelPackage(t, modelPackage(t, tc.app, models))
				requireBuilt(t, out, err, tc.want)
			})
		}
	})
}

// A number key is the text written: an expression finds it and format prints it.
func TestBuildCommand_NumberKeyIsItsText(t *testing.T) {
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
          found: "${ inputs.database.ports['8080'] }"
          printed: "${ '%s'.format([inputs.database.one]) }"
`
	app := modelApp("settings.acme.example@v1", "{database: {ports: {8080: http}, one: {1: one}}}")
	out, err := buildModelPackage(t, modelPackage(t, app, map[string]string{"models/settings.yaml": model}))
	requireBuilt(t, out, err, "found: http", `printed: '{1: one}'`)
}

// Two keys that read as one text are refused: one would silently replace the other.
func TestBuildCommand_TwoKeysOfOneTextAreRefused(t *testing.T) {
	app := modelApp("configmap@v1", "{data: {a: x, !!binary YQ==: y}}")
	_, err := buildModelPackage(t, modelPackage(t, app, nil))
	requireRefused(t, err, "line 10", `"a"`)
}

// Helm values with number keys build as before.
func TestBuildCommand_HelmValuesNumberKeys(t *testing.T) {
	app := modelApp("helm", `{chart: nginx, version: 1.0.0, source: {url: "https://charts.example.com"}, targetNamespace: web, values: {tcp: {8080: "default/shop:80"}}}`)
	out, err := buildModelPackage(t, modelPackage(t, app, nil))
	requireBuilt(t, out, err, `"8080": default/shop:80`)
}

// A date for a string parameter is its text, from a default, a values file and --set.
func TestBuildCommand_DateForAStringParameterIsItsText(t *testing.T) {
	app := modelApp("configmap@v1", `{data: {greeting: "${p}"}}`)
	inBothZones(t, func(zone string) {
		for _, value := range []string{"2026-03-28T00:00:00+01:00", "2026-01-01"} {
			for _, supplied := range []bool{false, true} {
				t.Log(zone, supplied, value)
				out, err := buildParameter(t, app, "string", value, supplied, nil)
				requireBuilt(t, out, err, `greeting: "`+value+`"`)
			}
			t.Log(zone, "--set", value)
			dir := modelPackage(t, app, map[string]string{"kurel.yaml": packageOf("string", "")})
			out, err := buildModelPackage(t, dir, "--set", "p="+value)
			requireBuilt(t, out, err, `greeting: "`+value+`"`)
		}
	})
}

// A Kubernetes time field takes RFC 3339 text: a date alone is refused with the field and the form,
// quoted or not.
func TestBuildCommand_DateOnlyForAKubernetesTimeFieldIsRefused(t *testing.T) {
	for _, value := range []string{"2030-01-01", `"2030-01-01"`} {
		app := modelApp("cnpg-databaserole", "{cluster: {name: db}, name: reader, validUntil: "+value+"}")
		_, err := buildModelPackage(t, modelPackage(t, app, nil))
		requireRefused(t, err, "validUntil", "RFC 3339", "2030-01-01T00:00:00Z")
	}
}
