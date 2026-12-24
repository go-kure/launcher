package components_test

import (
	"os"
	"path/filepath"
	"testing"
)

// vmFullParts writes a field in each part the VictoriaMetrics workload kinds
// share, with a null entry in each map it writes. A build drops a null entry.
func vmFullParts() map[string]any {
	named := func(name string) map[string]any { return map[string]any{"name": name} }
	key := func(name string) map[string]any { return map[string]any{"name": name, "key": "key"} }
	entries := func() map[string]any { return map[string]any{"team": "a", "gone": nil} }
	metadata := func() map[string]any { return map[string]any{"labels": entries(), "annotations": entries()} }
	quantities := func() map[string]any { return map[string]any{"cpu": "100m", "memory": "64Mi", "gone": nil} }
	selector := map[string]any{
		"matchLabels":      entries(),
		"matchExpressions": []any{map[string]any{"key": "app", "operator": "In", "values": []any{"metrics"}}},
	}
	term := map[string]any{"topologyKey": "kubernetes.io/hostname", "labelSelector": selector}
	nodeTerm := map[string]any{"matchExpressions": []any{map[string]any{"key": "disk", "operator": "Exists"}}}
	return map[string]any{
		"podMetadata":     metadata(),
		"managedMetadata": metadata(),
		"logLevel":        "WARN",
		"logFormat":       "json",
		"affinity": map[string]any{
			"podAntiAffinity": map[string]any{
				"requiredDuringSchedulingIgnoredDuringExecution": []any{term},
			},
			"nodeAffinity": map[string]any{
				"requiredDuringSchedulingIgnoredDuringExecution": map[string]any{"nodeSelectorTerms": []any{nodeTerm}},
			},
		},
		"tolerations":               []any{map[string]any{"key": "m", "operator": "Equal", "value": "yes", "effect": "NoSchedule"}},
		"nodeSelector":              entries(),
		"priorityClassName":         "high",
		"dnsPolicy":                 "ClusterFirst",
		"dnsConfig":                 map[string]any{"nameservers": []any{"10.0.0.10"}},
		"securityContext":           map[string]any{"runAsUser": 1000, "runAsNonRoot": true, "allowPrivilegeEscalation": false, "capabilities": map[string]any{"drop": []any{"ALL"}}},
		"topologySpreadConstraints": []any{map[string]any{"maxSkew": 1, "topologyKey": "zone", "whenUnsatisfiable": "ScheduleAnyway", "labelSelector": selector}},
		"imagePullSecrets":          []any{named("registry")},
		"replicaCount":              1,
		"secrets":                   []any{"token"},
		"configMaps":                []any{"extra"},
		"volumes":                   []any{map[string]any{"name": "scratch", "emptyDir": map[string]any{"sizeLimit": "1Gi"}}},
		"volumeMounts":              []any{map[string]any{"name": "scratch", "mountPath": "/scratch"}},
		"extraArgs":                 entries(),
		"extraEnvs":                 []any{map[string]any{"name": "TOKEN", "valueFrom": map[string]any{"secretKeyRef": key("token")}}},
		"image":                     map[string]any{"repository": "victoriametrics/image", "tag": "v1.0.0", "pullPolicy": "IfNotPresent"},
		"resources":                 map[string]any{"limits": quantities(), "requests": quantities()},
		"livenessProbe":             map[string]any{"httpGet": map[string]any{"port": 8429, "path": "/health"}},
		"serviceAccountName":        "metrics",
		"license":                   map[string]any{"keyRef": key("license")},
		"serviceSpec": map[string]any{
			"useAsDefault": false,
			"metadata":     map[string]any{"name": "extra", "labels": entries()},
			"spec":         map[string]any{"type": "ClusterIP", "selector": entries(), "ports": []any{map[string]any{"name": "http", "port": 8429, "targetPort": "http"}}},
		},
		"serviceScrapeSpec": map[string]any{
			"jobLabel":  "job",
			"selector":  selector,
			"endpoints": []any{map[string]any{"port": "http", "interval": "30s", "relabelConfigs": []any{map[string]any{"source_labels": []any{"a"}, "target_label": "b"}}}},
		},
	}
}

func fullVMSingle() map[string]any {
	props := vmFullParts()
	props["retentionPeriod"] = "30d"
	props["storageDataPath"] = "/data"
	props["storage"] = map[string]any{
		"accessModes": []any{"ReadWriteOnce"}, "storageClassName": "fast",
		"resources": map[string]any{"requests": map[string]any{"storage": "1Gi", "gone": nil}},
	}
	props["storageMetadata"] = map[string]any{"labels": map[string]any{"team": "a", "gone": nil}}
	props["insertPorts"] = map[string]any{"graphitePort": "2003", "openTSDBPort": "4242"}
	props["streamAggrConfig"] = map[string]any{
		"keepInput": true,
		"rules":     []any{map[string]any{"interval": "1m", "outputs": []any{"total"}, "match": []any{"a_total", "b_total"}}},
	}
	props["vmBackup"] = map[string]any{
		"destination": "s3://backups/vm",
		"extraArgs":   map[string]any{"maxBytesPerSecond": "1000", "gone": nil},
	}
	return props
}

func fullVMAgent() map[string]any {
	props := vmFullParts()
	key := func(name string) map[string]any { return map[string]any{"name": name, "key": "key"} }
	props["remoteWrite"] = []any{map[string]any{
		"url":                    "http://metrics:8428/api/v1/write",
		"basicAuth":              map[string]any{"username": key("auth"), "password": key("auth")},
		"tlsConfig":              map[string]any{"serverName": "metrics", "insecureSkipVerify": false},
		"inlineUrlRelabelConfig": []any{map[string]any{"action": "drop", "source_labels": []any{"a"}, "regex": []any{"b", "c"}}},
		"maxDiskUsage":           "1GB",
		"sendTimeout":            "30s",
	}}
	props["remoteWriteSettings"] = map[string]any{"maxDiskUsagePerURL": 1000000, "label": map[string]any{"cluster": "a", "gone": nil}}
	props["scrapeInterval"] = "30s"
	props["externalLabels"] = map[string]any{"cluster": "a", "gone": nil}
	props["serviceScrapeNamespaceSelector"] = map[string]any{"matchLabels": map[string]any{"team": "a", "gone": nil}}
	props["inlineScrapeConfig"] = "- job_name: a\n"
	props["shardCount"] = 2
	return props
}

// TestVMDepth_SameOutput holds what a full document of a VictoriaMetrics kind
// builds: publishing the fields below a property changes no output
// (go-kure/launcher#2069). UPDATE_VM_GOLDEN=1 writes the files.
func TestVMDepth_SameOutput(t *testing.T) {
	for _, tc := range []struct {
		kind, golden string
		props        map[string]any
	}{
		{kind: "vm-single", golden: "vm_depth_single.golden.yaml", props: fullVMSingle()},
		{kind: "vm-agent", golden: "vm_depth_agent.golden.yaml", props: fullVMAgent()},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			got, err := buildWorkload(tc.kind, tc.props)
			if err != nil {
				t.Fatalf("build: %v", err)
			}
			path := filepath.Join("testdata", tc.golden)
			if os.Getenv("UPDATE_VM_GOLDEN") != "" {
				if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
					t.Fatalf("write %s: %v", path, err)
				}
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read %s: %v", path, err)
			}
			if got != string(want) {
				t.Errorf("the build differs from %s:\n%s", path, got)
			}
		})
	}
}
