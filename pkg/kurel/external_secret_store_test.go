package kurel

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/traits"
	"github.com/go-kure/launcher/pkg/oam/jsonschema"
)

// These tests pin how the `external-secret` trait takes its store from the
// Cluster Profile's ClusterSecretStore classes (go-kure/launcher#2074).

const storeKind = "external-secrets.io/v1/ClusterSecretStore"

// storeProfile has two stores, vault the default.
const storeProfile = classProfileHead + `  classes:
    - {name: vault, type: external-secrets.io/v1/ClusterSecretStore, default: true, keyPattern: "apps/{name}"}
    - {name: aws, type: external-secrets.io/v1/ClusterSecretStore}
`

// noDefaultStoreProfile has two stores and no default.
const noDefaultStoreProfile = classProfileHead + `  classes:
    - {name: vault, type: external-secrets.io/v1/ClusterSecretStore}
    - {name: aws, type: external-secrets.io/v1/ClusterSecretStore}
`

// vaultStoreClasses is one default store, vault, for the tests of other subjects
// whose documents hold an external-secret trait.
func vaultStoreClasses() []oam.ClusterClass {
	return []oam.ClusterClass{{Name: "vault", Type: storeKind, Default: true}}
}

func storeClasses() []oam.ClusterClass {
	return []oam.ClusterClass{{Name: "vault", Type: storeKind, Default: true}, {Name: "aws", Type: storeKind}}
}

func externalSecretApp(props string) string {
	return classApp("        - type: external-secret\n          properties: {secretName: db, data: [{secretKey: password}]" + props + "}\n")
}

