package shipped_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/go-kure/launcher/pkg/oam/jsonschema"
	"github.com/go-kure/launcher/pkg/oam/shipped"
)

// The JSON Schema of a feature is a published contract: a consumer builds a form from it
// (go-kure/launcher#2072). This pins the whole object of one shipped feature, the workload
// model's volume, so that a later change of its shape is seen.
func TestWorkloadVolumePublishedSchema(t *testing.T) {
	const want = `{
	  "type": "object",
	  "additionalProperties": false,
	  "x-launcher-enabled-by-default": false,
	  "properties": {
	    "enabled": {"type": "boolean", "description": "Switches this group of settings on or off."},
	    "size": {"type": "string"},
	    "mountPath": {"type": "string"},
	    "backup": {
	      "type": "object",
	      "additionalProperties": false,
	      "properties": {"schedule": {"type": "string"}, "repository": {"type": "string"}},
	      "required": ["repository", "schedule"]
	    }
	  },
	  "required": ["enabled"],
	  "allOf": [
	    {
	      "if": {"properties": {"enabled": {"const": true}}, "required": ["enabled"]},
	      "then": {"properties": {"mountPath": {"not": {"type": "null"}}}, "required": ["mountPath"]}
	    },
	    {
	      "if": {"properties": {"enabled": {"const": true}}, "required": ["enabled"]},
	      "then": {"properties": {"size": {"not": {"type": "null"}}}, "required": ["size"]}
	    }
	  ]
	}`

	tr := scopeTransformer(t)
	if _, err := shipped.Load(tr); err != nil {
		t.Fatal(err)
	}
	inputs := tr.HandlerSchemas().Components["workload.launcher.gokure.dev@v1.0.0"]
	object, err := jsonschema.Object(inputs, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(object)
	if err != nil {
		t.Fatal(err)
	}
	var whole struct {
		Properties map[string]any `json:"properties"`
		Required   []string       `json:"required"`
	}
	var got, expected any
	if err := json.Unmarshal(data, &whole); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(want), &expected); err != nil {
		t.Fatal(err)
	}
	got = whole.Properties["volume"]
	if !reflect.DeepEqual(got, expected) {
		text, _ := json.Marshal(got)
		t.Errorf("volume schema changed:\n%s", text)
	}
	for _, name := range whole.Required {
		if name == "volume" {
			t.Error("volume is off unless switched on, so it must not be required")
		}
	}
}
