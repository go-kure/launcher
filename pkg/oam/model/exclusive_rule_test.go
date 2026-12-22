package model_test

import (
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/model"
)

// These tests pin `spec.exclusive` (go-kure/launcher#1759): a model declares groups of its
// top-level inputs of which a component sets at most one. The rule publishes the groups
// (oam.ExclusivePropertiesProvider), so the engine refuses a component that sets two keys of a
// group before it lowers it, and what counts as set is what the author wrote: an input that only
// has a default does not count.

const exclusiveInputs = `  inputs:
    replicas:
      type: integer
      default: 1
    scaling:
      type: string
    trap:
      type: boolean
    zero:
      type: integer
      default: 0
  exclusive:
    - keys: [replicas, scaling]
`

// exclusiveParts has one part that always builds and one that fails when it is evaluated, so a
// refusal that names the exclusive group, and not the division, proves the group was checked first.
const exclusiveParts = `
    - id: cfg
      name: cfg
      type: configmap@v1
      properties:
        data:
          k: v
    - id: trap
      name: trap
      type: configmap@v1
      when: "${ inputs.trap == true }"
      properties:
        data:
          k: "${ string(1 / inputs.zero) }"
`

func exclusiveComponent(props map[string]any) []oam.Component {
	return []oam.Component{{Name: "orders", Type: webappType, Properties: props}}
}

// validateAuthored runs the check of an authored document that kurel build runs before it
// transforms (oam.Transformer.ValidateAuthoredProperties): it evaluates no part.
func validateAuthored(tr *oam.Transformer, comps []oam.Component) error {
	app := &oam.Application{
		APIVersion: oam.SupportedAPIVersion, Kind: "Application",
		Metadata: oam.Metadata{Name: "shop", Namespace: "demo"},
		Spec:     oam.ApplicationSpec{Components: comps},
	}
	_, err := tr.ValidateAuthoredProperties(app)
	return err
}

func TestExclusive_RefusesBothKeysNamingBoth(t *testing.T) {
	tr, _ := registered(t, traitWhenDoc(exclusiveInputs, exclusiveParts))
	err := validateAuthored(tr, exclusiveComponent(map[string]any{"replicas": 2, "scaling": "hpa"}))
	if err == nil {
		t.Fatal("a component that sets both keys of a group was accepted")
	}
	for _, w := range []string{"replicas", "scaling", "mutually exclusive"} {
		if !strings.Contains(err.Error(), w) {
			t.Errorf("error %q does not contain %q", err, w)
		}
	}
}

func TestExclusive_AcceptsOneKeyOrNone(t *testing.T) {
	tr, _ := registered(t, traitWhenDoc(exclusiveInputs, exclusiveParts))
	cases := []struct {
		name  string
		props map[string]any
	}{
		// replicas has a default of 1: with scaling set, the merged inputs hold both, and only
		// what the author wrote counts.
		{"scaling beside the default of replicas", map[string]any{"scaling": "hpa"}},
		{"replicas alone", map[string]any{"replicas": 3}},
		{"neither", map[string]any{}},
		// A null is an absent key, as it is for a group of a handler.
		{"a null beside the other", map[string]any{"replicas": 2, "scaling": nil}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := validateAuthored(tr, exclusiveComponent(tc.props)); err != nil {
				t.Fatalf("authored check refused: %v", err)
			}
			if _, err := transformModelApp(t, tr, exclusiveComponent(tc.props), nil); err != nil {
				t.Fatalf("transform refused: %v", err)
			}
		})
	}
}

// A model that is another model's part is held to its groups too: the engine checks what a rule
// emits as it checks what an author wrote, and before it lowers the part. The inner model's trap
// part would fail with a division by zero if it were evaluated, so a refusal that names the
// group proves the group was checked first.
func TestExclusive_RefusesBothKeysOfAModelPart(t *testing.T) {
	err := transformNestedBothKeys(t, traitWhenDoc(exclusiveInputs, exclusiveParts), true, false)
	if err == nil {
		t.Fatal("an outer model that sets both keys of the inner model's group was accepted")
	}
	for _, w := range []string{"replicas", "scaling", "mutually exclusive"} {
		if !strings.Contains(err.Error(), w) {
			t.Errorf("error %q does not contain %q", err, w)
		}
	}
	if strings.Contains(err.Error(), "division") {
		t.Errorf("error %q comes from evaluating a part: the group must be checked first", err)
	}
}

// The inner model publishes an output, so the outer model's expansion asks for it before the
// engine checks what the outer model emitted, and that query renders the inner model. The group
// still refuses both keys, naming both.
func TestExclusive_RefusesBothKeysOfAModelPartThatPublishesOutputs(t *testing.T) {
	err := transformNestedBothKeys(t, innerWithOutputs(), false, false)
	if err == nil {
		t.Fatal("an outer model that sets both keys of the inner model's group was accepted")
	}
	for _, w := range []string{"replicas", "scaling", "mutually exclusive"} {
		if !strings.Contains(err.Error(), w) {
			t.Errorf("error %q does not contain %q", err, w)
		}
	}
}

