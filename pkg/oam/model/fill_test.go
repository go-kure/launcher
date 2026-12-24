package model_test

import (
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/model"
)

// These tests pin the three field states of an input (go-kure/launcher#2072): every declared
// field is there at every depth, as its written value, its default or null, and a key that only
// the filling added is not written into a property.

const fillInputs = `  inputs:
    obj:
      type: object
      properties:
        set: {type: string}
        def: {type: string, default: d}
        none: {type: string}
        flag: {type: boolean}
        deeper:
          type: object
          properties:
            a: {type: string, default: z}
            b: {type: string}
        preset:
          type: object
          default: {a: written}
          properties:
            a: {type: string}
            b: {type: string}
            c: {type: string, default: y}
    other:
      type: object
      properties:
        a: {type: string}
    list:
      type: array
      items:
        type: object
        properties:
          n: {type: string, required: true}
          p: {type: string, default: TCP}
          q: {type: string}
    byName:
      type: object
      additionalPropertiesSchema:
        type: object
        properties:
          v: {type: string, default: dv}
          w: {type: string}
    open:
      type: object
      additionalProperties: true
      properties:
        k: {type: string}
`

func fillDoc(parts string) string {
	return strings.Replace(modelHeader, "  components:\n", fillInputs+"  components:\n", 1) + parts
}

var errCaptured = errors.New("captured")

// emitted builds one component of the model with props and returns the properties of each
// component it emits, as the model wrote them: the hook stops the build at the last wanted one,
// so no handler judges them.
func emitted(t *testing.T, doc string, props map[string]any, want int) []map[string]any {
	t.Helper()
	tr, _ := registered(t, doc)
	comps := orders()
	comps[0].Properties = props
	var got []map[string]any
	err := transformWith(tr, comps, func(e oam.ModelEmit) error {
		got = append(got, e.Properties)
		if len(got) == want {
			return errCaptured
		}
		return nil
	})
	if !errors.Is(err, errCaptured) {
		t.Fatalf("Transform: %v (emitted %d, want %d)", err, len(got), want)
	}
	return got
}

func dataPart(data string) string {
	return "    - id: cfg\n      name: cfg\n      type: configmap@v1\n      properties:\n        data:\n" + data
}

func wantData(t *testing.T, got map[string]any, want map[string]any) {
	t.Helper()
	data, _ := got["data"].(map[string]any)
	for k, w := range want {
		v, ok := data[k]
		if !ok {
			t.Errorf("data.%s is not there", k)
			continue
		}
		if !reflect.DeepEqual(v, w) {
			t.Errorf("data.%s = %#v, want %#v", k, v, w)
		}
	}
}

func TestRule_EveryDeclaredFieldIsThere(t *testing.T) {
	doc := fillDoc(dataPart(`          set: "${ inputs.obj.set }"
          def: "${ inputs.obj.def }"
          none: "${ inputs.obj.none }"
          deeperA: "${ inputs.obj.deeper.a }"
          deeperB: "${ inputs.obj.deeper.b }"
          presetA: "${ inputs.obj.preset.a }"
          presetB: "${ inputs.obj.preset.b }"
          presetC: "${ inputs.obj.preset.c }"
          itemP: "${ inputs.list[0].p }"
          itemQ: "${ inputs.list[0].q }"
          namedV: "${ inputs.byName['x'].v }"
          namedW: "${ inputs.byName['x'].w }"
          has: "${ 'b' in inputs.obj.deeper }"
`))
	got := emitted(t, doc, map[string]any{
		"obj":    map[string]any{"set": "s", "deeper": map[string]any{}},
		"list":   []any{map[string]any{"n": "one"}},
		"byName": map[string]any{"x": map[string]any{}},
	}, 1)
	wantData(t, got[0], map[string]any{
		"set": "s", "def": "d", "none": nil,
		"deeperA": "z", "deeperB": nil,
		"presetA": "written", "presetB": nil, "presetC": "y",
		"itemP": "TCP", "itemQ": nil,
		"namedV": "dv", "namedW": nil,
		"has": true,
	})
}

// An object below an input that nobody wrote and with no default stays null: only the input
// itself is a settings group. An explicit null reads as not written.
func TestRule_AnUnwrittenNestedObjectStaysNull(t *testing.T) {
	doc := fillDoc(dataPart(`          deeper: "${ inputs.obj.deeper == null }"
          def: "${ inputs.obj.def }"
`))
	got := emitted(t, doc, map[string]any{"obj": map[string]any{"def": nil, "deeper": nil}}, 1)
	wantData(t, got[0], map[string]any{"deeper": true, "def": "d"})
}

