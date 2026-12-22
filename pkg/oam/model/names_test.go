package model

import (
	"strings"
	"testing"
)

// These tests pin the names a Model and a Trait document are written with
// (go-kure/launcher#2050): spec.components and spec.locals, and in an expression
// components.<id> and locals.<name>.

const namesSpec = `  inputs:
    port: {type: integer, default: 80}
  locals:
    - name: label
      expr: "${self.name}"
  components:
    - id: first
      type: configmap@v1
      properties:
        data: {app: "${locals.label}"}
    - id: second
      type: configmap@v1
      properties:
        data: {first: "${components.first.name}"}
`

// namesCompile loads and compiles a document of kind whose spec is celEnv, supports for a
// trait, and spec.
func namesCompile(kind, spec string) error {
	doc := "apiVersion: launcher.gokure.dev/v1alpha1\nkind: " + kind +
		"\nmetadata:\n  name: names.acme.example\n  version: v1\nspec:\n  celEnv: \"1\"\n"
	if kind == TraitKind {
		t, err := LoadTrait([]byte(doc + "  supports: [webservice]\n" + spec))
		if err != nil {
			return err
		}
		_, err = CompileTrait(t)
		return err
	}
	m, err := Load([]byte(doc + spec))
	if err != nil {
		return err
	}
	_, err = Compile(m)
	return err
}

// namesEdited returns namesSpec with the first occurrence of old replaced by repl, and fails
// the test when old is not there, so a row cannot pass by changing nothing.
func namesEdited(t *testing.T, old, repl string) string {
	t.Helper()
	if !strings.Contains(namesSpec, old) {
		t.Fatalf("namesSpec holds no %q", old)
	}
	return strings.Replace(namesSpec, old, repl, 1)
}

func TestNames_DocumentNames(t *testing.T) {
	tests := []struct {
		name      string
		old, repl string
		want      string // a part of the error, or empty for a document that compiles
	}{
		{"components and locals", "locals:", "locals:", ""},
		{"spec.values is unknown", "  locals:", "  values:", "field values not found"},
		{"spec.parts is unknown", "  components:", "  parts:", "field parts not found"},
		{"values.<name> is undeclared", "${locals.label}", "${values.label}", "undeclared reference to 'values'"},
		{"parts.<id> is undeclared", "${components.first.name}", "${parts.first.name}", "undeclared reference to 'parts'"},
	}
	for _, kind := range []string{"Model", TraitKind} {
		for _, tt := range tests {
			t.Run(kind+"/"+tt.name, func(t *testing.T) {
				err := namesCompile(kind, namesEdited(t, tt.old, tt.repl))
				switch {
				case tt.want == "" && err != nil:
					t.Fatalf("refused: %v", err)
				case tt.want != "" && err == nil:
					t.Fatalf("accepted, want an error holding %q", tt.want)
				case tt.want != "" && !strings.Contains(err.Error(), tt.want):
					t.Fatalf("error %q does not hold %q", err, tt.want)
				}
			})
		}
	}
}

// TestNames_LoopVariable: a loop variable hides no name of the scope, so components and locals
// are taken and parts and values are free.
func TestNames_LoopVariable(t *testing.T) {
	for _, tt := range []struct {
		as      string
		refused bool
	}{
		{"components", true},
		{"locals", true},
		{"parts", false},
		{"values", false},
	} {
		t.Run(tt.as, func(t *testing.T) {
			spec := namesEdited(t, "    - id: second\n", "    - id: second\n      name: \"s${ "+tt.as+" }\"\n"+
				"      forEach: {as: "+tt.as+", in: \"${ ['a'] }\"}\n")
			err := namesCompile("Model", spec)
			switch {
			case tt.refused && (err == nil || !strings.Contains(err.Error(), "hides a variable of the model environment")):
				t.Fatalf("as: %s: error = %v, want the hidden-variable refusal", tt.as, err)
			case !tt.refused && err != nil:
				t.Fatalf("as: %s: refused: %v", tt.as, err)
			}
		})
	}
}
