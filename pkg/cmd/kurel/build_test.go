package kurel

import (
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	libkurel "github.com/go-kure/launcher/pkg/kurel"
)

const (
	helloWeb       = "../../../docs/kurel/examples/hello-web/kurel"
	notesPackage   = "../../../docs/kurel/examples/notes/kurel"
	referencePaths = "../../../docs/kurel/examples/profiles/"
)

// shopPackage is a package "shop.example.org" with one web service.
const shopPackage = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Package
metadata:
  name: shop.example.org
  version: v1.0.0
spec:
  inputs:
    image: {type: string, default: ghcr.io/example/web:v1}
    replicas: {type: integer, default: 1}
  components:
    - id: web
      type: webservice@v1
      properties:
        image: "${ inputs.image }"
        replicas: "${ inputs.replicas }"
        port: 8080
`

const plainProfile = `apiVersion: launcher.gokure.dev/v1alpha1
kind: ClusterProfile
metadata:
  name: plain
spec: {}
`

// run runs kurel with args and returns what it wrote to stdout and to stderr.
func run(t *testing.T, args ...string) (string, string, error) {
	t.Helper()
	cmd := NewKurelCommand()
	var stdout, stderr bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return stdout.String(), stderr.String(), err
}

// writeFiles writes files, by path below a new directory, and returns the
// directory.
func writeFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func requireHolds(t *testing.T, got string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("%q does not hold %q", got, w)
		}
	}
}

func requireError(t *testing.T, err error, want ...string) {
	t.Helper()
	if err == nil {
		t.Fatalf("accepted, want a refusal holding %q", want)
	}
	requireHolds(t, err.Error(), want...)
}

// The web example of the design builds on both reference platform files, with
// nothing but manifests on stdout.
func TestBuild_HelloWebOnBothReferenceProfiles(t *testing.T) {
	for _, profile := range []string{"dev.yaml", "prod.yaml"} {
		t.Run(profile, func(t *testing.T) {
			stdout, stderr, err := run(t, "build", helloWeb, "--profile", referencePaths+profile)
			if err != nil {
				t.Fatalf("build: %v\n%s", err, stderr)
			}
			requireHolds(t, stdout, "kind: Deployment", "kind: Service", "name: hello-web")
			if strings.Contains(stdout, "warning:") || strings.Contains(stdout, `no -n given`) {
				t.Errorf("stdout holds a message:\n%s", stdout)
			}
			requireHolds(t, stderr, `namespace "default": no -n given`)
		})
	}
}

// Name and namespace come from the flags; without them the name is the first
// label of the package name.
func TestBuild_NameAndNamespace(t *testing.T) {
	dir := writeFiles(t, map[string]string{"package.yaml": shopPackage})

	stdout, stderr, err := run(t, "build", dir)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	requireHolds(t, stdout, "name: shop-web", "namespace: default")
	requireHolds(t, stderr, `namespace "default": no -n given`)

	for _, flag := range []string{"-n", "--namespace"} {
		stdout, stderr, err = run(t, "build", dir, "--name", "store", flag, "staging")
		if err != nil {
			t.Fatalf("build %s: %v", flag, err)
		}
		requireHolds(t, stdout, "name: store-web", "namespace: staging")
		if stderr != "" {
			t.Errorf("stderr = %q, want nothing", stderr)
		}
	}

	_, _, err = run(t, "build", dir, "-n", "team.prod")
	requireError(t, err, `"team.prod"`, "DNS-1123 label")

	// An empty value is a mistake of the caller, not a request for the default.
	stdout, _, err = run(t, "build", dir, "-n", "")
	requireError(t, err, "-n needs a namespace")
	if stdout != "" {
		t.Errorf("stdout of a refused build = %q", stdout)
	}
	_, _, err = run(t, "build", dir, "--name", "")
	requireError(t, err, `name ""`)
}

// --set applies after the values files.
func TestBuild_ValuesAndSet(t *testing.T) {
	dir := writeFiles(t, map[string]string{"package.yaml": shopPackage})
	values := filepath.Join(writeFiles(t, map[string]string{
		"values.yaml": "image: registry.example/web:v2\nreplicas: 2\n",
	}), "values.yaml")

	stdout, _, err := run(t, "build", dir, "--values", values, "--set", "replicas=3")
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	requireHolds(t, stdout, "image: registry.example/web:v2", "replicas: 3")

	// --set alone gives a text as it gives a number.
	stdout, _, err = run(t, "build", dir, "--set", "image=registry.example/web:v3", "--set", "replicas=2")
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	requireHolds(t, stdout, "image: registry.example/web:v3", "replicas: 2")
}

// -f writes what stdout would carry, to a file that only its owner reads where
// it is new, and keeps the permissions of a file that exists.
func TestBuild_OutputFile(t *testing.T) {
	dir := writeFiles(t, map[string]string{"package.yaml": shopPackage})
	want, _, err := run(t, "build", dir)
	if err != nil {
		t.Fatalf("build: %v", err)
	}

	check := func(t *testing.T, flag, path, target string, mode os.FileMode) {
		t.Helper()
		stdout, _, err := run(t, "build", dir, flag, path)
		if err != nil {
			t.Fatalf("build %s: %v", flag, err)
		}
		if stdout != "" {
			t.Errorf("stdout = %q, want nothing", stdout)
		}
		if got := readFile(t, target); got != want {
			t.Errorf("file = %q, want what stdout carries %q", got, want)
		}
		info, err := os.Stat(target)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != mode {
			t.Errorf("mode = %o, want %o", got, mode)
		}
	}

	t.Run("new file", func(t *testing.T) {
		for _, flag := range []string{"-f", "--output-file"} {
			path := filepath.Join(t.TempDir(), "out.yaml")
			check(t, flag, path, path, 0o600)
		}
	})

	existing := func(t *testing.T) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), "out.yaml")
		if err := os.WriteFile(path, []byte("stale: "+strings.Repeat("x", 8192)), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}

	t.Run("existing file", func(t *testing.T) {
		path := existing(t)
		check(t, "-f", path, path, 0o644)
		entries, err := os.ReadDir(filepath.Dir(path))
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 1 {
			t.Errorf("the directory holds %v, want the output file only", entries)
		}
	})

	t.Run("through a symbolic link", func(t *testing.T) {
		target := existing(t)
		link := filepath.Join(t.TempDir(), "link.yaml")
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
		check(t, "-f", link, target, 0o644)
		if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Errorf("the link was replaced: %v %v", info, err)
		}
	})

	t.Run("through a link to no file", func(t *testing.T) {
		target := filepath.Join(t.TempDir(), "later.yaml")
		link := filepath.Join(t.TempDir(), "link.yaml")
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
		check(t, "-f", link, target, 0o600)
	})
}

// A path of -f that would change what a build reads, or that cannot be written,
// is refused, and nothing is written.
func TestBuild_OutputFileRefused(t *testing.T) {
	pkg := writeFiles(t, map[string]string{"package.yaml": shopPackage, "data/keep": ""})
	other := writeFiles(t, map[string]string{"values.yaml": "replicas: 2\n", "profile.yaml": plainProfile})
	values, profile := filepath.Join(other, "values.yaml"), filepath.Join(other, "profile.yaml")
	linked := filepath.Join(other, "linked")
	if err := os.Symlink(pkg, linked); err != nil {
		t.Fatal(err)
	}

	for name, tc := range map[string]struct {
		path, want string
	}{
		"an empty path":                 {"", "--output-file (-f) needs a file path"},
		"in the package":                {filepath.Join(pkg, "out.yaml"), "is inside the package"},
		"below the package":             {filepath.Join(pkg, "data", "out.yaml"), "is inside the package"},
		"the package document":          {filepath.Join(pkg, "package.yaml"), "is inside the package"},
		"in the package through a link": {filepath.Join(linked, "out.yaml"), "is inside the package"},
		"the values file":               {values, "is the --values file"},
		"the platform file":             {profile, "is the --profile file"},
		"a directory":                   {other, "is not a regular file"},
		"a directory that is not there": {filepath.Join(other, "no", "out.yaml"), "does not exist"},
	} {
		t.Run(name, func(t *testing.T) {
			stdout, _, err := run(t, "build", pkg, "--values", values, "--profile", profile, "-f", tc.path)
			requireError(t, err, tc.want)
			if stdout != "" {
				t.Errorf("stdout = %q, want nothing", stdout)
			}
		})
	}

	// The long form with nothing after "=" is an empty path too.
	_, _, err := run(t, "build", pkg, "--output-file=")
	requireError(t, err, "--output-file (-f) needs a file path")

	if got := readFile(t, filepath.Join(pkg, "package.yaml")); got != shopPackage {
		t.Error("the package document was changed")
	}
	for _, path := range []string{filepath.Join(pkg, "out.yaml"), filepath.Join(pkg, "data", "out.yaml")} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("%s was written: %v", path, err)
		}
	}
}

// A build that fails writes nothing to stdout and leaves the file of -f as it
// was.
func TestBuild_FailureWritesNothing(t *testing.T) {
	dir := writeFiles(t, map[string]string{"package.yaml": shopPackage})
	out := filepath.Join(writeFiles(t, map[string]string{"out.yaml": "earlier: build\n"}), "out.yaml")

	for name, extra := range map[string][]string{"to stdout": nil, "to a file": {"-f", out}} {
		t.Run(name, func(t *testing.T) {
			stdout, _, err := run(t, append([]string{"build", dir, "--set", "replicas=many"}, extra...)...)
			requireError(t, err, "replicas")
			if stdout != "" {
				t.Errorf("stdout = %q, want nothing", stdout)
			}
		})
	}
	if got := readFile(t, out); got != "earlier: build\n" {
		t.Errorf("the output file holds %q", got)
	}
}

// No objects is a warning, and the file of -f is emptied: it never keeps an
// earlier build's manifests. Such a build takes a chart that renders nothing, so
// the two halves are held apart from it.
func TestBuild_NoObjects(t *testing.T) {
	var stderr bytes.Buffer
	printReport(&stderr, &libkurel.BuildResult{}, nil)
	requireHolds(t, stderr.String(), "warning: no resources generated")

	out := filepath.Join(writeFiles(t, map[string]string{"out.yaml": "earlier: build\n"}), "out.yaml")
	if err := writeOutputFile(out, nil); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, out); got != "" {
		t.Errorf("the output file holds %q, want nothing", got)
	}
}

// What a person has to fill before applying is named on stderr, in the form of
// the platform file: values for its store, or Secrets to create.
func TestBuild_SecretsToFill(t *testing.T) {
	stdout, stderr, err := run(t, "build", notesPackage, "--profile", referencePaths+"prod.yaml", "-n", "notes")
	if err != nil {
		t.Fatalf("build: %v\n%s", err, stderr)
	}
	requireHolds(t, stderr, `Put these values in store "vault" before you apply:`,
		"  put sessionKey at ", "  put password and username at ", " in store vault   (")
	if strings.Contains(stdout, "before you apply") {
		t.Errorf("stdout holds a message:\n%s", stdout)
	}

	_, stderr, err = run(t, "build", notesPackage, "--profile", filepath.Join(notesPackage, "examples", "kind-profile.yaml"), "-n", "notes")
	if err != nil {
		t.Fatalf("build: %v\n%s", err, stderr)
	}
	requireHolds(t, stderr, "Create these Secrets in namespace notes before you apply (no secret store in the platform file):",
		" with sessionKey")
}

// A NetworkPolicy left out is named on stderr, with the reason.
func TestBuild_OmittedPolicyOnStderr(t *testing.T) {
	dir := writeFiles(t, map[string]string{
		"package.yaml": shopPackage + `      traits:
        - type: expose@v1
          properties:
            class: public
            rules:
              - host: web.example.com
                paths:
                  - {path: /}
