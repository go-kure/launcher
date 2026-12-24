package components_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"

	"github.com/go-kure/launcher/pkg/kurel"
	"github.com/go-kure/launcher/pkg/oam"
)

// buildWorkload builds a document of one component of the given type the way a
// build of the document does, the schema check first, and gives its objects as
// YAML.
func buildWorkload(componentType string, props map[string]any) (string, error) {
	transformer := kurel.NewBuiltinTransformer()
	app, err := transformer.ValidateAuthoredProperties(&oam.Application{
		APIVersion: oam.SupportedAPIVersion,
		Kind:       "Application",
		Metadata:   oam.Metadata{Name: "shop"},
		Spec:       oam.ApplicationSpec{Components: []oam.Component{{Name: "web", Type: componentType, Properties: props}}},
	})
	if err != nil {
		return "", err
	}
	cluster, err := transformer.Transform(app, oam.TransformContext{Namespace: "demo", Domain: "launcher.gokure.dev", Policy: &stubPolicy{allowHostPathVols: true}})
	if err != nil {
		return "", err
	}
	apps, err := oam.GenerateApplications(cluster)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	for _, a := range apps {
		for _, o := range a.Objects {
			data, err := yaml.Marshal(*o)
			if err != nil {
				return "", err
			}
			out.WriteString("---\n")
			out.Write(data)
		}
	}
	return out.String(), nil
}

// fullContainerParts are a probe of every handler and both lifecycle hooks, the
// ports numbers where named is false.
func fullContainerParts(port any) (probes, lifecycle map[string]any) {
	headers := []any{map[string]any{"name": "X-Check", "value": "1"}, map[string]any{"name": "X-Empty"}}
	probes = map[string]any{
		"readiness": map[string]any{
			"httpGet":             map[string]any{"port": port, "path": "/ready", "host": "example.com", "scheme": "http", "httpHeaders": headers},
			"initialDelaySeconds": 1, "periodSeconds": 2, "timeoutSeconds": 3, "successThreshold": 2, "failureThreshold": 4,
		},
		"liveness": map[string]any{"tcpSocket": map[string]any{"port": 9000, "host": "example.com"}, "terminationGracePeriodSeconds": 10},
		"startup":  map[string]any{"grpc": map[string]any{"port": 9001, "service": "health"}},
	}
	lifecycle = map[string]any{
		"postStart": map[string]any{"exec": map[string]any{"command": []any{"/bin/ready"}}},
		"preStop":   map[string]any{"sleep": map[string]any{"seconds": 5}},
	}
	return probes, lifecycle
}

