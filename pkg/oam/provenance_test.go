package oam

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"

	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"

	"github.com/go-kure/kure/pkg/stack"
)

var updateProvenance = flag.Bool("update", false, "rewrite the provenance golden files")

// provCapture is a component and trait handler pair that keeps the final
// properties each one was handed, keyed for the completeness test.
type provCapture struct {
	components map[string]map[string]any
	// traits keeps every call, in order: members of a same-name group and repeated
	// traits of a type reach the handler under one key.
	traits map[string][]map[string]any
}

func newProvCapture() *provCapture {
	return &provCapture{components: map[string]map[string]any{}, traits: map[string][]map[string]any{}}
}

type provComponentHandler struct {
	typ string
	c   *provCapture
}

func (h provComponentHandler) CanHandle(t string) bool { return t == h.typ }
func (h provComponentHandler) ToApplicationConfig(c *Component, _ string) (stack.ApplicationConfig, error) {
	h.c.components[c.Name+"/"+c.Type] = c.Properties
	return &provRetained{Props: c.Properties}, nil
}

// provRetained is the config the handlers return: it keeps the properties the
// component and its traits ended with, so a cluster comparison sees them.
type provRetained struct {
	Props  map[string]any
	Traits []map[string]any
}

func (*provRetained) Generate(*stack.Application) ([]*client.Object, error) { return nil, nil }

// provStoreHandler takes "class" from the "store" capability, as a top-level fill.
type provStoreHandler struct {
	provComponentHandler
}

func (provStoreHandler) CapabilityDefaults() (string, []string) { return "store", []string{"class"} }
func (provStoreHandler) PropertySchema() map[string]PropertySchema {
	return map[string]PropertySchema{"size": {Type: PropertyTypeString}, "class": {}}
}

type provTraitHandler struct {
	typ string
	c   *provCapture
}

func (h provTraitHandler) CanHandle(t string) bool { return t == h.typ }
func (h provTraitHandler) Apply(tr *Trait, app *stack.Application, _ *stack.Bundle) error {
	key := app.Name + "/" + tr.Type
	h.c.traits[key] = append(h.c.traits[key], tr.Properties)
	if cfg, ok := app.Config.(*provRetained); ok {
		cfg.Traits = append(cfg.Traits, tr.Properties)
	}
	return nil
}

func provTransformer(c *provCapture) *Transformer {
	return NewTransformer(
		map[string]ComponentHandler{
			"web":   provComponentHandler{typ: "web", c: c},
			"store": provStoreHandler{provComponentHandler{typ: "store", c: c}},
		},
		map[string]TraitHandler{
			"endpoint": provTraitHandler{typ: "endpoint", c: c},
			"publish":  provTraitHandler{typ: "publish", c: c},
		})
}

func provApp(components ...Component) *Application {
	app := makeApp("myapp", components...)
	app.APIVersion = SupportedAPIVersion
	app.Kind = terminalDocumentKind
	return app
}

type provScenario struct {
	name string
	app  func() *Application
	caps map[string]CapabilityBinding
}

func rend(m map[string]any) CapabilityBinding { return CapabilityBinding{Rendering: m} }

func provScenarios() []provScenario {
	return []provScenario{
		{name: "01-authored-only", app: func() *Application {
			return provApp(Component{Name: "web", Type: "web",
				Properties: map[string]any{"image": "nginx", "env": map[string]any{"A": "1"}},
				Traits:     []Trait{{Type: "publish", Properties: map[string]any{"port": 80}}}})
		}},
		{name: "02-nested-override", app: func() *Application {
			return provApp(Component{Name: "web", Type: "web", Properties: map[string]any{},
				Traits: []Trait{{Type: "endpoint", Properties: map[string]any{"tls": map[string]any{"enabled": false}}}}})
		}, caps: map[string]CapabilityBinding{
			"endpoint": rend(map[string]any{"tls": map[string]any{"enabled": true, "issuer": "letsencrypt"}}),
		}},
		{name: "03-null-over-rendered", app: func() *Application {
			return provApp(Component{Name: "web", Type: "web", Properties: map[string]any{},
				Traits: []Trait{{Type: "endpoint", Properties: map[string]any{"host": nil, "path": "/"}}}})
		}, caps: map[string]CapabilityBinding{
			"endpoint": rend(map[string]any{"host": "example.com"}),
		}},
		{name: "04-list-replaces-list", app: func() *Application {
			return provApp(Component{Name: "web", Type: "web", Properties: map[string]any{},
				Traits: []Trait{{Type: "publish", Properties: map[string]any{"ports": []any{8080}}}}})
		}, caps: map[string]CapabilityBinding{
			"publish": rend(map[string]any{"ports": []any{80, 443}}),
		}},
		{name: "05-scoped-and-bare-key", app: func() *Application {
			return provApp(
				Component{Name: "internal", Type: "web", Properties: map[string]any{},
					Traits: []Trait{{Type: "endpoint", Properties: map[string]any{"scope": "internal"}}}},
				Component{Name: "external", Type: "web", Properties: map[string]any{},
					Traits: []Trait{{Type: "endpoint", Properties: map[string]any{"scope": "external"}}}})
		}, caps: map[string]CapabilityBinding{
			"endpoint.internal": rend(map[string]any{"class": "internal-nginx"}),
			"endpoint":          rend(map[string]any{"class": "public-nginx"}),
		}},
		{name: "06-empty-rendering-and-no-binding", app: func() *Application {
			return provApp(Component{Name: "web", Type: "web", Properties: map[string]any{},
				Traits: []Trait{
					{Type: "publish", Properties: map[string]any{"port": 80, "opts": map[string]any{"a": 1}}},
					{Type: "endpoint", Properties: map[string]any{"host": "h"}},
				}})
		}, caps: map[string]CapabilityBinding{"publish": rend(map[string]any{})}},
		{name: "07-component-top-level-fill", app: func() *Application {
			return provApp(
				Component{Name: "filled", Type: "store", Properties: map[string]any{"size": "1Gi"}},
				Component{Name: "kept", Type: "store", Properties: map[string]any{"size": "2Gi", "class": "mine"}},
				Component{Name: "nulled", Type: "store", Properties: map[string]any{"class": nil}})
		}, caps: map[string]CapabilityBinding{
			"store": rend(map[string]any{"class": "platform", "extra": "never-copied"}),
		}},
		{name: "13-untouched-rendering-key-and-empty-object", app: func() *Application {
			return provApp(Component{Name: "web", Type: "web", Properties: map[string]any{},
				Traits: []Trait{{Type: "endpoint", Properties: map[string]any{
					"options": map[string]any{"enabled": true},
					"labels":  map[string]any{},
				}}}})
		}, caps: map[string]CapabilityBinding{
			"endpoint": rend(map[string]any{
				"class":   "nginx",
				"options": map[string]any{},
				"labels":  map[string]any{},
				"empty":   []any{},
			}),
		}},
		{name: "13a-no-fill-hook", app: func() *Application {
			return provApp(
				Component{Name: "plain", Type: "web", Properties: map[string]any{"image": "nginx", "env": map[string]any{"A": "1"}}},
				Component{Name: "unmatched", Type: "store", Properties: map[string]any{"size": "1Gi"}})
		}, caps: map[string]CapabilityBinding{"other": rend(map[string]any{"x": 1})}},
	}
}

