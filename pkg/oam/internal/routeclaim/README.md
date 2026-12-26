# routeclaim

Says which addresses an Ingress or an HTTPRoute takes, so that the route configs of the
`ingress` and `httproute` traits and of the `ingress` and `httproute` components say it alike.
`oam.Transformer.Transform` compares the claims and refuses an address that two route objects
take (see [the traits README](../../builtin/traits/README.md#one-address-one-route)).

- `Ingress` reads the `ingressClassName`, the rule hosts and each path with its type. An Ingress
  annotated `nginx.ingress.kubernetes.io/canary: "true"` has no claim (`IsCanary`).
- `HTTPRoute` reads each parent reference, host name and match: path, method, headers and query
  parameters.

A `/` at the end of a path prefix is dropped, as both APIs read it.
