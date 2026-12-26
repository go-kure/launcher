package oam

import (
	"errors"
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"
)

// renameTraitRule lowers a "from" trait to one "to" trait per sub-application
// name in subs, each naming one object. With copyInput it keeps the input's
// type for the outputs' types, so a "from" of "hop" can lead to a second rule.
type renameTraitRule struct {
	from, to string
	subs     []string
}

func (r renameTraitRule) TraitType() string { return r.from }
func (r renameTraitRule) LowerTrait(*Trait, LoweringContext) (LoweringResult, error) {
	var out []Trait
	for _, sub := range r.subs {
		t := named("web-hpa", sub)
		t.Type = r.to
		out = append(out, t)
	}
	return LoweringResult{Traits: out}, nil
}

// otherNamedTrait is namedTrait under a second type.
type otherNamedTrait struct{ namedTrait }

func (otherNamedTrait) CanHandle(t string) bool { return t == "other" }

// twoTypesRule lowers a "both" trait to a "named" and an "other" trait that
// generate one object name.
type twoTypesRule struct{}

func (twoTypesRule) TraitType() string { return "both" }
func (twoTypesRule) LowerTrait(*Trait, LoweringContext) (LoweringResult, error) {
	other := named("web-hpa", "web-second")
	other.Type = "other"
	return LoweringResult{Traits: []Trait{named("web-hpa", "web-first"), other}}, nil
}

// authoredTransformer has component "a", the "named" and "other" traits, the
// trait rules "one" (to one "named"), "two" (to two "named"), "both" (to a
// "named" and an "other"), "pairnamed" (to two "named" under one object name,
// through "one"), "split" (to two "named" of other objects) and component rule
// "solo", which adds the traits added before the authored ones.
func authoredTransformer(added ...Trait) *Transformer {
	tr := NewTransformer(map[string]ComponentHandler{"a": stubHandler("a", 0)},
		map[string]TraitHandler{"named": namedTrait{}, "other": otherNamedTrait{}})
	tr.RegisterTraitLowering(renameTraitRule{"one", "named", []string{"web-one"}})
	tr.RegisterTraitLowering(renameTraitRule{"hop", "one", []string{"web-hop"}})
	tr.RegisterTraitLowering(twoNamedTraitRule{})
	tr.RegisterTraitLowering(twoTypesRule{})
	tr.RegisterTraitLowering(splitTraitRule{})
	tr.RegisterComponentLowering(emitRule{"solo", func(c *Component) []Component {
		return []Component{{Name: c.Name, Type: "a", Properties: map[string]any{}, Traits: append(append([]Trait{}, added...), c.Traits...)}}
	}})
	return tr
}

// splitTraitRule lowers a "split" trait to two "named" traits of different
// object names, so that it collides with nothing and only moves what follows.
type splitTraitRule struct{}

func (splitTraitRule) TraitType() string { return "split" }
func (splitTraitRule) LowerTrait(*Trait, LoweringContext) (LoweringResult, error) {
	return LoweringResult{Traits: []Trait{named("web-a", "web-a"), named("web-b", "web-b")}}, nil
}

func authoredTrait(typ string) Trait { return Trait{Type: typ, Properties: map[string]any{}} }

const authoredCollision = `name collision: HorizontalPodAutoscaler.autoscaling "default/web-hpa" is named by `

// A collision names a trait by the type and the place the author wrote it in,
// also when a rule lowered it (go-kure/launcher#2187).
func TestNameCollision_NamesTheTraitAsWritten(t *testing.T) {
	const tail = ` (role "hpa", its default); give one of them another name`
	for _, tc := range []struct {
		name          string
		added         []Trait
		component     string
		traits        []Trait
		first, second string
		firstTrait    string
		secondTrait   string
		prefix        string
	}{
		{
			name:      "a lowered trait beside a written one",
			component: "a",
			traits:    []Trait{named("web-hpa", "web-first"), authoredTrait("one")},
			first:     `component "web" traits[0] "named"`, second: `component "web" traits[1] "one"`,
			firstTrait: "named", secondTrait: "one",
			prefix: `component "web" trait "one": `,
		},
		{
			name:      "a written trait after one that lowers to two",
			component: "a",
			traits:    []Trait{authoredTrait("split"), named("web-hpa", "web-first"), named("web-hpa", "web-second")},
			first:     `component "web" traits[1] "named"`, second: `component "web" traits[2] "named"`,
			firstTrait: "named", secondTrait: "named",
		},
		{
			name:      "lowered through two rules",
			component: "a",
			traits:    []Trait{named("web-hpa", "web-first"), authoredTrait("hop")},
			first:     `component "web" traits[0] "named"`, second: `component "web" traits[1] "hop"`,
			firstTrait: "named", secondTrait: "hop",
			prefix: `component "web" trait "hop": `,
		},
		{
			name:       "two outputs of one type",
			component:  "a",
			traits:     []Trait{authoredTrait("two")},
			first:      `component "web" traits[0] "two", output 1 of its lowering`,
			second:     `component "web" traits[0] "two", output 2 of its lowering`,
			firstTrait: "two", secondTrait: "two",
			prefix: `component "web" trait "two": `,
		},
		{
			name:       "two outputs of two types",
			component:  "a",
			traits:     []Trait{authoredTrait("both")},
			first:      `component "web" traits[0] "both", output 1 of its lowering`,
			second:     `component "web" traits[0] "both", output 2 of its lowering`,
			firstTrait: "both", secondTrait: "both",
			prefix: `component "web" trait "both": `,
		},
		{
			// The rule's own trait is lowered: it keeps the type it was applied as.
			name:      "a trait a component rule added and a trait rule lowered",
			added:     []Trait{authoredTrait("one")},
			component: "solo",
			traits:    []Trait{named("web-hpa", "web-first")},
			first:     `component "web" traits[0] "named" after lowering`, second: `component "web" traits[0] "named"`,
			firstTrait: "named", secondTrait: "named",
			prefix: `component "web" trait "named": `,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := siblingDoc(Component{Name: "web", Type: tc.component, Properties: map[string]any{}, Traits: tc.traits})
			tr := authoredTransformer(tc.added...)
			want := authoredCollision + tc.first + ` (role "hpa", its default) and by ` + tc.second + tail
			// Twice from one parsed document: lowering writes nothing into it.
			for run := 1; run <= 2; run++ {
				_, _, err := tr.TransformWithPolicy(doc, TransformContext{Namespace: "default"})
				if err == nil || !strings.Contains(err.Error(), tc.prefix+want) {
					t.Fatalf("run %d: err = %v\nwant one containing %q", run, err, tc.prefix+want)
				}
				var collision *NameCollisionError
				if !errors.As(err, &collision) {
					t.Fatalf("run %d: %v is no *NameCollisionError", run, err)
				}
				if collision.First.Trait != tc.firstTrait || collision.Second.Trait != tc.secondTrait {
					t.Errorf("run %d: traits = %q and %q, want %q and %q", run, collision.First.Trait, collision.Second.Trait, tc.firstTrait, tc.secondTrait)
				}
			}
			for i, trait := range doc.Spec.Components[0].Traits {
				if trait.written != nil {
					t.Errorf("the caller's traits[%d] was written to", i)
				}
			}
		})
	}
}