// fullVolumes is one volume of every form a workload takes.
func fullVolumes() []any {
	v := func(name, typ string, fields map[string]any) map[string]any {
		out := map[string]any{"name": name, "type": typ, "mountPath": "/mnt/" + name}
		for key, value := range fields {
			out[key] = value
		}
		return out
	}
	items := []any{map[string]any{"key": "a", "path": "a", "mode": 0o400}}
	downward := []any{
		map[string]any{"path": "name", "fieldRef": map[string]any{"fieldPath": "metadata.name", "apiVersion": "v1"}},
		map[string]any{"path": "cpu", "resourceFieldRef": map[string]any{"resource": "limits.cpu", "containerName": "web", "divisor": "1m"}},
	}
	claim := map[string]any{"spec": map[string]any{
		"accessModes": []any{"ReadWriteOnce"}, "volumeMode": "Filesystem", "storageClassName": "fast",
		"selector":  map[string]any{"matchLabels": map[string]any{"disk": "fast"}},
		"resources": map[string]any{"requests": map[string]any{"storage": "1Gi"}},
	}, "metadata": map[string]any{"labels": map[string]any{"a": "b"}, "annotations": map[string]any{"c": "d"}}}
	return []any{
		v("host", "hostPath", map[string]any{"path": "/var/log"}),
		v("scratch", "emptyDir", map[string]any{"sizeLimit": "1Gi"}),
		v("memory", "emptyDir", map[string]any{"emptyDir": map[string]any{"medium": "Memory", "sizeLimit": "64Mi"}}),
		v("data", "pvc", map[string]any{"size": "1Gi", "storageClass": "fast", "accessModes": []any{"ReadWriteMany"}, "claimObjectName": "web-store"}),
		v("shared", "pvc", map[string]any{"claimName": "existing", "accessModes": []any{"ReadOnlyMany"}}),
		v("config", "configMap", map[string]any{"configMapName": "settings"}),
		v("keys", "configMap", map[string]any{"configMap": map[string]any{"name": "settings", "items": items, "defaultMode": 0o440, "optional": true}}),
		v("token", "secret", map[string]any{"secretName": "token"}),
		v("cert", "secret", map[string]any{"secret": map[string]any{"secretName": "cert", "items": items, "optional": false}}),
		v("store", "csi", map[string]any{"csi": map[string]any{"driver": "csi.example.com", "readOnly": true, "fsType": "ext4", "volumeAttributes": map[string]any{"a": "b"}, "nodePublishSecretRef": map[string]any{"name": "creds"}}}),
		v("info", "downwardAPI", map[string]any{"downwardAPI": map[string]any{"items": downward, "defaultMode": 0o440}}),
		v("cache", "ephemeral", map[string]any{"ephemeral": map[string]any{"volumeClaimTemplate": claim}}),
		v("model", "image", map[string]any{"image": map[string]any{"reference": "example.com/model:1.0.0", "pullPolicy": "IfNotPresent"}}),
		v("all", "projected", map[string]any{"projected": map[string]any{"defaultMode": 0o440, "sources": []any{
			map[string]any{"configMap": map[string]any{"name": "settings", "items": items}},
			map[string]any{"secret": map[string]any{"name": "token", "optional": true}},
			map[string]any{"downwardAPI": map[string]any{"items": downward}},
			map[string]any{"serviceAccountToken": map[string]any{"path": "sa", "audience": "api", "expirationSeconds": 3600}},
		}}}),
	}
}

// fullWorkload is a document of a workload that writes a field in each part the
// schema publishes to the full depth.
func fullWorkload(port any) map[string]any {
	probes, lifecycle := fullContainerParts(port)
	sidecarProbes, sidecarLifecycle := fullContainerParts(9100)
	initProbes, initLifecycle := fullContainerParts(9200)
	return map[string]any{
		"image":          "example.com/app:1.0.0",
		"probes":         probes,
		"lifecycle":      lifecycle,
		"volumes":        fullVolumes(),
		"sidecars":       []any{map[string]any{"name": "proxy", "image": "example.com/proxy:1.0.0", "probes": sidecarProbes, "lifecycle": sidecarLifecycle}},
		"initContainers": []any{map[string]any{"name": "agent", "image": "example.com/agent:1.0.0", "restartPolicy": "Always", "probes": initProbes, "lifecycle": initLifecycle}},
		"nodeSelector":   map[string]any{"disk": "fast"},
		"affinity":       map[string]any{"enablePodAntiAffinity": true, "nodeSelector": map[string]any{"zone": "a"}},
		"podMetadata":    map[string]any{"labels": map[string]any{"team": "a"}, "annotations": map[string]any{"note": "b"}},
		"topologySpread": false,
		"topologySpreadConstraints": []any{map[string]any{
			"maxSkew": 1, "topologyKey": "kubernetes.io/hostname", "whenUnsatisfiable": "ScheduleAnyway",
			"labelSelector": map[string]any{"matchLabels": map[string]any{"app": "web"}},
		}},
	}
}

// TestWorkloadDepth_SameOutput holds what a full webservice and a full worker
// build: publishing the fields below a property changes no output
// (go-kure/launcher#2069). UPDATE_WORKLOAD_GOLDEN=1 writes the files.
func TestWorkloadDepth_SameOutput(t *testing.T) {
	webservice := fullWorkload("http")
	webservice["port"] = 8080
	for componentType, props := range map[string]map[string]any{"webservice": webservice, "worker": fullWorkload(9300)} {
		t.Run(componentType, func(t *testing.T) {
			got, err := buildWorkload(componentType, props)
			if err != nil {
				t.Fatalf("build: %v", err)
			}
			path := filepath.Join("testdata", "workload_depth_"+componentType+".golden.yaml")
			if os.Getenv("UPDATE_WORKLOAD_GOLDEN") != "" {
				if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if got != string(want) {
				t.Errorf("the output differs from %s:\n%s", path, got)
			}
		})
	}
}
