package kurel

import (
	"strings"
	"testing"
)

// The Pooler asks that a field of its template be written, not what it holds, on
// all but its defaulted-zero fields: "" there builds, as before the fields were
// declared.
func TestBuildCommand_PoolerTemplateTakesAnEmptyValue(t *testing.T) {
	app := `apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: shop
  namespace: default
spec:
  components:
    - name: db-pooler
      type: cnpg-pooler
      properties:
        cluster: {name: db}
        pgbouncer: {}
        template:
          spec:
            volumes: [{name: data, image: {reference: "ghcr.io/example/data:v1.0.0", pullPolicy: ""}}]
            containers:
              - name: pgbouncer
                imagePullPolicy: ""
                terminationMessagePolicy: ""
                livenessProbe: {httpGet: {port: 6432, scheme: ""}}
`
	if _, out, err := buildDocs(t, app); err != nil {
		t.Fatalf("must build: %v\n%s", err, out)
	}
}

// A field inside a pod template is held to the published schema by the build,
// with its path named (go-kure/launcher#1946), and a field spelled in another
// case, which the strict decode reads, still builds.
func TestBuildCommand_PodTemplateFieldsAreHeldToTheSchema(t *testing.T) {
	app := func(container string) string {
		return `apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: shop
  namespace: default
spec:
  components:
    - name: api
      type: deployment
      properties:
        selector:
          matchLabels:
            app: api
        template:
          metadata:
            labels:
              app: api
          spec:
            containers:
              - name: api
                image: ghcr.io/example/api:v1.0.0
                ` + container + `
`
	}
	for _, accepted := range []string{
		"ports: [{containerPort: 80, protocol: TCP}]",
		"resources: {limits: {cpu: 1, memory: 1Gi}}",
		"Ports: [{containerPort: 80}]",
	} {
		if _, out, err := buildDocs(t, app(accepted)); err != nil {
			t.Errorf("%s must build: %v\n%s", accepted, err, out)
		}
	}
	for refused, want := range map[string]string{
		"imagePullPolicy: Sometimes":                 "properties.template.spec.containers[0].imagePullPolicy: value Sometimes not in allowed set",
		"ports: [{containerPort: http}]":             "properties.template.spec.containers[0].ports[0].containerPort: expected integer",
		"securityContext: {runAsNonRoot: sometimes}": "properties.template.spec.containers[0].securityContext.runAsNonRoot: expected boolean",
	} {
		_, out, err := buildDocs(t, app(refused))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: error = %v, want it to contain %q\n%s", refused, err, want, out)
		}
	}
}
