package model_test

import (
	"errors"
	"maps"
	"reflect"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/model"
)

// These tests pin the route that evaluates the manifests inlines of a `kind: Trait` document
// (go-kure/launcher#1940): CompileTrait and TraitScope, then the unchanged ManifestInlines. The
// scope is the one a lowering builds, so the text read is the text an emit gives.

// inlineTraitParts is a trait with an input that has a default, an input that has none, and two
// manifests parts: the second reads the name the build gives the part db, which is no manifests part
// (a manifests part declares no output to read).
const inlineTraitParts = `  inputs:
    n:
      type: string
      default: dflt
    other:
      type: string
  components:
    - id: db
      name: db
      type: secret@v1
      properties: {}
    - id: cm
      name: cm
      type: manifests.launcher.gokure.dev@v1
      properties:
        inline: |
          apiVersion: v1
          kind: ConfigMap
          metadata:
            name: "${ self.name }-${ inputs.n }"
          data:
            app: "${ self.selector['gokure.dev/component'] }"
            application: "${ self.application }"
    - id: second
      name: second
      type: manifests.launcher.gokure.dev@v1
      when: "${ false }"
      properties:
        inline: |
          apiVersion: v1
          kind: ConfigMap
          metadata:
            name: "${ self.name }-two"
          data:
            first: "${ components.db.name }"
`

// compileTraitDoc loads the trait of doc and compiles it through CompileTrait.
func compileTraitDoc(t *testing.T, doc string) (*model.Trait, *model.Compiled) {
	t.Helper()
	tt, err := model.LoadTrait([]byte(doc))
	if err != nil {
		t.Fatalf("LoadTrait: %v", err)
	}
	c, err := model.CompileTrait(tt)
	if err != nil {
		t.Fatalf("CompileTrait: %v", err)
	}
	return tt, c
}

// carrierPart names a part as the name allocator of a lowering does, by oam.GeneratedName.
func carrierPart(carrier string) func(string) (string, error) {
	return func(part string) (string, error) { return oam.GeneratedName(carrier, part) }
}

// wantTraitCM is the text the cm part of inlineTraitParts gives.
func wantTraitCM(name, app, application string) string {
	return "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: \"" + name + "\"\ndata:\n  app: \"" + app + "\"\n  application: \"" + application + "\"\n"
}

