package model

import (
	"strings"
	"testing"
)

// TestEval_ABoundNameThatIsNotAStringIsRefused: a read of the name of a record is typed as a
// string, so `components.a.name + components.b.name` is text. A scope handed to Eval that binds a number, a
// null, a list or a boolean as a name makes that type false (the sum would add numbers, join lists
// or fail), so the read refuses it and names the type, and a string name passes.
func TestEval_ABoundNameThatIsNotAStringIsRefused(t *testing.T) {
	m := celBase(t)
	m.Spec.Components = append(m.Spec.Components, Component{ID: "cfg", Type: "configmap@v1",
		Properties: map[string]any{"p": "${ components.app.name + components.app.name }"}})
	c, err := Compile(m)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	const site = "spec.components[1].properties.p"
	for name, tc := range map[string]struct {
		name any
		want string // the type the refusal names; empty when the name is accepted
	}{
		"a string":  {"a", ""},
		"an int":    {1, "int"},
		"a float":   {1.5, "float64"},
		"a null":    {nil, "<nil>"},
		"a list":    {[]any{"a"}, "[]interface {}"},
		"a boolean": {true, "bool"},
	} {
		t.Run(name, func(t *testing.T) {
			got, _, err := c.Eval(site, Scope{Components: map[string]map[string]any{"app": {"name": tc.name}}})
			if tc.want == "" {
				if err != nil || got != "aa" {
					t.Fatalf("Eval = %v, %v, want aa", got, err)
				}
				return
			}
			if err == nil {
				t.Fatalf("Eval accepted the name %v and gave %v", tc.name, got)
			}
			for _, want := range []string{"components.app.name", tc.want} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not name %q", err, want)
				}
			}
		})
	}
}
