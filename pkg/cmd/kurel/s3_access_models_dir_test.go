package kurel

import (
	"testing"
)

// These tests of the shipped s3-access model build a package directory: one with a models/
// directory of its own, or an example directory. This package reads a package directory, so
// they stay here.

// TestS3AccessShippedIdentityIsRefused: an application's model of the shipped identity is
// refused, naming both files, and a model of another version is another type.
func TestS3AccessShippedIdentityIsRefused(t *testing.T) {
	model := func(version string) string {
		return `apiVersion: launcher.gokure.dev/v1alpha1
kind: Model
metadata:
  name: s3-access.launcher.gokure.dev
  version: ` + version + `
spec:
  celEnv: "1"
  outputs: {}
  components:
    - id: cm
      type: configmap@v1
      properties:
        data: {k: v}
`
	}
	dir := modelPackage(t, modelApp(s3Type, "{}"), map[string]string{"models/mine.yaml": model("v1")})
	_, err := buildModelPackage(t, dir)
	requireRefused(t, err, "mine.yaml", "shipped", "s3-access.launcher.gokure.dev@v1.0.0", "model s3-access.yaml")

	dir = modelPackage(t, modelApp("s3-access.launcher.gokure.dev@v2", "{}"), map[string]string{"models/mine.yaml": model("v2")})
	out, err := buildModelPackage(t, dir)
	requireBuilt(t, out, err, "kind: ConfigMap")
}

// TestS3AccessExample builds the example application: the external-secret route.
func TestS3AccessExample(t *testing.T) {
	out, err := runKurel(t, "build", "../../../examples/s3-access",
		"--profile", "../../../examples/cluster-profiles/minimal.yaml")
	requireBuilt(t, out, err, "kind: ConfigMap", "kind: ExternalSecret")
}

// s3Type is the shipped s3-access model at its first version.
const s3Type = "s3-access.launcher.gokure.dev@v1"
