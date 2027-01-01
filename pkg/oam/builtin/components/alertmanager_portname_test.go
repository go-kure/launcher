package components_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

// The two readers of portName that prometheus-operator v0.96.0 gives the
// alertmanager pods, and the model of the pods that
// TestAlertmanager_PortNameMatrix judges the kind against
// (go-kure/launcher#2044; the probe reader is modelled in
// monitoring_portname_model_test.go):
//
//   - the liveness and readiness probes of the alertmanager container, each an
//     httpGet on the port named portName at 9093 unless listenLocal is set,
//     which gives the container no web port and the probes no handler of that
//     name;
//   - the governing Service the operator creates unless serviceName is set,
//     also under listenLocal, with the ports portName (target port by name,
//     number 9093, TCP unless listenLocal), tcp-mesh (target mesh-tcp, 9094,
//     TCP) and udp-mesh (target mesh-udp, 9094, UDP). The endpoint controller
//     resolves a target port name over every container of the pod in order,
//     matching the name and the Service port's protocol, and the first match
//     is the port the endpoint gets.

const amWebPort = 9093

var amProbeNames = []string{"liveness", "readiness"}

// amPatches are the patches of the alertmanager container's ports the matrix
// tries: the web port's, as the prometheus kind has them, and the mesh ports'.
// A port at 9094 merges into the first port of that number, mesh-tcp, so
// mesh-udp is never the one a patch reaches.
var amPatches = append(slices.Clone(pnWebPatches),
	pnWebPatch{"mesh-tcp renamed", func(string, int) []trPort { return []trPort{{"gossip", 9094, false}} }},
	pnWebPatch{"mesh-tcp renamed, its name added at 9100", func(string, int) []trPort {
		return []trPort{{"gossip", 9094, false}, {"mesh-tcp", 9100, false}}
	}},
	pnWebPatch{"mesh-tcp renamed and made UDP", func(string, int) []trPort { return []trPort{{"gossip", 9094, true}} }},
)

// amReloaderPatches are the patches of the config-reloader container's ports.
var amReloaderPatches = []pnPorts{
	{"no reloader patch", nil},
	{"reloader portName at 9093", func(web string) []trPort { return []trPort{{web, 9093, false}} }},
	{"reloader portName at 9000", func(web string) []trPort { return []trPort{{web, 9000, false}} }},
	{"reloader mesh-tcp at 9000", func(string) []trPort { return []trPort{{"mesh-tcp", 9000, false}} }},
	{"reloader mesh-udp at 9000", func(string) []trPort { return []trPort{{"mesh-udp", 9000, true}} }},
}

// amShape is one row of the matrix: a spec, as indexes into the lists of the
// model.
type amShape struct {
	listenLocal, ownService bool
	portName                string // "" is the CRD default, web
	patch, probe, reloader  int
}

func (s amShape) name() string {
	return fmt.Sprintf("listenLocal=%t serviceName=%t portName=%q | %s | %s | %s", s.listenLocal, s.ownService, s.portName,
		amPatches[s.patch].name, pnProbes[s.probe].name, amReloaderPatches[s.reloader].name)
}

func (s amShape) web() string {
	if s.portName == "" {
		return "web"
	}
	return s.portName
}

// props are the properties of the alertmanager component the shape stands for.
func (s amShape) props() map[string]any {
	props := map[string]any{}
	if s.listenLocal {
		props["listenLocal"] = true
	}
	if s.ownService {
		props["serviceName"] = "alerts"
	}
	if s.portName != "" {
		props["portName"] = s.portName
	}
	var containers []any
	container := map[string]any{"name": "alertmanager"}
	if f := amPatches[s.patch].ports; f != nil {
		container["ports"] = trPortsProps(f(s.web(), amWebPort))
	}
	pnProbes[s.probe].into(container, s.web(), amProbeNames)
	if len(container) > 1 {
		containers = append(containers, container)
	}
	if f := amReloaderPatches[s.reloader].ports; f != nil {
		containers = append(containers, map[string]any{"name": "config-reloader", "ports": trPortsProps(f(s.web()))})
	}
	if containers != nil {
		props["containers"] = containers
	}
	return props
}

// refusals is what the model of the pod says is wrong with the shape: one
// sentence for each reader that reaches no port or the wrong one, and for each
// container the API refuses.
func (s amShape) refusals() []string {
	ports := []trPort{{"mesh-tcp", 9094, false}, {"mesh-udp", 9094, true}}
	var reloader []trPort
	if !s.listenLocal {
		ports = append([]trPort{{s.web(), amWebPort, false}}, ports...)
		reloader = []trPort{{"reloader-web", 8080, false}}
	}
	if f := amPatches[s.patch].ports; f != nil {
		ports = trMergeByNumber(ports, f(s.web(), amWebPort))
	}
	if f := amReloaderPatches[s.reloader].ports; f != nil {
		reloader = trMergeByNumber(reloader, f(s.web()))
	}
	out := slices.Concat(pnDuplicateNames("alertmanager", ports), pnDuplicateNames("config-reloader", reloader))
	// Under listenLocal the operator's probes name no port; the patch's own
	// naming portName still do.
	if !s.listenLocal || pnProbes[s.probe].names == "portName" {
		out = append(out, pnProbes[s.probe].refusals(ports, s.web(), amWebPort, amProbeNames)...)
	}
	if !s.ownService {
		service := []pnServicePort{{"mesh-tcp", false, 9094}, {"mesh-udp", true, 9094}}
		if !s.listenLocal {
			service = append(service, pnServicePort{s.web(), false, amWebPort})
		}
		out = append(out, pnServiceRefusals(slices.Concat(ports, reloader), service)...)
	}
	return out
}

