package components_test

import (
	"fmt"
	"slices"
)

// The model of the probe reader of portName that the alertmanager and
// prometheus matrices share (go-kure/launcher#2044). prometheus-operator
// v0.96.0 writes httpGet probes that name the web port by portName on the
// container, unless listenLocal is set. The kubelet resolves that name among
// the ports of the probed container only, by name alone, whatever the
// protocol, and the first port of the name is the one probed.

// pnWebPatch is a patch of the web port the matrices try, as the ports of the
// container patch, where web is the name portName gives the web port and number
// its number.
type pnWebPatch struct {
	name  string
	ports func(web string, number int) []trPort
}

var pnWebPatches = []pnWebPatch{
	{"no port patch", nil},
	{"web renamed", func(_ string, n int) []trPort { return []trPort{{"ui", n, false}} }},
	{"web renamed to web", func(_ string, n int) []trPort { return []trPort{{"web", n, false}} }},
	{"web UDP keeping its name", func(web string, n int) []trPort { return []trPort{{web, n, true}} }},
	{"web renamed, its name added at 9000", func(web string, n int) []trPort { return []trPort{{"ui", n, false}, {web, 9000, false}} }},
	{"its name added at 9000", func(web string, _ int) []trPort { return []trPort{{web, 9000, false}} }},
}

// pnProbe is a patch of the operator's probes the matrices try: none, or one
// that sets a handler (which replaces the operator's whole) naming portName or
// another port by name, on every probe the operator writes or on the readiness
// probe only.
type pnProbe struct {
	name, kind, names string
	readinessOnly     bool
}

var pnProbes = []pnProbe{
	{"no probe", "", "", false},
	{"httpGet naming another name", "httpGet", "other", false},
	{"httpGet naming portName", "httpGet", "portName", false},
	{"tcpSocket naming portName", "tcpSocket", "portName", false},
	{"readiness httpGet naming another name", "httpGet", "other", true},
}

// patches reports whether the patch sets the probe the operator writes under
// the name which (startup, liveness, readiness).
func (p pnProbe) patches(which string) bool {
	return p.kind != "" && (!p.readinessOnly || which == "readiness")
}

// into sets the patch's probes on a container patch, one for each probe name
// the operator writes on the container.
func (p pnProbe) into(container map[string]any, web string, operators []string) {
	for _, which := range operators {
		if !p.patches(which) {
			continue
		}
		port := "other"
		if p.names == "portName" {
			port = web
		}
		handler := map[string]any{"port": port}
		if p.kind == "httpGet" {
			handler["path"] = "/-/ready"
		}
		container[which+"Probe"] = map[string]any{p.kind: handler}
	}
}

// refusals is what the model says is wrong with the probes the operator
// writes on a container whose ports are ports, once the patch is merged: a
// probe of the operator's, or one the patch writes that names portName, needs a
// port of that name in the container, and the operator's own httpGet needs it
// at the web port, webNumber. A patch's probe that names another port is the
// author's and judged by nothing here, and neither is a handler of the patch's
// that names portName, httpGet or tcpSocket, where it finds the port at another
// number: the kubelet reaches the port the author named.
func (p pnProbe) refusals(ports []trPort, web string, webNumber int, operators []string) []string {
	var out []string
	first := slices.IndexFunc(ports, func(q trPort) bool { return q.name == web })
	for _, which := range operators {
		kind, names := "", true
		if p.patches(which) {
			kind, names = p.kind, p.names == "portName"
		}
		switch {
		case !names:
		case first < 0:
			out = append(out, fmt.Sprintf("the %s probe names %q, which no port of the container has", which, web))
		case kind == "" && ports[first].number != webNumber:
			out = append(out, fmt.Sprintf("the operator's %s probe names %q, which is at %d", which, web, ports[first].number))
		}
	}
	return out
}

// pnServicePort is a port of the governing Service the operator creates unless
// serviceName is set, as the model reads it: the name of its target port, the
// protocol of the Service port (TCP unless udp) and the number the operator
// gives that target.
type pnServicePort struct {
	name   string
	udp    bool
	number int
}

// pnPorts is a patch of the ports of a container the matrices try, as the
// patch lists them, where web is the name portName gives the web port.
type pnPorts struct {
	name  string
	ports func(web string) []trPort
}

// pnServiceRefusals is what the model says is wrong with the Service's ports
// over the pod, which is the ports of its containers in order: the endpoint
// controller resolves a target port name to the first port of that name and of
// the Service port's protocol, and a name that resolves to no port, or to a
// number other than the operator's, leaves the Service without that endpoint
// port or on the wrong one.
func pnServiceRefusals(pod []trPort, ports []pnServicePort) []string {
	var out []string
	for _, sp := range ports {
		i := slices.IndexFunc(pod, func(q trPort) bool { return q.name == sp.name && q.udp == sp.udp })
		switch {
		case i < 0:
			out = append(out, fmt.Sprintf("the Service's %s port %q resolves to no port", pnProtocol(sp.udp), sp.name))
		case pod[i].number != sp.number:
			out = append(out, fmt.Sprintf("the Service's %s port %q resolves to %d, not %d", pnProtocol(sp.udp), sp.name, pod[i].number, sp.number))
		}
	}
	return out
}

func pnProtocol(udp bool) string {
	if udp {
		return "UDP"
	}
	return "TCP"
}

// pnDuplicateNames is the API's rule that the ports of a container name no two
// alike.
func pnDuplicateNames(container string, ports []trPort) []string {
	var out []string
	seen := map[string]bool{}
	for _, p := range ports {
		if seen[p.name] {
			out = append(out, fmt.Sprintf("%s has two ports named %q", container, p.name))
		}
		seen[p.name] = true
	}
	return out
}