`,
		"profile.txt": `apiVersion: launcher.gokure.dev/v1alpha1
kind: ClusterProfile
metadata:
  name: unenforced
spec:
  networkPolicies: unenforced
  classes:
    - name: nginx
      type: networking.k8s.io/v1/IngressClass
      default: true
      serves: [public]
      hostnames: ["*.example.com"]
      trafficFrom:
        - namespace: ingress-nginx
          podSelector: {matchLabels: {app.kubernetes.io/name: ingress-nginx}}
`,
	})

	stdout, stderr, err := run(t, "build", dir, "--profile", filepath.Join(dir, "profile.txt"))
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	requireHolds(t, stderr, "warning: shop-web-allow-ingress-traffic omitted: the profile says networkPolicies: unenforced\n")
	if strings.Contains(stdout, "kind: NetworkPolicy") {
		t.Errorf("stdout holds the omitted policy:\n%s", stdout)
	}
}

// A value written into a Secret stays out of the messages.
func TestBuild_NoSecretValueOnStderr(t *testing.T) {
	const value = "s3cr3t-value"
	dir := writeFiles(t, map[string]string{"package.yaml": `apiVersion: launcher.gokure.dev/v1alpha1
kind: Package
metadata:
  name: shop.example.org
  version: v1.0.0
