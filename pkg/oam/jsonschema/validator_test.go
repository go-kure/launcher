package jsonschema_test

import (
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-kure/kure/pkg/stack"
	"gopkg.in/yaml.v3"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/jsonschema"
)

// probe is a handler that declares whatever a case gives it.
type probe struct {
	properties map[string]oam.PropertySchema
	exclusive  []oam.ExclusiveGroup
	atLeastOne []oam.AtLeastOneGroup
}

func (p probe) CanHandle(string) bool                         { return true }
func (p probe) PropertySchema() map[string]oam.PropertySchema { return p.properties }
func (p probe) ExclusiveProperties() []oam.ExclusiveGroup     { return p.exclusive }
func (p probe) AtLeastOneProperties() []oam.AtLeastOneGroup   { return p.atLeastOne }
func (p probe) ToApplicationConfig(*oam.Component, string) (stack.ApplicationConfig, error) {
	return nil, nil
}

// TestSchemaAgainstValidator holds the schema and the check of an authored
// document side by side. Where they differ, the case says why; README.md lists
// the same differences.
func TestSchemaAgainstValidator(t *testing.T) {
	type S = oam.PropertySchema
	str := S{Type: oam.PropertyTypeString}
	requiredStr := S{Type: oam.PropertyTypeString, Required: true}
	object := func(properties map[string]S) S { return S{Type: oam.PropertyTypeObject, Properties: properties} }
	one := func(s S) probe { return probe{properties: map[string]S{"p": s}} }
	value := func(v any) map[string]any { return map[string]any{"p": v} }
	integerOrString := S{Types: []oam.PropertyType{oam.PropertyTypeInteger, oam.PropertyTypeString}, Enum: []any{1, "a"}}
	ab := map[string]S{"a": str, "b": str}
	group := oam.ExclusiveGroup{Keys: []string{"a", "b"}}
	requiredGroup := oam.ExclusiveGroup{Keys: []string{"a", "b"}, Required: true}
	// An open object a handler decodes into an API type, holding the key "a".
	apiType := func(a S) S {
		return S{Type: oam.PropertyTypeObject, GoValue: true, AdditionalProperties: true, Properties: map[string]S{"a": a}}
	}
	lists := map[string]S{"l": {Type: oam.PropertyTypeArray, Items: &str}, "m": {Type: oam.PropertyTypeArray, Items: &str}}
	when := map[string]S{"mode": str, "name": {Type: oam.PropertyTypeString, RequiredWhen: &oam.RequiredWhen{Key: "mode", Equals: "named"}}}
	whenWritten := map[string]S{"mode": str, "name": {Type: oam.PropertyTypeString, RequiredWhen: &oam.RequiredWhen{Key: "mode"}}}

	// A feature as a loader builds it, and a plain property beside it in a group.
	feature := func(on bool) S {
		return S{Type: oam.PropertyTypeObject, EnabledByDefault: &on, Properties: map[string]S{
			"enabled": {Type: oam.PropertyTypeBoolean, Default: on, Required: !on},
			"host":    {Type: oam.PropertyTypeString, RequiredWhen: &oam.RequiredWhen{Key: "enabled", Equals: true}},
		}}
	}
	besideURL := func(on bool, required bool) probe {
		return probe{
			properties: map[string]S{"url": str, "p": feature(on)},
			exclusive:  []oam.ExclusiveGroup{{Keys: []string{"url", "p"}, Required: required}},
		}
	}
	// nested puts a type's properties and exclusive group on one object property.
	nested := func(p probe) probe {
		return one(S{Type: oam.PropertyTypeObject, Properties: p.properties, Exclusive: p.exclusive})
	}
	defaulted := map[string]S{"mode": {Type: oam.PropertyTypeString, Default: "named"}, "name": {Type: oam.PropertyTypeString, RequiredWhen: &oam.RequiredWhen{Key: "mode", Equals: "named"}}}

	// The same rule on a key with no type, which alone takes a written null.
	untyped := func(held any) map[string]S {
		return map[string]S{"mode": {Default: held}, "name": {Type: oam.PropertyTypeString, RequiredWhen: &oam.RequiredWhen{Key: "mode", Equals: "named"}}}
	}

	const (
		stricterNull = "stricter: launcher treats a null there as not written"
		stricterAll  = "stricter: the schema describes the whole element"
	)
	cases := []struct {
		name              string
		handler           probe
		written           map[string]any
		validator, schema bool
		differs           string
	}{
		{"null at an optional typed key", one(str), value(nil), true, false, stricterNull},
		{"null at an optional untyped key", one(S{}), value(nil), true, true, ""},
		{"null at a required nullable key", one(S{Type: oam.PropertyTypeString, Required: true, Nullable: true}), value(nil), true, true, ""},
		{"null at a required nullable untyped key", one(S{Required: true, Nullable: true}), value(nil), true, true, ""},
		{"null item of a nullable item schema", one(S{Type: oam.PropertyTypeArray, Items: &S{Type: oam.PropertyTypeString, Nullable: true}}), value([]any{nil}), true, true, ""},
		{"null at a nullable key with a set", one(S{Type: oam.PropertyTypeString, Nullable: true, Enum: []any{"x"}}), value(nil), false, false, ""},
		{"null nullable key beside another of a group", probe{properties: map[string]S{"a": {Type: oam.PropertyTypeString, Nullable: true}, "b": str}, exclusive: []oam.ExclusiveGroup{group}}, map[string]any{"a": nil, "b": "2"}, false, false, ""},
		{"at-least-one, a nullable key written null", nested(probe{properties: map[string]S{"a": {Type: oam.PropertyTypeString, Nullable: true}}, atLeastOne: []oam.AtLeastOneGroup{{Keys: []string{"a"}}}}), value(map[string]any{"a": nil}), true, true, ""},
		{"null at a required typed key", one(requiredStr), value(nil), false, false, ""},
		{"null at a required untyped key", one(S{Required: true}), value(nil), false, false, ""},
		{"null item of a typed list", one(S{Type: oam.PropertyTypeArray, Items: &str}), value([]any{nil}), false, false, ""},
		{"null item of an untyped item schema", one(S{Type: oam.PropertyTypeArray, Items: &S{}}), value([]any{nil}), false, false, ""},
		{"null item of a list with no item schema", one(S{Type: oam.PropertyTypeArray}), value([]any{nil}), false, false, ""},
		{"null under a typed map value", one(S{Type: oam.PropertyTypeObject, AdditionalPropertiesSchema: &str}), value(map[string]any{"k": nil}), true, false, stricterNull},
		{"null under an open object", one(S{Type: oam.PropertyTypeObject, AdditionalProperties: true}), value(map[string]any{"k": nil}), true, true, ""},
		{"1.0 for an integer", one(S{Type: oam.PropertyTypeInteger}), value(1.0), true, true, ""},
		{"1.5 for an integer", one(S{Type: oam.PropertyTypeInteger}), value(1.5), false, false, ""},
		{"enum member", one(S{Type: oam.PropertyTypeString, Enum: []any{"x"}}), value("x"), true, true, ""},
		{"not an enum member", one(S{Type: oam.PropertyTypeString, Enum: []any{"x"}}), value("y"), false, false, ""},
		{"union enum, integer member", one(integerOrString), value(1), true, true, ""},
		{"union enum, string member", one(integerOrString), value("a"), true, true, ""},
		{"union enum, other string", one(integerOrString), value("b"), false, false, ""},
		{"union, neither type", one(S{Types: integerOrString.Types}), value(true), false, false, ""},
		{"a string that is no quantity", one(str), value("plenty"), true, true, ""},
		{"wrong type", one(str), value(1), false, false, ""},
		{"nested required key left out", one(object(map[string]S{"a": requiredStr})), value(map[string]any{}), false, false, ""},
		{"top-level required key left out", one(requiredStr), map[string]any{}, false, false, ""},
		{"required exclusive group at top level, none set", probe{properties: ab, exclusive: []oam.ExclusiveGroup{requiredGroup}}, map[string]any{}, true, false, stricterAll},
		{"at-least-one at top level, none set", probe{properties: ab, atLeastOne: []oam.AtLeastOneGroup{{Keys: []string{"a", "b"}}}}, map[string]any{}, true, false, stricterAll},
		{"exclusive group at top level, both set", probe{properties: ab, exclusive: []oam.ExclusiveGroup{group}}, map[string]any{"a": "1", "b": "2"}, false, false, ""},
		{"nested exclusive group, both set", one(S{Type: oam.PropertyTypeObject, Properties: ab, Exclusive: []oam.ExclusiveGroup{group}}), value(map[string]any{"a": "1", "b": "2"}), false, false, ""},
		{"nested exclusive group, one set", one(S{Type: oam.PropertyTypeObject, Properties: ab, Exclusive: []oam.ExclusiveGroup{group}}), value(map[string]any{"a": "1"}), true, true, ""},
		{"nested required exclusive group, none set", one(S{Type: oam.PropertyTypeObject, Properties: ab, Exclusive: []oam.ExclusiveGroup{requiredGroup}}), value(map[string]any{}), false, false, ""},
		{"nested at-least-one, empty lists", one(S{Type: oam.PropertyTypeObject, Properties: lists, AtLeastOne: []oam.AtLeastOneGroup{{Keys: []string{"l", "m"}}}}), value(map[string]any{"l": []any{}}), false, false, ""},
		{"nested at-least-one, one list", one(S{Type: oam.PropertyTypeObject, Properties: lists, AtLeastOne: []oam.AtLeastOneGroup{{Keys: []string{"l", "m"}}}}), value(map[string]any{"l": []any{"x"}}), true, true, ""},
		{"required-when holds, key left out", one(object(when)), value(map[string]any{"mode": "named"}), false, false, ""},
		{"required-when does not hold", one(object(when)), value(map[string]any{"mode": "other"}), true, true, ""},
		{"required-when on any value, key left out", one(object(whenWritten)), value(map[string]any{"mode": "other"}), false, false, ""},
		{"required-when on the key's default, nothing written", one(object(defaulted)), value(map[string]any{}), false, false, ""},
		{"required-when on the key's default, another value", one(object(defaulted)), value(map[string]any{"mode": "other"}), true, true, ""},
		{"required-when on an untyped key's default, a null written", one(object(untyped("named"))), value(map[string]any{"mode": nil}), false, false, ""},
		{"required-when on an untyped key's default, a null and the key", one(object(untyped("named"))), value(map[string]any{"mode": nil, "name": "n"}), true, true, ""},
		{"required-when on an untyped key with no default, a null written", one(object(untyped(nil))), value(map[string]any{"mode": nil}), true, true, ""},
		{"required-when on an untyped key with another default, a null written", one(object(untyped("other"))), value(map[string]any{"mode": nil}), true, true, ""},
		{"a feature off by default, written without its switch", one(feature(false)), value(map[string]any{"host": "h"}), false, false, ""},
		{"a feature off by default, switched off", one(feature(false)), value(map[string]any{"enabled": false}), true, true, ""},
		{"a feature switched on without its field", one(feature(false)), value(map[string]any{"enabled": true}), false, false, ""},
		{"a feature on by default, written empty", one(feature(true)), value(map[string]any{}), false, false, ""},
		{"a feature on by default, switched off", one(feature(true)), value(map[string]any{"enabled": false}), true, true, ""},
		{"exclusive, a feature off by default beside a value", besideURL(false, false), map[string]any{"url": "u"}, true, true, ""},
		{"exclusive, a feature switched off beside a value", besideURL(false, false), map[string]any{"url": "u", "p": map[string]any{"enabled": false}}, true, true, ""},
		{"exclusive, a feature switched on beside a value", besideURL(false, false), map[string]any{"url": "u", "p": map[string]any{"enabled": true, "host": "h"}}, false, false, ""},
		{"exclusive, a feature on by default beside a value", besideURL(true, false), map[string]any{"url": "u"}, false, false, ""},
		{"exclusive, a default-on feature switched off beside a value", besideURL(true, false), map[string]any{"url": "u", "p": map[string]any{"enabled": false}}, true, true, ""},
		// Nested, so that launcher holds the group's minimum too.
		{"required exclusive, a default-on feature alone and not written", nested(besideURL(true, true)), value(map[string]any{}), true, true, ""},
		{"required exclusive, a default-on feature switched off and nothing else", nested(besideURL(true, true)), value(map[string]any{"p": map[string]any{"enabled": false}}), false, false, ""},
		{"undeclared key of a closed object", one(object(ab)), value(map[string]any{"c": "1"}), false, false, ""},
		{"any key of an open object", one(S{Type: oam.PropertyTypeObject, AdditionalProperties: true}), value(map[string]any{"c": "1"}), true, true, ""},
		{"a nullable object with an exclusive group, written null", one(S{Type: oam.PropertyTypeObject, Nullable: true, Properties: ab, Exclusive: []oam.ExclusiveGroup{group}}), value(nil), true, true, ""},
		{"a nullable object with a required group, written null", one(S{Type: oam.PropertyTypeObject, Nullable: true, Properties: ab, Exclusive: []oam.ExclusiveGroup{requiredGroup}}), value(nil), true, true, ""},
		{"a nullable object with an exclusive group, both set", one(S{Type: oam.PropertyTypeObject, Nullable: true, Properties: ab, Exclusive: []oam.ExclusiveGroup{group}}), value(map[string]any{"a": "1", "b": "2"}), false, false, ""},
		{"null at a nullable class key", one(S{Type: oam.PropertyTypeClass, Nullable: true, Of: []string{"storage.k8s.io/v1/StorageClass"}}), value(nil), true, true, ""},
		{"a required switch that is nullable, written null", one(S{Type: oam.PropertyTypeObject, EnabledByDefault: new(bool), Properties: map[string]S{
			"enabled": {Type: oam.PropertyTypeBoolean, Required: true, Nullable: true},
		}}), value(map[string]any{"enabled": nil}), true, true, ""},
		{"a required nullable key in another letter case, on an API type", one(apiType(S{Type: oam.PropertyTypeString, Required: true, Nullable: true})), value(map[string]any{"A": nil}), true, false,
			"stricter: JSON Schema matches names by their exact case"},
		{"a key in another letter case", one(object(ab)), value(map[string]any{"A": "1"}), false, false, ""},
		{"a platform-reserved key", one(S{Type: oam.PropertyTypeString, PlatformReserved: true}), value("x"), false, true,
			"looser: the same schema describes the platform's rendering, which writes the key"},
		{"null at an optional key with an enum and no type", one(S{Enum: []any{"x"}}), value(nil), true, false, stricterNull},
		{"an integer above the int range", one(S{Type: oam.PropertyTypeInteger}), value(uint64(math.MaxInt64) + 1), false, true,
			"looser: launcher cannot hold the number"},
		{"a whole float above the int range", one(S{Type: oam.PropertyTypeInteger}), value(1e20), true, true, ""},
		{"a whole float below the int range", one(S{Type: oam.PropertyTypeInteger}), value(-1e20), true, true, ""},
		{"an unquoted date for an integer of an API type", one(S{Type: oam.PropertyTypeInteger, GoValue: true}),
			value(time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)), true, false,
			"stricter: launcher leaves a date there to the decode"},
		{"both keys of a group, on an API type",
			one(S{Type: oam.PropertyTypeObject, GoValue: true, AdditionalProperties: true, Properties: ab, Exclusive: []oam.ExclusiveGroup{group}}),
			value(map[string]any{"a": "x", "b": "y"}), false, false, ""},
		{"a second key of a group in another letter case, on an API type",
			one(S{Type: oam.PropertyTypeObject, GoValue: true, AdditionalProperties: true, Properties: ab, Exclusive: []oam.ExclusiveGroup{group}}),
			value(map[string]any{"a": "x", "B": "y"}), false, true,
			"looser: JSON Schema matches names by their exact case"},
		{"a wrong value under a key in another letter case, on an API type", one(apiType(str)), value(map[string]any{"A": 1}), false, true,
			"looser: JSON Schema matches names by their exact case"},
		{"a required key in another letter case, on an API type", one(apiType(requiredStr)), value(map[string]any{"A": "1"}), true, false,
			"stricter: JSON Schema matches names by their exact case"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tr := oam.NewTransformer(nil, nil)
			tr.RegisterComponent("probe", tc.handler)
			app := &oam.Application{Spec: oam.ApplicationSpec{Components: []oam.Component{{Name: "c", Type: "probe", Properties: tc.written}}}}
			_, err := tr.ValidateAuthoredProperties(app)
			if got := err == nil; got != tc.validator {
				t.Errorf("validator accepts = %v, want %v (%v)", got, tc.validator, err)
			}
			document, err := jsonschema.Object(tc.handler.properties, tc.handler.exclusive, tc.handler.atLeastOne)
			if err != nil {
				t.Fatal(err)
			}
			err = compile(t, document).Validate(asRead(t, tc.written))
			if got := err == nil; got != tc.schema {
				t.Errorf("schema accepts = %v, want %v (%v)", got, tc.schema, err)
			}
			err = compile(t, share(t, document)).Validate(asRead(t, tc.written))
			if got := err == nil; got != tc.schema {
				t.Errorf("shared schema accepts = %v, want %v (%v)", got, tc.schema, err)
			}
			if (tc.validator != tc.schema) != (tc.differs != "") {
				t.Errorf("a difference needs its reason, and only a difference: %q", tc.differs)
			}
		})
	}
}

