package kurel_test

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/go-kure/launcher/pkg/kurel"
)

const packageHead = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Package
metadata:
  name: hello.example.org
  version: v1.0.0
spec:
`

const packageBody = `  inputs:
    replicas:
      type: integer
      default: 1
  components:
    - id: web
      type: webservice@v1
      properties:
        image: "nginx:1.27"
        port: 8080
`

const modelDocument = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Model
metadata:
  name: db.example.org
  version: v1
spec:
  celEnv: "1"
`

const nginxConf = "server { listen 8080; }\n"

func mapFS(files map[string]string) fstest.MapFS {
	out := fstest.MapFS{}
	for name, content := range files {
		out[name] = &fstest.MapFile{Data: []byte(content)}
	}
	return out
}

func load(t *testing.T, files map[string]string) *kurel.Package {
	t.Helper()
	pkg, err := kurel.Load(context.Background(), mapFS(files))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return pkg
}

func TestLoadKeepsAnInputDescription(t *testing.T) {
	described := strings.Replace(packageBody, "      type: integer\n", "      type: integer\n      description: \"how many: at least one\"\n", 1)
	pkg := load(t, map[string]string{"package.yaml": packageHead + described})
	if got, want := pkg.Spec.Inputs["replicas"].Description, "how many: at least one"; got != want {
		t.Errorf("description = %q, want %q", got, want)
	}
}

// splitFiles is one package as three files.
func splitFiles() map[string]string {
	return map[string]string{
		"package.yaml":    packageHead + packageBody,
		"models/db.yaml":  modelDocument,
		"conf/nginx.conf": nginxConf,
	}
}

// oneStream is the package of splitFiles as one YAML stream, its data inline.
const oneStream = packageHead + packageBody + `  files:
    conf/nginx.conf: |
      server { listen 8080; }
---
` + modelDocument

func TestLoadGivesOnePackageForEveryLayout(t *testing.T) {
	want := load(t, splitFiles())
	if got := string(want.Files["conf/nginx.conf"]); got != nginxConf {
		t.Fatalf("Files[conf/nginx.conf] = %q, want %q", got, nginxConf)
	}
	if got := kurel.DocumentNames(want); !slices.Equal(got, []string{"Model db.example.org", "Package hello.example.org"}) {
		t.Fatalf("documents = %q", got)
	}

	// Another key order, comments, flow style, other file names and another
	// order of the documents.
	restyled := `# the model comes first
{apiVersion: launcher.gokure.dev/v1alpha1, kind: Model, metadata: {version: v1, name: db.example.org}, spec: {celEnv: "1"}}
---
kind: Package   # any file name
apiVersion: launcher.gokure.dev/v1alpha1
spec:
  components: [{type: webservice@v1, id: web, properties: {port: 8080, image: 'nginx:1.27'}}]
  inputs: {replicas: {default: 1, type: integer}}
metadata: {version: v1.0.0, name: hello.example.org}
`
	layouts := map[string]map[string]string{
		"one stream":       {"shop.kurel.yaml": oneStream},
		"other file names": {"a/b/c.yml": packageHead + packageBody, "m.json": modelDocument, "conf/nginx.conf": nginxConf},
		"other styles":     {"all.yaml": restyled, "conf/nginx.conf": nginxConf},
		"base64 inline":    {"p.yaml": packageHead + packageBody + "  files:\n    conf/nginx.conf: {base64: c2VydmVyIHsgbGlzdGVuIDgwODA7IH0K}\n---\n" + modelDocument},
		"dot entries": {
			"package.yaml": packageHead + packageBody, "models/db.yaml": modelDocument, "conf/nginx.conf": nginxConf,
			".git/config": "[core]\n", "conf/.swp": "x",
		},
	}
	for name, files := range layouts {
		t.Run(name, func(t *testing.T) {
			kurel.RequireSamePackage(t, want, load(t, files))
		})
	}

	t.Run("documents", func(t *testing.T) {
		got, err := kurel.LoadDocuments(context.Background(), [][]byte{
			[]byte(modelDocument), []byte(packageHead + packageBody + "  files:\n    conf/nginx.conf: \"server { listen 8080; }\\n\"\n"),
		})
		if err != nil {
			t.Fatalf("LoadDocuments: %v", err)
		}
		kurel.RequireSamePackage(t, want, got)
	})
}