func TestExternalSecretStoreFromClasses(t *testing.T) {
	t.Run("the store the trait names", func(t *testing.T) {
		for _, tc := range []struct{ name, props, profile, store string }{
			{"the default", "", storeProfile, "vault"},
			{"null is unwritten", ", store: null", storeProfile, "vault"},
			{"written", ", store: aws", storeProfile, "aws"},
			{"written with no default", ", store: aws", noDefaultStoreProfile, "aws"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				docs, warnings, err := buildPVCDocsWithProfile(t, externalSecretApp(tc.props), tc.profile)
				if err != nil {
					t.Fatalf("build: %v\n%s", err, warnings)
				}
				var spec map[string]any
				for _, d := range docs {
					if d["kind"] == "ExternalSecret" {
						spec, _ = d["spec"].(map[string]any)
					}
				}
				want := map[string]any{"name": tc.store, "kind": "ClusterSecretStore"}
				if !reflect.DeepEqual(spec["secretStoreRef"], want) {
					t.Errorf("secretStoreRef = %v, want %v", spec["secretStoreRef"], want)
				}
				if warnings != "" {
					t.Errorf("unexpected warning: %s", warnings)
				}
				// keyPattern is not read: the derived key stays.
				data, _ := spec["data"].([]any)
				if len(data) != 1 {
					t.Fatalf("data = %v", spec["data"])
				}
				entry, _ := data[0].(map[string]any)
				ref, _ := entry["remoteRef"].(map[string]any)
				if ref["key"] != "default/db" {
					t.Errorf("remoteRef.key = %v, want default/db", ref["key"])
				}
			})
		}
	})

	t.Run("refusals", func(t *testing.T) {
		const external = "`externalsecret` component"
		for _, tc := range []struct {
			name, props, profile string
			want                 []string
		}{
			{"unknown name", ", store: nowhere", storeProfile, []string{"properties.store", `"nowhere"`, "vault, aws"}},
			{"a name and no store", ", store: vault", classlessProfile, []string{`"vault"`, "lists none"}},
			{"no default", "", noDefaultStoreProfile, []string{"`default: true`", "`store`", "vault, aws"}},
			{"no store class", "", classlessProfile, []string{"lists no ClusterSecretStore class", "spec.classes"}},
			{"secretStoreRef", ", secretStoreRef: {name: vault}", storeProfile, []string{"secretStoreRef", "`store`", external}},
			{"provider", ", provider: vault", storeProfile, []string{"provider", "`store`", external}},
			{"scope", ", scope: team", storeProfile, []string{"scope", "`store`", external}},
			{"a store that is no string", ", store: 3", storeProfile, []string{"store", "string"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				_, _, err := buildPVCDocsWithProfile(t, externalSecretApp(tc.props), tc.profile)
				if err == nil {
					t.Fatal("build succeeded, want a refusal")
				}
				for _, want := range tc.want {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("error %q does not name %s", err, want)
					}
				}
			})
		}
	})

	t.Run("an external-secret binding is refused and says what to write", func(t *testing.T) {
		for _, key := range []string{"external-secret", "external-secret.team"} {
			_, err := transformClass(t, externalSecretApp(""), oam.TransformContext{
				Classes:      storeClasses(),
				Capabilities: map[string]oam.CapabilityBinding{key: {Rendering: map[string]any{"secretStoreRef": map[string]any{"name": "x"}}}},
			})
			want := `ClusterProfile capability "` + key + `" is not read: state the cluster's ClusterSecretStores under spec.classes, as entries of type external-secrets.io/v1/ClusterSecretStore, and write refreshInterval on the trait`
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%s: err = %v, want %q", key, err, want)
			}
		}
	})

	t.Run("the old properties are refused without the document check", func(t *testing.T) {
		for _, props := range []string{", secretStoreRef: {name: x}", ", provider: x", ", scope: team"} {
			_, err := transformClass(t, externalSecretApp(props), oam.TransformContext{Classes: storeClasses()})
			if err == nil || !strings.Contains(err.Error(), "`externalsecret` component") {
				t.Errorf("%s: err = %v, want a refusal", props, err)
			}
		}
	})

	t.Run("the result lists each store", func(t *testing.T) {
		for _, tc := range []struct {
			props string
			want  oam.ClassResolution
		}{
			{"", oam.ClassResolution{Component: "owner", Trait: "external-secret", Path: "store", Kind: storeKind, Class: "vault", How: oam.ClassDefaulted}},
			{", store: aws", oam.ClassResolution{Component: "owner", Trait: "external-secret", Path: "store", Kind: storeKind, Class: "aws", How: "named"}},
			{", store: vault", oam.ClassResolution{Component: "owner", Trait: "external-secret", Path: "store", Kind: storeKind, Class: "vault", How: "named"}},
		} {
			result, err := transformClass(t, externalSecretApp(tc.props), oam.TransformContext{Classes: storeClasses()})
			if err != nil {
				t.Fatalf("%q: %v", tc.props, err)
			}
			if want := []oam.ClassResolution{tc.want}; !slices.Equal(result.Classes, want) {
				t.Errorf("%q: Classes = %+v, want %+v", tc.props, result.Classes, want)
			}
		}
	})

	t.Run("the source record says the store came from the classes", func(t *testing.T) {
		for props, how := range map[string]string{"": "default", ", store: aws": "named"} {
			tr := NewBuiltinTransformer()
			app, err := oam.ParseWithExtraTypes([]byte(externalSecretApp(props)), nil, tr.LowerableTypes())
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			_, _, prov, err := tr.TransformWithProvenance(app, oam.TransformContext{Classes: storeClasses()})
			if err != nil {
				t.Fatalf("transform: %v", err)
			}
			got := map[string]oam.Source{}
			for _, e := range prov.Entries {
				if e.Trait == "external-secret" {
					got[e.Path] = e.Source
				}
			}
			if want := (oam.Source{Kind: oam.SourceClass, Detail: how}); got["store"] != want {
				t.Errorf("%q: store = %+v, want %+v", props, got["store"], want)
			}
			if got["refreshInterval"].Kind != oam.SourceBuiltin {
				t.Errorf("%q: refreshInterval = %+v, want the builtin fill", props, got["refreshInterval"])
			}
		}
	})

	t.Run("CanFill reports the missing store class", func(t *testing.T) {
		tr := NewBuiltinTransformer()
		gap := oam.FillGap{Property: "store", Kinds: []string{storeKind}}
		unserved := oam.FillGap{Capability: "external-secrets.io", Kinds: []string{"external-secrets.io/v1/ExternalSecret"}}
		for _, tc := range []struct {
			name    string
			profile oam.ClusterProfileSpec
			want    []oam.FillGap
		}{
			{"the API and no class", oam.ClusterProfileSpec{APIs: []string{"external-secrets.io"}}, []oam.FillGap{gap}},
			{"nothing", oam.ClusterProfileSpec{}, []oam.FillGap{gap, unserved}},
			{"a store class", oam.ClusterProfileSpec{Classes: storeClasses()}, nil},
		} {
			got, err := tr.CanFill("external-secret", tc.profile)
			if err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("%s: CanFill = %+v, want %+v", tc.name, got, tc.want)
			}
		}
	})

	t.Run("the published schema says the store is a name from the profile", func(t *testing.T) {
		schema, err := jsonschema.Property((&traits.ExternalSecretHandler{}).PropertySchema()["store"])
		if err != nil {
			t.Fatalf("schema: %v", err)
		}
		if schema["type"] != "string" || !reflect.DeepEqual(schema[jsonschema.KeyOf], []any{storeKind}) {
			t.Errorf("schema = %v, want a string of %s", schema, storeKind)
		}
		if enum, ok := schema["enum"]; ok {
			t.Errorf("enum = %v, want none: the names are the profile's", enum)
		}
	})

	t.Run("a string with of takes exactly one class type", func(t *testing.T) {
		for name, tc := range map[string]struct {
			of      []string
			refused bool
		}{
			"one kind":                {of: []string{storeKind}},
			"two kinds":               {of: []string{storeKind, "cert-manager.io/v1/ClusterIssuer"}, refused: true},
			"a kind that is no class": {of: []string{"example.com/v1/Other"}, refused: true},
		} {
			schema := oam.PropertySchema{Type: oam.PropertyTypeString, Of: tc.of}
			tr := NewBuiltinTransformer()
			tr.RegisterTrait("of-store", ofStoreTrait{schema})
			_, fillErr := tr.CanFill("of-store", oam.ClusterProfileSpec{Classes: storeClasses()})
			_, publishErr := jsonschema.Property(schema)
			for surface, err := range map[string]error{"CanFill": fillErr, "jsonschema": publishErr} {
				if refused := err != nil && strings.Contains(err.Error(), "exactly one class type"); refused != tc.refused || (err != nil) != tc.refused {
					t.Errorf("%s, %s: err = %v, want refused %v", name, surface, err, tc.refused)
				}
			}
		}
	})

	t.Run("CanFill asks for a class of a class property and of a string with of only", func(t *testing.T) {
		for name, tc := range map[string]struct {
			schema  oam.PropertySchema
			profile oam.ClusterProfileSpec
			gaps    int
		}{
			"an integer with of":  {schema: oam.PropertySchema{Type: oam.PropertyTypeInteger, Of: []string{storeKind}}},
			"a class without of":  {schema: oam.PropertySchema{Type: oam.PropertyTypeClass}, profile: oam.ClusterProfileSpec{Classes: storeClasses()}, gaps: 1},
			"a string with of":    {schema: oam.PropertySchema{Type: oam.PropertyTypeString, Of: []string{storeKind}}, gaps: 1},
			"a string without of": {schema: oam.PropertySchema{Type: oam.PropertyTypeString}},
		} {
			tr := NewBuiltinTransformer()
			tr.RegisterTrait("of-store", ofStoreTrait{tc.schema})
			gaps, err := tr.CanFill("of-store", tc.profile)
			if err != nil || len(gaps) != tc.gaps {
				t.Errorf("%s: gaps = %v, err = %v, want %d", name, gaps, err, tc.gaps)
			}
		}
	})

	t.Run("a named-class property below the top level is a schema error", func(t *testing.T) {
		tr := NewBuiltinTransformer()
		tr.RegisterTrait("nested-store", nestedStoreTrait{})
		app := &oam.Application{
			APIVersion: oam.SupportedAPIVersion, Kind: "Application",
			Metadata: oam.Metadata{Name: "shop", Namespace: "demo"},
			Spec: oam.ApplicationSpec{Components: []oam.Component{{
				Name: "settings", Type: "configmap",
				Properties: map[string]any{"data": map[string]any{"k": "v"}},
				Traits:     []oam.Trait{{Type: "nested-store", Properties: map[string]any{}}},
			}}},
		}
		_, _, err := tr.TransformWithPolicy(app, oam.TransformContext{Namespace: "demo", Classes: storeClasses()})
		if err == nil || !strings.Contains(err.Error(), "where no class is resolved") {
			t.Errorf("err = %v, want a refusal of `of` below the top level", err)
		}
	})

	t.Run("a named-class property of a rule that reads aliases is a schema error", func(t *testing.T) {
		tr := NewBuiltinTransformer()
		tr.RegisterTraitLowering(aliasStoreRule{})
		app := &oam.Application{
			APIVersion: oam.SupportedAPIVersion, Kind: "Application",
			Metadata: oam.Metadata{Name: "shop", Namespace: "demo"},
			Spec: oam.ApplicationSpec{Components: []oam.Component{{
				Name: "settings", Type: "configmap",
				Properties: map[string]any{"data": map[string]any{"k": "v"}},
				Traits:     []oam.Trait{{Type: "alias-store", Properties: map[string]any{"store": "nowhere"}}},
			}}},
		}
		_, _, err := tr.TransformWithPolicy(app, oam.TransformContext{Namespace: "demo", Classes: storeClasses()})
		if err == nil || !strings.Contains(err.Error(), "where no class is resolved") {
			t.Errorf("err = %v, want a refusal of `of` on a rule that reads aliases", err)
		}
	})
}

