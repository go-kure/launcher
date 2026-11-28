package kurel

import (
	"reflect"
	"strings"
	"testing"
)

// These tests pin the inputs the workload model takes so that a caller of a plain webservice,
// worker or job can move to it (go-kure/launcher#1757): resources, envFrom, the valueFrom forms,
// the database version and an unset port. Each input is built in every mode it applies to.

// workloadModes is each mode with the kind of the object that holds its container.
var workloadModes = []struct{ mode, kind string }{
	{"service", "Deployment"},
	{"worker", "Deployment"},
	{"job", "Job"},
}

// at reads the value under keys of a decoded document, or nil when a key is missing.
func at(v any, keys ...any) any {
	for _, k := range keys {
		switch c := v.(type) {
		case map[string]any:
			s, ok := k.(string)
			if !ok {
				return nil
			}
			v = c[s]
		case []any:
			i, ok := k.(int)
			if !ok || i >= len(c) {
				return nil
			}
			v = c[i]
		default:
			return nil
		}
	}
	return v
}

// workloadContainer is the one container of the single object of kind in docs.
func workloadContainer(t *testing.T, docs []map[string]any, kind string) map[string]any {
	t.Helper()
	objs := objectsOf(docs, kind)
	if len(objs) != 1 {
		t.Fatalf("%d %s in %v, want 1", len(objs), kind, kindsOf(docs))
	}
	c, _ := at(objs[0], "spec", "template", "spec", "containers", 0).(map[string]any)
	if c == nil {
		t.Fatalf("the %s has no container:\n%s", kind, asText(t, objs[0]))
	}
	return c
}

// inputProps is the properties block of one component: the mode line, the image, and extra,
// a list of lines at the properties' indent.
func inputProps(mode string, extra ...string) string {
	return "        mode: " + mode + "\n        image: reg/orders:1\n" + strings.Join(extra, "")
}

// plainContainer builds one plain component of the given type with only an image and returns
// its container: what a caller of that type gets today.
func plainContainer(t *testing.T, typ, kind string) map[string]any {
	t.Helper()
	app := workloadAppHead + "    - name: orders\n      type: " + typ + "\n      properties:\n        image: reg/orders:1\n"
	out, err := runKurel(t, "build", modelPackage(t, app, nil), "--profile", workloadProfile)
	if err != nil {
		t.Fatalf("the plain %s build: %v", typ, err)
	}
	return workloadContainer(t, decodeObjects(t, out), kind)
}

// TestShippedWorkloadResources: resources reach the container in every mode. Unset, the model
// writes what a plain webservice or worker writes (the component's default) and a job nothing.
func TestShippedWorkloadResources(t *testing.T) {
	const set = "        resources:\n          requests: {cpu: 250m, memory: 64Mi}\n          limits: {cpu: 1, memory: 128Mi}\n"
	want := map[string]any{
		"requests": map[string]any{"cpu": "250m", "memory": "64Mi"},
		"limits":   map[string]any{"cpu": "1", "memory": "128Mi"},
	}
	for _, m := range workloadModes {
		t.Run(m.mode+" set", func(t *testing.T) {
			docs := mustBuildWorkload(t, workloadComponent("orders", inputProps(m.mode, set)))
			got := workloadContainer(t, docs, m.kind)["resources"]
			if !reflect.DeepEqual(got, want) {
				t.Errorf("resources = %v, want %v", got, want)
			}
		})
		t.Run(m.mode+" unset", func(t *testing.T) {
			docs := mustBuildWorkload(t, workloadComponent("orders", inputProps(m.mode)))
			got := workloadContainer(t, docs, m.kind)["resources"]
			if m.mode == "job" {
				if r, _ := got.(map[string]any); len(r) != 0 {
					t.Errorf("a job with no resources input writes %v, want none", got)
				}
				return
			}
			plain := plainContainer(t, map[string]string{"service": "webservice", "worker": "worker"}[m.mode], m.kind)["resources"]
			if !reflect.DeepEqual(got, plain) {
				t.Errorf("unset resources = %v, the plain %s writes %v", got, m.mode, plain)
			}
		})
	}
}

