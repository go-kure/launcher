package model

import (
	"maps"
	"slices"

	"github.com/go-kure/launcher/pkg/oam"
)

// An input that is an object with declared properties is a settings group: it is there when
// nobody wrote it, so an expression reads its fields without a test. A group that declares
// enabledByDefault is a feature, which its boolean field "enabled" switches
// (go-kure/launcher#2072). Only an input is either: what is below an input stays as written.

// switchField is the field that switches a feature (oam.PropertySchema.EnabledByDefault).
const switchField = "enabled"

// isSettingsGroup reports whether s, the schema of an input, is a settings group.
func isSettingsGroup(s oam.PropertySchema) bool {
	return s.Type == oam.PropertyTypeObject && len(s.Properties) > 0
}

// checkSettingsGroup refuses an input that declares enabledByDefault and cannot be a
// feature, and a field "enabled" the author declared on a group.
func checkSettingsGroup(path string, s oam.PropertySchema) error {
	_, declared := s.Properties[switchField]
	switchPath := path + ".properties." + switchField
	if s.EnabledByDefault == nil {
		if declared && s.Type == oam.PropertyTypeObject {
			return invalid(switchPath, "%q is the switch of a feature, and this input declares no enabledByDefault: declare it, or name the field otherwise", switchField)
		}
		return nil
	}
	switch {
	case s.Type != oam.PropertyTypeObject:
		return invalid(path, "enabledByDefault is only for an object")
	case s.AdditionalProperties || s.AdditionalPropertiesSchema != nil || len(s.Properties) == 0:
		return invalid(path, "enabledByDefault is only for an object with declared fields, not for a map or an open object")
	case s.Default != nil:
		return invalid(path, "default and enabledByDefault are both set, want one: %q switches a feature", switchField)
	case s.Required:
		return invalid(path, "required and enabledByDefault are both set, want one: a feature is written to switch it or to set a field")
	case declared:
		return invalid(switchPath, "enabledByDefault adds this field: do not declare it")
	}
	return nil
}

// expandSettingsGroup returns s, the checked schema of an input, as the engine reads it and
// the model publishes it. A feature gets its field "enabled", and a required field of it
// becomes required while "enabled" is true. A group with a required field is itself required,
// because an unwritten one would lack that field. The one kind that is not is a feature that
// is off unless switched on: unwritten, it needs none of its fields.
func expandSettingsGroup(s oam.PropertySchema) oam.PropertySchema {
	if s.EnabledByDefault == nil {
		if isSettingsGroup(s) && s.Default == nil && slices.ContainsFunc(slices.Collect(maps.Values(s.Properties)), isRequired) {
			s.Required = true
		}
		return s
	}
	on := *s.EnabledByDefault
	properties := make(map[string]oam.PropertySchema, len(s.Properties)+1)
	needsField := false
	for name, field := range s.Properties {
		if field.Required {
			field.Required = false
			field.RequiredWhen = &oam.RequiredWhen{Key: switchField, Equals: true}
			needsField = true
		}
		properties[name] = field
	}
	enabled := oam.PropertySchema{Type: oam.PropertyTypeBoolean, Description: "Switches this group of settings on or off."}
	if on {
		enabled.Default = true
	} else {
		// A written group says which it is.
		enabled.Required = true
	}
	properties[switchField] = enabled
	s.Properties = properties
	s.Required = on && needsField
	return s
}

func isRequired(s oam.PropertySchema) bool { return s.Required }
