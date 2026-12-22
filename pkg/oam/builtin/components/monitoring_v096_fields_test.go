package components_test

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	monitoringv1 "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1"
	corev1 "k8s.io/api/core/v1"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

// The fields prometheus-operator v0.96.0 added to the alertmanager,
// prometheus and thanosruler kinds (go-kure/launcher#2044).

func v096Alertmanager(extra map[string]any) map[string]any {
	props := map[string]any{"image": "registry.example/prometheus/alertmanager:v0.35.0", "version": "v0.35.0"}
	for k, v := range extra {
		props[k] = v
	}
	return props
}

func v096Prometheus(extra map[string]any) map[string]any {
	props := map[string]any{"image": "registry.example/prometheus/prometheus:v3.17.0", "version": "v3.17.0"}
	for k, v := range extra {
		props[k] = v
	}
	return props
}

func v096Entry(extra map[string]any) map[string]any {
	e := map[string]any{"url": "https://metrics.example.com/api/v1/write"}
	for k, v := range extra {
		e[k] = v
	}
	return map[string]any{"remoteWrite": []any{e}}
}

var (
	v096GoogleIAM = map[string]any{"credentials": map[string]any{"name": "gcp", "key": "key.json"}}
	v096Sigv4     = map[string]any{"region": "eu-west-1", "serviceName": "aps"}
)

func TestAlertmanager_V096Fields(t *testing.T) {
	a, err := alertmanagerThrough(t, v096Alertmanager(map[string]any{
		"autoGomemlimit": map[string]any{"enabled": true, "ratio": "0.8", "refreshInterval": "1m"},
		"web":            map[string]any{"corsOrigin": `https://ui\.example\.com`},
	}))
	if err != nil {
		t.Fatal(err)
	}
	limit := a.Spec.AutoGomemlimit
	if limit == nil || limit.Enabled == nil || !*limit.Enabled || limit.Ratio == nil || limit.Ratio.String() != "800m" || limit.RefreshInterval == nil || *limit.RefreshInterval != "1m" {
		t.Errorf("autoGomemlimit = %+v", limit)
	}
	if a.Spec.Web == nil || a.Spec.Web.CORSOrigin == nil || *a.Spec.Web.CORSOrigin != `https://ui\.example\.com` {
		t.Errorf("web = %+v", a.Spec.Web)
	}

	// enabled false passes --no-auto-gomemlimit, and is written.
	a, err = alertmanagerThrough(t, v096Alertmanager(map[string]any{"autoGomemlimit": map[string]any{"enabled": false}}))
	if err != nil {
		t.Fatal(err)
	}
	if l := a.Spec.AutoGomemlimit; l == nil || l.Enabled == nil || *l.Enabled {
		t.Errorf("autoGomemlimit = %+v, want enabled false", l)
	}
}

// TestAlertmanager_AutoGomemlimitUnread: the operator passes neither ratio nor
// refreshInterval unless enabled is true, at any version.
func TestAlertmanager_AutoGomemlimitUnread(t *testing.T) {
	for name, tc := range map[string]struct {
		limit map[string]any
		path  string
	}{
		"ratio alone":              {map[string]any{"ratio": "0.8"}, "autoGomemlimit.ratio"},
		"refreshInterval alone":    {map[string]any{"refreshInterval": "1m"}, "autoGomemlimit.refreshInterval"},
		"ratio disabled":           {map[string]any{"enabled": false, "ratio": "0.8"}, "autoGomemlimit.ratio"},
		"refreshInterval disabled": {map[string]any{"enabled": false, "refreshInterval": "1m"}, "autoGomemlimit.refreshInterval"},
	} {
		want := tc.path + ": the Prometheus operator passes it to Alertmanager only where autoGomemlimit.enabled is true; set enabled to true, which needs version v0.35.0 or later, or leave autoGomemlimit unset"
		_, err := alertmanagerThrough(t, v096Alertmanager(map[string]any{"autoGomemlimit": tc.limit}))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want one mentioning %q", name, err, want)
		}
	}
}

