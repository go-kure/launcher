package kurel

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"testing"
	"testing/fstest"
	"unicode/utf16"
)

const ownHeader = "apiVersion: launcher.gokure.dev/v1alpha1\nkind: "

// ownPackage is a Package document with the components given, each line of body
// indented under spec.components.
func ownPackage(body string) string {
	return ownHeader + "Package\nmetadata: {name: shop.example.org, version: v1.0.0}\nspec:\n  components:\n" + body
}

// ownModel is a Model of one configmap whose entry greeting is the type name.
func ownModel(name string) string {
	return ownHeader + "Model\nmetadata: {name: " + name + ", version: v1}\nspec:\n  outputs: {}\n  components:\n" +
		"    - id: settings\n      type: configmap@v1\n      properties:\n        data: {greeting: " + name + "}\n"
}

// naming is a Model of one component of the type given.
func naming(name, typ string) string {
	return ownHeader + "Model\nmetadata: {name: " + name + ", version: v1}\nspec:\n  outputs: {}\n  components:\n" +
		"    - id: part\n      type: " + typ + "\n"
}

func exampleData(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile("../../examples/" + path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func loadFiles(t *testing.T, files map[string]string) *Package {
	t.Helper()
	fsys := fstest.MapFS{}
	for name, content := range files {
		fsys[name] = &fstest.MapFile{Data: []byte(content)}
	}
	pkg, err := Load(context.Background(), fsys)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return pkg
}

func buildOwn(t *testing.T, pkg *Package, apis ...string) (*BuildResult, error) {
	t.Helper()
	in := BuildInput{Package: pkg, Name: "shop", Namespace: "shop"}
	if len(apis) > 0 {
		in.Profile = ProfileSource{Name: "p.yaml", Profile: packageProfile(t, "apis: ["+strings.Join(apis, ", ")+"]")}
	}
	return Build(context.Background(), in)
}

func requireYAML(t *testing.T, res *BuildResult, err error, want ...string) {
	t.Helper()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	for _, w := range want {
		if !strings.Contains(string(res.YAML), w) {
			t.Errorf("the output does not hold %q:\n%s", w, res.YAML)
		}
	}
}

const greeter = "    - id: app\n      type: greeter.example.org@v1\n"

// A model of the package is a type of its components, whatever file holds it,
// and registers after the model it names although it comes first by name.
func TestBuild_PackageModels(t *testing.T) {
	pkg := loadFiles(t, map[string]string{
		"package.yaml": ownPackage(greeter),
		"a.yaml":       naming("greeter.example.org", "wording.example.org@v1"),
		"z/b.yaml":     ownModel("wording.example.org"),
	})
	res, err := buildOwn(t, pkg)
	requireYAML(t, res, err, "greeting: wording.example.org")
}

func TestBuild_PackageTrait(t *testing.T) {
	pkg := loadFiles(t, map[string]string{
		"package.yaml": ownPackage("    - id: web\n      type: webservice@v1\n      properties: {image: \"registry.example.com/shop:v1.0.0\", port: 8080}\n" +
			"      traits:\n        - type: stamp.example.org@v1\n          properties: {tier: frontend}\n"),
		"stamp.yaml": string(exampleData(t, "custom-trait/models/stamp.yaml")),
	})
	res, err := buildOwn(t, pkg)
	requireYAML(t, res, err, "tier: frontend")
}

const batchAPI = "example.gokure.dev/v1alpha1/BatchJob"

const nightly = "    - id: nightly\n      type: batchjob.example.gokure.dev@v1alpha1\n      properties: {image: \"registry.example.com/reports:1.4.2\", mode: batch}\n"

// definitionFiles is a package of the example definition, which stands in a
// folder while its CRD path is from the package root.
func definitionFiles(t *testing.T) map[string]string {
	t.Helper()
	return map[string]string{
		"package.yaml":             ownPackage(nightly),
		"definitions/batch.yaml":   string(exampleData(t, "custom-component/definitions/batchjob.yaml")),
		"crds/batchjob.yaml":       string(exampleData(t, "custom-component/definitions/crds/batchjob.yaml")),
		"definitions/crds/no.yaml": "a: b\n",
	}
}

func TestBuild_PackageDefinition(t *testing.T) {
	res, err := buildOwn(t, loadFiles(t, definitionFiles(t)), batchAPI)
	requireYAML(t, res, err, "kind: BatchJob", "mode: batch")

	// The object of a defined kind is checked as any other: here the profile
	// does not serve its API.
	_, err = buildOwn(t, loadFiles(t, definitionFiles(t)))
	requireRefused(t, err, "does not serve", batchAPI)
}

// LoadDocuments has the files inline in spec.files, and answers the same.
func TestBuild_PackageDefinitionFromDocuments(t *testing.T) {
	crd := string(exampleData(t, "custom-component/definitions/crds/batchjob.yaml"))
	indented := "      " + strings.ReplaceAll(strings.TrimSuffix(crd, "\n"), "\n", "\n      ") + "\n"
	pkg, err := LoadDocuments(context.Background(), [][]byte{
		[]byte(ownPackage(nightly) + "  files:\n    crds/batchjob.yaml: |\n" + indented),
		exampleData(t, "custom-component/definitions/batchjob.yaml"),
	})
	if err != nil {
		t.Fatalf("LoadDocuments: %v", err)
	}
	res, err := buildOwn(t, pkg, batchAPI)
	requireYAML(t, res, err, "kind: BatchJob")

	pkg, err = LoadDocuments(context.Background(), [][]byte{
		[]byte(ownPackage(nightly)),
		exampleData(t, "custom-component/definitions/batchjob.yaml"),
	})
	if err != nil {
		t.Fatalf("LoadDocuments: %v", err)
	}
	_, err = buildOwn(t, pkg, batchAPI)
	requireRefused(t, err, "documents[1] line", `spec.schema.crd "crds/batchjob.yaml" is no data file of the package`)
}

func TestBuild_PackageDefinitionHints(t *testing.T) {
	files := definitionFiles(t)
	crd := strings.Replace(files["crds/batchjob.yaml"], "              parallelism:\n", "              dbPassword:\n                type: string\n              parallelism:\n", 1)
	sum := func(s string) string {
		h := sha256.Sum256([]byte(s))
		return hex.EncodeToString(h[:])
	}
	files["definitions/batch.yaml"] = strings.Replace(files["definitions/batch.yaml"], sum(files["crds/batchjob.yaml"]), sum(crd), 1)
	files["crds/batchjob.yaml"] = crd
	res, err := buildOwn(t, loadFiles(t, files), batchAPI)
	requireYAML(t, res, err, "kind: BatchJob")
	var got []string
	for _, w := range res.Report.Warnings {
		if w.Path == "batch-job" {
			got = append(got, w.Text)
		}
	}
	if len(got) != 1 || !strings.HasPrefix(got[0], "spec.dbPassword: ") {
		t.Errorf("warnings of batch-job = %q, want the hint on spec.dbPassword", got)
	}
}

// A packed document states where it goes back to, which no loader takes.
func TestBuild_PackageDocumentWithPathAnnotation(t *testing.T) {
	model := strings.Replace(ownModel("greeter.example.org"), "version: v1}", "version: v1, annotations: {launcher.gokure.dev/path: models/greeter.yaml}}", 1)
	res, err := buildOwn(t, loadFiles(t, map[string]string{"package.yaml": ownPackage(greeter), "m.yaml": model}))
	requireYAML(t, res, err, "greeting: greeter.example.org")
}

// A refusal of a document names it and the line of its file, also where the
// document is not the first of its stream.
func TestBuild_PackageDocumentRefusalNamesTheLine(t *testing.T) {
	first := ownPackage(greeter)
	bad := strings.Replace(ownModel("greeter.example.org"), "  outputs: {}\n", "  outputs: {}\n  colour: red\n", 1)
	stream := first + "---\n" + bad
	line := 1 + strings.Count(stream[:strings.Index(stream, "colour: red")], "\n")
	_, err := buildOwn(t, loadFiles(t, map[string]string{"package.yaml": stream}))
	requireRefused(t, err, "package shop.example.org", fmt.Sprintf(`document "package.yaml line %d"`, strings.Count(first, "\n")+2),
		fmt.Sprintf("line %d: field colour not found", line))
}

// A stream is cut where YAML counts its lines, and in the encodings YAML reads,
// so each loader gets its own document.
func TestBuild_PackageDocumentsOfAStreamInAnyEncoding(t *testing.T) {
	stream := ownPackage(greeter) + "---\n" + ownModel("greeter.example.org")
	utf16Of := func(order binary.ByteOrder) string {
		units := utf16.Encode([]rune("\ufeff" + stream))
		out := make([]byte, 2*len(units))
		for i, u := range units {
			order.PutUint16(out[2*i:], u)
		}
		return string(out)
	}
	for name, written := range map[string]string{
		"carriage returns":        strings.ReplaceAll(stream, "\n", "\r"),
		"carriage and line feeds": strings.ReplaceAll(stream, "\n", "\r\n"),
		"next line":               strings.ReplaceAll(stream, "\n", "\u0085"),
		"line separator":          strings.ReplaceAll(stream, "\n", "\u2028"),
		"a byte order mark":       "\ufeff" + stream,
		"UTF-16 little endian":    utf16Of(binary.LittleEndian),
		"UTF-16 big endian":       utf16Of(binary.BigEndian),
	} {
		t.Run(name, func(t *testing.T) {
			res, err := buildOwn(t, loadFiles(t, map[string]string{"package.yaml": written}))
			requireYAML(t, res, err, "greeting: greeter.example.org")
		})
	}
}

// The directives of a document stand before its marker and go with it.
func TestBuild_PackageDocumentWithDirectives(t *testing.T) {
	tagged := func(name string) string {
		return "%TAG !y! tag:yaml.org,2002:\n# the name\n---\n" +
			strings.Replace(ownModel(name), "greeting: "+name, "greeting: !y!str "+name, 1)
	}
	for name, stream := range map[string]string{
		"after another document":  ownPackage(greeter) + "...\n" + tagged("greeter.example.org"),
		"before another document": tagged("greeter.example.org") + "...\n%YAML 1.1\n---\n" + ownPackage(greeter),
	} {
		t.Run(name, func(t *testing.T) {
			res, err := buildOwn(t, loadFiles(t, map[string]string{"package.yaml": stream}))
			requireYAML(t, res, err, "greeting: greeter.example.org")
		})
	}
}

// A quoted string may continue at column zero, also with a percent sign: such a
// line ends its own document and is no directive of the next.
func TestBuild_PackageDocumentAfterAStringAtColumnZero(t *testing.T) {
	first := strings.Replace(ownModel("greeter.example.org"), "greeting: greeter.example.org", "greeting: \"hello\n%world\"", 1)
	stream := ownPackage(greeter) + "---\n" + first + "---\n" + ownModel("wording.example.org")
	res, err := buildOwn(t, loadFiles(t, map[string]string{"package.yaml": stream}))
	requireYAML(t, res, err, "greeting: hello %world")
}

// A UTF-16 file that is cut off is no YAML, and still a broken package document
// and not a data file.
func TestLoad_BrokenUTF16DocumentRefused(t *testing.T) {
	for name, order := range map[string]binary.ByteOrder{"little endian": binary.LittleEndian, "big endian": binary.BigEndian} {
		t.Run(name, func(t *testing.T) {
			units := utf16.Encode([]rune("\ufeff" + ownModel("greeter.example.org")))
			data := make([]byte, 2*len(units))
			for i, u := range units {
				order.PutUint16(data[2*i:], u)
			}
			_, err := Load(context.Background(), fstest.MapFS{
				"package.yaml": {Data: []byte(ownPackage(greeter))},
				"m.yaml":       {Data: data[:len(data)-1]},
			})
			requireRefused(t, err, "m.yaml")
		})
	}
}

// A document with the path annotation is written again without it, so the name
// of a refusal says that the line it gives is not one of the file.
func TestBuild_PackageDocumentRefusalOfAnAnnotatedDocument(t *testing.T) {
	bad := strings.Replace(ownModel("greeter.example.org"), "version: v1}", "version: v1, annotations: {launcher.gokure.dev/path: models/greeter.yaml}}", 1)
	bad = strings.Replace(bad, "  outputs: {}\n", "  outputs: {}\n  colour: red\n", 1)
	_, err := buildOwn(t, loadFiles(t, map[string]string{"package.yaml": ownPackage(greeter), "m.yaml": bad}))
	requireRefused(t, err, `document "m.yaml line 1, read without its path annotation"`, "field colour not found")
}

func TestBuild_PackageDocumentRefusals(t *testing.T) {
	batch := string(exampleData(t, "custom-component/definitions/batchjob.yaml"))
	for name, tc := range map[string]struct {
		files map[string]string
		want  []string
	}{
		"a cycle": {
			map[string]string{"a.yaml": naming("greeter.example.org", "wording.example.org@v1"), "b.yaml": naming("wording.example.org", "greeter.example.org@v1")},
			[]string{"in a cycle", `"a.yaml line 1"`, `"b.yaml line 1"`},
		},
		"a model of a built-in type's identity": {
			map[string]string{"a.yaml": ownModel("webservice.launcher.gokure.dev")},
			[]string{`document "a.yaml line 1"`, "already"},
		},
		"a model of a shipped model's identity": {
			map[string]string{"a.yaml": ownModel("workload.launcher.gokure.dev")},
			[]string{`document "a.yaml line 1"`, "shipped"},
		},
		"a model of a shipped definition's name": {
			map[string]string{"a.yaml": ownModel("mariadb-user.example.org")},
			[]string{`document "a.yaml line 1"`, "mariadb-user", "shipped"},
		},
		"a definition of a built-in type's name": {
			map[string]string{"d.yaml": strings.Replace(batch, "name: batch-job", "name: webservice", 1), "crds/batchjob.yaml": definitionFiles(t)["crds/batchjob.yaml"]},
			[]string{`"d.yaml line 1"`, "webservice"},
		},
		"a definition of a shipped type's name": {
			map[string]string{"d.yaml": strings.Replace(batch, "name: batch-job", "name: mariadb-user", 1), "crds/batchjob.yaml": definitionFiles(t)["crds/batchjob.yaml"]},
			[]string{`"d.yaml line 1"`, "mariadb-user"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			tc.files["package.yaml"] = ownPackage(greeter)
			_, err := buildOwn(t, loadFiles(t, tc.files))
			requireRefused(t, err, tc.want...)
		})
	}
}

// Expand registers the package's own types on the transformer it is given.
func TestExpand_PackageDocumentsNeedAFreshTransformer(t *testing.T) {
	pkg := loadFiles(t, map[string]string{"package.yaml": ownPackage(greeter), "m.yaml": ownModel("greeter.example.org")})
	tr := NewBuiltinTransformer()
	if _, err := Expand(context.Background(), tr, pkg, "shop", "shop", Values{}, ProfileSource{}); err != nil {
		t.Fatalf("Expand: %v", err)
	}
	_, err := Expand(context.Background(), tr, pkg, "shop", "shop", Values{}, ProfileSource{})
	requireRefused(t, err, `document "m.yaml line 1"`, "greeter")
	if _, err := Images(context.Background(), NewBuiltinTransformer(), pkg, "shop", "shop", Values{}, ProfileSource{}); err != nil {
		t.Fatalf("Images on a fresh transformer: %v", err)
	}
}

// A model whose short name a built-in has is taken, as the registry takes it:
// the short name then names two types and is refused where it is written.
func TestBuild_PackageModelOfABuiltInShortName(t *testing.T) {
	files := map[string]string{"m.yaml": ownModel("webservice.example.org")}
	files["package.yaml"] = ownPackage("    - id: app\n      type: webservice@v1\n      properties: {image: \"registry.example.com/shop:v1.0.0\", port: 8080}\n")
	_, err := buildOwn(t, loadFiles(t, files))
	// The refusal names both types, so that the author sees what to write: the
	// name, with the version already written.
	requireRefused(t, err, "ambiguous", "claimed by webservice.example.org, webservice.launcher.gokure.dev", "use a qualified name")

	// The built-in is reached by its identity, beside the model.
	files["package.yaml"] = ownPackage("    - id: web\n      type: webservice.launcher.gokure.dev@v1\n      properties: {image: \"registry.example.com/shop:v1.0.0\", port: 8080}\n")
	built, err := buildOwn(t, loadFiles(t, files))
	requireYAML(t, built, err, "kind: Deployment")

	files["package.yaml"] = ownPackage("    - id: app\n      type: webservice.example.org@v1\n")
	res, err := buildOwn(t, loadFiles(t, files))
	requireYAML(t, res, err, "greeting: webservice.example.org")
}
