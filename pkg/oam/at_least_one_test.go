package oam

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"
)

// At-least-one groups (go-kure/launcher#1770): PropertySchema.AtLeastOne on an object
// node, AtLeastOnePropertiesProvider for a handler's top level, published through
// HandlerSchemaSet.AtLeastOne.

// atLeastSchema has a top level whose "spec"/"specs" pair atLeastTop groups, and an
// object "source" with a "names"/"name" group.
func atLeastSchema() map[string]PropertySchema {
	return map[string]PropertySchema{
		"spec":  {Type: PropertyTypeObject, AdditionalProperties: true},
		"specs": {Type: PropertyTypeArray},
		"source": {
			Type: PropertyTypeObject,
			Properties: map[string]PropertySchema{
				"names": {Type: PropertyTypeArray, Items: &PropertySchema{Type: PropertyTypeString}},
				"name":  {Type: PropertyTypeString},
				"tag":   {Type: PropertyTypeString},
			},
			AtLeastOne: []AtLeastOneGroup{{Keys: []string{"names", "name"}}},
		},
	}
}

func atLeastTop() []AtLeastOneGroup {
	return []AtLeastOneGroup{{Keys: []string{"spec", "specs"}}}
}

// atLeastDecl is the declaration every at-least-one stub shares.
type atLeastDecl struct{}

func (atLeastDecl) PropertySchema() map[string]PropertySchema { return atLeastSchema() }
func (atLeastDecl) AtLeastOneProperties() []AtLeastOneGroup   { return atLeastTop() }

type atLeastComponent struct{ atLeastDecl }

func (atLeastComponent) CanHandle(t string) bool { return t == "alo" }
func (atLeastComponent) ToApplicationConfig(*Component, string) (stack.ApplicationConfig, error) {
	return &stubAppConfig{}, nil
}

type atLeastComponentRule struct{ atLeastDecl }

func (atLeastComponentRule) ComponentType() string { return "alo-widget" }
func (atLeastComponentRule) LowerComponent(*Component, LoweringContext) (LoweringResult, error) {
	return LoweringResult{}, nil
}

type atLeastTrait struct{ atLeastDecl }

func (atLeastTrait) CanHandle(t string) bool                               { return t == "alo" }
func (atLeastTrait) Apply(*Trait, *stack.Application, *stack.Bundle) error { return nil }

// atLeastRule is atLeastTrait's lowering-rule counterpart: it claims "alo-rule" and
// emits an "alo-done" trait a recordingTraitHandler takes.
type atLeastRule struct{ atLeastDecl }

func (atLeastRule) TraitType() string { return "alo-rule" }
func (atLeastRule) LowerTrait(*Trait, LoweringContext) (LoweringResult, error) {
	return LoweringResult{Traits: []Trait{{Type: "alo-done", Properties: map[string]any{}}}}, nil
}

type atLeastPolicy struct{ atLeastDecl }

func (atLeastPolicy) CanHandle(t string) bool                                 { return t == "alo-pol" }
func (atLeastPolicy) Apply(*ApplicationPolicy, []string, *PolicyResult) error { return nil }

type atLeastPolicyRule struct{ atLeastDecl }

func (atLeastPolicyRule) PolicyType() string { return "alo-spread" }
func (atLeastPolicyRule) LowerPolicy(*ApplicationPolicy, LoweringContext) (LoweringResult, error) {
	return LoweringResult{}, nil
}

func atLeastTransformer() *Transformer {
	tr := NewTransformer(
		map[string]ComponentHandler{
			"webservice": &pipelineComponentHandler{typ: "webservice"},
			"alo":        atLeastComponent{},
		},
		map[string]TraitHandler{
			"alo":      atLeastTrait{},
			"alo-done": &recordingTraitHandler{typ: "alo-done"},
		},
	)
	tr.RegisterTraitLowering(atLeastRule{})
	return tr
}

const (
	atLeastTopRefusal    = `properties: at least one of "spec" and "specs" is required`
	atLeastNestedRefusal = `properties.source: at least one of "names" and "name" is required`
)

