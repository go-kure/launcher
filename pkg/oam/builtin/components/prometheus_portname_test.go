package components_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

// The two readers of portName that prometheus-operator v0.96.0 gives the
// prometheus pods, and the model of the pods that TestPrometheus_PortNameMatrix
// judges the kind against (go-kure/launcher#2044; the probe reader is modelled
// in monitoring_portname_model_test.go):
//
//   - the startup, liveness and readiness probes of the prometheus container,
//     each an httpGet on the port named portName at 9090 unless listenLocal is
//     set, which gives the container no web port and the probes an exec handler;
//   - the governing Service the operator creates unless serviceName is set,
//     also under listenLocal, with the TCP ports portName (target port by name,
//     number 9090, unless listenLocal gives the pods no web port) and, where
//     thanos is set, grpc (target grpc, 10901). The endpoint controller resolves
//     a target port name over every container of the pod in order (prometheus,
//     config-reloader, thanos-sidecar), matching the name and the Service port's
//     protocol, and the first match is the port the endpoint gets.

const promWebPort = 9090

var promProbeNames = []string{"startup", "liveness", "readiness"}

// promPatches are the patches of the prometheus container's ports the matrix
// tries: the web port's, and a port named grpc that the Thanos sidecar's grpc
// port must not lose its Service to.
var promPatches = append(slices.Clone(pnWebPatches),
	pnWebPatch{"grpc added at 9000", func(string, int) []trPort { return []trPort{{"grpc", 9000, false}} }},
)

// promReloaderPatches are the patches of the config-reloader container's ports.
var promReloaderPatches = []pnPorts{
	{"no reloader patch", nil},
	{"reloader portName at 9090", func(web string) []trPort { return []trPort{{web, 9090, false}} }},
	{"reloader portName at 9000", func(web string) []trPort { return []trPort{{web, 9000, false}} }},
	{"reloader grpc at 9000", func(string) []trPort { return []trPort{{"grpc", 9000, false}} }},
}

// promSidecarPatches are the patches of the thanos-sidecar container's ports,
// tried where thanos is set.
var promSidecarPatches = []pnPorts{
	{"no sidecar patch", nil},
	{"sidecar grpc renamed", func(string) []trPort { return []trPort{{"grpc-api", 10901, false}} }},
	{"sidecar grpc UDP keeping its name", func(string) []trPort { return []trPort{{"grpc", 10901, true}} }},
}

// promShape is one row of the matrix: a spec, as indexes into the lists of the
// model.
type promShape struct {
	listenLocal, ownService, thanos bool
	portName                        string // "" is the CRD default, web
	patch, probe, reloader, sidecar int
}

func (s promShape) name() string {
	return fmt.Sprintf("listenLocal=%t serviceName=%t thanos=%t portName=%q | %s | %s | %s | %s", s.listenLocal, s.ownService, s.thanos, s.portName,
		promPatches[s.patch].name, pnProbes[s.probe].name, promReloaderPatches[s.reloader].name, promSidecarPatches[s.sidecar].name)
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
	if s.thanos {
		props["thanos"] = map[string]any{}
	}
	if s.portName != "" {
		props["portName"] = s.portName
	}
	var containers []any
	container := map[string]any{"name": "prometheus"}
	if f := promPatches[s.patch].ports; f != nil {
		container["ports"] = trPortsProps(f(s.web(), promWebPort))
	}
	pnProbes[s.probe].into(container, s.web(), promProbeNames)
	if len(container) > 1 {
		containers = append(containers, container)
	}
	if f := promReloaderPatches[s.reloader].ports; f != nil {
		containers = append(containers, map[string]any{"name": "config-reloader", "ports": trPortsProps(f(s.web()))})
	}
	if f := promSidecarPatches[s.sidecar].ports; f != nil {
		containers = append(containers, map[string]any{"name": "thanos-sidecar", "ports": trPortsProps(f(s.web()))})
	}
	if containers != nil {
		props["containers"] = containers
	}
	return props
}