// TestShippedWorkloadResourcesUnlimited: `unlimited` opts a service or worker out of the default
// limit, as it does on the plain types. A job writes the container as it is and holds no default
// to opt out of, so the word is no quantity there and the build is refused.
func TestShippedWorkloadResourcesUnlimited(t *testing.T) {
	const props = "        resources:\n          limits: {cpu: unlimited}\n"
	for _, m := range workloadModes {
		t.Run(m.mode, func(t *testing.T) {
			docs, err := buildWorkload(t, workloadComponent("orders", inputProps(m.mode, props)))
			if m.mode == "job" {
				requireRefused(t, err, "batch/v1 JobSpec", "quantities must match")
				return
			}
			if err != nil {
				t.Fatalf("build: %v", err)
			}
			limits, _ := at(workloadContainer(t, docs, m.kind), "resources", "limits").(map[string]any)
			if _, has := limits["cpu"]; has {
				t.Errorf("limits.cpu = %v, want it opted out", limits["cpu"])
			}
		})
	}
}

// TestShippedWorkloadEnvFrom: envFrom reaches the container in every mode and, unset, writes none.
func TestShippedWorkloadEnvFrom(t *testing.T) {
	const set = "        envFrom:\n          - configMapRef: {name: app-config}\n          - prefix: S_\n            secretRef: {name: app-secret, optional: true}\n"
	want := []any{
		map[string]any{"configMapRef": map[string]any{"name": "app-config"}},
		map[string]any{"prefix": "S_", "secretRef": map[string]any{"name": "app-secret", "optional": true}},
	}
	for _, m := range workloadModes {
		t.Run(m.mode+" set", func(t *testing.T) {
			docs := mustBuildWorkload(t, workloadComponent("orders", inputProps(m.mode, set)))
			if got := workloadContainer(t, docs, m.kind)["envFrom"]; !reflect.DeepEqual(got, want) {
				t.Errorf("envFrom = %v, want %v", got, want)
			}
		})
		t.Run(m.mode+" unset", func(t *testing.T) {
			docs := mustBuildWorkload(t, workloadComponent("orders", inputProps(m.mode)))
			if got := workloadContainer(t, docs, m.kind)["envFrom"]; got != nil {
				t.Errorf("envFrom = %v, want none", got)
			}
		})
	}
}

// TestShippedWorkloadEnvValueFrom: valueFrom takes `optional` on both key references, a field
// reference and a resource field reference, in every mode.
func TestShippedWorkloadEnvValueFrom(t *testing.T) {
	const set = `        env:
          - {name: A, valueFrom: {secretKeyRef: {name: s, key: k, optional: true}}}
          - {name: B, valueFrom: {configMapKeyRef: {name: c, key: k, optional: false}}}
          - {name: C, valueFrom: {fieldRef: {fieldPath: metadata.name}}}
          - {name: D, valueFrom: {resourceFieldRef: {resource: limits.cpu, containerName: app, divisor: 1m}}}
`
	want := map[string]any{
		"A": map[string]any{"secretKeyRef": map[string]any{"name": "s", "key": "k", "optional": true}},
		"B": map[string]any{"configMapKeyRef": map[string]any{"name": "c", "key": "k", "optional": false}},
		"C": map[string]any{"fieldRef": map[string]any{"fieldPath": "metadata.name"}},
		"D": map[string]any{"resourceFieldRef": map[string]any{"resource": "limits.cpu", "containerName": "app", "divisor": "1m"}},
	}
	for _, m := range workloadModes {
		t.Run(m.mode, func(t *testing.T) {
			docs := mustBuildWorkload(t, workloadComponent("orders", inputProps(m.mode, set)))
			env, _ := workloadContainer(t, docs, m.kind)["env"].([]any)
			got := map[string]any{}
			for _, e := range env {
				em, _ := e.(map[string]any)
				got[em["name"].(string)] = em["valueFrom"]
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("env sources = %v, want %v", got, want)
			}
		})
	}
}

// TestShippedWorkloadEnvValueFromIsChecked: the component checks the value in service and worker
// mode, so a field path the API does not take is refused there with the component's own text.
func TestShippedWorkloadEnvValueFromIsChecked(t *testing.T) {
	for _, mode := range []string{"service", "worker"} {
		t.Run(mode, func(t *testing.T) {
			_, err := buildWorkload(t, workloadComponent("orders", inputProps(mode,
				"        env:\n          - {name: C, valueFrom: {fieldRef: {fieldPath: bogus}}}\n")))
			requireRefused(t, err, "fieldPath", "bogus")
		})
	}
}

