package registry_test

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/registry"
)

// A derived-defaults rule publishes no key map (rulesWithoutKeyMap), so this guard
// holds what a map would have said (go-kure/launcher#1631): every top-level key of
// the kind the author writes reaches the kind component unchanged at the same path,
// and the rule adds the rows of its table and nothing else.

// ddRowPaths is the path of the one row of each derived type, in the properties
// of the kind component.
func ddRowPaths() map[string]string {
	paths := map[string]string{"tls-certificate": "secretName"}
	for _, w := range ddWorkloads() {
		paths[w.typ] = w.podPath + ".automountServiceAccountToken"
	}
	return paths
}

// ddEveryKey is a document that writes every top-level key of the kind's schema as
// a marker, and the pod spec of a workload as a map that holds a marker too, so
// that the rows have a parent to fill in.
func ddEveryKey(typ string, schema map[string]oam.PropertySchema, rowPath string) map[string]any {
	props := map[string]any{}
	for key := range schema {
		props[key] = "marker-" + key
	}
	if parts := strings.Split(rowPath, "."); len(parts) > 1 {
		var node any = map[string]any{"marker": "x"}
		for i := len(parts) - 2; i >= 1; i-- {
			node = map[string]any{parts[i]: node}
		}
		props[parts[0]] = node
	}
	delete(props, oam.ObjectNameProperty)
	return props
}

// ddSetAt writes value at the dotted path of props, which must hold every parent.
func ddSetAt(t *testing.T, props map[string]any, path string, value any) {
	t.Helper()
	keys := strings.Split(path, ".")
	cur := props
	for _, k := range keys[:len(keys)-1] {
		next, ok := cur[k].(map[string]any)
		if !ok {
			t.Fatalf("no map at %q of %q", k, path)
		}
		cur = next
	}
	cur[keys[len(keys)-1]] = value
}

// ddDeleteAt removes the dotted path from props, which it first deep-copies.
func ddDeleteAt(props map[string]any, path string) map[string]any {
	out := map[string]any{}
	for k, v := range props {
		out[k] = v
	}
	keys := strings.Split(path, ".")
	if len(keys) == 1 {
		delete(out, keys[0])
		return out
	}
	if child, ok := out[keys[0]].(map[string]any); ok {
		out[keys[0]] = ddDeleteAt(child, strings.Join(keys[1:], "."))
	}
	return out
}

func TestDerivedDefaults_EveryAuthoredKeyLandsUnchanged(t *testing.T) {
	rules := registry.ComponentLoweringRules()
	for typ, rowPath := range ddRowPaths() {
		t.Run(typ, func(t *testing.T) {
			rule := rules[typ]
			schema := rule.(oam.PropertySchemaProvider).PropertySchema()
			lower := func(props map[string]any) oam.Component {
				res, err := rule.LowerComponent(&oam.Component{Name: "app", Type: typ, Properties: props}, lowerContext())
				if err != nil {
					t.Fatalf("lowering: %v", err)
				}
				if len(res.Components) != 1 {
					t.Fatalf("emitted %d components, want the one kind component", len(res.Components))
				}
				return res.Components[0]
			}

			// Every key written, the row's field too: nothing is added and nothing filled.
			full := ddEveryKey(typ, schema, rowPath)
			if rowPath != "" && !strings.Contains(rowPath, ".") {
				full[rowPath] = "marker-row"
			} else {
				ddSetAt(t, full, rowPath, "marker-row")
			}
			member := lower(full)
			if !reflect.DeepEqual(member.Properties, full) {
				t.Errorf("properties changed\n got %v\nwant %v", member.Properties, full)
			}
			if len(member.Filled) != 0 {
				t.Errorf("filled %v with every key authored", member.Filled)
			}

			// The row's field left out: it is the only thing added.
			partial := ddDeleteAt(full, rowPath)
			member = lower(partial)
			if got := slices.Sorted(maps.Keys(member.Filled)); !slices.Equal(got, []string{rowPath}) {
				t.Errorf("filled paths = %v, want [%s]", got, rowPath)
			}
			if !reflect.DeepEqual(ddDeleteAt(member.Properties, rowPath), partial) {
				t.Errorf("a path beside the row changed\n got %v\nwant %v", ddDeleteAt(member.Properties, rowPath), partial)
			}
			if member.Type == typ || member.Name != "app" {
				t.Errorf("emitted %q named %q, want the kind component under the component's name", member.Type, member.Name)
			}
		})
	}
}
