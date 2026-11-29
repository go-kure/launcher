package kurel

import (
	"reflect"
	"strings"
	"testing"
)

// These tests pin the data store model that launcher ships in the binary
// (go-kure/launcher#1755): an application whose directory holds app.yaml only builds a
// component of type datastore@v1, each optional part is emitted only when its input is set, and
// every selector agrees with the pod labels the model writes.

// datastoreComponent is one component of the shipped datastore type; props is the indented
// properties block, each line written as it is in app.yaml under "properties:".
func datastoreComponent(name, props string) string {
	return "    - name: " + name + "\n      type: datastore@v1\n      properties:\n" + props
}

func buildDatastore(t *testing.T, props string) ([]map[string]any, error) {
	t.Helper()
	return buildWorkload(t, datastoreComponent("orders", props))
}

func mustBuildDatastore(t *testing.T, props string) []map[string]any {
	t.Helper()
	docs, err := buildDatastore(t, props)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	return docs
}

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

// mountPaths is the first container's volume mounts of a StatefulSet, as mount name to path.
func mountPaths(t *testing.T, sts map[string]any) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, m := range datastoreAt(t, sts, "spec", "template", "spec", "containers", 0, "volumeMounts").([]any) {
		out[datastoreAt(t, m, "name").(string)] = datastoreAt(t, m, "mountPath").(string)
	}
	return out
}

const datastoreMinimal = "        image: reg/db:1\n        ports: [{name: db, port: 3306}]\n"

// datastoreAll sets every optional input.
const datastoreAll = `        image: reg/db:1
        replicas: 3
        ports:
          - {name: db, port: 3306}
          - {name: metrics, port: 9104, protocol: TCP}
        storage: {size: 10Gi, mountPath: /var/lib/db}
        env: [{name: MODE, value: replica}]
        command: [/entrypoint.sh]
        args: [--verbose]
        config:
          mountPath: /etc/db
          data: {db.cnf: "[mysqld]\nmax_connections=100\n"}
        disruption: {maxUnavailable: 1}
        restartToken: one
`

var allDatastoreKinds = []string{"StatefulSet", "Service", "ConfigMap", "PodDisruptionBudget"}

// TestShippedDatastoreMinimal: image and a port write the two Services and the StatefulSet and
// nothing else, and the pieces agree: the headless Service is the governing one, and the
// StatefulSet selector, both Service selectors and the pod labels name the same instance label.
func TestShippedDatastoreMinimal(t *testing.T) {
	docs := mustBuildDatastore(t, datastoreMinimal)
	requireKinds(t, docs, []string{"StatefulSet", "Service"}, kindsWithout(allDatastoreKinds, "StatefulSet", "Service"))
	if n := len(objectsOf(docs, "Service")); n != 2 {
		t.Fatalf("%d Services, want the headless and the client one", n)
	}
	headless := named(t, docs, "Service", "orders-headless")
	client := named(t, docs, "Service", "orders-client")
	if got := datastoreAt(t, headless, "spec", "clusterIP"); got != "None" {
		t.Errorf("headless clusterIP = %v, want None", got)
	}
	if got := datastoreAt(t, client, "spec", "clusterIP"); got != nil {
		t.Errorf("client clusterIP = %v, want none (a virtual IP)", got)
	}
	sts := named(t, docs, "StatefulSet", "orders-store")
	if got := datastoreAt(t, sts, "spec", "serviceName"); got != "orders-headless" {
		t.Errorf("serviceName = %v, want orders-headless", got)
	}
	want := map[string]any{"app.kubernetes.io/instance": "orders"}
	if got := datastoreAt(t, sts, "spec", "selector", "matchLabels"); !reflect.DeepEqual(got, want) {
		t.Errorf("StatefulSet selector = %v, want %v", got, want)
	}
	if got := datastoreAt(t, headless, "spec", "selector"); !reflect.DeepEqual(got, want) {
		t.Errorf("headless selector = %v, want %v", got, want)
	}
	if got := datastoreAt(t, client, "spec", "selector"); !reflect.DeepEqual(got, want) {
		t.Errorf("client selector = %v, want %v", got, want)
	}
	labels := datastoreAt(t, sts, "spec", "template", "metadata", "labels").(map[string]any)
	if labels["app.kubernetes.io/instance"] != "orders" {
		t.Errorf("pod labels %v lack the instance label", labels)
	}
	if got := datastoreAt(t, sts, "spec", "template", "spec", "automountServiceAccountToken"); got != false {
		t.Errorf("automountServiceAccountToken = %v, want false", got)
	}
	if got := datastoreAt(t, sts, "spec", "template", "spec", "containers", 0, "ports", 0, "containerPort"); got != 3306 {
		t.Errorf("containerPort = %v, want 3306", got)
	}
	if got := datastoreAt(t, client, "spec", "ports", 0, "port"); got != 3306 {
		t.Errorf("client port = %v, want 3306", got)
	}
	// Nothing optional leaks into the minimal build.
	all := asText(t, docs)
	for _, absent := range []string{"restart-token", "volumeClaimTemplates", "/etc/db"} {
		if strings.Contains(all, absent) {
			t.Errorf("a minimal build holds %q:\n%s", absent, all)
		}
	}
}

