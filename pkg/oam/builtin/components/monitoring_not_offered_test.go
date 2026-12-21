package components_test

import (
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

// notOfferedYet is the refusal of a field prometheus-operator v0.96.0 added
// and the monitoring kinds do not publish yet (refuseNotOffered).
const notOfferedYet = ": not offered yet: added in prometheus-operator v0.96.0"

// TestMonitoringKinds_NotOfferedYet_EmptyList: an authored empty list of a
// field the module added is refused too, not read as absent.
func TestMonitoringKinds_NotOfferedYet_EmptyList(t *testing.T) {
	entry := []any{map[string]any{"url": "https://metrics.example.com/api/v1/write", "queueConfig": map[string]any{"shardByLabels": []any{}}}}
	for _, kind := range []struct {
		component string
		handler   oam.ComponentHandler
		base      map[string]any
	}{
		{"prometheus", &components.PrometheusHandler{}, map[string]any{"image": pmImage, "version": pmVersion}},
		{"thanosruler", &components.ThanosRulerHandler{}, map[string]any{"image": trImage}},
	} {
		props := map[string]any{"remoteWrite": entry}
		for k, v := range kind.base {
			props[k] = v
		}
		path := "remoteWrite[0].queueConfig.shardByLabels"
		err := coreKindErr(kind.handler, kind.component, "main", props)
		if err == nil || !strings.Contains(err.Error(), path+notOfferedYet) {
			t.Errorf("%s: err = %v, want one mentioning %q", kind.component, err, path+notOfferedYet)
		}
	}
}

// TestMonitoringKinds_NotOfferedYet: each field the v0.96.0 module added to
// the alertmanager, prometheus and thanosruler kinds is refused with the
// field's path.
func TestMonitoringKinds_NotOfferedYet(t *testing.T) {
	entry := func(extra map[string]any) []any {
		e := map[string]any{"url": "https://metrics.example.com/api/v1/write"}
		for k, v := range extra {
			e[k] = v
		}
		return []any{e}
	}
	for _, kind := range []struct {
		component string
		handler   oam.ComponentHandler
		base      map[string]any
		cases     map[string]map[string]any
	}{
		{"alertmanager", &components.AlertmanagerHandler{}, map[string]any{"image": amImage}, map[string]map[string]any{
			"autoGomemlimit": {"autoGomemlimit": map[string]any{"enabled": true}},
			"web.corsOrigin": {"web": map[string]any{"corsOrigin": "https://ui.example.com"}},
		}},
		{"prometheus", &components.PrometheusHandler{}, map[string]any{"image": pmImage, "version": pmVersion}, map[string]map[string]any{
			"ruleConfigMapsMinimumCount": {"ruleConfigMapsMinimumCount": 2},
			"alerting.alertmanagers[0].sigv4.serviceName": {"alerting": map[string]any{"alertmanagers": []any{map[string]any{
				"name": "am", "namespace": "monitoring", "port": "web",
				"sigv4": map[string]any{"region": "eu-west-1", "serviceName": "aps"},
			}}}},
			"remoteWrite[0].googleIAM":                 {"remoteWrite": entry(map[string]any{"googleIAM": map[string]any{"credentials": map[string]any{"name": "gcp", "key": "key.json"}}})},
			"remoteWrite[0].mode":                      {"remoteWrite": entry(map[string]any{"mode": "None"})},
			"remoteWrite[0].queueConfig.shardByLabels": {"remoteWrite": entry(map[string]any{"queueConfig": map[string]any{"shardByLabels": []any{"cluster"}}})},
			"remoteWrite[0].sigv4.serviceName":         {"remoteWrite": entry(map[string]any{"sigv4": map[string]any{"region": "eu-west-1", "serviceName": "aps"}})},
		}},
		{"thanosruler", &components.ThanosRulerHandler{}, map[string]any{"image": trImage}, map[string]map[string]any{
			"remoteWrite[0].googleIAM":                 {"remoteWrite": entry(map[string]any{"googleIAM": map[string]any{"credentials": map[string]any{"name": "gcp", "key": "key.json"}}})},
			"remoteWrite[0].mode":                      {"remoteWrite": entry(map[string]any{"mode": "None"})},
			"remoteWrite[0].queueConfig.shardByLabels": {"remoteWrite": entry(map[string]any{"queueConfig": map[string]any{"shardByLabels": []any{"cluster"}}})},
			"remoteWrite[0].sigv4.serviceName":         {"remoteWrite": entry(map[string]any{"sigv4": map[string]any{"region": "eu-west-1", "serviceName": "aps"}})},
		}},
	} {
		t.Run(kind.component, func(t *testing.T) {
			for path, extra := range kind.cases {
				props := map[string]any{}
				for k, v := range kind.base {
					props[k] = v
				}
				for k, v := range extra {
					props[k] = v
				}
				err := coreKindErr(kind.handler, kind.component, "main", props)
				if err == nil || !strings.Contains(err.Error(), path+notOfferedYet) {
					t.Errorf("%s: err = %v, want one mentioning %q", path, err, path+notOfferedYet)
				}
			}
		})
	}
}
