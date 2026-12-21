package kurel

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestBuildCommand_WarningsGoToStderr pins where `kurel build` puts a warning
// the library reports: on stderr with the "warning:" prefix, and never in the
// manifest output on stdout. The library tests check the text of the warnings;
// this test checks the command's routing of them.
func TestBuildCommand_WarningsGoToStderr(t *testing.T) {
	const app = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: shop
  namespace: default
spec:
  components:
    - name: raw
      type: manifests
      properties:
        inline: |
          apiVersion: v1
          kind: PersistentVolumeClaim
          metadata:
            name: annotated
            namespace: default
            annotations:
              kustomize.toolkit.fluxcd.io/force: enabled
`
	appPath := filepath.Join(t.TempDir(), "app.yaml")
	if err := os.WriteFile(appPath, []byte(app), 0o644); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, err := runKurelBoth(t, "build", appPath, "--profile", filepath.Join("testdata", "cluster.yaml"))
	if err != nil {
		t.Fatalf("build: %v\nstderr: %s", err, stderr)
	}
	if !strings.Contains(stderr, "warning: PersistentVolumeClaim default/annotated") {
		t.Errorf("stderr carries no force warning:\n%s", stderr)
	}
	if stdout == "" || strings.Contains(stdout, "warning:") {
		t.Errorf("stdout is empty or carries a warning:\n%s", stdout)
	}
}
