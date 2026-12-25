package kurel

import (
	"reflect"
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/jsonschema"
)

// These tests pin a string with `of` that a trait can do without
// (oam.PropertySchema.OfOptional), and the class the engine hands a handler
// (oam.Trait.Class, go-kure/launcher#2078).

// classProbe records what the handler of the of-probe trait was given.
type classProbe struct {
	schema oam.PropertySchema

	store   any
	written bool
	class   oam.ClusterClass
	found   bool
}

func (*classProbe) CanHandle(t string) bool { return t == "of-probe" }

func (p *classProbe) PropertySchema() map[string]oam.PropertySchema {
	return map[string]oam.PropertySchema{"store": p.schema}
}

func (p *classProbe) Apply(trait *oam.Trait, _ *stack.Application, _ *stack.Bundle) error {
	p.store, p.written = trait.Properties["store"]
	p.class, p.found = trait.Class("store")
	return nil
}

func optionalStore() oam.PropertySchema {
	return oam.PropertySchema{Type: oam.PropertyTypeString, Of: []string{storeKind}, OfOptional: true}
}

func runClassProbe(t *testing.T, schema oam.PropertySchema, props map[string]any, classes []oam.ClusterClass) (*classProbe, error) {
	t.Helper()
	probe := &classProbe{schema: schema}
	tr := NewBuiltinTransformer()
	tr.RegisterTrait("of-probe", probe)
	app := &oam.Application{
		APIVersion: oam.SupportedAPIVersion, Kind: "Application",
		Metadata: oam.Metadata{Name: "shop", Namespace: "demo"},
		Spec: oam.ApplicationSpec{Components: []oam.Component{{
			Name: "settings", Type: "configmap",
			Properties: map[string]any{"data": map[string]any{"k": "v"}},
			Traits:     []oam.Trait{{Type: "of-probe", Properties: props}},
		}}},
	}
	_, _, err := tr.TransformWithPolicy(app, oam.TransformContext{Namespace: "demo", Classes: classes})
	return probe, err
}

func TestOptionalNamedClass(t *testing.T) {
	stores := []oam.ClusterClass{
		{Name: "vault", Type: storeKind, Default: true, KeyPattern: "apps/{secret}"},
		{Name: "aws", Type: storeKind},
	}
	noDefault := []oam.ClusterClass{{Name: "vault", Type: storeKind}, {Name: "aws", Type: storeKind}}

	t.Run("no class listed leaves the property out", func(t *testing.T) {
		for _, props := range []map[string]any{{}, {"store": nil}} {
			probe, err := runClassProbe(t, optionalStore(), props, nil)
			if err != nil {
				t.Fatalf("%v: %v", props, err)
			}
			if probe.written || probe.found {
				t.Errorf("%v: store = %v (written %v), class found %v, want neither", props, probe.store, probe.written, probe.found)
			}
		}
	})

	t.Run("the default class", func(t *testing.T) {
		probe, err := runClassProbe(t, optionalStore(), map[string]any{}, stores)
		if err != nil {
			t.Fatal(err)
		}
		if probe.store != "vault" || !probe.found || !reflect.DeepEqual(probe.class, stores[0]) {
			t.Errorf("store = %v, class = %+v (%v), want vault and %+v", probe.store, probe.class, probe.found, stores[0])
		}
	})

	t.Run("a named class", func(t *testing.T) {
		probe, err := runClassProbe(t, optionalStore(), map[string]any{"store": "aws"}, stores)
		if err != nil {
			t.Fatal(err)
		}
		if probe.store != "aws" || !probe.found || !reflect.DeepEqual(probe.class, stores[1]) {
			t.Errorf("store = %v, class = %+v (%v), want aws and %+v", probe.store, probe.class, probe.found, stores[1])
		}
	})

	t.Run("refusals stay", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			props   map[string]any
			classes []oam.ClusterClass
			want    string
		}{
			{"a name with no class listed", map[string]any{"store": "vault"}, nil, "lists none"},
			{"an unknown name", map[string]any{"store": "nowhere"}, stores, `"nowhere"`},
			{"classes and no default", map[string]any{}, noDefault, "`default: true`"},
		} {
			_, err := runClassProbe(t, optionalStore(), tc.props, tc.classes)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("%s: err = %v, want %q", tc.name, err, tc.want)
			}
		}
	})

	t.Run("a required string with of is unchanged", func(t *testing.T) {
		schema := oam.PropertySchema{Type: oam.PropertyTypeString, Of: []string{storeKind}}
		_, err := runClassProbe(t, schema, map[string]any{}, nil)
		if err == nil || !strings.Contains(err.Error(), "lists no ClusterSecretStore class") {
			t.Errorf("err = %v, want the missing class refused", err)
		}
	})

	t.Run("CanFill asks for no class", func(t *testing.T) {
		tr := NewBuiltinTransformer()
		tr.RegisterTrait("of-probe", &classProbe{schema: optionalStore()})
		gaps, err := tr.CanFill("of-probe", oam.ClusterProfileSpec{})
		if err != nil || len(gaps) != 0 {
			t.Errorf("gaps = %v, err = %v, want none", gaps, err)
		}
	})

	t.Run("the published schema says so", func(t *testing.T) {
		schema, err := jsonschema.Property(optionalStore())
		if err != nil {
			t.Fatal(err)
		}
		if schema[jsonschema.KeyOfOptional] != true || !reflect.DeepEqual(schema[jsonschema.KeyOf], []any{storeKind}) {
			t.Errorf("schema = %v, want an optional class of %s", schema, storeKind)
		}
	})

	t.Run("ofOptional is only for a string with of", func(t *testing.T) {
		for name, schema := range map[string]oam.PropertySchema{
			"no of":   {Type: oam.PropertyTypeString, OfOptional: true},
			"a class": {Type: oam.PropertyTypeClass, Of: []string{"storage.k8s.io/v1/StorageClass"}, OfOptional: true},
		} {
			_, err := runClassProbe(t, schema, map[string]any{"store": "vault"}, stores)
			if err == nil || !strings.Contains(err.Error(), "ofOptional") {
				t.Errorf("%s: err = %v, want a schema error", name, err)
			}
		}
	})
}

