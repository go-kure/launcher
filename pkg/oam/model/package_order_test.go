package model_test

import (
	"context"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/go-kure/kure/pkg/stack"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/registry"
	"github.com/go-kure/launcher/pkg/oam/model"
)

// These tests pin that a package local reads `components.<id>`, and that each read
// orders the read entry first (go-kure/launcher#2073).

func orderInputs() map[string]oam.PropertySchema {
	return map[string]oam.PropertySchema{"db": {Type: oam.PropertyTypeBoolean, Default: true}}
}

func local(name, expr string) model.Local { return model.Local{Name: name, Expr: expr} }

func readEntry(id, value string) model.Component { return configMapEntry(id, "", value) }

// webEntry is a webservice with one expose trait whose hostname is host.
func webEntry(id, when, host string) model.Component {
	return model.Component{ID: id, Type: "webservice@v1", Properties: map[string]any{"image": "ghcr.io/example/app:1", "port": 8080},
		Traits: []model.ComponentTrait{{Type: "expose@v1", When: when, Properties: map[string]any{"hostnames": []any{host}}}}}
}

func expandShop(t *testing.T, d model.PackageDocument, inputs map[string]any) ([]oam.Component, []string, *model.Package) {
	t.Helper()
	if d.Inputs == nil {
		d.Inputs = orderInputs()
	}
	p, err := compilePackage(t, d)
	if err != nil {
		t.Fatalf("CompilePackage: %v", err)
	}
	comps, ids, err := p.Expand(context.Background(), expandTransformer(t), model.PackageBuild{Name: "shop", Namespace: "apps", Inputs: inputs}, nil)
	if err != nil {
		t.Fatalf("Expand: %v", err)
	}
	return comps, ids, p
}

// edges is Order() as "component<after" pairs.
func edges(p *model.Package) []string {
	var out []string
	for _, o := range p.Order() {
		out = append(out, o.Component+"<"+o.After)
	}
	return out
}

func TestPackageOrder_ReadsOrderEntries(t *testing.T) {
	data := func(c oam.Component) string {
		d, _ := c.Properties["data"].(map[string]any)
		s, _ := d["k"].(string)
		return s
	}
	for name, tc := range map[string]struct {
		d     model.PackageDocument
		ids   []string
		edges []string
		value string // data.k of the component of the entry "app"
	}{
		"an entry reads a later entry": {
			d:   model.PackageDocument{Components: []model.Component{readEntry("app", "${ components.db.name }"), readEntry("db", "x")}},
			ids: []string{"db", "app"}, edges: []string{"app<db"}, value: "shop-db",
		},
		"a local reads an entry": {
			d: model.PackageDocument{
				Locals:     []model.Local{local("addr", "${ components.db.name + '-rw' }")},
				Components: []model.Component{readEntry("app", "${ locals.addr }"), readEntry("db", "x")},
			},
			ids: []string{"db", "app"}, edges: []string{"app<db"}, value: "shop-db-rw",
		},
		"a chain of two locals, the reading one first": {
			d: model.PackageDocument{
				Locals:     []model.Local{local("b", "${ locals.a + '!' }"), local("a", "${ components.db.name }")},
				Components: []model.Component{readEntry("app", "${ locals.b }"), readEntry("db", "x")},
			},
			ids: []string{"db", "app"}, edges: []string{"app<db"}, value: "shop-db!",
		},
		"a local read only inside a trait": {
			d: model.PackageDocument{
				Locals:     []model.Local{local("host", "${ components.db.name }")},
				Components: []model.Component{webEntry("app", "", "${ locals.host }"), readEntry("db", "x")},
			},
			ids: []string{"db", "app"}, edges: []string{"app<db"},
		},
		"entries no read ties keep document order": {
			d: model.PackageDocument{Components: []model.Component{
				readEntry("app", "${ components.db.name }"), readEntry("other", "y"), readEntry("db", "x"),
			}},
			ids: []string{"other", "db", "app"}, edges: []string{"app<db"}, value: "shop-db",
		},
		"a read in when": {
			d: model.PackageDocument{Components: []model.Component{
				{ID: "app", Type: "configmap@v1", When: "${ components.db.name != '' }", Properties: map[string]any{"data": map[string]any{"k": "v"}}},
				readEntry("db", "x"),
			}},
			ids: []string{"db", "app"}, edges: []string{"app<db"}, value: "v",
		},
		"a read in forEach.in and in a name": {
			d: model.PackageDocument{Components: []model.Component{
				{ID: "app", Type: "configmap@v1", Name: "${ components.other.name + '-' + i }", ForEach: &model.ForEach{As: "i", In: "${ [components.db.name] }"},
					Properties: map[string]any{"data": map[string]any{"k": "v"}}},
				readEntry("db", "x"), readEntry("other", "y"),
			}},
			ids: []string{"db", "other", "app"}, edges: []string{"app<db", "app<other"},
		},
		"a read in a trait's when and in an annotation": {
			d: model.PackageDocument{Components: []model.Component{
				func() model.Component {
					c := webEntry("app", "${ components.db.name != '' }", "a.example.com")
					c.Annotations = map[string]string{"note.example.com/store": "${ components.other.name }"}
					return c
				}(),
				readEntry("db", "x"), readEntry("other", "y"),
			}},
			ids: []string{"db", "other", "app"}, edges: []string{"app<db", "app<other"},
		},
		"a skipped entry read in a guard": {
			d: model.PackageDocument{
				Locals: []model.Local{local("addr", "${ inputs.db ? components.db.name : 'none' }")},
				Components: []model.Component{
					readEntry("app", "${ locals.addr }"),
					{ID: "db", Type: "configmap@v1", When: "${ inputs.db }", Properties: map[string]any{"data": map[string]any{"k": "x"}}},
				},
			},
			ids: []string{"db", "app"}, edges: []string{"app<db"}, value: "shop-db",
		},
	} {
		t.Run(name, func(t *testing.T) {
			comps, ids, p := expandShop(t, tc.d, nil)
			if !reflect.DeepEqual(ids, tc.ids) {
				t.Errorf("ids = %v, want %v", ids, tc.ids)
			}
			if got := edges(p); !reflect.DeepEqual(got, tc.edges) {
				t.Errorf("Order = %v, want %v", got, tc.edges)
			}
			for i, id := range ids {
				if id == "app" && tc.value != "" && data(comps[i]) != tc.value {
					t.Errorf("app holds %q, want %q", data(comps[i]), tc.value)
				}
			}
		})
	}
}