// TestShippedDatastoreAllParts: every optional input switches its part on, and the pod mounts
// what the model wrote.
func TestShippedDatastoreAllParts(t *testing.T) {
	docs := mustBuildDatastore(t, datastoreAll)
	requireKinds(t, docs, allDatastoreKinds, nil)
	sts := named(t, docs, "StatefulSet", "orders-store")
	if got := datastoreAt(t, sts, "spec", "replicas"); got != 3 {
		t.Errorf("replicas = %v, want 3", got)
	}
	cm := named(t, docs, "ConfigMap", "orders-config")
	if got := datastoreAt(t, cm, "data", "db.cnf"); got != "[mysqld]\nmax_connections=100\n" {
		t.Errorf("config data = %q", got)
	}
	pdb := named(t, docs, "PodDisruptionBudget", "orders-budget")
	if got := datastoreAt(t, pdb, "spec", "maxUnavailable"); got != 1 {
		t.Errorf("maxUnavailable = %v, want 1", got)
	}
	want := map[string]any{"app.kubernetes.io/instance": "orders"}
	if got := datastoreAt(t, pdb, "spec", "selector", "matchLabels"); !reflect.DeepEqual(got, want) {
		t.Errorf("budget selector = %v, want %v", got, want)
	}
	// The claim template and the mounts.
	if got := datastoreAt(t, sts, "spec", "volumeClaimTemplates", 0, "metadata", "name"); got != "data" {
		t.Errorf("claim template name = %v, want data", got)
	}
	if got := datastoreAt(t, sts, "spec", "volumeClaimTemplates", 0, "spec", "resources", "requests", "storage"); got != "10Gi" {
		t.Errorf("claim size = %v, want 10Gi", got)
	}
	// Each mount's name and path together: the claim `data` holds the data directory and the
	// volume `config` holds the configuration, and a swap of the two would pass a text search.
	if got, want := mountPaths(t, sts), map[string]string{"data": "/var/lib/db", "config": "/etc/db"}; !reflect.DeepEqual(got, want) {
		t.Errorf("volumeMounts (name to path) = %v, want %v", got, want)
	}
	volumes := datastoreAt(t, sts, "spec", "template", "spec", "volumes").([]any)
	if len(volumes) != 1 || datastoreAt(t, volumes[0], "name") != "config" || datastoreAt(t, volumes[0], "configMap", "name") != "orders-config" {
		t.Errorf("the pod volumes are %v, want one volume named config that reads the ConfigMap orders-config", volumes)
	}
	container := datastoreAt(t, sts, "spec", "template", "spec", "containers", 0)
	if got := asText(t, container); !strings.Contains(got, "/entrypoint.sh") || !strings.Contains(got, "--verbose") || !strings.Contains(got, "name: MODE") {
		t.Errorf("command, args and env do not reach the container:\n%s", got)
	}
}

// TestShippedDatastoreStorageDefaultsItsMountPath: a storage input with no mountPath mounts at /data.
func TestShippedDatastoreStorageDefaultsItsMountPath(t *testing.T) {
	docs := mustBuildDatastore(t, datastoreMinimal+"        storage: {size: 1Gi}\n")
	sts := named(t, docs, "StatefulSet", "orders-store")
	if got, want := mountPaths(t, sts), map[string]string{"data": "/data"}; !reflect.DeepEqual(got, want) {
		t.Errorf("volumeMounts (name to path) = %v, want %v", got, want)
	}
}

// TestShippedDatastoreEnvFieldRef: env is as in the workload model, so a pod's own name (the usual
// peer-discovery input of a replicated store) and a resource field reach the container.
func TestShippedDatastoreEnvFieldRef(t *testing.T) {
	docs := mustBuildDatastore(t, datastoreMinimal+`        env:
          - name: POD_NAME
            valueFrom: {fieldRef: {fieldPath: metadata.name}}
          - name: MEMORY_LIMIT
            valueFrom: {resourceFieldRef: {resource: limits.memory}}
          - name: PASSWORD
            valueFrom: {secretKeyRef: {name: db-auth, key: password, optional: true}}
`)
	sts := named(t, docs, "StatefulSet", "orders-store")
	env := map[string]any{}
	for _, e := range datastoreAt(t, sts, "spec", "template", "spec", "containers", 0, "env").([]any) {
		env[datastoreAt(t, e, "name").(string)] = datastoreAt(t, e, "valueFrom")
	}
	if got := datastoreAt(t, env["POD_NAME"], "fieldRef", "fieldPath"); got != "metadata.name" {
		t.Errorf("POD_NAME fieldPath = %v, want metadata.name (env %v)", got, env)
	}
	if got := datastoreAt(t, env["MEMORY_LIMIT"], "resourceFieldRef", "resource"); got != "limits.memory" {
		t.Errorf("MEMORY_LIMIT resource = %v, want limits.memory (env %v)", got, env)
	}
	if got := datastoreAt(t, env["PASSWORD"], "secretKeyRef", "optional"); got != true {
		t.Errorf("PASSWORD optional = %v, want true (env %v)", got, env)
	}
}

