package oam_test

import (
	stderrors "errors"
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

// Keys under a tag of their own read as text too, and ReadAuthored alone refuses two keys of one
// text, without a decoder to do it.
func TestReadAuthoredRefusesEveryKeyOfOneText(t *testing.T) {
	for _, doc := range []string{
		"{!local a: first, !!binary YQ==: second}",
		"{1: a, '1': b}",
		"{2026-01-01: a, '2026-01-01': b}",
		// yaml.v3 merges at `<<` only, whatever tag another key carries
		"{!!merge a: first, !!binary YQ==: second}",
		"{a: first, a: second}",
		// the decoder skips the entry of a null key, so it sees no duplicate in it
		"{null: {a: first, a: second}, keep: value}",
		// an alias of a `<<` scalar is an ordinary key, which merges nothing
		`{anchor: &m <<, m: {*m : first, "<<": second}}`,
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

// The tree can be written out and read again: an alias of an anchored key that is rewritten keeps
// the number it named.
func TestReadAuthoredTreeCanBeWritten(t *testing.T) {
	var n yaml.Node
	if err := yaml.Unmarshal([]byte("{&n 1: x, a: *n, b: [*n]}"), &n); err != nil {
		t.Fatal(err)
	}
	if _, err := oam.ReadAuthored(&n); err != nil {
		t.Fatal(err)
	}
	out, err := yaml.Marshal(&n)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := yaml.Unmarshal(out, &got); err != nil {
		t.Fatalf("%v:\n%s", err, out)
	}
	if got["1"] != "x" || got["a"] != 1 || got["b"].([]any)[0] != 1 {
		t.Errorf("got %#v from:\n%s", got, out)
	}
}

// A !!binary key is compared by the text it decodes to, also beside a key that writes the same
// characters as its base64.
func TestDecodeAuthoredKeepsABinaryKeyApartFromItsBase64(t *testing.T) {
	var v map[string]any
	if err := oam.DecodeAuthored([]byte("{&n 1234: anchor, m: {*n : first, !!binary 1234: second}}"), &v); err != nil {
		t.Fatal(err)
	}
	m, ok := v["m"].(map[string]any)
	if !ok || len(m) != 2 || m["1234"] != "first" {
		t.Errorf("got %#v, want two entries", v["m"])
	}
}

// A !!binary key that decodes to a spelling of null stays apart from a null key, which has no
// text.
func TestDecodeAuthoredKeepsABinaryNullApartFromANullKey(t *testing.T) {
	var v map[string]any
	if err := oam.DecodeAuthored([]byte("{d: 2026-01-01, null: ignored, !!binary bnVsbA==: kept}"), &v); err != nil {
		t.Fatal(err)
	}
	if v["null"] != "kept" || v["d"] != "2026-01-01" {
		t.Errorf("got %#v", v)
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

// A refusal of two keys names its line in a parse error, as a type error does.
func TestParseErrorOfTwoKeysHasItsLine(t *testing.T) {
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
        !!binary YQ==: second
`))
	var parse *errors.ParseError
	if !stderrors.As(err, &parse) || parse.Line != 11 {
		t.Errorf("got %v, want a parse error at line 11", err)
	}
}