// TestAtLeastOne_Emitted: emitted properties are held to the group at every level. A
// null and an empty array set no key; an empty object and an empty string do.
func TestAtLeastOne_Emitted(t *testing.T) {
	spec := func(source map[string]any) map[string]any {
		return map[string]any{"spec": map[string]any{}, "source": source}
	}
	tests := []struct {
		name  string
		props map[string]any
		want  string // "" accepts
	}{
		{name: "an empty object sets its key", props: map[string]any{"spec": map[string]any{}}},
		{name: "a filled array sets its key", props: map[string]any{"specs": []any{"x"}}},
		{name: "a filled typed slice sets its key", props: map[string]any{"specs": []string{"x"}}},
		{name: "both of the top-level pair", props: map[string]any{"spec": map[string]any{}, "specs": []any{"x"}}},
		{name: "neither of the top-level pair", props: map[string]any{}, want: atLeastTopRefusal},
		{name: "a null sets no key", props: map[string]any{"spec": nil}, want: atLeastTopRefusal},
		{name: "an empty array sets no key", props: map[string]any{"specs": []any{}}, want: atLeastTopRefusal},
		{name: "an empty typed slice sets no key", props: map[string]any{"specs": []string{}}, want: atLeastTopRefusal},
		{name: "a nil typed slice sets no key", props: map[string]any{"specs": []any(nil)}, want: atLeastTopRefusal},
		{name: "an empty array beside a set sibling", props: map[string]any{"spec": map[string]any{}, "specs": []any{}}},
		{name: "an omitted object holds no rule", props: map[string]any{"spec": map[string]any{}}},
		{name: "neither of a nested pair", props: spec(map[string]any{"tag": "v1"}), want: atLeastNestedRefusal},
		{name: "an empty nested object", props: spec(map[string]any{}), want: atLeastNestedRefusal},
		{name: "a nested empty array", props: spec(map[string]any{"names": []any{}}), want: atLeastNestedRefusal},
		{name: "a nested empty string sets its key", props: spec(map[string]any{"name": ""})},
		{name: "both of a nested pair", props: spec(map[string]any{"name": "a", "names": []any{"b"}})},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			props := tc.props
			err := validateEmittedProperties(atLeastComponent{}, &props, "properties")
			if tc.want == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			wantError(t, err, tc.want)
		})
	}
}

// TestAtLeastOne_Authored: an authored document's top level is not held to the group,
// as its Required is not enforced; a nested object is.
func TestAtLeastOne_Authored(t *testing.T) {
	tr := atLeastTransformer()
	tests := []struct {
		name  string
		props map[string]any
		want  string
	}{
		{name: "neither of the top-level pair: accepted", props: map[string]any{}},
		{name: "an empty top-level array: accepted", props: map[string]any{"specs": []any{}}},
		{name: "neither of a nested pair", props: map[string]any{"source": map[string]any{}}, want: atLeastNestedRefusal},
		{name: "a nested empty array", props: map[string]any{"source": map[string]any{"names": []any{}}}, want: atLeastNestedRefusal},
		{name: "one of a nested pair", props: map[string]any{"source": map[string]any{"names": []any{"a"}}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			for _, app := range []*Application{
				authoredApp("alo", tc.props),
				authoredApp("webservice", map[string]any{}, Trait{Type: "alo", Properties: tc.props}),
				authoredApp("webservice", map[string]any{}, Trait{Type: "alo-rule", Properties: tc.props}),
			} {
				_, err := tr.ValidateAuthoredProperties(app)
				if tc.want == "" {
					if err != nil {
						t.Fatalf("unexpected error: %v", err)
					}
					continue
				}
				wantError(t, err, tc.want)
			}
		})
	}
}

// TestAtLeastOne_AuthoredWithCapabilities: a bound trait's nested group is checked on
// the properties merged with the rendering; its top level is not checked there.
func TestAtLeastOne_AuthoredWithCapabilities(t *testing.T) {
	tests := []struct {
		name      string
		props     map[string]any
		rendering map[string]any
		unbound   bool
		want      string
	}{
		{
			name:      "the rendering supplies a nested key",
			props:     map[string]any{"source": map[string]any{"tag": "v1"}},
			rendering: map[string]any{"source": map[string]any{"name": "a"}},
		},
		{
			name:      "the rendering supplies the sibling of an authored empty array",
			props:     map[string]any{"source": map[string]any{"names": []any{}}},
			rendering: map[string]any{"source": map[string]any{"name": "a"}},
		},
		{
			name:      "neither side sets a nested key",
			props:     map[string]any{"source": map[string]any{"tag": "v1"}},
			rendering: map[string]any{"source": map[string]any{"names": []any{}}},
			want:      atLeastNestedRefusal + `; neither the trait nor capability "alo"'s rendering sets one`,
		},
		{
			name:      "neither of the top-level pair: accepted",
			props:     map[string]any{},
			rendering: map[string]any{"source": map[string]any{"name": "a"}},
		},
		{
			name:    "no binding matches: the nested pair is checked as written",
			props:   map[string]any{"source": map[string]any{"tag": "v1"}},
			unbound: true,
			want:    atLeastNestedRefusal,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			caps := map[string]CapabilityBinding{"alo": {Rendering: tc.rendering}}
			if tc.unbound {
				caps = map[string]CapabilityBinding{"other": {Rendering: map[string]any{"source": map[string]any{"name": "a"}}}}
			}
			app := authoredApp("webservice", map[string]any{}, Trait{Type: "alo", Properties: tc.props})
			_, err := atLeastTransformer().ValidateAuthoredPropertiesWithCapabilities(app, caps)
			if tc.want == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			wantError(t, err, tc.want)
		})
	}
}

