package kurel

import (
	"fmt"
	"testing"

	"github.com/go-kure/kure/pkg/stack"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/netpol"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

const (
	poolerKindName      = "Pooler.postgresql.cnpg.io"
	databaseKindName    = "Database.postgresql.cnpg.io"
	clusterKindName     = "Cluster.postgresql.cnpg.io"
	objectStoreKindName = "ObjectStore.barmancloud.cnpg.io"
	scheduledBackupKind = "ScheduledBackup.postgresql.cnpg.io"
)

func declineEveryName(requests *[]oam.NameRequest) func(oam.NameRequest) (string, bool) {
	return func(req oam.NameRequest) (string, bool) {
		*requests = append(*requests, req)
		return "", false
	}
}

// generatedNames lists every bundle of cluster and every generated object as
// "application: Kind namespace/name", in order.
func generatedNames(cluster *stack.Cluster, apps []oam.GeneratedApplication) []string {
	var out []string
	var walk func(b *stack.Bundle)
	walk = func(b *stack.Bundle) {
		out = append(out, "bundle "+b.Name)
		for _, child := range b.Children {
			walk(child)
		}
	}
	walk(cluster.Node.Bundle)
	for _, a := range apps {
		for _, p := range a.Objects {
			if p == nil {
				continue
			}
			obj := *p
			out = append(out, fmt.Sprintf("%s: %s %s/%s", a.Name, obj.GetObjectKind().GroupVersionKind().Kind, obj.GetNamespace(), obj.GetName()))
		}
	}
	return out
}

// namingApp is a document with a name of every role: two ordered groups, and on
// component web the scaler, rbac, networkpolicy and configmap traits. extraWeb
// is appended to web's traits and extraComponents to the components.
func namingApp(extraWeb, extraComponents string) string {
	return `apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: shop
  namespace: default
spec:
  components:
    - name: agent
      type: daemonset
      properties:
        selector:
          matchLabels:
            app: agent
        template:
          spec:
            containers:
              - name: agent
                image: ghcr.io/example/agent:v1.0.0
    - name: web
      type: webservice
      properties:
        image: ghcr.io/example/web:v1.0.0
        port: 8080
      traits:
        - type: scaler
          properties:
            minReplicas: 2
            maxReplicas: 4
            enablePDB: true
        - type: rbac
          properties:
            rules:
              - apiGroups: [""]
                resources: [pods]
                verbs: [get]
        - type: networkpolicy
          properties:
            ingress: []
        - type: configmap
          properties:
            name: web-config
            data:
              a: "1"
` + extraWeb + extraComponents + `
  policies:
    - name: agent-first
      type: placement
      properties:
        component: agent
        tier: infra
    - name: web-last
      type: placement
      properties:
        component: web
        tier: apps
`
}

// namingContext is a transform context whose egress peers make the synthesis
// generate a NetworkPolicy for web, and whose Naming hook is hook.
func namingContext(hook func(oam.NameRequest) (string, bool)) oam.TransformContext {
	return oam.TransformContext{
		Naming: hook,
		EgressPeers: map[string][]netpol.EgressPeer{"web": {{
			Namespace:   "data",
			PodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "db"}},
			Ports:       []intstr.IntOrString{intstr.FromInt32(5432)},
		}}},
	}
}

// namingDB is a postgresql component with a pooler and a database: the names a
// lowering rule resolves.
const namingDB = `    - name: db
      type: postgresql
      properties:
        pooler:
          enabled: true
        databases:
          - name: orders
            owner: app
`

// namingDBStore is namingDB with a backup of one schedule, so that the rule
// generates an ObjectStore and a ScheduledBackup as well.
const namingDBStore = namingDB + `        backup:
          objectStore:
            destinationPath: s3://backups/db
            s3Credentials:
              inheritFromIAMRole: true
          schedules:
            - name: nightly
              schedule: "@daily"
`

// namingTransform transforms appYAML under ctx and generates the result.
func namingTransform(t *testing.T, appYAML string, ctx oam.TransformContext) (*stack.Cluster, []oam.GeneratedApplication) {
	t.Helper()
	transformer := newBuiltinTransformer()
	app, err := oam.ParseWithExtraTypes([]byte(appYAML), nil, transformer.LowerableTypes())
	if err != nil {
		t.Fatalf("parsing: %v", err)
	}
	validated, err := transformer.ValidateAuthoredProperties(app)
	if err != nil {
		t.Fatalf("validating: %v", err)
	}
	ctx.Domain = kurelDomain
	cluster, err := transformer.Transform(validated, ctx)
	if err != nil {
		t.Fatalf("transforming: %v", err)
	}
	apps, err := oam.GenerateApplications(cluster)
	if err != nil {
		t.Fatalf("generating: %v", err)
	}
	if err := oam.CheckInDocumentCollisions(apps); err != nil {
		t.Fatalf("collision check: %v", err)
	}
	return cluster, apps
}

// postgresqlComponent parses appYAML and returns its authored postgresql
// component named db, as a consumer holds it when it asks for endpoints.
func postgresqlComponent(t *testing.T, appYAML string) (*oam.Transformer, *oam.Component) {
	t.Helper()
	transformer := newBuiltinTransformer()
	app, err := oam.ParseWithExtraTypes([]byte(appYAML), nil, transformer.LowerableTypes())
	if err != nil {
		t.Fatalf("parsing: %v", err)
	}
	for i := range app.Spec.Components {
		if app.Spec.Components[i].Name == "db" {
			return transformer, &app.Spec.Components[i]
		}
	}
	t.Fatal("the document has no component db")
	return nil, nil
}

// renameBy answers with names[Role+" "+Default] where the map has one.
func renameBy(names map[string]string) func(oam.NameRequest) (string, bool) {
	return func(req oam.NameRequest) (string, bool) {
		name, ok := names[string(req.Role)+" "+req.Default]
		return name, ok
	}
}