func TestLoadRefuses(t *testing.T) {
	valid := packageHead + packageBody
	profile := "apiVersion: launcher.gokure.dev/v1alpha1\nkind: ClusterProfile\nmetadata: {name: kind}\n"
	other := "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: x}\n"
	cases := map[string]struct {
		files map[string]string
		want  []string
	}{
		"no Package": {map[string]string{"m.yaml": modelDocument}, []string{"no Package document"}},
		"two Packages": {
			map[string]string{"a.yaml": valid, "b.yaml": valid},
			[]string{"more than one Package document", "a.yaml line 1", "b.yaml line 1"},
		},
		"unknown kind": {
			map[string]string{"p.yaml": valid, "x.yaml": "apiVersion: launcher.gokure.dev/v1alpha1\nkind: Application\n"},
			[]string{`x.yaml: line 2: kind "Application" is not a package kind`},
		},
		"PackagePart": {
			map[string]string{"p.yaml": valid, "x.yaml": "apiVersion: launcher.gokure.dev/v1alpha1\nkind: PackagePart\n"},
			[]string{`x.yaml: line 2: kind "PackagePart" is not supported yet`},
		},
		"other version": {
			map[string]string{"p.yaml": valid, "x.yaml": "apiVersion: launcher.gokure.dev/v1beta1\nkind: Model\n"},
			[]string{`x.yaml: line 1: apiVersion "launcher.gokure.dev/v1beta1", want "launcher.gokure.dev/v1alpha1"`},
		},
		"other group in a package file": {
			map[string]string{"p.yaml": valid + "---\n" + other},
			[]string{`p.yaml: line `, `apiVersion "v1" is not the package API group`},
		},
		"example path outside": {
			map[string]string{"p.yaml": valid + "  examples:\n    e: {values: [../v.yaml], profile: /p.yaml}\n"},
			[]string{`spec.examples.e.values[0]: "../v.yaml" is outside the package`, `spec.examples.e.profile: "/p.yaml" is outside the package`},
		},
		"example path missing": {
			map[string]string{"p.yaml": valid + "  examples:\n    e: {values: [v.yaml]}\n"},
			[]string{`spec.examples.e.values[0]: "v.yaml" is no data file of the package`, "spec.examples.e.profile: is required"},
		},
		"inline path outside": {
			map[string]string{"p.yaml": valid + "  files:\n    ../x: a\n    .env: b\n"},
			[]string{`spec.files: "../x" is outside the package`, `spec.files: ".env" holds a name that starts with a dot`},
		},
		"file in two places": {
			map[string]string{"p.yaml": valid + "  files:\n    conf/a: a\n", "conf/a": "a"},
			[]string{`spec.files: "conf/a" is also a file on disk`},
		},
		"large file on disk": {
			map[string]string{"p.yaml": valid, "big.bin": strings.Repeat("a", 1<<20+1)},
			[]string{"big.bin: a data file holds at most 1 MiB"},
		},
		"large inline file": {
			map[string]string{"p.yaml": valid + "  files:\n    big: " + strings.Repeat("a", 1<<20+1) + "\n"},
			[]string{`spec.files: "big": a data file holds at most 1 MiB`},
		},
		"null inline file": {
			map[string]string{"p.yaml": valid + "  files:\n    conf/a:\n"},
			[]string{`spec.files: "conf/a": is null`},
		},
		"bad inline file": {
			map[string]string{"p.yaml": valid + "  files:\n    conf/a: {text: a}\n"},
			[]string{"an inline file is a string or a mapping with the one key base64"},
		},
		"profile no example names": {
			map[string]string{"p.yaml": valid, "c.yaml": profile},
			[]string{"c.yaml: holds a ClusterProfile"},
		},
		"unknown field": {
			map[string]string{"p.yaml": valid + "  celEnv: \"1\"\n"},
			[]string{"p.yaml: line ", "field celEnv not found"},
		},
		// design.md §3.5: labels and annotations come from the metadata trait alone
		"annotations of a component": {
			map[string]string{"p.yaml": valid + "      annotations:\n        a: b\n"},
			[]string{`p.yaml: line 17: field annotations not found in component "web" of a package`, "metadata trait"},
		},
		"empty annotations of a component, beside another unknown field": {
			map[string]string{"p.yaml": valid + "      annotations: {}\n  celEnv: \"1\"\n"},
			[]string{`field annotations not found in component "web"`, "field celEnv not found"},
		},
		"unknown field of an input": {
			map[string]string{"p.yaml": packageHead + strings.Replace(packageBody, "default: 1\n", "default: 1\n      colour: red\n", 1)},
			[]string{"p.yaml: line ", "colour"},
		},
		"anchor": {
			map[string]string{"p.yaml": packageHead + "  locals: &l []\n" + packageBody},
			[]string{"p.yaml: line 7: YAML anchors, aliases and merge keys are not supported"},
		},
		"null list element": {
			map[string]string{"p.yaml": valid + "  checks: [null]\n"},
			[]string{"spec.checks[0]", "is null"},
		},
		"number as a key": {
			map[string]string{"p.yaml": valid + "        env: {1: a}\n"},
			[]string{"a mapping key must be a string"},
		},
		"null key": {
			map[string]string{"p.yaml": valid + "        env: {null: a}\n"},
			[]string{"p.yaml: line 17: a mapping key is null: quote it to keep it as text, or remove the entry"},
		},
		"null key in a model": {
			map[string]string{"p.yaml": valid, "m.yaml": "apiVersion: launcher.gokure.dev/v1alpha1\nkind: Model\n~: lost\n"},
			[]string{"m.yaml: line 3: a mapping key is null"},
		},
		"duplicate key": {
			map[string]string{"p.yaml": valid + "        port: 1\n"},
			[]string{`duplicate mapping key "port"`},
		},
		"not a number": {
			map[string]string{"p.yaml": valid + "        ratio: .nan\n"},
			[]string{"NaN and Inf are not supported"},
		},
		"custom tag": {
			map[string]string{"p.yaml": valid + "        ratio: !x 1\n"},
			[]string{`tag "!x" is not supported`},
		},
		"metadata": {
			map[string]string{"p.yaml": strings.Replace(strings.Replace(valid, "hello.example.org", "hello", 1), "v1.0.0", "v1", 1)},
			[]string{`metadata.name: "hello" has no domain`, `metadata.version: "v1" is not v<major>.<minor>.<patch>`},
		},
		"model without a name": {
			map[string]string{"p.yaml": valid, "m.yaml": "apiVersion: launcher.gokure.dev/v1alpha1\nkind: Model\n"},
			[]string{"m.yaml: line 1: metadata.name is required"},
		},
		"broken package document": {
			map[string]string{"p.yaml": valid + "  inputs: [\n"},
			[]string{"p.yaml: yaml:"},
		},
		"two errors at once": {
			map[string]string{"p.yaml": valid + "  bogus: 1\n", "x.yaml": "apiVersion: launcher.gokure.dev/v1alpha1\nkind: Nope\n"},
			[]string{"field bogus not found", `kind "Nope" is not a package kind`},
		},
		"two documents of one name": {
			map[string]string{"p.yaml": valid, "a.yaml": modelDocument, "b.yaml": modelDocument},
			[]string{`more than one Model document named "db.example.org": a.yaml line 1, b.yaml line 1`},
		},
		"inline package document": {
			map[string]string{"p.yaml": valid + "  files:\n    m.yaml: \"apiVersion: launcher.gokure.dev/v1alpha1\\nkind: Model\\n\"\n"},
			[]string{`p.yaml: line 18: spec.files: "m.yaml": holds a launcher document of kind "Model"`},
		},
		"inline profile no example names": {
			map[string]string{"p.yaml": valid + "  files:\n    c.yaml: \"apiVersion: launcher.gokure.dev/v1alpha1\\nkind: ClusterProfile\\n\"\n"},
			[]string{`p.yaml: line 18: spec.files: "c.yaml": holds a ClusterProfile`},
		},
		"inline header behind an alias": {
			map[string]string{"p.yaml": valid + "  files:\n    x.yaml: \"v: &v launcher.gokure.dev/v1alpha1\\napiVersion: *v\\nkind: Model\\n\"\n"},
			[]string{`p.yaml: line 18: spec.files: "x.yaml": line 1: YAML anchors`},
		},
		"long inline name": {
			map[string]string{"p.yaml": valid + "  files:\n    " + strings.Repeat("n", 300) + ".yaml: \"apiVersion: launcher.gokure.dev/v1alpha1\\nkind: Model\\n\"\n"},
			[]string{`spec.files: "` + strings.Repeat("n", 64) + `...": holds a launcher document`},
		},
		"header key behind an alias": {
			map[string]string{"p.yaml": valid, "x.yaml": "key: &key apiVersion\n*key : launcher.gokure.dev/v1alpha1\nkind: Model\n"},
			[]string{"x.yaml: line 1: YAML anchors, aliases and merge keys are not supported"},
		},
		"escaped group behind an alias": {
			map[string]string{"p.yaml": valid, "x.yaml": "v: &v \"launcher\\u002egokure.dev/v1alpha1\"\napiVersion: *v\nkind: Model\n"},
			[]string{"x.yaml: line 1: YAML anchors, aliases and merge keys are not supported"},
		},
		"null path annotation": {
			map[string]string{"p.yaml": valid, "m.yaml": strings.Replace(modelDocument, "  version: v1\n", "  version: v1\n  annotations: {launcher.gokure.dev/path: null}\n", 1)},
			[]string{`m.yaml: line 6: metadata.annotations: launcher.gokure.dev/path "null" is outside the package`},
		},
		"tag its value does not fit": {
			map[string]string{"p.yaml": valid + "  checks:\n    - {expr: a, message: !!bool invalid}\n"},
			[]string{"p.yaml: line 18: ", "!!bool"},
		},
		"header behind an alias": {
			map[string]string{"p.yaml": valid, "x.yaml": "v: &v launcher.gokure.dev/v1alpha1\napiVersion: *v\nkind: Model\n"},
			[]string{"x.yaml: line ", "anchors, aliases and merge keys are not supported"},
		},
		"header behind a merge key": {
			map[string]string{"p.yaml": valid, "x.yaml": "b: &b {apiVersion: launcher.gokure.dev/v1alpha1, kind: Model}\n<<: *b\n"},
			[]string{"x.yaml: line ", "anchors, aliases and merge keys are not supported"},
		},
		"path annotation outside": {
			map[string]string{"p.yaml": strings.Replace(valid, "  version: v1.0.0\n", "  version: v1.0.0\n  annotations: {launcher.gokure.dev/path: ../o.yaml}\n", 1)},
			[]string{`metadata.annotations: launcher.gokure.dev/path "../o.yaml" is outside the package`},
		},
		"path annotation of a model outside": {
			map[string]string{"p.yaml": valid, "m.yaml": strings.Replace(modelDocument, "  version: v1\n", "  version: v1\n  annotations: {launcher.gokure.dev/path: /etc/m.yaml}\n", 1)},
			[]string{`m.yaml: line 6: metadata.annotations: launcher.gokure.dev/path "/etc/m.yaml" is outside the package`},
		},
		"long example name": {
			map[string]string{"p.yaml": valid + "  examples:\n    " + strings.Repeat("n", 500) + ": {profile: none}\n"},
			[]string{"spec.examples." + strings.Repeat("n", 64) + "....profile"},
		},
		// A digest line is split at spaces and newlines: no name or path may make
		// one line read as two.
		"newline in a file name": {
			map[string]string{"p.yaml": valid, "a\nfile b": "x"},
			[]string{`"a\nfile b": the name holds a control character`},
		},
		"newline in an inline path": {
			map[string]string{"p.yaml": valid + "  files:\n    \"a\\nfile b\": x\n"},
			[]string{`spec.files: "a\nfile b" is outside the package`},
		},
		"newline in a document name": {
			map[string]string{"p.yaml": valid, "m.yaml": strings.Replace(modelDocument, "db.example.org", `"a\nfile b"`, 1)},
			[]string{"metadata.name is required and is a string that holds no space"},
		},
		"newline in the package name": {
			map[string]string{"p.yaml": strings.Replace(valid, "hello.example.org", `"hello.example.org\nfile b"`, 1)},
			[]string{"metadata.name:"},
		},
	}
	// The name of a document is a string. The Package's own name has a stricter
	// form, checked after decoding.
	for _, kind := range []string{"Model", "Trait", "ComponentDefinition"} {
		for _, value := range []string{"null", "123"} {
			c := cases["no Package"]
			c.files = map[string]string{"p.yaml": valid, "d.yaml": "apiVersion: launcher.gokure.dev/v1alpha1\nkind: " + kind + "\nmetadata: {name: " + value + "}\n"}
			c.want = []string{"d.yaml: line 3: metadata.name is required and is a string that holds no space"}
			cases[kind+" named "+value] = c
		}
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			pkg, err := kurel.Load(context.Background(), mapFS(c.files))
			if err == nil {
				t.Fatalf("Load succeeded: %+v", pkg)
			}
			for _, want := range c.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not hold %q", err, want)
				}
			}
		})
	}
}

