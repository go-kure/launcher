package components_test

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

// mariadbNestedSets are the fixed sets a mariadb publishes below a property,
// each with a value of the set.
var mariadbNestedSets = map[string]string{
	"bootstrapFrom.backupContentType":           "Logical",
	"bootstrapFrom.logLevel":                    "debug",
	"galera.agent.imagePullPolicy":              "Always",
	"galera.initContainer.imagePullPolicy":      "Always",
	"galera.sst":                                "rsync",
	"initContainers[].imagePullPolicy":          "Always",
	"metrics.exporter.imagePullPolicy":          "Always",
	"primaryService.type":                       "NodePort",
	"replication.agent.imagePullPolicy":         "IfNotPresent",
	"replication.initContainer.imagePullPolicy": "IfNotPresent",
	"replication.replica.gtid":                  "SlavePos",
	"replication.semiSyncWaitPoint":             "AfterCommit",
	"secondaryService.type":                     "NodePort",
	"service.type":                              "NodePort",
	"sidecarContainers[].imagePullPolicy":       "Always",
	"updateStrategy.type":                       "OnDelete",

	// The CRD has no set on these; the kind published them before full depth.
	"podSecurityContext.fsGroupChangePolicy":         "Always",
	"primaryService.externalTrafficPolicy":           "Local",
	"primaryService.sessionAffinity":                 "ClientIP",
	"secondaryService.externalTrafficPolicy":         "Local",
	"secondaryService.sessionAffinity":               "ClientIP",
	"service.externalTrafficPolicy":                  "Local",
	"service.sessionAffinity":                        "ClientIP",
	"tolerations[].effect":                           "NoSchedule",
	"tolerations[].operator":                         "Exists",
	"topologySpreadConstraints[].nodeAffinityPolicy": "Honor",
	"topologySpreadConstraints[].nodeTaintsPolicy":   "Ignore",
	"topologySpreadConstraints[].whenUnsatisfiable":  "ScheduleAnyway",
}

// nestedSetPaths returns the path of every fixed set below a property of fields.
func nestedSetPaths(path string, fields map[string]oam.PropertySchema) []string {
	var out []string
	for name, field := range fields {
		at := path + name
		if path != "" && len(field.Enum) > 0 {
			out = append(out, at)
		}
		if field.Items != nil {
			at, field = at+"[]", *field.Items
		}
		out = append(out, nestedSetPaths(at+".", field.Properties)...)
	}
	return out
}

// withFieldAt writes value at path of a copy of props, under the last name as
// written in key. A list is written through its first element.
func withFieldAt(props map[string]any, path, key string, value any) map[string]any {
	out := maps.Clone(props)
	name, rest, nested := strings.Cut(path, ".")
	if !nested {
		delete(out, name)
		out[key] = value
		return out
	}
	if list, isList := strings.CutSuffix(name, "[]"); isList {
		items := slices.Clone(out[list].([]any))
		items[0] = withFieldAt(items[0].(map[string]any), rest, key, value)
		out[list] = items
		return out
	}
	out[name] = withFieldAt(out[name].(map[string]any), rest, key, value)
	return out
}

// TestMariadbDepth_ServerNestedSets holds every fixed set a mariadb publishes
// below a property, under the exact key and another letter case: a value
// outside is refused, naming the path as written, and a value of the set builds.
// The empty string, which the build refuses at every place of the second list,
// is refused by the schema too.
func TestMariadbDepth_ServerNestedSets(t *testing.T) {
	published := nestedSetPaths("", (&components.MariadbHandler{}).PropertySchema())
	slices.Sort(published)
	if want := slices.Sorted(maps.Keys(mariadbNestedSets)); !slices.Equal(published, want) {
		t.Errorf("published nested sets:\n%v\nwant:\n%v", published, want)
	}
	for path, member := range mariadbNestedSets {
		last := path[strings.LastIndex(path, ".")+1:]
		for _, key := range []string{last, strings.ToUpper(last[:1]) + last[1:]} {
			t.Run(strconv.Quote(path+" as "+key), func(t *testing.T) {
				checkErr, _ := buildDocument("mariadb", withFieldAt(fullMariadb(), path, key, "Custom"))
				if checkErr == nil || !strings.Contains(checkErr.Error(), key+": value Custom not in allowed set") {
					t.Errorf("schema check of a value outside the set: %v", checkErr)
				}
				checkErr, buildErr := buildDocument("mariadb", withFieldAt(fullMariadb(), path, key, member))
				if checkErr != nil || buildErr != nil {
					t.Errorf("%s: check %v, build %v", member, checkErr, buildErr)
				}
			})
		}
	}
	for _, path := range []string{"bootstrapFrom.logLevel", "primaryService.type", "secondaryService.type", "service.type", "updateStrategy.type"} {
		last := path[strings.LastIndex(path, ".")+1:]
		if checkErr, _ := buildDocument("mariadb", withFieldAt(fullMariadb(), path, last, "")); checkErr == nil || !strings.Contains(checkErr.Error(), "not in allowed set") {
			t.Errorf("%s: \"\": schema check: %v", path, checkErr)
		}
	}
}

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