func TestPackageOrder_SkippedEntry(t *testing.T) {
	d := model.PackageDocument{
		Locals: []model.Local{local("addr", "${ inputs.db ? components.db.name : 'none' }")},
		Components: []model.Component{
			readEntry("app", "${ locals.addr }"),
			{ID: "db", Type: "configmap@v1", When: "${ inputs.db }", Properties: map[string]any{"data": map[string]any{"k": "x"}}},
		},
	}
	comps, ids, _ := expandShop(t, d, map[string]any{"db": false})
	if !reflect.DeepEqual(ids, []string{"app"}) || !reflect.DeepEqual(comps[0].Properties["data"], map[string]any{"k": "none"}) {
		t.Errorf("ids = %v, data = %v; want app alone reading none", ids, comps[0].Properties["data"])
	}
}

// A component's own traits read its own outputs, and the read orders nothing.
func TestPackageOrder_OwnTraitsReadOwnOutputs(t *testing.T) {
	app := webEntry("app", "${ components.app.service.name != '' }", "${ components.app.service.name }")
	comps, _, p := expandShop(t, model.PackageDocument{Components: []model.Component{app}}, nil)
	if got := comps[0].Traits[0].Properties["hostnames"]; !reflect.DeepEqual(got, []any{"shop-app"}) {
		t.Errorf("hostnames = %v, want the Service's name", got)
	}
	if got := p.Order(); len(got) != 0 {
		t.Errorf("Order = %v, want none", got)
	}
}