spec:
  inputs:
    token: {type: string}
  components:
    - id: credentials
      type: secret@v1
      properties:
        stringData:
          token: "${ inputs.token }"
`})

	stdout, stderr, err := run(t, "build", dir, "--set", "token="+value)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	requireHolds(t, stdout, "kind: Secret")
	if strings.Contains(stderr, value) {
		t.Errorf("stderr repeats the value:\n%s", stderr)
	}
}

// A description is the package author's text and can hold an input. Where it
// holds what the build writes into a Secret, the line says that it is left out.
func TestBuild_DescriptionWithASecretValue(t *testing.T) {
	const value = "s3cr3t-value"
	encoded := base64.StdEncoding.EncodeToString([]byte(value))
	pkg := func(property, input, description string) string {
		return writeFiles(t, map[string]string{"package.yaml": `apiVersion: launcher.gokure.dev/v1alpha1
kind: Package
metadata:
  name: shop.example.org
  version: v1.0.0
spec:
  inputs:
    token: {type: string}
    encoded: {type: string, default: ` + encoded + `}
  components:
    - id: credentials
      type: secret@v1
      properties:
        ` + property + `: {token: "${ inputs.` + input + ` }"}
    - id: web
      type: webservice@v1
      properties: {image: registry.example/web:v1}
      traits:
        - type: secret@v1
          properties:
            name: client
            description: "` + description + `"
            keys: [{key: id}]
