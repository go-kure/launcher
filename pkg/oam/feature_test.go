package oam

import (
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"
)

// Features (go-kure/launcher#2072): PropertySchema.EnabledByDefault makes an object
// property a group of settings that its boolean "enabled" switches.

// featureOf is a feature as a loader builds it: "enabled" carries the default and is
// required where the feature is off unless switched on, and "host" is required while
// the feature is on.
func featureOf(on bool) PropertySchema {
	return PropertySchema{
		Type:             PropertyTypeObject,
		EnabledByDefault: &on,
		Properties: map[string]PropertySchema{
			"enabled": {Type: PropertyTypeBoolean, Default: on, Required: !on},
			"host":    {Type: PropertyTypeString, RequiredWhen: &RequiredWhen{Key: "enabled", Equals: true}},
		},
	}
}

func TestFeature_ItsFields(t *testing.T) {
	const switchIt = `properties.smtp: "enabled" is required: write enabled: true to use this group, or enabled: false to keep its settings while it is off`
	const needsHost = `properties.smtp: "host" is required when "enabled" is true`
	tests := []struct {
		name string
		on   bool
		obj  map[string]any
		want string // "" accepts
	}{
		{name: "off by default, written empty", obj: map[string]any{}, want: switchIt},
		{name: "off by default, a field and no switch", obj: map[string]any{"host": "h"}, want: switchIt},
		{name: "off by default, a null switch", obj: map[string]any{"enabled": nil}, want: switchIt},
		{name: "off by default, switched off without the field", obj: map[string]any{"enabled": false}},
		{name: "off by default, switched off with the field", obj: map[string]any{"enabled": false, "host": "h"}},
		{name: "off by default, switched on without the field", obj: map[string]any{"enabled": true}, want: needsHost},
		{name: "off by default, switched on with the field", obj: map[string]any{"enabled": true, "host": "h"}},
		{name: "on by default, written empty", on: true, obj: map[string]any{}, want: needsHost},
		{name: "on by default, the field and no switch", on: true, obj: map[string]any{"host": "h"}},
		{name: "on by default, switched off", on: true, obj: map[string]any{"enabled": false}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			schema := map[string]PropertySchema{"smtp": featureOf(tc.on)}
			err := validateProperties(schema, map[string]any{"smtp": tc.obj}, "properties")
			if tc.want == "" {
				if err != nil {
					t.Fatalf("refused: %v", err)
				}
				return
			}
			wantError(t, err, tc.want)
		})
	}
}

func TestFeature_Exclusive(t *testing.T) {
	schema := map[string]PropertySchema{
		"url":  {Type: PropertyTypeString},
		"off":  featureOf(false),
		"onIt": featureOf(true),
	}
	const urlAndOnIt = `properties: "url" and "onIt" are mutually exclusive`
	tests := []struct {
		name  string
		keys  []string
		props map[string]any
		want  string
	}{
		{name: "a feature switched off does not count", keys: []string{"url", "off"}, props: map[string]any{"url": "u", "off": map[string]any{"enabled": false}}},
		{name: "a feature off by default and not written does not count", keys: []string{"url", "off"}, props: map[string]any{"url": "u"}},
		{
			name:  "a feature switched on counts",
			keys:  []string{"url", "off"},
			props: map[string]any{"url": "u", "off": map[string]any{"enabled": true, "host": "h"}},
			want:  `properties: "url" and "off" are mutually exclusive`,
		},
		{
			name:  "a feature on by default counts while not written",
			keys:  []string{"url", "onIt"},
			props: map[string]any{"url": "u"},
			want:  urlAndOnIt + `; "onIt" is on unless onIt.enabled is false`,
		},
		{
			name:  "a feature on by default and written without its switch counts",
			keys:  []string{"url", "onIt"},
			props: map[string]any{"url": "u", "onIt": map[string]any{"host": "h"}},
			want:  urlAndOnIt + `; "onIt" is on unless onIt.enabled is false`,
		},
		{
			name:  "a feature on by default and switched on counts",
			keys:  []string{"url", "onIt"},
			props: map[string]any{"url": "u", "onIt": map[string]any{"enabled": true, "host": "h"}},
			want:  urlAndOnIt,
		},
		{name: "a feature on by default and switched off does not count", keys: []string{"url", "onIt"}, props: map[string]any{"url": "u", "onIt": map[string]any{"enabled": false}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			groups := keyGroups{exclusive: []ExclusiveGroup{{Keys: tc.keys}}}
			err := validateAuthoredTopLevel(schema, groups, tc.props, "properties")
			if tc.want == "" {
				if err != nil {
					t.Fatalf("refused: %v", err)
				}
				return
			}
			wantError(t, err, tc.want)
		})
	}
}

