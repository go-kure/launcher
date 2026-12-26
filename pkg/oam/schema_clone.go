package oam

import (
	"maps"
	"slices"
)

// Clone copies s with every map, slice and pointer below it, so that no change
// to the copy reaches the original. The values of a Default, an Enum entry and an
// Equals are copied where they are lists and maps as a document decodes them.
func (s PropertySchema) Clone() PropertySchema {
	s.Types = slices.Clone(s.Types)
	s.Default = cloneSchemaValue(s.Default)
	s.Enum = slices.Clone(s.Enum)
	for i, v := range s.Enum {
		s.Enum[i] = cloneSchemaValue(v)
	}
	s.Properties = maps.Clone(s.Properties)
	for name, child := range s.Properties {
		s.Properties[name] = child.Clone()
	}
	s.Items = cloneSchemaPointer(s.Items)
	s.AdditionalPropertiesSchema = cloneSchemaPointer(s.AdditionalPropertiesSchema)
	s.Exclusive = slices.Clone(s.Exclusive)
	for i := range s.Exclusive {
		s.Exclusive[i].Keys = slices.Clone(s.Exclusive[i].Keys)
	}
	s.AtLeastOne = slices.Clone(s.AtLeastOne)
	for i := range s.AtLeastOne {
		s.AtLeastOne[i].Keys = slices.Clone(s.AtLeastOne[i].Keys)
	}
	s.GatedPaths = maps.Clone(s.GatedPaths)
	s.ValueGatedPaths = maps.Clone(s.ValueGatedPaths)
	for path, gates := range s.ValueGatedPaths {
		s.ValueGatedPaths[path] = maps.Clone(gates)
	}
	s.ValueGates = maps.Clone(s.ValueGates)
	s.BoundedBy = slices.Clone(s.BoundedBy)
	s.Of = slices.Clone(s.Of)
	if s.RequiredWhen != nil {
		when := *s.RequiredWhen
		when.Equals = cloneSchemaValue(when.Equals)
		s.RequiredWhen = &when
	}
	if s.EnabledByDefault != nil {
		on := *s.EnabledByDefault
		s.EnabledByDefault = &on
	}
	return s
}

func cloneSchemaPointer(s *PropertySchema) *PropertySchema {
	if s == nil {
		return nil
	}
	c := s.Clone()
	return &c
}

// cloneSchemaValue copies the value of a Default, an Enum entry or an Equals.
// These are scalars, or lists and maps of them as a document decodes them.
func cloneSchemaValue(v any) any {
	switch t := v.(type) {
	case []any:
		out := slices.Clone(t)
		for i := range out {
			out[i] = cloneSchemaValue(out[i])
		}
		return out
	case map[string]any:
		out := maps.Clone(t)
		for k := range out {
			out[k] = cloneSchemaValue(out[k])
		}
		return out
	case []string:
		return slices.Clone(t)
	case map[string]string:
		return maps.Clone(t)
	}
	return v
}