func TestPackageOrder_Refused(t *testing.T) {
	ann := func(value string) model.Component {
		c := readEntry("app", "x")
		c.Annotations = map[string]string{"note.example.com/store": value}
		return c
	}
	for name, tc := range map[string]struct {
		d    model.PackageDocument
		want []string
	}{
		"two entries read each other": {
			model.PackageDocument{Components: []model.Component{readEntry("api", "${ components.db.name }"), readEntry("db", "${ components.api.name }")}},
			[]string{"cannot be ordered", `"api" reads components.db (spec.components[0].properties.data.k)`, `"db" reads components.api (spec.components[1].properties.data.k)`},
		},
		"a cycle through a local": {
			model.PackageDocument{
				Locals:     []model.Local{local("a", "${ components.api.name }")},
				Components: []model.Component{readEntry("api", "${ components.db.name }"), readEntry("db", "${ locals.a }")},
			},
			[]string{"cannot be ordered", `"db" reads locals.a (spec.components[1].properties.data.k)`, "locals.a reads components.api (spec.locals[0].expr)", `"api" reads components.db`},
		},
		"two locals read each other": {
			model.PackageDocument{Locals: []model.Local{local("a", "${ locals.b }"), local("b", "${ locals.a }")}, Components: []model.Component{readEntry("app", "x")}},
			[]string{"cannot be ordered", "locals.a reads locals.b (spec.locals[0].expr)", "locals.b reads locals.a (spec.locals[1].expr)"},
		},
		"a local reads itself": {
			model.PackageDocument{Locals: []model.Local{local("a", "${ locals.a }")}, Components: []model.Component{readEntry("app", "x")}},
			[]string{"cannot be ordered", "locals.a reads locals.a (spec.locals[0].expr)"},
		},
		"a cycle through an entry this build skips": {
			model.PackageDocument{Components: []model.Component{
				readEntry("api", "${ inputs.db ? components.db.name : 'none' }"),
				{ID: "db", Type: "configmap@v1", When: "${ inputs.db }", Properties: map[string]any{"data": map[string]any{"k": "${ components.api.name }"}}},
			}},
			[]string{"cannot be ordered", `"api" reads components.db`, `"db" reads components.api`},
		},
		"own id in properties":    {model.PackageDocument{Components: []model.Component{readEntry("app", "${ components.app.name }")}}, []string{"spec.components[0].properties.data.k", "components.app", "only in its traits"}},
		"own id in an annotation": {model.PackageDocument{Components: []model.Component{ann("${ components.app.name }")}}, []string{"annotations", "components.app", "only in its traits"}},
		"own id in when": {
			model.PackageDocument{Components: []model.Component{{ID: "app", Type: "configmap@v1", When: "${ components.app.name != '' }"}}},
			[]string{"spec.components[0].when", "only in its traits"},
		},
		"own id through a local used by an own trait": {
			model.PackageDocument{
				Locals:     []model.Local{local("a", "${ components.app.name }")},
				Components: []model.Component{webEntry("app", "", "${ locals.a }")},
			},
			[]string{"cannot be ordered", `"app" reads locals.a (spec.components[0].traits[0].`, "locals.a reads components.app (spec.locals[0].expr)"},
		},
		"own id of an entry with forEach": {
			model.PackageDocument{Components: []model.Component{func() model.Component {
				c := webEntry("app", "", "${ components.app.service.name }")
				c.Name, c.ForEach = "${ i }", &model.ForEach{As: "i", In: "${ ['a'] }"}
				return c
			}()}},
			[]string{"spec.components[0].traits[0].properties.hostnames[0]", "components.app", "forEach"},
		},
		"an entry with forEach": {
			model.PackageDocument{Components: []model.Component{
				readEntry("app", "${ components.many.name }"),
				{ID: "many", Type: "configmap@v1", Name: "${ i }", ForEach: &model.ForEach{As: "i", In: "${ ['a'] }"}},
			}},
			[]string{"components.many", "forEach"},
		},
		"a conditional entry outside a guard": {
			model.PackageDocument{Components: []model.Component{
				readEntry("app", "${ components.db.name }"),
				{ID: "db", Type: "configmap@v1", When: "${ inputs.db }"},
			}},
			[]string{"components.db", "not readable"},
		},
		"a check reads a local that reads an entry": {
			model.PackageDocument{
				Locals:     []model.Local{local("a", "${ components.app.name }"), local("b", "${ locals.a }")},
				Checks:     []model.Check{{Expr: "${ locals.b != '' }", Message: "m"}},
				Components: []model.Component{readEntry("app", "x")},
			},
			[]string{"spec.checks[0].expr", "locals.b", "before any component"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			d := tc.d
			d.Inputs = orderInputs()
			_, err := compilePackage(t, d)
			if !errors.Is(err, model.ErrInvalid) {
				t.Fatalf("CompilePackage = %v, want ErrInvalid", err)
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("refusal = %q, want it to hold %q", err, want)
				}
			}
		})
	}
}

// traitNamed is a consumer's kind whose object is named after its traits, which
// no built-in type does.
type traitNamed struct {
	// outputs gives what the component publishes once it has this many traits.
	outputs func(name string, traits int) []oam.OutputDecl
}

func (traitNamed) CanHandle(typ string) bool { return typ == "shifting" }

func (traitNamed) ToApplicationConfig(*oam.Component, string) (stack.ApplicationConfig, error) {
	return nil, errors.New("not built in this test")
}

func (h traitNamed) Outputs(c *oam.Component, _ oam.LoweringContext) ([]oam.OutputDecl, error) {
	return h.outputs(c.Name, len(c.Traits)), nil
}

func objectDecl(key, kind, name string) oam.OutputDecl {
	return oam.OutputDecl{Key: key, Role: oam.NameRoleObject, Kind: schema.GroupKind{Kind: kind}, Default: name, Name: name}
}