// refusals is what the model of the pod says is wrong with the shape: one
// sentence for each reader that reaches no port or the wrong one, and for each
// container the API refuses.
func (s promShape) refusals() []string {
	var ports, reloader, sidecar []trPort
	if !s.listenLocal {
		ports = []trPort{{s.web(), promWebPort, false}}
		reloader = []trPort{{"reloader-web", 8080, false}}
	}
	if s.thanos {
		sidecar = []trPort{{"http", 10902, false}, {"grpc", 10901, false}}
	}
	if f := promPatches[s.patch].ports; f != nil {
		ports = trMergeByNumber(ports, f(s.web(), promWebPort))
	}
	if f := promReloaderPatches[s.reloader].ports; f != nil {
		reloader = trMergeByNumber(reloader, f(s.web()))
	}
	if f := promSidecarPatches[s.sidecar].ports; f != nil {
		sidecar = trMergeByNumber(sidecar, f(s.web()))
	}
	out := slices.Concat(pnDuplicateNames("prometheus", ports), pnDuplicateNames("config-reloader", reloader), pnDuplicateNames("thanos-sidecar", sidecar))
	// Under listenLocal the operator's probes name no port; the patch's own
	// naming portName still do.
	if !s.listenLocal || pnProbes[s.probe].names == "portName" {
		out = append(out, pnProbes[s.probe].refusals(ports, s.web(), promWebPort, promProbeNames)...)
	}
	if !s.ownService {
		if s.thanos && s.web() == "grpc" {
			out = append(out, "the Service has two ports named grpc")
		}
		var service []pnServicePort
		if !s.listenLocal {
			service = append(service, pnServicePort{s.web(), false, promWebPort})
		}
		if s.thanos {
			service = append(service, pnServicePort{"grpc", false, 10901})
		}
		out = append(out, pnServiceRefusals(slices.Concat(ports, reloader, sidecar), service)...)
	}
	return out
}

