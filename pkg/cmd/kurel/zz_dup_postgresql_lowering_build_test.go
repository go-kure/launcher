package kurel

import (
	"testing"

	"github.com/go-kure/kure/pkg/stack"
)

// postgresqlBundles transforms app with kurel's builtin transformer and
// returns the leaf bundles of its cluster, by name.
func postgresqlBundles(t *testing.T, app string) map[string]*stack.Bundle {
	t.Helper()
	cluster, _, err := transformWithBuiltins(t, app)
	if err != nil {
		t.Fatalf("transforming: %v", err)
	}
	return leafBundles(cluster.Node)
}

// postgresqlMembersApp is a postgresql component emitting every member kind:
// the Cluster, the ObjectStore under its name, the Pooler, a Database, a
// Database named like the Pooler and a ScheduledBackup, followed by traitsYAML (indented for the
// component's traits list) and policiesYAML (for spec.policies, or empty).
func postgresqlMembersApp(traitsYAML, policiesYAML string) string {
	return `apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: shop
  namespace: shop
spec:
  components:
    - name: db
      type: postgresql
      properties:
        pooler:
          enabled: true
        backup:
          objectStore:
            destinationPath: s3://bucket/db/
            s3Credentials:
              inheritFromIAMRole: true
          schedules:
            - name: nightly
              schedule: "0 0 3 * * *"
        databases:
          - name: orders
            owner: app
          - name: pooler
            owner: app
      traits:
` + traitsYAML + `    - name: api
      type: webservice
      properties:
        image: ghcr.io/example/api:v1.0.0
        port: 9090
` + policiesYAML
}

const postgresqlOrderPolicy = `  policies:
    - name: order
      type: dependency
      properties:
        rules:
          - component: api
            dependsOn: [db]
`

const postgresqlPlacementPolicy = `    - name: where
      type: placement
      properties:
        component: db
        tier: apps
`
