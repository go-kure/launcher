package kurel

import (
	"context"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"go.yaml.in/yaml/v3"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/model"
)

const valuesPackage = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Package
metadata:
  name: values.example.org
  version: v1.0.0
spec:
  inputs:
    replicas: {type: integer, default: 1}
    ratio: {type: number}
    debug: {type: boolean}
    greeting: {type: string, default: Hello}
    level: {type: string, enum: [info, warn]}
    port: {types: [string, integer]}
    exposure:
      type: class
      of: [networking.k8s.io/v1/IngressClass]
      default: internal
    hosts: {type: array, items: {type: string}}
    labels: {type: object, additionalPropertiesSchema: {type: string}}
    extra: {type: object, additionalProperties: true}
    tls:
      type: object
      properties:
        mode: {type: string, default: off, enum: [off, secret]}
        secretName: {type: string, requiredWhen: {key: mode, equals: secret}}
    host: {type: string}
    address: {type: string}
  exclusive:
    - keys: [host, address]
  components:
    - id: web
      type: webservice@v1
`

func valuesPkg(t *testing.T, doc string) *Package {
	t.Helper()
	pkg, err := Load(context.Background(), fstest.MapFS{"package.yaml": {Data: []byte(doc)}})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return pkg
}

// files makes values files a.yaml, b.yaml and on from their texts.
func files(texts ...string) []ValuesFile {
	out := make([]ValuesFile, len(texts))
	for i, text := range texts {
		out[i] = ValuesFile{Name: string(rune('a'+i)) + ".yaml", Data: []byte(text)}
	}
	return out
}

func requireValues(t *testing.T, pkg *Package, values Values, profile ProfileSource) *resolved {
	t.Helper()
	got, err := resolveValues(context.Background(), NewBuiltinTransformer(), pkg, values, profile)
	if err != nil {
		t.Fatalf("resolveValues: %v", err)
	}
	return got
}

func requireRefusal(t *testing.T, err error, want ...string) {
	t.Helper()
	if err == nil {
		t.Fatalf("accepted, want a refusal holding %q", want)
	}
	for _, w := range want {
		if !strings.Contains(err.Error(), w) {
			t.Errorf("refusal %q does not hold %q", err, w)
		}
	}
}

func TestCheckValues_DefaultsAreFilled(t *testing.T) {
	got := requireValues(t, valuesPkg(t, valuesPackage), Values{Files: files("tls: {secretName: web}\n")}, ProfileSource{})
	want := map[string]any{
		"replicas": 1, "greeting": "Hello", "exposure": "internal",
		"tls": map[string]any{"mode": "off", "secretName": "web"},
	}
	if !reflect.DeepEqual(got.inputs, want) {
		t.Errorf("inputs = %#v, want %#v", got.inputs, want)
	}
}

func TestCheckValues_LaterWins(t *testing.T) {
	got := requireValues(t, valuesPkg(t, valuesPackage), Values{
		Files: files("replicas: 2\ngreeting: one\nhosts: [a, b]\nlabels: {a: '1', b: '2'}\n",
			"replicas: 3\ngreeting: null\nhosts: [c]\nlabels: {b: '3'}\n"),
		Set: []string{"replicas=4"},
	}, ProfileSource{})
	for name, want := range map[string]any{
		"replicas": 4,
		"greeting": "Hello",
		"hosts":    []any{"c"},
		"labels":   map[string]any{"a": "1", "b": "3"},
	} {
		if !reflect.DeepEqual(got.inputs[name], want) {
			t.Errorf("%s = %#v, want %#v", name, got.inputs[name], want)
		}
	}
}

func TestCheckValues_Set(t *testing.T) {
	pkg := valuesPkg(t, valuesPackage)
	for set, want := range map[string]any{
		"replicas=7":         7,
		"ratio=0.5":          0.5,
		"debug=true":         true,
		"greeting=":          "",
		"greeting=a=b":       "a=b",
		"level=warn":         "warn",
		"port=8080":          8080,
		"port=http":          "http",
		"exposure=public":    "public",
		"labels.team=core":   map[string]any{"team": "core"},
		"extra.a.b=1":        map[string]any{"a": map[string]any{"b": "1"}},
		"tls.secretName=web": map[string]any{"mode": "off", "secretName": "web"},
		"replicas=null":      1,
		"hosts=null":         nil,
	} {
		t.Run(set, func(t *testing.T) {
			got := requireValues(t, pkg, Values{Set: []string{set}}, ProfileSource{})
			name, _, _ := strings.Cut(set, "=")
			name, _, _ = strings.Cut(name, ".")
			if !reflect.DeepEqual(got.inputs[name], want) {
				t.Errorf("%s = %#v, want %#v", name, got.inputs[name], want)
			}
		})
	}
}

func TestCheckValues_Refused(t *testing.T) {
	pkg := valuesPkg(t, valuesPackage)
	cases := []struct {
		name   string
		values Values
		want   []string
	}{
		{"set not an integer", Values{Set: []string{"replicas=abc"}}, []string{"replicas", "integer", "--set replicas"}},
		{"set not a boolean", Values{Set: []string{"debug=yes"}}, []string{"debug", "boolean", "--set debug"}},
		{"set not a number", Values{Set: []string{"ratio=NaN"}}, []string{"ratio", "number", "--set ratio"}},
		{"set not in enum", Values{Set: []string{"level=loud"}}, []string{"inputs.level", "info", "warn", "--set level"}},
		{"set no alias", Values{Set: []string{"exposure=nginx"}}, []string{"inputs.exposure", "public", "--set exposure"}},
		{"set without =", Values{Set: []string{"replicas"}}, []string{"--set argument 1", "path=value"}},
		{"set a list", Values{Set: []string{"hosts=a"}}, []string{"--set hosts", "use a values file"}},
		{"set a list element", Values{Set: []string{"hosts[0]=a"}}, []string{"--set hosts[0]", "use a values file"}},
		{"set an object", Values{Set: []string{"tls=a"}}, []string{"--set tls", "use a values file"}},
		{"set a dotted key", Values{Set: []string{"labels.app.kubernetes.io/name=x"}}, []string{"inputs.labels.app", "--set labels.app.kubernetes.io/name", "use a values file"}},
		{"set an unknown input", Values{Set: []string{"nope=1"}}, []string{"nope", "--set nope"}},
		{"file unknown input", Values{Files: files("nope: 1\n")}, []string{"nope", "a.yaml"}},
		{"file wrong type", Values{Files: files("replicas: many\n")}, []string{"inputs.replicas", "integer", "a.yaml"}},
		{"file fraction for an integer", Values{Files: files("replicas: 1.5\n")}, []string{"inputs.replicas", "integer", "a.yaml"}},
		{"file unknown field", Values{Files: files("tls: {key: x}\n")}, []string{"key", "a.yaml"}},
		{"later file named", Values{Files: files("replicas: 2\n", "replicas: x\n")}, []string{"inputs.replicas", "b.yaml"}},
		{"required when", Values{Set: []string{"tls.mode=secret"}}, []string{"secretName", "--set tls.mode"}},
		{"exclusive", Values{Files: files("host: a\n"), Set: []string{"address=b"}}, []string{"mutually exclusive", "a.yaml", "--set address"}},
		{"presets", Values{Files: files("presets: {size: large}\n")}, []string{"presets", "not supported yet", "a.yaml"}},
		{"a secret the package has not", Values{Set: []string{"secrets.a.store=x"}}, []string{"secrets.a", "no secret of the package", "--set secrets.a.store"}},
		{"not a mapping", Values{Files: files("- a\n")}, []string{"a.yaml", "mapping"}},
		{"two documents", Values{Files: files("replicas: 1\n---\nreplicas: 2\n")}, []string{"a.yaml", "one document"}},
		{"not a number in a file", Values{Files: files("ratio: .nan\n")}, []string{"a.yaml", "NaN"}},
		{"file too large", Values{Files: files("greeting: " + strings.Repeat("a", maxDataFile))}, []string{"a.yaml", "1 MiB"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			requireRefusal(t, CheckValues(context.Background(), pkg, tc.values, ProfileSource{}), tc.want...)
		})
	}
}

// A required input has no default, so a value must give it.
func TestCheckValues_RequiredInput(t *testing.T) {
	pkg := valuesPkg(t, `apiVersion: launcher.gokure.dev/v1alpha1
