package kurel

import (
	"context"
	"slices"
	"strings"
	"testing"
)

const inspectProfile = ownHeader + "ClusterProfile\nmetadata: {name: plain}\nspec: {}\n"

// inspect gives the findings of the package of files, each as "error <path>" or
// "warning <path>".
func inspect(t *testing.T, files map[string]string) []string {
	t.Helper()
	findings, err := Inspect(context.Background(), loadFiles(t, files))
	if err != nil {
		t.Fatalf("Inspect: %v", err)
	}
	var found []string
	for _, f := range findings {
		level := "warning "
		if f.Error {
			level = "error "
		}
		found = append(found, level+f.Path)
	}
	return found
}

func requireFindings(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("findings:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// A .yaml, .yml or .json file is a package document or is named by one.
func TestInspect_StrayFiles(t *testing.T) {
	got := inspect(t, map[string]string{
		"package.yaml": ownHeader + `Package
metadata: {name: shop.example.org, version: v1.0.0}
spec:
  files:
    inline.yaml: "a: 1\n"
  components:
    - id: settings
      type: configmap@v1
      properties:
        data:
          a: "${ files['conf/app.yaml'] }"
          b: "${ filesBase64['conf/other.json'] }"
  examples:
    laptop:
      values: [examples/laptop.yml]
      profile: examples/profile.yaml
`,
		"conf/app.yaml":         "a: 1\n",
		"conf/other.json":       "{}\n",
		"examples/laptop.yml":   "{}\n",
		"examples/profile.yaml": inspectProfile,
		"stray.yaml":            "a: 1\n",
		"typo.yml":              "apiVersion: launcher.gokure.dve/v1alpha1\nkind: Model\n",
		"broken.json":           "{",
		"notes.txt":             "not read by the check\n",
	})
	requireFindings(t, got, "error broken.json", "error inline.yaml", "error stray.yaml", "error typo.yml")
}

// A component's image comes from an input of type image.
func TestInspect_ForeignImage(t *testing.T) {
	got := inspect(t, map[string]string{"package.yaml": ownHeader + `Package
metadata: {name: shop.example.org, version: v1.0.0}
spec:
  inputs:
    api: {type: image, default: {repository: api, tag: "1"}}
    text: {type: string, default: "example.org/web:1"}
    all: {type: array, items: {type: string}, default: ["example.org/a:1"]}
  locals:
    - name: chosen
      expr: "${ inputs.api.ref }"
  components:
    - id: literal
      type: webservice@v1
      properties: {image: "example.org/web:1"}
    - id: text
      type: webservice@v1
      properties: {image: "${ inputs.text }"}
    - id: built
      type: webservice@v1
      properties: {image: "example.org/${ self.name }:1"}
    - id: ref
      type: webservice@v1
      properties: {image: "${ inputs.api.ref }"}
    - id: parts
      type: webservice@v1
      properties: {image: "${ string(inputs.api.repository) }:${ string(inputs.api.tag) }"}
    - id: local
      type: webservice@v1
      properties: {image: "${ locals.chosen }"}
    - id: looped
      type: webservice@v1
      forEach: {as: each, in: "${ inputs.all }"}
      name: "${ self.name }-${ each.size() }"
      properties: {image: "${ each }"}
    - id: none
      type: configmap@v1
      properties: {data: {a: b}}
`})
	requireFindings(t, got,
		"warning spec.components[0].properties.image",
		"warning spec.components[1].properties.image",
		"warning spec.components[2].properties.image")
}

// A component's name holds self.name, so that two installs do not collide.
func TestInspect_NameWithoutSelf(t *testing.T) {
	got := inspect(t, map[string]string{"package.yaml": ownHeader + `Package
metadata: {name: shop.example.org, version: v1.0.0}
spec:
  inputs:
    suffix: {type: string, default: web}
    all: {type: array, items: {type: string}, default: [a]}
  locals:
    - name: prefix
      expr: "${ self.name }"
  components:
    - id: literal
      name: web
      type: configmap@v1
      properties: {data: {a: b}}
    - id: input
      name: "${ inputs.suffix }"
      type: configmap@v1
      properties: {data: {a: b}}
    - id: own
      name: "${ self.name }-own"
      type: configmap@v1
      properties: {data: {a: b}}
    - id: sum
      name: "${ self.name + '-sum' }"
      type: configmap@v1
      properties: {data: {a: b}}
    - id: absent
      type: configmap@v1
      properties: {data: {a: b}}
    - id: local
      name: "${ locals.prefix }-local"
      type: configmap@v1
      properties: {data: {a: b}}
    - id: other
      name: "${ components.own.name }-other"
      type: configmap@v1
      properties: {data: {a: b}}
    - id: looped
      name: "w-${ each }"
      forEach: {as: each, in: "${ inputs.all }"}
      type: configmap@v1
      properties: {data: {a: b}}
`})
	requireFindings(t, got,
		"warning spec.components[0].name",
		"warning spec.components[1].name")
}
