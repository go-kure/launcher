package kurel

import (
	"strings"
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
			app:  webApp("external-secret", "{secretName: creds, store: store, data: [{secretKey: A, remoteRef: {key: a}}], target: {template: {data: {since: "+at+"}}}}"),
			want: []string{`since: "` + at + `"`},
		},
		{
			name: "external secret tags",
			app:  webApp("external-secret", "{secretName: creds, store: store, dataFrom: [{find: {tags: {day: 2026-01-01}}}]}"),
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
				// The external-secret trait takes its store from the profile's classes.
				out, err := runKurel(t, "build", modelPackage(t, tc.app, nil), "--profile", "testdata/store-profile.yaml")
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
          found: "${ '%s'.format([inputs.database.byDate]) }"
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
		{"written", modelApp("settings.acme.example@v1", "{database: {byDate: {2026-03-28T00:00:00+01:00: written}}}"), "found: '{2026-03-28T00:00:00+01:00: written}'"},
		{"default", modelApp("settings.acme.example@v1", "{}"), "found: '{2026-01-01: default}'"},
		{"passed to a model", modelApp("outer.acme.example@v1", "{}"), "found: '{2026-03-28T00:00:00+01:00: passed}'"},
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
	app := modelApp("configmap@v1", `{data: {1: x, "1": y}}`)
	_, err := buildModelPackage(t, modelPackage(t, app, nil))
	requireRefused(t, err, "line 10", `"1"`)
}

// A mapping key is written as plain or quoted text. Each reader of an authored document refuses an
// alias, an anchor and a tag on a key, at the top of a mapping and below it: the application, the
// values file, a model, and the text an expression reads with yaml.parse.
func TestBuildCommand_KeyNotWrittenAsTextIsRefused(t *testing.T) {
	const (
		asText = "write the key as plain or quoted text"
		// a model document refuses an anchor or an alias anywhere, on a key too
		noIndirection = "YAML anchors, aliases and merge keys are not supported"
		model         = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Model
metadata:
  name: settings.acme.example
  version: v1
spec:
  inputs:
    text: {type: string, default: x}
    database: {type: object, additionalProperties: true, default: %DEFAULT%}
  outputs: {}
  components:
    - id: cm
      type: configmap@v1
      properties:
        data:
          found: "${ string(yaml.parse(inputs.text).orValue({}).size()) }"
`
	)
	// parsed is the refusal of yaml.parse: its text is a value of an input, so it names no key
	cases := []struct{ name, doc, why, inModel, parsed string }{
		{"alias", "{a: &k b, *k : x}", "mapping key *k is an alias: " + asText, noIndirection, "a mapping key is an alias: " + asText},
		{"alias below", "{a: &k b, m: [{*k : x}]}", "mapping key *k is an alias: " + asText, noIndirection, "a mapping key is an alias: " + asText},
		{"anchor", "{&k a: x}", `mapping key "a" has an anchor: ` + asText, noIndirection, "a mapping key has an anchor: " + asText},
		{"anchor below", "{m: [{&k a: x}]}", `mapping key "a" has an anchor: ` + asText, noIndirection, "a mapping key has an anchor: " + asText},
		{"tag", "{!!str a: x}", `mapping key "a" has a tag: ` + asText, asText, "a mapping key has a tag: " + asText},
		{"tag below", "{m: [{!local a: x}]}", `mapping key "a" has a tag: ` + asText, asText, "a mapping key has a tag: " + asText},
	}
	build := func(t *testing.T, props, defaultValue string, values string) error {
		t.Helper()
		files := map[string]string{"models/settings.yaml": strings.ReplaceAll(model, "%DEFAULT%", defaultValue)}
		var args []string
		if values != "" {
			files["kurel.yaml"] = packageOf("string", "y")
			files["values.yaml"] = values
		}
		dir := modelPackage(t, modelApp("settings.acme.example@v1", props), files)
		if values != "" {
			args = []string{"--values", dir + "/values.yaml"}
		}
		_, err := buildModelPackage(t, dir, args...)
		return err
	}
	for _, tc := range cases {
		t.Run("application/"+tc.name, func(t *testing.T) {
			requireRefused(t, build(t, "{database: "+tc.doc+"}", "{}", ""), tc.why)
		})
		t.Run("values file/"+tc.name, func(t *testing.T) {
			requireRefused(t, build(t, "{}", "{}", tc.doc+"\n"), tc.why)
		})
		t.Run("model/"+tc.name, func(t *testing.T) {
			requireRefused(t, build(t, "{}", tc.doc, ""), tc.inModel)
		})
		t.Run("yaml.parse/"+tc.name, func(t *testing.T) {
			requireRefused(t, build(t, "{text: '"+tc.doc+"'}", "{}", ""), tc.parsed)
		})
	}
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
