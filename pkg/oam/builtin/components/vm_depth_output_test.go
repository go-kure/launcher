package components_test

import (
	"maps"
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

// fullVMAnomaly leaves out logFormat and serviceSpec, which VMAnomaly has not.
func fullVMAnomaly() map[string]any {
	props := vmFullParts()
	delete(props, "logFormat")
	delete(props, "serviceSpec")
	props["reader"] = map[string]any{"datasourceURL": "http://metrics:8428", "samplingPeriod": "1m", "tz": "UTC"}
	props["writer"] = map[string]any{"datasourceURL": "http://metrics:8428", "metricFormat": map[string]any{"__name__": "vm", "for": "q"}}
	props["monitoring"] = map[string]any{"pull": map[string]any{"port": "8490"}}
	props["server"] = map[string]any{"port": "8491"}
	props["configSelector"] = map[string]any{"matchLabels": map[string]any{"team": "a", "gone": nil}}
	props["shardCount"] = 2
	props["claimTemplates"] = []any{map[string]any{
		"metadata": map[string]any{"name": "extra"},
		"spec":     map[string]any{"accessModes": []any{"ReadWriteOnce"}, "resources": map[string]any{"requests": map[string]any{"storage": "1Gi", "gone": nil}}},
	}}
	return props
}

func fullVLAgent() map[string]any {
	props := vmFullParts()
	key := func(name string) map[string]any { return map[string]any{"name": name, "key": "key"} }
	props["remoteWrite"] = []any{map[string]any{
		"url":          "http://logs:9428/internal/insert",
		"basicAuth":    map[string]any{"username": key("auth"), "password": key("auth")},
		"tlsConfig":    map[string]any{"serverName": "logs", "insecureSkipVerify": false},
		"sendTimeout":  "30s",
		"maxDiskUsage": "1GB",
	}}
	props["remoteWriteSettings"] = map[string]any{"maxDiskUsagePerURL": 1000000, "queues": 2}
	props["syslogSpec"] = map[string]any{"tcpListeners": []any{map[string]any{"listenPort": 514, "streamFields": `["a"]`}}}
	props["claimTemplates"] = []any{map[string]any{
		"metadata": map[string]any{"name": "extra"},
		"spec":     map[string]any{"accessModes": []any{"ReadWriteOnce"}, "resources": map[string]any{"requests": map[string]any{"storage": "1Gi", "gone": nil}}},
	}}
	return props
}

// vmFullSection is the shared parts as one section of a several-workload kind
// takes them: what the spec sets at its top is left out.
func vmFullSection() map[string]any {
	props := vmFullParts()
	for _, key := range []string{"license", "managedMetadata", "imagePullSecrets", "serviceAccountName"} {
		delete(props, key)
	}
	props["podDisruptionBudget"] = map[string]any{"maxUnavailable": 1}
	return props
}

func fullVMCluster() map[string]any {
	claim := func() map[string]any {
		return map[string]any{"volumeClaimTemplate": map[string]any{"spec": map[string]any{
			"accessModes": []any{"ReadWriteOnce"}, "resources": map[string]any{"requests": map[string]any{"storage": "1Gi", "gone": nil}},
		}}}
	}
	storage := vmFullSection()
	storage["storage"] = claim()
	storage["storageDataPath"] = "/data"
	storage["rollingUpdateStrategy"] = "RollingUpdate"
	storage["vmBackup"] = map[string]any{
		"destination": "s3://backups/vm",
		"extraArgs":   map[string]any{"maxBytesPerSecond": "1000", "gone": nil},
	}
	selectSection := vmFullSection()
	selectSection["storage"] = claim()
	selectSection["cacheMountPath"] = "/cache"
	selectSection["rollingUpdateStrategy"] = "RollingUpdate"
	selectSection["extraStorageNodes"] = []any{map[string]any{"addr": "storage.example.com:8400"}}
	selectSection["hpa"] = map[string]any{"minReplicas": 1, "maxReplicas": 3}
	insert := vmFullSection()
	insert["insertPorts"] = map[string]any{"graphitePort": "2003", "openTSDBPort": "4242"}
	insert["updateStrategy"] = "RollingUpdate"
	insert["rollingUpdate"] = map[string]any{"maxSurge": 1}
	balancer := vmFullSection()
	balancer["updateStrategy"] = "RollingUpdate"
	return map[string]any{
		"retentionPeriod":      "30d",
		"replicationFactor":    1,
		"clusterVersion":       "v1.0.0-cluster",
		"clusterDomainName":    "cluster.local",
		"imagePullSecrets":     []any{map[string]any{"name": "registry"}},
		"serviceAccountName":   "metrics",
		"license":              map[string]any{"keyRef": map[string]any{"name": "license", "key": "key"}},
		"managedMetadata":      map[string]any{"labels": map[string]any{"team": "a", "gone": nil}},
		"useStrictSecurity":    true,
		"vmstorage":            storage,
		"vmselect":             selectSection,
		"vminsert":             insert,
		"requestsLoadBalancer": map[string]any{"enabled": true, "spec": balancer},
	}
}

// fullVMEstimator writes the shared parts into each of the two sections, a
// VMEstimator holding its pod fields below storage and select.
func fullVMEstimator() map[string]any {
	section := vmFullSection
	storage := section()
	storage["rollingUpdateStrategy"] = "RollingUpdate"
	selectSection := section()
	selectSection["updateStrategy"] = "RollingUpdate"
	selectSection["rollingUpdate"] = map[string]any{"maxSurge": 1}
	selectSection["hpa"] = map[string]any{"minReplicas": 1, "maxReplicas": 3}
	return map[string]any{
		"componentVersion":   "v1.0.0",
		"clusterDomainName":  "cluster.local",
		"imagePullSecrets":   []any{map[string]any{"name": "registry"}},
		"serviceAccountName": "metrics",
		"managedMetadata":    map[string]any{"labels": map[string]any{"team": "a", "gone": nil}},
		"useStrictSecurity":  true,
		"streams": []any{map[string]any{
			"interval": "1m", "calculate_churn": true, "filter": `{job="api"}`, "group_by": []any{"job"},
			"group_limit": 100, "buckets": 8, "hll_precision": 12, "hll_sparse": true,
			"labels": map[string]any{"team": "a", "gone": nil}, "min_cardinality": 10,
		}},
		"storage": storage,
		"select":  selectSection,
	}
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

// TestVMDepth_RefusesNewSets: each set the schemas of vm-anomaly and the log
// and trace instance kinds gain from the CRDs refuses a value outside it.
func TestVMDepth_RefusesNewSets(t *testing.T) {
	const bad = "loud"
	remoteWrite := []any{map[string]any{"url": "http://logs:9428/insert/native"}}
	reader := map[string]any{"datasourceURL": "http://metrics:8428", "samplingPeriod": "1m"}
	writer := map[string]any{"datasourceURL": "http://metrics:8428"}
	// base is what each kind needs beside the value under test.
	base := map[string]map[string]any{
		"vl-single":  {},
		"vl-agent":   {"remoteWrite": remoteWrite},
		"vm-anomaly": {"reader": reader, "writer": writer},
		"vt-single":  {},
		"vt-agent":   {"remoteWrite": remoteWrite},
		"vm-cluster": {"retentionPeriod": "30d"},
		"vl-cluster": {},
		"vt-cluster": {},
		"vm-estimator": {
			"streamsConfigMap": map[string]any{"name": "streams", "key": "streams.yaml"},
		},
	}
	syslog := map[string]any{"tcpListeners": []any{map[string]any{"listenPort": 514, "tlsConfig": map[string]any{"minVersion": bad}}}}
	grpc := map[string]any{"listenPort": 4317, "tlsConfig": map[string]any{"minVersion": bad}}
	budget := map[string]any{"unhealthyPodEvictionPolicy": bad}
	type refusal struct {
		kinds    []string
		property string
		value    any
		field    string
	}
	cases := []refusal{
		{[]string{"vl-single", "vl-agent", "vm-anomaly", "vt-single", "vt-agent"}, "logLevel", bad, "logLevel"},
		{[]string{"vl-single", "vl-agent", "vt-single", "vt-agent"}, "logFormat", bad, "logFormat"},
		{[]string{"vl-single", "vl-agent"}, "syslogSpec", syslog, "minVersion"},
		{[]string{"vt-single", "vt-agent"}, "grpcSpec", grpc, "minVersion"},
		{[]string{"vl-agent", "vm-anomaly", "vt-agent"}, "podDisruptionBudget", budget, "unhealthyPodEvictionPolicy"},
		{[]string{"vt-agent"}, "remoteWrite", []any{map[string]any{"url": "http://traces:10428", "format": bad}}, "format"},
		{[]string{"vt-agent"}, "serviceScrapeSpec", map[string]any{"discoveryRole": bad, "endpoints": []any{}}, "discoveryRole"},
		{[]string{"vt-agent"}, "serviceScrapeSpec", map[string]any{"endpoints": []any{map[string]any{"scheme": bad}}}, "scheme"},
		{[]string{"vm-anomaly"}, "reader", map[string]any{"class": bad, "datasourceURL": "http://metrics:8428", "samplingPeriod": "1m"}, "class"},
		{[]string{"vm-cluster"}, "vmstorage", map[string]any{"vmBackup": map[string]any{"logFormat": bad}}, "logFormat"},
		{[]string{"vm-cluster"}, "vmstorage", map[string]any{"vmBackup": map[string]any{"logLevel": bad}}, "logLevel"},
		{[]string{"vl-cluster"}, "vlinsert", map[string]any{"syslogSpec": syslog}, "minVersion"},
		{[]string{"vt-cluster"}, "insert", map[string]any{"grpcSpec": grpc}, "minVersion"},
	}
	// The sets of each section of a kind that runs several workloads.
	for _, of := range []struct {
		kind     string
		sections []string
	}{
		{"vm-cluster", []string{"vminsert", "vmselect", "vmstorage"}},
		{"vl-cluster", []string{"vlinsert", "vlselect", "vlstorage"}},
		{"vt-cluster", []string{"insert", "select", "storage"}},
		{"vm-estimator", []string{"select", "storage"}},
	} {
		for _, section := range of.sections {
			kinds := []string{of.kind}
			cases = append(cases,
				refusal{kinds, section, map[string]any{"logFormat": bad}, "logFormat"},
				refusal{kinds, section, map[string]any{"logLevel": bad}, "logLevel"},
				refusal{kinds, section, map[string]any{"podDisruptionBudget": budget}, "unhealthyPodEvictionPolicy"},
			)
		}
	}
	for _, tc := range cases {
		for _, kind := range tc.kinds {
			t.Run(kind+"/"+tc.property+"/"+tc.field, func(t *testing.T) {
				props := maps.Clone(base[kind])
				props[tc.property] = tc.value
				_, err := buildWorkload(kind, props)
				if err == nil || !strings.Contains(err.Error(), tc.field+": value "+bad+" not in allowed set") {
					t.Errorf("err = %v, want %s refused by its set", err, tc.field)
				}
			})
		}
	}
}

// TestVMDepth_RefusesScalarVPA holds that a section's vpa, which the operator
// reads as an object, is refused as a value of another type, and that a null one
// builds what leaving it out builds.
func TestVMDepth_RefusesScalarVPA(t *testing.T) {
	zoned := func(cluster, store string) func(map[string]any) map[string]any {
		return func(section map[string]any) map[string]any {
			part := map[string]any{"spec": map[string]any{store: section}}
			return map[string]any{"zones": []any{map[string]any{"name": "a", cluster: part}}}
		}
	}
	for _, tc := range []struct {
		kind, at string
		props    func(section map[string]any) map[string]any
	}{
		{"vm-cluster", "vmstorage.vpa", func(section map[string]any) map[string]any {
			return map[string]any{"retentionPeriod": "30d", "vmstorage": section}
		}},
		{"vm-distributed", "zones[0].vmcluster.spec.vmstorage.vpa", zoned("vmcluster", "vmstorage")},
		{"vl-distributed", "zones[0].vlcluster.spec.vlstorage.vpa", zoned("vlcluster", "vlstorage")},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			build := func(section map[string]any) (string, error) {
				return buildWorkload(tc.kind, tc.props(section))
			}
			if _, err := build(map[string]any{"vpa": "auto"}); err == nil || !strings.Contains(err.Error(), tc.at) {
				t.Errorf("err = %v, want %s refused", err, tc.at)
			}
			without, err := build(map[string]any{})
			if err != nil {
				t.Fatalf("build without vpa: %v", err)
			}
			null, err := build(map[string]any{"vpa": nil})
			if err != nil {
				t.Fatalf("build with a null vpa: %v", err)
			}
			if null != without {
				t.Errorf("a null vpa builds:\n%s\nwant what leaving it out builds:\n%s", null, without)
			}
		})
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
		{kind: "vl-agent", golden: "vm_depth_vlagent.golden.yaml", props: fullVLAgent()},
		{kind: "vm-anomaly", golden: "vm_depth_anomaly.golden.yaml", props: fullVMAnomaly()},
		{kind: "vm-cluster", golden: "vm_depth_cluster.golden.yaml", props: fullVMCluster()},
		{kind: "vm-estimator", golden: "vm_depth_estimator.golden.yaml", props: fullVMEstimator()},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			got, err := buildWorkload(tc.kind, tc.props)
			if err != nil {
				t.Fatalf("build: %v", err)
			}
			path := filepath.Join("testdata", tc.golden)
			if os.Getenv("UPDATE_VM_GOLDEN") == "1" {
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