// TestShippedDatastoreEachOptionalPartAlone: each optional input writes its own object and not
// the others.
func TestShippedDatastoreEachOptionalPartAlone(t *testing.T) {
	tests := []struct {
		name, props string
		present     []string
	}{
		{"config", "        config: {mountPath: /etc/db, data: {a: b}}\n", []string{"StatefulSet", "Service", "ConfigMap"}},
		{"disruption", "        disruption: {maxUnavailable: \"25%\"}\n", []string{"StatefulSet", "Service", "PodDisruptionBudget"}},
		{"storage", "        storage: {size: 1Gi}\n", []string{"StatefulSet", "Service"}},
		{"restart token", "        restartToken: x\n", []string{"StatefulSet", "Service"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			docs := mustBuildDatastore(t, datastoreMinimal+tt.props)
			requireKinds(t, docs, tt.present, kindsWithout(allDatastoreKinds, tt.present...))
		})
	}
}

// podTemplateOf is the pod template of the built StatefulSet.
func podTemplateOf(t *testing.T, docs []map[string]any) map[string]any {
	t.Helper()
	return datastoreAt(t, named(t, docs, "StatefulSet", "orders-store"), "spec", "template").(map[string]any)
}

// TestShippedDatastoreRestartToken: a changed token changes the pod template, and only its
// annotation; no token writes no annotation.
func TestShippedDatastoreRestartToken(t *testing.T) {
	none := podTemplateOf(t, mustBuildDatastore(t, datastoreMinimal))
	one := podTemplateOf(t, mustBuildDatastore(t, datastoreMinimal+"        restartToken: one\n"))
	two := podTemplateOf(t, mustBuildDatastore(t, datastoreMinimal+"        restartToken: two\n"))
	if reflect.DeepEqual(one, two) {
		t.Fatal("a changed restartToken left the pod template as it was")
	}
	if reflect.DeepEqual(none, one) {
		t.Fatal("a restartToken left the pod template as it was")
	}
	const key = "launcher.gokure.dev/restart-token"
	if got := datastoreAt(t, one, "metadata", "annotations", key); got != "one" {
		t.Errorf("annotation %s = %v, want one", key, got)
	}
	if got := datastoreAt(t, two, "metadata", "annotations", key); got != "two" {
		t.Errorf("annotation %s = %v, want two", key, got)
	}
	if annotations := datastoreAt(t, none, "metadata"); strings.Contains(asText(t, annotations), "restart-token") {
		t.Errorf("no token wrote an annotation: %v", annotations)
	}
	// The token is the only difference between the two templates.
	delete(datastoreAt(t, one, "metadata", "annotations").(map[string]any), key)
	delete(datastoreAt(t, two, "metadata", "annotations").(map[string]any), key)
	if !reflect.DeepEqual(one, two) {
		t.Errorf("the templates differ beyond the token:\none: %s\ntwo: %s", asText(t, one), asText(t, two))
	}
}

// TestShippedDatastoreRefusals: an input the model does not declare, a missing required input
// and a wrong type are each refused at build.
func TestShippedDatastoreRefusals(t *testing.T) {
	tests := []struct {
		name, props string
		want        []string
	}{
		{"unknown input", datastoreMinimal + "        flavour: x\n", []string{"flavour"}},
		{"no image", "        ports: [{name: db, port: 3306}]\n", []string{"image"}},
		{"no ports", "        image: reg/db:1\n", []string{"ports"}},
		{"storage without size", datastoreMinimal + "        storage: {mountPath: /data}\n", []string{"size"}},
		{"unknown storage key", datastoreMinimal + "        storage: {size: 1Gi, class: fast}\n", []string{"class"}},
		{"config without data", datastoreMinimal + "        config: {mountPath: /etc/db}\n", []string{"data"}},
		{"disruption without maxUnavailable", datastoreMinimal + "        disruption: {}\n", []string{"maxUnavailable"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := buildDatastore(t, tt.props)
			requireRefused(t, err, tt.want...)
		})
	}
}

// TestShippedDatastoreOutputsAreStable builds the same document twice: the model writes no
// clock, no random name and no map-order text.
func TestShippedDatastoreOutputsAreStable(t *testing.T) {
	first := asText(t, mustBuildDatastore(t, datastoreAll))
	second := asText(t, mustBuildDatastore(t, datastoreAll))
	if first != second {
		t.Errorf("two builds of one document differ:\n%s\n---\n%s", first, second)
	}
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
  parts:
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
// as a part reads the client Service's name as parts.<id>.client.name (go-kure/launcher#1766), and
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
    address: "${ parts.db.client.name }"
  parts:
    - id: db
      type: datastore@v1
      properties:
        image: reg/db:1
        ports: [{name: db, port: 3306}]
    - id: cfg
      type: configmap@v1
      properties:
        data:
          address: "${ parts.db.client.name }"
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
