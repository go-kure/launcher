package components_test

import (
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

// Under listenLocal the Prometheus operator gives the pods no web port, so a
// probe of a patch's own that names portName resolves only where the merged
// container has a port of that name, as one the entry lists. The kind refuses
// one that resolves to none, and leaves every other probe: the operator's own
// are then commands (go-kure/launcher#2044).
func TestMonitoringWorkloads_ListenLocalProbeByName(t *testing.T) {
	for typ, kind := range map[string]struct {
		handler   oam.ComponentHandler
		container string
	}{
		"prometheus":   {&components.PrometheusHandler{}, "prometheus"},
		"alertmanager": {&components.AlertmanagerHandler{}, "alertmanager"},
		"thanosruler":  {&components.ThanosRulerHandler{}, "thanos-ruler"},
	} {
		build := func(portName string, patch map[string]any) error {
			patch["name"] = kind.container
			props := map[string]any{"listenLocal": true, "containers": []any{patch}}
			if portName != "" {
				props["portName"] = portName
			}
			return coreKindErr(kind.handler, typ, "main", props)
		}
		for name, tc := range map[string]struct {
			portName string
			patch    map[string]any
			want     string // what the refusal holds; "" builds
		}{
			"readiness over HTTP": {"", map[string]any{"readinessProbe": probeOn("httpGet", "web")},
				`the patch's readiness probe names portName "web", which no port of the container has under listenLocal`},
			"liveness over TCP": {"", map[string]any{"livenessProbe": probeOn("tcpSocket", "web")},
				`the patch's liveness probe names portName "web"`},
			"startup over HTTP": {"", map[string]any{"startupProbe": probeOn("httpGet", "web")},
				`the patch's startup probe names portName "web"`},
			"an authored portName": {"metrics", map[string]any{"readinessProbe": probeOn("httpGet", "metrics")},
				`names portName "metrics"`},
			"beside a port of another name": {"", map[string]any{
				"ports":          []any{map[string]any{"name": "probe", "containerPort": 8081}},
				"readinessProbe": probeOn("httpGet", "web"),
			}, `name a port number in that probe, or a port the entry lists`},
			"a probe that sets no handler": {"", map[string]any{"readinessProbe": map[string]any{"periodSeconds": 30}}, ""},
			"a command":                    {"", map[string]any{"readinessProbe": probeOn("exec", nil)}, ""},
			"gRPC, by number":              {"", map[string]any{"readinessProbe": probeOn("grpc", 8081)}, ""},
			"a port number":                {"", map[string]any{"readinessProbe": probeOn("httpGet", 8081)}, ""},
			"a port the entry names itself": {"", map[string]any{
				"ports":          []any{map[string]any{"name": "web", "containerPort": 8081}},
				"readinessProbe": probeOn("httpGet", "web"),
			}, ""},
			// Only portName is judged: what another name resolves to is the
			// author's.
			"another name": {"", map[string]any{"readinessProbe": probeOn("httpGet", "elsewhere")}, ""},
		} {
			t.Run(typ+"/"+name, func(t *testing.T) {
				err := build(tc.portName, tc.patch)
				switch {
				case tc.want == "" && err != nil:
					t.Errorf("err = %v, want it built", err)
				case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
					t.Errorf("err = %v, want one mentioning %q", err, tc.want)
				}
			})
		}
	}
}

// With the web port renamed, a probe of the patch's own naming portName is
// refused on a probe the operator does not write as well: the kubelet resolves
// the name among the container's ports whoever wrote the probe. One that sets
// no handler there names nothing and builds (go-kure/launcher#2044).
func TestMonitoringWorkloads_RenamedPortUnwrittenProbe(t *testing.T) {
	numbered := probeOn("httpGet", 8081)
	for name, tc := range map[string]struct {
		handler   oam.ComponentHandler
		typ       string
		container string
		number    int
		unwritten string   // a probe the operator does not write here
		written   []string // the ones it writes, given a handler by number
	}{
		"thanosruler startup":  {&components.ThanosRulerHandler{}, "thanosruler", "thanos-ruler", 10902, "startup", []string{"readiness"}},
		"thanosruler liveness": {&components.ThanosRulerHandler{}, "thanosruler", "thanos-ruler", 10902, "liveness", []string{"readiness"}},
		"alertmanager startup": {&components.AlertmanagerHandler{}, "alertmanager", "alertmanager", 9093, "startup", []string{"liveness", "readiness"}},
	} {
		build := func(probe map[string]any) error {
			containers := renamedWebPortPatch(tc.container, tc.number, numbered, tc.written...)
			containers[0].(map[string]any)[tc.unwritten+"Probe"] = probe
			// The author's own Service: the check of the operator's one would
			// refuse the renamed port's name first.
			return coreKindErr(tc.handler, tc.typ, "main", map[string]any{"serviceName": "own", "containers": containers})
		}
		t.Run(name+" by portName", func(t *testing.T) {
			want := `whose name portName "web" the patch's ` + tc.unwritten + ` probe names;`
			if err := build(probeOn("httpGet", "web")); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("err = %v, want one mentioning %q", err, want)
			}
		})
		t.Run(name+" with no handler", func(t *testing.T) {
			if err := build(map[string]any{"periodSeconds": 30}); err != nil {
				t.Errorf("err = %v, want it built", err)
			}
		})
	}
}

// The refusal of a renamed web port says whose probe still names portName: one
// the operator writes, which the patch leaves without a handler, or one of the
// patch's own (go-kure/launcher#2044).
func TestMonitoringWorkloads_RenamedProbeSaysWhose(t *testing.T) {
	h := &components.AlertmanagerHandler{}
	for name, tc := range map[string]struct {
		probes []string
		probe  map[string]any
		want   string
	}{
		"both of the patch's": {[]string{"liveness", "readiness"}, probeOn("tcpSocket", "web"),
			`whose name portName "web" the patch's liveness and readiness probes name; those probes then name a port the container does not have and fail, which restarts the container and keeps the pod unready; keep the name portName gives the port, or give the patch those probes on a port the container has`},
		"one of each": {[]string{"readiness"}, probeOn("httpGet", "web"),
			`whose name portName "web" the Prometheus operator's liveness probe and the patch's readiness probe name;`},
	} {
		t.Run(name, func(t *testing.T) {
			err := coreKindErr(h, "alertmanager", "main", map[string]any{
				"containers": renamedWebPortPatch("alertmanager", 9093, tc.probe, tc.probes...),
			})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want one mentioning %q", err, tc.want)
			}
		})
	}
}