func TestRule_AFilledNullIsNotWritten(t *testing.T) {
	parts := dataPart(`          whole: "${ inputs.obj }"
          list: "${ inputs.list }"
          byName: "${ inputs.byName }"
          open: "${ inputs.open }"
          wrapped: "${ {'o': inputs.other, 'l': [inputs.other] + [inputs.other]} }"
          local: "${ locals.o }"
          localRead: "${ locals.o.none }"
          written: "${ {'k': inputs.obj.none} }"
`) + `    - id: each
      name: "each-${ string(item.n) }"
      type: configmap@v1
      forEach:
        as: item
        in: "${ inputs.list }"
      properties:
        data:
          item: "${ item }"
          q: "${ item.q }"
`
	doc := strings.Replace(fillDoc(parts), "  components:\n", "  locals:\n    - name: o\n      expr: \"${ inputs.obj }\"\n  components:\n", 1)
	got := emitted(t, doc, map[string]any{
		// "none" is written as null under a declared key, "extra" under an undeclared one.
		"obj":    map[string]any{"set": "s", "none": nil},
		"other":  map[string]any{},
		"list":   []any{map[string]any{"n": "one"}},
		"byName": map[string]any{"x": map[string]any{}},
		"open":   map[string]any{"k": nil, "extra": nil, "sub": map[string]any{"k": nil}},
	}, 2)
	obj := map[string]any{"set": "s", "def": "d", "preset": map[string]any{"a": "written", "c": "y"}}
	item := map[string]any{"n": "one", "p": "TCP"}
	wantData(t, got[0], map[string]any{
		"whole":     obj,
		"list":      []any{item},
		"byName":    map[string]any{"x": map[string]any{"v": "dv"}},
		"open":      map[string]any{"extra": nil, "sub": map[string]any{"k": nil}},
		"wrapped":   map[string]any{"o": map[string]any{}, "l": []any{map[string]any{}, map[string]any{}}},
		"local":     obj,
		"localRead": nil,
		"written":   map[string]any{"k": nil},
	})
	wantData(t, got[1], map[string]any{"item": item, "q": nil})
}

// A nested read is dyn, which a when refuses, so an unwritten nested boolean cannot open an
// entry by itself; compared with true it skips the entry.
func TestRule_AWhenOnAnUnwrittenNestedBooleanSkips(t *testing.T) {
	gated := func(when string) string {
		return fillDoc("    - id: gated\n      name: gated\n      type: configmap@v1\n      when: \"${ " + when + " }\"\n      properties: {}\n" +
			dataPart("          x: \"y\"\n"))
	}
	wantInvalid(t, compileDoc(t, gated("inputs.obj.flag")), "spec.components[0].when", "must give a bool")
	got := emitted(t, gated("inputs.obj.flag == true"), map[string]any{"obj": map[string]any{}}, 1)
	wantData(t, got[0], map[string]any{"x": "y"})
}

// Filling writes neither the caller's properties nor the default of the schema.
func TestRule_FillingChangesNothingShared(t *testing.T) {
	tr, reg := registered(t, fillDoc(dataPart("          x: \"${ inputs.obj.preset.a }\"\n")))
	props := map[string]any{
		"obj":  map[string]any{},
		"list": []any{map[string]any{"n": "one"}},
	}
	comps := orders()
	comps[0].Properties = props
	if err := transformWith(tr, comps, nil); err != nil {
		t.Fatalf("Transform: %v", err)
	}
	want := map[string]any{"obj": map[string]any{}, "list": []any{map[string]any{"n": "one"}}}
	if !reflect.DeepEqual(props, want) {
		t.Errorf("the properties became %#v", props)
	}
	schema := reg.Rule("webapp.acme.example@v1.0.0").PropertySchema()
	if got := schema["obj"].Properties["preset"].Default; !reflect.DeepEqual(got, map[string]any{"a": "written"}) {
		t.Errorf("the default became %#v", got)
	}
}

// The groups of an object judge what the author wrote, not what was filled in.
func TestRule_ANestedGroupJudgesTheWrittenKeys(t *testing.T) {
	inputs := `  inputs:
    obj:
      type: object
      exclusive: [{keys: [a, b]}]
      properties:
        a: {type: string, default: x}
        b: {type: string}
`
	doc := strings.Replace(modelHeader, "  components:\n", inputs+"  components:\n", 1) +
		dataPart("          got: \"${ inputs.obj.a + inputs.obj.b }\"\n")
	got := emitted(t, doc, map[string]any{"obj": map[string]any{"b": "y"}}, 1)
	wantData(t, got[0], map[string]any{"got": "xy"})
}

