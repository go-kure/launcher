package components_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fullMariadbBackup is a mariadb-backup that writes a field in each part of the
// spec, with a null entry in each map it writes. A build drops a null entry.
func fullMariadbBackup() map[string]any {
	named := func(name string) map[string]any { return map[string]any{"name": name} }
	key := func(name string) map[string]any { return map[string]any{"name": name, "key": "key"} }
	entries := func() map[string]any { return map[string]any{"team": "a", "gone": nil} }
	metadata := func() map[string]any { return map[string]any{"labels": entries(), "annotations": entries()} }
	quantities := func() map[string]any { return map[string]any{"cpu": "100m", "memory": "64Mi", "gone": nil} }
	selector := map[string]any{
		"matchLabels":      entries(),
		"matchExpressions": []any{map[string]any{"key": "app", "operator": "In", "values": []any{"db"}}},
	}
	term := map[string]any{"topologyKey": "kubernetes.io/hostname", "labelSelector": selector}
	nodeTerm := map[string]any{"matchExpressions": []any{map[string]any{"key": "disk", "operator": "Exists"}}}
	return map[string]any{
		"args": []any{"--single-transaction"},
		"resources": map[string]any{
			"limits": quantities(), "requests": quantities(),
		},
		"securityContext": map[string]any{
			"runAsUser": 999, "runAsGroup": 999, "runAsNonRoot": true, "readOnlyRootFilesystem": true,
			"allowPrivilegeEscalation": false, "capabilities": map[string]any{"drop": []any{"ALL"}},
		},
		"podMetadata":        metadata(),
		"imagePullSecrets":   []any{named("registry")},
		"podSecurityContext": map[string]any{"runAsNonRoot": true, "fsGroup": 999, "supplementalGroups": []any{1000}},
		"serviceAccountName": "backup",
		"affinity": map[string]any{
			"antiAffinityEnabled": true,
			"podAntiAffinity": map[string]any{
				"requiredDuringSchedulingIgnoredDuringExecution":  []any{term},
				"preferredDuringSchedulingIgnoredDuringExecution": []any{map[string]any{"weight": 10, "podAffinityTerm": term}},
			},
			"nodeAffinity": map[string]any{
				"requiredDuringSchedulingIgnoredDuringExecution":  map[string]any{"nodeSelectorTerms": []any{nodeTerm}},
				"preferredDuringSchedulingIgnoredDuringExecution": []any{map[string]any{"weight": 5, "preference": nodeTerm}},
			},
		},
		"nodeSelector":               entries(),
		"tolerations":                []any{map[string]any{"key": "db", "operator": "Equal", "value": "yes", "effect": "NoSchedule"}},
		"priorityClassName":          "high",
		"successfulJobsHistoryLimit": 2,
		"failedJobsHistoryLimit":     3,
		"timeZone":                   "Europe/Brussels",
		"mariaDbRef":                 map[string]any{"name": "db", "kind": "MariaDB"},
		"compression":                "gzip",
		"compressionThreads":         2,
		"stagingStorage": map[string]any{"persistentVolumeClaim": map[string]any{
			"accessModes": []any{"ReadWriteOnce"}, "storageClassName": "fast", "selector": selector,
			"resources": map[string]any{"requests": map[string]any{"storage": "1Gi", "gone": nil}},
		}},
		"storage": map[string]any{"s3": map[string]any{
			"bucket": "backups", "endpoint": "s3.example.com", "region": "eu", "prefix": "db/",
			"accessKeyIdSecretKeyRef": key("s3-id"), "secretAccessKeySecretKeyRef": key("s3-secret"),
			"sessionTokenSecretKeyRef": key("s3-token"),
			"tls":                      map[string]any{"enabled": true, "caSecretKeyRef": key("s3-ca")},
			"ssec":                     map[string]any{"customerKeySecretKeyRef": key("s3-ssec")},
		}},
		"schedule":         map[string]any{"cron": "0 2 * * *", "suspend": false},
		"maxRetention":     "24h",
		"databases":        []any{"shop"},
		"ignoreGlobalPriv": true,
		"logLevel":         "debug",
		"backoffLimit":     3,
		"restartPolicy":    "Never",
		"inheritMetadata":  metadata(),
	}
}

// TestMariadbDepth_SetReadsAnyKeyCase holds that a published set binds a key in
// any letter case, as the strict decode reads it: a value outside is refused as
// under the exact key, and a member builds what the exact key builds.
func TestMariadbDepth_SetReadsAnyKeyCase(t *testing.T) {
	with := func(key, effect string) map[string]any {
		props := fullMariadbBackup()
		props["tolerations"] = []any{map[string]any{"key": "db", "operator": "Equal", "value": "yes", key: effect}}
		return props
	}

	exact, _ := buildDocument("mariadb-backup", with("effect", "Custom"))
	folded, _ := buildDocument("mariadb-backup", with("Effect", "Custom"))
	// The two messages differ only in the path, which names the key as written.
	const refusal = ": value Custom not in allowed set"
	if exact == nil || folded == nil ||
		!strings.Contains(exact.Error(), ".effect"+refusal) || !strings.Contains(folded.Error(), ".Effect"+refusal) ||
		strings.Replace(folded.Error(), ".Effect:", ".effect:", 1) != exact.Error() {
		t.Errorf("schema check of a value outside the set:\neffect: %v\nEffect: %v", exact, folded)
	}

	checkErr, buildErr := buildDocument("mariadb-backup", with("Effect", "NoSchedule"))
	if checkErr != nil || buildErr != nil {
		t.Fatalf("Effect: NoSchedule: check %v, build %v", checkErr, buildErr)
	}
	got, err := buildWorkload("mariadb-backup", with("Effect", "NoSchedule"))
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	// The golden file was taken with the exact key, before full depth.
	want, err := os.ReadFile(filepath.Join("testdata", "mariadb_depth_backup.golden.yaml"))
	if err != nil {
		t.Fatalf("read the golden file: %v", err)
	}
	if got != string(want) {
		t.Errorf("Effect: NoSchedule builds another object:\n%s", got)
	}
}

// TestMariadbDepth_SameOutput holds what a full mariadb-backup builds:
// publishing the fields below a property changes no output
// (go-kure/launcher#2069). UPDATE_MARIADB_GOLDEN=1 writes the file.
func TestMariadbDepth_SameOutput(t *testing.T) {
	got, err := buildWorkload("mariadb-backup", fullMariadbBackup())
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	path := filepath.Join("testdata", "mariadb_depth_backup.golden.yaml")
	if os.Getenv("UPDATE_MARIADB_GOLDEN") != "" {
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
}
