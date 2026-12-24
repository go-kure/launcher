package oam_test

import (
	"io"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

func TestDecodeAuthored(t *testing.T) {
	cases := []struct {
		name, doc string
		want      any
	}{
		{"a date", "a: 2026-01-01", map[string]any{"a": "2026-01-01"}},
		{
			"a time with an offset", "a: [2026-03-28T00:00:00+01:00]",
			map[string]any{"a": []any{"2026-03-28T00:00:00+01:00"}},
		},
		{"a tagged time", "a: !!timestamp '2026-01-01'", map[string]any{"a": "2026-01-01"}},
		{"a date key", "2026-01-01: x", map[string]any{"2026-01-01": "x"}},
		{
			"number and boolean keys", "{8080: a, 0x10: b, 1.0: c, True: d, 010: e, '8': f}",
			map[string]any{"8080": "a", "0x10": "b", "1.0": "c", "True": "d", "010": "e", "8": "f"},
		},
		{"number values", "{a: 8080, b: true, c: 1.5}", map[string]any{"a": 8080, "b": true, "c": 1.5}},
		{"an alias of a date as a value", "{a: &d 2026-01-01, b: *d}", map[string]any{"a": "2026-01-01", "b": "2026-01-01"}},
		{
			"an alias of a date as a key", "{a: &d 2026-01-01, b: {*d : x}}",
			map[string]any{"a": "2026-01-01", "b": map[string]any{"2026-01-01": "x"}},
		},
		{
			"a date key read again as a value", "{&d 2026-01-01 : x, b: *d}",
			map[string]any{"2026-01-01": "x", "b": "2026-01-01"},
		},
		{
			"an alias of a number as a key", "{a: &n 8080, b: {*n : x}}",
			map[string]any{"a": 8080, "b": map[string]any{"8080": "x"}},
		},
		{
			"a merge key", "{m: &m {1: x}, n: {<<: *m, y: 2026-01-01}}",
			map[string]any{"m": map[string]any{"1": "x"}, "n": map[string]any{"1": "x", "y": "2026-01-01"}},
		},
		{"a null key", "{~: 1}", map[any]any{nil: 1}},
		{"no document", "", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got any
			if err := oam.DecodeAuthored([]byte(tc.doc), &got); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestDecodeAuthoredRefuses(t *testing.T) {
	cases := []struct{ name, doc, want string }{
		{"a binary key equal to a plain one", "a: 1\n!!binary YQ==: 2\n", `line 2: duplicate mapping key "a"`},
		{"an alias of a key beside its text", "a: &n 8080\nb:\n  *n : x\n  '8080': y\n", `b: line 4: duplicate mapping key "8080"`},
		{"keys deep down, named by their path", "a:\n- {!!binary Yg==: {c: 1, !!binary Yw==: 2}}\n", `a[0].b: line 2: duplicate mapping key "c"`},
		{"a number and its text", "{1: a, '1': b}", "already defined"},
		{"a time that is none", "a: !!timestamp nope", "nope"},
		{"a number that is none", "a: !!int x", "!!int"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got any
			err := oam.DecodeAuthored([]byte(tc.doc), &got)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got %v, want an error with %q", err, tc.want)
			}
		})
	}
}

// The strict decode still refuses an unknown field and names the line of a type error, and every
// document of a stream is read.
func TestAuthoredDecoder(t *testing.T) {
	type doc struct {
		A map[string]any `yaml:"a"`
	}
	dec := oam.NewAuthoredDecoder([]byte("a: {d: 2026-01-01}\n---\na: {8080: x}\n---\nb: 2026-01-01\n"))
	want := []map[string]any{{"d": "2026-01-01"}, {"8080": "x"}}
	for _, w := range want {
		var got doc
		if err := dec.Decode(&got); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got.A, w) {
			t.Errorf("got %#v, want %#v", got.A, w)
		}
	}
	var last doc
	err := dec.Decode(&last)
	var typed *yaml.TypeError
	if !errors.As(err, &typed) || !strings.Contains(err.Error(), "line 5: field b not found") {
		t.Errorf("got %v, want the unknown field with its line", err)
	}

	empty := oam.NewAuthoredDecoder(nil)
	if err := empty.Decode(&last); !errors.Is(err, io.EOF) {
		t.Errorf("got %v, want io.EOF", err)
	}
}
