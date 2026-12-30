// Package netpol contains shared types for automatic NetworkPolicy synthesis.
// It lives outside the oam package so that both pkg/oam (the synthesis stage)
// and pkg/oam/builtin/traits (the routing configs that expose the collected
// sources) can import it without creating an import cycle.
package netpol

import (
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

// CiliumEntityIngress is Cilium's reserved entity `ingress`, the identity of the
// traffic of Cilium's own Gateways and Ingresses. It is the one entity a traffic
// source may name.
const CiliumEntityIngress = "ingress"

// TrafficSource represents one allowed ingress traffic source for the generated
// inbound policies. It names either a Namespace, with PodSelector narrowing to
// specific pods within it (matchLabels only; nil = all pods), or a CiliumEntity,
// which no NetworkPolicy can name: the allowance for it is a CiliumNetworkPolicy.
type TrafficSource struct {
	Namespace   string
	PodSelector *metav1.LabelSelector // nil = all pods; matchLabels only
	// CiliumEntity is "" or CiliumEntityIngress; Namespace and PodSelector are
	// empty beside it.
	CiliumEntity string
}

// EgressPeer represents one allowed egress destination for an auto-generated
// per-component egress NetworkPolicy. It is a downstream-supplied, non-authorable
// synthesis input surfaced from the downstream runtime's dependency graph — OAM authors cannot
// set it. Namespace is required; PodSelector narrows to specific pods within
// that namespace (matchLabels only); Ports are the destination ports (TCP).
//
// Fail-fast (aligned with the endpoint-ingress family): a peer that carries Ports but a nil,
// empty-matchLabels, or expression-bearing PodSelector is a producer bug and is rejected with a
// build error — it would otherwise emit a namespace-wide egress allow (to.PodSelector nil/empty =
// all pods). A peer with no Ports is the documented escape hatch: it is silently skipped by
// synthesis (the destination stays authored), so a ported-but-selector-less peer never slips
// through as "all pods".
//
// AllPorts is the explicit, platform-supplied all-ports form: the peer is every TCP port of the
// pods PodSelector matches, emitted as one port entry with protocol TCP and no port. It is never
// the meaning of an empty Ports, which stays the skip above. It excludes a non-empty Ports, and it
// needs the same matchLabels selector as a ported peer; a peer that breaks either is a build error.
type EgressPeer struct {
	Namespace   string
	PodSelector *metav1.LabelSelector // required matchLabels when Ports or AllPorts set (else the peer is skipped)
	Ports       []intstr.IntOrString
	AllPorts    bool // every TCP port of the selected pods; exclusive with Ports
}

// BackendTarget is one expose/routing backendRef that routes to a **separate** in-cluster
// backend Service — not the exposing component's own. Ingress synthesis uses it to retarget the
// synthesized allow onto the pods that actually receive the traffic. ServiceName is the referenced
// Kubernetes Service; Ports are the referenced backend ports.
//
// PodSelector is the authored backend pod selector (matchLabels only), used only when the backend
// Service does NOT resolve to a sibling in-bundle component: the selector is not inferable from the
// Service name, so an external bare Service carrying an explicit selector is synthesized onto those
// pods, while a nil selector leaves the backend authored. When the Service resolves to a sibling
// component (go-kure/launcher#227), the component-label targeting takes precedence and PodSelector is ignored.
type BackendTarget struct {
	ServiceName string
	Ports       []intstr.IntOrString
	PodSelector *metav1.LabelSelector // authored backendSelector (matchLabels only); nil = leave authored
}

// Endpoint is a component's declared in-cluster data-plane endpoint (e.g. an operator-managed
// database's instance pods). Namespace is deliberately absent — the platform caller knows the
// target's namespace, and the synthesized NetworkPolicy is emitted in the component's namespace.
// PodSelector is required (matchLabels only); Ports is required and non-empty, unless AllPorts is
// set.
//
// AllPorts is the explicit, platform-supplied all-ports form: the endpoint is every TCP port of
// the pods PodSelector matches, emitted as one port entry with protocol TCP and no port. It
// excludes a non-empty Ports and a Protocol other than empty or TCP. It reaches synthesis only
// through an IngressPeer: an EndpointProvider never returns it, and the chart `endpoints`
// property cannot author it. An all-ports endpoint with a malformed selector emits nothing.
//
// Name tells two endpoints of one component apart. It is empty or a valid IANA service
// name (at most 15 characters, [a-z0-9-], at least one letter), the rule a container port
// name obeys, and a non-empty Name is unique within one component's endpoint list. An
// endpoint derived from a container port carries that port's name; an unnamed port gives
// an empty Name, and such endpoints are told apart by Ports and Protocol.
//
// Protocol is the transport of every port in Ports: empty (meaning TCP), TCP, UDP or SCTP.
// NetworkPolicy synthesis emits TCP only; an IngressPeer whose endpoint is UDP or SCTP is
// skipped, never emitted as TCP. Neither field takes part in the grouping of synthesized
// policies, so their names do not depend on them.
type Endpoint struct {
	Name        string                // optional; empty or a valid IANA service name
	PodSelector *metav1.LabelSelector // required; matchLabels only
	Ports       []intstr.IntOrString  // required, non-empty, unless AllPorts
	Protocol    corev1.Protocol       // empty means TCP; TCP, UDP or SCTP
	AllPorts    bool                  // every TCP port of the selected pods; platform-supplied only
}

// IngressPeer is a target-side allow: who may reach one of a component's endpoints. It is a
// platform-supplied, non-authorable synthesis input (never from OAM YAML or a
// Cluster Profile); launcher only emits. All selectors are platform-supplied.
//
// Unlike TrafficSource (where a nil PodSelector means "all pods"), endpoint-ingress synthesis
// is fail-closed: each Source MUST carry a namespace and a non-empty matchLabels pod selector
// (matchLabels only) — a namespace-wide source is dropped, since it would let every pod in that
// namespace reach the endpoint on the endpoint ports.
type IngressPeer struct {
	Endpoint Endpoint        // NetworkPolicy podSelector + ports
	Sources  []TrafficSource // required matchLabels pod selector + namespace per source
}