func TestTraitInlines_ReadsAnInputAndSelf(t *testing.T) {
	tt, c := compileTraitDoc(t, traitHeader+inlineTraitParts)
	sc := model.TraitScope(tt, map[string]any{"n": "x"}, "orders", "shop")
	got, err := c.ManifestInlines(expandTransformer(t), sc, nil, carrierPart("orders"), 0)
	if err != nil {
		t.Fatalf("ManifestInlines: %v", err)
	}
	want := []model.ManifestInline{
		{ComponentID: "cm", Index: 0, Inline: wantTraitCM("orders-x", "orders", "shop")},
		{ComponentID: "second", Index: 0, Inline: "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: \"orders-two\"\ndata:\n  first: \"orders-db\"\n"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ManifestInlines = %+v\nwant %+v", got, want)
	}
}

// self.selector holds the label value of the carrier's name, which is shortened over 63
// characters.
func TestTraitScope_SelectorOfALongName(t *testing.T) {
	tt, c := compileTraitDoc(t, traitHeader+inlineTraitParts)
	name := strings.Repeat("a", 70)
	want := oam.ComponentLabelValue(name)
	if want == name {
		t.Fatalf("the label value of a %d-character name is not shortened", len(name))
	}
	sc := model.TraitScope(tt, nil, name, "shop")
	if sc.Self.Selector != nil || sc.Self.Name != name || sc.Self.Application != "shop" {
		t.Fatalf("Self = %+v, want name %s, application shop and no selector of its own", sc.Self, name)
	}
	got, err := c.ManifestInlines(expandTransformer(t), sc, nil, carrierPart(name), 0)
	if err != nil {
		t.Fatalf("ManifestInlines: %v", err)
	}
	if len(got) == 0 || !strings.Contains(got[0].Inline, `app: "`+want+`"`) {
		t.Fatalf("the cm inline does not carry the shortened label value %s: %+v", want, got)
	}
}

// An input the trait is not given takes its default, an explicit null never overwrites it, and the
// caller's properties are left as they were.
func TestTraitScope_DefaultsAndNulls(t *testing.T) {
	tt, c := compileTraitDoc(t, traitHeader+inlineTraitParts)
	for name, props := range map[string]map[string]any{
		"no properties":   nil,
		"empty":           {},
		"an explicit nil": {"n": nil},
		"another input":   {"other": "o"},
	} {
		t.Run(name, func(t *testing.T) {
			before := maps.Clone(props)
			sc := model.TraitScope(tt, props, "orders", "shop")
			if got := sc.Inputs["n"]; got != "dflt" {
				t.Fatalf("Inputs[n] = %v, want the default dflt", got)
			}
			if _, set := sc.Inputs["other"]; set && props["other"] == nil {
				t.Fatalf("Inputs[other] is set though nothing gave it: %v", sc.Inputs)
			}
			if !reflect.DeepEqual(props, before) {
				t.Fatalf("TraitScope changed the caller's properties: %v, then %v", before, props)
			}
			got, err := c.ManifestInlines(expandTransformer(t), sc, nil, carrierPart("orders"), 0)
			if err != nil {
				t.Fatalf("ManifestInlines: %v", err)
			}
			if got[0].Inline != wantTraitCM("orders-dflt", "orders", "shop") {
				t.Fatalf("the cm inline = %q, want the default read", got[0].Inline)
			}
		})
	}
	t.Run("a given value wins", func(t *testing.T) {
		sc := model.TraitScope(tt, map[string]any{"n": "given"}, "orders", "shop")
		if got := sc.Inputs["n"]; got != "given" {
			t.Fatalf("Inputs[n] = %v, want given", got)
		}
	})
}

func TestTraitInlines_PartWithAURLGivesNoEntry(t *testing.T) {
	tt, c := compileTraitDoc(t, traitHeader+`  components:
    - id: remote
      name: remote
      type: manifests.launcher.gokure.dev@v1
      properties:
        url: "https://example.invalid/x.yaml"
    - id: live
      name: live
      type: manifests.launcher.gokure.dev@v1
      properties:
        inline: "kind: ConfigMap"
`)
	got, err := c.ManifestInlines(expandTransformer(t), model.TraitScope(tt, nil, "orders", "shop"), nil, carrierPart("orders"), 0)
	if err != nil {
		t.Fatalf("ManifestInlines: %v", err)
	}
	want := []model.ManifestInline{{ComponentID: "live", Index: 0, Inline: "kind: ConfigMap"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ManifestInlines = %+v, want %+v (the url part gives none, the inline part does)", got, want)
	}
}

func TestTraitInlines_NonStringInlineIsRefused(t *testing.T) {
	tt, c := compileTraitDoc(t, traitHeader+`  components:
    - id: num
      name: num
      type: manifests.launcher.gokure.dev@v1
      properties:
        inline: 5
`)
	got, err := c.ManifestInlines(expandTransformer(t), model.TraitScope(tt, nil, "orders", "shop"), nil, carrierPart("orders"), 0)
	if err == nil || !strings.Contains(err.Error(), "spec.components[0].properties.inline") {
		t.Fatalf("ManifestInlines = %+v, %v, want an error naming the site", got, err)
	}
	if got != nil {
		t.Errorf("a failed call gave output: %+v", got)
	}
}

// The text read is the text an emit gives: the trait is registered, an application carries it, and
// the emit hook sees the same inline of each manifests part as ManifestInlines returns with the
// `when` of the second part true in the document.
func TestTraitInlines_MatchTheEmittedInline(t *testing.T) {
	doc := traitHeader + strings.Replace(inlineTraitParts, `when: "${ false }"`, `when: "${ true }"`, 1)
	tr, _ := registeredTrait(t, doc)
	var emitted []model.ManifestInline
	seen := map[string]int{}
	_, err := objectsWith(t, tr, stamped("orders", map[string]any{"n": "x"}), nil, func(e oam.ModelEmit) error {
		if e.ComponentID != "cm" && e.ComponentID != "second" {
			return nil
		}
		s, _ := e.Properties["inline"].(string)
		emitted = append(emitted, model.ManifestInline{ComponentID: e.ComponentID, Index: seen[e.ComponentID], Inline: s})
		seen[e.ComponentID]++
		return nil
	})
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	if len(emitted) != 2 {
		t.Fatalf("the emit hook saw %d manifests components, want 2: %+v", len(emitted), emitted)
	}
	tt, c := compileTraitDoc(t, doc)
	got, err := c.ManifestInlines(expandTransformer(t), model.TraitScope(tt, map[string]any{"n": "x"}, "orders", "shop"), nil, carrierPart("orders"), 0)
	if err != nil {
		t.Fatalf("ManifestInlines: %v", err)
	}
	if !reflect.DeepEqual(got, emitted) {
		t.Fatalf("ManifestInlines = %+v\nemitted        = %+v", got, emitted)
	}
	if !strings.Contains(got[1].Inline, `first: "orders-db"`) {
		t.Errorf("the read of components.db.name did not bind: %q", got[1].Inline)
	}
}

// A carrier trait whose when is false does not stop the call, and a trait of carrier traits alone
// gives no entry and no error.
func TestTraitInlines_CarrierTraits(t *testing.T) {
	tt, c := compileTraitDoc(t, traitHeader+`  components: []
  carrierTraits:
    - id: stamp
      type: metadata.launcher.gokure.dev@v1
      when: "${ false }"
      properties:
        labels: {x: y}
`)
	got, err := c.ManifestInlines(expandTransformer(t), model.TraitScope(tt, nil, "orders", "shop"), nil, carrierPart("orders"), 0)
	if err != nil || len(got) != 0 {
		t.Fatalf("ManifestInlines = %+v, %v, want no entry and no error", got, err)
	}
}

// The limits of a build apply: a cost limit stops the call and it gives no output.
func TestTraitInlines_StoppedByTheBuildBudget(t *testing.T) {
	tt, c := compileTraitDoc(t, traitHeader+`  components:
    - id: costly
      name: costly
      type: manifests.launcher.gokure.dev@v1
      properties:
        inline: |
          data:
            n: "${ string(lists.range(100).map(i, i).size()) }"
`)
	sc := model.TraitScope(tt, nil, "orders", "shop")
	got, err := c.ManifestInlines(expandTransformer(t), sc, nil, carrierPart("orders"), 0)
	if err != nil || len(got) != 1 {
		t.Fatalf("ManifestInlines with no limit lowered = %+v, %v, want the one entry", got, err)
	}
	defer model.SetBuildCostLimit(500)()
	got, err = c.ManifestInlines(expandTransformer(t), sc, nil, carrierPart("orders"), 0)
	if !errors.Is(err, model.ErrLimit) || !strings.Contains(err.Error(), "cost units") {
		t.Fatalf("ManifestInlines under a cost limit = %+v, %v, want ErrLimit naming cost units", got, err)
	}
	if got != nil {
		t.Errorf("a failed call gave output: %+v", got)
	}
}

// CompileTrait refuses what RegisterTrait refuses at compile: an expression that reads an input the
// trait does not declare.
func TestCompileTrait_RefusesAnUnknownInput(t *testing.T) {
	tt, err := model.LoadTrait([]byte(traitHeader + `  components:
    - id: cm
      name: cm
      type: manifests.launcher.gokure.dev@v1
      properties:
        inline: "${ inputs.nope }"
`))
	if err != nil {
		t.Fatalf("LoadTrait: %v", err)
	}
	if c, err := model.CompileTrait(tt); err == nil || !strings.Contains(err.Error(), "nope") {
		t.Fatalf("CompileTrait = %v, %v, want a refusal naming the input", c, err)
	}
}
