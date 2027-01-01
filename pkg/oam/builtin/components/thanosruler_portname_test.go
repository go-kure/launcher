package components_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

// The two readers of portName that prometheus-operator v0.96.0 gives the
// thanosruler pods, and the model of the pods that TestThanosRuler_PortNameMatrix
// judges the kind against (go-kure/launcher#2044):
//
//   - the readiness probe of the thanos-ruler container, which is an httpGet
//     on the port named portName unless listenLocal is set (an exec probe
//     then). The kubelet resolves that name among the ports of the probed
//     container only, by name alone, whatever the protocol, and the first
//     port of the name is the one probed;
//   - the governing Service the operator creates unless serviceName is set,
//     also under listenLocal, with the TCP ports portName (target port by
//     name, number 10902) and grpc (10901). The endpoint controller resolves a
//     target port name over every container of the pod in order, matching the
//     name and the Service port's protocol, and the first match is the port
//     the endpoint gets.

// trPort is a port of the pod model: unset protocol is TCP.
type trPort struct {
	name   string
	number int
	udp    bool
}

// trMergeByNumber is how the operator merges a patch's ports into a generated
// container's: by number, each patch port replacing the name, and the protocol
// where it sets one, of the port of its number, or added where none has it.
func trMergeByNumber(have, patch []trPort) []trPort {
	if len(have) == 0 {
		// The merge takes the patch's list whole where the generated
		// container has no ports.
		return slices.Clone(patch)
	}
	out := slices.Clone(have)
	for _, p := range patch {
		i := slices.IndexFunc(out, func(q trPort) bool { return q.number == p.number })
		if i < 0 {
			out = append(out, p)
			continue
		}
		if p.name != "" {
			out[i].name = p.name
		}
		if p.udp {
			out[i].udp = true
		}
	}
	return out
}

// trRulerPatches are the patches of the thanos-ruler container's ports the
// matrix tries; web is the name portName gives the web port.
var trRulerPatches = []struct {
	name  string
	ports func(web string) []trPort
}{
	{"no ruler patch", nil},
	{"web renamed", func(string) []trPort { return []trPort{{"ruler-ui", 10902, false}} }},
	{"web renamed to web", func(string) []trPort { return []trPort{{"web", 10902, false}} }},
	{"web renamed, its name added at 9000", func(web string) []trPort { return []trPort{{"ruler-ui", 10902, false}, {web, 9000, false}} }},
	{"grpc renamed", func(string) []trPort { return []trPort{{"grpc-api", 10901, false}} }},
	{"both renamed", func(string) []trPort { return []trPort{{"ruler-ui", 10902, false}, {"grpc-api", 10901, false}} }},
	{"web UDP keeping its name", func(web string) []trPort { return []trPort{{web, 10902, true}} }},
	{"web UDP renamed", func(string) []trPort { return []trPort{{"ruler-ui", 10902, true}} }},
	{"grpc UDP keeping its name", func(string) []trPort { return []trPort{{"grpc", 10901, true}} }},
}

// trProbes are the readiness probes of the thanos-ruler patch the matrix
// tries: none, or one that sets a handler (which replaces the operator's
// whole) naming portName or another port by name.
var trProbes = []struct{ name, kind, names string }{
	{"no probe", "", ""},
	{"httpGet naming another name", "httpGet", "other"},
	{"httpGet naming portName", "httpGet", "portName"},
	{"tcpSocket naming portName", "tcpSocket", "portName"},
}

// trReloaderPatches are the patches of the config-reloader container's ports.
var trReloaderPatches = []struct {
	name  string
	ports func(web string) []trPort
}{
	{"no reloader patch", nil},
	{"reloader portName at 10902", func(web string) []trPort { return []trPort{{web, 10902, false}} }},
	{"reloader portName at 9000", func(web string) []trPort { return []trPort{{web, 9000, false}} }},
}

