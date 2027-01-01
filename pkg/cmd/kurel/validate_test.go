package kurel

import (
	"path/filepath"
	"strings"
	"testing"
)

// shopWithExamples is shopPackage with the examples "broken", whose values the
// package refuses, and "laptop".
func shopWithExamples(t *testing.T) string {
	t.Helper()
	return writeFiles(t, map[string]string{
		"package.yaml": shopPackage + `  examples:
    broken:
      values: [examples/broken.yaml]
      profile: examples/profile.yaml
    laptop:
      profile: examples/profile.yaml
`,
		"examples/broken.yaml":  "replicas: many\n",
		"examples/profile.yaml": plainProfile,
	})
}

// Every example is built, also after one failed, and no manifests are written.
func TestValidate_ReportsEveryExample(t *testing.T) {
	stdout, stderr, err := run(t, "validate", shopWithExamples(t))
	requireError(t, err, "1 of 2 examples failed")
	if stdout != "" {
		t.Errorf("stdout = %q, want nothing", stdout)
	}
	requireHolds(t, stderr, "example broken: failed\n", "replicas", "example laptop: ok, ")
	if strings.Index(stderr, "example broken") > strings.Index(stderr, "example laptop") {
		t.Errorf("the examples are out of name order:\n%s", stderr)
	}
}

func TestValidate_ExamplePackage(t *testing.T) {
	for _, tc := range []struct{ name, dir, built string }{
		{"hello-web", helloWeb, "example laptop: ok, 5 objects\n"},
		{"hello-web production", helloWeb, "example production: ok, "},
		{"notes", notesPackage, "example laptop: ok, 6 objects\n"},
		{"notes production", notesPackage, "example production: ok, "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stdout, stderr, err := run(t, "validate", tc.dir)
			if err != nil {
				t.Fatalf("validate: %v\n%s", err, stderr)
			}
			if stdout != "" {
				t.Errorf("stdout = %q, want nothing", stdout)
			}
			requireHolds(t, stderr, tc.built, "  warning: ")
			if strings.Contains(stderr, "error: ") {
				t.Errorf("stderr holds an error:\n%s", stderr)
			}
		})
	}
}

func TestValidate_NoExamples(t *testing.T) {
	dir := writeFiles(t, map[string]string{"package.yaml": shopPackage})

	_, stderr, err := run(t, "validate", dir)
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	requireHolds(t, stderr, "no examples in spec.examples: the package loads, nothing was built")
}

// An example is built under its own platform file, with what that file allows of
// spec.policy: the same package is refused under one that allows nothing.
func TestValidate_ExampleProfilePolicy(t *testing.T) {
	dir := writeFiles(t, map[string]string{
		"package.yaml": strings.Replace(shopPackage, "        port: 8080\n", "        port: 8080\n        hostNetwork: true\n", 1) +
			"  examples:\n    nodes:\n      profile: nodes.yaml\n",
		"nodes.yaml": strings.Replace(plainProfile, "spec: {}", "spec:\n  policy: {allowHostNetwork: true}", 1),
	})
	_, stderr, err := run(t, "validate", dir)
	if err != nil {
		t.Fatalf("validate: %v\n%s", err, stderr)
	}
	requireHolds(t, stderr, "example nodes: ok, ")

	other := writeFiles(t, map[string]string{"profile.yaml": plainProfile})
	_, stderr, err = run(t, "validate", dir, "--profile", filepath.Join(other, "profile.yaml"))
	requireError(t, err, "the build failed")
	requireHolds(t, stderr, "spec.policy.allowHostNetwork: true")
}

// With --values or --profile there is one build with those, whatever the
// examples are.
func TestValidate_GivenFiles(t *testing.T) {
	dir := shopWithExamples(t)
	other := writeFiles(t, map[string]string{"profile.yaml": plainProfile, "bad.yaml": "replicas: many\n"})

	stdout, stderr, err := run(t, "validate", dir, "--profile", filepath.Join(other, "profile.yaml"))
	if err != nil {
		t.Fatalf("validate: %v\n%s", err, stderr)
	}
	if stdout != "" {
		t.Errorf("stdout = %q, want nothing", stdout)
	}
	requireHolds(t, stderr, "build: ok, ")
	if strings.Contains(stderr, "example ") {
		t.Errorf("an example was built:\n%s", stderr)
	}

	_, stderr, err = run(t, "validate", dir, "--values", filepath.Join(other, "bad.yaml"))
	requireError(t, err, "the build failed")
	requireHolds(t, stderr, "build: failed\n", "replicas")
}

