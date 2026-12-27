package kurel

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"testing"
)

// A condition can read a text that the build writes nowhere, such as a password
// of a group that is off. The report says what decided, and not what was typed.
func TestBuild_ReportHoldsNoTextAConditionRead(t *testing.T) {
	const password = "correct-horse-battery"
	doc := buildPkgHead + `  inputs:
    password: {type: string, default: ""}
    external:
      type: object
      enabledByDefault: false
      properties:
        host: {type: string}
  components:
` + buildWeb("web", "") +
		buildWeb("worker", "      when: \"${ inputs.external.enabled && inputs.password != '' }\"\n")
	in := buildInput(t, doc)
	in.Values = Values{Set: []string{"password=" + password}}

	res := mustBuild(t, in)

	report, err := json.Marshal(res.Report)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if bytes.Contains(report, []byte(password)) {
		t.Errorf("the report holds the password: %s", report)
	}
	if bytes.Contains(res.YAML, []byte(password)) {
		t.Errorf("the output holds the password:\n%s", res.YAML)
	}
	want := []ConditionRead{{Name: "inputs.external.enabled", Value: "false"}, {Name: "inputs.password", Value: "(text)"}}
	if got := res.Report.NotBuilt; len(got) != 1 || !slices.Equal(got[0].Reads, want) {
		t.Errorf("not built = %+v, want worker with %+v", got, want)
	}
}

// Nothing expands twice into one record: a check is listed once and so is each
// component, those of one forEach included.
func TestBuild_RecordHoldsEachThingOnce(t *testing.T) {
	doc := buildPkgHead + `  checks:
    - {expr: "${ true }", message: holds}
  components:
` + buildWeb("web", "") +
		"    - id: each\n      type: webservice@v1\n      name: \"each-${ w }\"\n      forEach: {in: \"${ ['a', 'b'] }\", as: w}\n" +
		"      properties: {image: \"ghcr.io/example/api:v1.0.0\", port: 8080}\n"

	got, err := expandPackage(context.Background(), NewBuiltinTransformer(), valuesPkg(t, doc), "shop", "prod", Values{}, ProfileSource{})
	if err != nil {
		t.Fatalf("expandPackage: %v", err)
	}

	var names []string
	for _, c := range got.decided.Components {
		names = append(names, c.ID+"/"+c.Name)
	}
	slices.Sort(names)
	if want := []string{"each/each-a", "each/each-b", "web/shop-web"}; !slices.Equal(names, want) {
		t.Errorf("components recorded = %q, want %q", names, want)
	}
	if len(got.decided.Checks) != 1 {
		t.Errorf("checks recorded = %+v, want one", got.decided.Checks)
	}
}

func TestBuild_ReportSaysWhatDecided(t *testing.T) {
	secretWhen := func(name, when string) string {
		return "        - {type: secret@v1, when: \"${ " + when + " }\", properties: {name: " + name + ", keys: [{key: k, env: K}]}}\n"
	}
	doc := buildPkgHead + `  inputs:
    metrics: {type: boolean, default: true}
    quiet: {type: boolean, default: false}
    mode: {type: string, default: public, enum: [public, private]}
    exposure:
      type: class
      of: [gateway.networking.k8s.io/v1/Gateway, networking.k8s.io/v1/IngressClass]
      default: internal
    team: {type: string, default: blue}
    note: {type: string, default: ""}
    spare: {type: string}
    replicas: {type: integer, default: 3}
    hosts: {type: array, items: {type: string}, default: [a, b]}
    workers: {type: array, items: {type: string}, default: []}
  locals:
    - {name: who, expr: "${ inputs.team }"}
    - {name: copies, expr: "${ inputs.replicas }"}
  checks:
    - {expr: "${ inputs.replicas > 0 }", message: replicas is positive}
  components:
` + buildWeb("web", "      traits:\n        - {type: secret@v1, properties: {"+dbTrait+"}}\n"+
		secretWhen("extra", "inputs.quiet")+
		secretWhen("third", "inputs.metrics && platform.hasAPI('example.org')")) +
		buildWeb("off", "      when: \"${ inputs.quiet && platform.hasAPI('other.org') }\"\n") +
		buildWeb("side", "      when: \"${ inputs.mode == 'public' && inputs.exposure == 'internal' && inputs.team == 'blue' && inputs.note == ''"+
			" && inputs.spare == null && size(inputs.hosts) == 2 && locals.who != '' && locals.copies == 3 }\"\n") +
		"    - id: each\n      type: webservice@v1\n      name: \"each-${ w }\"\n      forEach: {in: \"${ inputs.workers }\", as: w}\n" +
		"      properties: {image: \"ghcr.io/example/api:v1.0.0\", port: 8080}\n"
	in := buildInput(t, doc)
	in.Profile = secretProfile(t, secretTraitProfile)

	report := mustBuild(t, in).Report

	read := func(name, value string) ConditionRead { return ConditionRead{Name: name, Value: value} }
	components := map[string]BuiltComponent{}
	for _, c := range report.Components {
		components[c.ID] = c
	}
	traits := components["web"].Traits
	if len(traits) != 2 {
		t.Fatalf("traits of web = %+v, want the two with a when", traits)
	}
	for i, want := range []struct {
		nth   int
		reads []ConditionRead
	}{
		{2, []ConditionRead{read("inputs.quiet", "false")}},
		{3, []ConditionRead{read("inputs.metrics", "true"), read("platform.hasAPI('example.org')", "false")}},
	} {
		got := traits[i]
		if got.Type != "secret@v1" || got.Nth != want.nth || got.Added || got.When == "" || !slices.Equal(got.Reads, want.reads) {
			t.Errorf("trait %d = %+v, want number %d left out with %+v", i, got, want.nth, want.reads)
		}
	}
	want := []ConditionRead{
		read("inputs.mode", "'public'"), read("inputs.exposure", "'internal'"), read("inputs.team", "(text)"),
		read("inputs.note", "(empty text)"), read("inputs.spare", "not set"), read("inputs.hosts", "(2 entries)"),
		read("locals.who", "(text)"), read("locals.copies", "3"),
	}
	if got := components["side"].Reads; !slices.Equal(got, want) {
		t.Errorf("reads of side = %+v, want %+v", got, want)
	}
	notBuilt := map[string][]ConditionRead{}
	for _, c := range report.NotBuilt {
		notBuilt[c.ID] = c.Reads
	}
	// The platform call of "off" is not reached, so nothing says an answer.
	if want := []ConditionRead{read("inputs.quiet", "false")}; !slices.Equal(notBuilt["off"], want) {
		t.Errorf("reads of off = %+v, want %+v", notBuilt["off"], want)
	}
	if want := []ConditionRead{read("inputs.workers", "(0 entries)")}; !slices.Equal(notBuilt["each"], want) {
		t.Errorf("reads of each = %+v, want %+v", notBuilt["each"], want)
	}
	if want := []PassedCheck{{Path: "spec.checks[0]", Message: "replicas is positive"}}; !slices.Equal(report.Checks, want) {
		t.Errorf("checks = %+v, want %+v", report.Checks, want)
	}
}
