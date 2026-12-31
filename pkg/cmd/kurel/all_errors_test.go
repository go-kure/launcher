package kurel

import (
	"path/filepath"
	"strings"
	"testing"
)

const moreLine = "More may show up after you repair these.\n"

// threeServices is three web services with a mistake each, the last one of them
// in a value that is refused before the other two are.
const threeServices = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Package
metadata:
  name: three.example.org
  version: v1.0.0
spec:
  components:
    - id: a
      type: webservice@v1
      properties: {image: "ghcr.io/example/app:1.0.0", port: 8080}
      traits:
        - type: pvc@v1
          properties: {name: data, size: 1Gi, mountPath: /data, class: nosuch}
        - type: expose@v1
          properties: {hostnames: [a.other.net]}
    - id: b
      type: webservice@v1
      properties: {image: "ghcr.io/example/app:1.0.0", port: 8080}
      traits:
        - type: expose@v1
          properties: {hostnames: [b.other.net]}
    - id: c
      type: webservice@v1
      properties: {image: "ghcr.io/example/app:1.0.0", port: eighty}
`

// requireInOrder checks that got holds each of want, one after the other.
func requireInOrder(t *testing.T, got string, want ...string) {
	t.Helper()
	rest := got
	for _, w := range want {
		_, after, ok := strings.Cut(rest, w)
		if !ok {
			t.Fatalf("%q is missing, or out of order, in:\n%s", w, got)
		}
		rest = after
	}
}

// One run names the mistake of every component, in the order of the file.
func TestAllErrors_EveryComponent(t *testing.T) {
	dir := writeFiles(t, map[string]string{"package.yaml": threeServices})
	got := printed(t, "build", dir, "--profile", referencePaths+"prod.yaml")
	requireInOrder(t, got,
		"Error: the package does not build\n",
		"component three-a", "unknown class alias",
		"component three-b", "b.other.net",
		"line 24", "port",
		moreLine,
	)
}

// One mistake prints as it did: no last line.
func TestAllErrors_OneMistakeHasNoLastLine(t *testing.T) {
	dir := writeFiles(t, map[string]string{"package.yaml": strings.Replace(shopPackage, "port: 8080", "port: eighty", 1)})
	got := printed(t, "build", dir, "--profile", writeProfile(t))
	if strings.Contains(got, moreLine) {
		t.Errorf("one mistake is printed as several:\n%s", got)
	}
}

// A run that ends on a mistake it does not name says that more may show up, also
// with one mistake listed.
func TestAllErrors_OneListedMistakeSaysMore(t *testing.T) {
	const pkg = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Package
metadata:
  name: two.example.org
  version: v1.0.0
spec:
  components:
    - id: a
      type: webservice@v1
      properties: {image: "ghcr.io/example/app:1.0.0", port: eighty}
    - id: b
      type: webservice@v1
      properties: {image: "ghcr.io/example/app:1.0.0", port: 8080}
      traits:
        - type: nosuch@v1
`
	dir := writeFiles(t, map[string]string{"package.yaml": pkg})
	got := printed(t, "build", dir, "--profile", writeProfile(t))
	requireInOrder(t, got, "port", "nosuch", moreLine)
}

// Every wrong value of a values file is in one report.
func TestAllErrors_EveryValue(t *testing.T) {
	dir := writeFiles(t, map[string]string{
		"package.yaml": shopPackage,
		"values.yaml":  "replicas: many\nimage: 1\n",
	})
	got := printed(t, "build", dir, "--profile", writeProfile(t), "--values", filepath.Join(dir, "values.yaml"))
	requireInOrder(t, got, "inputs.image", "inputs.replicas", moreLine)
}

// validate says for each missing input how this command is given it, and ends
// the list of an example with the line too.
func TestAllErrors_ValidateRepairsEachMissingInput(t *testing.T) {
	dir := writeFiles(t, map[string]string{
		"package.yaml": strings.Replace(shopPackage,
			"    replicas: {type: integer, default: 1}\n",
			"    replicas: {type: integer, required: true}\n    zone: {type: string, required: true}\n", 1) +
			"  examples:\n    laptop:\n      profile: profile.yaml\n",
		"profile.yaml": plainProfile,
	})
	_, stderr, err := run(t, "validate", dir)
	requireError(t, err, "1 of 1 examples failed")
	if n := strings.Count(stderr, "values file that this example lists"); n != 2 {
		t.Errorf("the repair of this command is said %d times, want 2:\n%s", n, stderr)
	}
	requireHolds(t, stderr, moreLine)
}

// writeProfile is the path of a plain ClusterProfile file.
func writeProfile(t *testing.T) string {
	t.Helper()
	return filepath.Join(writeFiles(t, map[string]string{"profile.yaml": plainProfile}), "profile.yaml")
}
