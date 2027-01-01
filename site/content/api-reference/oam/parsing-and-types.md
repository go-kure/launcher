---
title: "Parsing and type identity"
weight: 4
---

The implementation, history and tests of each section below are on the
[contributor page](../../contributing/oam-reference/parsing-and-types.md).

## Parsing

| Function | Purpose |
|----------|---------|
| `Parse` / `ParseMulti` / `MustParse` | Parse one / many Application documents. |
| `ParseClusterProfile` | Parse a `ClusterProfile`. `spec.kubernetesVersion`, when set, must be `1.N`, `v1.N` or `v1.N.P`; see `ValidateAuthoredPropertiesForTarget`. A chart a build renders is rendered for it, patch level included (`ClusterProfileSpec.TargetPatch`). `spec.featureGates` (gate name to bool) overrides a gate's state; a name the gate table lacks is refused, and the map needs `spec.kubernetesVersion`; see `ValidateAuthoredPropertiesForTargetWithGates`. An IngressClass class may name its `controller`: only `ingress-nginx`, any other value is refused, and a class with `auth` must name it. |
| `ParseWithExtraTraitTypes` | Parse allowing additional (custom) Trait Kinds. |
| `ParseWithExtraTypes` | Parse allowing custom Trait Kinds **and** a `LowerableTypes` set — the Component Kinds, Trait Kinds and Policy Kinds claimed by a transformer's registered lowering rules, the Policy Kinds it has a handler for, and the Component Kinds it was given with `RegisterAuthoredComponent`. |

`Parse`, `ParseWithExtraTraitTypes`, `ParseWithExtraTypes`, `ParseClusterProfile` and
`DecodeAuthored` read one document. A second one is refused with its line
(`ErrMoreThanOneDocument`). An empty or `null` document after a `---` passes, and text there that
does not parse is an error. `ParseMulti` reads a stream. A caller of `AuthoredDecoder` that wants
one document calls `End` after `Decode`.

A type error, an unknown field and a refused key from these readers give their line without the
caller knowing the YAML library: `errors.As` finds the error as `interface{ Line() int }`. Where
the type errors are of several lines, it is the first one. A type error that names no line, such as
one from a caller's own `UnmarshalYAML`, has no `Line`.

These functions read an unquoted date or time, such as `2026-01-01`, as its text, as a value and as
a map key. A map key that is a number or a boolean is its text as written, so `0x10` stays `0x10`.
Number and boolean values keep their type. A map key is written as plain or quoted text: a key that
is null, that is an alias, that has an anchor or that has a tag is refused, and so are two keys that
become one text, each with its line. A null key is refused because the decode can drop it with its
value: quote it to keep it as text, or remove the entry. An anchor or a tag on the merge key `<<`
itself is not refused. In a mapping that a `<<` merges, a quoted `"<<"` key is
refused, because the decode can drop it. A key that is a list or a map, in a mapping that has a
`<<` or that one merges, is refused too: the YAML library cannot merge it. An alias whose anchor is in an
earlier document of a stream is refused too: YAML gives an anchor one document. `ReadAuthored` takes
a node tree and checks neither: its caller refuses a list or map key beside a merge key before it
decodes. A caller that reads a document of its own uses `DecodeAuthored`,
`NewAuthoredDecoder` or `ReadAuthored`.