// A trait's inputs are filled the same way.
func TestTraitScope_FillsNestedFields(t *testing.T) {
	tr := &model.Trait{Spec: model.TraitSpec{Inputs: map[string]oam.PropertySchema{
		"obj": {Type: oam.PropertyTypeObject, Properties: map[string]oam.PropertySchema{
			"def":  {Type: oam.PropertyTypeString, Default: "d"},
			"none": {Type: oam.PropertyTypeString},
		}},
	}}}
	sc := model.TraitScope(tr, map[string]any{"obj": map[string]any{}}, "app", "shop")
	want := map[string]any{"def": "d", "none": nil}
	if !reflect.DeepEqual(sc.Inputs["obj"], want) {
		t.Errorf("obj = %#v, want %#v", sc.Inputs["obj"], want)
	}
}

// loadInput loads a model whose one input v has the schema.
func loadInput(schema string) error {
	doc := strings.Replace(modelHeader, "  components:\n", "  inputs:\n    v: "+schema+"\n  components:\n", 1) +
		dataPart("          x: y\n")
	_, err := model.Load([]byte(doc))
	return err
}

// A required field always has a value, so an object default has to write it.
func TestLoad_RefusesADefaultThatLeavesOutARequiredField(t *testing.T) {
	const host = "properties: {host: {type: string, required: true}}"
	for name, tc := range map[string]struct{ schema, path string }{
		"an object default":    {"{type: object, default: {}, " + host + "}", "spec.inputs.v.default"},
		"a nested default":     {"{type: object, properties: {a: {type: object, default: {}, " + host + "}}}", "spec.inputs.v.properties.a.default"},
		"an item of a default": {"{type: array, default: [{}], items: {type: object, " + host + "}}", "spec.inputs.v.default[0]"},
		"a default above it":   {"{type: object, default: {a: {}}, properties: {a: {type: object, " + host + "}}}", "spec.inputs.v.default.a"},
		"a value of a default": {"{type: object, default: {k: {}}, additionalPropertiesSchema: {type: object, " + host + "}}", "spec.inputs.v.default.k"},
	} {
		t.Run(name, func(t *testing.T) {
			wantInvalid(t, loadInput(tc.schema), tc.path, `required field "host"`)
		})
	}
	if err := loadInput("{type: object, default: {host: x}, " + host + "}"); err != nil {
		t.Errorf("a default that writes the required field: %v", err)
	}
}

// A default list of two, inside a default list of two, doubles at every level: a short document
// must not make the build allocate without bound.
func TestLoad_RefusesDefaultsThatExpandWithoutBound(t *testing.T) {
	schema := "{type: string}"
	for range 25 {
		schema = "{type: array, default: [{}, {}], items: {type: object, properties: {n: " + schema + "}}}"
	}
	wantInvalid(t, loadInput(schema), "expand to more than 1000000 values")
}

// A default is copied for each item that takes it, so each key of it counts, a key that the
// object does not declare too.
func TestRule_CountsTheUndeclaredKeysOfADefault(t *testing.T) {
	keys := make([]string, 200)
	for i := range keys {
		keys[i] = "k" + strconv.Itoa(i) + ": 1"
	}
	doc := strings.Replace(modelHeader, "  components:\n",
		"  inputs:\n    v: {type: array, items: {type: object, properties: {o: {type: object, properties: {d: {type: string}}, default: {"+
			strings.Join(keys, ", ")+"}}}}}\n  components:\n", 1) + dataPart("          x: y\n")
	m, err := model.Load([]byte(doc))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	c, err := model.Compile(m)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	items := make([]any, 10000)
	for i := range items {
		items[i] = map[string]any{}
	}
	sc := model.ModelScope(m, map[string]any{"v": items}, "orders", "shop")
	if _, err := c.Expand(expandTransformer(t), sc, nil, nil); !errors.Is(err, model.ErrLimit) {
		t.Errorf("err = %v, want ErrLimit", err)
	}
}

// The filling leaves out a null under a value schema, so the check at load counts nothing for it.
func TestLoad_ANullUnderAValueSchemaExpandsToNothing(t *testing.T) {
	big := "[" + strings.Repeat("x, ", 999) + "x]"
	keys := make([]string, 2000)
	for i := range keys {
		keys[i] = "k" + strconv.Itoa(i) + ": null"
	}
	schema := "{type: object, default: {" + strings.Join(keys, ", ") + "}, additionalPropertiesSchema: {type: array, items: {type: string}, default: " + big + "}}"
	if err := loadInput(schema); err != nil {
		t.Errorf("a default of null values: %v", err)
	}
}