kind: Package
metadata: {name: required.example.org, version: v1.0.0}
spec:
  inputs:
    image: {type: string, required: true}
  components: [{id: web, type: webservice@v1}]
`)
	requireRefusal(t, CheckValues(context.Background(), pkg, Values{}, ProfileSource{}), "inputs", `"image" is required`)
	requireValues(t, pkg, Values{Set: []string{"image=nginx:1.27"}}, ProfileSource{})
}

// A value may be a credential written in the wrong place, so no refusal prints one.
func TestCheckValues_NoRefusalPrintsAValue(t *testing.T) {
	pkg := valuesPkg(t, valuesPackage)
	const canary = "c4n4ry"
	for _, values := range []Values{
		{Set: []string{"replicas=" + canary}},
		{Set: []string{"level=" + canary}},
		{Set: []string{"exposure=" + canary}},
		{Set: []string{"hosts=" + canary}},
		{Set: []string{canary}},
		{Files: files("replicas: " + canary + "\n")},
		{Files: files("level: " + canary + "\n")},
		{Files: files("exposure: " + canary + "\n")},
		{Files: files("exposure: Public-" + canary + "\n")},
		{Files: files("debug: " + canary + "\n")},
		{Files: files("tls: " + canary + "\n")},
		{Files: files("replicas: !!int " + canary + "\n")},
		{Files: files("facts: {environment: [" + canary + "]}\n")},
		{Files: files("replicas: !!int \"a`" + canary + "\"\n")},
		// A value that begins with * is read as an alias.
		{Files: files("greeting: *" + canary + "\n")},
	} {
		err := CheckValues(context.Background(), pkg, values, ProfileSource{})
		if err == nil {
			t.Errorf("%+v: accepted, want a refusal", values.Set)
		} else if strings.Contains(err.Error(), canary) {
			t.Errorf("a refusal prints the value: %v", err)
		}
	}
}

