package model

import (
	"maps"
	"reflect"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// filled records the maps the filling of one scope built, and for each the declared keys that
// hold null. Such a key is there for an expression to read, and is not written into a property:
// in an object the target leaves open, a null is a value of its own.
//
// A CEL map gives back the Go map it was made from, so a map an expression passes on is found
// again by its address. The record holds the map itself, so no other map takes that address
// while the record lives. A nil record holds nothing.
//
// The filling multiplies the defaults of the model by the items a component writes, and it runs
// before the budget of the build, so it has a limit of its own: left counts the values it may
// still build, and over says it needed more and stopped.
type filled struct {
	maps map[uintptr]filledMap
	left int
	over bool
}

type filledMap struct {
	m     map[string]any
	nulls map[string]struct{}
	// unwritten marks a settings group nobody wrote, which is written into a property only
	// where it holds a value.
	unwritten bool
}

// group is what an expression reads for the settings group of the schema s, v being what
// value gave for it. A group nobody wrote is there, unless it is required: a required one is
// refused before a build reads it. The switch of a feature reads its default.
func (f *filled) group(s oam.PropertySchema, v any) any {
	unwritten := v == nil
	if unwritten {
		if s.Required {
			return nil
		}
		v = f.value(s, map[string]any{}, false)
	}
	out, ok := v.(map[string]any)
	if !ok {
		return v
	}
	if on := s.EnabledByDefault; on != nil && out[switchField] == nil {
		out[switchField] = *on
		delete(f.nulls(out), switchField)
	}
	if unwritten {
		f.markUnwritten(out)
	}
	return out
}

// markUnwritten marks the recorded map m. A map with no filled null has no record, and holds
// a value, so it needs no mark.
func (f *filled) markUnwritten(m map[string]any) {
	if f == nil {
		return
	}
	key := reflect.ValueOf(m).Pointer()
	if entry, recorded := f.maps[key]; recorded {
		entry.unwritten = true
		f.maps[key] = entry
	}
}

// unwritten reports whether m is a settings group nobody wrote.
func (f *filled) unwritten(m any) bool {
	native, ok := m.(map[string]any)
	return f != nil && ok && f.maps[reflect.ValueOf(native).Pointer()].unwritten
}

// take counts one value, and is false once the limit is passed.
func (f *filled) take() bool {
	if f.left <= 0 {
		f.over = true
		return false
	}
	f.left--
	return true
}

// err refuses the scope of a filling that stopped at the limit: its inputs are not whole.
func (f *filled) err() error {
	if f == nil || !f.over {
		return nil
	}
	return errors.Errorf("%w: the inputs, filled with their defaults, hold more than %d values", ErrLimit, maxResultElements)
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
// is written. isDefault says that v is a part of a default.
func (f *filled) value(s oam.PropertySchema, v any, isDefault bool) any {
	if !f.take() {
		return nil
	}
	if oam.IsNullValue(v) {
		if s.Default == nil {
			return nil
		}
		v, isDefault = s.Default, true
	}
	switch x := v.(type) {
	case map[string]any:
		if len(s.Properties) == 0 && s.AdditionalPropertiesSchema == nil {
			return f.keep(x, isDefault)
		}
		out := make(map[string]any)
		nulls := map[string]struct{}{}
		set := func(key string, ks oam.PropertySchema) {
			out[key] = f.value(ks, x[key], isDefault)
			if out[key] == nil {
				nulls[key] = struct{}{}
			}
		}
		for key, e := range x {
			if f.over {
				break
			}
			if _, declared := s.Properties[key]; declared {
				continue
			}
			switch {
			case s.AdditionalPropertiesSchema == nil:
				// A key of a default counts here too, as what keep copies below it does.
				if isDefault && !f.take() {
					continue
				}
				out[key] = f.keep(e, isDefault)
			// Validation removes a null under a value schema before a build reads it.
			case !oam.IsNullValue(e):
				set(key, *s.AdditionalPropertiesSchema)
			}
		}
		for key, ks := range s.Properties {
			if f.over {
				break
			}
			set(key, ks)
		}
		f.record(out, nulls)
		return out
	case []any:
		if s.Items == nil {
			return f.keep(x, isDefault)
		}
		out := []any{}
		for _, e := range x {
			if f.over {
				break
			}
			out = append(out, f.value(*s.Items, e, isDefault))
		}
		return out
	}
	return v
}

// keep is a value that the schema fills no further. A part of a default is copied, so that
// nothing writes the schema, and the copy counts.
func (f *filled) keep(v any, isDefault bool) any {
	if !isDefault {
		return v
	}
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any)
		for k, e := range x {
			if !f.take() {
				break
			}
			out[k] = f.keep(e, true)
		}
		return out
	case []any:
		out := []any{}
		for _, e := range x {
			if !f.take() {
				break
			}
			out = append(out, f.keep(e, true))
		}
		return out
	}
	return v
}
