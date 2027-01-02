package kurel

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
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

  package.yaml, line 71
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

  package.yaml, line 71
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

// buildRefused is a package of the components entries.
func buildRefused(entries string) string {
	return "apiVersion: launcher.gokure.dev/v1alpha1\nkind: Package\nmetadata: {name: shop.example.org, version: v1.0.0}\nspec:\n  components:\n" + entries
}

const helmEntry = `    - id: cm
      type: helm@v1
      properties:
        delivery: template
        chart: demo
        version: 1.0.0
        source: {url: "https://charts.example.test"}
`

// siteModel is a model that writes a trait a package build refuses.
const siteModel = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Model
metadata: {name: site.example.test, version: v1}
spec:
  outputs: {}
  components:
    - id: main
      type: webservice@v1
      properties: {image: "nginx:1.27", port: 80}
      traits:
        - type: httproute@v1
          properties: {parentRefs: [{name: shared, namespace: infra}], rules: [{}]}
`

// What a package build refuses of a component or of a trait names its place in
// package.yaml and what is written there (go-kure/launcher#2131).
func TestPrintedRefusals_PackageBuild(t *testing.T) {
	const parentRefs = " is refused in a package build: parentRefs names a Gateway of one cluster: write `class`, or nothing for the Cluster Profile's default Gateway class\n"
	const repair = `    repair: render the chart yourself and put its objects in a manifests component (inline)
`
	const chart = `    component "cm": type "helm@v1" is refused in a package build: kurel renders no Helm chart
` + repair
	const more = `
  More may show up after you repair these.
`
	for name, tc := range map[string]struct {
		entries, want string
	}{
		"a helm component beside another mistake": {
			entries: helmEntry + "    - id: extra\n      type: manifests@v1\n      properties:\n        inline: \"just text\"\n",
			want: `
  package.yaml, line 7
` + chart + `
  component shop-extra
    manifests component "shop-extra": manifest source: parse manifests: document 1: parse error in Kubernetes object: failed to decode object: the apiVersion and kind cannot be read: the document is no mapping, or one of them is no string
` + more,
		},
		"two refused components and another mistake": {
			entries: helmEntry + strings.NewReplacer("id: cm", "id: other", "delivery: template", "delivery: flux").Replace(helmEntry) +
				"    - id: extra\n      type: manifests@v1\n      properties:\n        inline: \"just text\"\n",
			want: `
  package.yaml, line 7
` + chart + `
  package.yaml, line 14
    component "other": type "helm@v1" is refused in a package build: a package holds no object of Flux's Helm API
` + repair + `
  component shop-extra
    manifests component "shop-extra": manifest source: parse manifests: document 1: parse error in Kubernetes object: failed to decode object: the apiVersion and kind cannot be read: the document is no mapping, or one of them is no string
