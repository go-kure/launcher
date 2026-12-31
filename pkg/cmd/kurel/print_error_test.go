package kurel

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/errors"
)

// printed runs kurel with args and returns what a person sees on stderr when the
// command fails.
func printed(t *testing.T, args ...string) string {
	t.Helper()
	cmd := NewKurelCommand()
	var stdout, stderr bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs(args)
	if err := execute(cmd); err == nil {
		t.Fatalf("kurel %s succeeded", strings.Join(args, " "))
	}
	return stderr.String()
}

// profileWith is a ClusterProfile with spec, each line of which is indented.
func profileWith(spec string) string {
	return "apiVersion: launcher.gokure.dev/v1alpha1\nkind: ClusterProfile\nmetadata:\n  name: test\nspec:\n" + spec
}

// zonedProfile has a ClusterIssuer with zones; classLines is added to its
// IngressClass.
func zonedProfile(classLines string) string {
	return profileWith(`  networkPolicies: unenforced
  classes:
    - name: standard
      type: storage.k8s.io/v1/StorageClass
      default: true
    - name: nginx
      type: networking.k8s.io/v1/IngressClass
      controller: ingress-nginx
      default: true
      serves: [internal]
` + classLines + `    - name: letsencrypt
      type: cert-manager.io/v1/ClusterIssuer
      default: true
      serves: [internal, public]
      zones: [a.example.com, b.example.com]
`)
}

const requiredPackage = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Package
metadata:
  name: shop.example.org
  version: v1.0.0
spec:
  inputs:
    image: {type: string, required: true}
  components:
    - id: web
      type: webservice@v1
      properties:
        image: "${ inputs.image }"
        port: 8080
`

const widgetPackage = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Package
metadata:
  name: shop.example.org
  version: v1.0.0
spec:
  components:
    - id: raw
      type: manifests@v1
      properties:
        inline: |
          apiVersion: example.test/v1
          kind: Widget
          metadata: {name: one, namespace: default}
`

