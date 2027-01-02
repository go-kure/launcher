package kurel_test

import (
	"context"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/kurel"
	"github.com/go-kure/launcher/pkg/oam"
)

var (
	digestA = "sha256:" + strings.Repeat("a", 64)
	digestB = "sha256:" + strings.Repeat("b", 64)
)

const defaultParts = `{registry: ghcr.io, repository: example/hello, tag: "1.4.0"}`

// imageSpec is a package of one image input, stated as declaration, and one
// webservice that runs it.
func imageSpec(declaration string) string {
	return "  inputs:\n    image: " + declaration + `
  components:
    - id: web
      type: webservice@v1
      properties:
        image: "${ inputs.image.ref }"
        port: 8080
`
}

// expandWith expands spec with the values texts as the files a.yaml, b.yaml and
// on, and then the --set entries.
func expandWith(t *testing.T, spec string, texts, set []string) (*kurel.Expansion, error) {
	t.Helper()
	given := kurel.Values{Set: set}
	for i, text := range texts {
		given.Files = append(given.Files, kurel.ValuesFile{Name: string(rune('a'+i)) + ".yaml", Data: []byte(text)})
	}
	pkg := load(t, map[string]string{"package.yaml": packageHead + spec})
	return kurel.Expand(context.Background(), kurel.NewBuiltinTransformer(), pkg, "shop", "apps", given, kurel.ProfileSource{})
}

func imageOf(t *testing.T, got *kurel.Expansion) any {
	t.Helper()
	return got.Application.Spec.Components[0].Properties["image"]
}

func TestExpand_ImageValues(t *testing.T) {
	const byDefault = "ghcr.io/example/hello:1.4.0"
	withDigest := `{registry: ghcr.io, repository: example/hello, tag: "1.4.0", digest: "` + digestA + `"}`
	for _, tc := range []struct {
		name, parts string
		files, set  []string
		want        string
	}{
		{name: "nothing written", want: byDefault},
		{name: "null", files: []string{"image: null"}, want: byDefault},
		{name: "string with no host", files: []string{"image: nginx:1.27"}, want: "nginx:1.27"},
		{name: "string of a digest alone", files: []string{"image: example/hello@" + digestA}, want: "example/hello@" + digestA},
		{name: "string of a tag and a digest", files: []string{"image: r.io/a:1@" + digestA}, want: "r.io/a:1@" + digestA},
		{name: "localhost", files: []string{"image: localhost/x:1"}, want: "localhost/x:1"},
		{name: "host with a port", files: []string{"image: localhost:5000/app:1"}, want: "localhost:5000/app:1"},
		{name: "one part", files: []string{`image: {tag: "2"}`}, want: "ghcr.io/example/hello:2"},
		{name: "a digest keeps the tag", files: []string{"image: {digest: " + digestA + "}"}, want: byDefault + "@" + digestA},
		{name: "a null part", files: []string{"image: {tag: null}"}, want: byDefault},
		{name: "set a string", set: []string{"image=nginx:1.27"}, want: "nginx:1.27"},
		{name: "set a part", set: []string{"image.tag=1.27"}, want: "ghcr.io/example/hello:1.27"},
		{name: "set null", files: []string{"image: nginx:1.27"}, set: []string{"image=null"}, want: byDefault},
		{name: "a string, then a map", files: []string{"image: localhost:5000/app:1", `image: {tag: "2"}`}, want: "localhost:5000/app:2"},
		{name: "a map, then a string", files: []string{`image: {registry: q.io, tag: "9"}`, "image: nginx:1.27"}, want: "nginx:1.27"},
		{name: "a string, then a null tag", files: []string{"image: r.io/a:1@" + digestA, "image: {tag: null}"}, want: "r.io/a@" + digestA},
		{name: "a new tag and its digest", parts: withDigest, files: []string{`image: {tag: "2", digest: "` + digestB + `"}`}, want: "ghcr.io/example/hello:2@" + digestB},
		{name: "set the tag, then the digest", parts: withDigest, set: []string{"image.tag=2", "image.digest=" + digestB}, want: "ghcr.io/example/hello:2@" + digestB},
		{name: "set the digest, then the tag", parts: withDigest, set: []string{"image.digest=" + digestB, "image.tag=2"}, want: "ghcr.io/example/hello:2@" + digestB},
		{name: "a new tag under a removed digest", files: []string{"image: {digest: " + digestA + "}", `image: {tag: "2", digest: null}`}, want: "ghcr.io/example/hello:2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parts := tc.parts
			if parts == "" {
				parts = defaultParts
			}
			got, err := expandWith(t, imageSpec("{type: image, default: "+parts+"}"), tc.files, tc.set)
			if err != nil {
				t.Fatalf("Expand: %v", err)
			}
			if image := imageOf(t, got); image != tc.want {
				t.Errorf("image = %q, want %q", image, tc.want)
			}
		})
	}
}