func TestPrometheus_V096Fields(t *testing.T) {
	props := v096Prometheus(v096Entry(map[string]any{
		"googleIAM":   v096GoogleIAM,
		"mode":        "None",
		"queueConfig": map[string]any{"shardByLabels": []any{"cluster"}},
	}))
	props["remoteWrite"] = append(props["remoteWrite"].([]any), map[string]any{
		"url": "https://aps.example.com/api/v1/write", "sigv4": v096Sigv4,
	})
	props["ruleConfigMapsMinimumCount"] = 0
	props["alerting"] = map[string]any{"alertmanagers": []any{map[string]any{
		"name": "am", "namespace": "monitoring", "port": "web", "sigv4": v096Sigv4,
	}}}
	p, err := prometheusThrough(t, props)
	if err != nil {
		t.Fatal(err)
	}
	if c := p.Spec.RuleConfigMapsMinimumCount; c == nil || *c != 0 {
		t.Errorf("ruleConfigMapsMinimumCount = %v, want an authored 0", c)
	}
	if got := p.Spec.Alerting.Alertmanagers[0].Sigv4.ServiceName; got != "aps" {
		t.Errorf("alerting sigv4.serviceName = %q", got)
	}
	first, second := p.Spec.RemoteWrite[0], p.Spec.RemoteWrite[1]
	want := &monitoringv1.GoogleIAM{Credentials: &corev1.SecretKeySelector{LocalObjectReference: corev1.LocalObjectReference{Name: "gcp"}, Key: "key.json"}}
	if !reflect.DeepEqual(first.GoogleIAM, want) {
		t.Errorf("googleIAM = %+v", first.GoogleIAM)
	}
	if first.Mode == nil || *first.Mode != monitoringv1.RemoteWriteModeNone {
		t.Errorf("mode = %v", first.Mode)
	}
	if got := first.QueueConfig.ShardByLabels; !reflect.DeepEqual(got, []monitoringv1.LabelName{"cluster"}) {
		t.Errorf("shardByLabels = %v", got)
	}
	if second.Sigv4 == nil || second.Sigv4.ServiceName != "aps" {
		t.Errorf("sigv4 = %+v", second.Sigv4)
	}

	// An entry without credentials uses the pod's own identity, and is written.
	p, err = prometheusThrough(t, v096Prometheus(v096Entry(map[string]any{"googleIAM": map[string]any{}})))
	if err != nil {
		t.Fatal(err)
	}
	if g := p.Spec.RemoteWrite[0].GoogleIAM; g == nil || g.Credentials != nil {
		t.Errorf("googleIAM = %+v, want an empty block", g)
	}
}

func TestThanosRuler_V096Fields(t *testing.T) {
	props := v096Entry(map[string]any{"googleIAM": v096GoogleIAM})
	props["remoteWrite"] = append(props["remoteWrite"].([]any), map[string]any{
		"url": "https://aps.example.com/api/v1/write", "sigv4": v096Sigv4,
	})
	props["image"] = trImage
	r, err := thanosRulerThrough(t, props)
	if err != nil {
		t.Fatal(err)
	}
	if g := r.Spec.RemoteWrite[0].GoogleIAM; g == nil || g.Credentials == nil || g.Credentials.Name != "gcp" {
		t.Errorf("googleIAM = %+v", g)
	}
	if s := r.Spec.RemoteWrite[1].Sigv4; s == nil || s.ServiceName != "aps" {
		t.Errorf("sigv4 = %+v", s)
	}
}

// TestThanosRuler_V096NeverRead: mode and shardByLabels need a Prometheus
// version above every equivalent of a Thanos version.
func TestThanosRuler_V096NeverRead(t *testing.T) {
	for path, entry := range map[string]map[string]any{
		"remoteWrite[].mode":                      {"mode": "None"},
		"remoteWrite[].queueConfig.shardByLabels": {"queueConfig": map[string]any{"shardByLabels": []any{"cluster"}}},
	} {
		props := v096Entry(entry)
		props["image"] = trImage
		_, err := thanosRulerThrough(t, props)
		want := path + ": the Prometheus operator does not pass it to Thanos at any version"
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want one mentioning %q", err, want)
		}
	}
}

