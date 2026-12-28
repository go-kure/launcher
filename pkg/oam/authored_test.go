package oam_test

import (
	stderrors "errors"
	"io"
	"reflect"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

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
			"a merge key", "{m: &m {1: x}, n: {<<: *m, y: 2026-01-01}}",
			map[string]any{"m": map[string]any{"1": "x"}, "n": map[string]any{"1": "x", "y": "2026-01-01"}},
		},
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
		{"a tag on a key", "a: 1\n!!str b: 2\n", `line 2: mapping key "b" has a tag: write the key as plain or quoted text`},
		{"an alias as a key", "a: &n 8080\nb:\n  *n : x\n", `b: line 3: mapping key *n is an alias: write the key as plain or quoted text`},
		{"an anchor on a key, named by its path", "a:\n- {b: {&k c: 1}}\n", `a[0].b: line 2: mapping key "c" has an anchor: write the key as plain or quoted text`},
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

// ReadAuthored alone refuses two keys of one text, without a decoder to do it.
func TestReadAuthoredRefusesTwoKeysOfOneText(t *testing.T) {
	for _, doc := range []string{
		"{1: a, '1': b}",
		"{2026-01-01: a, '2026-01-01': b}",
		"{a: first, a: second}",
	} {
		var n yaml.Node
		if err := yaml.Unmarshal([]byte(doc), &n); err != nil {
			t.Fatal(err)
		}
		if _, err := oam.ReadAuthored(&n); err == nil || !strings.Contains(err.Error(), "duplicate mapping key") {
			t.Errorf("%s: got %v, want the refusal", doc, err)
		}
	}
}

// The tree can be written out and read again: a key that was made a string is one there too.
func TestReadAuthoredTreeCanBeWritten(t *testing.T) {
	var n yaml.Node
	if err := yaml.Unmarshal([]byte("{1: x, True: y, 2026-01-01: z}"), &n); err != nil {
		t.Fatal(err)
	}
	if _, err := oam.ReadAuthored(&n); err != nil {
		t.Fatal(err)
	}
	out, err := yaml.Marshal(&n)
	if err != nil {
		t.Fatal(err)
	}
	var got map[any]any
	if err := yaml.Unmarshal(out, &got); err != nil {
		t.Fatalf("%v:\n%s", err, out)
	}
	if want := (map[any]any{"1": "x", "True": "y", "2026-01-01": "z"}); !reflect.DeepEqual(got, want) {
		t.Errorf("got %#v from:\n%s", got, out)
	}
}

// After a document it refuses, the decoder goes on with the next one.
func TestAuthoredDecoderAfterAnError(t *testing.T) {
	dec := oam.NewAuthoredDecoder([]byte("bad: 2026-01-01\n---\na: 2026-02-02\n"))
	var first, second struct {
		A any `yaml:"a"`
	}
	if err := dec.Decode(&first); err == nil {
		t.Fatal("an unknown field was accepted")
	}
	if err := dec.Decode(&second); err != nil || second.A != "2026-02-02" {
		t.Errorf("got %#v, %v, want the second document", second.A, err)
	}
}

// A caller reads the line of a type error and of a refused key from the error itself, without
// knowing which YAML library decodes.
func TestAuthoredDecoder_ErrorsGiveTheirLine(t *testing.T) {
	cases := map[string]struct {
		in   string
		line int
	}{
		"type error":    {"a: x\nb:\n  - y\n", 3},
		"unknown field": {"a: x\nc: y\n", 2},
		"refused key":   {"a: x\nb: z\n~: y\n", 3},
		"list key":      {"<<: {}\n? [x]\n: y\n", 2},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			var doc struct{ A, B string }
			err := oam.NewAuthoredDecoder([]byte(tc.in)).Decode(&doc)
			var lined interface{ Line() int }
			if !stderrors.As(err, &lined) || lined.Line() != tc.line {
				t.Errorf("got %v, want an error at line %d", err, tc.line)
			}
		})
	}
}

// ownTypeError is a field whose decoder gives a type error that names no line.
type ownTypeError struct{}

func (ownTypeError) UnmarshalYAML(*yaml.Node) error {
	return &yaml.TypeError{Errors: []string{"expected a port"}}
}

// A type error with no line, from a caller's own UnmarshalYAML, gives no line, and not line 0.
func TestAuthoredDecoder_NoLineWithoutOne(t *testing.T) {
	var doc struct{ A ownTypeError }
	err := oam.NewAuthoredDecoder([]byte("a: x\n")).Decode(&doc)
	var typed *yaml.TypeError
	var lined interface{ Line() int }
	if !stderrors.As(err, &typed) || stderrors.As(err, &lined) {
		t.Errorf("got %#v, want a type error with no line", err)
	}
}

// A refused key names its line in a parse error, as a type error does.
func TestParseErrorOfARefusedKeyHasItsLine(t *testing.T) {
	_, err := oam.Parse([]byte(`apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: shop
spec:
  components:
    - name: web
      type: webservice
      properties:
        a: first
        !!str b: second
`))
	var parse *errors.ParseError
	if !stderrors.As(err, &parse) || parse.Line != 11 {
		t.Errorf("got %v, want a parse error at line 11", err)
	}
}
