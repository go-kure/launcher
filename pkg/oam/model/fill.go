package model

import (
	"maps"
	"reflect"

	"github.com/go-kure/launcher/pkg/oam"
)

// filled records the maps the filling of one scope built, and for each the declared keys that
// hold null. Such a key is there for an expression to read, and is not written into a property:
// in an object the target leaves open, a null is a value of its own.
//
// A CEL map gives back the Go map it was made from, so a map an expression passes on is found
// again by its address. The record holds the map itself, so no other map takes that address
// while the record lives. A nil record holds nothing.
type filled struct {
	maps map[uintptr]filledMap
}

type filledMap struct {
	m     map[string]any
	nulls map[string]struct{}
}

func (f *filled) record(m map[string]any, nulls map[string]struct{}) {
	if f == nil || len(nulls) == 0 {
		return
	}
	if f.maps == nil {
		f.maps = map[uintptr]filledMap{}
	}
	f.maps[reflect.ValueOf(m).Pointer()] = filledMap{m: m, nulls: nulls}
}

// clone is a record that an expansion adds to without changing f, so that a Scope can be used
// again and by two callers at once.
func (f *filled) clone() *filled {
	if f == nil {
		return nil
	}
	return &filled{maps: maps.Clone(f.maps)}
}

// nulls gives the keys recorded for m.
func (f *filled) nulls(m any) map[string]struct{} {
	native, ok := m.(map[string]any)
	if f == nil || !ok {
		return nil
	}
	return f.maps[reflect.ValueOf(native).Pointer()].nulls
}

// value is what an expression reads for a value of the schema s written as v. A value that is
// absent or null takes the default, and is null without one. Below that, every declared property
// of an object is there, and so are those of the values of an open object with a value schema and
// of the items of a list. Whatever it fills is a new map or list: neither v nor the default of s
// is written.
func (f *filled) value(s oam.PropertySchema, v any) any {
	if oam.IsNullValue(v) {
		if s.Default == nil {
			return nil
		}
		v = copyValue(s.Default)
	}
	switch x := v.(type) {
	case map[string]any:
		if len(s.Properties) == 0 && s.AdditionalPropertiesSchema == nil {
			return x
		}
		out := make(map[string]any, max(len(x), len(s.Properties)))
		nulls := map[string]struct{}{}
		set := func(key string, ks oam.PropertySchema) {
			out[key] = f.value(ks, x[key])
			if out[key] == nil {
				nulls[key] = struct{}{}
			}
		}
		for key, e := range x {
			if _, declared := s.Properties[key]; declared {
				continue
			}
			switch {
			case s.AdditionalPropertiesSchema == nil:
				out[key] = e
			// Validation removes a null under a value schema before a build reads it.
			case !oam.IsNullValue(e):
				set(key, *s.AdditionalPropertiesSchema)
			}
		}
		for key, ks := range s.Properties {
			set(key, ks)
		}
		f.record(out, nulls)
		return out
	case []any:
		if s.Items == nil {
			return x
		}
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = f.value(*s.Items, e)
		}
		return out
	}
	return v
}

// copyValue copies the maps and lists of a default.
func copyValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = copyValue(e)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = copyValue(e)
		}
		return out
	}
	return v
}
