package oam_test

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// TestListKeyBesideAMergeIsRefused holds that a key that is a list or a mapping, in a mapping that
// has a merge key or is merged by one, is refused with its line by the readers of an Application and
// of a platform file, and is no panic (go-kure/launcher#2131).
func TestListKeyBesideAMergeIsRefused(t *testing.T) {
	const (
		app = "apiVersion: launcher.gokure.dev/v1alpha1\nkind: Application\nmetadata: {name: a}\n" +
			"spec:\n  components:\n    - {name: web, type: webservice, properties: %s}\n"
		profile = "apiVersion: launcher.gokure.dev/v1alpha1\nkind: ClusterProfile\nmetadata: {name: p}\n" +
			"spec:\n  facts:\n    custom: %s\n"
		spec = "apiVersion: launcher.gokure.dev/v1alpha1\nkind: ClusterProfile\nmetadata: {name: p}\n" +
			"spec: %s\n"
		why = "a key that is a list or a mapping cannot be read beside a merge key"
	)
	shapes := []struct{ name, value string }{
		{"a list key", "{? [image]: {type: string}, <<: {}}"},
		{"a list key, a merge with content", "{? [image]: x, <<: {a: b}}"},
		{"a mapping key", "{? {a: b}: x, <<: {}}"},
		{"a key that is an alias of a list", "{l: &l [a], x: {? *l : y, <<: {}}}"},
		{"inside the merged mapping", "{<<: {? [a]: b}}"},
		{"inside a merged mapping behind an alias", "{base: &b {? [a]: b}, x: {<<: *b}}"},
		{"inside a list of merges", "{<<: [{a: b}, {? [a]: b}]}"},
		{"below the top", "{x: [{y: {? [a]: b, <<: {}}}]}"},
	}
	readers := []struct {
		name, doc string
		line      int
		read      func([]byte) error
	}{
		{"Parse", app, 6, func(b []byte) error { _, err := oam.Parse(b); return err }},
		{"ParseClusterProfile", profile, 6, func(b []byte) error { _, err := oam.ParseClusterProfile(b); return err }},
		{"ParseClusterProfile at spec", spec, 4, func(b []byte) error { _, err := oam.ParseClusterProfile(b); return err }},
		{"DecodeAuthored into a map", "%s\n", 1, func(b []byte) error {
			var v map[string]any
			return oam.DecodeAuthored(b, &v)
		}},
	}
	for _, r := range readers {
		for _, tc := range shapes {
			t.Run(r.name+"/"+tc.name, func(t *testing.T) {
				err := noPanic(func() error { return r.read(fmt.Appendf(nil, r.doc, tc.value)) })
				want := fmt.Sprintf("line %d: %s", r.line, why)
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("err = %v, want one that holds %q", err, want)
				}
			})
		}
	}
}

// TestDecodeAfterAListKeyReadsTheNextDocument holds that the decoder stands at the next document
// after this refusal, as after a refused key.
func TestDecodeAfterAListKeyReadsTheNextDocument(t *testing.T) {
	dec := oam.NewAuthoredDecoder([]byte("{? [a]: b, <<: {}}\n---\n{c: d}\n"))
	var first, next, last map[string]any
	if err := noPanic(func() error { return dec.Decode(&first) }); err == nil {
		t.Fatalf("decoded %v", first)
	}
	if err := dec.Decode(&next); err != nil || next["c"] != "d" {
		t.Fatalf("next = %v, err = %v", next, err)
	}
	if err := dec.Decode(&last); !errors.Is(err, io.EOF) {
		t.Fatalf("err = %v, want io.EOF", err)
	}
}

// noPanic turns a panic of read into an error, so that one input that panics fails its own case.
func noPanic(read func() error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panicked: %v", r)
		}
	}()
	return read()
}