func runProvenance(t *testing.T, s provScenario) (*Provenance, *provCapture) {
	t.Helper()
	c := newProvCapture()
	_, _, prov, err := provTransformer(c).TransformWithProvenance(s.app(), TransformContext{Capabilities: s.caps})
	if err != nil {
		t.Fatalf("%s: TransformWithProvenance: %v", s.name, err)
	}
	return prov, c
}

func marshalProvenance(t *testing.T, p *Provenance) []byte {
	t.Helper()
	b, err := yaml.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return b
}

// TestProvenance_Golden compares each scenario's report with its golden file.
func TestProvenance_Golden(t *testing.T) {
	seen := map[string]string{}
	for _, s := range provenanceGoldenScenarios() {
		t.Run(s.name, func(t *testing.T) {
			prov, _ := runProvenance(t, s)
			got := marshalProvenance(t, prov)
			path := filepath.Join("testdata", "provenance", s.name+".yaml")
			if *updateProvenance {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, got, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read golden (run with -update to write it): %v", err)
			}
			if string(got) != string(want) {
				t.Errorf("report differs from %s\n--- got ---\n%s\n--- want ---\n%s", path, got, want)
			}
			// Negative control: no two scenarios share a report.
			if other, dup := seen[string(got)]; dup {
				t.Errorf("scenario %s reports exactly what %s does", s.name, other)
			}
			seen[string(got)] = s.name
		})
	}
}

func provenanceGoldenScenarios() []provScenario { return provScenarios() }

func entriesFor(p *Provenance, component, member, trait string) map[string]Source {
	out := map[string]Source{}
	for _, e := range p.Entries {
		if e.Component == component && e.Member == member && e.Trait == trait {
			out[e.Path] = e.Source
		}
	}
	return out
}

// TestProvenance_SynthesizedComponentSkipsFill: a component a checked rule
// synthesized takes no capability fill, so the report holds none for it (test 11).
func TestProvenance_SynthesizedComponentSkipsFill(t *testing.T) {
	c := newProvCapture()
	tr := provTransformer(c)
	tr.RegisterComponentLowering(storeLoweringRule{props: map[string]any{"size": "1Gi"}})
	app := provApp(Component{Name: "data", Type: "store-rule", Properties: map[string]any{}})
	caps := map[string]CapabilityBinding{"store": rend(map[string]any{"class": "platform"})}
	_, _, prov, err := tr.TransformWithProvenance(app, TransformContext{Capabilities: caps})
	if err != nil {
		t.Fatalf("TransformWithProvenance: %v", err)
	}
	for _, e := range prov.Entries {
		if e.Source.Kind == SourceCapability {
			t.Errorf("synthesized component carries a capability entry: %+v", e)
		}
	}
	if _, filled := c.components["data/store"]["class"]; filled {
		t.Errorf("the synthesized component was filled: %v", c.components["data/store"])
	}
}

// TestProvenance_SiblingGroup: two members of one same-name group, each holding the
// authored trait the rule forwarded to it, report that trait at index 0 under their
// own Member (test 12). A trait the rule hard-codes is sealed and is not reported by
// this change.
func TestProvenance_SiblingGroup(t *testing.T) {
	c := newProvCapture()
	tr := provTransformer(c)
	tr.RegisterComponentLowering(emitRule{"pair", func(c *Component) []Component {
		return []Component{
			{Name: c.Name, Type: "web", Properties: map[string]any{"image": "a"}, Traits: c.Traits},
			{Name: c.Name, Type: "store", Properties: map[string]any{"size": "1Gi"}, Traits: c.Traits},
		}
	}})
	caps := map[string]CapabilityBinding{"publish": rend(map[string]any{"proto": "tcp"})}
	app := siblingDoc(Component{Name: "grp", Type: "pair",
		Traits: []Trait{{Type: "publish", Properties: map[string]any{"port": 80}}}})
	_, _, prov, err := tr.TransformWithProvenance(app, TransformContext{Capabilities: caps})
	if err != nil {
		t.Fatalf("TransformWithProvenance: %v", err)
	}
	checkComplete(t, prov, c, provExpect{
		groups: map[string]bool{"grp": true},
		traits: map[string][]provOwner{"grp/publish": {{member: "web"}, {member: "store"}}},
	})
	for _, member := range []string{"web", "store"} {
		got := entriesFor(prov, "grp", member, "publish")
		if len(got) != 2 || got["port"].Kind != SourceAuthored || got["proto"] != (Source{Kind: SourceCapability, Ref: "publish"}) {
			t.Errorf("member %s trait entries = %+v, want port authored and proto capability", member, got)
		}
		for _, e := range prov.Entries {
			if e.Trait == "publish" && e.Member == member && e.TraitIndex != 0 {
				t.Errorf("member %s: trait index %d, want 0", member, e.TraitIndex)
			}
		}
	}
	if got := entriesFor(prov, "grp", "", "publish"); len(got) != 0 {
		t.Errorf("group trait entries under an empty Member: %+v", got)
	}
}