func TestCheckValues_Facts(t *testing.T) {
	pkg := valuesPkg(t, valuesPackage)
	stated := ProfileSource{Name: "production.yaml", Profile: &oam.ClusterProfile{}}
	stated.Profile.Spec.Facts = &oam.ClusterFacts{Environment: "production", Custom: map[string]string{"team": "core"}}

	got := requireValues(t, pkg, Values{
		Files: files("facts: {region: eu-west, custom: {tier: gold}}\n", "facts: {region: eu-north}\n"),
		Set:   []string{"facts.provider=hetzner"},
	}, stated)
	want := map[string]fact{
		"environment": {"production", "production.yaml"},
		"custom.team": {"core", "production.yaml"},
		"region":      {"eu-north", "b.yaml"},
		"custom.tier": {"gold", "a.yaml"},
		"provider":    {"hetzner", "--set facts.provider"},
	}
	if !reflect.DeepEqual(got.facts, want) {
		t.Errorf("facts = %v, want %v", got.facts, want)
	}

	// The same fact is taken where the profile does not state it.
	got = requireValues(t, pkg, Values{Files: files("facts: {environment: dev}\n")}, ProfileSource{})
	if got.facts["environment"] != (fact{"dev", "a.yaml"}) {
		t.Errorf("environment = %v", got.facts["environment"])
	}
	// A null takes a values fact away, and leaves the profile's.
	got = requireValues(t, pkg, Values{Files: files("facts: {region: x}\n", "facts: {region: null, environment: null}\n")}, stated)
	if _, ok := got.facts["region"]; ok || got.facts["environment"].value != "production" {
		t.Errorf("facts = %v", got.facts)
	}

	for name, tc := range map[string]struct {
		values Values
		want   []string
	}{
		"stated by the profile": {Values{Files: files("facts: {environment: dev}\n")},
			[]string{"fact environment is stated by the profile production.yaml (production)", "a.yaml may not change it (dev)"}},
		"stated, same value": {Values{Set: []string{"facts.environment=production"}},
			[]string{"fact environment is stated", "--set facts.environment may not change it (production)"}},
		"stated custom": {Values{Files: files("facts: {custom: {team: web}}\n")},
			[]string{"fact custom.team is stated", "(core)", "(web)"}},
		"unknown name":     {Values{Files: files("facts: {colour: red}\n")}, []string{"colour", "not a well-known fact", "facts.custom.<name>", "a.yaml"}},
		"not a string":     {Values{Files: files("facts: {region: 5}\n")}, []string{"region", "string", "a.yaml"}},
		"empty":            {Values{Set: []string{"facts.region="}}, []string{"region", "--set facts.region"}},
		"not a mapping":    {Values{Files: files("facts: x\n")}, []string{"facts", "mapping", "a.yaml"}},
		"custom not a map": {Values{Files: files("facts: {custom: x}\n")}, []string{"facts.custom", "mapping", "a.yaml"}},
	} {
		t.Run(name, func(t *testing.T) {
			requireRefusal(t, CheckValues(context.Background(), pkg, tc.values, stated), tc.want...)
		})
	}
}

// A platform service takes a values file from a user, so merging costs in step with
// its size: two files of about 1 MiB of short keys, then one that replaces every
// small map by a scalar.
// Who removed a value is its writer only while it is missing, and no key that
// holds a value gives way to a removed one (go-kure/launcher#2131).
func TestMergeValues_RemovedWriter(t *testing.T) {
	for _, tc := range []struct {
		name, path, want string
		files            []string
	}{
		{name: "a removed key", path: "obj.b", want: "b.yaml",
			files: []string{"obj: {a: 1, b: 2}", "obj: {b: null}", "obj: {a: 3}"}},
		{name: "written again", path: "obj.b", want: "d.yaml",
			files: []string{"obj: {a: 1, b: 2}", "obj: {b: null}", "obj: {a: 3}", "obj: {b: 4}"}},
		{name: "the map replaced", path: "obj.in.b", want: "c.yaml",
			files: []string{"obj: {in: {b: 1}}", "obj: {in: {b: null}}", "obj: {in: text}"}},
		{name: "the map removed", path: "obj.b", want: "d.yaml",
			files: []string{"obj: {b: 1}", "obj: {b: null}", "obj: null", "obj: {a: 1}"}},
		{name: "a value beside a removed dotted key", path: "obj.x.y", want: "a.yaml",
			files: []string{`obj: {"x.y": 1, x: {y: 2}}`, `obj: {"x.y": null}`}},
		{name: "a missing value below a map beside a removed dotted key", path: "obj.x.y", want: "a.yaml",
			files: []string{`obj: {"x.y": 1, x: {z: 2}}`, `obj: {"x.y": null}`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := mergeValues(nil, nil, Values{Files: files(tc.files...)})
			if err != nil {
				t.Fatal(err)
			}
			if source := got.writer(tc.path); source != tc.want {
				t.Errorf("writer(%q) = %q, want %q", tc.path, source, tc.want)
			}
		})
	}
}

