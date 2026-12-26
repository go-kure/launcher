package shipped_test

import (
	"fmt"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"sigs.k8s.io/yaml"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/definition"
)

// TestShippedDefinitionsPublishTheirCRDsDepth walks every shipped definition's CRD
// beside the schema its kind publishes, to every depth
// (go-kure/launcher#2069).
func TestShippedDefinitionsPublishTheirCRDsDepth(t *testing.T) {
	const dir = "content/definitions"
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	walked := 0
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".yaml") {
			continue
		}
		walked++
		t.Run(strings.TrimSuffix(entry.Name(), ".yaml"), func(t *testing.T) {
			handler, err := definition.LoadFS(os.DirFS(dir), entry.Name())
			if err != nil {
				t.Fatal(err)
			}
			root := definitionCRDRoot(t, dir, entry.Name())
			node, names := root, slices.Collect(maps.Keys(root.Properties))
			if spec, ok := root.Properties["spec"]; ok {
				node, names = spec, slices.Collect(maps.Keys(spec.Properties))
			} else {
				names = slices.DeleteFunc(names, func(name string) bool {
					return slices.Contains([]string{"apiVersion", "kind", "metadata", "status"}, name)
				})
			}
			published := handler.PropertySchema()
			if got, want := slices.Sorted(maps.Keys(published)), slices.Sorted(slices.Values(names)); !slices.Equal(got, want) {
				t.Fatalf("published properties %v, the CRD declares %v", got, want)
			}
			var differences []string
			for _, name := range names {
				walkDepth(name, node.Properties[name], published[name], slices.Contains(node.Required, name), 0, &differences)
			}
			if len(differences) > 0 {
				slices.Sort(differences)
				shown := differences[:min(len(differences), 10)]
				t.Errorf("%d differences from the CRD, among them:\n%s", len(differences), strings.Join(shown, "\n"))
			}
		})
	}
	if walked == 0 {
		t.Fatal("no definition walked")
	}
}

// definitionCRDRoot returns the schema of the version the definition emits.
func definitionCRDRoot(t *testing.T, dir, name string) apiextensionsv1.JSONSchemaProps {
	t.Helper()
	var doc struct {
		Spec struct {
			Emits  struct{ APIVersion string }
			Schema struct{ CRD string }
		}
	}
	read := func(file string, into any) {
		data, err := os.ReadFile(dir + "/" + file)
		if err != nil {
			t.Fatal(err)
		}
		if err := yaml.Unmarshal(data, into); err != nil {
			t.Fatal(err)
		}
	}
	read(name, &doc)
	var crd apiextensionsv1.CustomResourceDefinition
	read(doc.Spec.Schema.CRD, &crd)
	_, version, _ := strings.Cut(doc.Spec.Emits.APIVersion, "/")
	for _, v := range crd.Spec.Versions {
		if v.Name == version {
			return *v.Schema.OpenAPIV3Schema
		}
	}
	t.Fatalf("%s: the CRD has no version %q", name, version)
	return apiextensionsv1.JSONSchemaProps{}
}

// walkDepth records where got, published at path, differs from the node the CRD
// declares there. level is 0 for a property of the spec, 1 for an item of one, and
// higher below.
func walkDepth(path string, node apiextensionsv1.JSONSchemaProps, got oam.PropertySchema, required bool, level int, differences *[]string) {
	differ := func(fact string, published, declared any) {
		if !reflect.DeepEqual(published, declared) {
			*differences = append(*differences, fmt.Sprintf("%s: %s %v, the CRD says %v", path, fact, published, declared))
		}
	}
	differ("description", got.Description, node.Description)
	differ("required", got.Required, required)
	// From the second level a node of no type takes a null.
	differ("nullable", got.Nullable, node.Nullable || node.Type == "" && !node.XIntOrString && level >= 2)

	var set []string
	if node.Type == "string" || node.Type == "boolean" || node.Type == "integer" {
		for _, member := range node.Enum {
			if string(member.Raw) != "null" {
				set = append(set, strings.Trim(string(member.Raw), `"`))
			}
		}
	}
	var published []string
	for _, member := range got.Enum {
		published = append(published, fmt.Sprint(member))
	}
	differ("set", published, set)

	if node.XIntOrString {
		differ("types", got.Types, []oam.PropertyType{oam.PropertyTypeString, oam.PropertyTypeInteger})
		return
	}
	differ("type", string(got.Type), node.Type)

	differ("declared fields", slices.Sorted(maps.Keys(got.Properties)), slices.Sorted(maps.Keys(node.Properties)))
	for name, child := range node.Properties {
		if field, ok := got.Properties[name]; ok {
			walkDepth(path+"."+name, child, field, slices.Contains(node.Required, name), 2, differences)
		}
	}

	hasItems := node.Items != nil && node.Items.Schema != nil
	differ("has items", got.Items != nil, hasItems)
	if hasItems && got.Items != nil {
		walkDepth(path+"[]", *node.Items.Schema, *got.Items, false, level+1, differences)
	}

	// Map values are read on an object only.
	hasValues := node.Type == "object" && node.AdditionalProperties != nil && node.AdditionalProperties.Schema != nil
	differ("has a value schema", got.AdditionalPropertiesSchema != nil, hasValues)
	if hasValues && got.AdditionalPropertiesSchema != nil {
		walkDepth(path+".*", *node.AdditionalProperties.Schema, *got.AdditionalPropertiesSchema, false, 2, differences)
	}
	differ("open", got.AdditionalProperties, node.Type == "object" && !hasValues)
}