// TestStoreKeyPatternPlaceholders: a key pattern holds the three placeholders
// only, and is not written empty.
func TestStoreKeyPatternPlaceholders(t *testing.T) {
	profile := func(pattern string) string {
		return classProfileHead + "  classes:\n    - {name: vault, type: " + storeKind + ", keyPattern: '" + pattern + "'}\n"
	}

	for _, pattern := range []string{"apps", "apps/{name}", "{namespace}-{name}-{secret}", "{secret}/{secret}"} {
		if _, err := oam.ParseClusterProfile([]byte(profile(pattern))); err != nil {
			t.Errorf("%q: %v", pattern, err)
		}
	}

	for _, pattern := range []string{"", "apps/{app}", "apps/{Name}", "apps/{name", "apps/name}", "apps/{}", "apps/{{name}}", "apps/{name}}"} {
		_, err := oam.ParseClusterProfile([]byte(profile(pattern)))
		if err == nil || !strings.Contains(err.Error(), "spec.classes[0].keyPattern") {
			t.Errorf("%q: err = %v, want the pattern refused", pattern, err)
		}
	}

	t.Run("written empty behind a merge key", func(t *testing.T) {
		doc := classProfileHead + "  classes:\n    - {<<: {keyPattern: ''}, name: vault, type: " + storeKind + "}\n"
		_, err := oam.ParseClusterProfile([]byte(doc))
		if err == nil || !strings.Contains(err.Error(), "spec.classes[0].keyPattern") {
			t.Errorf("err = %v, want the pattern refused", err)
		}
	})

	t.Run("a class a Go caller built", func(t *testing.T) {
		classes := []oam.ClusterClass{{Name: "vault", Type: storeKind, KeyPattern: "apps/{app}"}}
		_, err := runClassProbe(t, optionalStore(), map[string]any{"store": "vault"}, classes)
		if err == nil || !strings.Contains(err.Error(), "spec.classes[0].keyPattern") {
			t.Errorf("err = %v, want the pattern refused", err)
		}
	})
}