// Data files are read only when a document names them, so what they hold is not
// the loader's to refuse.
func TestLoadKeepsDataFiles(t *testing.T) {
	files := map[string]string{
		"p.yaml":                 packageHead + packageBody + "  examples:\n    e: {values: [v.yaml], profile: c.yaml}\n",
		"v.yaml":                 "replicas: 2\n",
		"c.yaml":                 "apiVersion: launcher.gokure.dev/v1alpha1\nkind: ClusterProfile\nmetadata: {name: kind}\n",
		"crd.yaml":               "apiVersion: apiextensions.k8s.io/v1\nkind: CustomResourceDefinition\n",
		"templates/notyaml.yaml": "{{ .Values.x }}: [\n",
		"logo.bin":               "\x00\xff",
		// A merge key in one document and the API group in another make no header.
		"values.yaml": "a: &a {color: blue}\n<<: *a\n---\ndescription: launcher.gokure.dev\n",
	}
	pkg := load(t, files)
	if len(pkg.Files) != 6 {
		t.Errorf("Files holds %d entries, want 6", len(pkg.Files))
	}
}

func TestLoadRefusesASymlink(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "p.yaml"), []byte(packageHead+packageBody), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("p.yaml", filepath.Join(dir, "link.conf")); err != nil {
		t.Fatal(err)
	}
	_, err := kurel.Load(context.Background(), os.DirFS(dir))
	if err == nil || !strings.Contains(err.Error(), "link.conf: not a regular file") {
		t.Errorf("Load = %v, want the symlink refused", err)
	}
}