// A mapping with a key that is no string is not filled, so an object with declared fields
// refuses it as a default.
func TestLoad_RefusesADefaultWithAKeyThatIsNoString(t *testing.T) {
	for name, schema := range map[string]string{
		"declared fields": "{type: object, default: {1: x}, properties: {host: {type: string}}}",
		"a value schema":  "{type: object, default: {1: x}, additionalPropertiesSchema: {type: string}}",
	} {
		t.Run(name, func(t *testing.T) {
			wantInvalid(t, loadInput(schema), "spec.inputs.v.default", "key that is not a string")
		})
	}
}

// The record names the keys the filling made null. A key that a caller wrote into the scope
// afterwards is a written value.
func TestExpand_KeepsAValueWrittenIntoTheScope(t *testing.T) {
	m, err := model.Load([]byte(fillDoc(dataPart("          x: \"${ json.encode(inputs.obj.deeper) }\"\n"))))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	c, err := model.Compile(m)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	sc := model.ModelScope(m, map[string]any{"obj": map[string]any{"deeper": map[string]any{}}}, "orders", "shop")
	deeper, ok := sc.Inputs["obj"].(map[string]any)["deeper"].(map[string]any)
	if !ok {
		t.Fatalf("obj.deeper = %#v", sc.Inputs["obj"])
	}
	unwritten := ""
	for k, v := range deeper {
		if v == nil {
			unwritten = k
		}
	}
	if unwritten == "" {
		t.Fatalf("no unwritten field in %#v", deeper)
	}
	deeper[unwritten] = "later"
	comps, err := c.Expand(expandTransformer(t), sc, nil, nil)
	if err != nil {
		t.Fatalf("Expand: %v", err)
	}
	wantData(t, comps[0].Properties, map[string]any{"x": `{"a":"z","` + unwritten + `":"later"}`})
}

// The encoders write an input as a property is written: without the keys that only the filling
// added. A comparison, size() and `in` see them.
func TestRule_EncodersLeaveOutFilledNulls(t *testing.T) {
	doc := fillDoc(dataPart(`          top: "${ json.encode(inputs.obj) }"
          nested: "${ json.encode({'k': [inputs.obj.deeper]}) }"
          yaml: "${ yaml.encode(inputs.obj.deeper) }"
          list: "${ json.encode(inputs.list) }"
          named: "${ json.encode(inputs.byName) }"
          open: "${ json.encode(inputs.open) }"
          throughLocal: "${ json.encode(locals.copy) }"
          yamlLocal: "${ yaml.encode(locals.copy.deeper) }"
          encodedInLocal: "${ locals.text }"
          inText: "a=${ json.encode(inputs.obj.deeper) } b=${ yaml.encode(locals.copy.deeper) }"
          size: "${ string(size(inputs.obj.deeper)) }"
          equal: "${ inputs.obj.deeper == {'a': 'z'} ? 'yes' : 'no' }"
`))
	doc = strings.Replace(doc, "  components:\n",
		"  locals:\n    - name: copy\n      expr: \"${ inputs.obj }\"\n"+
			"    - name: text\n      expr: \"${ yaml.encode(inputs.obj.deeper) }\"\n  components:\n", 1)
	got := emitted(t, doc, map[string]any{
		"obj":    map[string]any{"set": "s", "deeper": map[string]any{}},
		"list":   []any{map[string]any{"n": "one"}},
		"byName": map[string]any{"x": map[string]any{}},
		// a null that the component wrote under a key no schema declares is a value
		"open": map[string]any{"free": nil},
	}, 1)
	whole := `{"deeper":{"a":"z"},"def":"d","preset":{"a":"written","c":"y"},"set":"s"}`
	wantData(t, got[0], map[string]any{
		"top":            whole,
		"nested":         `{"k":[{"a":"z"}]}`,
		"yaml":           "a: z\n",
		"list":           `[{"n":"one","p":"TCP"}]`,
		"named":          `{"x":{"v":"dv"}}`,
		"open":           `{"free":null}`,
		"throughLocal":   whole,
		"yamlLocal":      "a: z\n",
		"encodedInLocal": "a: z\n",
		"inText":         "a={\"a\":\"z\"} b=a: z\n",
		"size":           "2",
		"equal":          "no",
	})
}