// TestAtLeastOne_DoesNotMutateHandlerSchema: relaxing a bound trait's schema leaves a
// handler's shared schema map with its groups.
func TestAtLeastOne_DoesNotMutateHandlerSchema(t *testing.T) {
	shared := atLeastSchema()
	tr := NewTransformer(
		map[string]ComponentHandler{"webservice": schemaComponent{typ: "webservice"}},
		map[string]TraitHandler{"alo": sharedSchemaTrait{typ: "alo", schema: shared}},
	)
	app := authoredApp("webservice", map[string]any{"image": "nginx"},
		Trait{Type: "alo", Properties: map[string]any{"source": map[string]any{"tag": "v1"}}})
	caps := map[string]CapabilityBinding{"alo": {Rendering: map[string]any{"source": map[string]any{"name": "a"}}}}
	if _, err := tr.ValidateAuthoredPropertiesWithCapabilities(app, caps); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(shared["source"].AtLeastOne) != 1 {
		t.Error("relaxObjectRequired dropped a group from the handler's own schema map")
	}
}

// TestAtLeastOne_TransformAfterMerge: Transform checks the nested group on the merged
// properties at both trait merge sites.
func TestAtLeastOne_TransformAfterMerge(t *testing.T) {
	for _, traitType := range []string{"alo", "alo-rule"} {
		t.Run(traitType, func(t *testing.T) {
			build := func(rendering map[string]any) error {
				app := storeApp(Component{Name: "web", Type: "webservice", Traits: []Trait{{
					Type: traitType, Properties: map[string]any{"source": map[string]any{"tag": "v1"}},
				}}})
				caps := map[string]CapabilityBinding{traitType: {Rendering: rendering}}
				_, err := atLeastTransformer().Transform(app, TransformContext{Capabilities: caps})
				return err
			}
			if err := build(map[string]any{"source": map[string]any{"name": "a"}}); err != nil {
				t.Fatalf("the rendering supplies a nested key: %v", err)
			}
			want := atLeastNestedRefusal + `; neither the trait nor capability "` + traitType + `"'s rendering sets one`
			if err := build(map[string]any{}); err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("error = %v, want it to contain %q", err, want)
			}
		})
	}
}

