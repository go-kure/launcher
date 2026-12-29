package kurel

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/model"
)

const placePackage = `# A package.
# The comments above each place are not in the copy a loader reads.
apiVersion: launcher.gokure.dev/v1alpha1
kind: Package
metadata:
  name: q.example.org
  version: v1.0.0
spec:
  inputs:
    # the image to run
    image:
      type: image
      required: true
  components:
    - id: web
      type: site.example.org@v1
      properties:
        image: "${ inputs.image.ref }"
`

const placeModel = `# The model of one web site.
# It has one component.
apiVersion: launcher.gokure.dev/v1alpha1
kind: Model
metadata:
  name: site.example.org
  version: v1
spec:
  inputs:
    # the image to run
    image:
      type: string
      required: true

  components:
    - id: web
      type: webservice@v1
      properties:
        image: "${ inputs.image }"
        port: 8080
  outputs: {}
`

// marked returns content with old replaced by changed, which holds one or more
// "# here" marks, and each mark's line number.
func marked(t *testing.T, content, old, changed string) (string, []int) {
	t.Helper()
	if !strings.Contains(content, old) {
		t.Fatalf("the document does not hold %q", old)
	}
	content = strings.Replace(content, old, changed, 1)
	var lines []int
	for i, l := range strings.Split(content, "\n") {
		if strings.Contains(l, "# here") {
			lines = append(lines, i+1)
		}
	}
	return content, lines
}

// errorsByVerb runs what `kurel validate`, `build` and `describe` run.
func errorsByVerb(files map[string]string) map[string]error {
	ctx := context.Background()
	fsys := fstest.MapFS{}
	for name, content := range files {
		fsys[name] = &fstest.MapFile{Data: []byte(content)}
	}
	pkg, err := Load(ctx, fsys)
	if err != nil {
		return map[string]error{"load": err}
	}
	_, validate := Inspect(ctx, pkg)
	_, build := Build(ctx, BuildInput{Package: pkg, Name: "shop", Namespace: "shop"})
	_, describe := Describe(ctx, DescribeInput{Package: pkg})
	return map[string]error{"validate": validate, "build": build, "describe": describe}
}

