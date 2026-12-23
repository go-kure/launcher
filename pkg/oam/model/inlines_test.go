package model_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/model"
)

// These tests pin ManifestInlines (go-kure/launcher#1593): the evaluated inline of every
// manifests part, with each when treated as true, under the limits of a build.

// inlineDoc is a model with a bool input `on` (false) and the given parts.
func inlineDoc(parts string) string {
	return strings.Replace(modelHeader, "  components:\n", "  inputs:\n    on:\n      type: boolean\n      default: false\n  components:\n", 1) + parts
}

func compileInlines(t *testing.T, parts string) *model.Compiled {
	t.Helper()
	m, err := model.Load([]byte(inlineDoc(parts)))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	c, err := model.Compile(m)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	return c
}

// cmProps is the properties of a manifests part that holds one ConfigMap named by the YAML text name.
func cmProps(name string) string {
	return `
      properties:
        inline: |
          apiVersion: v1
          kind: ConfigMap
          metadata:
            name: ` + name + "\n"
}

// wantCM is the inline text cmProps(name) evaluates to.
func wantCM(name string) string {
	return "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: " + name + "\n"
}

var inlineScope = model.Scope{
	Inputs: map[string]any{"on": false},
	Self:   model.Self{Name: "orders", Application: "shop"},
}

func inlinesOK(t *testing.T, c *model.Compiled) []model.ManifestInline {
	t.Helper()
	got, err := c.ManifestInlines(expandTransformer(t), inlineScope, nil, nil, 0)
	if err != nil {
		t.Fatalf("ManifestInlines: %v", err)
	}
	return got
}

// Acceptance 1: a part whose when is false is evaluated and returned, in part order, beside one
// whose when is true.
func TestManifestInlines_EvaluatesAPartWhoseWhenIsFalse(t *testing.T) {
	c := compileInlines(t, `
    - id: off
      name: off
      type: manifests.launcher.gokure.dev@v1
      when: "${ false }"`+cmProps(`"off"`)+`    - id: live
      name: live
      type: manifests.launcher.gokure.dev@v1
      when: "${ true }"`+cmProps(`"live"`))
	got := inlinesOK(t, c)
	want := []model.ManifestInline{
		{ComponentID: "off", Index: 0, Inline: wantCM(`"off"`)},
		{ComponentID: "live", Index: 0, Inline: wantCM(`"live"`)},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ManifestInlines = %+v, want %+v", got, want)
	}
}

const inlineEmitParts = `
    - id: db
      name: db
      type: secret@v1
      properties: {}
    - id: gated
      name: gated
      type: manifests.launcher.gokure.dev@v1
      when: "${ inputs.on }"
      properties:
        inline: |
          apiVersion: v1
          kind: ConfigMap
          metadata:
            name: "${ components.db.name }-gated"
          data:
            from: "${ self.name }"
    - id: each
      name: "each-${ item }"
      type: manifests.launcher.gokure.dev@v1
      when: "${ inputs.on }"
      forEach:
        as: item
        in: "${ ['a', 'b'] }"
      properties:
        inline: |
          apiVersion: v1
          kind: ConfigMap
          metadata:
            name: "${ components.db.name }-${ item }"
`

// Acceptance 3: a part that reads components.<id>.<key> and a forEach part evaluate as they do when
// emitted. The same model with the input on is built in a Transform, and the inline its emit hook
// sees is what the call returns with the input off.
func TestManifestInlines_MatchesTheEmittedInline(t *testing.T) {
	emitted := emittedInlines(t, nil)
	got := inlinesAsEmitted(t, nil)
	if !reflect.DeepEqual(got, emitted) {
		t.Fatalf("ManifestInlines = %+v\nemitted        = %+v", got, emitted)
	}
	if !strings.Contains(got[0].Inline, "orders-db-gated") {
		t.Errorf("the read of components.db.name did not bind: %q", got[0].Inline)
	}
}