// Every refusal a user meets first, as the command prints it (go-kure/launcher#2296).
func TestPrintedRefusals(t *testing.T) {
	dir := writeFiles(t, map[string]string{
		"shop/package.yaml":     shopPackage,
		"required/package.yaml": requiredPackage,
		"widget/package.yaml":   widgetPackage,
		"dotted/package.yaml":   strings.Replace(shopPackage, "        port: 8080\n", "        port: 8080\n      traits:\n        - type: secret@v1\n          properties: {name: db.main, keys: [{key: token, env: TOKEN}]}\n", 1),
		"typed/package.yaml":    strings.Replace(shopPackage, `"${ inputs.replicas }"`, "many", 1),
		"zoned.yaml":            zonedProfile(""),
		"hosted.yaml":           zonedProfile("      hostnames: [\"*.a.example.com\", app.b.example.com]\n"),
	})
	shop, zoned := filepath.Join(dir, "shop"), filepath.Join(dir, "zoned.yaml")
	two := writeFiles(t, map[string]string{"a.yaml": shopPackage, "b.yaml": requiredPackage})
	manifest := filepath.Join(dir, "shop", "package.yaml")

	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"host in no zone": {
			args: []string{"build", helloWeb, "--profile", zoned},
			want: `Error: the package does not build

  component hello-web, trait expose
    host "hello.localtest.me" is in no zone of the ClusterIssuer "letsencrypt"
    repair: use a host below. Where the package makes the host with platform.domain, add hostnames to the IngressClass "nginx" in the cluster profile.
    hosts you can use:
      a.example.com, and any name under it
      b.example.com, and any name under it
`,
		},
		"host the class does not accept": {
			args: []string{"build", helloWeb, "--profile", filepath.Join(dir, "hosted.yaml"), "--set", "host=web.example.net"},
			want: `Error: the package does not build

  component hello-web, trait expose
    host "web.example.net" is not one the class "nginx" accepts
    repair: use a host below, or add this one to the hostnames of the IngressClass "nginx" and to the zones of the ClusterIssuer "letsencrypt" in the cluster profile.
    hosts you can use:
      any name under a.example.com
      app.b.example.com
`,
		},
		"no class serves the alias": {
			args: []string{"build", helloWeb, "--profile", zoned, "--set", "exposure=public"},
			want: `Error: the package does not build

  component hello-web, trait expose, property class
    no Gateway or IngressClass class of the Cluster Profile serves "public", and the default does not stand in: the default might be internal, and the application would be unreachable
    repair: ask for "internal", which a class below serves; or, if a class below is reachable from the internet, add "public" to its serves list in the cluster profile.
    classes:
      IngressClass "nginx" (default, serves "internal")
`,
		},
		"API the profile does not serve": {
			args: []string{"build", filepath.Join(dir, "widget")},
			want: `Error: the package does not build

  component shop-raw
    Widget "one" (example.test/Widget) is refused in a package build: the profile does not serve example.test/v1/Widget
    repair: if a controller on the cluster acts on it, add example.test/v1/Widget to apis in the cluster profile.
`,
		},
		"unsupported field in the values": {
			args: []string{"build", shop, "--set", "replica=2"},
			want: `Error: the package does not build

  value from --set replica
    inputs: unsupported field "replica"
    repair: remove it, or use an allowed name.
    allowed:
      image
      replicas
`,
		},
		"required input missing": {
			args: []string{"build", filepath.Join(dir, "required")},
			want: `Error: the input "image" needs a value
  repair: give it with --set image=VALUE, or in a file given with --values.
`,
		},
		"unknown secret": {
			args: []string{"build", shop, "--set", "secrets.db.store=vault"},
			want: `Error: the package does not build

  value from --set secrets.db.store
    "db" is no secret of the package
    repair: remove it: the package has no secret.
`,
		},
		"unknown secret under a name with a dot": {
			args: []string{"build", filepath.Join(dir, "dotted"), "--set", "secrets.db.main.store=vault"},
			want: `Error: the package does not build

  value from --set secrets.db.main.store
    "db" is no secret of the package (--set secrets.db.main.store splits at every dot; for a key that holds a dot, use a values file)
    repair: use one of these names.
    secrets of the package:
      db.main
`,
		},
		"wrong type of a value": {
			args: []string{"build", shop, "--set", "replicas=many"},
			want: `Error: the package does not build

  value from --set replicas
    inputs.replicas wants type integer
    repair: change the value given with --set replicas.
`,
		},
		"wrong type in the package": {
			args: []string{"build", filepath.Join(dir, "typed")},
			want: `Error: the package does not build

  package.yaml, line 15
  component shop-web
    replicas: expected integer, got string
    repair: change the value in package.yaml, line 15.
`,
		},
		"package one level too high": {
			args: []string{"build", dir},
			want: `Error: the package does not build

  package "` + dir + `"
    more than one Package document
    repair: give the directory of one package.
    packages in it:
      ` + filepath.Join(dir, "dotted") + `
      ` + filepath.Join(dir, "required") + `
      ` + shop + `
      ` + filepath.Join(dir, "typed") + `
      ` + filepath.Join(dir, "widget") + `
`,
		},
		"two packages in one directory": {
			args: []string{"build", two},
			want: `Error: the package does not build

  package "` + two + `"
    more than one Package document
    repair: give the directory of one package.
    Package documents:
      a.yaml line 1
      b.yaml line 1
`,
		},
		"file in place of a directory": {
			args: []string{"build", manifest},
			want: `Error: "` + manifest + `" is a file: kurel build takes a package directory
  repair: give the directory that holds the package: ` + shop + `
  An app.yaml, with or without kurel.yaml, is not built any more. A package is a directory with one Package document; "kurel init" writes one.
`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			if got := printed(t, tc.args...); got != tc.want {
				t.Errorf("stderr\n got:\n%s\nwant:\n%s", got, tc.want)
			}
		})
	}
}

const inputsOfMany = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Package
metadata:
  name: shop.example.org
  version: v1.0.0
