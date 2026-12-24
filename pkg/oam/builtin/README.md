# OAM Built-in Rendering Schemas

[![Go Reference](https://pkg.go.dev/badge/github.com/go-kure/launcher/pkg/oam/builtin.svg)](https://pkg.go.dev/github.com/go-kure/launcher/pkg/oam/builtin)

Package `builtin` holds the rendering-schema types shared by the built-in capability
handlers (e.g. `CertificateRendering`, `ExposeRendering`, `ExternalSecretRendering`,
`NetworkPolicyRendering`, `ConfigmapRendering`, `SecretRendering`, `TopologySpreadRendering`, `MetadataRendering`,
`VolSyncRendering`) and the `DecodeStrict[T]` helper used by handlers to decode capability
properties.

`DecodeStrict` decodes through yaml.v3, which keys on yaml tags and otherwise on the lowercased
Go field name, so it suits launcher's own schema types only. An external API type that carries
json tags only (Flux, Cilium) is decoded with `DecodeStrictJSON[T](props, owned...)` instead:
the launcher-owned keys named in `owned` (matched case-insensitively, as `encoding/json` matches
fields) are split off and returned to the caller, and the rest is JSON-decoded into `T` with
`DisallowUnknownFields`, so a misspelt key at any depth or a wrongly typed value is an error
rather than a dropped field; a number in an interface-typed field stays an exact `json.Number`.
`encoding/json` also matches field names ignoring case, so a map that writes one field in two
spellings (`suspend` and `Suspend`) would keep one value and drop the other without a message.
After a decode that succeeded, `DecodeStrictJSON` therefore refuses such a pair, at any depth, with
a `*FoldedFieldError` whose text is `<later key>: sets the same field as <earlier key> (field names
match case-insensitively, so one value would be dropped)`. Keys compare in byte order, at the
first byte where they differ. An upper-case ASCII letter sorts before its lower-case letter, and a
non-ASCII character sorts after every ASCII character. So in `Suspend` and `suspend` the later key
is `suspend`, and with the Kelvin sign (U+212A) in place of `k` the Kelvin spelling is the later
key. A field tagged `case:strict` is filled only by a key spelled exactly as its name, so the
walk pairs no other spelling with it. The v1 decoder (`GOEXPERIMENT=nojsonv2`) ignores that option.
The walk reads the declared field a key reaches, so it
does not look inside a type that decodes itself, an `any` or a `json.RawMessage`, and does not
treat the keys of a free-key map as field names. A null never forms a pair: it is absent, as in the
null contract. Two keys that name two different declared fields (`Foo` and `foo`) are no pair. A caller
that wraps the error keeps it findable with `errors.As`. `FoldedDuplicateFieldPath[T](props, owned...)`
is the same walk without the decode, and `SameFieldError(later, earlier)` builds the error for a caller that
finds a pair itself. `FoldedDuplicateFieldPathIn[T](props, shapes, owned...)` is that walk, but it also
looks inside a value of a type named in `shapes` (see `UnknownJSONFieldPathIn` below), as its shape;
`DecodeStrictJSON` does not run it, so a caller that emits the authored properties, and not the
decoded value, runs it itself (the raw-object check does, go-kure/launcher#1975).
The decoder's text quotes what it could not read, and the properties are the author's, so
`DecodeStrictJSON` rewrites what does (go-kure/launcher#1878). A string of the properties is
Readable when it is made of ASCII letters, digits, `.`, `-` and `_` only; a URL with a password,
a token with a space and a percent-encoded name are not.
- A type that decodes itself can return an error holding the whole value it was given (the
  string-or-list type of the VictoriaMetrics operator does); `encoding/json` prints it. The value
  becomes its JSON kind (`json: cannot unmarshal object into Go struct field VMAuthSpec.url_prefix of
  type ...`). The field path `encoding/json` writes holds a map's key, so it is kept up to the first
  segment that is no name the type declares or a list index, and that segment is
  `[a key that could not be read]`. Where `encoding/json` gave no field, which it does not for an
  error a type returns itself, the field is found by decoding each value that type reads on its
  own. If a type wrapped the error into text of its own, the typed error is returned instead of the
  wrapper, and it stays findable with `errors.As`.
- Any other text that holds a string of the properties that is not Readable, as it is, quoted or
  JSON-encoded (a duration or a Kubernetes quantity written as a URL), is replaced by the field and
  the Go type of the first value a type that decodes itself refuses: `json: cannot unmarshal value
  into Go struct field KustomizationSpec.interval of type v1.Duration`. A text with no such string
  stays as the decoder wrote it, so a plain wrong duration still says `unknown unit "x"`. The
  strings and the field are read from the JSON text the decoder read, so a member a value holds
  twice is seen, and a string of fewer than four characters is not taken to be quoted, since a
  decoder's own text holds `:` and `/` anyway.
- A date and time that a Kubernetes time type does not read is refused with the path of its field
  and the form to write: RFC 3339, as in `2030-01-01T00:00:00Z`. A date with no time is one such.
- An unknown key is quoted only where it is Readable, and is `[a key that could not be read]`
  otherwise. `UnknownJSONFieldPath` writes keys the same way, so a caller that prints its path prints
  no key either, and so do the refusals of a key given twice and of two spellings of one field where
  the path runs through a map entry. A Readable key that holds a dot is written in quoted brackets,
  so its dot is not read as a boundary: the top-level key `a.b` is `["a.b"]`, and the key `b` under
  `a` is `a.b` (go-kure/launcher#1974). An empty key is a step like any other, written as empty text
  between dots: the key `b` below an empty top-level key is `.b` and the key `a.b` below it is
  `.["a.b"]`, never the path of the same key at the top (go-kure/launcher#1984). `AppendPathKey(path,
  key)` is that one rule, for a caller that writes a path of its own: it adds the step for `key` to
  `path`, reads an empty `path` as the root, and writes no key that is not Readable.
  `AppendPathStep(path, root, key)` is the same for a walk that can be below an empty key, where
  `path` is empty and is not the root. A path that starts with `["` starts with such a key, and a
  caller that writes a name before it adds no dot.

A panic of the decoder is returned as it was. A decoder error that quotes a string of the
properties that is Readable (a token written as a duration) is not rewritten: a Readable string is
no credential this package can tell from a word.
A quantity field outside the signed 64-bit range is refused with
`<path>: quantity is outside the signed 64-bit range` (go-kure/launcher#1958). The upstream parser caps
one with a binary suffix at 9223372036854775807 either side of zero without a message (`16Ei`, and
`-8Ei`, which loses one), and keeps a larger one with any other suffix (`10E`). A decimal exponent
beyond 1000 is refused with `quantity has a decimal exponent beyond 1000`: the parser keeps only the
low 32 bits of one, so `1e4294967296` is read as 1. More than 1000 digits after the decimal point are
refused with `quantity has more than 1000 digits after the decimal point`: the parser rounds them with
a 32-bit shift. These quantities are refused before the decode, which stalls rounding a very small one
(go-kure/launcher#1967), so one is reported ahead of an unknown key or a wrong type.
`ParseQuantity` is the same rule for a quantity a handler parses itself, and `CheckQuantityText` is
its text part alone (exponent and fraction), for a comparison with a policy maximum, which leaves the
value's size to the comparison. A quantity inside a type that decodes itself is not looked at.

`DecodeStrictJSON` also refuses a key given twice in one JSON object, at any depth, with
`<path> is given more than once in the same object; give each key once`. A map cannot hold a key
twice, but a value that serializes itself, such as a `json.RawMessage`, can. The decoder merges the
occurrences of an object member and keeps the last scalar, so one value would be dropped without a
message. The refusal comes after the decode and before the pair walk.
It decodes only: no defaulting, no semantic checks. A panic inside the decode comes back as
an error naming `T` and the panic's value, so an external type whose own `UnmarshalJSON` does
not expect a value an author can write fails the build instead of crashing it (Cilium's ICMP
field does this when `type` is left out); a launcher type that decodes itself (the helm rule's
`source.ref`) is covered the same way. It shares one limitation with
`encoding/json`: unknown keys nested inside a type that has its own `UnmarshalJSON` are still
dropped. A caller that knows what such a type reads its value into closes that for the type:
`UnknownJSONFieldPathIn[T](props, shapes, owned...)` walks a value of a type named in `shapes`
as its shape (a plain type with the keys the type keeps) and returns the path of a key the
shape does not declare, an empty key as `""`. `UnknownCiliumKeyPath[T](props)` is that walk with the shapes of the
types under a Cilium policy rule that decode themselves (the endpoint selector, an ICMP field
and a rule label), so a misspelt `matchLabels` is refused at every selector position instead
of building as the selector that matches every endpoint; tests hold each shape to its type
and fail when a Cilium bump adds such a type. Its unknown-key error is `encoding/json`'s, which names the key without where it sits;
`UnknownJSONFieldPath[T](props, owned...)` returns the path of the first such key from the
property root (`sourceRef.tag`, `patches[0].target.kinds`, `sourceRef["metadata.name"]` for a key `metadata.name` under `sourceRef`), or `""` when it finds none, for a
caller whose type declares the same key in several places (go-kure/launcher#784; used by
`fluxcd-kustomization`). The walk descends into the field the decoder fills. A key that
matches no field name exactly lands on the first field whose name equals it ignoring case,
in the order of the `encoding/json` the package is built with (shallowest first with the
jsonv2-backed decoder, the default on the Go version go.mod names, and index order with the v1 decoder). A name keeps its shallowest field, a tagged one before
an untagged one at one depth, and no field when that leaves two. `UnreachableJSONFields(type, owned...)` lists the spec keys an author cannot use that
way (tagged `json:"-"`, refused by `encoding/json` itself such as an ambiguously promoted key,
shadowed by an owned key, or behind an unexported embedded pointer the decoder cannot set),
including embedded ones; each key is probed against `encoding/json`, so the list agrees with
the decoder. A field whose key works but lands on another field (one a shallower field
dominates, or one dropped as ambiguous whose key folds onto a field equal ignoring case) is
reported by its Go field path, e.g. `Inner.Value`; such a field is checked by filling it alone
and confirming `encoding/json` encodes it, and one the check cannot prove reachable is reported
too, as is every such field of a type with its own (or a promoted) `MarshalJSON`, `MarshalText`,
`UnmarshalJSON` or `UnmarshalText`, or the `AppendText`, `MarshalJSONTo` or `UnmarshalJSONFrom`
that the jsonv2-backed `encoding/json` (`GOEXPERIMENT=jsonv2`) also calls. A handler that
decodes an external spec type asserts that list is empty, against an explicit exclusion list, so
an upstream field added under a name launcher already owns fails the test instead of silently
becoming unreachable. The `cilium-networkpolicy` trait decodes its raw rules this way and then
runs `UnknownCiliumKeyPath` on them.

A field or enum value that a module bump adds upstream, and that launcher does not publish yet,
is listed as excluded with the reason `added in <module> <version>, not offered yet`, and the
kind refuses it (`<path>: not offered yet: added in <module> <version>`), so a bump adds no
behaviour; publishing one is go-kure/launcher#2044.

`VolSyncRendering` carries the platform-supplied storage-class defaults (`storageClassName` and
`volumeSnapshotClassName`) that a ClusterProfile capability can inject; both are overridable by
the matching inline trait property and strict-decoded, so an operator typo in the rendering fails
at profile-load. A claim's own StorageClass is no capability: it comes from the profile's
`classes`.

`ExposeRendering` additionally carries `certManagerClusterIssuer` (platform-managed TLS on
the ingress path), `allowedHostnameWildcard` (hostname constraint for both paths), the
ingress-only `sslRedirect` / `forceSslRedirect` platform defaults (author-overridable via the
matching inline expose properties), the ingress-only external-auth facts `authURL` /
`authSigninURL` / `authResponseHeaders` (consumed when an expose trait authors `allowedGroups`;
`authSigninURL` is override-able inline), and `networkPolicy` (the platform-reserved
`trafficSources` object also declared on `ingress`/`httproute`; kept untyped here since its shape
is validated later, on the merged trait properties, by `parseTrafficSources` in
`pkg/oam/builtin/traits`, not by `ExposeRendering` itself).

`ContractVersion` (`v1alpha1`) is the contract version every built-in handler and lowering
rule declares in its `oam.ContractMetadata` (go-kure/launcher#789). The family is the type
name the built-in is registered under, so the version alone is shared; a built-in rule's
identity reads `component/webservice@v1alpha1`. See Contract metadata in
[`pkg/oam`](https://pkg.go.dev/github.com/go-kure/launcher/pkg/oam) for the scheme.

These are internal schema types used by [`builtin/components`](components) and
[`builtin/traits`](traits); they are not a user-facing API. The sibling
[`builtin/policies`](policies) package holds the built-in application policy handlers
(`dependency`, `placement`); it declares its property
schemas directly and uses none of these rendering types. See
[pkg.go.dev](https://pkg.go.dev/github.com/go-kure/launcher/pkg/oam/builtin) for the
full exported surface. Full reference deferred (see go-kure/launcher#145 PR-B). The
package comment in `doc.go` gives the one-paragraph summary that page opens with.
