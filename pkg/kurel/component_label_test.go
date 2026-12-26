package kurel

import (
	"reflect"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// The component label of a package build is the id of the entry that gave the
// object, whatever the component is named. The elements of one forEach share it.
func TestBuild_ComponentLabelIsTheEntryID(t *testing.T) {
	doc := buildPkgHead + "  components:\n" +
		strings.Replace(buildWeb("web", ""), "type: webservice@v1", "name: shop-front\n      type: webservice@v1", 1) +
		strings.Replace(buildWeb("job", ""), "type: webservice@v1",
			"name: \"shop-${ n }\"\n      forEach: {in: \"${ ['a', 'b'] }\", as: n}\n      type: webservice@v1", 1)
	got := map[string]string{}
	for _, o := range mustBuild(t, buildInput(t, doc)).Objects {
		if (*o).GetObjectKind().GroupVersionKind().Kind != "Deployment" {
			continue
		}
		got[(*o).GetName()] = (*o).GetLabels()["app.kubernetes.io/component"] + " " + (*o).GetLabels()["launcher.gokure.dev/component"]
	}
	want := map[string]string{"shop-front": "web shop-front", "shop-a": "job shop-a", "shop-b": "job shop-b"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("component labels (plain, selector) = %v, want %v", got, want)
	}
}

// An id that no label value can be gives way to the component's name.
func TestBuild_ComponentLabelFallsBackToTheName(t *testing.T) {
	doc := buildPkgHead + "  components:\n" +
		strings.Replace(buildWeb("_worker", ""), "type: webservice@v1", "name: worker\n      type: webservice@v1", 1)
	got := ""
	for _, o := range mustBuild(t, buildInput(t, doc)).Objects {
		if (*o).GetObjectKind().GroupVersionKind().Kind == "Deployment" {
			got = (*o).GetLabels()["app.kubernetes.io/component"]
		}
	}
	if got != "worker" {
		t.Errorf("component label = %q, want worker", got)
	}
}

// An app.yaml has no component id: the field is never authored.
func TestParse_ComponentIDIsNeverAuthored(t *testing.T) {
	doc := strings.Replace(oneComponent("web", "webservice", "{image: \"ghcr.io/example/api:v1\", port: 8080}"),
		"type: webservice", "id: other\n      type: webservice", 1)
	if !strings.Contains(doc, "id: other") {
		t.Fatalf("the document holds no id:\n%s", doc)
	}
	_, err := oam.ParseWithExtraTypes([]byte(doc), nil, NewBuiltinTransformer().LowerableTypes())
	if err == nil || !strings.Contains(err.Error(), "field id not found") {
		t.Errorf("err = %v, want the refusal of an unknown field", err)
	}
}