func TestMergeValues_LargeFiles(t *testing.T) {
	const groups, maps = 100, 100
	var full, flat strings.Builder
	for g := range groups {
		fmt.Fprintf(&full, "g%d:\n", g)
		fmt.Fprintf(&flat, "g%d:\n", g)
		for m := range maps {
			fmt.Fprintf(&full, " m%d: {a: 1, b: 1, c: 1, d: 1, e: 1, f: 1, g: 1, h: 1, i: 1, j: 1, k: 1, l: 1, m: 1, n: 1, o: 1, p: 1}\n", m)
			fmt.Fprintf(&flat, " m%d: 2\n", m)
		}
	}
	got, err := mergeValues(nil, nil, Values{Files: files(full.String(), full.String(), flat.String())})
	if err != nil {
		t.Fatalf("mergeValues: %v", err)
	}
	if len(got.tree) != groups {
		t.Fatalf("%d groups, want %d", len(got.tree), groups)
	}
	for name, group := range got.tree {
		under, ok := group.(map[string]any)
		if !ok || len(under) != maps {
			t.Fatalf("%s = %v", name, group)
		}
		for key, value := range under {
			if value != 2 {
				t.Fatalf("%s.%s = %v, want 2", name, key, value)
			}
		}
	}
	if source := got.writer("g7.m7.a"); source != "c.yaml" {
		t.Errorf("writer of g7.m7.a = %q, want c.yaml", source)
	}
}

// The YAML library compares every pair of keys of a mapping, so a values file holds
// no large one.
func TestReadValuesFile_MappingSize(t *testing.T) {
	mapping := func(indent string, keys int) string {
		var b strings.Builder
		for i := range keys {
			fmt.Fprintf(&b, "%ss3cr3t%d: 1\n", indent, i)
		}
		return b.String()
	}
	for name, tc := range map[string]struct {
		text string
		line string
	}{
		"at the top":       {mapping("", 10001), "line 1:"},
		"one level down":   {"a: 1\nb:\n" + mapping("  ", 10001), "line 3:"},
		"in a list":        {"a:\n- b: 1\n- " + strings.TrimPrefix(mapping("  ", 10001), "  "), "line 3:"},
		"a later document": {"a: 1\n---\n" + mapping("", 10001), "one document"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := readValuesFile(ValuesFile{Name: "a.yaml", Data: []byte(tc.text)})
			requireRefusal(t, err, "a.yaml", tc.line)
			if strings.Contains(err.Error(), "s3cr3t") {
				t.Errorf("the refusal prints a key: %v", err)
			}
		})
	}
	tree, err := readValuesFile(ValuesFile{Name: "a.yaml", Data: []byte("b:\n" + mapping("  ", 10000))})
	if err != nil {
		t.Fatalf("10000 keys: %v", err)
	}
	if under, ok := tree["b"].(map[string]any); !ok || len(under) != 10000 {
		t.Errorf("10000 keys: %d read", len(under))
	}
}

// A values file holds no anchor, alias or merge key, as a package document holds
// none, and the refusal prints no value and no anchor name.
func TestReadValuesFile_Indirection(t *testing.T) {
	var many strings.Builder
	for i := range 10001 {
		fmt.Fprintf(&many, "k%d: 1\n", i)
	}
	for name, tc := range map[string]struct {
		text string
		line string
	}{
		"anchor on a value":        {"greeting: &a s3cr3t\n", "line 1:"},
		"alias":                    {"a: 1\ngreeting: &s3cr3t x\nhost: *s3cr3t\n", "line 2:"},
		"anchor on a mapping":      {"a: &s3cr3t {b: 1}\n", "line 1:"},
		"merge key":                {"a: 1\ntls:\n  <<: {secretName: s3cr3t}\n", "line 3:"},
		"before the key count":     {"a: &a 1\n" + many.String(), "line 1:"},
		"inside a list of a value": {"hosts:\n- &h s3cr3t\n", "line 2:"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := readValuesFile(ValuesFile{Name: "a.yaml", Data: []byte(tc.text)})
			requireRefusal(t, err, "a.yaml", tc.line, "anchors, aliases and merge keys")
			if strings.Contains(err.Error(), "s3cr3t") {
				t.Errorf("the refusal prints what the file holds: %v", err)
			}
		})
	}
}

