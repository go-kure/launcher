package kurel

import (
	"strings"
	"testing"
)

// The images of the notes example: the one its input gives and the one the type
// of its database chooses, with no flag.
func TestImages_Example(t *testing.T) {
	stdout, stderr, err := run(t, "images", notesPackage)
	if err != nil {
		t.Fatalf("images: %v\n%s", err, stderr)
	}
	want := "ghcr.io/cloudnative-pg/postgresql:17\nghcr.io/example/notes:3.2.0\n"
	if stdout != want {
		t.Errorf("stdout = %q, want %q", stdout, want)
	}
	if stderr != "" {
		t.Errorf("stderr = %q", stderr)
	}
}

// -o yaml gives the parts of each reference and where it comes from.
func TestImages_Yaml(t *testing.T) {
	want := `- reference: ghcr.io/cloudnative-pg/postgresql:17
  registry: ghcr.io
  repository: cloudnative-pg/postgresql
  tag: "17"
  models:
    - type: postgresql@v1
      component: db
- reference: ghcr.io/example/notes:3.2.0
  registry: ghcr.io
  repository: example/notes
  tag: 3.2.0
  inputs:
    - image
`
	for _, flag := range []string{"-o", "--output"} {
		stdout, _, err := run(t, "images", notesPackage, flag, "yaml")
		if err != nil {
			t.Fatalf("images %s: %v", flag, err)
		}
		if stdout != want {
			t.Errorf("stdout = %q, want %q", stdout, want)
		}
	}
}

// The values are applied: the files in order, then --set.
func TestImages_Values(t *testing.T) {
	dir := writeFiles(t, map[string]string{"package.yaml": shopPackage, "values.yaml": "image: ghcr.io/example/web:v2\n"})

	stdout, _, err := run(t, "images", dir, "--values", dir+"/values.yaml")
	if err != nil {
		t.Fatalf("images: %v", err)
	}
	// The input of this package is a string, so only a component writes the
	// image, and that is not listed.
	if stdout != "" {
		t.Errorf("stdout = %q, want nothing", stdout)
	}
	stdout, _, err = run(t, "images", dir, "-o", "yaml")
	if err != nil {
		t.Fatalf("images -o yaml: %v", err)
	}
	if stdout != "[]\n" {
		t.Errorf("stdout = %q, want an empty list", stdout)
	}

	stdout, _, err = run(t, "images", notesPackage, "--set", "image.tag=9.9.9")
	if err != nil {
		t.Fatalf("images --set: %v", err)
	}
	requireHolds(t, stdout, "ghcr.io/example/notes:9.9.9\n")
}

const askingPackage = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Package
metadata:
  name: shop.example.org
  version: v1.0.0
spec:
  components:
    - id: web
      type: webservice@v1
      properties:
        image: ghcr.io/example/web:v1
        port: 8080
        env:
          - name: ASKED
            value: "${ platform.ASK }"
`

// A package that asks the platform for something it gives no default for needs
// --profile, and the refusal says so.
func TestImages_AsksThePlatform(t *testing.T) {
	for _, ask := range []string{"fact('region')", "domain('public')"} {
		t.Run(ask, func(t *testing.T) {
			dir := writeFiles(t, map[string]string{"package.yaml": strings.ReplaceAll(askingPackage, "ASK", ask)})
			// Outside the package: a package holds a profile only as an example's.
			profile := writeFiles(t, map[string]string{"profile.yaml": plainProfile}) + "/profile.yaml"

			stdout, _, err := run(t, "images", dir)
			requireError(t, err, "the platform file has no", "--profile")
			if stdout != "" {
				t.Errorf("stdout = %q", stdout)
			}

			// With a file, a refusal is about that file and names no flag.
			_, _, err = run(t, "images", dir, "--profile", profile)
			requireError(t, err, "the platform file has no")
			if strings.Contains(err.Error(), "--profile") {
				t.Errorf("error names --profile: %v", err)
			}
		})
	}
}

func TestImages_Refuses(t *testing.T) {
	old := writeFiles(t, map[string]string{"app.yaml": "kind: Application\n"})

	cases := []struct {
		name string
		args []string
		want []string
	}{
		{"no package", nil, []string{"accepts 1 arg"}},
		{"other output", []string{notesPackage, "-o", "json"}, []string{`"json"`, "yaml"}},
		{"unknown value", []string{notesPackage, "--set", "nothing=1"}, []string{"nothing"}},
		{"values file that is not there", []string{notesPackage, "--values", "no-such.yaml"}, []string{"reading values file"}},
		{"profile that is not there", []string{notesPackage, "--profile", "no-such.yaml"}, []string{"reading profile file"}},
		{"app.yaml", []string{old}, []string{"no Package document", "kurel init"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			stdout, _, err := run(t, append([]string{"images"}, c.args...)...)
			requireError(t, err, c.want...)
			if strings.Contains(err.Error(), "give --profile") {
				t.Errorf("error asks for --profile: %v", err)
			}
			if stdout != "" {
				t.Errorf("stdout = %q", stdout)
			}
		})
	}
}
