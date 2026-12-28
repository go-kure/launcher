package kurel

import (
	"bytes"
	"testing"
)

// A launcher expression takes a map with true and false as keys
// (docs/kurel/design.md §3.6).
func TestBuild_ExpressionMapWithBooleanKeys(t *testing.T) {
	doc := buildPkgHead + `  inputs:
    "on": {type: boolean, default: false}
  components:
` + buildWeb("web", "        replicas: \"${ {true: 2, false: 1}[inputs.on] }\"\n")

	for set, want := range map[string]string{"on=true": "replicas: 2", "on=false": "replicas: 1"} {
		in := buildInput(t, doc)
		in.Values = Values{Set: []string{set}}
		if got := mustBuild(t, in).YAML; !bytes.Contains(got, []byte(want)) {
			t.Errorf("%s: the output does not hold %q:\n%s", set, want, got)
		}
	}
}