// TestPrometheus_RuleConfigMapsMinimumCount: the operator mounts at least that
// many rule ConfigMaps, 3 where it is unset and always the first, so the log
// file checks follow the count. They know the first 1000.
func TestPrometheus_RuleConfigMapsMinimumCount(t *testing.T) {
	build := func(component string, count *int, extra map[string]any) error {
		props := v096Prometheus(extra)
		if count != nil {
			props["ruleConfigMapsMinimumCount"] = *count
		}
		_, err := (&components.PrometheusHandler{}).ToApplicationConfig(&oam.Component{Name: component, Type: "prometheus", Properties: props}, "monitoring")
		return err
	}

	for name, tc := range map[string]struct {
		count   *int
		ordinal int
		refused bool
	}{
		"a count of 0, the first":      {new(0), 0, true},
		"a count of 0, the second":     {new(0), 1, false},
		"one mounted, the first":       {new(1), 0, true},
		"one mounted, the second":      {new(1), 1, false},
		"unset, the third":             {nil, 2, true},
		"unset, the fourth":            {nil, 3, false},
		"five, the fifth":              {new(5), 4, true},
		"five, the sixth":              {new(5), 5, false},
		"a huge count, the thousandth": {new(2000000000), 999, true},
		"a huge count, past it":        {new(2000000000), 1000, false},
	} {
		dir := fmt.Sprintf("/etc/prometheus/rules/prometheus-fast-rulefiles-%d", tc.ordinal)
		err := build("fast", tc.count, map[string]any{
			"queryLogFile": dir + "/q.log",
			"containers":   []any{map[string]any{"name": "prometheus", "securityContext": map[string]any{"readOnlyRootFilesystem": false}}},
		})
		want := "under the read-only mount at " + dir
		switch {
		case !tc.refused && err != nil:
			t.Errorf("%s: err = %v, want it built", name, err)
		case tc.refused && (err == nil || !strings.Contains(err.Error(), want)):
			t.Errorf("%s: err = %v, want one mentioning %q", name, err, want)
		}
	}
}

// TestPrometheus_V096Refusals: an empty mode, which the API refuses, and a log
// file in the read-only mount of a googleIAM credential.
func TestPrometheus_V096Refusals(t *testing.T) {
	logFile := v096Entry(map[string]any{"googleIAM": v096GoogleIAM})
	logFile["queryLogFile"] = "/etc/prometheus/google-iam/gcp/query.log"
	logFile["containers"] = []any{map[string]any{"name": "prometheus", "securityContext": map[string]any{"readOnlyRootFilesystem": false}}}
	for want, props := range map[string]map[string]any{
		`remoteWrite[0].mode: "" is not a mode, and the API refuses it; write None, Stateless or StatelessST, which need version v3.17.0 or later, or leave it unset`: v096Entry(map[string]any{"mode": ""}),
		"under the read-only mount at /etc/prometheus/google-iam/gcp": logFile,
	} {
		_, err := (&components.PrometheusHandler{}).ToApplicationConfig(&oam.Component{Name: "fast", Type: "prometheus", Properties: v096Prometheus(props)}, "monitoring")
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want one mentioning %q", err, want)
		}
	}
}

// TestMonitoring_GoogleIAMMountPaths: the operator mounts the Secret of each
// googleIAM credential, so an authored mount at its path is refused.
func TestMonitoring_GoogleIAMMountPaths(t *testing.T) {
	const why = "the path the Prometheus operator mounts the Secret of a googleIAM credential at"
	mounted := func(path string) map[string]any {
		props := v096Entry(map[string]any{"googleIAM": v096GoogleIAM})
		props["volumes"] = []any{map[string]any{"name": "scratch", "emptyDir": map[string]any{}}}
		props["volumeMounts"] = []any{map[string]any{"name": "scratch", "mountPath": path}}
		return props
	}

	if _, err := prometheusThrough(t, v096Prometheus(mounted("/etc/prometheus/google-iam/gcp"))); err == nil || !strings.Contains(err.Error(), why) {
		t.Errorf("prometheus: err = %v, want one mentioning %q", err, why)
	}
	if _, err := prometheusThrough(t, v096Prometheus(mounted("/etc/prometheus/google-iam/other"))); err != nil {
		t.Errorf("prometheus, another Secret's path: %v", err)
	}

	ruler := mounted("/etc/thanos/google-iam/gcp")
	ruler["image"] = trImage
	if _, err := thanosRulerThrough(t, ruler); err == nil || !strings.Contains(err.Error(), why) {
		t.Errorf("thanosruler: err = %v, want one mentioning %q", err, why)
	}
}