func TestAtLeastOne_SchemaErrors(t *testing.T) {
	object := func(groups ...AtLeastOneGroup) map[string]PropertySchema {
		return map[string]PropertySchema{"o": {
			Type: PropertyTypeObject,
			Properties: map[string]PropertySchema{
				"a":   {Type: PropertyTypeString},
				"b":   {Type: PropertyTypeString},
				"req": {Type: PropertyTypeString, Required: true},
			},
			AtLeastOne: groups,
		}}
	}
	tests := []struct {
		name   string
		schema map[string]PropertySchema
		want   string
	}{
		{
			name:   "a group of one key",
			schema: object(AtLeastOneGroup{Keys: []string{"a"}}),
			want:   `properties.o: schema declares at-least-one group 0 with 1 key(s); a group needs at least two`,
		},
		{
			name:   "an undeclared key",
			schema: object(AtLeastOneGroup{Keys: []string{"a", "zz"}}),
			want:   `properties.o: schema declares at-least-one key "zz", which is not a declared property`,
		},
		{
			name:   "a key in two groups",
			schema: object(AtLeastOneGroup{Keys: []string{"a", "b"}}, AtLeastOneGroup{Keys: []string{"b", "a"}}),
			want:   `properties.o: schema lists at-least-one key "b" twice`,
		},
		{
			name:   "a Required key",
			schema: object(AtLeastOneGroup{Keys: []string{"a", "req"}}),
			want:   `properties.o: schema declares at-least-one key "req" Required; a group's keys are optional, and the group says one is set`,
		},
		{
			name: "groups on a non-object node",
			schema: map[string]PropertySchema{"o": {
				Type:       PropertyTypeString,
				AtLeastOne: []AtLeastOneGroup{{Keys: []string{"a", "b"}}},
			}},
			want: `properties.o: schema declares at-least-one groups on a non-object node; they name keys of an object`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var p map[string]any
			if tc.schema["o"].Type == PropertyTypeString {
				p = map[string]any{"o": "x"}
			} else {
				p = map[string]any{"o": map[string]any{"req": "x"}}
			}
			wantError(t, validateProperties(tc.schema, p, "properties"), tc.want)
			// The exported node check, which a model's loader calls.
			wantError(t, CheckSchemaNodeGroups(tc.schema["o"], "properties.o"), tc.want)
			// The authored check reports it whatever the document supplies.
			wantError(t, validateAuthoredTopLevel(tc.schema, keyGroups{}, map[string]any{}, "properties"), tc.want)
		})
	}

	t.Run("before a missing Required key, after a merge too", func(t *testing.T) {
		schema := object(AtLeastOneGroup{Keys: []string{"a"}})
		p := map[string]any{"o": map[string]any{}}
		want := `properties.o: schema declares at-least-one group 0 with 1 key(s); a group needs at least two`
		wantError(t, validateProperties(schema, p, "properties"), want)
		wantError(t, checkNestedRequired(schema, keyGroups{}, p, "properties", ""), want)
	})

	t.Run("a malformed top-level group", func(t *testing.T) {
		top := keyGroups{atLeastOne: []AtLeastOneGroup{{Keys: []string{"spec", "nope"}}}}
		want := `properties: schema declares at-least-one key "nope", which is not a declared property`
		wantError(t, validateTopLevelProperties(atLeastSchema(), top, map[string]any{}, "properties"), want)
		wantError(t, validateAuthoredTopLevel(atLeastSchema(), top, map[string]any{}, "properties"), want)
		wantError(t, checkNestedRequired(atLeastSchema(), top, map[string]any{}, "properties", ""), want)
	})

	t.Run("before a capability relaxes the schema", func(t *testing.T) {
		tr := NewTransformer(
			map[string]ComponentHandler{"webservice": &pipelineComponentHandler{typ: "webservice"}},
			map[string]TraitHandler{"alo": sharedSchemaTrait{typ: "alo", schema: object(AtLeastOneGroup{Keys: []string{"a", "req"}})}},
		)
		app := authoredApp("webservice", map[string]any{}, Trait{Type: "alo", Properties: map[string]any{"o": map[string]any{"a": 1}}})
		caps := map[string]CapabilityBinding{"alo": {Rendering: map[string]any{}}}
		_, err := tr.ValidateAuthoredPropertiesWithCapabilities(app, caps)
		wantError(t, err, `properties.o: schema declares at-least-one key "req" Required; a group's keys are optional, and the group says one is set`)
	})
}

// TestHandlerSchemas_AtLeastOne: top-level groups are published by position and type
// name, and a set with none keeps its JSON as before the field existed.
func TestHandlerSchemas_AtLeastOne(t *testing.T) {
	t.Run("none declared: nil, and absent from the JSON", func(t *testing.T) {
		tr := NewTransformer(map[string]ComponentHandler{"webservice": schemaComponent{typ: "webservice"}}, nil)
		set := tr.HandlerSchemas()
		if set.AtLeastOne != nil {
			t.Fatalf("AtLeastOne = %+v, want nil", set.AtLeastOne)
		}
		out, err := json.Marshal(set)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(strings.ToLower(string(out)), "atleastone") {
			t.Errorf("JSON carries an at-least-one key: %s", out)
		}
	})

	t.Run("declared: published by position", func(t *testing.T) {
		tr := atLeastTransformer()
		tr.RegisterComponentLowering(atLeastComponentRule{})
		tr.RegisterPolicy("alo-pol", atLeastPolicy{})
		tr.RegisterPolicyLowering(atLeastPolicyRule{})
		set := tr.HandlerSchemas()
		if set.AtLeastOne == nil {
			t.Fatal("AtLeastOne is nil")
		}
		out, err := json.Marshal(set.AtLeastOne)
		if err != nil {
			t.Fatal(err)
		}
		const group = `[{"keys":["spec","specs"]}]`
		want := `{"Components":{"alo":` + group + `,"alo-widget":` + group + `},` +
			`"Traits":{"alo":` + group + `,"alo-rule":` + group + `},` +
			`"Policies":{"alo-pol":` + group + `,"alo-spread":` + group + `}}`
		if string(out) != want {
			t.Errorf("JSON = %s, want %s", out, want)
		}
		if got := set.Components["alo"]["source"].AtLeastOne; len(got) != 1 {
			t.Errorf("nested groups = %+v, want the schema's one", got)
		}
		if set.Exclusive != nil {
			t.Errorf("Exclusive = %+v, want nil", set.Exclusive)
		}
	})
}
