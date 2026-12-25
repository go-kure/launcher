package components_test

import (
	"testing"
	"time"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

// A full prometheus, alertmanager and thanosruler, with a null entry in the maps
// they take, a Go caller's time.Time under string fields and a []byte under an
// integer-or-string port, pass the schema check and build the bytes they built
// before their schemas published every field of the CRD (go-kure/launcher#2069).

func monitoringServerCommon(image string) map[string]any {
	when := time.Date(2026, time.December, 24, 0, 0, 0, 0, time.UTC)
	return map[string]any{
		"replicas": 2, "version": "v3.5.0", "image": image, "logLevel": "info", "logFormat": "json",
		"routePrefix": "/", "serviceName": "web",
		"nodeSelector": map[string]any{"disk": "ssd", "since": when, "gone": nil},
		"podMetadata": map[string]any{
			"labels":      map[string]any{"team": "web", "gone": nil},
			"annotations": map[string]any{"since": when, "gone": nil},
		},
		"resources": map[string]any{"requests": map[string]any{"cpu": 1, "memory": "512Mi"}, "limits": map[string]any{"memory": "1Gi"}},
		"securityContext": map[string]any{
			"runAsNonRoot": true, "runAsUser": 1000, "seccompProfile": map[string]any{"type": "RuntimeDefault"},
		},
		"tolerations": []any{map[string]any{"key": "role", "operator": "Equal", "value": "web", "effect": "NoSchedule"}},
		"affinity": map[string]any{"nodeAffinity": map[string]any{"requiredDuringSchedulingIgnoredDuringExecution": map[string]any{
			"nodeSelectorTerms": []any{map[string]any{"matchExpressions": []any{map[string]any{"key": "disk", "operator": "Exists"}}}},
		}}},
		"volumes":      []any{map[string]any{"name": "extra", "configMap": map[string]any{"name": "extra"}}},
		"volumeMounts": []any{map[string]any{"name": "extra", "mountPath": "/extra", "readOnly": true}},
		"containers": []any{map[string]any{
			"name": "helper", "image": "registry.example.com/helper:v1",
			"env":            []any{map[string]any{"name": "SINCE", "value": when}},
			"ports":          []any{map[string]any{"name": "helper", "containerPort": 8081, "protocol": "TCP"}},
			"readinessProbe": map[string]any{"httpGet": map[string]any{"port": []byte("helper"), "path": "/ready"}},
		}},
		"storage": map[string]any{"volumeClaimTemplate": map[string]any{
			"metadata": map[string]any{"labels": map[string]any{"tier": "data", "gone": nil}},
			"spec": map[string]any{
				"accessModes": []any{"ReadWriteOnce"},
				"resources":   map[string]any{"requests": map[string]any{"storage": "10Gi"}},
			},
		}},
	}
}

func monitoringServerSelector() map[string]any {
	return map[string]any{
		"matchLabels":      map[string]any{"app": "web", "gone": nil},
		"matchExpressions": []any{map[string]any{"key": "tier", "operator": "In", "values": []any{"front"}}},
	}
}

func monitoringServerWith(image string, own map[string]any) map[string]any {
	props := monitoringServerCommon(image)
	for key, value := range own {
		props[key] = value
	}
	return props
}

func TestMonitoringServerKinds_FullDocumentBuildsAsBefore(t *testing.T) {
	ref := func() map[string]any { return monitoringPinKey("remote") }
	for typ, tc := range map[string]struct {
		handler oam.ComponentHandler
		props   map[string]any
		want    string
	}{
		"prometheus": {&components.PrometheusHandler{}, monitoringServerWith("quay.io/prometheus/prometheus:v3.5.0", map[string]any{
			"retention": "10d", "retentionSize": "5GB", "scrapeInterval": "30s", "evaluationInterval": "30s", "walCompression": true,
			"externalLabels":         map[string]any{"cluster": "main", "since": time.Date(2026, time.December, 24, 0, 0, 0, 0, time.UTC), "gone": nil},
			"serviceMonitorSelector": monitoringServerSelector(),
			"ruleSelector":           map[string]any{},
			"enableFeatures":         []any{"exemplar-storage"},
			"web":                    map[string]any{"pageTitle": "web", "maxConnections": 100},
			"query":                  map[string]any{"lookbackDelta": "5m", "maxConcurrency": 10},
			"alerting": map[string]any{"alertmanagers": []any{map[string]any{
				"namespace": "demo", "name": "alerts", "port": []byte("web"), "apiVersion": "v2",
			}}},
			"remoteWrite": []any{map[string]any{
				"url": "https://remote.example.com/write", "headers": map[string]any{"X-Scope": "web", "gone": nil},
				"basicAuth":           map[string]any{"username": ref(), "password": ref()},
				"queueConfig":         map[string]any{"capacity": 1000, "maxShards": 10},
				"writeRelabelConfigs": []any{map[string]any{"action": "drop", "sourceLabels": []any{"__name__"}, "regex": "go_.*"}},
			}},
			"thanos": map[string]any{"image": "quay.io/thanos/thanos:v0.39.0", "version": "v0.39.0"},
		}), `[{"kind":"Prometheus","apiVersion":"monitoring.coreos.com/v1","metadata":{"name":"web","namespace":"demo","labels":{"gokure.dev/application":"shop","gokure.dev/component":"web","gokure.dev/part":"web"}},"spec":{"podMetadata":{"labels":{"team":"web"},"annotations":{"since":"2026-12-24T00:00:00Z"}},"serviceMonitorSelector":{"matchLabels":{"app":"web"},"matchExpressions":[{"key":"tier","operator":"In","values":["front"]}]},"version":"v3.5.0","image":"quay.io/prometheus/prometheus:v3.5.0","replicas":2,"logLevel":"info","logFormat":"json","scrapeInterval":"30s","externalLabels":{"cluster":"main","since":"2026-12-24T00:00:00Z"},"enableFeatures":["exemplar-storage"],"routePrefix":"/","storage":{"volumeClaimTemplate":{"metadata":{"labels":{"tier":"data"}},"spec":{"accessModes":["ReadWriteOnce"],"resources":{"requests":{"storage":"10Gi"}}},"status":{}}},"volumes":[{"name":"extra","configMap":{"name":"extra"}}],"volumeMounts":[{"name":"extra","readOnly":true,"mountPath":"/extra"}],"web":{"pageTitle":"web","maxConnections":100},"resources":{"limits":{"memory":"1Gi"},"requests":{"cpu":"1","memory":"512Mi"}},"nodeSelector":{"disk":"ssd","since":"2026-12-24T00:00:00Z"},"affinity":{"nodeAffinity":{"requiredDuringSchedulingIgnoredDuringExecution":{"nodeSelectorTerms":[{"matchExpressions":[{"key":"disk","operator":"Exists"}]}]}}},"tolerations":[{"key":"role","operator":"Equal","value":"web","effect":"NoSchedule"}],"remoteWrite":[{"url":"https://remote.example.com/write","headers":{"X-Scope":"web"},"writeRelabelConfigs":[{"sourceLabels":["__name__"],"regex":"go_.*","action":"drop"}],"basicAuth":{"username":{"name":"remote","key":"value"},"password":{"name":"remote","key":"value"}},"queueConfig":{"capacity":1000,"maxShards":10}}],"securityContext":{"runAsUser":1000,"runAsNonRoot":true,"seccompProfile":{"type":"RuntimeDefault"}},"containers":[{"name":"helper","image":"registry.example.com/helper:v1","ports":[{"name":"helper","containerPort":8081,"protocol":"TCP"}],"env":[{"name":"SINCE","value":"2026-12-24T00:00:00Z"}],"resources":{},"readinessProbe":{"httpGet":{"path":"/ready","port":"aGVscGVy"}}}],"arbitraryFSAccessThroughSMs":{},"walCompression":true,"serviceName":"web","retention":"10d","retentionSize":"5GB","rules":{"alert":{}},"ruleSelector":{},"query":{"lookbackDelta":"5m","maxConcurrency":10},"alerting":{"alertmanagers":[{"namespace":"demo","name":"alerts","port":"d2Vi","apiVersion":"v2"}]},"thanos":{"image":"quay.io/thanos/thanos:v0.39.0","version":"v0.39.0","resources":{}},"evaluationInterval":"30s"},"status":{"paused":false,"replicas":0,"updatedReplicas":0,"availableReplicas":0,"unavailableReplicas":0}}]`},
		"alertmanager": {&components.AlertmanagerHandler{}, monitoringServerWith("quay.io/prometheus/alertmanager:v0.28.0", map[string]any{
			"version": "v0.28.0", "retention": "48h", "configSecret": "alerts",
			"alertmanagerConfigSelector":        monitoringServerSelector(),
			"alertmanagerConfigMatcherStrategy": map[string]any{"type": "OnNamespace"},
			"alertmanagerConfigFileSystemMode":  "DenyAll",
			"web":                               map[string]any{"getConcurrency": 10, "timeout": 30},
			"limits":                            map[string]any{"maxSilences": 100},
		}), `[{"kind":"Alertmanager","apiVersion":"monitoring.coreos.com/v1","metadata":{"name":"web","namespace":"demo","labels":{"gokure.dev/application":"shop","gokure.dev/component":"web","gokure.dev/part":"web"}},"spec":{"podMetadata":{"labels":{"team":"web"},"annotations":{"since":"2026-12-24T00:00:00Z"}},"image":"quay.io/prometheus/alertmanager:v0.28.0","version":"v0.28.0","configSecret":"alerts","logLevel":"info","logFormat":"json","replicas":2,"retention":"48h","storage":{"volumeClaimTemplate":{"metadata":{"labels":{"tier":"data"}},"spec":{"accessModes":["ReadWriteOnce"],"resources":{"requests":{"storage":"10Gi"}}},"status":{}}},"volumes":[{"name":"extra","configMap":{"name":"extra"}}],"volumeMounts":[{"name":"extra","readOnly":true,"mountPath":"/extra"}],"routePrefix":"/","nodeSelector":{"disk":"ssd","since":"2026-12-24T00:00:00Z"},"resources":{"limits":{"memory":"1Gi"},"requests":{"cpu":"1","memory":"512Mi"}},"affinity":{"nodeAffinity":{"requiredDuringSchedulingIgnoredDuringExecution":{"nodeSelectorTerms":[{"matchExpressions":[{"key":"disk","operator":"Exists"}]}]}}},"tolerations":[{"key":"role","operator":"Equal","value":"web","effect":"NoSchedule"}],"securityContext":{"runAsUser":1000,"runAsNonRoot":true,"seccompProfile":{"type":"RuntimeDefault"}},"serviceName":"web","containers":[{"name":"helper","image":"registry.example.com/helper:v1","ports":[{"name":"helper","containerPort":8081,"protocol":"TCP"}],"env":[{"name":"SINCE","value":"2026-12-24T00:00:00Z"}],"resources":{},"readinessProbe":{"httpGet":{"path":"/ready","port":"aGVscGVy"}}}],"alertmanagerConfigSelector":{"matchLabels":{"app":"web"},"matchExpressions":[{"key":"tier","operator":"In","values":["front"]}]},"alertmanagerConfigMatcherStrategy":{"type":"OnNamespace"},"alertmanagerConfigFileSystemMode":"DenyAll","web":{"getConcurrency":10,"timeout":30},"limits":{"maxSilences":100}},"status":{"paused":false,"replicas":0,"updatedReplicas":0,"availableReplicas":0,"unavailableReplicas":0}}]`},
		"thanosruler": {&components.ThanosRulerHandler{}, monitoringServerWith("quay.io/thanos/thanos:v0.39.0", map[string]any{
			"version": "v0.39.0", "retention": "24h", "evaluationInterval": "30s",
			"queryEndpoints": []any{"http://query:10902"},
			"externalLabels": map[string]any{"cluster": "main", "gone": nil},
			"ruleSelector":   monitoringServerSelector(),
		}), `[{"kind":"ThanosRuler","apiVersion":"monitoring.coreos.com/v1","metadata":{"name":"web","namespace":"demo","labels":{"gokure.dev/application":"shop","gokure.dev/component":"web","gokure.dev/part":"web"}},"spec":{"version":"v0.39.0","podMetadata":{"labels":{"team":"web"},"annotations":{"since":"2026-12-24T00:00:00Z"}},"image":"quay.io/thanos/thanos:v0.39.0","replicas":2,"nodeSelector":{"disk":"ssd","since":"2026-12-24T00:00:00Z"},"resources":{"limits":{"memory":"1Gi"},"requests":{"cpu":"1","memory":"512Mi"}},"affinity":{"nodeAffinity":{"requiredDuringSchedulingIgnoredDuringExecution":{"nodeSelectorTerms":[{"matchExpressions":[{"key":"disk","operator":"Exists"}]}]}}},"tolerations":[{"key":"role","operator":"Equal","value":"web","effect":"NoSchedule"}],"securityContext":{"runAsUser":1000,"runAsNonRoot":true,"seccompProfile":{"type":"RuntimeDefault"}},"serviceName":"web","storage":{"volumeClaimTemplate":{"metadata":{"labels":{"tier":"data"}},"spec":{"accessModes":["ReadWriteOnce"],"resources":{"requests":{"storage":"10Gi"}}},"status":{}}},"volumes":[{"name":"extra","configMap":{"name":"extra"}}],"volumeMounts":[{"name":"extra","readOnly":true,"mountPath":"/extra"}],"queryEndpoints":["http://query:10902"],"ruleSelector":{"matchLabels":{"app":"web"},"matchExpressions":[{"key":"tier","operator":"In","values":["front"]}]},"logLevel":"info","logFormat":"json","evaluationInterval":"30s","retention":"24h","containers":[{"name":"helper","image":"registry.example.com/helper:v1","ports":[{"name":"helper","containerPort":8081,"protocol":"TCP"}],"env":[{"name":"SINCE","value":"2026-12-24T00:00:00Z"}],"resources":{},"readinessProbe":{"httpGet":{"path":"/ready","port":"aGVscGVy"}}}],"labels":{"cluster":"main"},"routePrefix":"/"},"status":{"paused":false,"replicas":0,"updatedReplicas":0,"availableReplicas":0,"unavailableReplicas":0}}]`},
	} {
		if got := monitoringCheckedBuild(t, typ, tc.handler, tc.props); got != tc.want {
			t.Errorf("%s builds\n%s\nwant\n%s", typ, got, tc.want)
		}
	}
}