// What a component's traits read of its own outputs has to hold once it has them.
func TestPackageOrder_OwnOutputsThatTheTraitsChange(t *testing.T) {
	for name, outputs := range map[string]func(string, int) []oam.OutputDecl{
		"a name": func(name string, traits int) []oam.OutputDecl {
			return []oam.OutputDecl{objectDecl(oam.ObjectOutputKey, "ConfigMap", name+"-"+strconv.Itoa(traits))}
		},
		"a kind": func(name string, traits int) []oam.OutputDecl {
			return []oam.OutputDecl{objectDecl(oam.ObjectOutputKey, []string{"ConfigMap", "Secret"}[traits], name)}
		},
		"an output more": func(name string, traits int) []oam.OutputDecl {
			decls := []oam.OutputDecl{objectDecl(oam.ObjectOutputKey, "ConfigMap", name)}
			if traits > 0 {
				decls = append(decls, objectDecl("from_property", "Secret", name+"-extra"))
			}
			return decls
		},
		"an output less": func(name string, traits int) []oam.OutputDecl {
			decls := []oam.OutputDecl{objectDecl(oam.ObjectOutputKey, "ConfigMap", name)}
			if traits == 0 {
				decls = append(decls, objectDecl("from_property", "Secret", name+"-extra"))
			}
			return decls
		},
	} {
		t.Run(name, func(t *testing.T) {
			handlers := registry.ComponentHandlers()
			handlers["shifting"] = traitNamed{outputs: outputs}
			tr := oam.NewTransformer(handlers, nil)
			if err := tr.DeclareComponentTypes(map[string]oam.TypeID{"shifting": {Name: "shifting.example.com", Version: "v1"}}); err != nil {
				t.Fatalf("DeclareComponentTypes: %v", err)
			}
			p, err := compilePackage(t, model.PackageDocument{Components: []model.Component{{
				ID: "app", Type: "shifting.example.com@v1",
				Traits: []model.ComponentTrait{{Type: "expose@v1", Properties: map[string]any{"hostnames": []any{"${ components.app.name }"}}}},
			}}})
			if err != nil {
				t.Fatalf("CompilePackage: %v", err)
			}
			_, _, err = p.Expand(context.Background(), tr, model.PackageBuild{Name: "shop", Namespace: "apps"}, nil)
			if !errors.Is(err, model.ErrInvalid) || !strings.Contains(err.Error(), `spec.components entry "app"`) || !strings.Contains(err.Error(), "change its outputs") {
				t.Fatalf("Expand = %v, want the refusal of changed outputs", err)
			}
			// An output key can be made of a property's value.
			if strings.Contains(err.Error(), "from_property") {
				t.Errorf("Expand = %v, want a refusal that names no output", err)
			}
		})
	}
}

// A model names a component once it is built, so a trait that fails stops it
// before its annotations are read and before its name is asked for.
func TestModel_TraitFailsBeforeTheComponentIsNamed(t *testing.T) {
	c := compileParts(t, `    - id: app
      type: webservice@v1
      annotations:
        example.com/note: "${ string([1][3]) }"
      properties: {image: "ghcr.io/example/app:1", port: 8080}
      traits:
        - type: expose@v1
          properties:
            hostnames: ["${ string([1][3]) }"]
`)
	_, err := c.Expand(expandTransformer(t), expandScope, nil, func(string) (string, error) {
		t.Error("a name was asked for a component that does not build")
		return "x", nil
	})
	if err == nil || !strings.Contains(err.Error(), "traits[0]") {
		t.Errorf("Expand = %v, want the trait's error", err)
	}
}

// Two keys of a Go map can have one text, so one of them would be built and
// either could be. Such a map is refused, whichever of them reads.
func TestPackageOrder_KeysWithOneText(t *testing.T) {
	// The order a map is walked in is random, so one build would not show it.
	for range 64 {
		app := readEntry("app", "x")
		app.Properties["data"] = map[string]any{"nested": map[any]any{1: 5, "1": "${ components.db.name }"}}
		_, err := compilePackage(t, model.PackageDocument{Components: []model.Component{app, readEntry("db", "x")}})
		if !errors.Is(err, model.ErrInvalid) || !strings.Contains(err.Error(), "spec.components[0].properties.data.nested.1") || !strings.Contains(err.Error(), "same path") {
			t.Fatalf("CompilePackage = %v, want the refusal of two keys with one text", err)
		}
	}
}

// The checks run before any component, over the locals that read none.
func TestPackageOrder_ChecksRunBeforeComponents(t *testing.T) {
	p, err := compilePackage(t, model.PackageDocument{
		Locals:     []model.Local{local("late", "${ components.db.name }"), local("early", "${ 'x' }")},
		Checks:     []model.Check{{Expr: "${ locals.early == 'y' }", Message: "early is not y"}},
		Components: []model.Component{readEntry("app", "${ locals.late }"), readEntry("db", "x")},
	})
	if err != nil {
		t.Fatalf("CompilePackage: %v", err)
	}
	_, _, err = p.Expand(context.Background(), expandTransformer(t), model.PackageBuild{Name: "shop", Namespace: "apps"}, func(string) (string, error) {
		t.Error("a component was built before the checks")
		return "x", nil
	})
	if err == nil || !strings.Contains(err.Error(), "early is not y") {
		t.Errorf("Expand = %v, want the check's refusal", err)
	}
}
