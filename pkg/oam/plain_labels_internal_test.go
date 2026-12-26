package oam

import "testing"

// Where neither the id nor the name can be a label value, there is no component
// label. A package build cannot give such a name, so this is asked here.
func TestPlainLabels_NoLabelWhereNeitherIDNorNameFits(t *testing.T) {
	plain := plainLabels{ids: map[string]string{"_name": "_id", "web": "_id"}}
	for name, want := range map[string]string{"_name": "", "web": "web"} {
		object, pod := plain.of(name)
		if object[plainLabelComponent] != want || pod[plainLabelComponent] != want {
			t.Errorf("of(%q): component label = %q on objects, %q on pods, want %q", name, object[plainLabelComponent], pod[plainLabelComponent], want)
		}
	}
}