`, "profile.txt": `apiVersion: launcher.gokure.dev/v1alpha1
kind: ClusterProfile
metadata:
  name: plain
spec:
  networkPolicies: unenforced
`})
	}
	const leftOut = "(description left out: it holds a value of a Secret)"

	for name, tc := range map[string]struct{ property, input, description, want string }{
		"stringData":        {"stringData", "token", "the token is ${ inputs.token }", leftOut},
		"data":              {"data", "encoded", "the token is ${ inputs.token }", leftOut},
		"split over lines":  {"stringData", "token", `the token is\n${ inputs.token }\n`, leftOut},
		"data as written":   {"data", "encoded", "the token is ${ inputs.encoded }", leftOut},
		"no secret in text": {"stringData", "token", "the client of the shop", "(the client of the shop)"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := pkg(tc.property, tc.input, tc.description)
			_, stderr, err := run(t, "build", dir, "--set", "token="+value, "--profile", filepath.Join(dir, "profile.txt"))
			if err != nil {
				t.Fatalf("build: %v", err)
			}
			requireHolds(t, stderr, tc.want)
			if strings.Contains(stderr, value) || strings.Contains(stderr, encoded) {
				t.Errorf("stderr repeats the value:\n%s", stderr)
			}

			stdout, _, err := run(t, "describe", dir, "--set", "token="+value, "--profile", filepath.Join(dir, "profile.txt"))
			if err != nil {
				t.Fatalf("describe: %v", err)
			}
			requireHolds(t, stdout, tc.want)
			if strings.Contains(stdout, value) || strings.Contains(stdout, encoded) {
				t.Errorf("describe repeats the value:\n%s", stdout)
			}
		})
	}

	// A refusal comes from the library, which withholds the value itself.
	dir := pkg("data", "token", "the client of the shop")
	_, stderr, err := run(t, "build", dir, "--set", "token="+value, "--profile", filepath.Join(dir, "profile.txt"))
	requireError(t, err, "invalid base64")
	if said := stderr + err.Error(); strings.Contains(said, value) {
		t.Errorf("the refusal repeats the value:\n%s", said)
	}
}

// A value is read from every Secret of the stream, one inside a list included,
// and an empty one is no value.
func TestSecretValues(t *testing.T) {
	got, err := secretValues([]byte(`apiVersion: v1