// provEqualityFixtures are the apps test 14 compares: every scenario, a nested
// filler, a component rule and a same-name sibling group. Each handler keeps the
// final properties of its component and traits in the config it returns
// (provRetained), so a cluster comparison sees any effective value that differs.
func provEqualityFixtures() []struct {
	name string
	tr   func(*provCapture) *Transformer
	app  func() *Application
	caps map[string]CapabilityBinding
} {
	type fixture = struct {
		name string
		tr   func(*provCapture) *Transformer
		app  func() *Application
		caps map[string]CapabilityBinding
	}
	var out []fixture
	for _, s := range provScenarios() {
		out = append(out, fixture{s.name, provTransformer, s.app, s.caps})
	}
	out = append(out,
		fixture{"nested-filler", provMixedTransformer,
			func() *Application {
				return provApp(Component{Name: "m", Type: "mixed", Properties: map[string]any{"size": "1Gi"}})
			},
			map[string]CapabilityBinding{
				"store": rend(map[string]any{"class": map[string]any{"name": "platform", "kind": "Default"}}),
				"vol":   rend(map[string]any{"storageClassName": "ssd"}),
			}},
		fixture{"component-rule", func(c *provCapture) *Transformer {
			tr := provTransformer(c)
			tr.RegisterComponentLowering(storeLoweringRule{props: map[string]any{"size": "1Gi"}})
			return tr
		}, func() *Application {
			return provApp(Component{Name: "data", Type: "store-rule", Properties: map[string]any{},
				Traits: []Trait{{Type: "publish", Properties: map[string]any{"port": 80}}}})
		}, map[string]CapabilityBinding{"publish": rend(map[string]any{"proto": "tcp"})}},
		fixture{"sibling-group", func(c *provCapture) *Transformer {
			tr := provTransformer(c)
			tr.RegisterComponentLowering(emitRule{"pair", func(c *Component) []Component {
				return []Component{
					{Name: c.Name, Type: "web", Properties: map[string]any{"image": "a"}, Traits: c.Traits},
					{Name: c.Name, Type: "store", Properties: map[string]any{"size": "1Gi"}, Traits: c.Traits},
				}
			}})
			return tr
		}, func() *Application {
			return siblingDoc(Component{Name: "grp", Type: "pair",
				Traits: []Trait{{Type: "publish", Properties: map[string]any{"port": 80}}}})
		}, map[string]CapabilityBinding{"publish": rend(map[string]any{"proto": "tcp"})}},
	)
	return out
}

// TestProvenance_OutputEquality: TransformWithProvenance returns the cluster and
// PolicyResult TransformWithPolicy does (test 14), on fixtures whose handlers keep
// the effective properties in the cluster they build.
func TestProvenance_OutputEquality(t *testing.T) {
	for _, f := range provEqualityFixtures() {
		t.Run(f.name, func(t *testing.T) {
			wantCluster, wantResult, err := f.tr(newProvCapture()).TransformWithPolicy(f.app(), TransformContext{Capabilities: f.caps})
			if err != nil {
				t.Fatalf("TransformWithPolicy: %v", err)
			}
			gotCluster, gotResult, prov, err := f.tr(newProvCapture()).TransformWithProvenance(f.app(), TransformContext{Capabilities: f.caps})
			if err != nil {
				t.Fatalf("TransformWithProvenance: %v", err)
			}
			if len(prov.Entries) == 0 {
				t.Fatal("empty report: the comparison would not exercise the recorder")
			}
			if !reflect.DeepEqual(wantResult, gotResult) {
				t.Errorf("PolicyResult differs:\n got %+v\nwant %+v", gotResult, wantResult)
			}
			if !reflect.DeepEqual(wantCluster, gotCluster) {
				t.Errorf("cluster differs from TransformWithPolicy's")
			}
		})
	}
}

// TestProvenance_OutputEqualityDetectsDifference is the control for the test above:
// the same comparison does fail when an effective property differs.
func TestProvenance_OutputEqualityDetectsDifference(t *testing.T) {
	run := func(image string) *stack.Cluster {
		app := provApp(Component{Name: "web", Type: "web", Properties: map[string]any{"image": image}})
		cluster, _, err := provTransformer(newProvCapture()).TransformWithPolicy(app, TransformContext{})
		if err != nil {
			t.Fatal(err)
		}
		return cluster
	}
	if reflect.DeepEqual(run("a"), run("b")) {
		t.Fatal("clusters built from different properties compare equal: the equality test cannot see a difference")
	}
}

// transformWithPolicyAllocs is testing.AllocsPerRun of TransformWithPolicy on
// provAllocApp, measured on origin/main before this change (test 15), plus the one
// map the transform keeps for the pod check (podLayers), which this test binary
// registers through the built-in traits its external tests link, less the two
// that resolving a component label key cost, plus the one slice the transform
// keeps for PolicyResult.Classes (go-kure/launcher#2074), plus one net
// allocation for part selection (go-kure/launcher#2075).
const transformWithPolicyAllocs = 81

func provAllocApp() *Application {
	return provApp(Component{Name: "web", Type: "web", Properties: map[string]any{"image": "nginx"},
		Traits: []Trait{{Type: "endpoint", Properties: map[string]any{"tls": map[string]any{"enabled": false}}}}})
}

