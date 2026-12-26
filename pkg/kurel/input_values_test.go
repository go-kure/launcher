package kurel

import (
	"context"
	"reflect"
	"testing"
	"time"

	"sigs.k8s.io/yaml"
)

// A date or a time that a package input holds is its text: as a default, from a
// values file and from --set, in a list and in an object, as a value and as a
// key, whatever the zone of the process. Each source gives its own day and time,
// so a source that is ignored shows. A list and an object have no --set form. The
// test sets the zone, so it does not run in parallel.
func TestBuild_DatesInInputsAreTheirText(t *testing.T) {
	const doc = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Package
metadata: {name: shop.example.org, version: v1.0.0}
spec:
  inputs:
    day: {type: string, default: 2026-01-01}
    at: {type: string, default: 2026-03-28T00:00:00+01:00}
    since:
      type: object
      additionalProperties: true
      # a package document takes a key as text only, so a date key is quoted here
      default: {at: 2026-03-28T00:00:00+01:00, byKey: {"2026-03-28T00:00:00+01:00": x}}
    all: {type: array, items: {type: string}, default: [2026-03-28T00:00:00+01:00]}
    list:
      type: array
      items: {type: object, additionalProperties: true}
      default: [{"2026-03-28T00:00:00+01:00": y}]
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
          listed: "${ json.encode(inputs.list) }"
`
	// want is the output where the day and the time are those, and the object and
	// the lists hold the time held, which is later two days on.
	want := func(day, at, held, later string) map[string]string {
		return map[string]string{
			"day":    day,
			"at":     at,
			"later":  later,
			"first":  later,
			"whole":  `{"at":"` + held + `","byKey":{"` + held + `":"x"}}`,
			"listed": `[{"` + held + `":"y"}]`,
		}
	}
	// Both held times have their two days on across a change of the clock in Brussels.
	const (
		byDefault, byDefaultLater = "2026-03-28T00:00:00+01:00", "2026-03-30T00:00:00+01:00"
		inFile, inFileLater       = "2026-10-24T00:00:00+02:00", "2026-10-26T00:00:00+02:00"
		bySet                     = "2026-03-27T23:30:00+01:00"
	)
	sources := map[string]struct {
		values Values
		want   map[string]string
	}{
		"default": {want: want("2026-01-01", byDefault, byDefault, byDefaultLater)},
		"values file": {
			values: Values{Files: files("day: 2026-02-02\nat: " + inFile + "\nsince: {at: " + inFile +
				", byKey: {" + inFile + ": x}}\nall: [" + inFile + "]\nlist: [{" + inFile + ": y}]\n")},
			want: want("2026-02-02", inFile, inFile, inFileLater),
		},
		"--set": {
			values: Values{Set: []string{"day=2026-03-03", "at=" + bySet}},
			want:   want("2026-03-03", bySet, byDefault, byDefaultLater),
		},
	}

	machine := time.Local
	t.Cleanup(func() { time.Local = machine })
	for _, zone := range []string{"UTC", "Europe/Brussels"} {
		loaded, err := time.LoadLocation(zone)
		if err != nil {
			t.Fatalf("load %s: %v", zone, err)
		}
		time.Local = loaded
		for from, source := range sources {
			in := buildInput(t, doc)
			in.Values = source.values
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
			if !reflect.DeepEqual(got.Data, source.want) {
				t.Errorf("%s, %s: data = %q, want %q", zone, from, got.Data, source.want)
			}
		}
	}
}

// A values file takes a mapping key as plain or quoted text only, as the other
// documents an author writes do (TestDocumentBuild_KeyNotWrittenAsTextIsRefused).
// It refuses an anchor or an alias anywhere, on a key too.
func TestReadValuesFile_KeyNotWrittenAsText(t *testing.T) {
	const (
		tag           = `has a tag: write the key as plain or quoted text`
		noIndirection = "YAML anchors, aliases and merge keys are not supported"
	)
	for name, tc := range map[string]struct{ doc, why string }{
		"alias":        {"{a: &k b, *k : x}", noIndirection},
		"alias below":  {"{a: &k b, m: [{*k : x}]}", noIndirection},
		"anchor":       {"{&k a: x}", noIndirection},
		"anchor below": {"{m: [{&k a: x}]}", noIndirection},
		"tag":          {"{!!str a: x}", `mapping key "a" ` + tag},
		"tag below":    {"{m: [{!local a: x}]}", `mapping key "a" ` + tag},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := readValuesFile(ValuesFile{Name: "a.yaml", Data: []byte(tc.doc + "\n")})
			requireRefusal(t, err, "a.yaml", tc.why)
		})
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