// A package that does not load fails before any example.
func TestValidate_LoadError(t *testing.T) {
	dir := writeFiles(t, map[string]string{"package.yaml": shopPackage + "  nonsense: true\n"})

	_, stderr, err := run(t, "validate", dir)
	requireError(t, err, "nonsense")
	if strings.Contains(stderr, "example") {
		t.Errorf("stderr speaks of examples:\n%s", stderr)
	}
}

// The example packages of the repository build.
func TestValidate_RepositoryExamples(t *testing.T) {
	for _, name := range []string{
		"custom-component", "custom-model", "custom-trait", "mailer", "redis-trait", "report",
	} {
		t.Run(name, func(t *testing.T) {
			_, stderr, err := run(t, "validate", "../../../examples/"+name)
			if err != nil {
				t.Fatalf("validate: %v\n%s", err, stderr)
			}
			requireHolds(t, stderr, ": ok, ")
			requireNoFindings(t, stderr)
		})
	}
}

// The portal example builds in all three of its examples. Its profiles draw
// warnings, so it is not among the packages above.
func TestValidate_PortalExample(t *testing.T) {
	_, stderr, err := run(t, "validate", "../../../examples/portal")
	if err != nil {
		t.Fatalf("validate: %v\n%s", err, stderr)
	}
	for _, name := range []string{"internal", "issuer", "own-certificate"} {
		requireHolds(t, stderr, "example "+name+": ok, ")
	}
}

func requireNoFindings(t *testing.T, stderr string) {
	t.Helper()
	if strings.Contains(stderr, "warning: ") || strings.Contains(stderr, "error: ") {
		t.Errorf("stderr holds a finding:\n%s", stderr)
	}
}

// The findings are printed before the builds, an error among them stops none,
// and the command exits with 1.
func TestValidate_Findings(t *testing.T) {
	dir := writeFiles(t, map[string]string{
		"package.yaml": strings.Replace(shopPackage, "    - id: web\n", "    - id: web\n      name: web\n", 1) +
			"  examples:\n    laptop:\n      profile: profile.yaml\n",
		"profile.yaml": plainProfile,
		"stray.yaml":   "a: 1\n",
	})

	stdout, stderr, err := run(t, "validate", dir)
	requireError(t, err, "errors in the package: 1")
	if stdout != "" {
		t.Errorf("stdout = %q, want nothing", stdout)
	}
	requireHolds(t, stderr,
		"error: stray.yaml: is neither a package document nor named by one\n",
		"warning: spec.components[0].name: the name does not hold self.name, so two installs in one namespace ask for the same name\n",
		"warning: spec.components[0].properties.image: the image is not read from an input of type image, so `kurel images` and update bots do not see it\n",
		"example laptop: ok, ")
	if strings.Index(stderr, "error: stray.yaml") > strings.Index(stderr, "example laptop") {
		t.Errorf("the findings come after the builds:\n%s", stderr)
	}
}

// CEL types a conditional with a null and an optional branch as null, so only a
// build with the input set would meet the optional value. validate refuses it
// with no value set and no example.
func TestValidate_NullBesideAnOptionalValue(t *testing.T) {
	dir := writeFiles(t, map[string]string{"package.yaml": shopPackage +
		"    - id: extra\n      type: webservice@v1\n      properties:\n" +
		"        image: nginx:1.27\n        port: \"${ true ? null : optional.of(8080) }\"\n"})

	_, _, err := run(t, "validate", dir)
	requireError(t, err, "one branch of a condition gives null and the other an optional value")
}

// A package with no examples is checked too.
func TestValidate_FindingsWithoutExamples(t *testing.T) {
	dir := writeFiles(t, map[string]string{"package.yaml": shopPackage, "stray.json": "{}\n"})

	_, stderr, err := run(t, "validate", dir)
	requireError(t, err, "errors in the package: 1")
	requireHolds(t, stderr, "error: stray.json: ", "nothing was built")
}
