package components

import (
	"maps"
	"slices"
	"sync"

	"github.com/go-kure/launcher/pkg/oam"
)

// A derived schema is built by reflection over a whole API type, and it is read
// often: at every build of the registry and several times for each component of
// a render. It depends on the kind alone, so it is built once per process and
// every reader gets a copy of it (go-kure/launcher#2069).

// schemaCache holds, by kind, the function that derives the kind's schema once.
var schemaCache sync.Map

// derivedSchema is a copy of the schema derive gives for kind. derive runs once
// per process.
func derivedSchema(kind string, derive func() map[string]oam.PropertySchema) map[string]oam.PropertySchema {
	once, ok := schemaCache.Load(kind)
	if !ok {
		once, _ = schemaCache.LoadOrStore(kind, sync.OnceValue(derive))
	}
	return cloneSchemas(once.(func() map[string]oam.PropertySchema)())
}

// cloneSchemas copies a map of schemas with every map, slice and pointer below
// it, so that no change to the copy reaches the original.
func cloneSchemas(in map[string]oam.PropertySchema) map[string]oam.PropertySchema {
	out := maps.Clone(in)
	for name, s := range out {
		out[name] = cloneSchema(s)
	}
	return out
}

func cloneSchema(s oam.PropertySchema) oam.PropertySchema {
	s.Types = slices.Clone(s.Types)
	s.Default = cloneValue(s.Default)
	s.Enum = slices.Clone(s.Enum)
	for i, v := range s.Enum {
		s.Enum[i] = cloneValue(v)
	}
	s.Properties = cloneSchemas(s.Properties)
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
		when.Equals = cloneValue(when.Equals)
		s.RequiredWhen = &when
	}
	if s.EnabledByDefault != nil {
		on := *s.EnabledByDefault
		s.EnabledByDefault = &on
	}
	return s
}

func cloneSchemaPointer(s *oam.PropertySchema) *oam.PropertySchema {
	if s == nil {
		return nil
	}
	c := cloneSchema(*s)
	return &c
}

// cloneValue copies the value of a Default, an Enum entry or an Equals. These
// are scalars, or lists and maps of them as a document decodes them.
func cloneValue(v any) any {
	switch t := v.(type) {
	case []any:
		out := slices.Clone(t)
		for i := range out {
			out[i] = cloneValue(out[i])
		}
		return out
	case map[string]any:
		out := maps.Clone(t)
		for k := range out {
			out[k] = cloneValue(out[k])
		}
		return out
	case []string:
		return slices.Clone(t)
	case map[string]string:
		return maps.Clone(t)
	}
	return v
}