// TestProvenance_ZeroCostOff: the plain path allocates what it did before the
// recorder existed (test 15). The handlers are ones that exist on origin/main, so
// this same test body measured the baseline there. The race detector changes
// allocation counts, so the exact count is checked only in a build without it.
func TestProvenance_ZeroCostOff(t *testing.T) {
	if raceEnabled {
		t.Skip("allocation counts differ under the race detector")
	}
	caps := map[string]CapabilityBinding{"endpoint": rend(map[string]any{"tls": map[string]any{"enabled": true, "issuer": "x"}})}
	tr := NewTransformer(
		map[string]ComponentHandler{"web": &pipelineComponentHandler{typ: "web"}},
		map[string]TraitHandler{"endpoint": &stubTraitHandler{typ: "endpoint"}})
	app := provAllocApp()
	ctx := TransformContext{Capabilities: caps}
	got := testing.AllocsPerRun(50, func() {
		if _, _, err := tr.TransformWithPolicy(app, ctx); err != nil {
			t.Fatal(err)
		}
	})
	if got != transformWithPolicyAllocs {
		t.Errorf("TransformWithPolicy allocates %v per run, the baseline on origin/main is %v", got, float64(transformWithPolicyAllocs))
	}
}

// TestProvenance_Deterministic: the same call twice reports the same bytes (test 16).
func TestProvenance_Deterministic(t *testing.T) {
	for _, s := range provScenarios() {
		t.Run(s.name, func(t *testing.T) {
			first, _ := runProvenance(t, s)
			want := marshalProvenance(t, first)
			for range 10 {
				again, _ := runProvenance(t, s)
				if got := marshalProvenance(t, again); string(got) != string(want) {
					t.Fatalf("reports differ between runs:\n%s\n---\n%s", want, got)
				}
			}
		})
	}
}

// TestProvenance_NoMutation: the Application and the profile are as they were (test 17).
func TestProvenance_NoMutation(t *testing.T) {
	for _, s := range provScenarios() {
		t.Run(s.name, func(t *testing.T) {
			app := s.app()
			snapshot := func() string {
				a, err := yaml.Marshal(app.Spec)
				if err != nil {
					t.Fatal(err)
				}
				b, err := yaml.Marshal(s.caps)
				if err != nil {
					t.Fatal(err)
				}
				return string(a) + "\n--\n" + string(b)
			}
			before := snapshot()
			if _, _, _, err := provTransformer(newProvCapture()).TransformWithProvenance(app, TransformContext{Capabilities: s.caps}); err != nil {
				t.Fatal(err)
			}
			if after := snapshot(); after != before {
				t.Errorf("input changed:\n%s\n---\n%s", before, after)
			}
		})
	}
}

// TestProvenance_MergeRuleCoupling feeds the merge rule's cases through
// mergeRenderedProperties with a recorder and checks each leaf's kind against the
// origin of the merged value (test 18). A change to the merge that the recorder
// does not follow breaks this.
func TestProvenance_MergeRuleCoupling(t *testing.T) {
	cases := map[string]struct{ rendered, authored map[string]any }{
		"scalar override":        {map[string]any{"a": 1, "b": 2}, map[string]any{"a": 9}},
		"null over rendered":     {map[string]any{"a": 1}, map[string]any{"a": nil}},
		"null under absent key":  {map[string]any{"a": 1}, map[string]any{"b": nil}},
		"nested override":        {map[string]any{"o": map[string]any{"x": 1, "y": 2}}, map[string]any{"o": map[string]any{"x": 9}}},
		"list replaces list":     {map[string]any{"l": []any{1, 2, 3}}, map[string]any{"l": []any{9}}},
		"object over scalar":     {map[string]any{"o": 1}, map[string]any{"o": map[string]any{"x": 1}}},
		"scalar over object":     {map[string]any{"o": map[string]any{"x": 1}}, map[string]any{"o": 7}},
		"empty object expansion": {map[string]any{"o": map[string]any{}}, map[string]any{"o": map[string]any{"e": true}}},
		"empty over empty":       {map[string]any{"o": map[string]any{}}, map[string]any{"o": map[string]any{}}},
		"empty over full":        {map[string]any{"o": map[string]any{"x": 1}}, map[string]any{"o": map[string]any{}}},
		"dotted key":             {map[string]any{"a.b": 1, "c": map[string]any{"d[0]": 2}}, map[string]any{"c": map[string]any{"d[0]": 3}}},
		"untouched rendering":    {map[string]any{"a": 1, "z": map[string]any{"q": []any{1, map[string]any{"r": 2}}}}, map[string]any{"a": 2}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			rendLeaves := leafValues(copyRendering(tc.rendered))
			authLeaves := leafValues(tc.authored)
			o := &ownerRecorder{entries: map[string]Source{}}
			o.bind("k", nil)
			rendered := copyRendering(tc.rendered)
			o.seedCapability(rendered)
			merged := mergeRenderedProperties(rendered, tc.authored, o, "")
			mergedLeaves := leafValues(merged)
			if got, want := sortedKeys(o.entries), sortedKeys(mergedLeaves); !slices.Equal(got, want) {
				t.Fatalf("reported paths %v, merged leaf paths %v", got, want)
			}
			for p, src := range o.entries {
				switch src.Kind {
				case SourceAuthored:
					if v, ok := authLeaves[p]; !ok || !reflect.DeepEqual(v, mergedLeaves[p]) {
						t.Errorf("%s reported authored, but the merged value %v is not the authored one %v", p, mergedLeaves[p], authLeaves[p])
					}
				case SourceCapability:
					if v, ok := rendLeaves[p]; !ok || !reflect.DeepEqual(v, mergedLeaves[p]) {
						t.Errorf("%s reported capability, but the merged value %v is not the rendered one %v", p, mergedLeaves[p], rendLeaves[p])
					}
					if src.Ref != "k" {
						t.Errorf("%s: Ref = %q, want k", p, src.Ref)
					}
				default:
					t.Errorf("%s: kind %q", p, src.Kind)
				}
			}
		})
	}
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// TestProvenance_Completeness: for every component and trait, the reported paths
// are exactly the non-null leaf paths of the properties it ended with (test 19).
// It runs over every fixture app: the scenarios, the sibling group and the
// lowering-rule outputs. The fixtures keep a Trait Kind unique within a same-name
// group, so a trait is told apart by its component name and Kind alone.
func TestProvenance_Completeness(t *testing.T) {
	for _, s := range provScenarios() {
		t.Run(s.name, func(t *testing.T) {
			prov, c := runProvenance(t, s)
			checkComplete(t, prov, c, authoredExpect(s.app()))
		})
	}
}

