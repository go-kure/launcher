package components_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

// A full servicemonitor and a full podmonitor, with a null entry in each kind of
// map they take, pass the schema check and build the bytes they built before
// their schemas published every field of the CRD (go-kure/launcher#2069): a
// typed map in a schema drops no more than the decode did.

// monitoringBuild builds one component as authored and returns its objects.
func monitoringBuild(t *testing.T, typ string, h oam.ComponentHandler, props map[string]any) string {
	t.Helper()
	objs, err := policyFreeTransform(typ, h, nil, oam.Component{Name: "web", Properties: props})
	if err != nil {
		t.Fatalf("%s: %v", typ, err)
	}
	got, err := json.Marshal(objs)
	if err != nil {
		t.Fatalf("%s: %v", typ, err)
	}
	return string(got)
}

// monitoringCheckedBuild is monitoringBuild of what the schema check returns. A
// transform runs no schema check, so only this sees what a schema refuses or
// drops.
func monitoringCheckedBuild(t *testing.T, typ string, h oam.ComponentHandler, props map[string]any) string {
	t.Helper()
	app, err := oam.NewTransformer(map[string]oam.ComponentHandler{typ: h}, nil).ValidateAuthoredProperties(&oam.Application{Spec: oam.ApplicationSpec{
		Components: []oam.Component{{Name: "web", Type: typ, Properties: props}},
	}})
	if err != nil {
		t.Fatalf("%s: %v", typ, err)
	}
	return monitoringBuild(t, typ, h, app.Spec.Components[0].Properties)
}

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

// A probe's parameter name took an unquoted date before its schema published the
// name, and takes one still: authored YAML reads it as its text, and a Go
// caller's time.Time is written as a time.
func TestMonitoringKinds_DateParamNameBuildsAsBefore(t *testing.T) {
	var authored map[string]any
	if err := oam.DecodeAuthored([]byte("name: 2026-12-24\n"), &authored); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		value any
		want  string
	}{
		"authored":  {authored["name"], "2026-12-24"},
		"Go caller": {time.Date(2026, time.December, 24, 0, 0, 0, 0, time.UTC), "2026-12-24T00:00:00Z"},
	} {
		t.Run(name, func(t *testing.T) {
			got := monitoringCheckedBuild(t, "prometheus-probe", &components.PrometheusProbeHandler{}, map[string]any{
				"prober":  map[string]any{"url": "blackbox:9115"},
				"targets": map[string]any{"staticConfig": map[string]any{"static": []any{"https://example.com"}}},
				"params":  []any{map[string]any{"name": tc.value, "values": []any{"a"}}},
			})
			if want := `"params":[{"name":"` + tc.want + `","values":["a"]}]`; !strings.Contains(got, want) {
				t.Errorf("builds\n%s\nwant it to hold\n%s", got, want)
			}
		})
	}
}

// A Go caller's bytes under an int-or-string field are written as base64 text,
// as under a string field.
func TestMonitoringKinds_BytesUnderIntOrStringBuildAsBefore(t *testing.T) {
	for name, tc := range map[string]struct {
		typ     string
		handler oam.ComponentHandler
		props   map[string]any
		want    string
	}{
		"a rule's expr": {"prometheusrule", &components.PrometheusRuleHandler{}, map[string]any{
			"groups": []any{map[string]any{"name": "g", "rules": []any{map[string]any{"alert": "Down", "expr": []byte("up == 0")}}}},
		}, `"expr":"dXAgPT0gMA=="`},
		"an endpoint's targetPort": {"servicemonitor", &components.ServiceMonitorHandler{}, map[string]any{
			"selector": map[string]any{}, "endpoints": []any{map[string]any{"targetPort": []byte("web")}},
		}, `"targetPort":"d2Vi"`},
	} {
		t.Run(name, func(t *testing.T) {
			if got := monitoringCheckedBuild(t, tc.typ, tc.handler, tc.props); !strings.Contains(got, tc.want) {
				t.Errorf("builds\n%s\nwant it to hold\n%s", got, tc.want)
			}
		})
	}
}

// The schema check changes no build of a probe or a rule with a null entry in
// each kind of map they take.
func TestMonitoringKinds_CheckDropsNoMapEntry(t *testing.T) {
	entries := func() map[string]any { return map[string]any{"team": "web", "gone": nil} }
	header := func() map[string]any {
		return map[string]any{"X-Scope": []any{monitoringPinKey("proxy")}, "X-Gone": nil}
	}
	prober := func() map[string]any {
		return map[string]any{"url": "blackbox:9115", "proxyUrl": "http://proxy.example.com:3128", "proxyConnectHeader": header()}
	}
	for name, tc := range map[string]struct {
		typ     string
		handler oam.ComponentHandler
		props   func() map[string]any
	}{
		"probe of static targets": {"prometheus-probe", &components.PrometheusProbeHandler{}, func() map[string]any {
			return map[string]any{
				"prober":  prober(),
				"targets": map[string]any{"staticConfig": map[string]any{"static": []any{"https://example.com"}, "labels": entries()}},
				"oauth2": map[string]any{
					"clientId":       map[string]any{"secret": monitoringPinKey("oauth")},
					"clientSecret":   monitoringPinKey("oauth"),
					"tokenUrl":       "https://auth.example.com/token",
					"endpointParams": entries(),
				},
			}
		}},
		"probe of ingresses": {"prometheus-probe", &components.PrometheusProbeHandler{}, func() map[string]any {
			return map[string]any{
				"prober":  prober(),
				"targets": map[string]any{"ingress": map[string]any{"selector": map[string]any{"matchLabels": entries()}}},
			}
		}},
		"rule": {"prometheusrule", &components.PrometheusRuleHandler{}, func() map[string]any {
			return map[string]any{"groups": []any{map[string]any{
				"name": "web", "labels": entries(),
				"rules": []any{map[string]any{"alert": "Down", "expr": "up == 0", "labels": entries(), "annotations": entries()}},
			}}}
		}},
	} {
		want := monitoringBuild(t, tc.typ, tc.handler, tc.props())
		if got := monitoringCheckedBuild(t, tc.typ, tc.handler, tc.props()); got != want {
			t.Errorf("%s: the checked document builds\n%s\nwant\n%s", name, got, want)
		}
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
		got := monitoringCheckedBuild(t, typ, tc.handler, monitoringPinSpec(tc.endpoints))
		if got != tc.want {
			t.Errorf("%s builds\n%s\nwant\n%s", typ, got, tc.want)
		}
	}
}