func TestFeature_SchemaErrors(t *testing.T) {
	on := true
	tests := []struct {
		name  string
		field PropertySchema
	}{
		{name: "not an object", field: PropertySchema{Type: PropertyTypeString, EnabledByDefault: &on}},
		{name: "no switch", field: PropertySchema{Type: PropertyTypeObject, EnabledByDefault: &on}},
		{name: "a switch that is no boolean", field: PropertySchema{Type: PropertyTypeObject, EnabledByDefault: &on, Properties: map[string]PropertySchema{"enabled": {Type: PropertyTypeString}}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := validateProperties(map[string]PropertySchema{"f": tc.field}, map[string]any{}, "properties")
			wantError(t, err, `properties: schema declares enabledByDefault on "f", which is not an object with a boolean property "enabled"`)
		})
	}
}

// TestFeature_OnlyOnAProperty: an item of a list and a value of a map are no
// property of an object, so neither is a feature.
func TestFeature_OnlyOnAProperty(t *testing.T) {
	on := true
	node := PropertySchema{Type: PropertyTypeString, EnabledByDefault: &on}
	for name, field := range map[string]PropertySchema{
		"array items": {Type: PropertyTypeArray, Items: &node},
		"map values":  {Type: PropertyTypeObject, AdditionalPropertiesSchema: &node},
	} {
		t.Run(name, func(t *testing.T) {
			err := validateAuthoredTopLevel(map[string]PropertySchema{"f": field}, keyGroups{}, map[string]any{}, "properties")
			if err == nil || !strings.Contains(err.Error(), "schema declares enabledByDefault on a node that is not a property of an object") {
				t.Fatalf("error = %v", err)
			}
		})
	}
}

// TestFeature_SwitchInAnotherLetterCase: an open object of an API type reads its keys
// in any letter case, the switch of a feature included.
func TestFeature_SwitchInAnotherLetterCase(t *testing.T) {
	for _, on := range []bool{false, true} {
		feature := featureOf(on)
		feature.GoValue, feature.AdditionalProperties = true, true
		schema := map[string]PropertySchema{"url": {Type: PropertyTypeString}, "smtp": feature}
		groups := keyGroups{exclusive: []ExclusiveGroup{{Keys: []string{"url", "smtp"}}}}
		written := map[string]any{"url": "u", "smtp": map[string]any{"Enabled": false}}
		if err := validateAuthoredTopLevel(schema, groups, written, "properties"); err != nil {
			t.Errorf("on by default %v: refused: %v", on, err)
		}
	}
}

// featureTrait is a trait whose url and default-on smtp group are exclusive.
type featureTrait struct{ groupedTrait }

func (featureTrait) PropertySchema() map[string]PropertySchema {
	return map[string]PropertySchema{"url": {Type: PropertyTypeString}, "smtp": featureOf(true)}
}

func (featureTrait) ExclusiveProperties() []ExclusiveGroup {
	return []ExclusiveGroup{{Keys: []string{"url", "smtp"}}}
}

func (featureTrait) AtLeastOneProperties() []AtLeastOneGroup { return nil }

// TestFeature_CapabilityMaySwitchItOff: the check of what the author wrote does not
// count a feature that only its default has on, since a rendering may switch it off.
// The check of the merged properties does.
func TestFeature_CapabilityMaySwitchItOff(t *testing.T) {
	tr := NewTransformer(
		nil,
		map[string]TraitHandler{"mail": featureTrait{}},
	)
	app := storeApp(Component{Name: "web", Type: "webservice", Traits: []Trait{{Type: "mail", Properties: map[string]any{"url": "u"}}}})
	off := map[string]CapabilityBinding{"mail": {Rendering: map[string]any{"smtp": map[string]any{"enabled": false}}}}
	if _, err := tr.ValidateAuthoredPropertiesWithCapabilities(app, off); err != nil {
		t.Fatalf("refused: %v", err)
	}
	silent := map[string]CapabilityBinding{"mail": {Rendering: map[string]any{}}}
	_, err := tr.ValidateAuthoredPropertiesWithCapabilities(app, silent)
	if err == nil || !strings.Contains(err.Error(), "mutually exclusive") {
		t.Fatalf("error = %v, want the two refused together", err)
	}
}