kind: List
items:
  - apiVersion: v1
    kind: Secret
    metadata: {name: a}
    stringData: {one: first, none: ""}
---
apiVersion: v1
kind: Secret
metadata: {name: b}
data: {two: c2Vjb25k}
---
apiVersion: v1
kind: ConfigMap
metadata: {name: c}
data: {three: third}
`))
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(got)
	// data counts as it is written and decoded.
	if want := []string{"c2Vjb25k", "first", "second"}; !slices.Equal(got, want) {
		t.Errorf("values = %q, want %q", got, want)
	}
}

// What the command built before it took a package is refused, and the refusal
// says what to do.
func TestBuild_OldPackageRefused(t *testing.T) {
	const app = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: shop
spec:
  components:
    - name: web
      type: webservice
      properties:
        image: ghcr.io/example/web:v1
`
	for _, command := range []string{"build", "validate"} {
		t.Run(command, func(t *testing.T) {
			dir := writeFiles(t, map[string]string{"app.yaml": app})

			stdout, _, err := run(t, command, dir)
			requireError(t, err, "no Package document", oldPackageHint)
			if stdout != "" {
				t.Errorf("stdout = %q, want nothing", stdout)
			}

			_, _, err = run(t, command, filepath.Join(dir, "app.yaml"))
			requireError(t, err, "is a file: kurel "+command+" takes a package directory", oldPackageHint)
		})
	}

	_, _, err := run(t, "build", filepath.Join(t.TempDir(), "absent"))
	requireError(t, err, "package ", "no such file or directory")
}

func TestBuild_UnreadableFiles(t *testing.T) {
	dir := writeFiles(t, map[string]string{"package.yaml": shopPackage})
	absent := filepath.Join(t.TempDir(), "absent.yaml")

	_, _, err := run(t, "build", dir, "--values", absent)
	requireError(t, err, "reading values file ", "absent.yaml")
	_, _, err = run(t, "build", dir, "--profile", absent)
	requireError(t, err, "reading profile file ", "absent.yaml")
}

// The flags and the command that went with the old package are unknown.
func TestKurel_RemovedFlagsAndCommandsAreUnknown(t *testing.T) {
	for _, flag := range []string{
		"--model", "--capability-def", "--strict-capabilities", "--cluster-id",
		"--environment", "--environments", "--oci-repository", "--oci-tag",
		"--config", "--verbose", "--debug", "--strict", "--output",
		"--no-headers", "--show-labels", "--wide", "--dry-run",
	} {
		t.Run(flag, func(t *testing.T) {
			_, _, err := run(t, "build", helloWeb, flag, "x")
			requireError(t, err, "unknown flag: "+flag)
		})
	}
	_, _, err := run(t, "build", helloWeb, "-o", "x")
	requireError(t, err, "unknown shorthand flag: 'o' in -o")
	_, _, err = run(t, "config")
	requireError(t, err, `unknown command "config"`)
}