// TestAlertmanager_PortNameMatrix closes the class behind the two readers of
// portName. Every row is a shape named by what it sets, and the kind refuses it
// exactly where the model of the pod (amShape.refusals) says a reader reaches no
// port or the wrong one, or the API refuses the container.
func TestAlertmanager_PortNameMatrix(t *testing.T) {
	t.Parallel()
	h := &components.AlertmanagerHandler{}
	var rows []amShape
	for _, listenLocal := range []bool{false, true} {
		for _, ownService := range []bool{false, true} {
			for _, portName := range []string{"", "amweb"} {
				for patch := range amPatches {
					for probe := range pnProbes {
						for reloader := range amReloaderPatches {
							rows = append(rows, amShape{listenLocal, ownService, portName, patch, probe, reloader})
						}
					}
				}
			}
		}
	}
	for _, s := range rows {
		t.Run(s.name(), func(t *testing.T) {
			want := s.refusals()
			err := coreKindErr(h, "alertmanager", "main", s.props())
			switch {
			case len(want) > 0 && err == nil:
				t.Errorf("built; the model of the pod says: %s", strings.Join(want, "; "))
			case len(want) == 0 && err != nil:
				t.Errorf("err = %v; the model of the pod says every reader reaches its port", err)
			}
		})
	}
}

