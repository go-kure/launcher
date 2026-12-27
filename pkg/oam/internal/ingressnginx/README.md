# ingressnginx

Says how ingress-nginx reads the paths of a host name on which one Ingress rewrites what a path
captured: every path of that host name is then a pattern, matched from the start of the request
without regard to case, the longest first. `expose` `stripPath` needs that rewrite (see
[the traits README](../../builtin/traits/README.md#the-expose-trait)).

- `Patterns.Write` writes one path so that it takes the requests it took as a plain path, case
  aside: a `Prefix` path `/x` as `/x(/|$)(.*)`, an `Exact` one as `/x(?:$)(?:$)`, one character
  longer so that it is tried first. `/` stays unless it is `Exact`. It refuses an
  `ImplementationSpecific` path other than `/` or `""`, and two paths that are spelled differently,
  are equal once lower-cased and would take each other's requests.
- `Patterns.WriteBy` is `Write` with a value for who wrote the path. That last refusal is a
  `*Collision`, whose `By` is the value given with the path already written (nil after a plain
  `Write`), so a caller can name both sides.
- `CheckAnnotations` refuses a `rewrite-target` or `use-regex` annotation written by hand (other
  than a copy of the platform's own), and `affinity: cookie` without `session-cookie-path`.
- `CheckClassless` refuses, for an Ingress with no `ingressClassName`, every path but a `Prefix` of
  `/` characters alone and an `ImplementationSpecific` `/` or `""`.
- `RewriteTargetAnnotation` and `StripRewriteTarget` are what a stripping route writes.
- `IsCanary` says that an Ingress is a canary, which claims no address.
