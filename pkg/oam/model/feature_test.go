package model_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	santhosh "github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/jsonschema"
	"github.com/go-kure/launcher/pkg/oam/model"
)

// Features (go-kure/launcher#2072): an input that is an object with declared properties is
// a settings group, there even when nobody wrote it. One that declares enabledByDefault is
// a feature, which its field "enabled" switches.

const featureInputs = `    api:
      type: object
      properties:
        cpu: {type: string, default: 250m}
        note: {type: string}
    bare:
      type: object
      properties:
        note: {type: string}
    smtp:
      type: object
      enabledByDefault: false
      properties:
        host: {type: string, required: true}
        port: {type: integer, default: 587}
    metrics:
      type: object
      enabledByDefault: true
      properties:
        port: {type: integer, default: 9090}
        path: {type: string}
`

// inputsDoc is a model with the spec.inputs block inputs and the components parts.
func inputsDoc(inputs, parts string) string {
	return strings.Replace(modelHeader, "  components:\n", "  inputs:\n"+inputs+"  components:\n", 1) + parts
}

func TestFeature_LoadAddsTheSwitch(t *testing.T) {
	m, err := model.Load([]byte(inputsDoc(featureInputs+`    store:
      type: object
      properties:
        size: {type: string, required: true}
    audit:
      type: object
      enabledByDefault: true
      properties:
        sink: {type: string, required: true}
`, dataPart("          x: \"y\"\n"))))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	in := m.Spec.Inputs
	off, on := in["smtp"].Properties["enabled"], in["metrics"].Properties["enabled"]
	if off.Type != oam.PropertyTypeBoolean || !off.Required || off.Default != nil {
		t.Errorf("smtp.enabled = %+v, want a required boolean with no default", off)
	}
	if on.Type != oam.PropertyTypeBoolean || on.Required || on.Default != true {
		t.Errorf("metrics.enabled = %+v, want a boolean with default true", on)
	}
	host := in["smtp"].Properties["host"]
	if want := (&oam.RequiredWhen{Key: "enabled", Equals: true}); host.Required || !reflect.DeepEqual(host.RequiredWhen, want) {
		t.Errorf("smtp.host: required %v, requiredWhen %+v, want required while enabled only", host.Required, host.RequiredWhen)
	}
	// Every group with a required field must be written, but a feature that is off unless
	// switched on.
	for name, want := range map[string]bool{"api": false, "bare": false, "smtp": false, "metrics": false, "store": true, "audit": true} {
		if in[name].Required != want {
			t.Errorf("%s: required = %v, want %v", name, in[name].Required, want)
		}
	}
}

func TestFeature_LoadRefuses(t *testing.T) {
	tests := []struct{ name, inputs, path, want string }{
		{"a default", "    g: {type: object, enabledByDefault: false, default: {}, properties: {a: {type: string}}}\n", "spec.inputs.g", "default and enabledByDefault are both set"},
		{"required", "    g: {type: object, enabledByDefault: false, required: true, properties: {a: {type: string}}}\n", "spec.inputs.g", "required and enabledByDefault are both set"},
		{"no object", "    g: {type: string, enabledByDefault: false}\n", "spec.inputs.g", "enabledByDefault is only for an object"},
		{"an open object", "    g: {type: object, enabledByDefault: false, additionalProperties: true}\n", "spec.inputs.g", "enabledByDefault is only for an object with declared fields"},
		{"a map", "    g: {type: object, enabledByDefault: false, additionalPropertiesSchema: {type: string}}\n", "spec.inputs.g", "enabledByDefault is only for an object with declared fields"},
		{"no fields", "    g: {type: object, enabledByDefault: false}\n", "spec.inputs.g", "enabledByDefault is only for an object with declared fields"},
		{"an empty field list", "    g: {type: object, enabledByDefault: true, properties: {}}\n", "spec.inputs.g", "enabledByDefault is only for an object with declared fields"},
		{"a declared switch", "    g: {type: object, enabledByDefault: true, properties: {enabled: {type: boolean}}}\n", "spec.inputs.g.properties.enabled", "enabledByDefault adds this field"},
		{"a switch and no enabledByDefault", "    g: {type: object, properties: {enabled: {type: boolean}}}\n", "spec.inputs.g.properties.enabled", "declares no enabledByDefault"},
		{"below an input", "    g: {type: object, properties: {sub: {type: object, enabledByDefault: false, properties: {a: {type: string}}}}}\n", "spec.inputs.g.properties.sub", "enabledByDefault is only for an input itself"},
		{"in a list", "    g: {type: array, items: {type: object, enabledByDefault: false}}\n", "spec.inputs.g.items", "enabledByDefault"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := model.Load([]byte(inputsDoc(tc.inputs, dataPart("          x: \"y\"\n"))))
			if err == nil {
				t.Fatal("Load accepted it")
			}
			if !errors.Is(err, model.ErrInvalid) || !strings.Contains(err.Error(), tc.path+": ") || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q must wrap ErrInvalid, name %s and say %q", err, tc.path, tc.want)
			}
		})
	}
}