// TestSchemaAcceptsGatedProperty pins the version gates: the build refuses a
// property whose gate is off on the target, and the schema takes no target.
func TestSchemaAcceptsGatedProperty(t *testing.T) {
	handler := probe{properties: map[string]oam.PropertySchema{"a": {Type: oam.PropertyTypeString, Gate: "EnvFiles"}}}
	written := map[string]any{"a": "x"}
	tr := oam.NewTransformer(nil, nil)
	tr.RegisterComponent("probe", handler)
	app := &oam.Application{Spec: oam.ApplicationSpec{Components: []oam.Component{{Name: "c", Type: "probe", Properties: written}}}}
	_, err := tr.ValidateAuthoredPropertiesForTarget(app, &oam.KubernetesVersion{Major: 1, Minor: 34})
	if err == nil {
		t.Fatal("the build takes a property whose gate is off")
	}
	for _, named := range []string{"properties.a", "feature gate EnvFiles"} {
		if !strings.Contains(err.Error(), named) {
			t.Errorf("the refusal does not name %q: %v", named, err)
		}
	}
	if _, err := tr.ValidateAuthoredPropertiesForTarget(app, &oam.KubernetesVersion{Major: 1, Minor: 35}); err != nil {
		t.Errorf("the build refuses it with the gate on: %v", err)
	}
	document, err := jsonschema.Object(handler.properties, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := compile(t, document).Validate(asRead(t, written)); err != nil {
		t.Errorf("schema refuses it: %v", err)
	}
}

// refusedAsWritten names each entry of a document that launcher accepts and the
// schema refuses, with what it is refused for: one key, or the nulls its maps
// write.
var refusedAsWritten = map[string]struct {
	key          string
	withoutNulls bool
	reason       string
}{
	everyKey + "main-db":        {withoutNulls: true, reason: everyKeyNulls},
	everyKey + "restored-db":    {withoutNulls: true, reason: everyKeyNulls},
	ownKinds + "artifact-plain": {withoutNulls: true, reason: everyKeyNulls},
	ownKinds + "cache":          {withoutNulls: true, reason: everyKeyNulls},
	ownKinds + "web":            {withoutNulls: true, reason: everyKeyNulls},
	ownKinds + "web-tls":        {withoutNulls: true, reason: everyKeyNulls},
}

const (
	everyKey      = "../../kurel/testdata/postgresql-every-key/app.yaml: component "
	ownKinds      = "../../kurel/testdata/own-kinds-every-key/app.yaml: component "
	everyKeyNulls = "writes null to pin that the build reads it as not written"
)

// withoutNulls returns v without the map entries that hold null, at every depth.
// A null that is a list's element stays.
func withoutNulls(v any) any {
	switch v := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for key, value := range v {
			if value != nil {
				out[key] = withoutNulls(value)
			}
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, value := range v {
			out[i] = withoutNulls(value)
		}
		return out
	default:
		return v
	}
}

// unreadExamples names each example launcher cannot read without types the
// package declares, and those types. Every other entry of such an example needs
// a schema here; any other example that drops out fails the test.
var unreadExamples = map[string][]string{
	"../../../examples/custom-component/app.yaml": {"batch-job"},
	"../../../examples/custom-model/app.yaml":     {"queue-consumers.example.org@v1"},
	"../../../examples/custom-trait/app.yaml":     {"stamp.example.org@v1"},
	"../../../examples/redis-trait/app.yaml":      {"redis.example.org@v1"},
}

// TestAcceptedDocumentsPass holds every component, trait and policy of the
// repository's documents that launcher accepts against its type's schema.
//
// A test document launcher refuses is left out: many are written to be refused.
func TestAcceptedDocumentsPass(t *testing.T) {
	tr := registered(t)
	all, err := jsonschema.Types(tr)
	if err != nil {
		t.Fatal(err)
	}
	var files []string
	for _, pattern := range []string{"../../../examples/*.yaml", "../../../examples/*/app.yaml", "../../kurel/testdata/*/*.yaml"} {
		found, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range found {
			files = append(files, filepath.ToSlash(file))
		}
	}

	// The key a type is registered under, by its qualified name: a document may
	// write either, or a short name.
	keys := map[oam.Position]map[string]string{oam.PositionComponent: {}, oam.PositionTrait: {}, oam.PositionPolicy: {}}
	for _, entry := range tr.TypeCatalog() {
		keys[entry.Position][entry.QualifiedName] = entry.Key
	}
	keyOf := func(position oam.Position, written string, resolve func(string) (oam.TypeID, error)) string {
		if id, err := resolve(written); err == nil {
			if key, ok := keys[position][id.String()]; ok {
				return key
			}
		}
		return written
	}

	checked, excepted := 0, map[string]bool{}
	check := func(t *testing.T, document map[string]any, where string, properties map[string]any) {
		t.Helper()
		if document == nil {
			t.Errorf("%s: launcher accepts it and no schema was written for its type", where)
			return
		}
		if properties == nil {
			properties = map[string]any{}
		}
		checked++
		schema, shared := compile(t, document), compile(t, share(t, document))
		if written, again := schema.Validate(asRead(t, properties)) == nil, shared.Validate(asRead(t, properties)) == nil; written != again {
			t.Errorf("%s: the schema accepts = %v, its shared form %v", where, written, again)
		}
		if exception, ok := refusedAsWritten[where]; ok {
			excepted[where] = true
			if schema.Validate(asRead(t, properties)) == nil {
				t.Errorf("%s passes as written: remove it from refusedAsWritten (%s)", where, exception.reason)
			}
			properties = maps.Clone(properties)
			delete(properties, exception.key)
			if exception.withoutNulls {
				properties = withoutNulls(properties).(map[string]any)
			}
		}
		if err := schema.Validate(asRead(t, properties)); err != nil {
			t.Errorf("%s: %v", where, err)
		}
	}
	// hold checks each entry of app, except those of a type in declared, which the
	// package declares itself.
	hold := func(t *testing.T, file string, app *oam.Application, declared []string) {
		t.Helper()
		entry := func(written string, document map[string]any, where string, properties map[string]any) {
			t.Helper()
			if !slices.Contains(declared, written) {
				check(t, document, where, properties)
			}
		}
		for _, component := range app.Spec.Components {
			where := file + ": component " + component.Name
			key := keyOf(oam.PositionComponent, component.Type, tr.ResolveComponentType)
			entry(component.Type, all.Components[key], where, component.Properties)
			for _, trait := range component.Traits {
				key := keyOf(oam.PositionTrait, trait.Type, tr.ResolveTraitType)
				entry(trait.Type, all.Traits[key], where+" trait "+trait.Type, trait.Properties)
			}
		}
		for _, policy := range app.Spec.Policies {
			key := keyOf(oam.PositionPolicy, policy.Type, tr.ResolvePolicyType)
			entry(policy.Type, all.Policies[key], file+": policy "+policy.Name, policy.Properties)
		}
	}
	unread := map[string]bool{}
	skip := func(file string, data []byte, err error) {
		t.Helper()
		if !strings.HasPrefix(file, "../../../examples/") {
			return
		}
		unread[file] = true
		declared, ok := unreadExamples[file]
		if !ok {
			t.Errorf("%s is not checked: %v", file, err)
			return
		}
		// kurel builds it with the package's own types; its other entries are
		// launcher's and are checked.
		var app oam.Application
		if err := yaml.Unmarshal(data, &app); err != nil {
			t.Fatal(err)
		}
		t.Run(file, func(t *testing.T) { hold(t, file, &app, declared) })
	}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		app, err := oam.ParseWithExtraTypes(data, nil, tr.LowerableTypes())
		if err != nil {
			skip(file, data, err)
			continue
		}
		if _, err := tr.ValidateAuthoredProperties(app); err != nil {
			skip(file, data, err)
			continue
		}
		t.Run(file, func(t *testing.T) { hold(t, file, app, nil) })
	}
	for file := range unreadExamples {
		if !unread[file] {
			t.Errorf("unreadExamples names %s, which the test reads or does not find", file)
		}
	}
	for where := range refusedAsWritten {
		if !excepted[where] {
			t.Errorf("refusedAsWritten names %s, which no accepted document holds", where)
		}
	}
	// A floor, so that a moved directory cannot turn this test into a no-op.
	if checked < 200 {
		t.Errorf("checked %d entries of %d files, want at least 200", checked, len(files))
	}
	t.Logf("checked %d entries of %d files", checked, len(files))
}
