package model_test

import (
	"context"
	"encoding/base64"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam/model"
)

// packageData expands a package of one configmap whose data is data, with the files.
func packageData(t *testing.T, locals []model.Local, data map[string]any, files map[string]string, binary ...string) (map[string]any, error) {
	t.Helper()
	text, content := map[string]bool{}, map[string][]byte{}
	for name, body := range files {
		text[name], content[name] = true, []byte(body)
	}
	for _, name := range binary {
		text[name] = false
	}
	p, err := compilePackage(t, model.PackageDocument{
		Files:      text,
		Locals:     locals,
		Components: []model.Component{{ID: "cfg", Type: "configmap@v1", Properties: map[string]any{"data": data}}},
	})
	if err != nil {
		return nil, err
	}
	comps, _, err := p.Expand(context.Background(), expandTransformer(t), model.PackageBuild{Name: "shop", Namespace: "apps", Files: content}, nil)
	if err != nil {
		return nil, err
	}
	got, _ := comps[0].Properties["data"].(map[string]any)
	return got, nil
}

func TestPackage_Files(t *testing.T) {
	const conf, png = "listen 8080;\n", "\x89PNG\x00"
	got, err := packageData(t,
		[]model.Local{{Name: "conf", Expr: "${ files['conf/a'] }"}},
		map[string]any{
			"text":    "${ files['conf/a'] }",
			"base64":  "${ filesBase64['conf/a'] }",
			"binary":  "${ filesBase64['img/b'] }",
			"mixed":   "x: ${ files['conf/a'] }",
			"local":   "${ locals.conf }",
			"inLoop":  "${ [1, 2].map(i, files['conf/a'])[1] }",
			"global":  "${ ['x'].map(files, .files['conf/a'])[0] }",
			"shadows": "${ ['x'].map(files, files)[0] }",
		},
		map[string]string{"conf/a": conf, "img/b": png}, "img/b")
	if err != nil {
		t.Fatalf("Expand: %v", err)
	}
	encoded := base64.StdEncoding.EncodeToString
	want := map[string]any{
		"text": conf, "base64": encoded([]byte(conf)), "binary": encoded([]byte(png)), "mixed": "x: " + conf,
		"local": conf, "inLoop": conf, "global": conf, "shadows": "x",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("data = %q, want %q", got, want)
	}
}

// A build gives the content anew: a file the compile was told is text is still
// held to UTF-8.
func TestPackage_FilesContentNotText(t *testing.T) {
	_, err := packageData(t, nil, map[string]any{"k": "${ files['conf/a'] }"}, map[string]string{"conf/a": "a\xffb"})
	const want = `the data file "conf/a" is not UTF-8`
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("refusal = %v, want %q", err, want)
	}
}

func TestPackage_FilesRefusals(t *testing.T) {
	files := map[string]string{"conf/a": "secret-content", "img/b": "\x89PNG"}
	for _, test := range []struct{ name, expr, want string }{
		{"a missing file", "files['conf/z']", `the package has no data file "conf/z"`},
		{"a missing file read as base64", "filesBase64['conf/z']", `the package has no data file "conf/z"`},
		{"a missing file in a branch that is not taken", "true ? 'x' : files['conf/z']", `the package has no data file "conf/z"`},
		{"a binary file read as text", "files['img/b']", "binary file, use filesBase64"},
		{"a path that is no literal", "files['conf/' + 'a']", "a literal path"},
		{"a path from a local", "files[locals.path]", "a literal path"},
		{"the whole map", "files", "read only as files['<path>']"},
		{"a test of a path", "'conf/a' in files ? 'y' : 'n'", "read only as files['<path>']"},
		{"a field of the map", "filesBase64.conf", "read only as filesBase64['<path>']"},
		{"the size of the map", "string(size(files))", "read only as files['<path>']"},
		{"the global map under a bound name", "['x'].map(files, size(.files))[0] > 0 ? 'y' : 'n'", "read only as files['<path>']"},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := packageData(t, []model.Local{{Name: "path", Expr: "${ 'conf/a' }"}},
				map[string]any{"k": "${ " + test.expr + " }"}, files, "img/b")
			if !errors.Is(err, model.ErrInvalid) {
				t.Fatalf("refusal = %v, want model.ErrInvalid", err)
			}
			for _, w := range []string{"package shop.acme.example: ", "spec.components[0].properties.data.k", test.want} {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("refusal = %q, want it to hold %q", err, w)
				}
			}
			if strings.Contains(err.Error(), "secret-content") {
				t.Errorf("refusal = %q, want no content of a file", err)
			}
		})
	}
}

