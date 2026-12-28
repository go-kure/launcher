package model

import (
	"errors"
	"strings"
	"testing"
)

// nameInputs adds the inputs the name cases read to modelWith's.
const nameInputs = `    tag:
      type: string
    meta:
      type: object
      default: {}
  locals:
`

// TestCompileRefusesANameOfNoString holds that a component name that can give no string is refused
// when the model compiles, not only when it is built (go-kure/launcher#2131).
func TestCompileRefusesANameOfNoString(t *testing.T) {
	const noTextOfNull = "got null_type: write a string, a null has no text"
	cases := []struct {
		name, expr, want string
	}{
		{"an integer", `${ 3 }`, "got int"},
		{"an input of another type", `${ inputs.replicas }`, "got int"},
		{"null", `${ null }`, noTextOfNull},
		{"text before a null", `web-${ null }`, noTextOfNull},
		{"text after a null", `${ null }web`, noTextOfNull},
		{"a string", `${ self.name }`, ""},
		{"text around an integer", `app-${ 3 }`, ""},
		{"an input that may be absent", `${ inputs.tag }`, ""},
		{"of no known type", `${ inputs.meta.name }`, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc := modelWith(t, `name: "${self.name}"`, "name: \""+tc.expr+"\"\n      when: \"${ false }\"")
			m, err := Load([]byte(strings.Replace(string(doc), "  locals:\n", nameInputs, 1)))
			if err != nil {
				t.Fatal(err)
			}
			_, err = Compile(m)
			if tc.want == "" {
				if err != nil {
					t.Fatalf("refused: %v", err)
				}
				return
			}
			want := "invalid model: spec.components[0].name: must give a string, " + tc.want
			if !errors.Is(err, ErrInvalid) || err.Error() != want {
				t.Errorf("err = %v, want %q", err, want)
			}
		})
	}
}

// CEL gives null_type to a hole that reads past a null in a list or a map, although the hole
// gives the string: only the literal null is refused in a name (go-kure/launcher#2131).
func TestCompileTakesANameThatReadsPastANull(t *testing.T) {
	for _, tc := range []struct{ expr, want string }{
		{`${ [inputs.tag, null][0] }`, "api"},
		{`${ [inputs.tag, null].filter(v, v != null)[0] }`, "api"},
		{`web-${ [inputs.tag, null][0] }`, "web-api"},
		{`web-${ [inputs.tag, null].filter(v, v != null)[0] }`, "web-api"},
		{`web-${ {'a': inputs.tag, 'b': null}.a }`, "web-api"},
	} {
		doc := modelWith(t, `name: "${self.name}"`, "name: \""+tc.expr+"\"")
		m, err := Load([]byte(strings.Replace(string(doc), "  locals:\n", nameInputs, 1)))
		if err != nil {
			t.Fatal(err)
		}
		c, err := Compile(m)
		if err != nil {
			t.Errorf("%s: refused: %v", tc.expr, err)
			continue
		}
		got, _, err := c.Eval("spec.components[0].name", Scope{Inputs: map[string]any{"tag": "api"}})
		if err != nil || got != tc.want {
			t.Errorf("%s gives %v, err = %v, want %q", tc.expr, got, err, tc.want)
		}
	}
}
