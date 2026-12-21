package components_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

// The probe reader of portName on the prometheus pods, and the model of the
// pods that TestPrometheus_PortNameMatrix judges the kind against
// (go-kure/launcher#2044, the probe model in monitoring_portname_model_test.go).
// The operator writes a startup, a liveness and a readiness probe on the
// prometheus container, each an httpGet on the port named portName at 9090
// unless listenLocal is set, which gives the container no web port and the
// probes an exec handler.

const promWebPort = 9090

var promProbeNames = []string{"startup", "liveness", "readiness"}

// promShape is one row of the matrix: a spec, as indexes into the lists of the
// model.
type promShape struct {
	listenLocal, ownService bool
	portName                string // "" is the CRD default, web
	patch, probe            int
}

func (s promShape) name() string {
	return fmt.Sprintf("listenLocal=%t serviceName=%t portName=%q | %s | %s", s.listenLocal, s.ownService, s.portName,
		pnWebPatches[s.patch].name, pnProbes[s.probe].name)
}

func (s promShape) web() string {
	if s.portName == "" {
		return "web"
	}
	return s.portName
}

// props are the properties of the prometheus component the shape stands for.
func (s promShape) props() map[string]any {
	props := map[string]any{}
	if s.listenLocal {
		props["listenLocal"] = true
	}
	if s.ownService {
		props["serviceName"] = "metrics"
	}
	if s.portName != "" {
		props["portName"] = s.portName
	}
	container := map[string]any{"name": "prometheus"}
	if f := pnWebPatches[s.patch].ports; f != nil {
		container["ports"] = trPortsProps(f(s.web(), promWebPort))
	}
	pnProbes[s.probe].into(container, s.web(), promProbeNames)
	if len(container) > 1 {
		props["containers"] = []any{container}
	}
	return props
}

// refusals is what the model of the pod says is wrong with the shape: one
// sentence for each probe that reaches no port or the wrong one, and for each
// container the API refuses.
func (s promShape) refusals() []string {
	var ports []trPort
	if !s.listenLocal {
		ports = []trPort{{s.web(), promWebPort, false}}
	}
	if f := pnWebPatches[s.patch].ports; f != nil {
		ports = trMergeByNumber(ports, f(s.web(), promWebPort))
	}
	out := pnDuplicateNames("prometheus", ports)
	if !s.listenLocal {
		out = append(out, pnProbes[s.probe].refusals(ports, s.web(), promWebPort, promProbeNames)...)
	}
	return out
}

// TestPrometheus_PortNameMatrix closes the class behind the probe reader of
// portName. Every row is a shape named by what it sets, and the kind refuses it
// exactly where the model of the pod (promShape.refusals) says a probe reaches
// no port or the wrong one, or the API refuses the container.
func TestPrometheus_PortNameMatrix(t *testing.T) {
	h := &components.PrometheusHandler{}
	var rows []promShape
	for _, listenLocal := range []bool{false, true} {
		for _, ownService := range []bool{false, true} {
			for _, portName := range []string{"", "promweb"} {
				for patch := range pnWebPatches {
					for probe := range pnProbes {
						rows = append(rows, promShape{listenLocal, ownService, portName, patch, probe})
					}
				}
			}
		}
	}
	for _, s := range rows {
		t.Run(s.name(), func(t *testing.T) {
			want := s.refusals()
			err := coreKindErr(h, "prometheus", "main", s.props())
			switch {
			case len(want) > 0 && err == nil:
				t.Errorf("built; the model of the pod says: %s", strings.Join(want, "; "))
			case len(want) == 0 && err != nil:
				t.Errorf("err = %v; the model of the pod says every reader reaches its port", err)
			}
		})
	}
}

// TestPrometheus_PortNameDefects2044 holds the shapes of the probe reader by
// name, each with the message that says which port the probe reaches. The
// matrix covers them as rows, and the class beside them.
func TestPrometheus_PortNameDefects2044(t *testing.T) {
	h := &components.PrometheusHandler{}
	port := func(name string, number int) map[string]any {
		return map[string]any{"name": name, "containerPort": number}
	}
	patch := func(extra map[string]any, ports ...any) map[string]any {
		c := map[string]any{"name": "prometheus", "ports": ports}
		for k, v := range extra {
			c[k] = v
		}
		return c
	}
	httpGet := func(port string) map[string]any {
		return map[string]any{"httpGet": map[string]any{"path": "/-/ready", "port": port}}
	}
	for _, c := range []struct {
		name  string
		props map[string]any
		want  string // "" builds
	}{
		{"web renamed, its name added at 9000: the operator's probes reach 9000",
			map[string]any{"containers": []any{patch(nil, port("ui", 9090), port("web", 9000))}},
			`the port "web" is at 9000, not at the web port 9090`},
		{"the same with portName set",
			map[string]any{"portName": "promweb", "containers": []any{patch(nil, port("ui", 9090), port("promweb", 9000))}},
			`the port "promweb" is at 9000, not at the web port 9090`},
		{"the same, the readiness probe the author's: the startup and liveness probes still reach 9000",
			map[string]any{"containers": []any{patch(map[string]any{"readinessProbe": httpGet("ui")}, port("ui", 9090), port("web", 9000))}},
			"startup and liveness probes"},
		{"the same, the three probes the author's",
			map[string]any{"containers": []any{patch(map[string]any{
				"startupProbe": httpGet("ui"), "readinessProbe": httpGet("ui"), "livenessProbe": httpGet("ui"),
			}, port("ui", 9090), port("web", 9000))}},
			""},
		{"the same under listenLocal, where the operator writes an exec probe",
			map[string]any{"listenLocal": true, "containers": []any{patch(nil, port("ui", 9090), port("web", 9000))}},
			""},
		{"web renamed, the author's tcpSocket probes on the name added at 9000",
			map[string]any{"containers": []any{patch(map[string]any{
				"startupProbe":   map[string]any{"tcpSocket": map[string]any{"port": "web"}},
				"readinessProbe": map[string]any{"tcpSocket": map[string]any{"port": "web"}},
				"livenessProbe":  map[string]any{"tcpSocket": map[string]any{"port": "web"}},
			}, port("ui", 9090), port("web", 9000))}},
			""},
	} {
		t.Run(c.name, func(t *testing.T) {
			err := coreKindErr(h, "prometheus", "main", c.props)
			switch {
			case c.want == "" && err != nil:
				t.Errorf("err = %v, want it built", err)
			case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
				t.Errorf("err = %v, want one mentioning %q", err, c.want)
			}
		})
	}
}