// A file read alone is given as it is, so a data file of the loader's limit can be
// read by every element of a loop.
func TestPackage_FilesLarge(t *testing.T) {
	big := strings.Repeat("a", 1<<20)
	p, err := compilePackage(t, model.PackageDocument{
		Files: map[string]bool{"big": true},
		Components: []model.Component{{
			ID: "cfg", Name: "cfg-${ string(i) }", Type: "configmap@v1",
			ForEach:    &model.ForEach{As: "i", In: "${ lists.range(50) }"},
			Properties: map[string]any{"data": map[string]any{"text": "${ files['big'] }", "base64": "${ filesBase64['big'] }"}},
		}},
	})
	if err != nil {
		t.Fatalf("CompilePackage: %v", err)
	}
	comps, _, err := p.Expand(context.Background(), expandTransformer(t), model.PackageBuild{Name: "shop", Namespace: "apps", Files: map[string][]byte{"big": []byte(big)}}, nil)
	if err != nil {
		t.Fatalf("Expand: %v", err)
	}
	want := map[string]any{"text": big, "base64": base64.StdEncoding.EncodeToString([]byte(big))}
	if len(comps) != 50 || !reflect.DeepEqual(comps[49].Properties["data"], want) {
		t.Errorf("%d components, want 50 that hold the file", len(comps))
	}
}

// A file inside a larger expression, in text or taken from a local is a value like
// any other, and held to the same bound.
func TestPackage_FilesBound(t *testing.T) {
	files := map[string]string{"big": strings.Repeat("a", 1_000_001)}
	for name, data := range map[string]map[string]any{
		"in an expression": {"k": "${ files['big'] + 'x' }"},
		"in text":          {"k": "x ${ files['big'] }"},
		"through a local":  {"k": "${ locals.big }"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := packageData(t, []model.Local{{Name: "big", Expr: "${ files['big'] }"}}, data, files)
			if !errors.Is(err, model.ErrCostLimit) {
				t.Errorf("refusal = %v, want model.ErrCostLimit", err)
			}
		})
	}
}

func TestPackage_FilesLoopVariableNames(t *testing.T) {
	for _, as := range []string{"files", "filesBase64", "platform"} {
		_, err := compilePackage(t, model.PackageDocument{Components: []model.Component{{
			ID: "cfg", Name: "cfg-${ string(" + as + ") }", Type: "configmap@v1",
			ForEach: &model.ForEach{As: as, In: "${ [1] }"},
		}}})
		if !errors.Is(err, model.ErrInvalid) || !strings.Contains(err.Error(), "spec.components[0].forEach.as") {
			t.Errorf("as %s: refusal = %v, want one of forEach.as", as, err)
		}
	}
}

// A variable of a comprehension or of cel.bind that has the loop variable's name is
// not the loop variable.
func TestPackage_LoopNameShadowed(t *testing.T) {
	for _, test := range []struct {
		name, expr string
		refused    bool
	}{
		{"a comprehension variable", "string([1].map(w, w)[0])", true},
		{"a bound variable", "string(cel.bind(w, 1, w))", true},
		{"the loop variable in the range", "string([w].map(w, w)[0])", false},
		{"the loop variable under a bound name", "string([1].map(w, .w)[0])", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := compilePackage(t, model.PackageDocument{Components: []model.Component{{
				ID: "cfg", Name: "cfg-${ " + test.expr + " }", Type: "configmap@v1",
				ForEach: &model.ForEach{As: "w", In: "${ [1, 2] }"},
			}}})
			if got := err != nil && strings.Contains(err.Error(), "loop variable"); got != test.refused || !test.refused && err != nil {
				t.Errorf("refusal = %v, want refused: %v", err, test.refused)
			}
		})
	}
}

// Only a package has files.
func TestPackage_FilesNotInAModel(t *testing.T) {
	for _, read := range []string{"files['a']", "filesBase64['a']"} {
		m, err := model.Load([]byte(modelHeader + "    - id: cfg\n      type: configmap@v1\n      properties: {data: {k: \"${ " + read + " }\"}}\n"))
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if _, err = model.Compile(m); !errors.Is(err, model.ErrInvalid) || !strings.Contains(err.Error(), read) {
			t.Errorf("a model reading %s: %v, want ErrInvalid naming it", read, err)
		}
	}
}