// A caller may check the same declarations again, as a package does with its inputs: the
// check gives the same answer each time and leaves what it was given.
func TestFeature_CheckLeavesTheDeclarations(t *testing.T) {
	declared := func() map[string]oam.PropertySchema {
		field := map[string]oam.PropertySchema{"size": {Type: oam.PropertyTypeString, Required: true}}
		return map[string]oam.PropertySchema{
			"smtp":  {Type: oam.PropertyTypeObject, EnabledByDefault: new(bool), Properties: field},
			"store": {Type: oam.PropertyTypeObject, Properties: field},
		}
	}
	inputs := declared()
	first, err := model.CheckInputs(inputs, nil)
	if err != nil {
		t.Fatalf("first check: %v", err)
	}
	second, err := model.CheckInputs(inputs, nil)
	if err != nil {
		t.Fatalf("second check: %v", err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Errorf("the checks differ:\n%+v\n%+v", first, second)
	}
	if !reflect.DeepEqual(inputs, declared()) {
		t.Errorf("the check changed its argument: %+v", inputs)
	}
	if _, added := first["smtp"].Properties["enabled"]; !added || !first["store"].Required {
		t.Errorf("the result is not expanded: %+v", first)
	}
}

// A group that must always be written cannot be one of keys of which at most one is.
func TestFeature_LoadRefusesAWrittenGroupInExclusive(t *testing.T) {
	doc := strings.Replace(inputsDoc("    url: {type: string}\n    g: {type: object, properties: {a: {type: string, required: true}}}\n", dataPart("          x: \"y\"\n")),
		"  components:\n", "  exclusive:\n    - keys: [url, g]\n  components:\n", 1)
	_, err := model.Load([]byte(doc))
	wantInvalid(t, err, "spec.exclusive", `"g" must always be written`)
}

// TestFeature_UnwrittenGroupsAreThere: a group nobody wrote reads its defaults, its switch
// included, and is written into a property only where it holds a value.
func TestFeature_UnwrittenGroupsAreThere(t *testing.T) {
	doc := inputsDoc(featureInputs, dataPart(`          cpu: "${ inputs.api.cpu }"
          note: "${ inputs.api.note }"
          on: "${ inputs.metrics.enabled }"
          off: "${ inputs.smtp.enabled }"
          port: "${ inputs.metrics.port }"
          api: "${ inputs.api }"
          bare: "${ inputs.bare }"
          metrics: "${ inputs.metrics }"
`))
	for name, props := range map[string]map[string]any{
		"nothing written": nil,
		"nulls written":   {"api": nil, "bare": nil, "metrics": nil, "smtp": nil},
	} {
		t.Run(name, func(t *testing.T) {
			got := emitted(t, doc, props, 1)
			wantData(t, got[0], map[string]any{
				"cpu": "250m", "note": nil, "on": true, "off": false, "port": int64(9090),
				"api":     map[string]any{"cpu": "250m"},
				"bare":    nil,
				"metrics": map[string]any{"enabled": true, "port": int64(9090)},
			})
		})
	}
}

// A written feature that is off unless switched on must say which it is, and the refusal of
// the document check names both.
func TestFeature_AForgottenSwitchIsRefused(t *testing.T) {
	tr, _ := registered(t, inputsDoc(featureInputs, dataPart("          x: \"y\"\n")))
	for name, smtp := range map[string]map[string]any{"a field": {"host": "h"}, "empty": {}} {
		t.Run(name, func(t *testing.T) {
			app := &oam.Application{
				APIVersion: oam.SupportedAPIVersion, Kind: "Application",
				Metadata: oam.Metadata{Name: "shop", Namespace: "demo"},
				Spec:     oam.ApplicationSpec{Components: []oam.Component{{Name: "orders", Type: webappType, Properties: map[string]any{"smtp": smtp}}}},
			}
			_, err := tr.ValidateAuthoredProperties(app)
			if err == nil || !strings.Contains(err.Error(), "enabled: true") || !strings.Contains(err.Error(), "enabled: false") {
				t.Fatalf("want smtp refused, naming both ways out, got %v", err)
			}
		})
	}
}

// A library caller that only calls Transform gets the same refusal: settings written
// into a feature that nobody switched are never dropped in silence.
func TestFeature_TransformRefusesAForgottenSwitch(t *testing.T) {
	tr, _ := registered(t, inputsDoc(featureInputs, dataPart("          x: \"y\"\n")))
	for name, smtp := range map[string]map[string]any{"a field": {"host": "h"}, "empty": {}} {
		t.Run(name, func(t *testing.T) {
			comps := orders()
			comps[0].Properties = map[string]any{"smtp": smtp}
			_, err := objects(t, tr, comps, nil)
			wantForgottenSwitch(t, err)
		})
	}
}

// The switch decides what is built, so a library caller that only calls Transform gets no
// build from one that is no boolean: it would read as off, a default-on feature included.
func TestFeature_TransformRefusesASwitchOfAnotherType(t *testing.T) {
	tr, _ := registered(t, inputsDoc(featureInputs, dataPart("          x: \"y\"\n")))
	for name, tc := range map[string]struct {
		props map[string]any
		want  string
	}{
		"a string":             {map[string]any{"smtp": map[string]any{"enabled": "true", "host": "h"}}, "properties.smtp.enabled: expected boolean, got string"},
		"a string, default on": {map[string]any{"metrics": map[string]any{"enabled": "false"}}, "properties.metrics.enabled: expected boolean, got string"},
		"a number":             {map[string]any{"metrics": map[string]any{"enabled": 0}}, "properties.metrics.enabled: expected boolean, got int"},
		"no object":            {map[string]any{"metrics": "on"}, "properties.metrics: expected object, got string"},
	} {
		t.Run(name, func(t *testing.T) {
			comps := orders()
			comps[0].Properties = tc.props
			_, err := objects(t, tr, comps, nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want a refusal holding %q, got %v", tc.want, err)
			}
		})
	}
}

// The same holds for a component another model emits, and a model that passes its own
// group on whole, written or not, writes the switch with it.
func TestFeature_AnEmittedComponentNeedsItsSwitch(t *testing.T) {
	const cache = "    cache: {type: object, enabledByDefault: false, properties: {ttl: {type: integer, default: 60}}}\n"
	outer := func(t *testing.T, inputs, part string, props map[string]any) error {
		t.Helper()
		tr, reg := registered(t, inputsDoc(featureInputs+cache, dataPart("          x: \"y\"\n")))
		doc := strings.Replace(inputsDoc(inputs,
			"    - id: app\n      name: app\n      type: "+webappType+"\n      properties:\n        "+part+"\n"),
			"name: webapp.acme.example", "name: outer.acme.example", 1)
		m, err := model.Load([]byte(doc))
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if err := reg.Register(m); err != nil {
			t.Fatalf("Register: %v", err)
		}
		_, err = objects(t, tr, []oam.Component{{Name: "orders", Type: "outer.acme.example@v1", Properties: props}}, nil)
		return err
	}

	const open = "    mail: {type: object, additionalProperties: true}\n"
	wantForgottenSwitch(t, outer(t, open, `smtp: "${ inputs.mail }"`, map[string]any{"mail": map[string]any{"host": "h"}}))

	for name, tc := range map[string]struct {
		part  string
		props map[string]any
	}{
		// cache holds no required field, so it is passed on with no guard.
		"written":     {`cache: "${ inputs.cache }"`, map[string]any{"cache": map[string]any{"enabled": true}}},
		"not written": {`cache: "${ inputs.cache }"`, nil},
		"guarded":     {`smtp: "${ inputs.smtp.enabled ? inputs.smtp : null }"`, map[string]any{"smtp": map[string]any{"enabled": true, "host": "h"}}},
	} {
		t.Run(name, func(t *testing.T) {
			if err := outer(t, featureInputs+cache, tc.part, tc.props); err != nil {
				t.Errorf("Transform: %v", err)
			}
		})
	}
}

func wantForgottenSwitch(t *testing.T, err error) {
	t.Helper()
	for _, want := range []string{"properties.smtp", "enabled: true", "enabled: false"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("want a refusal holding %q, got %v", want, err)
		}
	}
}

