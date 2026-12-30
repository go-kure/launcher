# NetworkPolicy Synthesis Types

[![Go Reference](https://pkg.go.dev/badge/github.com/go-kure/launcher/pkg/oam/netpol.svg)](https://pkg.go.dev/github.com/go-kure/launcher/pkg/oam/netpol)

Package `netpol` contains shared types for automatic `NetworkPolicy` synthesis:

- `TrafficSource` — one allowed **inbound** source, collected from routing traits'
  platform-reserved `networkPolicy.trafficSources`. It lives outside `pkg/oam` so that
  both the synthesis stage (`pkg/oam`) and the routing trait configs that expose the
  collected sources (`pkg/oam/builtin/traits`) can import it without an import cycle.
  A source names a `Namespace`, with an optional `PodSelector`, or a `CiliumEntity`
  (`CiliumEntityIngress`, the only one). An entity becomes a CiliumNetworkPolicy,
  `{comp}-allow-ingress-entity`, never a `NetworkPolicy` peer.
- `EgressPeer` — one allowed **egress** destination (namespace selector + pod selector +
  ports). Unlike `TrafficSource`, it is a downstream-supplied, non-authorable synthesis input
  carried on `TransformContext.EgressPeers` (never set from OAM YAML or the Cluster Profile);
  it has no trait-side producer. **Fail-fast contract** (aligned with the endpoint-ingress
  family): a peer with ports but a nil, empty-matchLabels, or expression-bearing pod selector is
  a producer bug and is rejected with a build error — it would otherwise emit a namespace-wide
  egress allow (`to.PodSelector` nil = all pods). A peer with **no ports** is the documented
  escape hatch and is silently skipped (destination stays authored). `AllPorts` is the explicit
  **all-ports form**: every TCP port of the selected pods, emitted as one port entry
  `{protocol: TCP}` with no port. An empty `Ports` never means it. It excludes a non-empty `Ports`
  and needs the same matchLabels selector; a peer that breaks either fails the build.
- `BackendTarget` — one routing `backendRef` that targets a **separate** in-cluster backend
  Service (not the exposing component's own): a Service name + ports + an optional `PodSelector`.
  When the Service name resolves to a sibling component — **cluster-wide**, across leaf bundles in
  the same namespace — ingress synthesis retargets the `{comp}-allow-ingress-traffic` allow onto that
  component's pods in the component's own bundle (go-kure/launcher#227, go-kure/launcher#242) and the `PodSelector` is
  ignored. When it does **not** resolve (a bare external Service), the selector is not inferable
  from the name: an explicit matchLabels `PodSelector` (the authored `backendSelector`) synthesizes
  a `{service}-allow-ingress-traffic` allow onto those pods, while a nil selector leaves the backend
  authored.
- `Endpoint` — a component's declared in-cluster data-plane endpoint: a pod selector
  (matchLabels only) + ports. Namespace is deliberately absent (the caller knows the target's
  namespace). Declared by a component handler via the optional `oam.EndpointProvider`.
  `Name` (optional) tells two endpoints of one component apart: empty or a valid IANA service
  name, unique within the component when non-empty. `Protocol` is the transport of every port:
  empty (TCP), `TCP`, `UDP` or `SCTP`. Synthesis emits TCP only, so an `IngressPeer` whose endpoint
  is UDP or SCTP is skipped, and neither field changes a synthesized policy's name.
- `IngressPeer` — one **target-side** allow (an `Endpoint` + the `Sources` allowed to reach
  it), carried on `TransformContext.IngressPeers`; platform-supplied and non-authorable.
  **Fail-closed contract:** unlike `TrafficSource` (where a nil pod selector means "all pods"),
  each `IngressPeer.Source` MUST carry a namespace and a non-empty matchLabels pod selector —
  a namespace-wide source is dropped. Both endpoint and source selectors are matchLabels-only.
  An `IngressPeer`'s endpoint may set `Endpoint.AllPorts`, the all-ports form: every TCP port of
  the endpoint's pods, emitted as one port entry `{protocol: TCP}` with no port. It excludes
  `Ports` and any protocol but TCP, and it is platform-supplied only: an `EndpointProvider` that
  returns it is refused, and the chart `endpoints` property cannot write it. An all-ports endpoint
  with a nil, empty or expression-bearing selector emits nothing.

Internal support type, not a user-facing API. See
[pkg.go.dev](https://pkg.go.dev/github.com/go-kure/launcher/pkg/oam/netpol).
