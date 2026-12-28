package model

import (
	"errors"
	"strings"
	"testing"
)

// TestCompileRefusesANameOfNoString holds that a component name that can give no string is refused
// when the model compiles, not only when it is built (go-kure/launcher#2131).
func TestCompileRefusesANameOfNoString(t *testing.T) {
	const inputs = `    tag:
      type: string
    meta:
      type: object
      default: {}
  locals:
`
	cases := []struct {
		name, expr, want string
	}{
		{"an integer", `${ 3 }`, "got int"},
		{"an input of another type", `${ inputs.replicas }`, "got int"},
		{"null", `${ null }`, "got null_type"},
		{"a string", `${ self.name }`, ""},
		{"text around an integer", `app-${ 3 }`, ""},
		{"an input that may be absent", `${ inputs.tag }`, ""},
		{"of no known type", `${ inputs.meta.name }`, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc := modelWith(t, `name: "${self.name}"`, "name: \""+tc.expr+"\"\n      when: \"${ false }\"")
			m, err := Load([]byte(strings.Replace(string(doc), "  locals:\n", inputs, 1)))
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
