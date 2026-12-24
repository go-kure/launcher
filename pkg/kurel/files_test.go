package kurel_test

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/kurel"
)

// expandFiles expands a package of one configmap whose data is data, over the files
// of a directory package and its spec.files.
func expandFiles(t *testing.T, disk map[string]string, inline, data string) (map[string]any, error) {
	t.Helper()
	spec := inline + "  components:\n    - id: cfg\n      type: configmap@v1\n      properties:\n        data:\n" + data
	files := map[string]string{"package.yaml": packageHead + spec}
	for name, content := range disk {
		files[name] = content
	}
	got, err := kurel.Expand(context.Background(), kurel.NewBuiltinTransformer(), load(t, files), "shop", "apps", kurel.Values{}, kurel.ProfileSource{})
	if err != nil {
		return nil, err
	}
	out, _ := got.Application.Spec.Components[0].Properties["data"].(map[string]any)
	return out, nil
}

// A file is read the same whether it is on disk or in spec.files.
func TestExpand_Files(t *testing.T) {
	const want = "hello"
	data := "          disk: \"${ files['conf/disk'] }\"\n" +
		"          inline: \"${ files['conf/inline'] }\"\n" +
		"          binary: \"${ filesBase64['img/disk'] }\"\n" +
		"          encoded: \"${ filesBase64['img/inline'] }\"\n"
	inline := "  files:\n    conf/inline: hello\n    img/inline:\n      base64: aGVsbG8=\n"
	got, err := expandFiles(t, map[string]string{"conf/disk": want, "img/disk": "\x89PNG"}, inline, data)
	if err != nil {
		t.Fatalf("Expand: %v", err)
	}
	if w := map[string]any{"disk": want, "inline": want, "binary": "iVBORw==", "encoded": "aGVsbG8="}; !reflect.DeepEqual(got, w) {
		t.Errorf("data = %v, want %v", got, w)
	}
}

// Two layouts of one digest expand alike: a text file on disk and the same bytes
// as an inline base64 entry.
func TestExpand_FilesLayout(t *testing.T) {
	const data = "          k: \"${ files['conf/app.conf'] }\"\n"
	spec := "  components:\n    - id: cfg\n      type: configmap@v1\n      properties:\n        data:\n" + data
	expand := func(files map[string]string) (string, *kurel.Expansion) {
		pkg := load(t, files)
		got, err := kurel.Expand(context.Background(), kurel.NewBuiltinTransformer(), pkg, "shop", "apps", kurel.Values{}, kurel.ProfileSource{})
		if err != nil {
			t.Fatalf("Expand: %v", err)
		}
		return pkg.Digest, got
	}
	diskDigest, disk := expand(map[string]string{"package.yaml": packageHead + spec, "conf/app.conf": "hello"})
	inlineDigest, inline := expand(map[string]string{"package.yaml": packageHead + "  files:\n    conf/app.conf:\n      base64: aGVsbG8=\n" + spec})
	if diskDigest != inlineDigest {
		t.Errorf("digest inline = %s, on disk = %s", inlineDigest, diskDigest)
	}
	if !reflect.DeepEqual(disk.Application, inline.Application) {
		t.Errorf("application inline = %+v, on disk = %+v", inline.Application, disk.Application)
	}
}

// A file whose bytes are not UTF-8 is binary, on disk and inline.
func TestExpand_FilesBinary(t *testing.T) {
	const inline = "  files:\n    img/inline:\n      base64: iVBORw==\n"
	for name, test := range map[string]struct {
		disk         map[string]string
		inline, path string
	}{
		"not UTF-8 on disk":  {disk: map[string]string{"img/disk": "\x89PNG"}, path: "img/disk"},
		"an inline base64":   {inline: inline, path: "img/inline"},
		"not UTF-8 and yaml": {disk: map[string]string{"img/x.cfg": "a\xffb"}, path: "img/x.cfg"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := expandFiles(t, test.disk, test.inline, "          k: \"${ files['"+test.path+"'] }\"\n")
			if err == nil || !strings.Contains(err.Error(), "binary file, use filesBase64") {
				t.Errorf("refusal = %v, want binary file, use filesBase64", err)
			}
		})
	}
}
