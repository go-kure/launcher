package model_test

import (
	"reflect"
	"slices"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/model"
)

func staticPackage(t *testing.T, data map[string]any) *model.Package {
	t.Helper()
	pkg, err := model.CompilePackage(model.PackageDocument{
		Name: "shop.example.org", Version: "v1.0.0",
		Inputs: map[string]oam.PropertySchema{
			"exposure": {Type: oam.PropertyTypeClass, Of: []string{"gateway.networking.k8s.io/v1/Gateway"}},
			"other":    {Type: oam.PropertyTypeClass, Of: []string{"gateway.networking.k8s.io/v1/Gateway"}},
			"big":      {Type: oam.PropertyTypeBoolean, Default: false},
		},
		Locals:     []model.Local{{Name: "l", Expr: "${ 'public' }"}},
		Components: []model.Component{{ID: "cm", Type: "configmap@v1", Properties: map[string]any{"data": data}}},
	})
	if err != nil {
		t.Fatalf("CompilePackage: %v", err)
	}
	return pkg
}

// Possible is bounded for three shapes: a string literal, a conditional of
// bounded branches and a read of a class input.
func TestPackage_Possible(t *testing.T) {
	cases := []struct {
		key, expr      string
		values, inputs []string
		bounded        bool
	}{
		{key: "literal", expr: "${ 'fast' }", values: []string{"fast"}, bounded: true},
		{key: "plain", expr: "fast"},
		{key: "ternary", expr: "${ inputs.big ? 'shared' : 'bulk' }", values: []string{"shared", "bulk"}, bounded: true},
		{key: "nested", expr: "${ inputs.big ? (inputs.big ? 'a' : 'b') : 'a' }", values: []string{"a", "b"}, bounded: true},
		{key: "input", expr: "${ inputs.exposure }", inputs: []string{"exposure"}, bounded: true},
		{key: "mixed", expr: "${ inputs.big ? inputs.exposure : inputs.big ? inputs.other : 'x' }", values: []string{"x"}, inputs: []string{"exposure", "other"}, bounded: true},
		{key: "local", expr: "${ locals.l }"},
		{key: "concat", expr: "${ 'pub' + 'lic' }"},
		{key: "half", expr: "${ inputs.big ? 'a' : locals.l }"},
		{key: "text", expr: "x-${ 'fast' }"},
		{key: "plaininput", expr: "${ inputs.big ? 'a' : string(inputs.big) }"},
	}
	data := map[string]any{}
	for _, tc := range cases {
		data[tc.key] = tc.expr
	}
	pkg := staticPackage(t, data)
	for _, tc := range cases {
		values, inputs, bounded := pkg.Possible("spec.components[0].properties.data." + tc.key)
		if bounded != tc.bounded || !slices.Equal(values, tc.values) || !slices.Equal(inputs, tc.inputs) {
			t.Errorf("%s: %v %v %v, want %v %v %v", tc.expr, values, inputs, bounded, tc.values, tc.inputs, tc.bounded)
		}
	}
}

func TestPackage_Possible_Loop(t *testing.T) {
	pkg, err := model.CompilePackage(model.PackageDocument{
		Name: "shop.example.org", Version: "v1.0.0",
		Components: []model.Component{{
			ID: "cm", Type: "configmap@v1",
			Name:       "cm-${ n }",
			ForEach:    &model.ForEach{As: "n", In: "${ ['a'] }"},
			Properties: map[string]any{"data": map[string]any{"k": "${ n }"}},
		}},
	})
	if err != nil {
		t.Fatalf("CompilePackage: %v", err)
	}
	if _, _, bounded := pkg.Possible("spec.components[0].properties.data.k"); bounded {
		t.Error("a loop variable is not bounded")
	}
}

// Questions are every call of the text, once, with the input that names the
// alias of a domain.
func TestPackage_Questions(t *testing.T) {
	pkg := staticPackage(t, map[string]any{
		"a": "${ platform.domain(inputs.exposure, 'x.test') }",
		"b": "${ inputs.big ? platform.domain('internal', 'y.test') : '' }",
		"c": "${ string(platform.hasClass('storage.k8s.io/v1/StorageClass', 'fast')) + platform.domain('internal') }",
		"d": "${ platform.fact('region') }",
		"e": "${ platform.hasClass('storage.k8s.io/v1/StorageClass') }",
	})
	want := []model.Question{
		{Function: "domain", Args: []string{""}, Input: "exposure", HasDefault: true},
		// One call of the two gives no default, so an answer is needed.
		{Function: "domain", Args: []string{"internal"}},
		{Function: "fact", Args: []string{"region"}},
		{Function: "hasClass", Args: []string{"storage.k8s.io/v1/StorageClass", ""}},
		{Function: "hasClass", Args: []string{"storage.k8s.io/v1/StorageClass", "fast"}},
	}
	if got := pkg.Questions(); !reflect.DeepEqual(got, want) {
		t.Errorf("questions = %+v, want %+v", got, want)
	}
}