// provOwner is the part of a trait's identity the handler cannot see: the member of
// a same-name group it belongs to and its index among its component's (or member's)
// traits.
type provOwner struct {
	member string
	index  int
}

// provExpect declares, independently of the report, which owners the handlers were
// reached for: the component names that form same-name groups, and for each
// "component/trait type" the owner of each handler call, in call order.
type provExpect struct {
	groups map[string]bool
	traits map[string][]provOwner
}

// authoredExpect derives the expectation from an app whose components and traits
// are all authored: no group, each trait at its position.
func authoredExpect(app *Application) provExpect {
	exp := provExpect{traits: map[string][]provOwner{}}
	for _, comp := range app.Spec.Components {
		for i, tr := range comp.Traits {
			key := comp.Name + "/" + tr.Type
			exp.traits[key] = append(exp.traits[key], provOwner{index: i})
		}
	}
	return exp
}

// checkComplete holds prov to the final properties c captured and to the owners exp
// declares.
func checkComplete(t *testing.T, prov *Provenance, c *provCapture, exp provExpect) {
	t.Helper()
	if len(c.components) == 0 {
		t.Fatal("no component reached its handler: the check would pass vacuously")
	}
	for _, p := range completenessProblems(prov, c, exp) {
		t.Error(p)
	}
}

// completenessProblems lists every way prov differs from what c captured and exp
// declares, in both directions, keyed by the full owner identity.
func completenessProblems(prov *Provenance, c *provCapture, exp provExpect) []string {
	var problems []string
	for key, props := range c.components {
		name, typ := splitKey(key)
		member := ""
		if exp.groups[name] {
			member = typ
		}
		got := sortedKeys(entriesFor(prov, name, member, ""))
		want := sortedKeys(leafValues(props))
		if !slices.Equal(got, want) {
			problems = append(problems, fmt.Sprintf("component %s: reported %v, final leaves %v", key, got, want))
		}
	}
	// Every reported component entry belongs to a component a handler received.
	handled := map[string]bool{}
	for key := range c.components {
		name, typ := splitKey(key)
		if exp.groups[name] {
			handled[name+"/"+typ] = true
		} else {
			handled[name+"/"] = true
		}
	}
	for _, e := range prov.Entries {
		if e.Trait == "" && !handled[e.Component+"/"+e.Member] {
			problems = append(problems, fmt.Sprintf("component entry %s (member %q) has no handler call", e.Component, e.Member))
			break
		}
	}
	// Traits: expected side is each handler call's leaf set at its declared owner,
	// reported side is the report's leaf set per full owner identity.
	reported := map[string]map[provOwner]string{}
	paths := map[propOwner][]string{}
	for _, e := range prov.Entries {
		if e.Trait != "" {
			o := propOwner{component: e.Component, member: e.Member, trait: e.Trait, index: e.TraitIndex}
			paths[o] = append(paths[o], e.Path)
		}
	}
	for o, ps := range paths {
		slices.Sort(ps)
		key := o.component + "/" + o.trait
		if reported[key] == nil {
			reported[key] = map[provOwner]string{}
		}
		reported[key][provOwner{o.member, o.index}] = strings.Join(ps, ",")
	}
	keys := map[string]bool{}
	for key := range reported {
		keys[key] = true
	}
	for key := range c.traits {
		keys[key] = true
	}
	for key := range exp.traits {
		keys[key] = true
	}
	for _, key := range sortedKeys(keys) {
		calls, owners := c.traits[key], exp.traits[key]
		if len(calls) != len(owners) {
			problems = append(problems, fmt.Sprintf("trait %s: %d handler calls, %d declared owners", key, len(calls), len(owners)))
			continue
		}
		want := map[provOwner]string{}
		for i, props := range calls {
			want[owners[i]] = strings.Join(sortedKeys(leafValues(props)), ",")
		}
		if !reflect.DeepEqual(want, reported[key]) {
			problems = append(problems, fmt.Sprintf("trait %s: reported %v, expected %v", key, reported[key], want))
		}
	}
	return problems
}

// TestProvenance_CompletenessDetectsMovedOwner is the control for checkComplete: a
// report whose trait group moved to an invented index, or an invented member, fails
// it though the leaf sets are the same.
func TestProvenance_CompletenessDetectsMovedOwner(t *testing.T) {
	s := provScenarios()[0]
	prov, c := runProvenance(t, s)
	exp := authoredExpect(s.app())
	if p := completenessProblems(prov, c, exp); len(p) != 0 {
		t.Fatalf("the unmodified report already fails: %v", p)
	}
	for name, mutate := range map[string]func(*PropertySource){
		"moved index":     func(e *PropertySource) { e.TraitIndex = 99 },
		"invented member": func(e *PropertySource) { e.Member = "ghost" },
	} {
		t.Run(name, func(t *testing.T) {
			moved := &Provenance{Application: prov.Application}
			changed := false
			for _, e := range prov.Entries {
				if e.Trait == "publish" {
					mutate(&e)
					changed = true
				}
				moved.Entries = append(moved.Entries, e)
			}
			if !changed {
				t.Fatal("the scenario has no publish trait to move")
			}
			if len(completenessProblems(moved, c, exp)) == 0 {
				t.Errorf("checkComplete accepts a trait group moved by %s", name)
			}
		})
	}
}

