package oam

import (
	"math"
	"reflect"
	"testing"
)

// The comparison used for leaves ends on a self-referential value and treats NaN as
// equal to NaN only where DeepEqual would otherwise find the values equal.
func TestProvenance_SameLeafValue(t *testing.T) {
	pa, pb := 1, 2
	cyc := make([]any, 2)
	cyc[0] = math.NaN()
	cyc[1] = cyc
	other := make([]any, 2)
	other[0] = math.NaN()
	other[1] = other

	cases := []struct {
		name string
		a, b any
		want bool
	}{
		{"nan scalars", math.NaN(), math.NaN(), true},
		{"nan float32", float32(math.NaN()), float32(math.NaN()), true},
		{"nan versus number", math.NaN(), 1.0, false},
		{"nan versus other type", math.NaN(), float32(math.NaN()), false},
		{"slice with nan", []float64{math.NaN(), 1}, []float64{math.NaN(), 1}, true},
		{"slice length differs", []float64{math.NaN()}, []float64{math.NaN(), 1}, false},
		{"map with nan", map[string]float64{"a": math.NaN()}, map[string]float64{"a": math.NaN()}, true},
		{"map key differs", map[string]float64{"a": math.NaN()}, map[string]float64{"b": math.NaN()}, false},
		{"any holding nan", []any{math.NaN()}, []any{math.NaN()}, true},
		{"cyclic with nan", cyc, other, true},
		{"cyclic differs", cyc, []any{math.NaN(), 1}, false},
		{"struct with nan and nil func", nanFunc{N: math.NaN()}, nanFunc{N: math.NaN()}, true},
		{"struct with nan and different func", nanFunc{N: math.NaN(), F: func() {}}, nanFunc{N: math.NaN()}, false},
		{"struct with nan and non-nil funcs", nanFunc{N: math.NaN(), F: func() {}}, nanFunc{N: math.NaN(), F: func() {}}, false},
		{"struct with nan, different number", nanFunc{N: math.NaN()}, nanFunc{N: 1}, false},
		{"map with a nan key", map[float64]string{math.NaN(): "v"}, map[float64]string{math.NaN(): "v"}, true},
		{"map with a nan key, value differs", map[float64]string{math.NaN(): "v"}, map[float64]string{math.NaN(): "w"}, false},
		{"map with a nan key against a number key", map[float64]string{math.NaN(): "v"}, map[float64]string{1: "v"}, false},
		{"map with two nan keys", map[float64]string{math.NaN(): "a", math.NaN(): "b"}, map[float64]string{math.NaN(): "b", math.NaN(): "a"}, true},
		{"map with two nan keys, one value differs", map[float64]string{math.NaN(): "a", math.NaN(): "b"}, map[float64]string{math.NaN(): "a", math.NaN(): "c"}, false},
		{
			// A failed match of one NaN-key entry must not leave its pointer pair behind as
			// equal for the next candidate.
			"nan keys with pointer values, different pointees",
			map[float64]*int{math.NaN(): &pa, math.NaN(): &pa},
			map[float64]*int{math.NaN(): &pb, math.NaN(): &pb},
			false,
		},
		{"nan keys with pointer values, same pointee", map[float64]*int{math.NaN(): &pa}, map[float64]*int{math.NaN(): &pa}, true},
		{"plain equal", "x", "x", true},
		{"plain differs", "x", "y", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := sameLeafValue(tc.a, tc.b); got != tc.want {
				t.Fatalf("sameLeafValue = %v, want %v", got, tc.want)
			}
		})
	}
}

// The leaf snapshot copies a sub-slice of an acyclic slice instead of sharing it: a
// later change to the original must not show through the copy.
func TestProvenance_SnapshotCopiesOverlappingSubSlice(t *testing.T) {
	s := make([]any, 2)
	s[0] = "v"
	s[1] = s[:1]

	c, ok := canonicalValue(s).([]any)
	if !ok || len(c) != 2 {
		t.Fatalf("canonicalValue = %#v, want a two-element []any", canonicalValue(s))
	}
	s[0] = "changed"
	sub, ok := c[1].([]any)
	if !ok || len(sub) != 1 || sub[0] != "v" || c[0] != "v" {
		t.Fatalf("snapshot after a change to the original = %#v, want [v [v]]", c)
	}
}

// A map or slice that contains itself is one leaf where the walk meets it again; the
// walk, the leaf snapshot and the origin comparison all end.
func TestProvenance_SelfReferentialValuesDoNotLoop(t *testing.T) {
	cyclicMap := map[string]any{"ok": "v"}
	cyclicMap["self"] = cyclicMap

	cyclicList := make([]any, 2)
	cyclicList[0] = "first"
	cyclicList[1] = cyclicList

	shared := map[string]any{"k": "v"}

	// Acyclic: the second element is a shorter slice of the same backing array, so both
	// have one address but are different values, and every leaf is reported.
	overlap := make([]any, 2)
	overlap[0] = "v"
	overlap[1] = overlap[:1]

	// Cyclic: the first element is a one-element slice of the array that holds it, so
	// the walk meets the same (address, length) again and stops there.
	selfSub := make([]any, 2)
	selfSub[0] = selfSub[:1]
	selfSub[1] = "w"

	cases := []struct {
		name      string
		value     any
		wantPaths []string
	}{
		{"map", map[string]any{"m": cyclicMap}, []string{"m.ok", "m.self"}},
		{"slice", map[string]any{"l": cyclicList}, []string{"l[0]", "l[1]"}},
		{"shared not cyclic", map[string]any{"a": shared, "b": shared}, []string{"a.k", "b.k"}},
		{"overlapping sub-slice is not a cycle", map[string]any{"l": overlap}, []string{"l[0]", "l[1][0]"}},
		{"self-containing sub-slice is a cycle", map[string]any{"l": selfSub}, []string{"l[0][0]", "l[1]"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			props := tc.value.(map[string]any)
			var seen []string
			eachLeaf("", props, func(path string, _ any) { seen = append(seen, path) })
			if !reflect.DeepEqual(seen, tc.wantPaths) {
				t.Fatalf("eachLeaf paths = %v, want %v", seen, tc.wantPaths)
			}

			rec := &ownerRecorder{entries: map[string]Source{}}
			rec.authored(props)
			rec.nestedFill(indexOf(props), props, Source{Kind: SourceClass})
			if len(rec.entries) != len(tc.wantPaths) {
				t.Fatalf("sources = %v, want %d entries", rec.entries, len(tc.wantPaths))
			}
			for _, p := range tc.wantPaths {
				if rec.entries[p].Kind != SourceAuthored {
					t.Fatalf("sources[%s] = %q, want authored", p, rec.entries[p].Kind)
				}
			}
		})
	}
}