// The published schema of a feature that is on by default asks for its required fields
// whether the switch is left out, written null or written true.
func TestFeature_DefaultOnSchemaAsksWhileNotSwitchedOff(t *testing.T) {
	tr, _ := registered(t, inputsDoc("    audit: {type: object, enabledByDefault: true, properties: {sink: {type: string, required: true}}}\n",
		dataPart("          x: \"y\"\n")))
	var inputs map[string]oam.PropertySchema
	for name, schema := range tr.HandlerSchemas().Components {
		if strings.HasPrefix(name, "webapp.acme.example@") {
			inputs = schema
		}
	}
	object, err := jsonschema.Property(inputs["audit"])
	if err != nil {
		t.Fatal(err)
	}
	conditions, _ := object["allOf"].([]any)
	if len(conditions) != 1 {
		t.Fatalf("allOf = %v, want the one condition of sink", object["allOf"])
	}
	condition, _ := conditions[0].(map[string]any)["if"].(map[string]any)
	compiler := santhosh.NewCompiler()
	if err := compiler.AddResource("mem:///if.json", asJSON(t, condition)); err != nil {
		t.Fatal(err)
	}
	applies, err := compiler.Compile("mem:///if.json")
	if err != nil {
		t.Fatal(err)
	}
	for doc, want := range map[string]bool{
		`{}`:                 true,
		`{"enabled": null}`:  true,
		`{"enabled": true}`:  true,
		`{"enabled": false}`: false,
	} {
		if err := applies.Validate(asJSON(t, json.RawMessage(doc))); (err == nil) != want {
			t.Errorf("%s: sink asked for = %v, want %v (%v)", doc, err == nil, want, err)
		}
	}
}

// asJSON returns v as the schema library reads it from JSON.
func asJSON(t *testing.T, v any) any {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	out, err := santhosh.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// What a written group holds stays as written: an empty one is still there, and a switch
// that is written wins.
func TestFeature_WrittenGroups(t *testing.T) {
	doc := inputsDoc(featureInputs, dataPart(`          on: "${ inputs.metrics.enabled }"
          off: "${ inputs.smtp.enabled }"
          bare: "${ inputs.bare }"
`))
	got := emitted(t, doc, map[string]any{
		"bare":    map[string]any{},
		"metrics": map[string]any{"enabled": false},
		"smtp":    map[string]any{"enabled": true, "host": "h"},
	}, 1)
	wantData(t, got[0], map[string]any{"on": false, "off": true, "bare": map[string]any{}})
}