spec:
  inputs:
    labels: {type: object, additionalPropertiesSchema: {type: string}}
    hosts: {type: array, items: {type: string}, required: true}
  examples:
    plain: {profile: platform.yaml}
  components:
    - id: web
      type: webservice@v1
      properties:
        image: ghcr.io/example/shop:1.0.0
        port: 8080
`

// What a command or a wrapper adds to a refusal is printed too, and a repair
// names only what the reader can do.
func TestPrintedRefusals_Keeps(t *testing.T) {
	dir := writeFiles(t, map[string]string{
		"asking/package.yaml": strings.ReplaceAll(askingPackage, "ASK", "fact('region')"),
		"many/package.yaml":   inputsOfMany,
		"many/platform.yaml":  plainProfile,
		"old/app.yaml":        "{}\n",
		"models/site.yaml":    "{}\n",
		"gated.yaml":          zonedProfile("      hostnames: [app.a.example.com, app.other.test]\n"),
	})
	many, old := filepath.Join(dir, "many"), filepath.Join(dir, "old")

	for name, tc := range map[string]struct {
		args      []string
		want, not []string
	}{
		"the hint of a command": {
			args: []string{"images", filepath.Join(dir, "asking")},
			want: []string{"No --profile was given, so the platform states nothing: give --profile."},
		},
		"the old layout": {
			args: []string{"build", old},
			want: []string{`package "` + old + `"`, `"kurel init" writes one.`},
		},
		"a file whose directory holds no package": {
			args: []string{"build", filepath.Join(dir, "models", "site.yaml")},
			want: []string{"repair: give the directory that holds the Package document, not a file."},
		},
		"a key with a dot given by --set": {
			args: []string{"build", many, "--set", "labels.app.kubernetes.io/name=x"},
			want: []string{"splits at every dot", "values file"},
			not:  []string{"change the value given with"},
		},
		"a required list": {
			args: []string{"build", many},
			want: []string{"repair: give it in a file given with --values."},
			not:  []string{"--set"},
		},
		"a required input of an example": {
			args: []string{"validate", many},
			want: []string{"repair: give it in a values file that this example lists under spec.examples."},
			not:  []string{"--set", "--values"},
		},
		"a host that only one of class and issuer takes": {
			args: []string{"build", helloWeb, "--profile", filepath.Join(dir, "gated.yaml"), "--set", "host=web.example.net"},
			want: []string{"hosts you can use:\n      app.a.example.com\n", `and to the zones of the ClusterIssuer "letsencrypt"`},
			not:  []string{"app.other.test"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			got := printed(t, tc.args...)
			for _, want := range tc.want {
				if !strings.Contains(got, want) {
					t.Errorf("stderr lacks %q:\n%s", want, got)
				}
			}
			for _, not := range tc.not {
				if strings.Contains(got, not) {
					t.Errorf("stderr holds %q:\n%s", not, got)
				}
			}
		})
	}
}

func TestReport(t *testing.T) {
	first := errors.WithHelp(errors.New("first is wrong"), errors.Help{Component: "a", Repair: "fix a."})
	second := errors.WithHelp(errors.New("second is wrong"), errors.Help{Component: "b", Trait: "expose"})
	nested := errors.WithHelp(errors.Errorf("outer: %w", first), errors.Help{Component: "outer", Repair: "do not print."})

	for name, tc := range map[string]struct {
		errs []error
		want string
	}{
		"several errors": {
			errs: []error{first, second},
			want: "Error: the package does not build\n\n  component a\n    first is wrong\n    repair: fix a.\n\n  component b, trait expose\n    second is wrong\n",
		},
		"help at two depths": {
			errs: []error{nested},
			want: "Error: the package does not build\n\n  component a\n    first is wrong\n    repair: fix a.\n",
		},
		"an error of no known shape": {
			errs: []error{errors.Errorf("reading %q: %w", "x", errors.New("no such file"))},
			want: "Error: reading \"x\": no such file\n",
		},
	} {
		t.Run(name, func(t *testing.T) {
			if got := errorReport(tc.errs); got != tc.want {
				t.Errorf("errorReport\n got:\n%s\nwant:\n%s", got, tc.want)
			}
		})
	}
}
