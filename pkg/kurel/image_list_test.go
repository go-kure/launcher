package kurel_test

import (
	"context"
	"io/fs"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/kurel"
)

// exampleFiles is the reference package name, as its directory holds it.
func exampleFiles(t *testing.T, name string) map[string]string {
	t.Helper()
	dir := os.DirFS("../../docs/kurel/examples/" + name + "/kurel")
	files := map[string]string{}
	err := fs.WalkDir(dir, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(dir, path)
		files[path] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// Both reference packages, as they stand, list the images of their inputs.
func TestInputImages_ReferencePackages(t *testing.T) {
	for name, ref := range map[string]string{
		"hello-web": "ghcr.io/example/hello:1.4.0",
		"notes":     "ghcr.io/example/notes:3.2.0",
	} {
		pkg := load(t, exampleFiles(t, name))
		got, err := kurel.InputImages(context.Background(), pkg, kurel.Values{}, kurel.ProfileSource{})
		if err != nil {
			t.Fatalf("%s: InputImages: %v", name, err)
		}
		if want := []kurel.Image{{Reference: ref, Inputs: []string{"image"}}}; !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %+v, want %+v", name, got, want)
		}
	}
}

// The reference packages use what Expand does not build yet (docs/kurel/design.md
// section 12), so each is listed from a copy without those lines.
func TestImages_ReferencePackages(t *testing.T) {
	for _, tc := range []struct {
		name     string
		replaced []string // pairs of the old and the new text
		want     []kurel.Image
	}{
		{
			name: "hello-web",
			replaced: []string{
				`"${ inputs.host != null ? inputs.host : 'hello.' + platform.domain(inputs.exposure, 'localtest.me') }"`, `"${ 'hello.localtest.me' }"`,
			},
			want: []kurel.Image{{Reference: "ghcr.io/example/hello:1.4.0", Inputs: []string{"image"}}},
		},
		{
			name: "notes",
			replaced: []string{
				`"${ inputs.host != null ? inputs.host : 'notes.' + platform.domain(inputs.exposure, 'localtest.me') }"`, `"${ 'notes.localtest.me' }"`,
				`components.db.name + '-rw'`, `'db-rw'`,
				// A conditional of a map and null does not compile yet (go-kure/launcher#2071).
				`: null }`, `: {'host': '', 'port': 0, 'name': '', 'sslMode': ''} }`,
				"        storage:\n          class: fast                 # new in this design (6.3)\n", "",
				"        credentialsSecret: \"${ secrets.db.name }\"    # not a property of the type yet (design section 13)\n", "",
				` && platform.hasAPI('operator.victoriametrics.com/v1beta1/VMServiceScrape')`, "",
			},
			want: []kurel.Image{
				{Reference: "ghcr.io/cloudnative-pg/postgresql:17", Models: []kurel.ModelUse{{Type: "postgresql@v1", Component: "db"}}},
				{Reference: "ghcr.io/example/notes:3.2.0", Inputs: []string{"image"}},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := exampleFiles(t, tc.name)
			for i := 0; i < len(tc.replaced); i += 2 {
				if !strings.Contains(files["package.yaml"], tc.replaced[i]) {
					t.Fatalf("package.yaml does not hold %q", tc.replaced[i])
				}
				files["package.yaml"] = strings.Replace(files["package.yaml"], tc.replaced[i], tc.replaced[i+1], 1)
			}
			got, err := kurel.Images(context.Background(), kurel.NewBuiltinTransformer(), load(t, files), "shop", "apps", kurel.Values{}, kurel.ProfileSource{})
			if err != nil {
				t.Fatalf("Images: %v", err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("%+v, want %+v", got, tc.want)
			}
		})
	}
}

const listSpec = `  inputs:
    web: {type: image, default: {repository: example/web, tag: "1"}}
    api: {type: image, default: {repository: example/web, tag: "1"}}
    extra: {type: image}
    versions: {type: array, default: ["17", "16", "17"], items: {type: string}}
    standby: {type: boolean, default: false}
  components:
    - id: app
      type: webservice@v1
      properties:
        image: "${ inputs.web.ref }"
        port: 8080
    - id: literal
      type: webservice@v1
      properties:
        image: "example/literal:1"
        port: 8080
    - id: db
      name: "${ self.name }-db-${ string(i) }"
      type: postgresql@v1
      forEach:
        as: i
        in: "${ lists.range(size(inputs.versions)) }"
      properties:
        version: "${ inputs.versions[i] }"
    - id: spare
      type: postgresql@v1
      when: "${ inputs.standby }"
      properties:
        version: "15"
    - id: own
      type: postgresql@v1
      properties:
        imageName: "example/postgres:17"
`

func TestImages(t *testing.T) {
	list := func(t *testing.T, spec string, set ...string) ([]kurel.Image, error) {
		t.Helper()
		pkg := load(t, map[string]string{"package.yaml": packageHead + spec})
		return kurel.Images(context.Background(), kurel.NewBuiltinTransformer(), pkg, "shop", "apps", kurel.Values{Set: set}, kurel.ProfileSource{})
	}
	db := []kurel.ModelUse{{Type: "postgresql@v1", Component: "db"}}
	postgres := func(version string, uses []kurel.ModelUse) kurel.Image {
		return kurel.Image{Reference: "ghcr.io/cloudnative-pg/postgresql:" + version, Models: uses}
	}

	// Two inputs give one reference, the looped entry is named once for each
	// version, and neither the component switched off, the written imageName nor
	// the literal image is listed.
	t.Run("as declared", func(t *testing.T) {
		got, err := list(t, listSpec)
		if err != nil {
			t.Fatalf("Images: %v", err)
		}
		want := []kurel.Image{
			{Reference: "example/web:1", Inputs: []string{"api", "web"}},
			postgres("16", db),
			postgres("17", db),
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%+v, want %+v", got, want)
		}
	})

	t.Run("with values", func(t *testing.T) {
		got, err := list(t, listSpec, "standby=true", "web=example/web:2", "extra=ghcr.io/cloudnative-pg/postgresql:15")
		if err != nil {
			t.Fatalf("Images: %v", err)
		}
		want := []kurel.Image{
			{Reference: "example/web:1", Inputs: []string{"api"}},
			{Reference: "example/web:2", Inputs: []string{"web"}},
			{Reference: "ghcr.io/cloudnative-pg/postgresql:15", Inputs: []string{"extra"}, Models: []kurel.ModelUse{{Type: "postgresql@v1", Component: "spare"}}},
			postgres("16", db),
			postgres("17", db),
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%+v, want %+v", got, want)
		}
	})

	t.Run("none", func(t *testing.T) {
		got, err := list(t, "  components:\n    - id: web\n      type: webservice@v1\n      properties: {image: \"example/literal:1\", port: 8080}\n")
		if err != nil || got != nil {
			t.Errorf("Images = %+v, %v; want none", got, err)
		}
	})

	// A looped postgresql, since Expand asks no outputs of one and so takes
	// properties that the build would refuse.
	looped := func(properties string) string {
		return "  components:\n    - id: db\n      name: \"${ self.name }-${ string(i) }\"\n      type: postgresql@v1\n" +
			"      forEach: {as: i, in: \"${ [1] }\"}\n      properties: " + properties + "\n"
	}
	for _, tc := range []struct{ name, properties, want string }{
		{"an empty version", `{version: ""}`, "version: must not be empty"},
		{"a version that forms no image", `{version: "16 hidden"}`, "version: is not a tag of the default image"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := list(t, looped(tc.properties))
			if err == nil || !strings.Contains(err.Error(), "package hello.example.org: component id db: "+tc.want) || strings.Contains(err.Error(), "hidden") {
				t.Errorf("Images = %+v, %v", got, err)
			}
		})
	}

	// What a build's policy judges, the list does not: a policy of the level any
	// takes this pooler image.
	t.Run("an untagged pooler image", func(t *testing.T) {
		got, err := list(t, looped("{pooler: {enabled: true, image: example/pooler}}"))
		if want := []kurel.Image{postgres("16", db)}; err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("Images = %+v, %v; want %+v", got, err, want)
		}
	})

	t.Run("a value that is refused", func(t *testing.T) {
		if _, err := list(t, listSpec, "extra=example/web"); err == nil || !strings.Contains(err.Error(), "inputs.extra") {
			t.Errorf("error = %v", err)
		}
	})
}
