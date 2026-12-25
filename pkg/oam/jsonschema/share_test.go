package jsonschema_test

import (
	"encoding/json"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam/jsonschema"
)

var defName = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// putBack returns the shared form with each reference replaced by the part it
// names. It follows references only where the package says they stand, so one
// anywhere else is left and the result differs from the input. uses counts them.
func putBack(t *testing.T, document map[string]any, uses map[string]int) map[string]any {
	t.Helper()
	defs, _ := document["$defs"].(map[string]any)
	open := map[string]bool{}
	var schema func(v any) any
	object := func(node map[string]any) map[string]any {
		out := maps.Clone(node)
		for _, keyword := range []string{"items", "additionalProperties"} {
			if child, ok := out[keyword]; ok {
				out[keyword] = schema(child)
			}
		}
		if properties, ok := out["properties"].(map[string]any); ok {
			held := map[string]any{}
			for name, child := range properties {
				held[name] = schema(child)
			}
			out["properties"] = held
		}
		return out
	}
	schema = func(v any) any {
		node, ok := v.(map[string]any)
		if !ok {
			return v
		}
		ref, referred := node["$ref"]
		if !referred {
			return object(node)
		}
		text, _ := ref.(string)
		name, found := strings.CutPrefix(text, "#/$defs/")
		part, held := defs[name].(map[string]any)
		if len(node) != 1 || !found || !defName.MatchString(name) || !held || open[name] {
			t.Fatalf("bad reference %v", node)
		}
		// Each part is written once, so its own references are counted once.
		if uses[name]++; uses[name] > 1 {
			count := uses
			uses = map[string]int{}
			defer func() { uses = count }()
		}
		open[name] = true
		defer delete(open, name)
		return object(part)
	}
	root := maps.Clone(document)
	delete(root, "$defs")
	return object(root)
}