// Every refusal names the input and who wrote it, and prints no value: each value
// that could be printed holds "hidden".
func TestExpand_ImageRefusals(t *testing.T) {
	const staleDigest = "inputs.image.tag: the digest given before this decides the image"
	withDigest := `{registry: ghcr.io, repository: example/hello, tag: "1.4.0", digest: "` + digestA + `"}`
	for _, tc := range []struct {
		name, parts string
		files, set  []string
		want        []string
	}{
		{name: "no tag and no digest", files: []string{"image: hidden"}, want: []string{"inputs.image: needs a tag or a digest", "a.yaml"}},
		{name: "a port is no tag", files: []string{"image: localhost:5000/hidden"}, want: []string{"inputs.image: needs a tag or a digest"}},
		{name: "an empty string", files: []string{`image: ""`}, want: []string{"inputs.image: not an image reference", "a.yaml"}},
		{name: "a colon and no tag", files: []string{`image: "hidden:"`}, want: []string{"inputs.image: not an image reference"}},
		{name: "a tag that is a number", files: []string{"image: {tag: 2}"}, want: []string{"inputs.image.tag: want a string", "a.yaml"}},
		{name: "an unknown part", files: []string{"image: {pullPolicy: hidden}"}, want: []string{"inputs.image.pullPolicy: is not a part of an image", "a.yaml"}},
		{name: "ref written", files: []string{"image: {ref: hidden:1}"}, want: []string{"inputs.image.ref: is computed from the parts", "a.yaml"}},
		{name: "an empty part", files: []string{`image: {registry: ""}`}, want: []string{"inputs.image.registry: a part is a non-empty string", "a.yaml"}},
		{name: "a registry that is no host", files: []string{"image: {registry: hidden}"}, want: []string{"inputs.image.registry: not a registry host", "a.yaml"}},
		{name: "a repository that reads as a host", files: []string{"image: nginx:1", "image: {repository: hidden.io/app}"}, want: []string{"inputs.image.repository: starts like a registry host", "b.yaml"}},
		{name: "a bad repository", files: []string{"image: {repository: HIDDEN hidden}"}, want: []string{"inputs.image.repository: not a repository name"}},
		// A missing part names who removed it, until a later file writes it
		// again.
		{name: "a removed part", files: []string{"image: hidden:1", "image: {repository: null}", `image: {tag: "2"}`}, want: []string{"inputs.image.repository: required", "(b.yaml)"}},
		{name: "a removed part written again", files: []string{"image: hidden:1", "image: {repository: null}", "image: {repository: HIDDEN hidden}"}, want: []string{"inputs.image.repository: not a repository name", "(c.yaml)"}},
		// With neither a tag nor a digest it is the last writer of the image that
		// is named, here the one that removed the digest, not that of the tag.
		{name: "a removed tag and later digest", files: []string{"image: hidden:1@" + digestA, "image: {tag: null}"}, set: []string{"image.digest=null"}, want: []string{"inputs.image: needs a tag or a digest", "(--set image.digest)"}},
		{name: "a bad tag", files: []string{"image: {tag: hidden/x}"}, want: []string{"inputs.image.tag: not a tag"}},
		{name: "a bad digest", files: []string{"image: {digest: hidden}"}, want: []string{"inputs.image.digest: not a digest"}},
		{name: "a number", files: []string{"image: 5"}, want: []string{"inputs.image: want a string or a map of registry, repository, tag and digest", "a.yaml"}},
		{name: "a list", files: []string{"image: [hidden]"}, want: []string{"inputs.image: want a string or a map"}},
		{name: "set a bad string", set: []string{"image=hidden"}, want: []string{"inputs.image: needs a tag or a digest", "--set image"}},
		{name: "set ref", set: []string{"image.ref=hidden:1"}, want: []string{"inputs.image.ref: is computed", "--set image.ref"}},
		{name: "a tag over the default digest", parts: withDigest, files: []string{`image: {tag: hidden}`}, want: []string{staleDigest, "a.yaml"}},
		{name: "the default tag restated", parts: withDigest, files: []string{`image: {tag: "1.4.0"}`}, want: []string{staleDigest}},
		{name: "a null digest leaves the default", parts: withDigest, files: []string{`image: {tag: hidden, digest: null}`}, want: []string{staleDigest}},
		{name: "a tag over an earlier file", files: []string{"image: {digest: " + digestA + "}", "image: {tag: hidden}"}, want: []string{staleDigest, "b.yaml"}},
		{name: "a set tag over a file", files: []string{"image: r.io/a:1@" + digestA}, set: []string{"image.tag=hidden"}, want: []string{staleDigest, "--set image.tag"}},
		{name: "a set tag over a set string", set: []string{"image=r.io/a:1@" + digestA, "image.tag=hidden"}, want: []string{staleDigest, "--set image.tag"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parts := tc.parts
			if parts == "" {
				parts = defaultParts
			}
			_, err := expandWith(t, imageSpec("{type: image, default: "+parts+"}"), tc.files, tc.set)
			if err == nil {
				t.Fatalf("accepted, want a refusal holding %q", tc.want)
			}
			for _, w := range tc.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("refusal %q does not hold %q", err, w)
				}
			}
			if strings.Contains(strings.ToLower(err.Error()), "hidden") {
				t.Errorf("refusal %q prints a value", err)
			}
		})
	}
}

