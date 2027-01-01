package model_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/model"
)

func configMapEntry(id, name, value string) model.Component {
	return model.Component{ID: id, Name: name, Type: "configmap@v1", Properties: map[string]any{"data": map[string]any{"k": value}}}
}

func compilePackage(t *testing.T, d model.PackageDocument) (*model.Package, error) {
	t.Helper()
	d.Name, d.Version = "shop.acme.example", "v1.2.0"
	return model.CompilePackage(d)
}

func TestPackage_Expand(t *testing.T) {
	p, err := compilePackage(t, model.PackageDocument{
		Inputs: map[string]oam.PropertySchema{"suffix": {Type: oam.PropertyTypeString, Default: "x"}},
		Components: []model.Component{
			configMapEntry("cfg", "", "${ self.name }/${ self.namespace }/${ self.package.name }/${ self.package.version }/${ inputs.suffix }"),
			configMapEntry("copy", "named", "${ components.cfg.name }"),
		},
	})
	if err != nil {
		t.Fatalf("CompilePackage: %v", err)
	}
	comps, ids, err := p.Expand(context.Background(), expandTransformer(t), model.PackageBuild{Name: "shop", Namespace: "apps"}, nil)
	if err != nil {
		t.Fatalf("Expand: %v", err)
	}
	if want := []string{"cfg", "copy"}; !reflect.DeepEqual(ids, want) {
		t.Errorf("ids = %v, want %v", ids, want)
	}
	for i, want := range []struct{ name, value string }{{"shop-cfg", "shop/apps/shop.acme.example/v1.2.0/x"}, {"named", "shop-cfg"}} {
		if comps[i].Name != want.name || !reflect.DeepEqual(comps[i].Properties["data"], map[string]any{"k": want.value}) {
			t.Errorf("component %d = %q %v, want %q with k: %s", i, comps[i].Name, comps[i].Properties, want.name, want.value)
		}
	}
}

// A record holds one expansion, each component and check once, and prints by the
// declarations the package was compiled with.
func TestPackage_ExpandFillsTheRecordAnew(t *testing.T) {
	token := map[string]oam.PropertySchema{"token": {Type: oam.PropertyTypeString, Default: "private"}}
	inputs := map[string]oam.PropertySchema{"db": {Type: oam.PropertyTypeObject, Properties: token}}
	entry := configMapEntry("cfg", "", "v")
	entry.When = "${ inputs.db.token != '' }"
	each := configMapEntry("each", "each-${ w }", "v")
	each.ForEach = &model.ForEach{As: "w", In: "${ ['a', 'b'] }"}
	p, err := compilePackage(t, model.PackageDocument{
		Inputs:     inputs,
		Checks:     []model.Check{{Expr: "${ true }", Message: "holds"}},
		Components: []model.Component{entry, each},
	})
	if err != nil {
		t.Fatalf("CompilePackage: %v", err)
	}
	token["token"] = oam.PropertySchema{Type: oam.PropertyTypeString, Default: "private", Enum: []any{"private"}}
	decided := &model.Decisions{}
	for range 2 {
		b := model.PackageBuild{Name: "shop", Namespace: "apps", Decided: decided}
		if _, _, err := p.Expand(context.Background(), expandTransformer(t), b, nil); err != nil {
			t.Fatalf("Expand: %v", err)
		}
	}
	want := &model.Decisions{
		Components: []model.DecidedComponent{
			{ID: "cfg", Name: "shop-cfg", Reads: []model.ConditionRead{{Name: "inputs.db.token", Value: "(text)"}}},
			{ID: "each", Name: "each-a"}, {ID: "each", Name: "each-b"},
		},
		Checks: []model.PassedCheck{{Path: "spec.checks[0]", Message: "holds"}},
	}
	if !reflect.DeepEqual(decided, want) {
		t.Errorf("record = %+v, want %+v", decided, want)
	}
}

// A model reads none of the variables that only a package has, and a package none
// that only a component's model has.
func TestPackage_Scope(t *testing.T) {
	for _, read := range []string{"self.package.name", "self.package.version"} {
		m, err := model.Load([]byte(modelHeader + "    - id: cfg\n      type: configmap@v1\n      properties: {data: {k: \"${ " + read + " }\"}}\n"))
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if _, err = model.Compile(m); !errors.Is(err, model.ErrInvalid) || !strings.Contains(err.Error(), read) {
			t.Errorf("a model reading %s: %v, want ErrInvalid naming it", read, err)
		}
	}
	for _, read := range []string{"self.application", "self.selector.app"} {
		_, err := compilePackage(t, model.PackageDocument{Components: []model.Component{configMapEntry("cfg", "", "${ "+read+" }")}})
		if !errors.Is(err, model.ErrInvalid) || !strings.Contains(err.Error(), read) {
			t.Errorf("a package reading %s: %v, want ErrInvalid naming it", read, err)
		}
	}
}

// A component whose type is a model is asked for its outputs, and a check of that
// model that fails names the component, not the application.
func TestPackage_CheckOfAComponentsModel(t *testing.T) {
	tr, _ := registered(t, "apiVersion: launcher.gokure.dev/v1alpha1\nkind: Model\nmetadata:\n  name: webapp.acme.example\n  version: v1\n"+
		"spec:\n  outputs:\n    config: \"${ components.cfg.name }\"\n  checks:\n    - {expr: \"${ false }\", message: never}\n"+
		"  components:\n    - id: cfg\n      type: configmap@v1\n      properties: {data: {k: v}}\n")
	p, err := compilePackage(t, model.PackageDocument{Components: []model.Component{{ID: "web", Type: webappType}}})
	if err != nil {
		t.Fatalf("CompilePackage: %v", err)
	}
	_, _, err = p.Expand(context.Background(), tr, model.PackageBuild{Name: "shop", Namespace: "apps"}, nil)
	if err == nil {
		t.Fatal("accepted, want the refusal of the check")
	}
	for _, want := range []string{"package shop.acme.example: ", `spec.components entry "web"`, `component "shop-web": never`} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("refusal = %q, want it to hold %q", err, want)
		}
	}
	// nor do the errors it wraps: a caller that unwraps to the check reads the same component
	for inner := err; inner != nil; inner = errors.Unwrap(inner) {
		for _, wrong := range []string{`component "shop":`, `component "shop" (`} {
			if strings.Contains(inner.Error(), wrong) {
				t.Errorf("refusal = %q, names the application as a component", inner)
			}
		}
	}
}
