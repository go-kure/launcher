package builtin

import (
	"reflect"
	"testing"
)

// A key "<<" of a property map is an ordinary key: the strict decode writes it quoted, so it does
// not read back as a merge key.
func TestDecodeStrict_KeepsAMergeLikeKey(t *testing.T) {
	type target struct {
		Data map[string]string `yaml:"data"`
	}
	got, err := DecodeStrict[target](map[string]any{"data": map[string]any{"<<": "literal", "k": "<<"}})
	if err != nil {
		t.Fatalf("DecodeStrict: %v", err)
	}
	if want := map[string]string{"<<": "literal", "k": "<<"}; !reflect.DeepEqual(got.Data, want) {
		t.Errorf("got %v, want %v", got.Data, want)
	}
}