func TestLoadDocumentsRefuses(t *testing.T) {
	cases := map[string]struct {
		documents []string
		want      string
	}{
		"nothing":     {nil, "no Package document"},
		"other group": {[]string{packageHead + packageBody, "apiVersion: v1\nkind: ConfigMap\n"}, `documents[1]: line 1: apiVersion "v1" is not the package API group`},
		"profile":     {[]string{packageHead + packageBody, "apiVersion: launcher.gokure.dev/v1alpha1\nkind: ClusterProfile\n"}, `documents[1]: line 2: kind "ClusterProfile" is not a package kind`},
		"not YAML":    {[]string{packageHead + packageBody, "a: ["}, "documents[1]: yaml:"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			var documents [][]byte
			for _, d := range c.documents {
				documents = append(documents, []byte(d))
			}
			_, err := kurel.LoadDocuments(context.Background(), documents)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("LoadDocuments = %v, want %q", err, c.want)
			}
		})
	}
}

func TestLoadStopsOnACancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := kurel.Load(ctx, mapFS(splitFiles())); !errors.Is(err, context.Canceled) {
		t.Errorf("Load = %v, want context.Canceled", err)
	}
	if _, err := kurel.LoadDocuments(ctx, [][]byte{[]byte(oneStream)}); !errors.Is(err, context.Canceled) {
		t.Errorf("LoadDocuments = %v, want context.Canceled", err)
	}
	if _, err := kurel.LoadDocuments(ctx, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("LoadDocuments of nothing = %v, want context.Canceled", err)
	}
	// Cancelled while the last file of the walk is read.
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	fsys := cancelOnOpen{FS: mapFS(splitFiles()), name: "package.yaml", cancel: cancel}
	if _, err := kurel.Load(ctx, fsys); !errors.Is(err, context.Canceled) {
		t.Errorf("Load cancelled at the last file = %v, want context.Canceled", err)
	}
}