// TestFeature_SwitchThatIsNoBoolean: only a boolean switches, so anything else leaves
// the default in force, a rendering's included.
func TestFeature_SwitchThatIsNoBoolean(t *testing.T) {
	tr := NewTransformer(nil, map[string]TraitHandler{"mail": featureTrait{}})
	app := storeApp(Component{Name: "web", Type: "webservice", Traits: []Trait{{Type: "mail", Properties: map[string]any{"url": "u"}}}})
	text := map[string]CapabilityBinding{"mail": {Rendering: map[string]any{"smtp": map[string]any{"enabled": "false"}}}}
	_, err := tr.ValidateAuthoredPropertiesWithCapabilities(app, text)
	if err == nil || !strings.Contains(err.Error(), "mutually exclusive") {
		t.Fatalf("error = %v, want the two refused together", err)
	}
}

// TestRequiredWhen_KeyDefault: a key holds its default while nobody wrote it.
func TestRequiredWhen_KeyDefault(t *testing.T) {
	schema := map[string]PropertySchema{
		"mode": {Type: PropertyTypeString, Default: "named"},
		"name": {Type: PropertyTypeString, RequiredWhen: &RequiredWhen{Key: "mode", Equals: "named"}},
		"any":  {Type: PropertyTypeString, RequiredWhen: &RequiredWhen{Key: "mode"}},
	}
	wantError(t, validateProperties(schema, map[string]any{}, "properties"), `properties: "name" is required when "mode" is "named"`)
	// Another value written: the default no longer counts. "any" then has a written key.
	if err := validateProperties(schema, map[string]any{"mode": "other", "any": "x"}, "properties"); err != nil {
		t.Fatalf("refused: %v", err)
	}
	// Without equals the rule asks whether the key is written, which a default is not.
	delete(schema, "name")
	if err := validateProperties(schema, map[string]any{}, "properties"); err != nil {
		t.Fatalf("refused: %v", err)
	}
}

// TestEnumMemberHoldingNull_UnionList: a union reads a list as Type array does, so a
// member that lists a null never matches (go-kure/launcher#102).
func TestEnumMemberHoldingNull_UnionList(t *testing.T) {
	schema := map[string]PropertySchema{"p": {
		Types: []PropertyType{PropertyTypeString, PropertyTypeArray},
		Items: &PropertySchema{Type: PropertyTypeString},
		Enum:  []any{"a", []any{"x", nil}},
	}}
	wantError(t, validateProperties(schema, map[string]any{"p": "a"}, "properties"), "properties.p: schema declares Enum member 1 holding a null, which no validated value can match")
}

// groupedTrait is a trait handler with a required exclusive group and an
// at-least-one group at the top level.
type groupedTrait struct{}

func (groupedTrait) CanHandle(string) bool                                 { return true }
func (groupedTrait) Apply(*Trait, *stack.Application, *stack.Bundle) error { return nil }
func (groupedTrait) PropertySchema() map[string]PropertySchema {
	str := PropertySchema{Type: PropertyTypeString}
	return map[string]PropertySchema{"a": str, "b": str, "c": str, "d": str}
}

func (groupedTrait) ExclusiveProperties() []ExclusiveGroup {
	return []ExclusiveGroup{{Keys: []string{"a", "b"}, Required: true}}
}

func (groupedTrait) AtLeastOneProperties() []AtLeastOneGroup {
	return []AtLeastOneGroup{{Keys: []string{"c", "d"}}}
}

// TestValidateTraitProperties_TopGroups: it reads merged properties, so the groups
// hold in full (go-kure/launcher#102).
func TestValidateTraitProperties_TopGroups(t *testing.T) {
	_, err := ValidateTraitProperties(groupedTrait{}, map[string]any{"c": "x"})
	wantError(t, err, `properties: exactly one of "a" and "b" is required`)
	_, err = ValidateTraitProperties(groupedTrait{}, map[string]any{"a": "x"})
	wantError(t, err, `properties: at least one of "c" and "d" is required`)
	if _, err := ValidateTraitProperties(groupedTrait{}, map[string]any{"a": "x", "d": "y"}); err != nil {
		t.Fatalf("refused: %v", err)
	}
}