// A values file is read as a document an author writes: an unquoted date is the
// text written, and an unquoted number, boolean or date key is that text, so it
// merges with the same key quoted. A number value keeps its type.
func TestCheckValues_DatesAndKeys(t *testing.T) {
	got := requireValues(t, valuesPkg(t, valuesPackage), Values{Files: files(
		"replicas: 2\ngreeting: 2026-12-24\nlabels: {1: a, true: b, 2026-12-24: c}\nfacts: {custom: {since: 2026-12-24}}\n",
		"labels: {'1': d}\n",
	)}, ProfileSource{})
	for name, want := range map[string]any{
		"replicas": 2,
		"greeting": "2026-12-24",
		"labels":   map[string]any{"1": "d", "true": "b", "2026-12-24": "c"},
	} {
		if !reflect.DeepEqual(got.inputs[name], want) {
			t.Errorf("%s = %#v, want %#v", name, got.inputs[name], want)
		}
	}
	if since := got.facts["custom.since"].value; since != "2026-12-24" {
		t.Errorf("facts.custom.since = %q", since)
	}

	for text, want := range map[string][]string{
		"labels: {!!str k: s3cr3t}\n":   {"labels: line 1:", "has a tag"},
		"labels: {1: a, '1': s3cr3t}\n": {"labels: line 1:", "duplicate mapping key"},
		// An anchor is refused wherever it stands, on a key too. So no alias
		// reaches a key: its anchor is refused first.
		"labels: {&k a: s3cr3t}\n": {"line 1:", "anchors, aliases"},
	} {
		_, err := readValuesFile(ValuesFile{Name: "a.yaml", Data: []byte(text)})
		requireRefusal(t, err, append([]string{"a.yaml"}, want...)...)
		if err != nil && strings.Contains(err.Error(), "s3cr3t") {
			t.Errorf("the refusal prints a value: %v", err)
		}
	}
}

// A feature of a package is switched as one of a model is: its field enabled is
// declared by enabledByDefault, so --set types it, and a written group that must
// say whether it is on is refused where it does not.
func TestCheckValues_Features(t *testing.T) {
	pkg := valuesPkg(t, "apiVersion: launcher.gokure.dev/v1alpha1\nkind: Package\nmetadata: {name: p.example.org, version: v1.0.0}\n"+
		"spec:\n  inputs:\n    database: {type: object, enabledByDefault: false, properties: {size: {type: string, default: 1Gi}}}\n"+
		"  components: [{id: web, type: webservice@v1}]\n")
	got := requireValues(t, pkg, Values{Set: []string{"database.enabled=true"}}, ProfileSource{})
	if want := map[string]any{"enabled": true, "size": "1Gi"}; !reflect.DeepEqual(got.inputs["database"], want) {
		t.Errorf("database = %#v, want %#v", got.inputs["database"], want)
	}
	err := CheckValues(context.Background(), pkg, Values{Files: files("database: {size: 2Gi}\n")}, ProfileSource{})
	requireRefusal(t, err, "database", `"enabled" is required`, "a.yaml")
}

// Every key of a values file is text: no other key reaches the decode, which
// would print what a mapping key holds and read the mapping in a form no check
// looks into. A null key is refused before that, as in every authored document.
func TestReadValuesFile_KeysAreText(t *testing.T) {
	const want = "a key of a values file is plain or quoted text"
	const null = "a mapping key is null: quote it to keep it as text, or remove the entry"
	for name, tc := range map[string]struct{ text, line, want string }{
		"a mapping as a key": {"greeting: {? {token: s3cr3t} : x}\n", "line 1:", want},
		"a list as a key":    {"a: 1\n? [s3cr3t]\n: x\n", "line 2:", want},
		"null keys":          {"a:\n" + strings.Repeat("  null: s3cr3t\n", 64), "line 2:", null},
		"NaN under a null":   {"extra: {nested: {!!null null: .nan}}\n", "line 1:", null},
		"NaN":                {"a: 1\nratio: .nan\n", "line 2:", "NaN and Inf are not supported"},
		"Inf in a list":      {"hosts: [a, -.inf]\n", "line 1:", "NaN and Inf are not supported"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := readValuesFile(ValuesFile{Name: "a.yaml", Data: []byte(tc.text)})
			requireRefusal(t, err, "a.yaml", tc.line, tc.want)
			if err != nil && (strings.Contains(err.Error(), "s3cr3t") || len(err.Error()) > 200) {
				t.Errorf("the refusal prints what the file holds, or a message for each key: %v", err)
			}
		})
	}
}

// A custom fact has a name, and one the profile writes empty is not stated.
func TestCheckValues_CustomFactNames(t *testing.T) {
	pkg := valuesPkg(t, valuesPackage)
	err := CheckValues(context.Background(), pkg, Values{Files: files("facts: {custom: {'': core}}\n")}, ProfileSource{})
	requireRefusal(t, err, "a.yaml", "facts.custom", "a fact has a name")

	profile := ProfileSource{Name: "p.yaml", Profile: &oam.ClusterProfile{Spec: oam.ClusterProfileSpec{
		Facts: &oam.ClusterFacts{Custom: map[string]string{"team": "", "": "core"}},
	}}}
	got := requireValues(t, pkg, Values{Set: []string{"facts.custom.team=core"}}, profile)
	if team := got.facts["custom.team"]; team.value != "core" {
		t.Errorf("facts.custom.team = %+v", team)
	}
	if nameless, ok := got.facts["custom."]; ok {
		t.Errorf("a fact of no name is stated: %+v", nameless)
	}
}

