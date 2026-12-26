package oam

import (
	"maps"
	"math"
	"reflect"
	"testing"
)

// nanFunc is a Go-built struct property holding a NaN and a nil func: reflect.DeepEqual
// finds it different from itself through the NaN, and the nil func must not make a
// comparison that forgives the NaN fail.
type nanFunc struct {
	N float64
	F func()
}

// shapeSpec is a Go-built property value with exported fields that hold a scalar, a
// slice, a map and a pointer.
type shapeSpec struct {
	Replicas int
	Tags     []string
	Opts     map[string]string
	Next     *shapeSpec
}

// shapePtr is a defined pointer type: a snapshot of it must keep the type.
type shapePtr *int

// shapeHidden holds its collection in an unexported field, which a snapshot cannot copy.
type shapeHidden struct {
	tags []string
}

// shapeFill runs rec.nestedFill the way fillComponentClasses does.
func shapeFill(rec *ownerRecorder, props, filled map[string]any) {
	rec.nestedFill(indexOf(props), filled, Source{Kind: SourceClass})
}

// The report compares values across a fill. Every shape a Go-built input can take in
// that comparison is one case here: a typed collection a handler normalizes (wholly or
// partly), a NaN, a struct with a nil func, and the same value in the other shape. An
// untouched value keeps its origin, whatever its shape became; a value the fill
// changed does not.
func TestProvenance_ValueShapesKeepOrigin(t *testing.T) {
	t.Run("nested filler", func(t *testing.T) {
		ptrA, ptrB := 1, 2
		authored := Source{Kind: SourceAuthored}
		filler := Source{Kind: SourceClass}
		cases := []struct {
			name          string
			props, filled map[string]any
			// seed is the recorded source of each leaf of props; nil means all authored.
			seed map[string]Source
			want map[string]Source
		}{
			{
				name:   "authored typed map expanded by the filler",
				props:  map[string]any{"opts": map[string]string{"mode": "mine"}},
				filled: map[string]any{"opts": map[string]any{"mode": "mine", "class": "ssd"}},
				want:   map[string]Source{"opts.mode": authored, "opts.class": filler},
			},
			{
				name:   "authored typed map, value changed by the filler",
				props:  map[string]any{"opts": map[string]string{"mode": "mine"}},
				filled: map[string]any{"opts": map[string]any{"mode": "theirs"}},
				want:   map[string]Source{"opts.mode": filler},
			},
			{
				name:   "authored nan struct with a nil func, no-op filler",
				props:  map[string]any{"s": nanFunc{N: math.NaN()}},
				filled: map[string]any{"s": nanFunc{N: math.NaN()}},
				want:   map[string]Source{"s": authored},
			},
			{
				name:   "authored nan scalar, no-op filler",
				props:  map[string]any{"threshold": math.NaN()},
				filled: map[string]any{"threshold": math.NaN()},
				want:   map[string]Source{"threshold": authored},
			},
			{
				name:   "authored untyped list returned typed",
				props:  map[string]any{"tags": []any{"a", "b"}},
				filled: map[string]any{"tags": []string{"a", "b"}},
				want:   map[string]Source{"tags": authored},
			},
			{
				name:   "authored typed list inside a partly normalized map",
				props:  map[string]any{"nested": map[string][]string{"zones": {"x"}}},
				filled: map[string]any{"nested": map[string]any{"zones": []string{"x"}, "extra": "e"}},
				want:   map[string]Source{"nested.zones": authored, "nested.extra": filler},
			},
			{
				// The leaves share a kind and a ref and differ in detail; the filler
				// returns the object in another shape without changing a value. The
				// source stays, the detail is no longer one answer.
				name:   "object of one source at two details returned typed",
				props:  map[string]any{"class": map[string]any{"a": "x", "b": "y"}},
				filled: map[string]any{"class": map[string]string{"a": "x", "b": "y"}},
				seed: map[string]Source{
					"class.a": {Kind: SourceClass, Ref: "fast", Detail: string(ClassDefaulted)},
					"class.b": {Kind: SourceClass, Ref: "fast"},
				},
				want: map[string]Source{"class": {Kind: SourceClass, Ref: "fast"}},
			},
			{
				name:   "object of two sources returned typed is the filler's",
				props:  map[string]any{"class": map[string]any{"a": "x", "b": "y"}},
				filled: map[string]any{"class": map[string]string{"a": "x", "b": "y"}},
				seed: map[string]Source{
					"class.a": {Kind: SourceClass, Ref: "fast"},
					"class.b": {Kind: SourceAuthored},
				},
				want: map[string]Source{"class": filler},
			},
			{
				name:   "authored map with a nan key, no-op filler",
				props:  map[string]any{"m": map[float64]string{math.NaN(): "v"}},
				filled: map[string]any{"m": map[float64]string{math.NaN(): "v"}},
				want:   map[string]Source{"m": authored},
			},
			{
				name:   "authored nan-key map of pointers, every pointee changed by the filler",
				props:  map[string]any{"m": map[float64]*int{math.NaN(): &ptrA, math.NaN(): &ptrA}},
				filled: map[string]any{"m": map[float64]*int{math.NaN(): &ptrB, math.NaN(): &ptrB}},
				want:   map[string]Source{"m": filler},
			},
			{
				name:   "authored map with a nan key, value changed by the filler",
				props:  map[string]any{"m": map[float64]string{math.NaN(): "v"}},
				filled: map[string]any{"m": map[float64]string{math.NaN(): "w"}},
				want:   map[string]Source{"m": filler},
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				rec := &ownerRecorder{entries: map[string]Source{}}
				if tc.seed != nil {
					maps.Copy(rec.entries, tc.seed)
				} else {
					rec.authored(tc.props)
				}
				shapeFill(rec, tc.props, tc.filled)
				if !reflect.DeepEqual(rec.entries, tc.want) {
					t.Fatalf("sources = %v, want %v", rec.entries, tc.want)
				}
			})
		}
	})
}