func splitKey(k string) (string, string) {
	for i := range k {
		if k[i] == '/' {
			return k[:i], k[i+1:]
		}
	}
	return k, ""
}

// provDocRule claims the kind "ProvDoc" and builds a terminal document whose one
// component is a "store" with the property size.
type provDocRule struct{}

func (provDocRule) Kind() string { return "ProvDoc" }
func (provDocRule) LowerDocument(doc *Application, _ LoweringContext) (LoweringResult, error) {
	return LoweringResult{Documents: []Application{{
		APIVersion: SupportedAPIVersion,
		Kind:       terminalDocumentKind,
		Metadata:   Metadata{Name: doc.Metadata.Name, Namespace: doc.Metadata.Namespace},
		Spec: ApplicationSpec{Components: []Component{
			{Name: doc.Spec.Components[0].Name, Type: "store", Properties: map[string]any{"size": "1Gi"}},
		}},
	}}}, nil
}

// fnTraitRule is a TraitLoweringRule whose output is fn's.
type fnTraitRule struct {
	typ string
	fn  func(*Trait) []Trait
}

func (r fnTraitRule) TraitType() string { return r.typ }
func (r fnTraitRule) LowerTrait(t *Trait, _ LoweringContext) (LoweringResult, error) {
	return LoweringResult{Traits: r.fn(t)}, nil
}

// compTraitRule is a TraitLoweringRule that emits components, as fn builds them.
type compTraitRule struct {
	typ string
	fn  func(*Trait) []Component
}

func (r compTraitRule) TraitType() string { return r.typ }
func (r compTraitRule) LowerTrait(t *Trait, _ LoweringContext) (LoweringResult, error) {
	return LoweringResult{Components: r.fn(t)}, nil
}

// TestSealNestedTraits_DropsInheritedRuleInput: a trait a rule nests in a component
// it emits is not attributed against the input of the rule that emitted the trait it
// was copied from.
func TestSealNestedTraits_DropsInheritedRuleInput(t *testing.T) {
	stale := newRuleInput(map[string]any{"port": 80}, map[string]Source{"port": {Kind: SourceAuthored}})
	comp := Component{Name: "web", Type: "web", Properties: map[string]any{},
		Traits: []Trait{{Type: "publish", Properties: map[string]any{"port": 80}, ruleInput: stale}}}
	tr := provTransformer(newProvCapture())
	if err := tr.sealNestedTraits(&comp, Origin{}, false, func(*Trait) bool { return false }); err != nil {
		t.Fatalf("sealNestedTraits: %v", err)
	}
	if comp.Traits[0].ruleInput != nil {
		t.Error("a sealed nested trait kept the input of the rule that emitted its original")
	}
	forwarded := Component{Name: "web", Type: "web", Properties: map[string]any{},
		Traits: []Trait{{Type: "publish", Properties: map[string]any{"port": 80}, ruleInput: stale}}}
	if err := tr.sealNestedTraits(&forwarded, Origin{}, false, func(*Trait) bool { return true }); err != nil {
		t.Fatalf("sealNestedTraits: %v", err)
	}
	if forwarded.Traits[0].ruleInput != stale {
		t.Error("a forwarded trait lost its input")
	}
}

