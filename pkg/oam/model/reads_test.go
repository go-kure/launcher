package model

import (
	"reflect"
	"testing"
)

func TestScopeReadsOf(t *testing.T) {
	env, err := newEnv()
	if err != nil {
		t.Fatal(err)
	}
	for src, want := range map[string]scopeReads{
		"inputs.db.size + inputs.db.enabled + inputs.db.size": {inputs: [][]string{{"db", "size"}, {"db", "enabled"}}},
		"inputs.db['size']":               {inputs: [][]string{{"db"}}},
		"'size' in inputs.db":             {inputs: [][]string{{"db"}}},
		"size(inputs)":                    {inputs: [][]string{nil}},
		"locals.a + locals.b.c":           {locals: []string{"a", "b"}, localChains: [][]string{{"a"}, {"b", "c"}}},
		"components.db.rw_service.name":   {components: []string{"db"}},
		".components.db.name":             {components: []string{"db"}},
		"[1].map(locals, locals.a)":       {},
		"[locals.a].map(x, x + inputs.y)": {inputs: [][]string{{"y"}}, locals: []string{"a"}, localChains: [][]string{{"a"}}},
	} {
		parsed, iss := env.Parse(src)
		if iss != nil && iss.Err() != nil {
			t.Fatalf("%s: %v", src, iss.Err())
		}
		if got := scopeReadsOf(parsed.NativeRep().Expr()); !reflect.DeepEqual(got, want) {
			t.Errorf("%s reads %+v, want %+v", src, got, want)
		}
	}
}