// TestAlertmanager_PortNameDefects2044 holds the shapes of the two readers by
// name, each with the message that says which port the reader reaches. The
// matrix covers them as rows, and the class beside them.
func TestAlertmanager_PortNameDefects2044(t *testing.T) {
	h := &components.AlertmanagerHandler{}
	const image = "registry.example/side/side:1.0"
	port := func(name string, number int, protocol string) map[string]any {
		p := map[string]any{"name": name, "containerPort": number}
		if protocol != "" {
			p["protocol"] = protocol
		}
		return p
	}
	patch := func(extra map[string]any, ports ...any) map[string]any {
		c := map[string]any{"name": "alertmanager", "ports": ports}
		for k, v := range extra {
			c[k] = v
		}
		return c
	}
	httpGet := func(port string) map[string]any {
		return map[string]any{"httpGet": map[string]any{"path": "/-/ready", "port": port}}
	}
	// The web port renamed, with probes of the author's own on the new name,
	// so the Service's half alone is judged.
	own := map[string]any{"readinessProbe": httpGet("ui"), "livenessProbe": httpGet("ui")}
	reloader := func(ports ...any) map[string]any {
		return map[string]any{"name": "config-reloader", "ports": ports}
	}
	listed := func(name string, ports ...any) map[string]any {
		return map[string]any{"name": name, "image": image, "ports": ports}
	}
	for _, c := range []struct {
		name  string
		props map[string]any
		want  string // "" builds
	}{
		// The probes' half.
		{"web renamed, its name added at 9000: the operator's probes reach 9000",
			map[string]any{"serviceName": "alerts", "containers": []any{patch(nil, port("ui", 9093, ""), port("web", 9000, ""))}},
			`the port "web" is at 9000, not at the web port 9093`},
		{"the same with portName set",
			map[string]any{"serviceName": "alerts", "portName": "amweb", "containers": []any{patch(nil, port("ui", 9093, ""), port("amweb", 9000, ""))}},
			`the port "amweb" is at 9000, not at the web port 9093`},
		{"the same, the readiness probe the author's: the liveness probe still reaches 9000",
			map[string]any{"serviceName": "alerts", "containers": []any{patch(map[string]any{"readinessProbe": httpGet("ui")}, port("ui", 9093, ""), port("web", 9000, ""))}},
			`is at 9000, not at the web port 9093, and the Prometheus operator's liveness probe names portName "web"`},
		{"the same, both probes the author's",
			map[string]any{"serviceName": "alerts", "containers": []any{patch(own, port("ui", 9093, ""), port("web", 9000, ""))}},
			""},
		{"the same, the author's httpGet probes name web, which the author put at 9000",
			map[string]any{"serviceName": "alerts", "containers": []any{patch(map[string]any{
				"readinessProbe": httpGet("web"),
				"livenessProbe":  httpGet("web"),
			}, port("ui", 9093, ""), port("web", 9000, ""))}},
			""},
		{"the same under listenLocal, where the operator writes no httpGet probe",
			map[string]any{"serviceName": "alerts", "listenLocal": true, "containers": []any{patch(nil, port("ui", 9093, ""), port("web", 9000, ""))}},
			""},
		{"web renamed, the author's tcpSocket probes on the name added at 9000",
			map[string]any{"serviceName": "alerts", "containers": []any{patch(map[string]any{
				"readinessProbe": map[string]any{"tcpSocket": map[string]any{"port": "web"}},
				"livenessProbe":  map[string]any{"tcpSocket": map[string]any{"port": "web"}},
			}, port("ui", 9093, ""), port("web", 9000, ""))}},
			""},

		// The Service's half.
		{"mesh-tcp renamed: the Service's tcp-mesh port reaches no endpoint",
			map[string]any{"containers": []any{patch(nil, port("gossip", 9094, ""))}},
			"no TCP port of the pod has that name, so it reaches no endpoint"},
		{"mesh-tcp renamed, its name added at 9100: the Service reaches 9100",
			map[string]any{"containers": []any{patch(nil, port("gossip", 9094, ""), port("mesh-tcp", 9100, ""))}},
			"the first TCP port of the pod with that name is at 9100, so it reaches the wrong port"},
		{"mesh-tcp renamed and made UDP: the Service's tcp-mesh port reaches no endpoint",
			map[string]any{"containers": []any{patch(nil, port("gossip", 9094, "UDP"))}},
			"no TCP port of the pod has that name"},
		{"the web port made UDP, keeping its name: the TCP Service cannot resolve it",
			map[string]any{"containers": []any{patch(nil, port("web", 9093, "UDP"))}},
			`targets the port "web" by name as the TCP port 9093, and no TCP port of the pod has that name`},
		{"mesh-tcp renamed with a Service of the author's",
			map[string]any{"serviceName": "alerts", "containers": []any{patch(nil, port("gossip", 9094, ""))}}, ""},
		{"the web port renamed under listenLocal: the Service's web port is the author's setting",
			map[string]any{"listenLocal": true, "containers": []any{patch(own, port("ui", 9093, ""))}}, ""},
		{"web renamed, config-reloader has web at 9093: the Service resolves it there",
			map[string]any{"containers": []any{patch(own, port("ui", 9093, "")), reloader(port("web", 9093, ""))}}, ""},
		{"web renamed, config-reloader has web at 9000: the Service reaches 9000",
			map[string]any{"containers": []any{patch(own, port("ui", 9093, "")), reloader(port("web", 9000, ""))}},
			"the first TCP port of the pod with that name is at 9000, so it reaches the wrong port"},
		{"web renamed, the first listed container with web is at 9093",
			map[string]any{"containers": []any{patch(own, port("ui", 9093, "")), listed("first", port("web", 9093, "")), listed("second", port("web", 9000, ""))}}, ""},
		{"web renamed, the first listed container with web is at 9000",
			map[string]any{"containers": []any{patch(own, port("ui", 9093, "")), listed("first", port("web", 9000, "")), listed("second", port("web", 9093, ""))}},
			"the first TCP port of the pod with that name is at 9000, so it reaches the wrong port"},
		{"mesh-tcp renamed, mesh-tcp on a restartable init container at 9094",
			map[string]any{"containers": []any{patch(nil, port("gossip", 9094, ""))},
				"initContainers": []any{map[string]any{"name": "side", "image": image, "restartPolicy": "Always", "ports": []any{port("mesh-tcp", 9094, "")}}}}, ""},
		{"mesh-tcp renamed, mesh-tcp on an init container that does not restart",
			map[string]any{"containers": []any{patch(nil, port("gossip", 9094, ""))},
				"initContainers": []any{map[string]any{"name": "side", "image": image, "ports": []any{port("mesh-tcp", 9094, "")}}}},
			"no TCP port of the pod has that name, so it reaches no endpoint"},
		// The operator's init-config-reloader comes before the listed init
		// containers, and restarts where its patch says so.
		{"mesh-tcp renamed, the patched init-config-reloader restarts with mesh-tcp at 9000, an added one after it at 9094",
			map[string]any{"containers": []any{patch(nil, port("gossip", 9094, ""))},
				"initContainers": []any{
					map[string]any{"name": "side", "image": image, "restartPolicy": "Always", "ports": []any{port("mesh-tcp", 9094, "")}},
					map[string]any{"name": "init-config-reloader", "restartPolicy": "Always", "ports": []any{port("mesh-tcp", 9000, "")}},
				}},
			"the first TCP port of the pod with that name is at 9000, so it reaches the wrong port"},
		{"mesh-tcp renamed, the patched init-config-reloader restarts with mesh-tcp at 9094, an added one after it at 9000",
			map[string]any{"containers": []any{patch(nil, port("gossip", 9094, ""))},
				"initContainers": []any{
					map[string]any{"name": "side", "image": image, "restartPolicy": "Always", "ports": []any{port("mesh-tcp", 9000, "")}},
					map[string]any{"name": "init-config-reloader", "restartPolicy": "Always", "ports": []any{port("mesh-tcp", 9094, "")}},
				}}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			err := coreKindErr(h, "alertmanager", "main", c.props)
			switch {
			case c.want == "" && err != nil:
				t.Errorf("err = %v, want it built", err)
			case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
				t.Errorf("err = %v, want one mentioning %q", err, c.want)
			}
		})
	}
}