// cancelOnOpen cancels a context when the file name is opened.
type cancelOnOpen struct {
	fs.FS
	name   string
	cancel context.CancelFunc
}

func (c cancelOnOpen) Open(name string) (fs.File, error) {
	if name == c.name {
		c.cancel()
	}
	return c.FS.Open(name)
}

// An error names the path and line it is about, and the errors are ordered by
// them.
func TestLoadLocatesEveryError(t *testing.T) {
	_, err := kurel.Load(context.Background(), mapFS(map[string]string{
		"a.yaml": "apiVersion: launcher.gokure.dev/v1alpha1\nkind: Nope\n",
		"z.yaml": packageHead + packageBody + "  examples:\n    e: {profile: none}\n",
	}))
	want := "a.yaml: line 2: kind \"Nope\" is not a package kind\n" +
		"z.yaml: line 18: spec.examples.e.profile: \"none\" is no data file of the package"
	if err == nil || err.Error() != want {
		t.Errorf("Load = %v, want %q", err, want)
	}
}

// inOneStream writes the package directory fsys as the one document a service
// would store: its Package with every data file inline. It appends to the text
// of package.yaml, whose last key is spec: writing the YAML anew would change
// its folded texts.
func inOneStream(t *testing.T, fsys fs.FS, files map[string][]byte) []byte {
	t.Helper()
	data, err := fs.ReadFile(fsys, "package.yaml")
	if err != nil {
		t.Fatal(err)
	}
	out := string(data) + "  files:\n"
	for _, name := range slices.Sorted(maps.Keys(files)) {
		out += "    " + strconv.Quote(name) + ": " + strconv.Quote(string(files[name])) + "\n"
	}
	return []byte(out)
}

