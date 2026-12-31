package traits_test

import (
	"reflect"
	"strings"
	"testing"

	esv1 "github.com/external-secrets/external-secrets/apis/externalsecrets/v1"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
	"github.com/go-kure/launcher/pkg/oam/builtin/traits"
)

// go-kure/launcher#2131: nothing written in a `dataFrom` entry is dropped.

// checkDataFrom is the document check of a component with an external-secret
// trait of one dataFrom entry.
func checkDataFrom(entry obj) (*oam.Transformer, *oam.Application, error) {
	tr := oam.NewTransformer(map[string]oam.ComponentHandler{"deployment": &components.DeploymentHandler{}}, nil)
	tr.RegisterBuiltinTrait("external-secret", &traits.ExternalSecretHandler{})
	app, err := tr.ValidateAuthoredProperties(&oam.Application{
		APIVersion: oam.SupportedAPIVersion, Kind: "Application",
		Metadata: oam.Metadata{Name: "a", Namespace: "default"},
		Spec: oam.ApplicationSpec{Components: []oam.Component{{
			Name: "web", Type: "deployment",
			Properties: obj{"template": obj{"spec": obj{"containers": list{obj{"name": "c", "image": "nginx:1.25"}}}}},
			Traits:     []oam.Trait{{Type: "external-secret", Properties: obj{"secretName": "s", "dataFrom": list{entry}}}},
		}}},
	})
	return tr, app, err
}

// buildDataFrom checks and transforms such a component, as a build does.
func buildDataFrom(entry obj) error {
	tr, app, err := checkDataFrom(entry)
	if err != nil {
		return err
	}
	_, err = tr.Transform(app, oam.TransformContext{Namespace: "default", Classes: []oam.ClusterClass{
		{Name: "vault", Type: "external-secrets.io/v1/ClusterSecretStore", Default: true},
	}})
	return err
}

func extractEntry() obj { return obj{"key": "apps/x"} }

func TestExternalSecretDataFromRefusesWhatItDrops(t *testing.T) {
	const has = "External Secrets has it and this trait does not support it"
	for _, tc := range []struct {
		name  string
		entry obj
		want  []string // none: the entry builds
	}{
		{"every key it reads", obj{
			"extract": obj{"key": "apps/x", "decodingStrategy": "None", "conversionStrategy": "Default", "metadataPolicy": "None"},
		}, nil},
		{"find", obj{"find": obj{"name": obj{"regexp": "^a"}, "tags": obj{"team": "a", "n": 1}}}, nil},
		{"sourceRef", obj{"extract": extractEntry(), "sourceRef": obj{"storeRef": obj{"name": "other"}}},
			[]string{`"sourceRef"`, has, "where every value of this trait comes from one other ClusterSecretStore", "write `store`"}},
		{"rewrite", obj{"extract": extractEntry(), "rewrite": list{}}, []string{`"rewrite"`, has}},
		{"extract.property", obj{"extract": obj{"key": "apps/x", "property": "p"}}, []string{`"property"`, has}},
		{"extract.version", obj{"extract": obj{"key": "apps/x", "version": "2"}}, []string{`"version"`, has}},
		{"find.path", obj{"find": obj{"path": "apps", "tags": obj{"a": "b"}}}, []string{`"path"`, has}},
		{"no key of anybody", obj{"extract": extractEntry(), "extrakt": obj{}}, []string{`"extrakt"`}},
		{"in find.name", obj{"find": obj{"name": obj{"regexp": "a", "regex": "a"}, "tags": obj{"a": "b"}}}, []string{`"regex"`}},
		{"a misspelt regexp", obj{"find": obj{"name": obj{"regex": "a"}, "tags": obj{"a": "b"}}}, []string{"find.name", `"regexp" is required`}},
		{"a read key of another type", obj{"extract": obj{"key": "apps/x", "decodingStrategy": 5}}, []string{"decodingStrategy"}},
		{"name of another type", obj{"find": obj{"name": "a", "tags": obj{"a": "b"}}}, []string{"name"}},
		// External Secrets searches by name where one is written, so a name that
		// says nothing must not leave the tags alone to search.
		{"name without regexp", obj{"find": obj{"name": obj{}, "tags": obj{"a": "b"}}}, []string{"find.name", "regexp"}},
		{"extract of another type", obj{"extract": "apps/x", "find": obj{"tags": obj{"a": "b"}}}, []string{"extract"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := buildDataFrom(tc.entry)
			if len(tc.want) == 0 {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil {
				t.Fatal("built, want a refusal")
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error = %v\nwant it to contain %s", err, want)
				}
			}
			if !strings.Contains(strings.Join(tc.want, " "), has) && strings.Contains(err.Error(), has) {
				t.Errorf("error = %v\nsays External Secrets has the key, which it does not", err)
			}
		})
	}
}

