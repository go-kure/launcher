package builtin

import (
	"reflect"
	"testing"
)

// The field list of a type is kept between calls, so what a caller writes into
// the list it got, an index included, does not reach the next caller.
func TestDecoderFields_CallerOwnsTheResult(t *testing.T) {
	typ := reflect.TypeFor[struct {
		Name string `json:"name"`
	}]()
	first := decoderFields(typ)
	first[0].key = "changed"
	first[0].index[0] = 99

	second := decoderFields(typ)
	if second[0].key != "name" || second[0].index[0] != 0 {
		t.Errorf("the next call returned key %q at index %v, want \"name\" at [0]", second[0].key, second[0].index)
	}
}