// The Naming hook of the build does not name the object of a part that the model emits, so a
// read of components.<id>.name carries the same name here as in the emitted inline (an emit asks for
// the outputs of a part as a member the rule emits, ComponentOutputsWithin).
func TestManifestInlines_NamingHookMatchesTheEmit(t *testing.T) {
	naming := hookedNaming(oam.NameRoleObject)
	emitted := emittedInlines(t, naming)
	got := inlinesAsEmitted(t, naming)
	if !reflect.DeepEqual(got, emitted) {
		t.Fatalf("ManifestInlines = %+v\nemitted        = %+v", got, emitted)
	}
	if !strings.Contains(got[0].Inline, "orders-db-gated") || strings.Contains(got[0].Inline, "h-") {
		t.Errorf("the read of components.db.name carries the hook's name: %q", got[0].Inline)
	}
}

// emittedInlines builds the model of inlineEmitParts with the input on in a Transform under naming
// and returns the inline of each manifests component its emit hook sees.
func emittedInlines(t *testing.T, naming func(oam.NameRequest) (string, bool)) []model.ManifestInline {
	t.Helper()
	tr, _ := registered(t, inlineDoc(inlineEmitParts))
	var emitted []model.ManifestInline
	seen := map[string]int{}
	comps := []oam.Component{{Name: "orders", Type: webappType, Properties: map[string]any{"on": true}}}
	_, err := objectsWith(t, tr, comps, naming, func(e oam.ModelEmit) error {
		if e.ComponentID != "gated" && e.ComponentID != "each" {
			return nil
		}
		s, _ := e.Properties["inline"].(string)
		emitted = append(emitted, model.ManifestInline{ComponentID: e.ComponentID, Index: seen[e.ComponentID], Inline: s})
		seen[e.ComponentID]++
		return nil
	})
	if err != nil {
		t.Fatalf("Transform with the input on: %v", err)
	}
	if len(emitted) != 3 {
		t.Fatalf("the emit hook saw %d manifests components, want 3: %+v", len(emitted), emitted)
	}
	return emitted
}

// inlinesAsEmitted is ManifestInlines of the same model with the input off, naming parts as the
// allocator of the build does ("<component>-<part>").
func inlinesAsEmitted(t *testing.T, naming func(oam.NameRequest) (string, bool)) []model.ManifestInline {
	t.Helper()
	got, err := compileInlines(t, inlineEmitParts).ManifestInlines(expandTransformer(t), inlineScope, naming, func(name string) (string, error) { return "orders-" + name, nil }, 0)
	if err != nil {
		t.Fatalf("ManifestInlines: %v", err)
	}
	return got
}

// A model reads a nested default and a nested field nobody wrote. With ModelScope the inline is the
// one the build emits; a scope built by hand is not filled, so the same read fails there.
func TestManifestInlines_ModelScopeMatchesTheEmittedInline(t *testing.T) {
	doc := strings.Replace(modelHeader, "  components:\n", `  inputs:
    db:
      type: object
      properties:
        size: {type: string}
        tier: {type: string, default: small}
        owner: {type: string}
  components:
`, 1) + `
    - id: cfg
      name: cfg
      type: manifests.launcher.gokure.dev@v1
      properties:
        inline: |
          apiVersion: v1
          kind: ConfigMap
          metadata:
            name: "${ self.name }"
          data:
            size: "${ string(inputs.db.size) }"
            tier: "${ string(inputs.db.tier) }"
            owner: "${ inputs.db.owner == null ? 'none' : string(inputs.db.owner) }"
`
	properties := map[string]any{"db": map[string]any{"size": "big"}}

	tr, _ := registered(t, doc)
	var emitted []model.ManifestInline
	comps := []oam.Component{{Name: "orders", Type: webappType, Properties: properties}}
	if _, err := objectsWith(t, tr, comps, nil, func(e oam.ModelEmit) error {
		s, _ := e.Properties["inline"].(string)
		emitted = append(emitted, model.ManifestInline{ComponentID: e.ComponentID, Inline: s})
		return nil
	}); err != nil {
		t.Fatalf("Transform: %v", err)
	}

	m, err := model.Load([]byte(doc))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	c, err := model.Compile(m)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	got, err := c.ManifestInlines(expandTransformer(t), model.ModelScope(m, properties, "orders", "shop"), nil, nil, 0)
	if err != nil {
		t.Fatalf("ManifestInlines: %v", err)
	}
	if !reflect.DeepEqual(got, emitted) {
		t.Fatalf("ManifestInlines = %+v\nemitted        = %+v", got, emitted)
	}
	for _, want := range []string{`tier: "small"`, `owner: "none"`} {
		if !strings.Contains(got[0].Inline, want) {
			t.Errorf("inline holds no %q: %q", want, got[0].Inline)
		}
	}

	byHand := model.Scope{Inputs: properties, Self: model.Self{Name: "orders", Application: "shop"}}
	if _, err := c.ManifestInlines(expandTransformer(t), byHand, nil, nil, 0); err == nil || !strings.Contains(err.Error(), "no such key: tier") {
		t.Errorf("a scope built by hand: err = %v, want no such key: tier", err)
	}
}

