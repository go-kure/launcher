package register_test

import (
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/internal/register"
	"github.com/go-kure/launcher/pkg/kurel"
	"github.com/go-kure/launcher/pkg/oam/shipped"
)

// A component type and a trait type are declared apart, so a model and a trait may share one
// identity, and the order of the documents links a name in its own position only. Here model a
// names model b, and trait b names model a: a graph that took the two b documents for one name
// would read a cycle.
func TestModels_ModelAndTraitOfOneIdentityAreNotOneName(t *testing.T) {
	model := func(name, partType string) register.Document {
		return register.Document{Name: name + ".yaml", Data: []byte("apiVersion: launcher.gokure.dev/v1alpha1\nkind: Model\nmetadata:\n  name: " + name +
			"\n  version: v1\nspec:\n  outputs: {}\n  components:\n    - id: p\n      type: " + partType + "\n")}
	}
	trait := register.Document{Name: "b-trait.yaml", Data: []byte("apiVersion: launcher.gokure.dev/v1alpha1\nkind: Trait\nmetadata:\n  name: b.example.org\n  version: v1\n" +
		"spec:\n  supports: [\"*\"]\n  components:\n    - id: p\n      type: a.example.org@v1\n")}
	tr := kurel.NewBuiltinTransformer()
	ships, err := shipped.Load(tr)
	if err != nil {
		t.Fatal(err)
	}
	docs := []register.Document{model("a.example.org", "b.example.org@v1"), model("b.example.org", "configmap@v1"), trait}
	if err := register.Models(tr, ships, "model file", docs); err != nil {
		t.Fatalf("Models: %v", err)
	}
}

// The kind is read from the node tree, as the loaders read a document: a decode into a struct
// panics on a sequence key beside a merge key (pkg/oam/model load_repair_test.go), and a panic
// in the preliminary read would crash a build the loaders refuse with an error.
func TestModels_KindOfAMalformedDocumentIsReadWithoutAPanic(t *testing.T) {
	for name, doc := range map[string]string{
		"merge key beside a sequence key": "apiVersion: launcher.gokure.dev/v1alpha1\nkind: Model\n? [x]\n: null\n<<: {}\n",
		"not a mapping":                   "- a\n- b\n",
		"empty":                           "",
		"kind not a scalar":               "kind: [Trait]\n",
	} {
		t.Run(name, func(t *testing.T) {
			tr := kurel.NewBuiltinTransformer()
			ships, err := shipped.Load(tr)
			if err != nil {
				t.Fatal(err)
			}
			err = register.Models(tr, ships, "model file", []register.Document{{Name: "bad.yaml", Data: []byte(doc)}})
			if err == nil || !strings.Contains(err.Error(), `model file "bad.yaml"`) {
				t.Errorf("err = %v, want a refusal of bad.yaml", err)
			}
		})
	}
}
