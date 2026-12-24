package kurel_test

import (
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/kurel"
)

var digestRe = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

func hexSum(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// The lines and the form of a document are written out here by hand, so that the
// code is held to the design and not to itself.
func TestDigestFollowsTheDesign(t *testing.T) {
	pkg := load(t, map[string]string{
		"package.yaml": `apiVersion: launcher.gokure.dev/v1alpha1
kind: Package
metadata:
  name: tiny.example.org
  version: v1.0.0
  annotations: {launcher.gokure.dev/path: package.yaml}
spec:
  components:
    - type: webservice@v1
      id: web
      properties: {ratio: 1.50, replicas: 0x1A, big: 1_000, tag: ~, image: "a<b>&c", shift: <<, debug: False, since: 2026-01-01, sep: "a\u2028b\tc\b\e\"\\", one: !!int "\x31", m: !!merge abc}
  files: {"conf/a b": "x\n"}
`,
	})
	document := `{"apiVersion":"launcher.gokure.dev/v1alpha1","kind":"Package",` +
		`"metadata":{"name":"tiny.example.org","version":"v1.0.0"},` +
		`"spec":{"components":[{"id":"web","properties":{"big":!!int 1_000,"debug":!!bool False,` +
		`"image":"a<b>&c","m":"abc","one":!!int 1,"ratio":!!float 1.50,"replicas":!!int 0x1A,` +
		`"sep":"a\u2028b\tc\b\u001b\"\\",` +
		`"shift":"<<","since":"2026-01-01","tag":null},"type":"webservice@v1"}]}}`
	lines := "doc Package tiny.example.org " + hexSum(document) + "\n" +
		"file conf/a b " + hexSum("x\n") + "\n"
	if want := "sha256:" + hexSum(lines); pkg.Digest != want {
		t.Errorf("Digest = %q, want %q", pkg.Digest, want)
	}
}

// with returns files with the file name replaced.
func with(files map[string]string, name, content string) map[string]string {
	out := maps.Clone(files)
	out[name] = content
	return out
}

func TestDigestMovesWithTheContent(t *testing.T) {
	base := splitFiles()
	base["package.yaml"] += "  examples:\n    e: {values: [v.yaml], profile: c.yaml}\n"
	base["v.yaml"] = "replicas: 2\n"
	base["c.yaml"] = "apiVersion: launcher.gokure.dev/v1alpha1\nkind: ClusterProfile\n"
	replace := func(name, old, new string) map[string]string {
		if !strings.Contains(base[name], old) {
			t.Fatalf("%s does not hold %q", name, old)
		}
		return with(base, name, strings.Replace(base[name], old, new, 1))
	}
	renamed := with(base, "conf/other.conf", nginxConf)
	delete(renamed, "conf/nginx.conf")

	want := load(t, base).Digest
	if !digestRe.MatchString(want) {
		t.Fatalf("Digest = %q", want)
	}
	cases := map[string]map[string]string{
		"a data byte":         replace("conf/nginx.conf", "8080", "8081"),
		"a data path":         renamed,
		"a data file added":   with(base, "conf/extra", ""),
		"an example value":    replace("v.yaml", "2", "3"),
		"an example profile":  with(base, "c.yaml", base["c.yaml"]+"# more\n"),
		"a property":          replace("package.yaml", "port: 8080", "port: 8081"),
		"a document name":     replace("models/db.yaml", "db.example.org", "db2.example.org"),
		"a null for nothing":  replace("package.yaml", "default: 1", "default: null"),
		"a model's content":   replace("models/db.yaml", `celEnv: "1"`, `celEnv: "2"`),
		"the package version": replace("package.yaml", "v1.0.0", "v1.0.1"),
	}
	// A string field keeps the text a number is written in.
	t.Run("the spelling of a number read as text", func(t *testing.T) {
		described := func(text string) *kurel.Package {
			return load(t, replace("package.yaml", "  version: v1.0.0\n", "  version: v1.0.0\n  description: "+text+"\n"))
		}
		short, long := described("1.5"), described("1.50")
		if short.Metadata.Description == long.Metadata.Description {
			t.Fatalf("descriptions are alike: %q", short.Metadata.Description)
		}
		if short.Digest == long.Digest {
			t.Errorf("descriptions %q and %q have one digest", short.Metadata.Description, long.Metadata.Description)
		}
	})
	for name, files := range cases {
		t.Run(name, func(t *testing.T) {
			if got := load(t, files).Digest; got == want {
				t.Errorf("Digest did not move: %q", got)
			}
		})
	}
}

// A scalar counts by its type and its text: a text field and a number field read
// the same text differently.
func TestDigestTellsScalarsApart(t *testing.T) {
	digestOf := func(value string) string {
		return load(t, map[string]string{"p.yaml": packageHead + packageBody + "        v: " + value + "\n"}).Digest
	}
	pairs := [][2]string{
		{"1.5", "1.50"},
		{"0x1A", "26"},
		{"True", "true"},
		{"1", `"1"`},
		{"1", "1.0"},
		{"1", "!!float 1"},
		{"~", `"~"`},
		// Only the keys the digest removes something under read null as absent.
		{"~", "{}"},
		{"{spec: ~}", "{}"},
		{"{annotations: ~}", "{}"},
	}
	for _, pair := range pairs {
		t.Run(pair[0]+" and "+pair[1], func(t *testing.T) {
			if got := digestOf(pair[0]); got == digestOf(pair[1]) {
				t.Errorf("one digest: %q", got)
			}
		})
	}
	// an unquoted date is its text
	if got, want := digestOf("2026-01-01"), digestOf(`"2026-01-01"`); got != want {
		t.Errorf("a date quoted and not: %q and %q", got, want)
	}
}

func TestDigestIgnoresTheLayout(t *testing.T) {
	want := load(t, splitFiles()).Digest
	if !digestRe.MatchString(want) {
		t.Fatalf("Digest = %q", want)
	}
	annotated := func(document, path string) string {
		return strings.Replace(document, "metadata:\n", "metadata:\n  annotations: {launcher.gokure.dev/path: "+path+"}\n", 1)
	}
	cases := map[string]map[string]string{
		"path annotations": {
			"all.yaml":        annotated(packageHead+packageBody, "package.yaml") + "---\n" + annotated(modelDocument, "models/db.yaml"),
			"conf/nginx.conf": nginxConf,
		},
		"an empty annotations map": with(splitFiles(), "models/db.yaml",
			strings.Replace(modelDocument, "metadata:\n", "metadata:\n  annotations: {}\n", 1)),
		"a bare annotations key": with(splitFiles(), "models/db.yaml",
			strings.Replace(modelDocument, "metadata:\n", "metadata:\n  annotations:\n", 1)),
	}
	for name, files := range cases {
		t.Run(name, func(t *testing.T) {
			if got := load(t, files).Digest; got != want {
				t.Errorf("Digest = %q, want %q", got, want)
			}
		})
	}

	// A Package whose spec holds only its inline files equals one whose spec is
	// left out, empty or a bare key: packing adds spec.files to any of them.
	for name, spec := range map[string]string{"no spec": "", "an empty spec": "spec: {}\n", "a bare spec key": "spec:\n"} {
		t.Run(name+" and a spec with files only", func(t *testing.T) {
			head := strings.TrimSuffix(packageHead, "spec:\n")
			onDisk := load(t, map[string]string{"p.yaml": head + spec, "a": "x"}).Digest
			inline := load(t, map[string]string{"p.yaml": head + "spec:\n  files: {a: x}\n"}).Digest
			if onDisk != inline {
				t.Errorf("Digest = %q inline, %q on disk", inline, onDisk)
			}
		})
	}

	// yaml.v3 reads a value tagged !!merge as the string it holds, so the two
	// packages are one.
	t.Run("an explicit merge tag on a value", func(t *testing.T) {
		valued := func(value string) *kurel.Package {
			return load(t, map[string]string{"p.yaml": packageHead + packageBody + "        v: " + value + "\n"})
		}
		plain, tagged := valued("abc"), valued("!!merge abc")
		if !reflect.DeepEqual(plain.Spec, tagged.Spec) {
			t.Fatalf("Spec = %+v tagged, %+v plain", tagged.Spec, plain.Spec)
		}
		if plain.Digest != tagged.Digest {
			t.Errorf("Digest = %q tagged, %q plain", tagged.Digest, plain.Digest)
		}
	})
}