// trShape is one row of the matrix: a spec, as indexes into the lists above.
type trShape struct {
	listenLocal, ownService bool
	portName                string // "" is the CRD default, web
	ruler, probe, reloader  int
}

func (s trShape) name() string {
	return fmt.Sprintf("listenLocal=%t serviceName=%t portName=%q | %s | %s | %s", s.listenLocal, s.ownService, s.portName,
		trRulerPatches[s.ruler].name, trProbes[s.probe].name, trReloaderPatches[s.reloader].name)
}

func (s trShape) web() string {
	if s.portName == "" {
		return "web"
	}
	return s.portName
}

func trPortsProps(ports []trPort) []any {
	var out []any
	for _, p := range ports {
		port := map[string]any{"name": p.name, "containerPort": p.number}
		if p.udp {
			port["protocol"] = "UDP"
		}
		out = append(out, port)
	}
	return out
}

// props are the properties of the thanosruler component the shape stands for.
func (s trShape) props() map[string]any {
	props := map[string]any{}
	if s.listenLocal {
		props["listenLocal"] = true
	}
	if s.ownService {
		props["serviceName"] = "rules"
	}
	if s.portName != "" {
		props["portName"] = s.portName
	}
	var containers []any
	ruler := map[string]any{"name": "thanos-ruler"}
	if f := trRulerPatches[s.ruler].ports; f != nil {
		ruler["ports"] = trPortsProps(f(s.web()))
	}
	if p := trProbes[s.probe]; p.kind != "" {
		port := "ruler-ui"
		if p.names == "portName" {
			port = s.web()
		}
		handler := map[string]any{"port": port}
		if p.kind == "httpGet" {
			handler["path"] = "/-/ready"
		}
		ruler["readinessProbe"] = map[string]any{p.kind: handler}
	}
	if len(ruler) > 1 {
		containers = append(containers, ruler)
	}
	if f := trReloaderPatches[s.reloader].ports; f != nil {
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
func (s trShape) refusals() []string {
	web := s.web()
	ruler := []trPort{{"grpc", 10901, false}}
	var reloader []trPort
	if !s.listenLocal {
		ruler = append(ruler, trPort{web, 10902, false})
		reloader = append(reloader, trPort{"reloader-web", 8080, false})
	}
	if f := trRulerPatches[s.ruler].ports; f != nil {
		ruler = trMergeByNumber(ruler, f(web))
	}
	if f := trReloaderPatches[s.reloader].ports; f != nil {
		reloader = trMergeByNumber(reloader, f(web))
	}
	var out []string

	// The API refuses a container whose ports name two alike, and the
	// Service two ports of one name.
	for container, ports := range map[string][]trPort{"thanos-ruler": ruler, "config-reloader": reloader} {
		seen := map[string]bool{}
		for _, p := range ports {
			if seen[p.name] {
				out = append(out, fmt.Sprintf("%s has two ports named %q", container, p.name))
			}
			seen[p.name] = true
		}
	}
	if !s.ownService && web == "grpc" {
		out = append(out, "the Service has two ports named grpc")
	}

	// The readiness probe. One that names portName needs a port of that name in
	// the container; the operator's own, which a patch that sets no handler
	// leaves, needs it at the web port, and is an exec probe under listenLocal.
	// A handler of the patch's names its port itself.
	if p := trProbes[s.probe]; p.names == "portName" || p.kind == "" && !s.listenLocal {
		first := slices.IndexFunc(ruler, func(q trPort) bool { return q.name == web })
		switch {
		case first < 0:
			out = append(out, fmt.Sprintf("the probe names %q, which no port of thanos-ruler has", web))
		case p.kind == "" && ruler[first].number != 10902:
			out = append(out, fmt.Sprintf("the operator's probe names %q, which is at %d", web, ruler[first].number))
		}
	}

	// The Service the operator creates, in pod order: TCP ports only.
	if !s.ownService {
		pod := slices.Concat(ruler, reloader)
		resolve := func(name string) int {
			i := slices.IndexFunc(pod, func(q trPort) bool { return q.name == name && !q.udp })
			if i < 0 {
				return 0
			}
			return pod[i].number
		}
		if got := resolve("grpc"); got != 10901 {
			out = append(out, fmt.Sprintf("the Service's grpc port resolves to %d", got))
		}
		if got := resolve(web); !s.listenLocal && got != 10902 {
			out = append(out, fmt.Sprintf("the Service's web port resolves to %d", got))
		}
	}
	return out
}

// TestThanosRuler_PortNameMatrix closes the class behind the two readers of
// portName. Every row is a shape named by what it sets, and the kind refuses it
// exactly where the model of the pod (trShape.refusals) says a reader reaches
// no port or the wrong one, or the API refuses the container.
func TestThanosRuler_PortNameMatrix(t *testing.T) {
	t.Parallel()
	h := &components.ThanosRulerHandler{}
	var rows []trShape
	for _, listenLocal := range []bool{false, true} {
		for _, ownService := range []bool{false, true} {
			for _, portName := range []string{"", "rulerweb", "grpc"} {
				for r := range trRulerPatches {
					for p := range trProbes {
						for l := range trReloaderPatches {
							rows = append(rows, trShape{listenLocal, ownService, portName, r, p, l})
						}
					}
				}
			}
		}
	}
	for _, s := range rows {
		t.Run(s.name(), func(t *testing.T) {
			want := s.refusals()
			err := coreKindErr(h, "thanosruler", "fast", s.props())
			switch {
			case len(want) > 0 && err == nil:
				t.Errorf("built; the model of the pod says: %s", strings.Join(want, "; "))
			case len(want) == 0 && err != nil:
				t.Errorf("err = %v; the model of the pod says every reader reaches its port", err)
			}
		})
	}
}

// TestThanosRuler_PortNameDefects2044 holds the four shapes of
// go-kure/launcher#2044 by name, each with the message that says which reader
// is wrong. The matrix covers them as rows, and the class beside them.
func TestThanosRuler_PortNameDefects2044(t *testing.T) {
	h := &components.ThanosRulerHandler{}
	rulerPorts := func(ports ...map[string]any) map[string]any {
		var l []any
		for _, p := range ports {
			l = append(l, p)
		}
		return map[string]any{"name": "thanos-ruler", "ports": l}
	}
	port := func(name string, number int, protocol string) map[string]any {
		p := map[string]any{"name": name, "containerPort": number}
		if protocol != "" {
			p["protocol"] = protocol
		}
		return p
	}
	withProbe := func(c map[string]any, probe map[string]any) map[string]any {
		c["readinessProbe"] = probe
		return c
	}
	for _, c := range []struct {
		name  string
		props map[string]any
		want  string // "" builds
	}{
		{"listenLocal, no serviceName, the grpc port renamed: the Service loses its gRPC target",
			map[string]any{"listenLocal": true, "containers": []any{rulerPorts(port("grpc-api", 10901, ""))}},
			`targets the port "grpc" by name`},
		{"the web port 10902 made UDP, keeping its name: the TCP Service cannot resolve it",
			map[string]any{"containers": []any{rulerPorts(port("web", 10902, "UDP"))}},
			"no TCP port of the pod has that name"},
		{"portName grpc, serviceName set, the web port renamed web, the author's tcpSocket probe on grpc",
			map[string]any{"portName": "grpc", "serviceName": "rules", "containers": []any{
				withProbe(rulerPorts(port("web", 10902, "")), map[string]any{"tcpSocket": map[string]any{"port": "grpc"}})}},
			""},
		{"a config-reloader port web at 10902 beside a renamed web port with the author's probe on the new name",
			map[string]any{"containers": []any{
				withProbe(rulerPorts(port("ruler-ui", 10902, "")), map[string]any{"httpGet": map[string]any{"path": "/-/ready", "port": "ruler-ui"}}),
				map[string]any{"name": "config-reloader", "ports": []any{port("web", 10902, "")}}}},
			""},
	} {
		t.Run(c.name, func(t *testing.T) {
			err := coreKindErr(h, "thanosruler", "fast", c.props)
			switch {
			case c.want == "" && err != nil:
				t.Errorf("err = %v, want it built", err)
			case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
				t.Errorf("err = %v, want one mentioning %q", err, c.want)
			}
		})
	}
}

// TestThanosRuler_ServicePortOverThePod holds what the matrix's model, which
// has the two generated containers only, leaves out: the Service resolves a
// port name over the containers the spec lists, in order, then over the init
// containers that restart, and a generated container with no ports takes the
// patch's list whole.
func TestThanosRuler_ServicePortOverThePod(t *testing.T) {
	h := &components.ThanosRulerHandler{}
	const image = "registry.example/side/side:1.0"
	port := func(name string, number int, protocol string) map[string]any {
		p := map[string]any{"name": name, "containerPort": number}
		if protocol != "" {
			p["protocol"] = protocol
		}
		return p
	}
	// The thanos-ruler web port renamed, with a probe of the author's own on
	// the new name, so the Service's web half alone is judged.
	renamed := map[string]any{
		"name": "thanos-ruler", "ports": []any{port("ruler-ui", 10902, "")},
		"readinessProbe": map[string]any{"httpGet": map[string]any{"path": "/-/ready", "port": "ruler-ui"}},
	}
	listed := func(name string, ports ...any) map[string]any {
		return map[string]any{"name": name, "image": image, "ports": ports}
	}
	grpcRenamed := map[string]any{"name": "thanos-ruler", "ports": []any{port("grpc-api", 10901, "")}}
	for _, c := range []struct {
		name  string
		props map[string]any
		want  string // "" builds
	}{
		{"the first listed container with web is at 10902",
			map[string]any{"containers": []any{renamed, listed("first", port("web", 10902, "")), listed("second", port("web", 9000, ""))}}, ""},
		{"the first listed container with web is at 9000",
			map[string]any{"containers": []any{renamed, listed("first", port("web", 9000, "")), listed("second", port("web", 10902, ""))}},
			"the first TCP port of the pod with that name is at 9000, so it reaches the wrong port"},
		{"a listed container's grpc before a restartable init container's",
			map[string]any{"listenLocal": true, "containers": []any{grpcRenamed, listed("first", port("grpc", 9000, ""))},
				"initContainers": []any{map[string]any{"name": "side", "image": image, "restartPolicy": "Always", "ports": []any{port("grpc", 10901, "")}}}},
			"the first TCP port of the pod with that name is at 9000, so it reaches the wrong port"},
		{"grpc on a restartable init container",
			map[string]any{"listenLocal": true, "containers": []any{grpcRenamed},
				"initContainers": []any{map[string]any{"name": "side", "image": image, "restartPolicy": "Always", "ports": []any{port("grpc", 10901, "")}}}}, ""},
		{"grpc on an init container that does not restart",
			map[string]any{"listenLocal": true, "containers": []any{grpcRenamed},
				"initContainers": []any{map[string]any{"name": "side", "image": image, "ports": []any{port("grpc", 10901, "")}}}},
			"no TCP port of the pod has that name, so it reaches no endpoint"},
		{"grpc on a config-reloader with no generated ports, a UDP port of its number after it",
			map[string]any{"listenLocal": true, "containers": []any{grpcRenamed,
				map[string]any{"name": "config-reloader", "ports": []any{port("grpc", 10901, ""), port("metrics", 10901, "UDP")}}}}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			err := coreKindErr(h, "thanosruler", "fast", c.props)
			switch {
			case c.want == "" && err != nil:
				t.Errorf("err = %v, want it built", err)
			case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
				t.Errorf("err = %v, want one mentioning %q", err, c.want)
			}
		})
	}
}
