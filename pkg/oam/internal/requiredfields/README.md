# Required Fields

Package `requiredfields` (internal to `pkg/oam`) refuses a field the API requires
that a document left out, where the upstream Go type would hide the omission. It
also holds the required list of a Cilium policy rule, which the Cilium policy
kinds and the `cilium-networkpolicy` trait both read.

An upstream API type writes some of its fields whether or not they were authored:
a struct that is no pointer, a list or a scalar without `omitempty`. A document
that leaves such a field out decodes cleanly and is emitted with the type's empty
value in its place (`operator: ""`, `secret: null`, `priority: 0`). Where the API
requires the field, the object no longer shows the omission: the API server
refuses the empty value at apply, or accepts it with a meaning nobody wrote. The
decoded value cannot tell an authored empty value from none, so the check reads
what was authored.

- `Refuse(authored, required)` walks `authored`, a property tree of string-keyed
  maps, lists and scalars in which a field authored as null is absent, along each
  path of `required`, and returns `<path>: required (<what the field is>)` for
  the first field left out where its parent is authored. A path is a json path
  with `[]` for a list element (`ingress[].authentication.mode`) and `{}` for
  every value of a map (`tablespaceStorage{}.kind`), the steps applied left to
  right where a field has several (`proxyConnectHeader{}[].key`, every element
  of every list the map holds). The error names a list element by its index
  (`ingress[0].authentication.mode`) and a map value by its key
  (`proxyConnectHeader[Accept][0].key`), the key quoted where it holds a dot.
  A map key is any text the author wrote, and can be a URL with a password, so
  it is written only where `Readable` holds (ASCII letters, digits, `.`, `-` and
  `_`); any other key is named `[a key that could not be read]` and never quoted
  (`proxyConnectHeader[a key that could not be read][0].key`,
  go-kure/launcher#1878). The refusal still says where the field is left out. A struct
  field is written as the author spelled it, or as its own name where that spelling is
  not Readable (the Kelvin sign folds to `k`).
  Under a parent the author left out nothing is required. A struct field's key
  matches case-insensitively, as the decode's does; a map's keys are entries,
  descended as written. Where a document writes one field in two spellings
  (`fromEndpoints` and `FromEndpoints`) the decode keeps one or merges both, so
  each spelling is held to the list and the error names the one that leaves the
  field out. A last field authored null in one spelling and set in another is
  left out by the null one, which the decode may take last and so write the field
  empty; a caller that drops null keys keeps such a key, as null. Paths are read in sorted order, the spellings of a field in theirs,
  a list in its own and a map's keys in theirs, so the field reported is the
  same on every build. Of an object's keys, only the spellings of the field asked
  for are put in order.
- `LabelSelector(at)` is the required list of one label selector under `at`:
  the `key` and `operator` of each match expression. The Kubernetes type and
  Cilium's copy of it declare the two fields alike, so the kinds of both read
  this one list, with one wording.
- `CiliumRule(at)` is the required list of one Cilium policy rule under `at`
  (`spec`, `specs[]`, or `""` for paths from the rule itself): every field the
  CiliumNetworkPolicy and CiliumClusterwideNetworkPolicy CRDs require inside a
  rule that the rule type writes unauthored, and one optional one it writes with
  a value the API refuses (the `kind` of a listener's Envoy configuration, as the
  empty string).
- `CiliumTraitFields()` names the rule fields the `cilium-networkpolicy` trait
  publishes (`endpointSelector`, `ingress`, `egress`), and `CiliumTraitRule()` is
  `CiliumRule("")` cut to the paths under them.

The lists are not hand-kept against the API: tests beside the component kinds
derive them from the CRDs the linked Cilium module ships and from the rule type,
and fail when a CRD requires a field a list lacks
(`TestCiliumNetworkPolicy_RequiredMatchCRD`,
`TestCiliumClusterwideNetworkPolicy_RequiredMatchCRD`,
`TestCiliumNetworkPolicyTrait_RequiredMatchCRD`).

`UnreadableValue` (`[a value that could not be shown]`) is what a refusal elsewhere writes in place of a
value it does not pass on: an enum refusal of the schema validator and a Garage kind's validation message
(go-kure/launcher#1958).

The other kinds' required lists stay with the kinds, in
`pkg/oam/builtin/components`; they read `Refuse` through that package's own
wrapper.