A `!!binary` value that is not UTF-8 text is refused by these readers, `ReadAuthored` included,
with its path and line and without the value (go-kure/launcher#2131). A reader that decodes into a
typed value gives one written where another type belongs the type error of any value there. Give
bytes in base64 under a
`secret`'s `data` or a `configmap`'s `binaryData`; a `secret`'s `stringData` holds text. A
`!!binary` value that is UTF-8 text stays allowed. An `Application` built in Go is not checked.

Standalone parsing validates each trait's `type` against this package's own allowlist
of built-in Trait Kinds (the `security-context`, `topology-spread`, `force-replace`,
`disruption`, `monitoring` and `metadata` traits are included, matching `SecurityContextHandler`,
`TopologySpreadHandler`, `ForceReplaceHandler`, `DisruptionHandler`, `MonitoringHandler` and
`MetadataHandler`);
`ParseWithExtraTraitTypes` widens that allowlist with caller-supplied custom Trait Kinds.
`ParseWithExtraTypes` widens it further with `Transformer.LowerableTypes()`, so a
document authored in Kinds that only a lowering rule understands parses ahead of the
transform that will lower them away. The widening is additive and per position: an
empty `LowerableTypes` is exactly the strict behaviour, a name claimed for one position
never admits it at another, and decoding stays strict (`KnownFields(true)`), so a kind
carrying its own authored fields cannot be admitted.

A policy `type` is checked the same way. Standalone parsing accepts `dependency` and
`placement` (the built-in handlers) and `app-dependency`, `health-checks` and
`reconciliation`, Kinds that launcher has no handler for and that a
consumer's own handler answers; any other Policy Kind is refused, with the supported
Kinds listed. The last three stay accepted so that a document naming one reaches the
`no handler for Policy Kind` refusal at build, which for `health-checks` and
`reconciliation` says why, and not a parse error.
A Policy Kind of a consumer's own handler parses when the caller passes it as
`LowerableTypes.PolicyTypes`, or passes `Transformer.LowerableTypes()` of a transformer
that registered the handler with `RegisterPolicy`. The check after lowering reads the
registered handlers the same way. An authored identity (`name@version`) is checked as
the plain Policy Kind it resolves to. A `name@version` that no declaration resolves is refused,
unless the caller claimed that literal text (in `LowerableTypes.PolicyTypes`, or as the
name of a handler it registered): where no policy identity is declared, a literal name is
kept as written.

**Every namespace is a DNS-1123 label** (at most 63 characters, no dots), the rule the
apiserver applies. Parsing refuses any other `metadata.namespace`, and `Transform` refuses a `TransformContext.Namespace` (the kurel
`--namespace` override) or `TransformContext.FluxNamespace` that breaks it, before
lowering. The message names the value, e.g.
`namespace "team.prod" is not a valid DNS-1123 label (…)`.

**Component `type` is validated against this package's own allowlist, not against
the caller's handler registry.** The two are independent lists that happen to agree:
parsing rejects an unknown Component Kind before any handler is consulted, so
registering a `ComponentHandler` in `pkg/kurel` does *not* by itself make its Kind
name authorable — the name must also be added here. A Kind registered on one side only
is registered-but-unusable (every document naming it fails to parse) or
parseable-but-undispatchable, and in both cases a handler-level test suite stays green.
"Component type allowlist" below names every Kind on this list, one row each; the
components README's "Kind inventory" (`pkg/oam/builtin/components/README.md`) gives the
object and the details of each kind.
`ingress`, `httproute`, `networkpolicy`, `cilium-networkpolicy` and `certificate` are
also Trait Kinds: the two lists are separate, and a component of such a Kind is the
authored object, not the trait.
One other per-Kind
registry has the same shape and the same failure mode: `traitComponentRestrictions`
(which traits a Component Kind accepts; `scaler` is restricted to `webservice`, `worker`,
`deployment`, `statefulset` and `role-deployment`, the member Component Kind the two roles lower into
that no document authors, and `disruption` to the same five; `monitoring` to `webservice`, `worker`,
`role-deployment` and `service`, the member Component Kinds the first two lower into).

**A library caller's own Component Kind** does not go on that list. The caller registers
the handler with `Transformer.RegisterAuthoredComponent` in place of `RegisterComponent`,
and parses with `ParseWithExtraTypes` and that transformer's `LowerableTypes()`. A Kind
registered with `RegisterComponent` alone stays refused. The trait restrictions apply to
an authored Kind at parse: a `scaler` on it is refused.

**A `scaler` refuses authored `replicas`**. The
HorizontalPodAutoscaler owns the replica count, so the scaler builds the Deployment or
StatefulSet without `spec.replicas`, and `validateTrait` refuses a component that sets `replicas`
beside a `scaler`, naming the component and pointing to `minReplicas`/`maxReplicas` on the
scaler (`validateScalerReplicas`). An authored `null` is no value. The check runs on the
properties a lowering rule emits too: while the Component Kind is still lowerable
`validateTrait` defers it, and `validateSettled` runs it on the lowered component. The
omission and the migration of an already-deployed object are in the components README,
"Replicas under a `scaler`".

**Tiers are declared, never derived from a type**.
`ClassifyComponentWithDomain` returns the tier the component's `<domain>/tier` annotation
names, or the empty tier when it carries none; a `placement` policy replaces it. A
component in no tier is ordered after no tier (see [Pipeline](pipeline.md#pipeline)). A component a lowering
rule emits is read the same way, with one exception: a Flux source the rule orders a
component after is applied with the application bundle, so a tier on it, from an
annotation or a `placement` policy, is refused.

### Component type allowlist

The Component Kinds parsing accepts without a widening (`validComponentTypes`), in the order
`sort.Strings` gives them. A change that adds a Kind adds its row at its position.

| Type |
|---|
| `alertmanager` |
| `apiservice` |
| `artifactgenerator` |
| `backendtlspolicy` |
| `bucket` |
| `certificate` |
| `cilium-bgpadvertisement` |
| `cilium-bgpclusterconfig` |
| `cilium-bgpnodeconfigoverride` |
| `cilium-bgppeerconfig` |
| `cilium-cidrgroup` |
| `cilium-clusterwidenetworkpolicy` |
| `cilium-egressgatewaypolicy` |
| `cilium-loadbalancerippool` |
| `cilium-localredirectpolicy` |
| `cilium-networkpolicy` |
| `cilium-nodeconfig` |
| `clusterexternalsecret` |
| `clusterissuer` |
| `clusterrole` |
| `clusterrolebinding` |
| `clustersecretstore` |
| `cnpg-backup` |
| `cnpg-cluster` |
| `cnpg-clusterimagecatalog` |
| `cnpg-database` |
| `cnpg-databaserole` |
| `cnpg-imagecatalog` |
| `cnpg-objectstore` |
| `cnpg-pooler` |
| `cnpg-publication` |
| `cnpg-scheduledbackup` |
| `cnpg-subscription` |
| `configmap` |
| `crd` |
| `cronjob` |
| `csidriver` |
| `daemonset` |
| `deployment` |
| `endpointslice` |
| `externalsecret` |
| `fluxcd-alert` |
| `fluxcd-kustomization` |
| `fluxcd-provider` |
| `fluxcd-receiver` |
| `garage-bucket` |
| `garage-key` |
| `gateway` |
| `gatewayclass` |
| `gitrepository` |
| `grpcroute` |
| `helm` |
| `helmchart` |
| `helmrelease` |
| `helmrepository` |
| `helmtemplate` |
| `horizontalpodautoscaler` |
| `httproute` |
| `imagepolicy` |
| `imagerepository` |
| `imageupdateautomation` |
| `ingress` |
| `ingressclass` |
| `issuer` |
| `job` |
| `limitrange` |
| `listenerset` |
| `manifests` |
| `mariadb` |
| `mariadb-backup` |
| `mariadb-physicalbackup` |
| `mariadb-restore` |
| `mariadb-sqljob` |
| `metallb-bfdprofile` |
| `metallb-bgpadvertisement` |
| `metallb-bgppeer` |
| `metallb-community` |
| `metallb-ipaddresspool` |
| `metallb-l2advertisement` |
| `mutatingadmissionpolicy` |
| `mutatingadmissionpolicybinding` |
| `mutatingwebhookconfiguration` |
| `namespace` |
| `networkpolicy` |
| `oci` |
| `ocirepository` |
| `passthrough` |
| `persistentvolume` |
| `persistentvolumeclaim` |
| `pod` |
| `poddisruptionbudget` |
| `podmonitor` |
| `podtemplate` |
| `postgresql` |
| `priorityclass` |
| `prometheus` |
| `prometheus-probe` |
| `prometheusrule` |
| `referencegrant` |
| `replicaset` |
| `replicationcontroller` |
| `replicationdestination` |
| `replicationsource` |
| `resourcequota` |
| `resourcesetinputprovider` |
| `role` |
| `rolebinding` |
| `runtimeclass` |
| `secret` |
| `secretstore` |
| `service` |
| `serviceaccount` |
| `servicecidr` |
| `servicemonitor` |
| `statefulset` |
| `storageclass` |
| `tcproute` |
| `thanosruler` |
| `tlsroute` |
| `udproute` |
| `validatingadmissionpolicy` |
| `validatingadmissionpolicybinding` |
| `validatingwebhookconfiguration` |
| `vl-agent` |
| `vl-cluster` |
| `vl-distributed` |
| `vl-single` |
| `vm-agent` |
| `vm-alert` |
| `vm-alertmanager` |
| `vm-alertmanager-config` |
| `vm-anomaly` |
| `vm-auth` |
| `vm-cluster` |
| `vm-distributed` |
| `vm-estimator` |
| `vm-single` |
| `volumeattributesclass` |
| `vt-agent` |
| `vt-cluster` |
| `vt-single` |
| `webservice` |
| `worker` |

## Type identity

A Component, Trait or Policy Kind, or a configuration-defined model, is identified by
`name@version`, lowercase. The registry is keyed by that pair, and each handler, lowering rule and
model declares its name and version when it registers.

### Grammar

| Part | Rule |
|---|---|
| `name` | lowercase letters, digits and hyphens, starting with a letter. A dot appears only in the domain. |
| Kubernetes kind | `kind.group@<API version>`, the core group with no group part: `deployment.apps@v1`, `service@v1`. |
| Any other type or model | `<name>.<domain>@v<semver>`: `cnpg-cluster.launcher.gokure.dev@v1`. |
| `version` | `v<major>`, `v<major>.<minor>` or `v<major>.<minor>.<patch>`. A short version is exact: `v2` is `v2.0.0`. |

`TypeRegistry.IDs` and `TypeRegistry.Resolve` return a version as it was registered. A type registered
as `webapp.acme.example@v2` comes back as `v2`, not `v2.0.0`. `TypeID.Canonical()` returns the identity
with its version as `v<major>.<minor>.<patch>`: compare or persist that form. A Kubernetes alpha or
beta API version (`v1beta1`) keeps its spelling. The grammar cannot tell a GA Kubernetes kind from a
semver type, so `Canonical` turns `deployment.apps@v1` into `deployment.apps@v1.0.0`. It is a comparison
key, not a Kubernetes `apiVersion`.

The domain of launcher's own types is `launcher.gokure.dev`. A consumer or a configuration-defined
model uses a domain it owns. The `<family>.v<N>` successor spelling (`webservice.v2`) is retired:
a successor is the same name at a new version. Every version ever published stays registered.

`ValidateTypeIdentity` checks one identity against the grammar. `ResolveTypeReference` resolves
the string an application authors to one registered identity.

### Resolution

An application may write a short name, with or without a version, unless the type is identity-only
(below). The reference resolves, and the
result is the registered identity, with the version as it was registered, only when all of these hold:

1. A short name resolves only when exactly one registered type claims it. A type claims its
   leading name segment (`cnpg-cluster`) and its Kubernetes kind (`deployment`).
2. No short name may equal another type's qualified name. Registration refuses it.
3. A short name may carry a version: `webapp@v1.1`.
4. An omitted version resolves only when exactly one version of the type is registered.
   Otherwise the reference is refused and names the versions that exist, in version order:
   by major, then alpha before beta before GA, then the number after the stage, so `v1alpha1`,
   `v1beta1`, `v1`, `v2beta1`, `v2`, `v10`. `TypeRegistry.IDs` lists a name's versions in the same order.

Every short name in the type allowlists above stays valid: it is the unique alias of the built-in
that registered it.

A Trait Kind can be declared identity-only (`Transformer.DeclareIdentityOnlyTraitTypes`). It is
the exception to rules 1, 3 and 4: it resolves only from its full identity, `<name>.<domain>@<version>`,
where `@v1` still equals `@v1.0.0`. Its short name, its qualified name with no version and the
plain name it is registered under, where that is neither, are refused with `ErrTypeIdentityRequired`.
The message names the identity to write, every version of it where the Kind has several. A document, `ResolveTraitType` and `ResolveTypes` all
refuse it. A lowering rule may still emit the plain registered name, as it may for any Kind. The other
Trait Kinds and every Component Kind resolve as before, and no built-in trait is declared this way.
Every version of a Kind is identity-only or none is: a declaration that mixes the two is refused as
`ErrTypeRegistration`. A caller that must register a rule before it declares the Kind, and cannot take
the rule back, asks first with `Transformer.CheckIdentityOnlyTraitTypes(ids)`: it returns the refusal
the declaration would give for names whose handler or rule is not registered yet, and declares
nothing. `Transformer.TraitTypeRegistered(name)` says whether a trait handler or a trait lowering rule
is registered under a plain key, declared or not.

| Call | Does |
|---|---|
| `TypeRegistry.Resolve(ref)` | Resolves `name` or `name@version` against the identities registered in that registry (rules 1 to 4), or refuses it. The result is the registered identity, so its version is the registered spelling (see `TypeID.Canonical()`). |
| `ResolveTypeReference(ref, registered)` | The same rule against a flat list of identities, such as `TypeRegistry.IDs` or a caller's own set. It refuses the list itself when two entries conflict. |

### Declaring and resolving

A handler or lowering rule stays registered under its plain name; its identity is declared beside it,
keyed by that name. `registry.DeclareTypes(t)` (`pkg/oam/builtin/registry`) declares every built-in's:
a Kubernetes kind component (`deployment`, `tlsroute`) is that kind's identity, every other built-in
(`webservice`, `cnpg-cluster`, each trait and policy) is `<name>.launcher.gokure.dev@v1`. It also
marks trusted the kind scope a built-in component declares (the five `mariadb` kinds; kure's scope
table holds them too, so the mark changes nothing for them). A consumer
declares its own Kinds with `DeclareComponentTypes`, `DeclareTraitTypes` and `DeclarePolicyTypes`,
and a Trait Kind that must be written by its full identity with `DeclareIdentityOnlyTraitTypes`
(see Resolution). A declaration is refused whole, leaving the transformer as it was, when a name has no handler or
rule, an identity is invalid, or two conflict (rules 1 to 4).

| Call | Does |
|---|---|
| `Transformer.ResolveComponentType(ref)` (also `ResolveTraitType`, `ResolvePolicyType`) | Resolves an authored type to its declared identity, or refuses it. |
| `Transformer.ComponentHandlerFor(ref)`, `ComponentLoweringRuleFor(ref)` | The handler or rule of the type a reference names. Use them instead of indexing by `Component.Type`. |
| `Transformer.ResolveTypes(app)` | The application with every Component, Trait and Policy Kind that a declaration names written as its identity (`name@version`), as a copy; a Kind nobody declared stays as written. The result is valid input to `Transform`, which runs the same resolution first and dispatches on the plain registered name. |
| `ParseWithExtraTypes(..., t.LowerableTypes())` | Validates an authored identity as the type it resolves to; the parsed `Type` keeps the authored text. |

A plain name that no declared identity names, or that is not a valid identity at all (a custom trait
such as `custom_metrics`), behaves as before: it passes through to the allowlist or the "no handler"
refusal. A name that a declared identity claims resolves first, so a short name that more than one
type or version claims is refused as ambiguous even when a handler is registered under that plain
name. A plain name that no declared identity names would be taken over by a type declared later with
that short name, so a model registry refuses such a model (`model.Registry.Register`), and a
component handler or lowering rule registered under a plain name that a declared type already claims
as its short name panics (`RegisterComponent`, `RegisterAuthoredComponent`,
`RegisterComponentLowering`), as its other collisions do (go-kure/launcher#1716). A reference with a version that does not resolve is refused in the resolver's words, naming
the versions that exist, before any handler runs. That refusal applies in a position (components,
traits, policies) where a type is declared; where nothing is declared, a type is its registered
name, `@` included, and the lookups and `Transform` dispatch on it as before. `Transform` returns
that refusal as a `ValidationError` (as `Parse` does) and `errors.Is` still matches `ErrTypeReferenceUnknown` and
`ErrTypeReferenceAmbiguous`. So does `ResolveTypes`, and so do the authored checks: the same
`ValidationError`, with the resolver's error as its `Cause`. `ResolveTypes` returned the resolver's
error unwrapped before; a caller that matched it with `errors.Is` is unaffected, and one that
compared it with `==` or type-asserted it must use `errors.Is` or `errors.As`. The authored checks
(`ValidateAuthoredProperties*`) do not judge whether a type exists: a plain type that nobody
declares and no handler or rule claims passes them, in every position, and `Parse`'s allowlist or
`Transform` refuses it. `ResolveTypes` writes each declared type as its identity, not as the
plain registered name, so feeding its result back to `Transform` resolves to the same type even where
a plain name is ambiguous. `Parse` and `ParseWithExtraTraitTypes` know no identity: use
`ParseWithExtraTypes` with the transformer's `LowerableTypes()`, as `kurel build` does.