// ofStoreTrait declares one string property, store, with the schema it is given.
type ofStoreTrait struct{ store oam.PropertySchema }

func (ofStoreTrait) CanHandle(t string) bool { return t == "of-store" }

func (h ofStoreTrait) PropertySchema() map[string]oam.PropertySchema {
	return map[string]oam.PropertySchema{"store": h.store}
}

func (ofStoreTrait) Apply(*oam.Trait, *stack.Application, *stack.Bundle) error { return nil }

// aliasStoreRule is a ClassAliasReader that declares a named-class property,
// which the engine resolves for no such rule.
type aliasStoreRule struct{}

func (aliasStoreRule) TraitType() string       { return "alias-store" }
func (aliasStoreRule) ReadsClassAliases() bool { return true }

func (aliasStoreRule) PropertySchema() map[string]oam.PropertySchema {
	return map[string]oam.PropertySchema{"store": {Type: oam.PropertyTypeString, Of: []string{storeKind}}}
}

func (aliasStoreRule) LowerTrait(*oam.Trait, oam.LoweringContext) (oam.LoweringResult, error) {
	return oam.LoweringResult{}, errors.New("the rule must not be handed an unchecked store")
}

// nestedStoreTrait declares a named-class property below the top level, which no
// transform would resolve.
type nestedStoreTrait struct{}

func (nestedStoreTrait) CanHandle(t string) bool { return t == "nested-store" }

func (nestedStoreTrait) PropertySchema() map[string]oam.PropertySchema {
	return map[string]oam.PropertySchema{
		"backup": {Type: oam.PropertyTypeObject, Properties: map[string]oam.PropertySchema{
			"store": {Type: oam.PropertyTypeString, Of: []string{storeKind}},
		}},
	}
}

func (nestedStoreTrait) Apply(*oam.Trait, *stack.Application, *stack.Bundle) error { return nil }