// TestPrometheus_PortNameMatrix closes the class behind the two readers of
// portName. Every row is a shape named by what it sets, and the kind refuses it
// exactly where the model of the pod (promShape.refusals) says a reader reaches
// no port or the wrong one, or the API refuses the container.
func TestPrometheus_PortNameMatrix(t *testing.T) {
	t.Parallel()
	h := &components.PrometheusHandler{}
	var rows []promShape
	for _, listenLocal := range []bool{false, true} {
		for _, ownService := range []bool{false, true} {
			for _, thanos := range []bool{false, true} {
				for _, portName := range []string{"", "grpc"} {
					for patch := range promPatches {
						for probe := range pnProbes {
							for reloader := range promReloaderPatches {
								for sidecar := range promSidecarPatches {
									if sidecar > 0 && !thanos {
										// Without thanos there is no sidecar to patch.
										continue
									}
									rows = append(rows, promShape{listenLocal, ownService, thanos, portName, patch, probe, reloader, sidecar})
								}
							}
						}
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

// TestPrometheus_PortNameDefects2044 holds the shapes of the two readers by
// name, each with the message that says which port the reader reaches. The
// matrix covers them as rows, and the class beside them.
func TestPrometheus_PortNameDefects2044(t *testing.T) {
	h := &components.PrometheusHandler{}
	const image = "registry.example/side/side:1.0"
	port := func(name string, number int, protocol string) map[string]any {
		p := map[string]any{"name": name, "containerPort": number}
		if protocol != "" {
			p["protocol"] = protocol
		}
		return p
	}
	container := func(name string, extra map[string]any, ports ...any) map[string]any {
		c := map[string]any{"name": name, "ports": ports}
		for k, v := range extra {
			c[k] = v
		}
		return c
	}
	patch := func(extra map[string]any, ports ...any) map[string]any {
		return container("prometheus", extra, ports...)
	}
	httpGet := func(port string) map[string]any {
		return map[string]any{"httpGet": map[string]any{"path": "/-/ready", "port": port}}
	}
	// The web port renamed, with probes of the author's own on the new name,
	// so the Service's half alone is judged.
	own := map[string]any{"startupProbe": httpGet("ui"), "readinessProbe": httpGet("ui"), "livenessProbe": httpGet("ui")}
	listed := func(name string, ports ...any) map[string]any {
		return map[string]any{"name": name, "image": image, "ports": ports}
	}
	thanos := map[string]any{}
	for _, c := range []struct {
		name  string
		props map[string]any
		want  string // "" builds
	}{
		// The probes' half.
		{"web renamed, its name added at 9000: the operator's probes reach 9000",
			map[string]any{"serviceName": "metrics", "containers": []any{patch(nil, port("ui", 9090, ""), port("web", 9000, ""))}},
			`the port "web" is at 9000, not at the web port 9090`},
		{"the same with portName set",
			map[string]any{"serviceName": "metrics", "portName": "promweb", "containers": []any{patch(nil, port("ui", 9090, ""), port("promweb", 9000, ""))}},
			`the port "promweb" is at 9000, not at the web port 9090`},
		{"the same, the readiness probe the author's: the startup and liveness probes still reach 9000",
			map[string]any{"serviceName": "metrics", "containers": []any{patch(map[string]any{"readinessProbe": httpGet("ui")}, port("ui", 9090, ""), port("web", 9000, ""))}},
			`is at 9000, not at the web port 9090, and the Prometheus operator's startup and liveness probes name portName "web"`},
		{"the same, the author's httpGet probes name web, which the author put at 9000",
			map[string]any{"serviceName": "metrics", "containers": []any{patch(map[string]any{
				"startupProbe":   httpGet("web"),
				"readinessProbe": httpGet("web"),
				"livenessProbe":  httpGet("web"),
			}, port("ui", 9090, ""), port("web", 9000, ""))}},
			""},
		{"the same, the three probes the author's",
			map[string]any{"serviceName": "metrics", "containers": []any{patch(own, port("ui", 9090, ""), port("web", 9000, ""))}},
			""},
		{"the same under listenLocal, where the operator writes an exec probe",
			map[string]any{"serviceName": "metrics", "listenLocal": true, "containers": []any{patch(nil, port("ui", 9090, ""), port("web", 9000, ""))}},
			""},
		{"web renamed, the author's tcpSocket probes on the name added at 9000",
			map[string]any{"serviceName": "metrics", "containers": []any{patch(map[string]any{
				"startupProbe":   map[string]any{"tcpSocket": map[string]any{"port": "web"}},
				"readinessProbe": map[string]any{"tcpSocket": map[string]any{"port": "web"}},
				"livenessProbe":  map[string]any{"tcpSocket": map[string]any{"port": "web"}},
			}, port("ui", 9090, ""), port("web", 9000, ""))}},
			""},

		// The Service's half.
		{"the sidecar's grpc port renamed: the Service's grpc port reaches no endpoint",
			map[string]any{"thanos": thanos, "containers": []any{container("thanos-sidecar", nil, port("grpc-api", 10901, ""))}},
			"no TCP port of the pod has that name, so it reaches no endpoint"},
		{"the sidecar's grpc port made UDP, keeping its name",
			map[string]any{"thanos": thanos, "containers": []any{container("thanos-sidecar", nil, port("grpc", 10901, "UDP"))}},
			`targets the port "grpc" by name as the TCP port 10901, and no TCP port of the pod has that name`},
		{"the prometheus container has a port grpc at 9000 before the sidecar's",
			map[string]any{"thanos": thanos, "containers": []any{patch(nil, port("grpc", 9000, ""))}},
			"the first TCP port of the pod with that name is at 9000, so it reaches the wrong port"},
		{"the config-reloader has a port grpc at 9000 before the sidecar's",
			map[string]any{"thanos": thanos, "containers": []any{container("config-reloader", nil, port("grpc", 9000, ""))}},
			"the first TCP port of the pod with that name is at 9000, so it reaches the wrong port"},
		{"the same with a Service of the author's",
			map[string]any{"thanos": thanos, "serviceName": "metrics", "containers": []any{container("thanos-sidecar", nil, port("grpc-api", 10901, ""))}}, ""},
		{"the same under listenLocal: the Service's grpc port is judged beside no web port",
			map[string]any{"thanos": thanos, "listenLocal": true, "containers": []any{container("thanos-sidecar", nil, port("grpc-api", 10901, ""))}},
			"no TCP port of the pod has that name"},
		{"a port grpc at 9000 without thanos: the operator's Service has no grpc port",
			map[string]any{"containers": []any{patch(nil, port("grpc", 9000, ""))}}, ""},
		{"the web port made UDP, keeping its name: the TCP Service cannot resolve it",
			map[string]any{"containers": []any{patch(nil, port("web", 9090, "UDP"))}},
			`targets the port "web" by name as the TCP port 9090, and no TCP port of the pod has that name`},
		{"the web port renamed under listenLocal: the Service's web port is the author's setting",
			map[string]any{"listenLocal": true, "containers": []any{patch(own, port("ui", 9090, ""))}}, ""},
		{"web renamed, config-reloader has web at 9090: the Service resolves it there",
			map[string]any{"containers": []any{patch(own, port("ui", 9090, "")), container("config-reloader", nil, port("web", 9090, ""))}}, ""},
		{"web renamed, config-reloader has web at 9000: the Service reaches 9000",
			map[string]any{"containers": []any{patch(own, port("ui", 9090, "")), container("config-reloader", nil, port("web", 9000, ""))}},
			"the first TCP port of the pod with that name is at 9000, so it reaches the wrong port"},
		{"web renamed, the first listed container with web is at 9090",
			map[string]any{"containers": []any{patch(own, port("ui", 9090, "")), listed("first", port("web", 9090, "")), listed("second", port("web", 9000, ""))}}, ""},
		{"web renamed, the first listed container with web is at 9000",
			map[string]any{"containers": []any{patch(own, port("ui", 9090, "")), listed("first", port("web", 9000, "")), listed("second", port("web", 9090, ""))}},
			"the first TCP port of the pod with that name is at 9000, so it reaches the wrong port"},
		{"the sidecar's grpc renamed, grpc on a restartable init container",
			map[string]any{"thanos": thanos, "containers": []any{container("thanos-sidecar", nil, port("grpc-api", 10901, ""))},
				"initContainers": []any{map[string]any{"name": "side", "image": image, "restartPolicy": "Always", "ports": []any{port("grpc", 10901, "")}}}}, ""},
		{"the sidecar's grpc renamed, grpc on an init container that does not restart",
			map[string]any{"thanos": thanos, "containers": []any{container("thanos-sidecar", nil, port("grpc-api", 10901, ""))},
				"initContainers": []any{map[string]any{"name": "side", "image": image, "ports": []any{port("grpc", 10901, "")}}}},
			"no TCP port of the pod has that name"},
		// The operator's init-config-reloader comes before the listed init
		// containers, and restarts where its patch says so.
		{"the sidecar's grpc renamed, the patched init-config-reloader restarts with grpc at 9000, an added one after it at 10901",
			map[string]any{"thanos": thanos, "containers": []any{container("thanos-sidecar", nil, port("grpc-api", 10901, ""))},
				"initContainers": []any{
					map[string]any{"name": "side", "image": image, "restartPolicy": "Always", "ports": []any{port("grpc", 10901, "")}},
					map[string]any{"name": "init-config-reloader", "restartPolicy": "Always", "ports": []any{port("grpc", 9000, "")}},
				}},
			"the first TCP port of the pod with that name is at 9000, so it reaches the wrong port"},
		{"the sidecar's grpc renamed, the patched init-config-reloader restarts with grpc at 10901, an added one after it at 9000",
			map[string]any{"thanos": thanos, "containers": []any{container("thanos-sidecar", nil, port("grpc-api", 10901, ""))},
				"initContainers": []any{
					map[string]any{"name": "side", "image": image, "restartPolicy": "Always", "ports": []any{port("grpc", 9000, "")}},
					map[string]any{"name": "init-config-reloader", "restartPolicy": "Always", "ports": []any{port("grpc", 10901, "")}},
				}}, ""},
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