// The two reference packages of the design load from their directories, and have
// the same digest as one document.
func TestLoadReferencePackages(t *testing.T) {
	cases := map[string]struct {
		name       string
		components []string
	}{
		"hello-web": {"hello.example.org", []string{"web"}},
		"notes":     {"notes.example.org", []string{"db", "app"}},
	}
	for dir, c := range cases {
		t.Run(dir, func(t *testing.T) {
			fsys := os.DirFS(filepath.Join("..", "..", "examples", dir))
			pkg, err := kurel.Load(context.Background(), fsys)
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			stored, err := kurel.LoadDocuments(context.Background(), [][]byte{inOneStream(t, fsys, pkg.Files)})
			if err != nil {
				t.Fatalf("LoadDocuments: %v", err)
			}
			if !digestRe.MatchString(pkg.Digest) || stored.Digest != pkg.Digest {
				t.Errorf("Digest = %q, of one document %q", pkg.Digest, stored.Digest)
			}
			if pkg.Metadata.Name != c.name {
				t.Errorf("name = %q, want %q", pkg.Metadata.Name, c.name)
			}
			var ids []string
			for _, component := range pkg.Spec.Components {
				ids = append(ids, component.ID)
			}
			if !slices.Equal(ids, c.components) {
				t.Errorf("components = %q, want %q", ids, c.components)
			}
			for _, path := range []string{"examples/laptop.yaml", "examples/kind-profile.yaml", "examples/production.yaml", "examples/production-profile.yaml"} {
				if len(pkg.Files[path]) == 0 {
					t.Errorf("Files[%q] is empty", path)
				}
			}
		})
	}
}