// TestFeature_SwitchDefaultMatchesTheMark: the default of "enabled" and
// EnabledByDefault say the same thing, or the published schema and the build disagree.
func TestFeature_SwitchDefaultMatchesTheMark(t *testing.T) {
	tests := []struct {
		name    string
		on      bool
		written any
		want    string
	}{
		{name: "on by default, the switch without a default", on: true, want: `properties: schema declares enabledByDefault true on "f", whose "enabled" needs default true`},
		{name: "on by default, the switch off", on: true, written: false, want: `properties: schema declares enabledByDefault true on "f", whose "enabled" needs default true`},
		{name: "off by default, the switch on", written: true, want: `properties: schema declares enabledByDefault false on "f", whose "enabled" declares default true`},
		{name: "off by default, the switch off", written: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			field := featureOf(tc.on)
			field.Properties["enabled"] = PropertySchema{Type: PropertyTypeBoolean, Default: tc.written}
			err := validateProperties(map[string]PropertySchema{"f": field}, map[string]any{}, "properties")
			if tc.want == "" {
				if err != nil {
					t.Fatalf("refused: %v", err)
				}
				return
			}
			wantError(t, err, tc.want)
		})
	}
}

// offFeatureTrait has an smtp group that is off by default.
type offFeatureTrait struct{ featureTrait }

func (offFeatureTrait) PropertySchema() map[string]PropertySchema {
	return map[string]PropertySchema{"url": {Type: PropertyTypeString}, "smtp": featureOf(false)}
}

// TestFeature_CapabilityPathNamesBothForms: the check of the merged properties words
// a missing switch as the check of the authored ones does.
func TestFeature_CapabilityPathNamesBothForms(t *testing.T) {
	tr := NewTransformer(nil, map[string]TraitHandler{"mail": offFeatureTrait{}})
	app := storeApp(Component{Name: "web", Type: "webservice", Traits: []Trait{{Type: "mail", Properties: map[string]any{"smtp": map[string]any{}}}}})
	_, err := tr.ValidateAuthoredPropertiesWithCapabilities(app, map[string]CapabilityBinding{"mail": {Rendering: map[string]any{}}})
	if err == nil {
		t.Fatal("accepted a written group without its switch")
	}
	for _, named := range []string{"enabled: true", "enabled: false", `neither the trait nor capability "mail"'s rendering sets it`} {
		if !strings.Contains(err.Error(), named) {
			t.Errorf("the refusal does not name %q: %v", named, err)
		}
	}
}

// TestFeature_UnionItemsRefused: the items of a union are no property of an object
// either, and what an object below them declares is checked.
func TestFeature_UnionItemsRefused(t *testing.T) {
	on := true
	str := PropertySchema{Type: PropertyTypeString}
	tests := []struct {
		name  string
		items PropertySchema
		want  string
	}{
		{name: "enabledByDefault", items: PropertySchema{Type: PropertyTypeString, EnabledByDefault: &on}, want: "schema declares enabledByDefault on a node that is not a property of an object"},
		{name: "requiredWhen", items: PropertySchema{Type: PropertyTypeString, RequiredWhen: &RequiredWhen{Key: "a"}}, want: "schema declares requiredWhen on a node that is not a property of an object"},
		{
			name:  "a rule below the items",
			items: PropertySchema{Type: PropertyTypeObject, Properties: map[string]PropertySchema{"a": str, "f": {Type: PropertyTypeString, EnabledByDefault: &on}}},
			want:  `which is not an object with a boolean property "enabled"`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			field := PropertySchema{Types: []PropertyType{PropertyTypeString, PropertyTypeArray}, Items: &tc.items}
			err := validateProperties(map[string]PropertySchema{"p": field}, map[string]any{}, "properties")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
		})
	}
}

// scopeGroupTrait groups its own key with the engine's "scope", which it declares not.
type scopeGroupTrait struct{ groupedTrait }

func (scopeGroupTrait) PropertySchema() map[string]PropertySchema {
	return map[string]PropertySchema{"a": {Type: PropertyTypeString}}
}

func (scopeGroupTrait) ExclusiveProperties() []ExclusiveGroup {
	return []ExclusiveGroup{{Keys: []string{"a", "scope"}}}
}

func (scopeGroupTrait) AtLeastOneProperties() []AtLeastOneGroup {
	return []AtLeastOneGroup{{Keys: []string{"a", "scope"}}}
}

// TestFeature_ValidateTraitPropertiesScopeGroup: the check of merged properties knows
// "scope" as the check of the document does.
func TestFeature_ValidateTraitPropertiesScopeGroup(t *testing.T) {
	if _, err := ValidateTraitProperties(scopeGroupTrait{}, map[string]any{"a": "x"}); err != nil {
		t.Fatalf("refused: %v", err)
	}
	_, err := ValidateTraitProperties(scopeGroupTrait{}, map[string]any{})
	wantError(t, err, `properties: at least one of "a" and "scope" is required`)
}
