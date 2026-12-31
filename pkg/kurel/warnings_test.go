package kurel_test

import (
	"context"
	"os"
	"slices"
	"testing"

	"github.com/go-kure/launcher/pkg/kurel"
)

func TestExpand_UnreadInputWarnings(t *testing.T) {
	got, err := expand(t, `
  inputs:
    zone: {type: string, default: eu}
    database:
      type: object
      properties:
        size: {type: string, default: 5Gi}
        name: {type: string, default: shop}
  components:
    - id: cfg
      type: configmap@v1
      properties:
        data:
          name: "${ inputs.database.name }"
`)
	if err != nil {
		t.Fatalf("Expand: %v", err)
	}
	const text = "no expression of the package reads this input"
	want := []kurel.Warning{{Path: "inputs.database.size", Text: text}, {Path: "inputs.zone", Text: text}}
	if !slices.Equal(got.Warnings, want) {
		t.Errorf("Warnings = %q, want %q", got.Warnings, want)
	}
}

// Every input of an example package is read, so none expands with a warning.
func TestExpand_ExamplesWarnOfNothing(t *testing.T) {
	for _, name := range []string{"hello-web", "notes", "portal", "mailer", "report"} {
		t.Run(name, func(t *testing.T) {
			pkg, err := kurel.Load(context.Background(), os.DirFS("../../examples/"+name))
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			got, err := kurel.Expand(context.Background(), kurel.NewBuiltinTransformer(), pkg, "shop", "apps", kurel.Values{}, kurel.ProfileSource{})
			if err != nil {
				t.Fatalf("Expand: %v", err)
			}
			if len(got.Warnings) != 0 {
				t.Errorf("Warnings = %q, want none", got.Warnings)
			}
		})
	}
}