// The refusal of an empty name is named by who wrote it, not by a later entry
// that wrote a key beside it, and not as a refusal of an exclusive group.
func TestCheckValues_EmptyNameBlame(t *testing.T) {
	pkg := valuesPkg(t, valuesPackage)
	for name, tc := range map[string]struct {
		values Values
		want   string
	}{
		"a fact":         {Values{Files: files("facts: {custom: {'': core}}\n"), Set: []string{"facts.custom.team=web"}}, "a.yaml"},
		"an input":       {Values{Files: files("{'': x}\n", "{host: a, address: b}\n")}, "a.yaml"},
		"a nested input": {Values{Files: files("tls: {'': x}\n"), Set: []string{"tls.mode=off"}}, "a.yaml"},
		"a fact's name":  {Values{Files: files("facts: {'': x}\n"), Set: []string{"facts.region=eu"}}, "a.yaml"},
	} {
		t.Run(name, func(t *testing.T) {
			err := CheckValues(context.Background(), pkg, tc.values, ProfileSource{})
			requireRefusal(t, err, tc.want)
			if err != nil && (strings.Contains(err.Error(), "b.yaml") || strings.Contains(err.Error(), "--set")) {
				t.Errorf("the refusal names another writer: %v", err)
			}
		})
	}
}

// The refusal of an exclusive group names who wrote the keys of that group, and
// not of another whose keys are written too.
func TestCheckValues_ExclusiveBlame(t *testing.T) {
	pkg := valuesPkg(t, "apiVersion: launcher.gokure.dev/v1alpha1\nkind: Package\nmetadata: {name: p.example.org, version: v1.0.0}\n"+
		"spec:\n  inputs:\n    db: {type: object, enabledByDefault: false, properties: {size: {type: string}}}\n"+
		"    host: {type: string}\n    a: {type: string}\n    b: {type: string}\n"+
		"  exclusive: [{keys: [db, host]}, {keys: [a, b]}]\n  components: [{id: web, type: webservice@v1}]\n")
	err := CheckValues(context.Background(), pkg, Values{Files: files("db: {enabled: false}\nhost: x\n", "a: x\nb: x\n")}, ProfileSource{})
	requireRefusal(t, err, "mutually exclusive", "(a from b.yaml, b from b.yaml)")
}

// An empty key deeper than a map of the merge is still named by who wrote it: in
// a list, which one writer replaces whole, or above the value refused.
func TestCheckValues_DeepEmptyKeyBlame(t *testing.T) {
	pkg := valuesPkg(t, "apiVersion: launcher.gokure.dev/v1alpha1\nkind: Package\nmetadata: {name: p.example.org, version: v1.0.0}\n"+
		"spec:\n  inputs:\n    cfg:\n      type: object\n      properties:\n        name: {type: string}\n"+
		"        rows: {type: array, items: {type: object, properties: {a: {type: string}}}}\n"+
		"        tree: {type: object, additionalPropertiesSchema: {type: object, properties: {b: {type: string}}}}\n"+
		"  components: [{id: web, type: webservice@v1}]\n")
	for name, text := range map[string]string{
		"in a list":       "cfg: {rows: [{'': x}]}\n",
		"above the value": "cfg: {tree: {'': {b: [x]}}}\n",
	} {
		t.Run(name, func(t *testing.T) {
			// The later file writes the map above, and beside the refused key.
			err := CheckValues(context.Background(), pkg, Values{Files: files(text, "cfg: {name: web, tree: {other: {}}}\n")}, ProfileSource{})
			requireRefusal(t, err, "(a.yaml)")
		})
	}
}

// A literal key that reads like an index of a list is not taken for the list the
// refused path goes into.
func TestCheckValues_KeyThatReadsLikeAnIndex(t *testing.T) {
	pkg := valuesPkg(t, "apiVersion: launcher.gokure.dev/v1alpha1\nkind: Package\nmetadata: {name: p.example.org, version: v1.0.0}\n"+
		"spec:\n  inputs:\n    cfg:\n      type: object\n      additionalPropertiesSchema:\n        type: array\n"+
		"        items: {type: array, items: {type: object, properties: {a: {type: string}}}}\n"+
		"  components: [{id: web, type: webservice@v1}]\n")
	err := CheckValues(context.Background(), pkg, Values{Files: files("cfg: {'rows[0]': []}\n", "cfg: {rows: [[{'': x}]]}\n")}, ProfileSource{})
	requireRefusal(t, err, "cfg.rows[0][0]", "(b.yaml)")
}

