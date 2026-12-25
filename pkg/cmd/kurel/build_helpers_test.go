package kurel

import (
	"bytes"
	"testing"
)

// emptyProfilePath is a ClusterProfile with no capability binding.
const emptyProfilePath = "testdata/empty-profile.yaml"

// runKurel runs the kurel command with args and returns its stdout and the
// command error.
func runKurel(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cmd := NewKurelCommand()
	var stdout, stderr bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return stdout.String(), err
}

// storeProfileYAML is a Cluster Profile with one secret store.
const storeProfileYAML = `apiVersion: launcher.gokure.dev/v1alpha1
kind: ClusterProfile
metadata:
  name: test-cluster
spec:
  classes:
    - {name: vault, type: external-secrets.io/v1/ClusterSecretStore, default: true}
`

// collisionAppYAML is an application "shop"; %s is the application namespace
// and %s the components.
const collisionAppYAML = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: shop
  namespace: %s
spec:
  components:
%s`

// doubledConfigMapComponent is one component with two configmap traits
// "settings": both make the ConfigMap web-settings.
const doubledConfigMapComponent = `    - name: web
      type: webservice
      properties:
        image: ghcr.io/example/web:v1.0.0
      traits:
        - type: configmap
          properties:
            name: settings
            data:
              KEY: a
        - type: configmap
          properties:
            name: settings
            data:
              KEY: b
`
