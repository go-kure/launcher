package components_test

import (
	"os"
	"path/filepath"
	"strings"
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

func fullVMAlert() map[string]any {
	props := vmFullParts()
	props["datasource"] = map[string]any{"url": "http://metrics:8428"}
	props["notifiers"] = []any{map[string]any{"url": "http://alerts:9093"}}
	props["remoteRead"] = map[string]any{"url": "http://metrics:8428"}
	props["remoteWrite"] = map[string]any{"url": "http://metrics:8428", "concurrency": 2}
	props["evaluationInterval"] = "30s"
	props["externalLabels"] = map[string]any{"cluster": "a", "gone": nil}
	props["ruleSelector"] = map[string]any{"matchLabels": map[string]any{"team": "a", "gone": nil}}
	return props
}

func fullVMAlertmanager() map[string]any {
	props := vmFullParts()
	delete(props, "license") // VMAlertmanager has none
	props["retention"] = "120h"
	props["configSecret"] = "alertmanager"
	props["routePrefix"] = "/"
	props["claimTemplates"] = []any{map[string]any{
		"metadata": map[string]any{"name": "extra"},
		"spec":     map[string]any{"accessModes": []any{"ReadWriteOnce"}, "resources": map[string]any{"requests": map[string]any{"storage": "1Gi", "gone": nil}}},
	}}
	props["tracingConfig"] = map[string]any{"endpoint": "otel:4317", "insecure": true}
	return props
}

func fullVMAlertmanagerConfig() map[string]any {
	return map[string]any{
		"route": map[string]any{
			"receiver": "team", "group_by": []any{"alertname"},
			"routes": []any{map[string]any{"receiver": "team", "matchers": []any{`severity="page"`}}},
		},
		"receivers": []any{map[string]any{
			"name":            "team",
			"webhook_configs": []any{map[string]any{"url": "http://hooks:8080", "send_resolved": true}},
			"webex_configs":   []any{map[string]any{"room_id": "room"}},
		}},
		"inhibit_rules":  []any{map[string]any{"equal": []any{"alertname"}, "source_matchers": []any{`severity="page"`}}},
		"time_intervals": []any{map[string]any{"name": "nights", "time_intervals": []any{map[string]any{"weekdays": []any{"saturday"}}}}},
	}
}

func fullVMAuth() map[string]any {
	props := vmFullParts()
	props["selectAllByDefault"] = true
	props["userSelector"] = map[string]any{"matchLabels": map[string]any{"team": "a", "gone": nil}}
	props["unauthorizedUserAccessSpec"] = map[string]any{
		"url_prefix": "http://metrics:8428",
	}
	props["ingress"] = map[string]any{"class_name": "nginx", "host": "metrics.example.com", "labels": map[string]any{"team": "a", "gone": nil}}
	return props
}

// TestVMDepth_UnsignedModulus: modulus is unsigned 64 bits wide, and a value
// above the signed maximum builds as it did before the fields below a property
// were published (go-kure/launcher#2069).
func TestVMDepth_UnsignedModulus(t *testing.T) {
	props := fullVMSingle()
	props["inlineRelabelConfig"] = []any{map[string]any{"action": "hashmod", "source_labels": []any{"a"}, "target_label": "b", "modulus": uint64(1) << 63}}
	got, err := buildWorkload("vm-single", props)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if !strings.Contains(got, "modulus: 9223372036854775808") {
		t.Errorf("the build does not write the modulus:\n%s", got)
	}
}

// TestVMDepth_RefusesOutsideCRDSet: a value outside a fixed set the CRD has,
// which the build took before, is refused.
func TestVMDepth_RefusesOutsideCRDSet(t *testing.T) {
	props := fullVMAgent()
	props["logLevel"] = "loud"
	_, err := buildWorkload("vm-agent", props)
	if err == nil || !strings.Contains(err.Error(), "logLevel: value loud not in allowed set") {
		t.Errorf("err = %v, want logLevel refused by its set", err)
	}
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
		{kind: "vm-alert", golden: "vm_depth_alert.golden.yaml", props: fullVMAlert()},
		{kind: "vm-alertmanager", golden: "vm_depth_alertmanager.golden.yaml", props: fullVMAlertmanager()},
		{kind: "vm-alertmanager-config", golden: "vm_depth_alertmanager_config.golden.yaml", props: fullVMAlertmanagerConfig()},
		{kind: "vm-auth", golden: "vm_depth_auth.golden.yaml", props: fullVMAuth()},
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