func TestErrorNamesFileAndLine(t *testing.T) {
	const site = "models/site.yaml"
	cases := []struct {
		name string
		// The change: in file, old becomes changed.
		file, old, changed string
		// want are parts of the text; %d takes the marked lines in turn.
		want []string
		// noLine says the place is not known: the text names no line.
		noLine  bool
		invalid bool
		verbs   []string
		// not is a part the text does not hold.
		not string
		// is is an error the refusal matches.
		is error
	}{
		{name: "default of a wrong type in package.yaml", file: "package.yaml",
			old: "      required: true\n", changed: "      default: nope # here\n",
			want: []string{"package.yaml: line %d: invalid model: spec.inputs.image.default:"}},
		{name: "misspelled field of an input in a second file", file: site,
			old: "      required: true\n", changed: "      requird: true # here\n",
			want: []string{site + ": line %d: field requird not found in type oam.PropertySchema"}},
		{name: "default of a wrong type in a second file", file: site,
			old: "      required: true\n", changed: "      default: 3 # here\n",
			want: []string{site + ": line %d: invalid model: spec.inputs.image.default: wants type string"}, invalid: true},
		{name: "unknown input in an expression of package.yaml", file: "package.yaml",
			old: `"${ inputs.image.ref }"`, changed: `"${ inputs.imag.ref }" # here`,
			want:    []string{"package.yaml: line %d: package q.example.org: spec.components[0].properties.image: \"imag\" is no input of this document: the inputs are image"},
			invalid: true},
		{name: "unknown input in an expression of a model", file: site,
			old: `"${ inputs.image }"`, changed: `"${ inputs.imag }" # here`,
			want:    []string{site + ": line %d: invalid model: spec.components[0].properties.image: \"imag\" is no input of this document: the inputs are image"},
			invalid: true},
		{name: "second document of one file", file: site,
			old: "  outputs: {}\n",
			changed: "  outputs: {}\n---\n# another\napiVersion: launcher.gokure.dev/v1alpha1\nkind: Model\nmetadata:\n  name: other.example.org\n  version: v1\n" +
				"spec:\n  inputs:\n    size:\n      type: string\n      default: 3 # here\n  outputs: {}\n  components:\n    - id: web\n      type: webservice@v1\n",
			want: []string{site + " (Model other.example.org): line %d: invalid model: spec.inputs.size.default:"}, invalid: true},
		{name: "flow style", file: site,
			old: "    image:\n      type: string\n      required: true\n", changed: "    image: {type: string, default: 3} # here\n",
			want: []string{site + ": line %d: invalid model: spec.inputs.image.default:"}, invalid: true},
		{name: "two misspelled fields", file: site,
			old: "      type: string\n      required: true\n", changed: "      typ: string # here\n      requird: true # here\n",
			want: []string{"line %d: field typ not found", "line %d: field requird not found"}},
		{name: "a value of a wrong kind", file: site,
			old: "      required: true\n", changed: "      required: maybe # here\n",
			want: []string{site + ": line %d: cannot unmarshal !!str `maybe` into bool"}},
		{name: "a value written below its key", file: site,
			old: "      required: true\n", changed: "      required:\n        maybe # here\n",
			want: []string{site + ": cannot unmarshal !!str `maybe` into bool"}, noLine: true},
		{name: "a null element", file: site,
			old: "  outputs: {}\n", changed: "  outputs: {}\n  checks:\n    # nothing\n    - ~ # here\n",
			want: []string{site + ": line %d: invalid model: spec.checks[0]: is null, want a value"}, invalid: true},
		{name: "an empty optional text in package.yaml", file: "package.yaml",
			old: "    - id: web\n", changed: "    - id: web\n      when: \"\" # here\n",
			want: []string{"package.yaml: line %d: spec.components[0].when: is empty"}},
		{name: "a dotted key that reads two ways", file: "package.yaml",
			old: "  components:\n", changed: "    a.b:\n      type: string\n    a:\n      type: string\n  components:\n",
			want: []string{"package.yaml: invalid model: spec.inputs.a.b:"}, noLine: true},
		{name: "an expression under an empty key", file: "package.yaml",
			old: `"${ inputs.image.ref }"`, changed: `"${ inputs.image.ref }"` + "\n        " + `"": "${ inputs.imag }" # here`,
			want: []string{"package.yaml: line %d: ", "is no input of this document"}},
		{name: "a version in metadata", file: "package.yaml",
			old: "  version: v1.0.0\n", changed: "  version: bad # here\n",
			want: []string{"package.yaml: line %d: metadata.version:"}},
		{name: "a cycle stands on no one line", file: "package.yaml",
			old:     "  components:\n",
			changed: "  locals:\n    - name: a\n      expr: \"${ locals.b }\"\n    - name: b\n      expr: \"${ locals.a }\"\n  components:\n",
			want:    []string{"components cannot be ordered"}, noLine: true},
		{name: "a variable that hides inputs", file: "package.yaml",
			old: `"${ inputs.image.ref }"`, changed: `"${ cel.bind(inputs, {'port': 80}, inputs.port + true) }" # here`,
			want: []string{"package.yaml: line %d: "}, not: "is no input"},
		{name: "a misspelled kind", file: site, old: "kind: Model\n", changed: "kind: Modeel # here\n",
			want: []string{site + ": line %d: kind \"Modeel\" is not a package kind"}},
		{name: "an unsupported apiVersion", file: site, old: "apiVersion: launcher.gokure.dev/v1alpha1\nkind: Model\n",
			changed: "kind: Model\napiVersion: launcher.gokure.dev/v999 # here\n", want: []string{site + ": line %d: apiVersion"}},
		{name: "a document name with a space", file: site, old: "  name: site.example.org\n", changed: "  name: bad name # here\n",
			want: []string{site + ": line %d: metadata.name is required"}},
		{name: "a path annotation outside the package", file: site, old: "  version: v1\n",
			changed: "  version: v1\n  annotations:\n    launcher.gokure.dev/path: ../outside.yaml # here\n",
			want:    []string{site + ": line %d: metadata.annotations"}},
		{name: "an example with an empty profile", file: "package.yaml", old: "  components:\n",
			changed: "  examples:\n    demo:\n      name: shop\n      profile: \"\" # here\n  components:\n",
			want:    []string{"package.yaml: line %d: spec.examples.demo.profile: is required"}},
		{name: "a key that reads as a line number", file: site, old: "  inputs:\n",
			changed: "  inputs:\n    \"line 10: \":\n      types: [~] # here\n",
			want:    []string{site + ": line %d: invalid model: spec.inputs.line 10: .types[0]: is null"}},
		{name: "a misspelled component type in a model", file: site, old: "      type: webservice@v1\n",
			changed: "      type: webservce@v1 # here\n", is: oam.ErrTypeReferenceUnknown,
			want: []string{site + ": line %d: model: spec.components[0].type: unknown type reference"}},
		{name: "a misspelled trait type in a model", file: site, old: "        port: 8080\n",
			changed: "        port: 8080\n      traits:\n        - type: nosuch@v1 # here\n", is: oam.ErrTypeReferenceUnknown,
			want: []string{site + ": line %d: model: spec.components[0].traits[0].type: unknown type reference"}},
		{name: "a policy that names no component", file: "package.yaml",
			old: "  components:\n",
			changed: "  policies:\n    - name: order\n      type: dependency\n      properties:\n        rules:\n" +
				"          - component: wbe # here\n            dependsOn: [web]\n  components:\n",
			want:  []string{"package.yaml: line %d: package q.example.org: spec.policies[0].properties.rules[0].component: \"wbe\" is no id"},
			verbs: []string{"build"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			files := map[string]string{"package.yaml": placePackage, site: placeModel}
			content, lines := marked(t, files[c.file], c.old, c.changed)
			files[c.file] = content
			got := errorsByVerb(files)
			for verb, err := range got {
				if c.verbs != nil && verb != "load" && !strings.Contains(strings.Join(c.verbs, " "), verb) {
					continue
				}
				if err == nil {
					t.Errorf("%s: no error", verb)
					continue
				}
				text := err.Error()
				for i, want := range c.want {
					if strings.Contains(want, "%d") {
						want = fmt.Sprintf(want, lines[i])
					}
					if !strings.Contains(text, want) {
						t.Errorf("%s: the error does not hold %q:\n%s", verb, want, text)
					}
				}
				if strings.Contains(text, "rewritten copy") {
					t.Errorf("%s: the error speaks of a copy:\n%s", verb, text)
				}
				if c.noLine && strings.Contains(text, "line ") {
					t.Errorf("%s: the error names a line:\n%s", verb, text)
				}
				if c.not != "" && strings.Contains(text, c.not) {
					t.Errorf("%s: the error holds %q:\n%s", verb, c.not, text)
				}
				if c.is != nil && !errors.Is(err, c.is) {
					t.Errorf("%s: the error does not match %v:\n%s", verb, c.is, text)
				}
				if c.invalid && !errors.Is(err, model.ErrInvalid) {
					t.Errorf("%s: the error does not match model.ErrInvalid:\n%s", verb, text)
				}
			}
		})
	}
}

func TestErrorNamesDefinitionLine(t *testing.T) {
	files := definitionFiles(t)
	var name string
	for n, content := range files {
		if strings.Contains(content, "kind: ComponentDefinition") {
			name = n
		}
	}
	content, lines := marked(t, files[name], "spec:\n", "# a comment\nspec:\n  emit: nothing # here\n")
	files[name] = content
	for verb, err := range errorsByVerb(files) {
		want := fmt.Sprintf("%s: line %d: field emit not found", name, lines[0])
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: want %q, got %v", verb, want, err)
		}
	}
}
