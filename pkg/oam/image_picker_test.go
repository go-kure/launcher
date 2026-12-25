package oam

import "testing"

// namingRule picks an image named after the type it is handed.
type namingRule struct{ stubComponentLoweringRule }

func (namingRule) PickedImage(comp *Component) (string, error) { return comp.Type + ":1", nil }

// A rule is handed its component under the name it is registered under, as the
// output query and the build hand it, whatever identity the document writes.
func TestPickedImage(t *testing.T) {
	tr := NewTransformer(nil, nil)
	tr.RegisterComponentLowering(namingRule{stubComponentLoweringRule{typ: "gadget"}})
	tr.RegisterComponentLowering(stubComponentLoweringRule{typ: "widget"})
	if err := tr.DeclareComponentTypes(map[string]TypeID{"gadget": mustID(t, "gadget.acme.example@v1.2")}); err != nil {
		t.Fatal(err)
	}
	for typ, want := range map[string]string{
		"gadget":                   "gadget:1",
		"gadget.acme.example@v1.2": "gadget:1",
		"widget":                   "",
		"unknown":                  "",
	} {
		comp := &Component{Name: "a", Type: typ}
		got, err := tr.PickedImage(comp)
		if err != nil || got != want {
			t.Errorf("PickedImage(%s) = %q, %v; want %q", typ, got, err, want)
		}
		if comp.Type != typ {
			t.Errorf("PickedImage(%s) rewrote the type to %q", typ, comp.Type)
		}
	}
	if got, err := tr.PickedImage(nil); err != nil || got != "" {
		t.Errorf("PickedImage(nil) = %q, %v", got, err)
	}
}
