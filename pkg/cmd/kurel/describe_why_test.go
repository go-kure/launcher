package kurel

import (
	"strings"
	"testing"

	client "sigs.k8s.io/controller-runtime/pkg/client"

	libkurel "github.com/go-kure/launcher/pkg/kurel"
)

// A value can be spelled by two parts of a row together, or by a trait's label.
func TestDescribe_ConditionRowsAsAWhole(t *testing.T) {
	values := []string{"}, because inputs.db = false", "secret@v1 #2"}
	got := describe(&libkurel.BuildResult{
		Objects: []*client.Object{},
		Report: libkurel.BuildReport{
			Components: []libkurel.BuiltComponent{{ID: "web", Traits: []libkurel.BuiltTrait{{Type: "secret@v1", Nth: 2, When: "${ true }"}}}},
			NotBuilt:   []libkurel.SkippedComponent{{ID: "db", When: "${ inputs.db }", Reads: []libkurel.ConditionRead{{Name: "inputs.db", Value: "false"}}}},
		},
	}, values)

	for _, value := range values {
		if strings.Contains(got, value) {
			t.Errorf("%q is printed:\n%s", value, got)
		}
	}
}

// A condition that reads a password of a group that is off: describe says what
// decided, and not the password.
func TestDescribe_HoldsNoTextAConditionRead(t *testing.T) {
	const password = "correct-horse-battery"
	dir := writeFiles(t, map[string]string{"package.yaml": `apiVersion: launcher.gokure.dev/v1alpha1
kind: Package
metadata: {name: shop.example.org, version: v1.0.0}
spec:
  inputs:
    password: {type: string, default: ""}
    external:
      type: object
      enabledByDefault: false
      properties:
        host: {type: string}
  components:
    - id: web
      type: webservice@v1
      properties: {image: "ghcr.io/example/api:v1.0.0", port: 8080}
    - id: worker
      type: webservice@v1
      when: "${ inputs.external.enabled && inputs.password != '' }"
      properties: {image: "ghcr.io/example/api:v1.0.0", port: 8080}
`})

	stdout, stderr, err := run(t, "describe", dir, "--set", "password="+password)
	if err != nil {
		t.Fatalf("describe: %v\n%s", err, stderr)
	}

	if strings.Contains(stdout+stderr, password) {
		t.Errorf("the password is printed:\n%s%s", stdout, stderr)
	}
	requireHolds(t, stdout, "because inputs.external.enabled = false, inputs.password = (text)\n")
}

// What no example reaches: two traits of one type, a read and a check message
// that hold a value of a Secret.
func TestDescribe_Conditions(t *testing.T) {
	got := describe(&libkurel.BuildResult{
		Objects: []*client.Object{},
		Report: libkurel.BuildReport{
			Components: []libkurel.BuiltComponent{{
				ID: "web", Name: "shop-web", Type: "webservice@v1",
				Traits: []libkurel.BuiltTrait{
					{Type: "secret@v1", Nth: 2, When: "${ inputs.a }", Added: true, Reads: []libkurel.ConditionRead{{Name: "inputs.a", Value: "true"}}},
					{Type: "secret@v1", Nth: 3, When: "${ inputs.n == 7 }", Reads: []libkurel.ConditionRead{{Name: "inputs.n", Value: "4242"}}},
				},
			}},
			Checks: []libkurel.PassedCheck{{Path: "spec.checks[0]", Message: "n is set"}, {Path: "spec.checks[1]", Message: "not hunter2"}},
		},
	}, []string{"hunter2", "4242"})

	requireHolds(t, got,
		"  web  webservice@v1  shop-web\n"+
			"       secret@v1 #2   added     when ${ inputs.a }, because inputs.a = true\n"+
			"       secret@v1 #3   left out  when ${ inputs.n == 7 }, because (left out: it holds a value of a Secret)\n",
		"Checks\n  n is set"+strings.Repeat(" ", 34)+"passed\n  (left out: it holds a value of a Secret)  passed\n",
	)
}
