# routeclaim

Says which addresses an Ingress or an HTTPRoute takes, so that the route configs of the
`ingress` and `httproute` traits and of the `ingress` and `httproute` components say it alike.
`oam.Transformer.Transform` compares the claims and refuses an address that two route objects
take (see [the traits README](../../builtin/traits/README.md#one-address-one-route)).

- `Ingress` reads the `ingressClassName`, the rule hosts and each path with its type. An omitted
  path reads as `/`, and the `defaultBackend` of an Ingress with no rule as the prefix `/` of
  every host name.
- `HTTPRoute` reads each parent reference, the default Gateways where `useDefaultGateways` asks
  for them, each host name and each match: path, method, headers and query parameters. Of two
  header entries whose names differ in case alone, the first counts. Each claim carries its path
  beside the text that names the match, as an Ingress's does.
- `Annotate` reads an Ingress's claims as the annotations on it say: a canary has none, one
  with no `ingressClassName` takes the class of `kubernetes.io/ingress.class`, and one with an
  `auth-url` or `auth-type` annotation of ingress-nginx asks for a sign-in (`auth-tls-secret`
  applies to the whole host name, so it leaves no path of it open and is not one). It leaves the
  claims of an HTTPRoute as they are.
- `IsCanary` says whether annotations mark an Ingress canary, for `Annotate` and for the
  certificate the `ingress` trait manages. The two annotations it and `Annotate` read by name
  are [`ingressnginx`](../ingressnginx/README.md)'s, which reads them on an Ingress that launcher
  did not build.

A `/` at the end of a path prefix is dropped, as both APIs read it.
