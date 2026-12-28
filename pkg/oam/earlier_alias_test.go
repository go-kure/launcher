package oam_test

import (
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// TestAnAliasOfAnEarlierDocumentIsRefused holds that an alias names an anchor of its own document.
// yaml.v3 keeps the anchors for the whole stream, so an alias could bring into a document what no
// check of that document reads: a panic, or a key that is dropped (go-kure/launcher#2131).
func TestAnAliasOfAnEarlierDocumentIsRefused(t *testing.T) {
	cases := []struct {
		name, data string
		skip       bool   // pass over the first document with Skip
		first      string // what the first document draws, empty for none
		line       string
	}{
		{name: "after a list key was refused", data: "bad: &x\n  ? [a]\n  : b\n  <<: {}\n---\nagain: *x\n", first: "a key that is a list or a mapping", line: "line 6"},
		{name: "after a dropped key was refused", data: "bad: &x\n  <<: {\"<<\": lost}\n---\nagain: *x\n", first: `the key "<<" of a merged mapping`, line: "line 4"},
		{name: "after Skip", data: "a: &x 1\n---\nb: *x\n", skip: true, line: "line 3"},
		{name: "after a good document", data: "a: &x 1\n---\nb: *x\n", line: "line 3"},
		{name: "under a merge", data: "a: &x {k: v}\n---\nb: {<<: *x}\n", line: "line 3"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dec := oam.NewAuthoredDecoder([]byte(tc.data))
			var first, next map[string]any
			var err error
			if tc.skip {
				err = dec.Skip()
			} else {
				err = noPanic(func() error { return dec.Decode(&first) })
			}
			if tc.first == "" && err != nil || tc.first != "" && (err == nil || !strings.Contains(err.Error(), tc.first)) {
				t.Fatalf("first document: err = %v, want %q", err, tc.first)
			}
			err = noPanic(func() error { return dec.Decode(&next) })
			want := tc.line + ": the alias *x names an anchor of an earlier document"
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("next = %v, err = %v, want one that holds %q", next, err, want)
			}
		})
	}
}

// TestAnAliasIntoATypedFieldDoesNotPanic is the first case above where the destination says what
// the alias holds: the decode then reaches the merge, and panicked.
func TestAnAliasIntoATypedFieldDoesNotPanic(t *testing.T) {
	dec := oam.NewAuthoredDecoder([]byte("bad: &x\n  ? [a]\n  : b\n  <<: {}\n---\nagain: *x\n"))
	var first map[string]any
	if err := noPanic(func() error { return dec.Decode(&first) }); err == nil {
		t.Fatalf("decoded %v", first)
	}
	var next map[string]map[string]any
	err := noPanic(func() error { return dec.Decode(&next) })
	if want := "line 6: the alias *x names an anchor of an earlier document"; err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("next = %v, err = %v, want one that holds %q", next, err, want)
	}
}

// TestAnAnchorNamedAgainIsOfItsOwnDocument holds that the rule is about the node an alias names,
// not about its name.
func TestAnAnchorNamedAgainIsOfItsOwnDocument(t *testing.T) {
	dec := oam.NewAuthoredDecoder([]byte("a: &x 1\n---\nb: &x 2\nc: *x\n"))
	var first, next map[string]any
	if err := dec.Decode(&first); err != nil {
		t.Fatal(err)
	}
	if err := dec.Decode(&next); err != nil || next["c"] != 2 {
		t.Fatalf("next = %v, err = %v", next, err)
	}
}

// TestAnAliasInsideItsOwnAnchorEndsAsBefore holds that a node that holds itself is still the
// error of the YAML library.
func TestAnAliasInsideItsOwnAnchorEndsAsBefore(t *testing.T) {
	var v map[string]any
	err := noPanic(func() error { return oam.DecodeAuthored([]byte("a: &x {b: *x}\n"), &v) })
	if err == nil || !strings.Contains(err.Error(), "anchor 'x' value contains itself") {
		t.Fatalf("err = %v", err)
	}
}