// A context the caller cancelled stops the call, though no expression is left to notice it: the
// parts here hold literal text only.
func TestManifestInlines_CancelledContextStopsTheCall(t *testing.T) {
	c := compileInlines(t, `
    - id: lit
      name: lit
      type: manifests.launcher.gokure.dev@v1`+cmProps(`"lit"`))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	sc := inlineScope
	sc.Ctx = ctx
	got, err := c.ManifestInlines(expandTransformer(t), sc, nil, nil, 0)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ManifestInlines under a cancelled context = %+v, %v, want context.Canceled", got, err)
	}
	if got != nil {
		t.Errorf("a failed call gave output: %+v", got)
	}
}

// costlyPart is one part whose one expression ends at once and spends about 1,500 cost units.
const costlyPart = `
    - id: costly
      name: costly
      type: manifests.launcher.gokure.dev@v1
      properties:
        inline: |
          apiVersion: v1
          kind: ConfigMap
          metadata:
            name: x
          data:
            n: "${ string(lists.range(100).map(i, i).size()) }"
`

// Acceptance 2: the budget of the build stops the call, and the caller's context (never
// cancelled here) does not. The same site read directly through Eval has no budget and gives its
// value. No test runs a real runaway: the limit is lowered under an expression that ends at once.
func TestManifestInlines_StoppedByTheBuildBudget(t *testing.T) {
	c := compileInlines(t, costlyPart)
	sc := inlineScope
	sc.Ctx = context.Background()

	v, _, err := c.Eval("spec.components[0].properties.inline", sc)
	if err != nil || !strings.Contains(v.(string), `n: "100"`) {
		t.Fatalf("Eval with no budget = %v, %v, want the text with n: \"100\"", v, err)
	}

	t.Run("cost", func(t *testing.T) {
		defer model.SetBuildCostLimit(500)()
		got, err := c.ManifestInlines(expandTransformer(t), sc, nil, nil, 0)
		if !errors.Is(err, model.ErrLimit) || !strings.Contains(err.Error(), "cost units") {
			t.Fatalf("ManifestInlines under a cost limit = %+v, %v, want ErrLimit naming cost units", got, err)
		}
		if got != nil {
			t.Errorf("a failed call gave output: %+v", got)
		}
	})
	t.Run("deadline", func(t *testing.T) {
		now := time.Now()
		reads := 0
		defer model.SetBuildClock(func() time.Time {
			reads++
			if reads > 2 { // the start of the budget and the time left for the context
				return now.Add(2 * model.BuildTimeout)
			}
			return now
		})()
		got, err := c.ManifestInlines(expandTransformer(t), sc, nil, nil, 0)
		if !errors.Is(err, model.ErrLimit) || !strings.Contains(err.Error(), "longer than") {
			t.Fatalf("ManifestInlines past the deadline = %+v, %v, want ErrLimit naming the deadline", got, err)
		}
	})
}

// An error returns no partial output, and names the site.
func TestManifestInlines_ErrorReturnsNoPartialOutput(t *testing.T) {
	c := compileInlines(t, `
    - id: fine
      name: fine
      type: manifests.launcher.gokure.dev@v1`+cmProps(`"fine"`)+`    - id: bad
      name: bad
      type: manifests.launcher.gokure.dev@v1
      properties:
        inline: |
          data: "${ 1 / 0 }"
`)
	got, err := c.ManifestInlines(expandTransformer(t), inlineScope, nil, nil, 0)
	if err == nil {
		t.Fatalf("ManifestInlines accepted a part that divides by zero: %+v", got)
	}
	if got != nil {
		t.Errorf("a failed call gave output: %+v", got)
	}
	if !strings.Contains(err.Error(), "spec.components[1].properties.inline") {
		t.Errorf("error %q does not name the site", err)
	}
}