` + more,
		},
		"the second of two traits of one type": {
			entries: "    - id: web\n      type: webservice@v1\n      properties: {image: \"nginx:1.27\", port: 80}\n      traits:\n" +
				"        - type: httproute@v1\n          properties: {rules: [{}]}\n" +
				"        - type: httproute@v1\n          properties: {parentRefs: [{name: shared, namespace: infra}], rules: [{}]}\n",
			want: `
  package.yaml, line 12
    component "web": trait "httproute@v1"` + parentRefs + more,
		},
		"two traits of one type refused alike": {
			entries: "    - id: web\n      type: webservice@v1\n      properties: {image: \"nginx:1.27\", port: 80}\n      traits:\n" +
				strings.Repeat("        - type: httproute@v1\n          properties: {parentRefs: [{name: shared, namespace: infra}], rules: [{}]}\n", 2),
			want: `
  package.yaml, line 10
    component "web": trait "httproute@v1"` + parentRefs + `
  package.yaml, line 12
    component "web": trait "httproute@v1"` + parentRefs + more,
		},
		"a trait a model writes": {
			entries: "    - id: web\n      type: site.example.test@v1\n      properties: {}\n",
			want: `
  package.yaml, line 7
    component "web" (type "site.example.test@v1"): trait "httproute"` + parentRefs + more,
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := writeFiles(t, map[string]string{"shop/package.yaml": buildRefused(tc.entries), "shop/models/site.yaml": siteModel})
			want := "Error: the package does not build\n" + tc.want
			if got := printed(t, "build", filepath.Join(dir, "shop")); got != want {
				t.Errorf("stderr\n got:\n%s\nwant:\n%s", got, want)
			}
		})
	}
}

// A written trait refused in the one built from it is printed under both types,
// with its line in package.yaml.
func TestPrintedRefusals_ALoweredTrait(t *testing.T) {
	dir := writeFiles(t, map[string]string{"shop/package.yaml": buildRefused("    - id: web\n      type: webservice@v1\n" +
		"      properties: {image: \"nginx:1.27\", port: 80}\n      traits:\n        - type: expose@v1\n" +
		"          properties: {class: public, hostnames: [a.example.org], annotations: {cert-manager.io/issuer: mine}}\n")})
	got := printed(t, "build", filepath.Join(dir, "shop"),
		"--profile", "../../../examples/cluster-profiles/nginx-certmanager-vault.yaml")
	for _, want := range []string{"package.yaml, line ", "component shop-web, trait expose (built as ingress)\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("stderr lacks %q:\n%s", want, got)
		}
	}
}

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

// A repair works when the reader does what it says.
func TestPrintedRepairs_Work(t *testing.T) {
	hosted := zonedProfile("      hostnames: [\"*.a.example.com\", app.b.example.com]\n")
	wider := zonedProfile("      hostnames: [\"*.a.example.com\", app.b.example.com, \"*.c.example.com\"]\n")
	wider = strings.Replace(wider, "zones: [a.example.com, b.example.com]", "zones: [a.example.com, b.example.com, c.example.com]", 1)
	dir := writeFiles(t, map[string]string{
		"hosted.yaml":               hosted,
		"wider.yaml":                wider,
		"blocked/package.yaml/keep": "",
		"blocked/site.yaml":         "{}\n",
	})
	build := func(profile string, set ...string) []string {
		args := []string{"build", helloWeb, "--profile", filepath.Join(dir, profile)}
		for _, s := range set {
			args = append(args, "--set", s)
		}
		return args
	}

	for name, tc := range map[string]struct {
		refused  []string
		repair   string
		repaired []string
	}{
		"a wildcard host in no zone": {
			refused:  build("hosted.yaml", "host=*.c.example.com"),
			repair:   `add this one to the hostnames of the IngressClass "nginx" and "c.example.com" to the zones of the ClusterIssuer "letsencrypt"`,
			repaired: build("wider.yaml", "host=*.c.example.com"),
		},
		"a key below a number": {
			refused:  build("hosted.yaml", "host=app.b.example.com", "replicas.extra=2"),
			repair:   "leave out --set replicas.extra, as replicas takes no key below it, and give replicas with --set replicas=VALUE, or in a file given with --values.",
			repaired: build("hosted.yaml", "host=app.b.example.com", "replicas=2"),
		},
	} {
		t.Run(name, func(t *testing.T) {
			if got := printed(t, tc.refused...); !strings.Contains(got, "repair: "+tc.repair) && !strings.Contains(got, ", or "+tc.repair) {
				t.Errorf("stderr lacks the repair %q:\n%s", tc.repair, got)
			}
			if _, stderr, err := run(t, tc.repaired...); err != nil {
				t.Errorf("the repaired build fails: %v\n%s", err, stderr)
			}
		})
	}

	// A directory of that name is no Package document.
	got := printed(t, "build", filepath.Join(dir, "blocked", "site.yaml"))
	if want := "repair: give the directory that holds the Package document, not a file."; !strings.Contains(got, want) {
		t.Errorf("stderr lacks %q:\n%s", want, got)
	}
}

// Where no declared key may be written, no list of them is printed.
func TestRefusal_NoWritableKey(t *testing.T) {
	shape := map[string]oam.PropertySchema{"o": {
		Type:       oam.PropertyTypeObject,
		Properties: map[string]oam.PropertySchema{"locked": {Type: oam.PropertyTypeString, PlatformReserved: true}},
	}}
	given := map[string]any{"o": map[string]any{"extra": "x"}}
	_, err := oam.ValidateInputValues(shape, nil, given)
	var property *oam.PropertyError
	if !errors.As(err, &property) {
		t.Fatalf("no property refusal: %v", err)
	}
	got := refusal{message: property.Error()}
	got.repairProperty(property)
	if strings.Contains(got.message, "locked") || len(got.items) != 0 || got.repair != "remove it." {
		t.Errorf("refusal = %+v", got)
	}
	// The repair works.
	delete(given["o"].(map[string]any), "extra")
	if _, err := oam.ValidateInputValues(shape, nil, given); err != nil {
		t.Errorf("without the field: %v", err)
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
