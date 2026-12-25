package components_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

// A required string that the schema declares by hand takes an unquoted date,
// read from YAML as a build reads it.
func TestPublishNestedRequired_UnquotedDateIsItsText(t *testing.T) {
	app, err := oam.Parse([]byte(`apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: nightly
spec:
  components:
  - name: nightly
    type: garage-bucket
    properties:
      clusterRef:
        name: 2026-12-24
`))
	if err != nil {
		t.Fatal(err)
	}
	h := &components.GarageBucketHandler{}
	checked, err := oam.NewTransformer(map[string]oam.ComponentHandler{"garage-bucket": h}, nil).ValidateAuthoredProperties(app)
	if err != nil {
		t.Fatal(err)
	}
	objs, err := policyFreeTransform("garage-bucket", h, nil, checked.Spec.Components[0])
	if err != nil {
		t.Fatal(err)
	}
	got, err := json.Marshal(objs)
	if err != nil {
		t.Fatal(err)
	}
	if want := `"clusterRef":{"name":"2026-12-24"}`; !strings.Contains(string(got), want) {
		t.Errorf("builds\n%s\nwant it to hold\n%s", got, want)
	}
}