// The published schema says that extract.key is required, so the document check
// refuses an entry without one. What it lets through, "" and an expression, the
// build answers as it did.
func TestExternalSecretDataFromExtractKeyIsRequired(t *testing.T) {
	handler := &traits.ExternalSecretHandler{}
	extract := handler.PropertySchema()["dataFrom"].Items.Properties["extract"]
	if !extract.Properties["key"].Required {
		t.Error("dataFrom[].extract.key is not published as required")
	}
	for name, entry := range map[string]obj{
		"no key":     {"extract": obj{}},
		"a null key": {"extract": obj{"key": nil}},
		"beside find": {
			"extract": obj{"decodingStrategy": "None"}, "find": obj{"tags": obj{"a": "b"}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := checkDataFrom(entry)
			if err == nil || !strings.Contains(err.Error(), `"key" is required`) {
				t.Errorf("document check: error = %v\nwant it to say %q is required", err, "key")
			}
		})
	}
	if err := buildDataFrom(obj{"extract": nil, "find": obj{"tags": obj{"a": "b"}}}); err != nil {
		t.Errorf("a null extract beside find: %v", err)
	}
	for name, key := range map[string]string{"an empty key": "", "an expression": "${inputs.key}"} {
		t.Run(name, func(t *testing.T) {
			entry := obj{"extract": obj{"key": key}}
			if _, _, err := checkDataFrom(entry); err != nil {
				t.Fatalf("document check: %v", err)
			}
			err := buildDataFrom(entry)
			switch {
			case key != "":
				if err != nil {
					t.Errorf("build: %v", err)
				}
			case err == nil || !strings.Contains(err.Error(), "required field 'key' missing or empty"):
				t.Errorf("build: error = %v, want the empty key refused", err)
			}
		})
	}
}

// Each field External Secrets has in a dataFrom entry is in the published
// schema, or its refusal says that it is one External Secrets has. A new
// upstream field fails here.
func TestExternalSecretDataFromCoversUpstream(t *testing.T) {
	handler := &traits.ExternalSecretHandler{}
	var walk func(schema oam.PropertySchema, upstream reflect.Type, parents []string)
	walk = func(schema oam.PropertySchema, upstream reflect.Type, parents []string) {
		for i := range upstream.NumField() {
			field := upstream.Field(i)
			key, _, _ := strings.Cut(field.Tag.Get("json"), ",")
			declared, ok := schema.Properties[key]
			if !ok {
				if handler.NestedUnsupportedFieldHint(parents, key) == "" {
					t.Errorf("%s.%s: neither in the schema nor hinted", strings.Join(parents, "."), key)
				}
				continue
			}
			if handler.NestedUnsupportedFieldHint(parents, key) != "" {
				t.Errorf("%s.%s: hinted as unsupported, and in the schema", strings.Join(parents, "."), key)
			}
			next := field.Type
			if next.Kind() == reflect.Pointer {
				next = next.Elem()
			}
			if next.Kind() == reflect.Struct && len(declared.Properties) > 0 {
				walk(declared, next, append(parents[:len(parents):len(parents)], key))
			}
		}
	}
	walk(*handler.PropertySchema()["dataFrom"].Items, reflect.TypeFor[esv1.ExternalSecretDataFromRemoteRef](), []string{"dataFrom"})
}