// A component rule's changed copy of a written trait is the rule's trait: it is
// not named as written.
func TestNameCollision_ARuleCopyOfAWrittenTraitIsTheRules(t *testing.T) {
	tr := authoredTransformer()
	tr.RegisterComponentLowering(emitRule{"copy", func(c *Component) []Component {
		changed := c.Traits[0]
		changed.Properties = map[string]any{"object": "web-hpa", "sub": "web-copy"}
		return []Component{{Name: c.Name, Type: "a", Properties: map[string]any{}, Traits: []Trait{changed, c.Traits[0]}}}
	}})
	doc := siblingDoc(Component{Name: "web", Type: "copy", Properties: map[string]any{}, Traits: []Trait{named("web-hpa", "web-first")}})
	_, _, err := tr.TransformWithPolicy(doc, TransformContext{Namespace: "default"})
	want := authoredCollision + `component "web" traits[0] "named" after lowering (role "hpa", its default) and by component "web" traits[0] "named" (role "hpa", its default)`
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("err = %v\nwant one containing %q", err, want)
	}
}

// A written trait a component rule forwarded to a sibling group member is named
// by its written type, also when it is written by its identity.
func TestNameCollision_AForwardedTraitByIdentity(t *testing.T) {
	tr := namingGroupTransformer(nil, nil)
	if err := tr.DeclareTraitTypes(map[string]TypeID{"two": mustID(t, "two.acme.example@v1")}); err != nil {
		t.Fatalf("DeclareTraitTypes: %v", err)
	}
	doc := siblingDoc(Component{Name: "web", Type: "pair", Traits: []Trait{authoredTrait("two.acme.example@v1")}})
	_, _, err := tr.TransformWithPolicy(doc, TransformContext{Namespace: "default"})
	want := authoredCollision + `component "web" member "a" traits[0] "two", output 1 of its lowering (role "hpa", its default) and by ` +
		`component "web" member "a" traits[0] "two", output 2 of its lowering (role "hpa", its default)`
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("err = %v\nwant one containing %q", err, want)
	}
}

// A trait that decorates sub-applications and collides there is named as
// written in the prefix too.
func TestNameCollision_ADecoratorIsNamedAsWritten(t *testing.T) {
	tr := authoredTransformer()
	tr.RegisterTrait("late", lateDecorTrait{})
	tr.RegisterTraitLowering(renameTraitRule{"wrap", "late", []string{"web-late"}})
	doc := siblingDoc(Component{Name: "web", Type: "a", Properties: map[string]any{}, Traits: []Trait{
		authoredTrait("wrap"), named("", "web-sub"),
	}})
	_, _, err := tr.TransformWithPolicy(doc, TransformContext{Namespace: "default"})
	const prefix = `component "web" trait "wrap" on sub-application "web-sub": name collision: `
	if err == nil || !strings.Contains(err.Error(), prefix) {
		t.Fatalf("err = %v\nwant one containing %q", err, prefix)
	}
}

// lateDecorTrait names nothing on its component's application and, on each
// sub-application it decorates, one object under two names' one default.
type lateDecorTrait struct{}

func (lateDecorTrait) CanHandle(t string) bool        { return t == "late" }
func (lateDecorTrait) DecoratesSubApplications() bool { return true }
func (lateDecorTrait) Apply(trait *Trait, app *stack.Application, _ *stack.Bundle) error {
	if app.Name != "web-sub" {
		return nil
	}
	for _, def := range []string{"web-one", "web-two"} {
		spec := hpaSpec(def)
		spec.Property, spec.Authored = "name", "web-hpa"
		if _, err := trait.ResolveName(spec); err != nil {
			return err
		}
	}
	return nil
}