func TestExpand_ImageOptional(t *testing.T) {
	spec := func(expr string) string {
		return `  inputs:
    image: {type: image}
  components:
    - id: web
      type: webservice@v1
      properties:
        image: "` + expr + `"
`
	}
	guarded := spec("${ inputs.image != null ? inputs.image.ref : 'nginx:1.27' }")
	for _, tc := range []struct {
		values, want string
	}{
		{"", "nginx:1.27"},
		{"image: {}", "nginx:1.27"},
		{"image: {tag: null}", "nginx:1.27"},
		{"image: a:1", "a:1"},
		{`image: {repository: a, tag: "1"}`, "a:1"},
	} {
		got, err := expandWith(t, guarded, []string{tc.values}, nil)
		if err != nil {
			t.Fatalf("%q: Expand: %v", tc.values, err)
		}
		if image := imageOf(t, got); image != tc.want {
			t.Errorf("%q: image = %q, want %q", tc.values, image, tc.want)
		}
	}
	if _, err := expandWith(t, spec("${ inputs.image.ref }"), nil, nil); err == nil {
		t.Error("reading ref of an image nobody gave was accepted")
	}
	_, err := expandWith(t, strings.Replace(guarded, "{type: image}", "{type: image, required: true}", 1), nil, nil)
	if err == nil || !strings.Contains(err.Error(), "image") {
		t.Errorf("a required image nobody gave: %v", err)
	}
}

