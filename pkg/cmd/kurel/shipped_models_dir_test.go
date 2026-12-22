package kurel

import (
	"bytes"
	"io"
	"reflect"
	"sort"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/go-kure/launcher/pkg/errors"
)

// These tests of the shipped workload and datastore models build a package directory:
// one with a models/ directory of its own, or an example directory. A package directory
// is read by this package, not by pkg/kurel, so they stay here.

// TestShippedWorkloadExample builds examples/workload-model, which has no models/ directory.
func TestShippedWorkloadExample(t *testing.T) {
	out, err := runKurel(t, "build", "../../../examples/workload-model", "--profile", "../../../examples/cluster-profiles/minimal.yaml")
	requireBuilt(t, out, err, "kind: Deployment", "kind: Job", "kind: Ingress", "kind: Cluster", "kind: ScheduledBackup",
		"kind: ReplicationSource", "kind: VMServiceScrape", "kind: VMPodScrape", "kind: VMRule", "kind: PersistentVolumeClaim")
}

// TestShippedWorkloadIsNotReplaced: an application's model of the shipped identity is refused,
// naming the shipped file.
func TestShippedWorkloadIsNotReplaced(t *testing.T) {
	model := `apiVersion: launcher.gokure.dev/v1alpha1
kind: Model
metadata:
  name: workload.launcher.gokure.dev
  version: v1
spec:
  celEnv: "1"
  outputs: {}
  components:
    - id: cm
      type: configmap@v1
      properties:
        data: {k: v}
`
	dir := modelPackage(t, workloadAppHead+workloadComponent("orders", "        image: reg/orders:1\n"), map[string]string{"models/workload.yaml": model})
	_, err := runKurel(t, "build", dir, "--profile", workloadProfile)
	requireRefused(t, err, "workload.launcher.gokure.dev@v1.0.0", "shipped", "model workload.yaml")
}

// TestShippedDatastoreIsNotReplaced: an application's model of the shipped identity is refused,
// naming the shipped file.
func TestShippedDatastoreIsNotReplaced(t *testing.T) {
	model := `apiVersion: launcher.gokure.dev/v1alpha1
kind: Model
metadata:
  name: datastore.launcher.gokure.dev
  version: v1
spec:
  celEnv: "1"
  outputs: {}
  components:
    - id: cm
      type: configmap@v1
      properties:
        data: {k: v}
`
	dir := modelPackage(t, workloadAppHead+datastoreComponent("orders", datastoreMinimal), map[string]string{"models/datastore.yaml": model})
	_, err := runKurel(t, "build", dir, "--profile", workloadProfile)
	requireRefused(t, err, "datastore.launcher.gokure.dev@v1.0.0", "shipped", "model datastore.yaml")
}

// TestShippedDatastoreClientIsReadByANestingModel: an application's model that nests datastore@v1
// as a part reads the client Service's name as components.<id>.client.name (go-kure/launcher#1766), and
// the name it reads is the name of the Service the build wrote, not a convention the caller repeats.
func TestShippedDatastoreClientIsReadByANestingModel(t *testing.T) {
	model := `apiVersion: launcher.gokure.dev/v1alpha1
kind: Model
metadata:
  name: stack.acme.example
  version: v1
spec:
  celEnv: "1"
  outputs:
    address: "${ components.db.client.name }"
  components:
    - id: db
      type: datastore@v1
      properties:
        image: reg/db:1
        ports: [{name: db, port: 3306}]
    - id: cfg
      type: configmap@v1
      properties:
        data:
          address: "${ components.db.client.name }"
`
	dir := modelPackage(t, workloadAppHead+"    - name: orders\n      type: stack.acme.example@v1\n      properties: {}\n",
		map[string]string{"models/stack.yaml": model})
	out, err := runKurel(t, "build", dir, "--profile", workloadProfile)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	docs := decodeObjects(t, out)

	// The client Service is the one with a virtual IP; the headless one has clusterIP None.
	var clients []string
	for _, svc := range objectsOf(docs, "Service") {
		if datastoreAt(t, svc, "spec", "clusterIP") != "None" {
			clients = append(clients, datastoreAt(t, svc, "metadata", "name").(string))
		}
	}
	if !reflect.DeepEqual(clients, []string{"orders-db-client"}) {
		t.Fatalf("the build wrote the client Services %v, want [orders-db-client]", clients)
	}
	cm := named(t, docs, "ConfigMap", "orders-cfg")
	if got := datastoreAt(t, cm, "data", "address"); got != clients[0] {
		t.Errorf("the ConfigMap reads the address %v, but the build wrote the client Service %s", got, clients[0])
	}
}

// workloadProfile is a ClusterProfile with the expose capability, which the exposure part needs.
const workloadProfile = "testdata/workload-cluster.yaml"

const workloadAppHead = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: shop
  namespace: default
spec:
  components:
`

// workloadComponent is one component of the shipped workload type; props is the indented
// properties block, each line written as it is in app.yaml under "properties:".
func workloadComponent(name, props string) string {
	return "    - name: " + name + "\n      type: workload@v1\n      properties:\n" + props
}

// decodeObjects decodes the YAML documents a build printed. Any decode error other than the end
// of the output fails the test.
func decodeObjects(t *testing.T, out string) []map[string]any {
	t.Helper()
	dec := yaml.NewDecoder(bytes.NewReader([]byte(out)))
	var docs []map[string]any
	for {
		var d map[string]any
		if err := dec.Decode(&d); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatalf("decode build output: %v", err)
		}
		if d != nil {
			docs = append(docs, d)
		}
	}
	return docs
}

// kindsOf lists the kinds of docs, sorted, one entry per object.
func kindsOf(docs []map[string]any) []string {
	var kinds []string
	for _, d := range docs {
		kinds = append(kinds, d["kind"].(string))
	}
	sort.Strings(kinds)
	return kinds
}

func objectsOf(docs []map[string]any, kind string) []map[string]any {
	var out []map[string]any
	for _, d := range docs {
		if d["kind"] == kind {
			out = append(out, d)
		}
	}
	return out
}

// datastoreComponent is one component of the shipped datastore type; props is the indented
// properties block, each line written as it is in app.yaml under "properties:".
func datastoreComponent(name, props string) string {
	return "    - name: " + name + "\n      type: datastore@v1\n      properties:\n" + props
}

const datastoreMinimal = "        image: reg/db:1\n        ports: [{name: db, port: 3306}]\n"

// datastoreAt reads a value out of decoded YAML by a path of map keys and list indexes, and fails
// the test where the path leads nowhere. It differs from the package's at, which returns nil there:
// the datastore tests assert on what they read, so a missing path should name itself.
func datastoreAt(t *testing.T, v any, path ...any) any {
	t.Helper()
	for _, p := range path {
		switch k := p.(type) {
		case string:
			m, ok := v.(map[string]any)
			if !ok {
				t.Fatalf("no key %q in %v", k, v)
			}
			v = m[k]
		case int:
			l, ok := v.([]any)
			if !ok || k >= len(l) {
				t.Fatalf("no index %d in %v", k, v)
			}
			v = l[k]
		}
	}
	return v
}

func named(t *testing.T, docs []map[string]any, kind, name string) map[string]any {
	t.Helper()
	for _, d := range objectsOf(docs, kind) {
		if datastoreAt(t, d, "metadata", "name") == name {
			return d
		}
	}
	t.Fatalf("no %s named %s in %v", kind, name, kindsOf(docs))
	return nil
}