// Where two groups fail, the writers named are those of the group the refusal is
// about, although it has one written key or an earlier group has none.
func TestCheckValues_FirstFailingGroup(t *testing.T) {
	const head = "apiVersion: launcher.gokure.dev/v1alpha1\nkind: Package\nmetadata: {name: p.example.org, version: v1.0.0}\n" +
		"spec:\n  inputs:\n    db: {type: object, enabledByDefault: true, properties: {size: {type: string}}}\n" +
		"    host: {type: string}\n    a: {type: string}\n    b: {type: string}\n" +
		"  components: [{id: web, type: webservice@v1}]\n  exclusive: "
	for name, tc := range map[string]struct {
		groups, values, want string
	}{
		"one key written": {
			"[{keys: [db, host]}, {keys: [a, b]}]", "host: x\na: x\nb: x\n",
			`"db" and "host" are mutually exclusive; "db" is on unless db.enabled is false (host from a.yaml)`,
		},
		// Two keys set are refused before a group that needs one, in any order.
		"a later group before a required one": {
			"[{keys: [host, db], required: true}, {keys: [a, b]}]", "db: {enabled: false}\na: x\nb: x\n",
			`"a" and "b" are mutually exclusive (a from a.yaml, b from a.yaml)`,
		},
		"a required group alone": {
			"[{keys: [host, db], required: true}, {keys: [a, b]}]", "db: {enabled: false}\na: x\n",
			`exactly one of "host" and "db" is required (db from a.yaml)`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			err := CheckValues(context.Background(), valuesPkg(t, head+tc.groups+"\n"), Values{Files: files(tc.values)}, ProfileSource{})
			if err == nil || err.Error() != "inputs: "+tc.want {
				t.Errorf("refusal = %v, want inputs: %s", err, tc.want)
			}
		})
	}
}

// A group inside an object is refused with no writer: the object's last writer
// need not have written a key of the group.
func TestCheckValues_GroupInObject(t *testing.T) {
	pkg := valuesPkg(t, "apiVersion: launcher.gokure.dev/v1alpha1\nkind: Package\nmetadata: {name: p.example.org, version: v1.0.0}\n"+
		"spec:\n  inputs:\n    cfg: {type: object, properties: {a: {type: string}, b: {type: string}, c: {type: string}},\n"+
		"      exclusive: [{keys: [a, b]}]}\n  components: [{id: web, type: webservice@v1}]\n")
	err := CheckValues(context.Background(), pkg, Values{Files: files("cfg: {a: x, b: y}\n"), Set: []string{"cfg.c=z"}}, ProfileSource{})
	requireRefusal(t, err, "mutually exclusive")
	if err != nil && (strings.Contains(err.Error(), "--set") || strings.Contains(err.Error(), "a.yaml")) {
		t.Errorf("the refusal names a writer: %v", err)
	}
}

// A check writes the path of every value it reads, so a path of a values file is
// bounded: the keys from the top, and one for each level, lists included.
func TestReadValuesFile_PathLength(t *testing.T) {
	const want = "a path of at most 4096 bytes"
	long := func(n int) string { return strings.Repeat("k", n) }
	var nested strings.Builder
	for depth := range 5 {
		fmt.Fprintf(&nested, "%s? %s\n%s:\n", strings.Repeat(" ", depth), long(1000), strings.Repeat(" ", depth))
	}
	nested.WriteString("     - 0\n")
	for name, tc := range map[string]struct{ text, line string }{
		"one key":           {"a: 1\n? " + long(4096) + "\n: 1\n", "line 2:"},
		"nested keys":       {nested.String(), "line 9:"},
		"a list below":      {"? " + long(4095) + "\n: [0]\n", "line 2:"},
		"a key and numbers": {"extra:\n  ? " + long(500_000) + "\n  : [" + strings.Repeat("0,", 100_000) + "0]\n", "line 2:"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := readValuesFile(ValuesFile{Name: "a.yaml", Data: []byte(tc.text)})
			requireRefusal(t, err, "a.yaml", tc.line, want)
			if err != nil && (strings.Contains(err.Error(), "kkk") || len(err.Error()) > 200) {
				t.Errorf("the refusal prints the key: %d bytes", len(err.Error()))
			}
		})
	}
	if _, err := readValuesFile(ValuesFile{Name: "a.yaml", Data: []byte("? " + long(4095) + "\n: 1\n")}); err != nil {
		t.Errorf("a path of 4096 bytes is refused: %.200v", err)
	}
}

// A loaded package is checked any number of times, and no check writes into its
// declarations.
func TestCheckValues_LeavesThePackage(t *testing.T) {
	pkg := valuesPkg(t, valuesPackage)
	values := Values{Files: files("tls: {secretName: web}\nhost: a\n"), Set: []string{"replicas=2"}}
	first := requireValues(t, pkg, values, ProfileSource{})
	if second := requireValues(t, pkg, values, ProfileSource{}); !reflect.DeepEqual(first, second) {
		t.Errorf("second check = %v, first = %v", second, first)
	}
	if !reflect.DeepEqual(pkg.Spec, valuesPkg(t, valuesPackage).Spec) {
		t.Errorf("the check changed the package: %#v", pkg.Spec)
	}
}

