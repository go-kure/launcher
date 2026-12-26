package kurel_test

import (
	"fmt"
	"strings"
	"testing"
)

const testAppYAML = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: my-app
  namespace: default
spec:
  components:
    - name: frontend
      type: webservice
      properties:
        image: ghcr.io/example/frontend:v1.0.0
        port: 8080
      traits:
        - type: expose
          properties:
            rules:
              - host: frontend.example.com
                paths:
                  - path: /
`

// storeProfileYAML is a Cluster Profile with one secret store.
const storeProfileYAML = `apiVersion: launcher.gokure.dev/v1alpha1
kind: ClusterProfile
metadata:
  name: test-cluster
spec:
  classes:
    - {name: vault, type: external-secrets.io/v1/ClusterSecretStore, default: true}
`

// A profile field that launcher no longer reads is refused, not skipped.
func TestDocumentBuild_StaleProfileField_Rejected(t *testing.T) {
	const staleGitopsProfile = `apiVersion: launcher.gokure.dev/v1alpha1
kind: ClusterProfile
metadata:
  name: stale-cluster
spec:
  gitops:
    url: https://git.example.com
  classes:
    - {name: nginx, type: networking.k8s.io/v1/IngressClass, default: true, serves: [public]}
`
	dir := t.TempDir()
	app := writeTempFile(t, dir, "app.yaml", testAppYAML)
	_, err := runDocument(t, "build", app, "--profile", writeTempFile(t, dir, "cluster.yaml", staleGitopsProfile))
	requireRefused(t, err, "gitops")
}

// collisionAppYAML is an application "shop"; %s is the components.
const collisionAppYAML = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: shop
  namespace: shop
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

// An application in which two producers generate one object is refused, naming
// both (go-kure/launcher#646): two configmap traits named alike, and the issue's
// case, a configmap trait and a manifests component that renders the same
// ConfigMap. Where both owners claim the name (a trait's and a kind
// component's, since go-kure/launcher#787) the transform refuses it as a name
// collision; a manifests component's object is caught by the in-document check.
func TestDocumentBuild_RefusesInDocumentObjectCollision(t *testing.T) {
	traitAndComponent := `    - name: web
      type: webservice
      properties:
        image: ghcr.io/example/web:v1.0.0
        port: 8080
      traits:
        - type: configmap
          properties:
            name: shared
    - name: extra
      type: manifests
      properties:
        inline: |
          apiVersion: v1
          kind: ConfigMap
          metadata:
            name: web-shared
            namespace: shop
`
	// A persistentvolumeclaim component and a pvc trait emitting one claim
	// (go-kure/launcher#702).
	claimComponentAndTrait := `    - name: web-shared
      type: persistentvolumeclaim
      properties:
        size: 1Gi
    - name: web
      type: webservice
      properties:
        image: ghcr.io/example/web:v1.0.0
      traits:
        - type: pvc
          properties:
            name: shared
            size: 5Gi
`
	// A secret component and a secret trait emitting one Secret
	// (go-kure/launcher#790).
	secretComponentAndTrait := `    - name: shop-shared
      type: secret
      properties:
        stringData:
          k: v
    - name: web
      type: webservice
      properties:
        image: ghcr.io/example/web:v1.0.0
      traits:
        - type: secret
          properties:
            name: shared
            keys: [{key: k}]
`
	// The same two with the trait's owner listed first.
	secretTraitAndComponent := `    - name: web
      type: webservice
      properties:
        image: ghcr.io/example/web:v1.0.0
      traits:
        - type: secret
          properties:
            name: shared
            keys: [{key: k}]
    - name: shop-shared
      type: secret
      properties:
        stringData:
          k: v
`
	tests := []struct {
		name       string
		components string
		want       string
	}{
		// A name a trait claims (go-kure/launcher#787) is refused in the transform,
		// whichever of the two owners comes first: the component's claim is made
		// before any trait runs.
		{"secret component and secret trait", secretComponentAndTrait,
			`component "web" trait "secret": name collision: Secret "shop/shop-shared" is named by component "shop-shared" (role "object", its default)`},
		{"secret trait and secret component", secretTraitAndComponent,
			`component "web" trait "secret": name collision: Secret "shop/shop-shared" is named by component "shop-shared" (role "object", its default)`},
		{"trait and trait", doubledConfigMapComponent,
			`component "web" trait "configmap": name collision: ConfigMap "shop/web-settings" is named by component "web" traits[0] "configmap" (its own object, set by name) and by component "web" traits[1] "configmap" (its own object, set by name); give one of them another name`},
		{"trait and component", traitAndComponent,
			`application "shop": generated-object collision: ConfigMap "shop/web-shared" is generated by both sub-application "web-shared" of component "web" and component "extra"; rename one so that each object has one producer`},
		{"claim component and pvc trait", claimComponentAndTrait,
			`component "web" trait "pvc": name collision: PersistentVolumeClaim "shop/web-shared" is named by component "web-shared" (role "object", its default) and by component "web" traits[0] "pvc" (its own object, set by name); give one of them another name`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app := writeTempFile(t, t.TempDir(), "app.yaml", fmt.Sprintf(collisionAppYAML, tt.components))
			// A secret trait claims its Secret only where a store fills it.
			profile := emptyProfilePath
			if strings.Contains(tt.name, "secret trait") {
				profile = writeTempFile(t, t.TempDir(), "store.yaml", storeProfileYAML)
			}
			stdout, err := runDocument(t, "build", app, "--profile", profile)
			requireRefused(t, err, tt.want)
			if stdout != "" {
				t.Errorf("manifests of a refused build:\n%s", stdout)
			}
		})
	}
}