// The defaults load, but the filling multiplies them by the items a component writes: the build
// refuses that before it holds them all.
func TestRule_RefusesInputsThatFillWithoutBound(t *testing.T) {
	chain := "{type: string}"
	for range 16 {
		chain = "{type: array, default: [{}, {}], items: {type: object, properties: {n: " + chain + "}}}"
	}
	doc := strings.Replace(modelHeader, "  components:\n",
		"  inputs:\n    v: {type: array, items: {type: object, properties: {n: "+chain+"}}}\n  components:\n", 1) +
		"    - id: cfg\n      name: cfg\n      type: manifests.launcher.gokure.dev@v1\n      properties:\n        inline: \"x\"\n"
	items := make([]any, 10)
	for i := range items {
		items[i] = map[string]any{}
	}
	props := map[string]any{"v": items}
	const want = "the inputs, filled with their defaults, hold more than 1000000 values"
	check := func(t *testing.T, err error) {
		t.Helper()
		if !errors.Is(err, model.ErrLimit) || !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want ErrLimit: %s", err, want)
		}
	}

	t.Run("a build", func(t *testing.T) {
		tr, _ := registered(t, doc)
		comps := orders()
		comps[0].Properties = props
		check(t, transformWith(tr, comps, func(oam.ModelEmit) error { return nil }))
	})
	t.Run("ManifestInlines", func(t *testing.T) {
		m, err := model.Load([]byte(doc))
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		c, err := model.Compile(m)
		if err != nil {
			t.Fatalf("Compile: %v", err)
		}
		_, err = c.ManifestInlines(expandTransformer(t), model.ModelScope(m, props, "orders", "shop"), nil, nil, 0)
		check(t, err)
	})
}

// An expansion records the maps it builds in its own record: the scope it was given can be used
// again, and by two callers at once.
func TestExpand_LeavesTheRecordOfTheScope(t *testing.T) {
	m, err := model.Load([]byte(strings.Replace(fillDoc(dataPart("          x: \"${ locals.copy.def }\"\n")),
		"  components:\n", "  locals:\n    - name: copy\n      expr: \"${ inputs.obj }\"\n  components:\n", 1)))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	c, err := model.Compile(m)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	sc := model.ModelScope(m, map[string]any{"obj": map[string]any{}}, "orders", "shop")
	before := model.FilledMaps(sc)
	if _, err := c.Expand(expandTransformer(t), sc, nil, nil); err != nil {
		t.Fatalf("Expand: %v", err)
	}
	if after := model.FilledMaps(sc); before == 0 || after != before {
		t.Errorf("the record of the scope held %d maps before and %d after", before, after)
	}
}

// Validation removes a null under a value schema before a build reads it, so it reads as not
// written here too, and the value schema's default is not applied to it.
func TestTraitScope_ANullUnderAValueSchemaIsNotWritten(t *testing.T) {
	tr := &model.Trait{Spec: model.TraitSpec{Inputs: map[string]oam.PropertySchema{
		"byName": {Type: oam.PropertyTypeObject, AdditionalPropertiesSchema: &oam.PropertySchema{Type: oam.PropertyTypeString, Default: "d"}},
	}}}
	sc := model.TraitScope(tr, map[string]any{"byName": map[string]any{"x": nil, "y": "1"}}, "app", "shop")
	if want := map[string]any{"y": "1"}; !reflect.DeepEqual(sc.Inputs["byName"], want) {
		t.Errorf("byName = %#v, want %#v", sc.Inputs["byName"], want)
	}
}

func TestLoad_RefusesADefaultOnARequiredInput(t *testing.T) {
	for name, tc := range map[string]struct{ schema, path string }{
		"an input":       {"{type: string, required: true, default: x}", "spec.inputs.v"},
		"a property":     {"{type: object, properties: {a: {type: string, required: true, default: x}}}", "spec.inputs.v.properties.a"},
		"an item":        {"{type: array, items: {type: object, properties: {a: {type: string, required: true, default: x}}}}", "spec.inputs.v.items.properties.a"},
		"a value schema": {"{type: object, additionalPropertiesSchema: {type: object, properties: {a: {type: string, required: true, default: x}}}}", "spec.inputs.v.additionalPropertiesSchema.properties.a"},
	} {
		t.Run(name, func(t *testing.T) {
			doc := strings.Replace(modelHeader, "  components:\n", "  inputs:\n    v: "+tc.schema+"\n  components:\n", 1) +
				dataPart("          x: y\n")
			_, err := model.Load([]byte(doc))
			wantInvalid(t, err, tc.path, "default and required")
		})
	}
}