// TestShippedWorkloadDatabaseVersion: database.version reaches the postgresql component, which
// defaults to 16 and refuses an empty string.
func TestShippedWorkloadDatabaseVersion(t *testing.T) {
	image := func(t *testing.T, mode, database string) string {
		t.Helper()
		docs := mustBuildWorkload(t, workloadComponent("orders", inputProps(mode, "        database: "+database+"\n")))
		clusters := objectsOf(docs, "Cluster")
		if len(clusters) != 1 {
			t.Fatalf("%d Cluster in %v, want 1", len(clusters), kindsOf(docs))
		}
		s, _ := at(clusters[0], "spec", "imageName").(string)
		return s
	}
	for _, mode := range []string{"service", "job"} {
		t.Run(mode, func(t *testing.T) {
			if got, want := image(t, mode, `{storageSize: 1Gi, version: "17"}`), "ghcr.io/cloudnative-pg/postgresql:17"; got != want {
				t.Errorf("version 17: imageName = %q, want %q", got, want)
			}
			if got, want := image(t, mode, `{storageSize: 1Gi}`), "ghcr.io/cloudnative-pg/postgresql:16"; got != want {
				t.Errorf("version unset: imageName = %q, want %q", got, want)
			}
		})
	}
	t.Run("empty", func(t *testing.T) {
		_, err := buildWorkload(t, workloadComponent("orders", inputProps("service", `        database: {storageSize: 1Gi, version: ""}`+"\n")))
		requireRefused(t, err, "version: must not be empty")
	})
}

// TestShippedWorkloadPortDefault: an unset port writes nothing, so the component's own default
// applies: the Service and the container port are the ones a plain webservice writes (80).
func TestShippedWorkloadPortDefault(t *testing.T) {
	ports := func(t *testing.T, docs []map[string]any) (service, container any) {
		t.Helper()
		svcs := objectsOf(docs, "Service")
		if len(svcs) != 1 {
			t.Fatalf("%d Service in %v, want 1", len(svcs), kindsOf(docs))
		}
		return at(svcs[0], "spec", "ports", 0, "port"), at(workloadContainer(t, docs, "Deployment"), "ports", 0, "containerPort")
	}
	t.Run("unset", func(t *testing.T) {
		svc, ctr := ports(t, mustBuildWorkload(t, workloadComponent("orders", inputProps("service"))))
		if svc != 80 || ctr != 80 {
			t.Errorf("an unset port gives the Service %v and the container %v, want 80 and 80", svc, ctr)
		}
	})
	t.Run("set", func(t *testing.T) {
		svc, ctr := ports(t, mustBuildWorkload(t, workloadComponent("orders", inputProps("service", "        port: 9000\n"))))
		if svc != 9000 || ctr != 9000 {
			t.Errorf("port 9000 gives the Service %v and the container %v", svc, ctr)
		}
	})
}

// TestShippedWorkloadObjectNames: a part is named <component>-<part>, so a component `shop`
// writes objects named `shop-app` where a plain webservice named `shop` writes `shop`. A caller
// that moves to the model renames its objects.
func TestShippedWorkloadObjectNames(t *testing.T) {
	names := func(t *testing.T, docs []map[string]any, kinds ...string) map[string]string {
		t.Helper()
		got := map[string]string{}
		for _, k := range kinds {
			objs := objectsOf(docs, k)
			if len(objs) != 1 {
				t.Fatalf("%d %s in %v, want 1", len(objs), k, kindsOf(docs))
			}
			got[k], _ = at(objs[0], "metadata", "name").(string)
		}
		return got
	}
	tests := []struct {
		mode  string
		kinds []string
	}{
		{"service", []string{"Deployment", "Service", "ServiceAccount"}},
		{"worker", []string{"Deployment", "ServiceAccount"}},
		{"job", []string{"Job"}},
	}
	for _, tt := range tests {
		t.Run(tt.mode, func(t *testing.T) {
			got := names(t, mustBuildWorkload(t, workloadComponent("shop", inputProps(tt.mode))), tt.kinds...)
			for k, name := range got {
				if name != "shop-app" {
					t.Errorf("the %s is named %q, want shop-app", k, name)
				}
			}
		})
	}
	t.Run("plain webservice", func(t *testing.T) {
		app := workloadAppHead + "    - name: shop\n      type: webservice\n      properties:\n        image: reg/orders:1\n"
		out, err := runKurel(t, "build", modelPackage(t, app, nil), "--profile", workloadProfile)
		if err != nil {
			t.Fatal(err)
		}
		for k, name := range names(t, decodeObjects(t, out), "Deployment", "Service", "ServiceAccount") {
			if name != "shop" {
				t.Errorf("the plain %s is named %q, want shop", k, name)
			}
		}
	})
}