// forEach is expanded and charged: the elements come in order with their index, and the elements
// of a part whose when is false count toward the limit of one render.
func TestManifestInlines_ForEachIsExpandedAndCharged(t *testing.T) {
	many := func(n int) string {
		return fmt.Sprintf(`
    - id: many
      name: "m-${ item }"
      type: manifests.launcher.gokure.dev@v1
      when: "${ false }"
      forEach:
        as: item
        in: "${ lists.range(%d) }"`, n) + cmProps(`"m-${ item }"`)
	}
	got := inlinesOK(t, compileInlines(t, many(50)))
	if len(got) != 50 {
		t.Fatalf("got %d inlines, want 50", len(got))
	}
	if last := got[49]; last.ComponentID != "many" || last.Index != 49 || last.Inline != wantCM(`"m-49"`) {
		t.Errorf("last = %+v", last)
	}
	_, err := compileInlines(t, many(51)).ManifestInlines(expandTransformer(t), inlineScope, nil, nil, 0)
	if !errors.Is(err, model.ErrLimit) || !strings.Contains(err.Error(), "more than 50 components") {
		t.Fatalf("51 elements: %v, want ErrLimit naming 50 components", err)
	}
}

// A part that is read only where its when holds still binds, and a reader whose own when is what
// guards the read evaluates, because each when is treated as true.
func TestManifestInlines_ReadsAWhenFalsePart(t *testing.T) {
	c := compileInlines(t, `
    - id: opt
      name: opt
      type: secret@v1
      when: "${ inputs.on }"
      properties: {}
    - id: user
      name: user
      type: manifests.launcher.gokure.dev@v1
      when: "${ inputs.on }"`+cmProps(`"${ components.opt.name }"`))
	got := inlinesOK(t, c)
	want := []model.ManifestInline{{ComponentID: "user", Index: 0, Inline: wantCM(`"opt"`)}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ManifestInlines = %+v, want %+v", got, want)
	}
}

// The call judges nothing, so it holds no image reference to a level: a part whose image the
// build's policy may admit (`nginx:latest` is refused at the default level) does not stop it.
func TestManifestInlines_AppliesNoImagePolicy(t *testing.T) {
	c := compileInlines(t, `
    - id: web
      name: web
      type: `+webType+`
      properties:
        image: nginx:latest
    - id: live
      name: live
      type: manifests.launcher.gokure.dev@v1`+cmProps(`"live"`))
	got := inlinesOK(t, c)
	want := []model.ManifestInline{{ComponentID: "live", Index: 0, Inline: wantCM(`"live"`)}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ManifestInlines = %+v, want %+v", got, want)
	}
}

// A manifests part with a url has no inline and gives none. An inline that is not a string, and a
// negative timeout, are refused.
func TestManifestInlines_Edges(t *testing.T) {
	t.Run("url part gives none", func(t *testing.T) {
		got := inlinesOK(t, compileInlines(t, `
    - id: remote
      name: remote
      type: manifests.launcher.gokure.dev@v1
      properties:
        url: "https://example.invalid/x.yaml"
    - id: live
      name: live
      type: manifests.launcher.gokure.dev@v1`+cmProps(`"live"`)))
		want := []model.ManifestInline{{ComponentID: "live", Index: 0, Inline: wantCM(`"live"`)}}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("ManifestInlines = %+v, want %+v", got, want)
		}
	})
	t.Run("inline that is not a string", func(t *testing.T) {
		c := compileInlines(t, `
    - id: num
      name: num
      type: manifests.launcher.gokure.dev@v1
      properties:
        inline: 5
`)
		got, err := c.ManifestInlines(expandTransformer(t), inlineScope, nil, nil, 0)
		if err == nil || !strings.Contains(err.Error(), "spec.components[0].properties.inline") {
			t.Fatalf("ManifestInlines = %+v, %v, want an error naming the site", got, err)
		}
	})
	t.Run("negative timeout", func(t *testing.T) {
		c := compileInlines(t, costlyPart)
		_, err := c.ManifestInlines(expandTransformer(t), inlineScope, nil, nil, -time.Second)
		if err == nil || !strings.Contains(err.Error(), "negative") {
			t.Fatalf("ManifestInlines with a negative timeout: %v, want a refusal", err)
		}
	})
}