// TestProvenance_LoweredElements: what a lowering rule emits is reported as copied
// (a value its input held at the same path) or rendered (any other), with the rule's
// identity as Ref; a capability fill on an emitted component no rule synthesized
// stays capability (test 9).
func TestProvenance_LoweredElements(t *testing.T) {
	caps := map[string]CapabilityBinding{
		"store":   rend(map[string]any{"class": "platform"}),
		"publish": rend(map[string]any{"proto": "tcp"}),
		// expose-src is the type a trait rule claims, so its rule is handed the
		// capability rendering merged under the authored properties.
		"expose-src": rend(map[string]any{"proto": "tcp"}),
	}
	cases := []struct {
		name      string
		register  func(*Transformer)
		app       func() *Application
		component string
		trait     string
		want      map[string]Source
		// owners declares the handler calls for traits: one owner per call.
		owners map[string][]provOwner
	}{{
		name: "schema-less component rule",
		register: func(tr *Transformer) {
			tr.RegisterComponentLowering(emitRule{"plain-rule", func(c *Component) []Component {
				return []Component{{Name: c.Name, Type: "store", Properties: map[string]any{"size": "1Gi"}}}
			}})
		},
		app:       func() *Application { return provApp(Component{Name: "data", Type: "plain-rule"}) },
		component: "data",
		want: map[string]Source{
			"size":  {Kind: SourceRendered, Ref: "component/plain-rule"},
			"class": {Kind: SourceCapability, Ref: "store"},
		},
	}, {
		name:      "document rule",
		register:  func(tr *Transformer) { tr.RegisterDocumentLowering(provDocRule{}) },
		app:       func() *Application { return singleComponentApp("ProvDoc", "web", nil) },
		component: "web",
		want: map[string]Source{
			"size":  {Kind: SourceRendered, Ref: "document/ProvDoc"},
			"class": {Kind: SourceCapability, Ref: "store"},
		},
	}, {
		name: "synthesized component",
		register: func(tr *Transformer) {
			tr.RegisterComponentLowering(storeLoweringRule{props: map[string]any{"size": "1Gi"}})
		},
		app:       func() *Application { return provApp(Component{Name: "data", Type: "store-rule"}) },
		component: "data",
		want:      map[string]Source{"size": {Kind: SourceRendered, Ref: "component/store-rule"}},
	}, {
		name: "trait the rule hard-codes",
		register: func(tr *Transformer) {
			tr.RegisterComponentLowering(emitRule{"traited", func(c *Component) []Component {
				return []Component{{Name: c.Name, Type: "web", Properties: map[string]any{"image": "a"},
					Traits: []Trait{{Type: "publish", Properties: map[string]any{"port": 80}}}}}
			}})
		},
		app:       func() *Application { return provApp(Component{Name: "web", Type: "traited"}) },
		component: "web",
		trait:     "publish",
		want:      map[string]Source{"port": {Kind: SourceRendered, Ref: "component/traited"}},
		owners:    map[string][]provOwner{"web/publish": {{}}},
	}, {
		// A rule that writes authored traits (AuthoredTraitEmitter): the trait is not
		// sealed, so it is reported as an authored trait is: its own value as authored,
		// the merged capability rendering as capability.
		name: "trait an authored-trait rule hard-codes",
		register: func(tr *Transformer) {
			tr.RegisterComponentLowering(authoredFnRule{emitRule{"authored", func(c *Component) []Component {
				return []Component{{Name: c.Name, Type: "web", Properties: map[string]any{"image": "a"},
					Traits: []Trait{{Type: "publish", Properties: map[string]any{"port": 80}}}}}
			}}})
		},
		app:       func() *Application { return provApp(Component{Name: "web", Type: "authored"}) },
		component: "web",
		trait:     "publish",
		want: map[string]Source{
			"port":  {Kind: SourceAuthored},
			"proto": {Kind: SourceCapability, Ref: "publish"},
		},
		owners: map[string][]provOwner{"web/publish": {{}}},
	}, {
		name: "component rule passes an authored value through",
		register: func(tr *Transformer) {
			tr.RegisterComponentLowering(emitRule{"copier", func(c *Component) []Component {
				return []Component{{Name: c.Name, Type: "store", Properties: map[string]any{"size": c.Properties["size"]}}}
			}})
		},
		app: func() *Application {
			return provApp(Component{Name: "data", Type: "copier", Properties: map[string]any{"size": "2Gi"}})
		},
		component: "data",
		want: map[string]Source{
			"size":  {Kind: SourceCopied, Ref: "component/copier", From: SourceAuthored},
			"class": {Kind: SourceCapability, Ref: "store"},
		},
	}, {
		name: "component rule changes an authored value",
		register: func(tr *Transformer) {
			tr.RegisterComponentLowering(emitRule{"changer", func(c *Component) []Component {
				return []Component{{Name: c.Name, Type: "store", Properties: map[string]any{"size": "1Gi"}}}
			}})
		},
		app: func() *Application {
			return provApp(Component{Name: "data", Type: "changer", Properties: map[string]any{"size": "2Gi"}})
		},
		component: "data",
		want: map[string]Source{
			"size":  {Kind: SourceRendered, Ref: "component/changer"},
			"class": {Kind: SourceCapability, Ref: "store"},
		},
	}, {
		name: "trait rule passes authored and capability values through and adds its own",
		register: func(tr *Transformer) {
			tr.RegisterTraitLowering(fnTraitRule{"expose-src", func(t *Trait) []Trait {
				props := map[string]any{"host": "h"}
				for k, v := range t.Properties {
					props[k] = v
				}
				return []Trait{{Type: "endpoint", Properties: props}}
			}})
		},
		app: func() *Application {
			return provApp(Component{Name: "web", Type: "web", Properties: map[string]any{"image": "a"},
				Traits: []Trait{{Type: "expose-src", Properties: map[string]any{"port": 80}}}})
		},
		component: "web",
		trait:     "endpoint",
		want: map[string]Source{
			"port":  {Kind: SourceCopied, Ref: "trait/expose-src", From: SourceAuthored},
			"proto": {Kind: SourceCopied, Ref: "trait/expose-src", From: SourceCapability},
			"host":  {Kind: SourceRendered, Ref: "trait/expose-src"},
		},
		owners: map[string][]provOwner{"web/endpoint": {{}}},
	}, {
		name: "component a trait rule emits passes the trait's value through",
		register: func(tr *Transformer) {
			tr.RegisterTraitLowering(compTraitRule{"src", func(t *Trait) []Component {
				return []Component{{Name: "data", Type: "store", Properties: map[string]any{"size": t.Properties["size"]}}}
			}})
		},
		app: func() *Application {
			return provApp(Component{Name: "web", Type: "web", Properties: map[string]any{"image": "a"},
				Traits: []Trait{{Type: "src", Properties: map[string]any{"size": "2Gi"}}}})
		},
		component: "data",
		want: map[string]Source{
			"size":  {Kind: SourceCopied, Ref: "trait/src", From: SourceAuthored},
			"class": {Kind: SourceCapability, Ref: "store"},
		},
	}, {
		name: "collection handed back in another Go type",
		register: func(tr *Transformer) {
			tr.RegisterComponentLowering(emitRule{"retype", func(c *Component) []Component {
				return []Component{{Name: c.Name, Type: "web", Properties: map[string]any{"tags": []string{"a", "b"}}}}
			}})
		},
		app: func() *Application {
			return provApp(Component{Name: "web", Type: "retype", Properties: map[string]any{"tags": []any{"a", "b"}}})
		},
		component: "web",
		want: map[string]Source{
			"tags": {Kind: SourceCopied, Ref: "component/retype", From: SourceAuthored},
		},
	}}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := newProvCapture()
			tr := provTransformer(c)
			tc.register(tr)
			_, _, prov, err := tr.TransformWithProvenance(tc.app(), TransformContext{Capabilities: caps})
			if err != nil {
				t.Fatalf("TransformWithProvenance: %v", err)
			}
			checkComplete(t, prov, c, provExpect{traits: tc.owners})
			got := entriesFor(prov, tc.component, "", tc.trait)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("entries = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// TestRuleInput_Attribute: a leaf the rule's input held at the same path is copied and
// keeps the kind it had there; any other leaf is rendered, and so is every leaf when
// no input was kept.
func TestRuleInput_Attribute(t *testing.T) {
	capSrc := Source{Kind: SourceCapability, Ref: "publish", Detail: "profile"}
	in := newRuleInput(
		map[string]any{"port": 80, "proto": "tcp", "tls": map[string]any{"secret": "s"}, "gone": "x"},
		map[string]Source{
			"port":       {Kind: SourceAuthored},
			"proto":      capSrc,
			"tls.secret": {Kind: SourceCopied, Ref: "trait/earlier", From: SourceAuthored},
			"gone":       {Kind: SourceRendered, Ref: "component/earlier"},
		})
	out := map[string]any{
		"port":  80,                            // same value, same path
		"proto": "udp",                         // changed
		"moved": "x",                           // the value of "gone", at another path
		"tls":   map[string]any{"secret": "s"}, // copied through a copy
		"host":  "h",                           // new
		"gone":  nil,                           // a null is no leaf
	}
	want := map[string]Source{
		"port":       {Kind: SourceCopied, Ref: "r", From: SourceAuthored},
		"proto":      {Kind: SourceRendered, Ref: "r"},
		"moved":      {Kind: SourceRendered, Ref: "r"},
		"tls.secret": {Kind: SourceCopied, Ref: "r", From: SourceAuthored},
		"host":       {Kind: SourceRendered, Ref: "r"},
	}
	if got := in.attribute(out, "r"); !reflect.DeepEqual(got, want) {
		t.Errorf("attribute = %+v, want %+v", got, want)
	}

	// A capability leaf copied unchanged keeps its Detail; a rendered one chains as From.
	same := map[string]any{"proto": "tcp", "gone": "x"}
	got := in.attribute(same, "r")
	if w := (Source{Kind: SourceCopied, Ref: "r", From: SourceCapability, Detail: capSrc.Detail}); !reflect.DeepEqual(got["proto"], w) {
		t.Errorf("proto = %+v, want %+v", got["proto"], w)
	}
	if w := (Source{Kind: SourceCopied, Ref: "r", From: SourceRendered}); !reflect.DeepEqual(got["gone"], w) {
		t.Errorf("gone = %+v, want %+v", got["gone"], w)
	}

	var none *ruleInput
	for path, s := range none.attribute(map[string]any{"a": 1, "b": map[string]any{"c": 2}}, "r") {
		if s != (Source{Kind: SourceRendered, Ref: "r"}) {
			t.Errorf("nil input: %s = %+v, want rendered", path, s)
		}
	}
}

// TestNearestSource: an object a step recorded as one leaf attributes the leaves
// under it; a path with no enclosing entry has no source.
func TestNearestSource(t *testing.T) {
	sources := map[string]Source{
		"a":   {Kind: SourceAuthored},
		"a.b": {Kind: SourceCapability, Ref: "x"},
	}
	for path, want := range map[string]SourceKind{
		"a":     SourceAuthored,
		"a.b":   SourceCapability,
		"a.b.c": SourceCapability,
		"a.d":   SourceAuthored,
		"a[0]":  SourceAuthored,
	} {
		got, ok := nearestSource(sources, path)
		if !ok || got.Kind != want {
			t.Errorf("nearestSource(%q) = %+v, %v; want kind %s", path, got, ok, want)
		}
	}
	if _, ok := nearestSource(sources, "ab"); ok {
		t.Error("nearestSource(\"ab\") found an entry; \"ab\" is not under \"a\"")
	}

	// A collection the rule handed back as one leaf, held by its input as several: the
	// entries under it stand for it when they agree, and name no source when they do not.
	items := map[string]Source{
		"tags[0]": {Kind: SourceCapability, Detail: "profile"},
		"tags[1]": {Kind: SourceCapability, Detail: "profile"},
	}
	if got, ok := nearestSource(items, "tags"); !ok || got.Kind != SourceCapability || got.Detail != "profile" {
		t.Errorf("nearestSource(tags) = %+v, %v; want the capability source the items agree on", got, ok)
	}
	items["tags[1]"] = Source{Kind: SourceAuthored}
	if got, ok := nearestSource(items, "tags"); ok {
		t.Errorf("nearestSource(tags) = %+v for items that disagree; want none", got)
	}
	if _, ok := nearestSource(items, "other"); ok {
		t.Error("nearestSource(other) found an entry under a path nothing is recorded under")
	}
}

// TestOwnerRecorder_SourceOfValueSplitsOnFrom: copied entries under one collection that
// share Kind and Ref but came from different kinds (authored, rendered) are not one
// source. Without the From comparison sourceOfValue returned the first entry it met, so
// the answer followed map iteration order; with it, the call reports no source every
// time, so one call fails deterministically on the old code.
func TestOwnerRecorder_SourceOfValueSplitsOnFrom(t *testing.T) {
	rec := &ownerRecorder{entries: map[string]Source{
		"tags[0]": {Kind: SourceCopied, Ref: "component/web", From: SourceAuthored},
		"tags[1]": {Kind: SourceCopied, Ref: "component/web", From: SourceRendered},
	}}
	if got, ok := rec.sourceOfValue("tags"); ok {
		t.Errorf("sourceOfValue(tags) = %+v for copied entries that differ in From; want no source", got)
	}

	rec.entries["tags[1]"] = Source{Kind: SourceCopied, Ref: "component/web", From: SourceAuthored}
	if got, ok := rec.sourceOfValue("tags"); !ok || got.From != SourceAuthored {
		t.Errorf("sourceOfValue(tags) = %+v, %v for entries that agree; want the authored copy", got, ok)
	}
}

// TestRuleInput_NilRecorderRecordsNothing: with no report wanted the recorder is nil
// and attribution neither records nor allocates.
func TestRuleInput_NilRecorderRecordsNothing(t *testing.T) {
	in := newRuleInput(map[string]any{"a": 1}, map[string]Source{"a": {Kind: SourceAuthored}})
	props := map[string]any{"a": 1, "b": map[string]any{"c": 2}}
	var rec *ownerRecorder
	if n := testing.AllocsPerRun(100, func() { rec.fromRule(in, props, "r") }); n != 0 {
		t.Errorf("fromRule on a nil recorder allocated %v times, want 0", n)
	}
}