func TestExpand_ImagePartReads(t *testing.T) {
	spec := func(expr string) string {
		return imageSpec("{type: image, default: "+defaultParts+"}") +
			"        env:\n          - name: PART\n            value: \"" + expr + "\"\n"
	}
	for expr, want := range map[string]string{
		"${ inputs.image.registry }":                                       "ghcr.io",
		"${ inputs.image.repository }":                                     "example/hello",
		"${ inputs.image.tag }":                                            "1.4.0",
		"${ inputs.image.digest == null ? 'unset' : inputs.image.digest }": "unset",
	} {
		got, err := expandWith(t, spec(expr), nil, nil)
		if err != nil {
			t.Fatalf("%s: Expand: %v", expr, err)
		}
		env := got.Application.Spec.Components[0].Properties["env"]
		if wanted := []any{map[string]any{"name": "PART", "value": want}}; !reflect.DeepEqual(env, wanted) {
			t.Errorf("%s: env = %#v, want %#v", expr, env, wanted)
		}
	}
	for _, expr := range []string{"${ inputs.image.tga }", "${ inputs.image.ref.x }"} {
		_, err := expandWith(t, spec(expr), nil, nil)
		if err == nil || !strings.Contains(err.Error(), "no such key") {
			t.Errorf("%s: %v, want a refusal holding \"no such key\"", expr, err)
		}
	}
}

type ghcrOnly struct{ oam.NoopPolicy }

func (*ghcrOnly) AllowedRegistries() []string { return []string{"ghcr.io"} }

// The registry of an image input is the one the environment policy reads at a build.
func TestExpand_ImageRegistryPolicy(t *testing.T) {
	for i, tc := range []struct {
		values  string
		refused bool
	}{
		{"", false},
		{"image: {registry: q.example}", true},
		{"image: nginx:1.27", true},
	} {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			got, err := expandWith(t, imageSpec("{type: image, default: "+defaultParts+"}"), []string{tc.values}, nil)
			if err != nil {
				t.Fatalf("Expand: %v", err)
			}
			_, err = kurel.NewBuiltinTransformer().Transform(got.Application, oam.TransformContext{Policy: &ghcrOnly{}})
			if refused := err != nil && strings.Contains(err.Error(), "not from an allowed registry"); refused != tc.refused {
				t.Errorf("Transform: %v, want a registry refusal: %v", err, tc.refused)
			}
		})
	}
}

func TestLoad_InputRules(t *testing.T) {
	for _, tc := range []struct{ declaration, want string }{
		{"image: {type: image, enum: [a]}", "spec.inputs.image: an image input states"},
		{"image: {type: image, properties: {a: {type: string}}}", "spec.inputs.image: an image input states"},
		{"image: {type: image, default: nginx:1.27}", "spec.inputs.image.default: is a map"},
		{"image: {type: image, default: {repository: nginx}}", "spec.inputs.image.default: needs a tag or a digest"},
		{"image: {type: image, default: {tag: \"1\"}}", "spec.inputs.image.default.repository: required"},
		{"image: {type: image, default: {repository: a, tag: \"1\", ref: \"a:1\"}}", "spec.inputs.image.default.ref"},
		{"image: {type: image, required: true, default: {repository: a, tag: \"1\"}}", "default and required"},
		{"box: {type: object, properties: {image: {type: image}}}", `type "image" is not`},
		{"name: {type: text}", `type "text" is not`},
		{"secrets: {type: string}", "reserved"},
	} {
		t.Run(tc.declaration, func(t *testing.T) {
			doc := packageHead + "  inputs:\n    " + tc.declaration + "\n  components: [{id: web, type: webservice@v1}]\n"
			_, err := kurel.Load(context.Background(), mapFS(map[string]string{"package.yaml": doc}))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("Load: %v, want a refusal holding %q", err, tc.want)
			}
		})
	}
	// The declaration stays as written: a consumer builds its form from it.
	pkg := load(t, map[string]string{"package.yaml": packageHead + imageSpec("{type: image, default: "+defaultParts+"}")})
	got := pkg.Spec.Inputs["image"]
	want := oam.PropertySchema{Type: "image", Default: map[string]any{"registry": "ghcr.io", "repository": "example/hello", "tag": "1.4.0"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("spec.inputs.image = %#v, want %#v", got, want)
	}
}