// Because of that query, a part of the inner model that fails when it is evaluated is reported
// before the group is refused. This pins what the README says, so a change to the order is a
// change to both.
func TestExclusive_APartOfAModelThatPublishesOutputsFailsBeforeTheGroupIsRefused(t *testing.T) {
	err := transformNestedBothKeys(t, innerWithOutputs(), true, false)
	if err == nil {
		t.Fatal("an outer model that sets both keys of the inner model's group was accepted")
	}
	if !strings.Contains(err.Error(), "division") {
		t.Errorf("error %q is not the evaluation failure of the trap part", err)
	}
}

// The query for outputs is made only for a part with no forEach (a repeated part has no one
// answer), so the same inner model in a forEach part is refused by the group before it is
// rendered, whatever its outputs.
func TestExclusive_AModelThatPublishesOutputsInAForEachPartIsRefusedBeforeItIsRendered(t *testing.T) {
	err := transformNestedBothKeys(t, innerWithOutputs(), true, true)
	if err == nil {
		t.Fatal("an outer model that sets both keys of the inner model's group was accepted")
	}
	for _, w := range []string{"replicas", "scaling", "mutually exclusive"} {
		if !strings.Contains(err.Error(), w) {
			t.Errorf("error %q does not contain %q", err, w)
		}
	}
	if strings.Contains(err.Error(), "division") {
		t.Errorf("error %q comes from evaluating a part: a forEach part is not queried for its outputs", err)
	}
}

// innerWithOutputs is the model of the group tests with one output, so a query for its outputs
// renders it.
func innerWithOutputs() string {
	return strings.Replace(traitWhenDoc(exclusiveInputs, exclusiveParts), "outputs: {}", "outputs:\n    cfg: \"${ components.cfg.name }\"", 1)
}

// transformNestedBothKeys registers the inner model and an outer model that emits it with both
// keys of its group set (and the trap part switched on when trap is true), then transforms a
// component of the outer model. The part that emits the inner model has a one-element forEach
// when forEach is true.
func transformNestedBothKeys(t *testing.T, inner string, trap, forEach bool) error {
	t.Helper()
	tr, reg := registered(t, inner)
	loop := ""
	if forEach {
		loop = "\n      forEach: {as: item, in: \"${ lists.range(1) }\"}"
	}
	outer, err := model.Load([]byte(strings.Replace(modelHeader, "webapp.acme.example", "outer.acme.example", 1) + `
    - id: inner
      name: inner` + loop + `
      type: ` + webappType + `
      properties:
        replicas: 2
        scaling: hpa
        trap: ` + strconv.FormatBool(trap) + `
`))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if err := reg.Register(outer); err != nil {
		t.Fatalf("Register: %v", err)
	}
	_, err = transformModelApp(t, tr, []oam.Component{{Name: "orders", Type: "outer.acme.example@v1"}}, nil)
	return err
}

// The group is published beside the handlers' own, so a consumer that builds a form from the
// schemas learns it.
func TestExclusive_IsPublishedWithTheHandlerSchemas(t *testing.T) {
	tr, _ := registered(t, traitWhenDoc(exclusiveInputs, exclusiveParts))
	set := tr.HandlerSchemas()
	if set.Exclusive == nil {
		t.Fatal("HandlerSchemas().Exclusive is nil")
	}
	var found bool
	for key, groups := range set.Exclusive.Components {
		if !strings.HasPrefix(key, "webapp.acme.example@") {
			continue
		}
		found = true
		want := []oam.ExclusiveGroup{{Keys: []string{"replicas", "scaling"}}}
		if !reflect.DeepEqual(groups, want) {
			t.Errorf("groups of %s: %+v, want %+v", key, groups, want)
		}
	}
	if !found {
		t.Errorf("no group published for the model: %v", set.Exclusive.Components)
	}
}

// A model with no spec.exclusive publishes no group, so the set marshals as it did before.
func TestExclusive_AModelWithoutGroupsPublishesNone(t *testing.T) {
	tr, _ := registered(t, traitWhenDoc(strings.Replace(exclusiveInputs, "  exclusive:\n    - keys: [replicas, scaling]\n", "", 1), exclusiveParts))
	set := tr.HandlerSchemas()
	if set.Exclusive != nil {
		for key := range set.Exclusive.Components {
			if strings.HasPrefix(key, "webapp.acme.example@") {
				t.Fatalf("a model with no groups published %s", key)
			}
		}
	}
}