// fullMariadb is a mariadb that writes a field in each part of the spec, with a
// null entry in each map it writes. A build drops a null entry. It enables
// replication and writes galera disabled, so that both sections are read.
func fullMariadb() map[string]any {
	const img = "registry.example/team/mariadb:11.8.5"
	named := func(name string) map[string]any { return map[string]any{"name": name} }
	key := func(name string) map[string]any { return map[string]any{"name": name, "key": "key"} }
	entries := func() map[string]any { return map[string]any{"team": "a", "gone": nil} }
	metadata := func() map[string]any { return map[string]any{"labels": entries(), "annotations": entries()} }
	quantities := func() map[string]any { return map[string]any{"cpu": "100m", "memory": "64Mi", "gone": nil} }
	resources := func() map[string]any { return map[string]any{"limits": quantities(), "requests": quantities()} }
	selector := map[string]any{
		"matchLabels":      entries(),
		"matchExpressions": []any{map[string]any{"key": "app", "operator": "In", "values": []any{"db"}}},
	}
	term := map[string]any{"topologyKey": "kubernetes.io/hostname", "labelSelector": selector}
	nodeTerm := map[string]any{"matchExpressions": []any{map[string]any{"key": "disk", "operator": "Exists"}}}
	probe := func() map[string]any {
		return map[string]any{"exec": map[string]any{"command": []any{"true"}}, "periodSeconds": 10}
	}
	service := func(kind string) map[string]any {
		return map[string]any{"type": kind, "metadata": metadata(), "sessionAffinity": "None"}
	}
	connection := func(secret string) map[string]any {
		return map[string]any{"secretName": secret, "secretTemplate": map[string]any{"metadata": metadata(), "key": "dsn"}, "port": 3306, "params": entries()}
	}
	container := func(name string) map[string]any {
		return map[string]any{"name": name, "image": img, "imagePullPolicy": "IfNotPresent", "command": []any{"true"},
			"env": []any{map[string]any{"name": "A", "value": "b"}}, "resources": resources()}
	}
	agent := func() map[string]any {
		return map[string]any{"image": img, "imagePullPolicy": "Always", "port": 5555, "probePort": 5566,
			"gracefulShutdownTimeout": "5s", "resources": resources(),
			"kubernetesAuth": map[string]any{"enabled": true, "authDelegatorRoleName": "db"}}
	}
	initContainer := func() map[string]any {
		return map[string]any{"image": img, "imagePullPolicy": "Always", "args": []any{"init"}, "resources": resources()}
	}
	return map[string]any{
		"image": img, "imagePullPolicy": "IfNotPresent", "imagePullSecrets": []any{named("registry")},
		"args": []any{"--verbose"}, "env": []any{map[string]any{"name": "TZ", "value": "UTC"}},
		"envFrom":       []any{map[string]any{"configMapRef": named("env")}},
		"volumeMounts":  []any{map[string]any{"name": "extra", "mountPath": "/extra"}},
		"volumes":       []any{map[string]any{"name": "extra", "emptyDir": map[string]any{}}},
		"livenessProbe": probe(), "readinessProbe": probe(), "startupProbe": probe(),
		"resources": resources(),
		"securityContext": map[string]any{
			"runAsUser": 999, "runAsNonRoot": true, "allowPrivilegeEscalation": false,
			"capabilities": map[string]any{"drop": []any{"ALL"}},
		},
		"podMetadata":        metadata(),
		"podSecurityContext": map[string]any{"runAsNonRoot": true, "fsGroup": 999, "supplementalGroups": []any{1000}},
		"serviceAccountName": "db",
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
		"nodeSelector":      entries(),
		"tolerations":       []any{map[string]any{"key": "db", "operator": "Equal", "value": "yes", "effect": "NoSchedule"}},
		"priorityClassName": "high",
		"topologySpreadConstraints": []any{map[string]any{"maxSkew": 1, "topologyKey": "zone",
			"whenUnsatisfiable": "DoNotSchedule", "labelSelector": selector}},
		"initContainers":           []any{container("init")},
		"sidecarContainers":        []any{container("side")},
		"suspend":                  false,
		"inheritMetadata":          metadata(),
		"rootPasswordSecretKeyRef": map[string]any{"name": "root", "key": "password", "generate": true},
		"database":                 "shop", "username": "shop", "cleanupPolicy": "Delete", "timeZone": "UTC",
		"passwordSecretKeyRef": map[string]any{"name": "user", "key": "password"},
		"myCnf":                "[mariadb]\n",
		"myCnfConfigMapKeyRef": key("mycnf"),
		"storage": map[string]any{"size": "1Gi", "storageClassName": "fast", "resizeInUseVolumes": true,
			"waitForVolumeResize": true,
			"volumeClaimTemplate": map[string]any{"accessModes": []any{"ReadWriteOnce"}, "selector": selector,
				"resources": map[string]any{"requests": map[string]any{"storage": "1Gi", "gone": nil}},
				"metadata":  metadata()}},
		"bootstrapFrom": map[string]any{"backupRef": map[string]any{"name": "nightly", "kind": "Backup"},
			"backupContentType": "Logical", "logLevel": "debug"},
		"metrics": map[string]any{"enabled": true,
			"exporter":       map[string]any{"image": img, "imagePullPolicy": "Always", "port": 9104, "resources": resources()},
			"serviceMonitor": map[string]any{"prometheusRelease": "prom", "jobLabel": "db", "interval": "30s", "scrapeTimeout": "10s"},
			"username":       "exporter", "passwordSecretKeyRef": map[string]any{"name": "exporter", "key": "password"}},
		"replication": map[string]any{"enabled": true,
			"primary":         map[string]any{"podIndex": 0, "autoFailover": true},
			"replica":         map[string]any{"gtid": "CurrentPos", "replPasswordSecretKeyRef": key("repl")},
			"agent":           agent(),
			"initContainer":   initContainer(),
			"semiSyncEnabled": true, "semiSyncWaitPoint": "AfterSync"},
		"galera": map[string]any{"enabled": false, "sst": "mariabackup", "agent": agent(), "initContainer": initContainer(),
			"providerOptions": entries(),
			"config":          map[string]any{"reuseStorageVolume": true}},
		"tls":                     map[string]any{"enabled": true, "required": false},
		"replicas":                3,
		"replicasAllowEvenNumber": false,
		"port":                    3306,
		"servicePorts":            []any{map[string]any{"name": "admin", "port": 3307}},
		"podDisruptionBudget":     map[string]any{"maxUnavailable": "33%"},
		"updateStrategy": map[string]any{"type": "RollingUpdate",
			"rollingUpdate": map[string]any{"maxUnavailable": 1, "partition": 0}, "autoUpdateDataPlane": false},
		"service": service("LoadBalancer"), "primaryService": service("ClusterIP"), "secondaryService": service("ClusterIP"),
		"connection": connection("db"), "primaryConnection": connection("db-primary"), "secondaryConnection": connection("db-secondary"),
	}
}

// TestMariadbDepth_ServerSameOutput holds what a full mariadb builds: publishing
// the fields below a property changes no output (go-kure/launcher#2069).
// UPDATE_MARIADB_GOLDEN=1 writes the file.
func TestMariadbDepth_ServerSameOutput(t *testing.T) {
	got, err := buildWorkload("mariadb", fullMariadb())
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	path := filepath.Join("testdata", "mariadb_depth_server.golden.yaml")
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