// A package input is declared under the rules of a model input, in the same words.
func TestCheckValues_DeclarationsAreThoseOfAModel(t *testing.T) {
	for name, inputs := range map[string]string{
		"unknown type":     "a: {type: text}",
		"bad name":         "a-b: {type: string}",
		"default required": "a: {type: string, default: x, required: true}",
		"boundedBy":        "a: {type: string, boundedBy: []}",
		"of on a string":   "a: {type: string, of: [networking.k8s.io/v1/IngressClass]}",
		"class without of": "a: {type: class}",
		"wrong alias":      "a: {type: class, of: [networking.k8s.io/v1/IngressClass], default: nginx}",
		"nested required":  "a: {type: object, properties: {b: {type: string, required: true}}, default: {}}",
	} {
		t.Run(name, func(t *testing.T) {
			_, want := model.Load([]byte("apiVersion: launcher.gokure.dev/v1alpha1\nkind: Model\nmetadata: {name: m.example.org, version: v1}\n" +
				"spec:\n  inputs:\n    " + inputs + "\n  components: [{id: web, type: webservice@v1}]\n"))
			if want == nil {
				t.Fatal("the model loader accepts it")
			}
			loaded, checked := declaring(t, inputs)
			if loaded == nil || !strings.Contains(loaded.Error(), want.Error()) {
				t.Errorf("load:  %v\nmodel: %v", loaded, want)
			}
			if checked == nil || checked.Error() != want.Error() {
				t.Errorf("check: %v\nmodel: %v", checked, want)
			}
		})
	}
}

// declaring is what a package that declares inputs comes to: the refusal of
// Load, and that of CheckValues for such a package built by hand.
func declaring(t *testing.T, inputs string) (loaded, checked error) {
	t.Helper()
	const head = "apiVersion: launcher.gokure.dev/v1alpha1\nkind: Package\nmetadata: {name: p.example.org, version: v1.0.0}\n" +
		"spec:\n  components: [{id: web, type: webservice@v1}]\n"
	_, loaded = Load(context.Background(), fstest.MapFS{"package.yaml": {Data: []byte(head + "  inputs:\n    " + inputs + "\n")}})
	pkg := valuesPkg(t, head)
	if err := yaml.Unmarshal([]byte(inputs), &pkg.Spec.Inputs); err != nil {
		t.Fatal(err)
	}
	return loaded, CheckValues(context.Background(), pkg, Values{}, ProfileSource{})
}

func TestCheckValues_ReservedInputNames(t *testing.T) {
	for _, name := range []string{"presets", "secrets", "facts"} {
		loaded, checked := declaring(t, name+": {type: string}")
		requireRefusal(t, loaded, "spec.inputs."+name, "reserved")
		requireRefusal(t, checked, "spec.inputs."+name, "reserved")
	}
}

func TestCheckValues_RequiredGroup(t *testing.T) {
	pkg := valuesPkg(t, strings.Replace(valuesPackage, "- keys: [host, address]", "- {keys: [host, address], required: true}", 1))
	requireRefusal(t, CheckValues(context.Background(), pkg, Values{}, ProfileSource{}), "exactly one of", "host", "address")
	requireValues(t, pkg, Values{Set: []string{"host=a"}}, ProfileSource{})
}

// Both reference packages, as they stand, pass with their own values.
func TestCheckValues_ReferencePackages(t *testing.T) {
	for name, image := range map[string]string{
		"hello-web": "ghcr.io/example/hello:1.4.0",
		"notes":     "ghcr.io/example/notes:3.2.0",
	} {
		dir := "../../examples/" + name + "/"
		pkg, err := Load(context.Background(), os.DirFS(dir))
		if err != nil {
			t.Fatalf("%s: Load: %v", name, err)
		}
		for _, file := range []string{"", "examples/production.yaml", "examples/laptop.yaml"} {
			var values Values
			if file != "" {
				data, err := os.ReadFile(dir + file)
				if err != nil {
					t.Fatal(err)
				}
				values.Files = []ValuesFile{{Name: file, Data: data}}
			}
			got := requireValues(t, pkg, values, ProfileSource{})
			input, _ := got.inputs["image"].(map[string]any)
			if input["ref"] != image {
				t.Errorf("%s %s: inputs.image.ref = %v, want %s", name, file, input["ref"], image)
			}
		}
		// A values file that sets nothing is a values file too.
		requireValues(t, pkg, Values{Files: []ValuesFile{{Name: "empty.yaml", Data: []byte("{}\n")}}}, ProfileSource{})
		requireRefusal(t, CheckValues(context.Background(), pkg, Values{Set: []string{"replica=2"}}, ProfileSource{}), "replica")
	}
}