func encode(t *testing.T, v any) string {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func share(t *testing.T, document map[string]any) map[string]any {
	t.Helper()
	out, err := jsonschema.Share(document)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// checkShared holds the shared form of document against what Share promises.
func checkShared(t *testing.T, document, out map[string]any) {
	t.Helper()
	uses := map[string]int{}
	if got, want := encode(t, putBack(t, out, uses)), encode(t, document); got != want {
		t.Errorf("with its parts put back the result differs:\n got %s\nwant %s", got, want)
	}
	defs, _ := out["$defs"].(map[string]any)
	for name := range defs {
		if uses[name] < 2 {
			t.Errorf("$defs/%s stands %d times", name, uses[name])
		}
	}
	if len(encode(t, out)) > len(encode(t, document)) {
		t.Error("the result is longer than the input")
	}
}

func TestShareEveryRegisteredType(t *testing.T) {
	all, err := jsonschema.Types(registered(t))
	if err != nil {
		t.Fatal(err)
	}
	shared := 0
	for position, types := range map[string]map[string]map[string]any{
		"component": all.Components, "trait": all.Traits, "policy": all.Policies,
	} {
		for name, document := range types {
			t.Run(position+"/"+name, func(t *testing.T) {
				out := share(t, document)
				checkShared(t, document, out)
				compile(t, out)
				if _, ok := out["$defs"]; ok {
					shared++
				}
			})
		}
	}
	if shared == 0 {
		t.Fatal("no type has a shared part")
	}
}

// part is a schema long enough that holding it once beside a second use pays.
const part = `{"description":"a description long enough to be worth holding once","type":"string"}`

// shortest returns a part of exactly fifty bytes: sharing two of them saves less
// than "$defs" itself costs.
const shortest = `{"description":"0123456789012345","type":"string"}`

func TestShare(t *testing.T) {
	ref := func(name string) string { return `{"$ref":"#/$defs/` + name + `"}` }
	object := func(properties string) string { return `{"properties":{` + properties + `},"type":"object"}` }
	with := func(key, value string) string { return strings.TrimSuffix(part, "}") + `,"` + key + `":` + value + `}` }
	condition := `{"if":{"properties":{"a":` + part + `}},"then":{"properties":{"b":` + part + `}}}`
	either := `{"anyOf":[{"properties":{"a":` + part + `}},{"not":{"properties":{"a":` + part + `}}}]}`

	for name, tc := range map[string]struct{ in, out string }{
		"two equal parts": {
			in:  object(`"a":` + part + `,"b":` + part),
			out: `{"$defs":{"a":` + part + `},"properties":{"a":` + ref("a") + `,"b":` + ref("a") + `},"type":"object"}`,
		},
		"properties named like keywords": {
			in: object(`"$ref":` + part + `,"items":` + part + `,"properties":` + part),
			out: `{"$defs":{"-ref":` + part + `},"properties":{"$ref":` + ref("-ref") + `,"items":` + ref("-ref") +
				`,"properties":` + ref("-ref") + `},"type":"object"}`,
		},
		"values are not schemas": {
			in: object(`"a":{"default":{"properties":{"x":` + part + `,"y":` + part + `}},"type":"object","x-own":{"items":` + part + `}}`),
		},
		"a difference in one extension key": {
			in: object(`"a":` + with("x-own", "1") + `,"b":` + with("x-own", "2")),
		},
		"a repeat inside a shared part": {
			in: object(`"m":` + object(`"x":`+part+`,"y":`+part) + `,"n":` + object(`"x":`+part+`,"y":`+part)),
			out: `{"$defs":{"m":` + object(`"x":`+ref("x")+`,"y":`+ref("x")) + `,"x":` + part + `},"properties":{"m":` + ref("m") +
				`,"n":` + ref("m") + `},"type":"object"}`,
		},
		"a repeat only its parent makes": {
			in:  object(`"m":` + object(`"x":`+part) + `,"n":` + object(`"x":`+part)),
			out: `{"$defs":{"m":` + object(`"x":`+part) + `},"properties":{"m":` + ref("m") + `,"n":` + ref("m") + `},"type":"object"}`,
		},
		"two parts under one name": {
			in: object(`"name":` + part + `,"other":` + object(`"name":`+with("x-own", "1")) + `,"p":` + part + `,"q":` + with("x-own", "1")),
			out: `{"$defs":{"name":` + part + `,"name_2":` + with("x-own", "1") + `},"properties":{"name":` + ref("name") +
				`,"other":` + object(`"name":`+ref("name_2")) + `,"p":` + ref("name") + `,"q":` + ref("name_2") + `},"type":"object"}`,
		},
		"items and additionalProperties": {
			in: object(`"l":{"items":` + part + `,"type":"array"},"m":{"additionalProperties":` + part + `,"type":"object"}`),
			out: `{"$defs":{"l-item":` + part + `},"properties":{"l":{"items":` + ref("l-item") +
				`,"type":"array"},"m":{"additionalProperties":` + ref("l-item") + `,"type":"object"}},"type":"object"}`,
		},
		"a part under a condition stays": {
			in: `{"allOf":[` + condition + `,` + either + `],"properties":{"a":` + part + `,"b":` + part + `},"type":"object"}`,
			out: `{"$defs":{"a":` + part + `},"allOf":[` + condition + `,` + either + `],"properties":{"a":` + ref("a") +
				`,"b":` + ref("a") + `},"type":"object"}`,
		},
		"repeated conditions stay": {
			in: `{"allOf":[` + condition + `,` + condition + `]}`,
		},
		"small repeats stay": {
			in: object(`"a":{"type":"string"},"b":{"type":"string"},"c":` + part + `,"d":` + part),
			out: `{"$defs":{"c":` + part + `},"properties":{"a":{"type":"string"},"b":{"type":"string"},"c":` + ref("c") +
				`,"d":` + ref("c") + `},"type":"object"}`,
		},
		"sharing that would lengthen": {
			in: object(`"a":` + shortest + `,"b":` + shortest),
		},
		"an identifier at the root": {
			in:  `{"$id":"https://example.org/s","properties":{"a":` + part + `,"b":` + part + `}}`,
			out: `{"$defs":{"a":` + part + `},"$id":"https://example.org/s","properties":{"a":` + ref("a") + `,"b":` + ref("a") + `}}`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			want := tc.out
			if want == "" {
				want = tc.in
			}
			var document map[string]any
			decoder := json.NewDecoder(strings.NewReader(tc.in))
			decoder.UseNumber()
			if err := decoder.Decode(&document); err != nil {
				t.Fatal(err)
			}
			out := share(t, document)
			if got := encode(t, out); got != want {
				t.Errorf("got  %s\nwant %s", got, want)
			}
			checkShared(t, document, out)
			// Nothing of the result stands at two places, so a caller may change it.
			plainOnly(t, "result", out)
			seen := map[uintptr]bool{}
			var once func(v any)
			once = func(v any) {
				switch v := v.(type) {
				case map[string]any:
					if seen[reflect.ValueOf(v).Pointer()] {
						t.Errorf("one map stands at two places: %v", v)
					}
					seen[reflect.ValueOf(v).Pointer()] = true
					for _, key := range slices.Sorted(maps.Keys(v)) {
						once(v[key])
					}
				case []any:
					for _, child := range v {
						once(child)
					}
				}
			}
			once(out)
			scribble(out)
			if got := encode(t, document); got != tc.in {
				t.Errorf("the argument changed: %s", got)
			}
		})
	}
}

// TestShareReadsBothListTypes holds a []string a caller added equal to the []any
// the package writes.
func TestShareReadsBothListTypes(t *testing.T) {
	node := func(required any) map[string]any {
		return map[string]any{"type": "object", "description": "long enough to be worth holding once", "required": required}
	}
	out := share(t, map[string]any{"properties": map[string]any{"a": node([]string{"x"}), "b": node([]any{"x"})}})
	defs, _ := out["$defs"].(map[string]any)
	if len(defs) != 1 {
		t.Fatalf("$defs = %v, want one part", defs)
	}
	plainOnly(t, "result", out)
}

func TestShareIsStable(t *testing.T) {
	all, err := jsonschema.Types(registered(t))
	if err != nil {
		t.Fatal(err)
	}
	for name, document := range all.Components {
		if first, second := encode(t, share(t, document)), encode(t, share(t, document)); first != second {
			t.Errorf("%s: two runs differ", name)
		}
	}
}

func TestShareRefuses(t *testing.T) {
	ref := map[string]any{"$ref": "#/$defs/a"}
	under := func(keyword string, v any) map[string]any { return map[string]any{keyword: v} }
	for name, tc := range map[string]struct {
		document map[string]any
		keyword  string
	}{
		"a reference at the root":     {ref, "$ref"},
		"definitions":                 {under("$defs", map[string]any{}), "$defs"},
		"a dynamic reference":         {under("items", under("$dynamicRef", "#a")), "$dynamicRef"},
		"a reference in a property":   {under("properties", under("p", ref)), "$ref"},
		"a reference in a condition":  {under("allOf", []any{under("if", under("properties", under("p", ref)))}), "$ref"},
		"a reference in a negation":   {under("not", ref), "$ref"},
		"an identifier in a property": {under("properties", under("p", under("$id", "urn:x"))), "$id"},
		"an identifier under anyOf":   {under("anyOf", []any{under("$id", "urn:x")}), "$id"},
	} {
		t.Run(name, func(t *testing.T) {
			out, err := jsonschema.Share(tc.document)
			if err == nil || !strings.Contains(err.Error(), "already holds "+tc.keyword) {
				t.Errorf("got %v, %v; want an error naming %s", out, err, tc.keyword)
			}
		})
	}
	for name, document := range map[string]map[string]any{
		"no document":       nil,
		"a value with none": {"default": func() {}},
	} {
		t.Run(name, func(t *testing.T) {
			if out, err := jsonschema.Share(document); err == nil {
				t.Errorf("got %v and no error", out)
			}
		})
	}
}