// A filler may change a Go-built value in place and hand the same value back. The
// snapshot taken before it ran must not move with it, so the change is seen through a
// pointer and through an exported struct field that holds a collection or a pointer.
func TestProvenance_InPlaceChangeKeepsOrigin(t *testing.T) {
	type tc struct {
		name string
		// setup returns the properties the filler is handed, the ones it returns, and
		// the in-place change it makes in between.
		setup   func() (props, filled map[string]any, mutate func())
		changed bool
	}
	cases := []tc{
		{"pointer to int, changed in place", func() (map[string]any, map[string]any, func()) {
			n := 1
			return map[string]any{"v": &n}, map[string]any{"v": &n}, func() { n = 2 }
		}, true},
		{"pointer to struct, scalar field changed", func() (map[string]any, map[string]any, func()) {
			p := &shapeSpec{Replicas: 1}
			return map[string]any{"v": p}, map[string]any{"v": p}, func() { p.Replicas = 3 }
		}, true},
		{"struct value, slice field changed in place", func() (map[string]any, map[string]any, func()) {
			v := shapeSpec{Tags: []string{"a"}}
			return map[string]any{"v": v}, map[string]any{"v": v}, func() { v.Tags[0] = "b" }
		}, true},
		{"struct value, map field changed in place", func() (map[string]any, map[string]any, func()) {
			v := shapeSpec{Opts: map[string]string{"k": "a"}}
			return map[string]any{"v": v}, map[string]any{"v": v}, func() { v.Opts["k"] = "b" }
		}, true},
		{"pointer to struct, slice field changed in place", func() (map[string]any, map[string]any, func()) {
			p := &shapeSpec{Tags: []string{"a"}}
			return map[string]any{"v": p}, map[string]any{"v": p}, func() { p.Tags[0] = "b" }
		}, true},
		{"pointer held in a map, pointee changed", func() (map[string]any, map[string]any, func()) {
			n := 1
			return map[string]any{"m": map[string]*int{"k": &n}}, map[string]any{"m": map[string]*int{"k": &n}}, func() { n = 2 }
		}, true},
		{"pointer cycle, field changed through the cycle", func() (map[string]any, map[string]any, func()) {
			p := &shapeSpec{Replicas: 1}
			p.Next = p
			return map[string]any{"v": p}, map[string]any{"v": p}, func() { p.Next.Replicas = 2 }
		}, true},
		{"pointer to int, untouched", func() (map[string]any, map[string]any, func()) {
			n := 1
			return map[string]any{"v": &n}, map[string]any{"v": &n}, func() {}
		}, false},
		{"pointer to struct, untouched", func() (map[string]any, map[string]any, func()) {
			p := &shapeSpec{Replicas: 1, Tags: []string{"a"}, Opts: map[string]string{"k": "a"}}
			return map[string]any{"v": p}, map[string]any{"v": p}, func() {}
		}, false},
		{"pointer cycle, untouched", func() (map[string]any, map[string]any, func()) {
			p := &shapeSpec{Replicas: 1}
			p.Next = p
			return map[string]any{"v": p}, map[string]any{"v": p}, func() {}
		}, false},
		{"pointer replaced by another with an equal value", func() (map[string]any, map[string]any, func()) {
			a, b := 1, 1
			return map[string]any{"v": &a}, map[string]any{"v": &b}, func() {}
		}, false},
		{"pointer replaced by one with a different value", func() (map[string]any, map[string]any, func()) {
			a, b := 1, 2
			return map[string]any{"v": &a}, map[string]any{"v": &b}, func() {}
		}, true},
		{"defined pointer type, untouched", func() (map[string]any, map[string]any, func()) {
			n := 1
			return map[string]any{"v": shapePtr(&n)}, map[string]any{"v": shapePtr(&n)}, func() {}
		}, false},
		{"defined pointer type, pointee changed in place", func() (map[string]any, map[string]any, func()) {
			n := 1
			return map[string]any{"v": shapePtr(&n)}, map[string]any{"v": shapePtr(&n)}, func() { n = 2 }
		}, true},
		{"defined pointer type returned as a plain pointer to an equal value", func() (map[string]any, map[string]any, func()) {
			n := 1
			return map[string]any{"v": shapePtr(&n)}, map[string]any{"v": &n}, func() {}
		}, true},
		{"nan field in a pointee, untouched", func() (map[string]any, map[string]any, func()) {
			p := &nanFunc{N: math.NaN()}
			return map[string]any{"v": p}, map[string]any{"v": p}, func() {}
		}, false},
		{"struct with a nil pointer field, untouched", func() (map[string]any, map[string]any, func()) {
			v := shapeSpec{Replicas: 1}
			return map[string]any{"v": v}, map[string]any{"v": v}, func() {}
		}, false},
		{
			// The documented limit: an unexported field is not copied, so a change to
			// what it holds in place reads as no change.
			"unexported slice field changed in place (documented limit)",
			func() (map[string]any, map[string]any, func()) {
				v := shapeHidden{tags: []string{"a"}}
				return map[string]any{"v": v}, map[string]any{"v": v}, func() { v.tags[0] = "b" }
			}, false,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			props, filled, mutate := c.setup()
			rec := &ownerRecorder{entries: map[string]Source{}}
			rec.authored(props)
			before := indexOf(props)
			mutate()
			rec.nestedFill(before, filled, Source{Kind: SourceClass})
			want := SourceAuthored
			if c.changed {
				want = SourceClass
			}
			if len(rec.entries) != 1 {
				t.Fatalf("sources = %v, want one leaf", rec.entries)
			}
			for path, src := range rec.entries {
				if src.Kind != want {
					t.Fatalf("sources[%s] = %q, want %q", path, src.Kind, want)
				}
			}
		})
	}
}
