package components_test

import (
	"encoding/json"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

// A full servicemonitor and a full podmonitor, with a null entry in each kind of
// map they take, build the bytes they built before their schemas published every
// field of the CRD (go-kure/launcher#2069): a typed map in a schema drops no
// more than the decode did.

func monitoringPinKey(name string) map[string]any {
	return map[string]any{"name": name, "key": "value"}
}

func monitoringPinEndpoints() []any {
	header := map[string]any{"X-Scope": []any{monitoringPinKey("proxy")}, "X-Gone": nil}
	return []any{
		map[string]any{
			"port": "web", "path": "/metrics", "scheme": "https", "interval": "30s", "scrapeTimeout": "10s",
			"params":      map[string]any{"module": []any{"http_2xx"}, "gone": nil},
			"honorLabels": true, "honorTimestamps": false, "followRedirects": false, "enableHttp2": false,
			"proxyUrl": "http://proxy.example.com:3128", "noProxy": "cluster.local", "proxyConnectHeader": header,
			"basicAuth": map[string]any{"username": monitoringPinKey("basic"), "password": monitoringPinKey("basic")},
			"tlsConfig": map[string]any{
				"ca": map[string]any{"configMap": monitoringPinKey("ca")}, "serverName": "web.example.com", "minVersion": "TLS12",
			},
			"relabelings":       []any{map[string]any{"sourceLabels": []any{"__name__"}, "targetLabel": "name"}},
			"metricRelabelings": []any{map[string]any{"action": "drop", "sourceLabels": []any{"__name__"}, "regex": "go_.*"}},
		},
		map[string]any{
			"port": "admin",
			"oauth2": map[string]any{
				"clientId":       map[string]any{"secret": monitoringPinKey("oauth")},
				"clientSecret":   monitoringPinKey("oauth"),
				"tokenUrl":       "https://auth.example.com/token",
				"scopes":         []any{"read"},
				"endpointParams": map[string]any{"audience": "metrics", "gone": nil},
			},
		},
		map[string]any{"port": "other", "authorization": map[string]any{"type": "Bearer", "credentials": monitoringPinKey("token")}},
	}
}

func monitoringPinSpec(endpoints string) map[string]any {
	return map[string]any{
		endpoints: monitoringPinEndpoints(),
		"selector": map[string]any{
			"matchLabels":      map[string]any{"app": "web", "gone": nil},
			"matchExpressions": []any{map[string]any{"key": "tier", "operator": "In", "values": []any{"front"}}},
		},
		"namespaceSelector": map[string]any{"matchNames": []any{"demo"}},
		"jobLabel":          "app", "podTargetLabels": []any{"team"}, "attachMetadata": map[string]any{"node": true},
		"sampleLimit": 1000, "targetLimit": 100, "labelLimit": 30, "bodySizeLimit": "512MB",
		"scrapeProtocols": []any{"PrometheusProto"}, "fallbackScrapeProtocol": "PrometheusText0.0.4", "scrapeClass": "default",
	}
}

func TestMonitoringKinds_FullDocumentBuildsAsBefore(t *testing.T) {
	for typ, tc := range map[string]struct {
		handler   oam.ComponentHandler
		endpoints string
		want      string
	}{
		"servicemonitor": {&components.ServiceMonitorHandler{}, "endpoints", `[{"kind":"ServiceMonitor","apiVersion":"monitoring.coreos.com/v1","metadata":{"name":"web","namespace":"demo","labels":{"gokure.dev/application":"shop","gokure.dev/component":"web","gokure.dev/part":"web"}},"spec":{"jobLabel":"app","podTargetLabels":["team"],"endpoints":[{"port":"web","path":"/metrics","scheme":"https","params":{"module":["http_2xx"]},"interval":"30s","scrapeTimeout":"10s","honorLabels":true,"honorTimestamps":false,"metricRelabelings":[{"sourceLabels":["__name__"],"regex":"go_.*","action":"drop"}],"relabelings":[{"sourceLabels":["__name__"],"targetLabel":"name"}],"basicAuth":{"username":{"name":"basic","key":"value"},"password":{"name":"basic","key":"value"}},"followRedirects":false,"enableHttp2":false,"tlsConfig":{"ca":{"configMap":{"name":"ca","key":"value"}},"cert":{},"serverName":"web.example.com","minVersion":"TLS12"},"proxyUrl":"http://proxy.example.com:3128","noProxy":"cluster.local","proxyConnectHeader":{"X-Scope":[{"name":"proxy","key":"value"}]}},{"port":"admin","oauth2":{"clientId":{"secret":{"name":"oauth","key":"value"}},"clientSecret":{"name":"oauth","key":"value"},"tokenUrl":"https://auth.example.com/token","scopes":["read"],"endpointParams":{"audience":"metrics"}}},{"port":"other","authorization":{"type":"Bearer","credentials":{"name":"token","key":"value"}}}],"selector":{"matchLabels":{"app":"web"},"matchExpressions":[{"key":"tier","operator":"In","values":["front"]}]},"namespaceSelector":{"matchNames":["demo"]},"sampleLimit":1000,"scrapeProtocols":["PrometheusProto"],"fallbackScrapeProtocol":"PrometheusText0.0.4","targetLimit":100,"labelLimit":30,"attachMetadata":{"node":true},"scrapeClass":"default","bodySizeLimit":"512MB"}}]`},
		"podmonitor":     {&components.PodMonitorHandler{}, "podMetricsEndpoints", `[{"kind":"PodMonitor","apiVersion":"monitoring.coreos.com/v1","metadata":{"name":"web","namespace":"demo","labels":{"gokure.dev/application":"shop","gokure.dev/component":"web","gokure.dev/part":"web"}},"spec":{"jobLabel":"app","podTargetLabels":["team"],"podMetricsEndpoints":[{"port":"web","path":"/metrics","scheme":"https","params":{"module":["http_2xx"]},"interval":"30s","scrapeTimeout":"10s","honorLabels":true,"honorTimestamps":false,"metricRelabelings":[{"sourceLabels":["__name__"],"regex":"go_.*","action":"drop"}],"relabelings":[{"sourceLabels":["__name__"],"targetLabel":"name"}],"basicAuth":{"username":{"name":"basic","key":"value"},"password":{"name":"basic","key":"value"}},"followRedirects":false,"enableHttp2":false,"tlsConfig":{"ca":{"configMap":{"name":"ca","key":"value"}},"cert":{},"serverName":"web.example.com","minVersion":"TLS12"},"proxyUrl":"http://proxy.example.com:3128","noProxy":"cluster.local","proxyConnectHeader":{"X-Scope":[{"name":"proxy","key":"value"}]}},{"port":"admin","oauth2":{"clientId":{"secret":{"name":"oauth","key":"value"}},"clientSecret":{"name":"oauth","key":"value"},"tokenUrl":"https://auth.example.com/token","scopes":["read"],"endpointParams":{"audience":"metrics"}}},{"port":"other","authorization":{"type":"Bearer","credentials":{"name":"token","key":"value"}}}],"selector":{"matchLabels":{"app":"web"},"matchExpressions":[{"key":"tier","operator":"In","values":["front"]}]},"namespaceSelector":{"matchNames":["demo"]},"sampleLimit":1000,"targetLimit":100,"scrapeProtocols":["PrometheusProto"],"fallbackScrapeProtocol":"PrometheusText0.0.4","labelLimit":30,"attachMetadata":{"node":true},"scrapeClass":"default","bodySizeLimit":"512MB"}}]`},
	} {
		objs, err := policyFreeTransform(typ, tc.handler, nil, oam.Component{Name: "web", Properties: monitoringPinSpec(tc.endpoints)})
		if err != nil {
			t.Fatalf("%s: %v", typ, err)
		}
		got, err := json.Marshal(objs)
		if err != nil {
			t.Fatalf("%s: %v", typ, err)
		}
		if string(got) != tc.want {
			t.Errorf("%s builds\n%s\nwant\n%s", typ, got, tc.want)
		}
	}
}
