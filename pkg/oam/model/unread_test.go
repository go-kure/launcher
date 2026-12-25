package model_test

import (
	"slices"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/model"
)

func TestPackage_UnreadInputs(t *testing.T) {
	str := oam.PropertySchema{Type: oam.PropertyTypeString}
	flag := oam.PropertySchema{Type: oam.PropertyTypeBoolean, Default: false}
	off := false
	database := oam.PropertySchema{Type: oam.PropertyTypeObject, Properties: map[string]oam.PropertySchema{"name": str, "size": str}}
	cache := oam.PropertySchema{Type: oam.PropertyTypeObject, EnabledByDefault: &off,
		Properties: map[string]oam.PropertySchema{"size": str}}
	entry := func(value string) []model.Component { return []model.Component{configMapEntry("cfg", "", value)} }

	for name, tc := range map[string]struct {
		inputs map[string]oam.PropertySchema
		doc    model.PackageDocument
		want   []string
	}{
		"a scalar": {
			inputs: map[string]oam.PropertySchema{"a": str, "b": str},
			doc:    model.PackageDocument{Components: entry("${ inputs.a }")},
			want:   []string{"inputs.b"},
		},
		"a field of an object": {
			inputs: map[string]oam.PropertySchema{"db": database},
			doc:    model.PackageDocument{Components: entry("${ inputs.db.name }")},
			want:   []string{"inputs.db.size"},
		},
		"a field of an image": {
			inputs: map[string]oam.PropertySchema{"image": {Type: model.ImageInputType, Default: map[string]any{
				"registry": "ghcr.io", "repository": "example/app", "tag": "1",
			}}},
			doc: model.PackageDocument{Components: entry("${ inputs.image.ref }")},
		},
		"an object passed on whole": {
			inputs: map[string]oam.PropertySchema{"db": database},
			doc:    model.PackageDocument{Components: entry("${ string(size(inputs.db)) }")},
		},
		"an object read by a key": {
			inputs: map[string]oam.PropertySchema{"db": database},
			doc:    model.PackageDocument{Components: entry("${ inputs.db['name'] }")},
		},
		"a nested object nothing reads": {
			inputs: map[string]oam.PropertySchema{"web": {Type: oam.PropertyTypeObject,
				Properties: map[string]oam.PropertySchema{"host": str, "db": database}}},
			doc:  model.PackageDocument{Components: entry("${ inputs.web.host }")},
			want: []string{"inputs.web.db"},
		},
		"only the switch of a feature": {
			inputs: map[string]oam.PropertySchema{"cache": cache},
			doc:    model.PackageDocument{Components: entry("${ string(inputs.cache.enabled) }")},
			want:   []string{"inputs.cache.size"},
		},
		"only a field of a feature": {
			inputs: map[string]oam.PropertySchema{"cache": cache},
			doc:    model.PackageDocument{Components: entry("${ inputs.cache.enabled ? inputs.cache.size : '' }")},
		},
		"a feature nothing reads": {
			inputs: map[string]oam.PropertySchema{"cache": cache},
			doc:    model.PackageDocument{Components: entry("x")},
			want:   []string{"inputs.cache"},
		},
		"a component that is off": {
			inputs: map[string]oam.PropertySchema{"a": str, "on": flag},
			doc: model.PackageDocument{Components: []model.Component{{
				ID: "cfg", Type: "configmap@v1", When: "${ inputs.on }",
				Properties: map[string]any{"data": map[string]any{"k": "${ inputs.a }"}},
			}}},
		},
		"a local, a check and the argument of a question": {
			inputs: map[string]oam.PropertySchema{"a": str, "b": str, "exposure": gatewayClass},
			doc: model.PackageDocument{
				Locals:     []model.Local{{Name: "unused", Expr: "${ inputs.a }"}},
				Checks:     []model.Check{{Expr: "${ inputs.b != '' }", Message: "b is empty"}},
				Components: entry("${ platform.domain(inputs.exposure) }"),
			},
		},
		"a name, a list, a trait and an annotation": {
			inputs: map[string]oam.PropertySchema{
				"name": str, "many": {Type: oam.PropertyTypeArray, Items: &str},
				"host": str, "note": str, "on": flag,
			},
			doc: model.PackageDocument{Components: []model.Component{{
				ID: "web", Type: "webservice@v1", Name: "${ inputs.name + '-' + item }",
				ForEach:     &model.ForEach{As: "item", In: "${ inputs.many }"},
				Properties:  map[string]any{"image": "ghcr.io/example/app:1", "port": 8080},
				Annotations: map[string]string{"example.com/note": "${ inputs.note }"},
				Traits: []model.ComponentTrait{{Type: "expose@v1", When: "${ inputs.on }",
					Properties: map[string]any{"hostnames": []any{"${ inputs.host }"}}}},
			}}},
		},
		"a variable of the name inputs": {
			inputs: map[string]oam.PropertySchema{"a": str},
			doc:    model.PackageDocument{Components: entry("${ [{'a': 'x'}].map(inputs, inputs.a)[0] }")},
			want:   []string{"inputs.a"},
		},
		"a key that holds a dot is told from a field below another": {
			inputs: map[string]oam.PropertySchema{"db": {Type: oam.PropertyTypeObject, Properties: map[string]oam.PropertySchema{
				"tls.name": str,
				"tls":      {Type: oam.PropertyTypeObject, Properties: map[string]oam.PropertySchema{"name": str}},
				`x["y"]`:   str,
			}}},
			doc:  model.PackageDocument{Components: entry("${ inputs.db.tls.name }")},
			want: []string{`inputs.db["tls.name"]`, `inputs.db["x[\"y\"]"]`},
		},
		"the order is that of the whole path": {
			inputs: map[string]oam.PropertySchema{"cfg": {Type: oam.PropertyTypeObject, Properties: map[string]oam.PropertySchema{
				"a":   {Type: oam.PropertyTypeObject, Properties: map[string]oam.PropertySchema{"used": str, "z": str}},
				"a-b": str,
			}}},
			doc:  model.PackageDocument{Components: entry("${ inputs.cfg.a.used }")},
			want: []string{"inputs.cfg.a-b", "inputs.cfg.a.z"},
		},
		"a map and a list are one input each, in the order of the path": {
			inputs: map[string]oam.PropertySchema{
				"z": str,
				"m": {Type: oam.PropertyTypeObject, AdditionalPropertiesSchema: &str},
				"l": {Type: oam.PropertyTypeArray, Items: &database},
			},
			doc:  model.PackageDocument{Components: entry("x")},
			want: []string{"inputs.l", "inputs.m", "inputs.z"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			tc.doc.Inputs = tc.inputs
			p, err := compilePackage(t, tc.doc)
			if err != nil {
				t.Fatalf("CompilePackage: %v", err)
			}
			if got := p.UnreadInputs(); !slices.Equal(got, tc.want) {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}
