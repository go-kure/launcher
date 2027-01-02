# OAM Model, Parser & Transformer

[![Go Reference](https://pkg.go.dev/badge/github.com/go-kure/launcher/pkg/oam.svg)](https://pkg.go.dev/github.com/go-kure/launcher/pkg/oam)

Package `oam` is launcher's core: the OAM data model, YAML parser, semantic
validator, and the transform pipeline that turns an `Application` + `ClusterProfile`
into Kubernetes manifests. Every document this package parses uses
`apiVersion: launcher.gokure.dev/v1alpha1` (`SupportedAPIVersion`).

## Document kinds

| Kind | Type | Purpose |
|------|------|---------|
| `Application` | `Application` | The app: `components[]` (each with `type` + `properties`) and `traits[]`. |
| `Package` | `kurel.Package` | A package: its inputs and components. `pkg/kurel` reads it, not this package. |
| `ClusterProfile` | `ClusterProfile` | What the cluster is and offers, supplied at build time: its Kubernetes release and per-gate feature-gate overrides (`spec.kubernetesVersion`, `spec.featureGates`; a library caller passes the overrides to `ValidateAuthoredPropertiesForTargetWithGates` and `TransformContext.FeatureGates`, see [Property schemas and contract metadata](/site/content/api-reference/oam/schemas-and-contract.md)). It also states what the cluster serves (`apis`, `classes`, `metrics`, `networkPolicies`, `facts`), which `ParseClusterProfile` checks, names included: a class `name`, a `namespace`, a `hostnames` or `zones` entry, `facts.baseDomain` or a `trafficFrom` label that Kubernetes would refuse is refused with its path in the file (go-kure/launcher#2131; a transform holds the classes and `metrics` a caller passes to the same rule); a transform resolves every class, the [package build refusals](#package-build-refusals) read `apis`, `classes` and `networkPolicies`, the `platform.` functions of a package read `apis`, `classes` and `facts`, and a transform writes `<component>-allow-metrics` from `metrics` (`TransformContext.Metrics`; see [The monitoring trait](/pkg/oam/builtin/traits/README.md#the-monitoring-trait)); `ClusterProfileSpec.ServesAPI` answers for one `group/version/Kind`, and `Transformer.CanFill` says what a profile lacks for a trait type. A lowering rule reads a class through `LoweringContext.TraitClass`, `ResolveClass` (what a trait of an implied object takes: no class at all where the profile lists none) or `ResolveClassProperty` (a class property of its own schema, answered as the engine answers a trait's) and reports with `Warnf`; `ClusterClass.AcceptsHost` and `ProvesHost` match a host name against a class's `hostnames` or `zones`, an IngressClass class may list in `certificateHostnames` the host names its controller holds a certificate for, for which `expose` asks no ClusterIssuer, and may state a sign-in (`auth`, with `controller: ingress-nginx`), which `expose` writes on the Ingress when `allowedGroups` asks for it. `spec.policy` (`ProfilePolicy`) holds the five host access switches; a kurel build takes its environment policy from them and a transform does not read them. A built-in refusal of a host namespace names its method in `PolicyRefusal.Accessor`. |

## Vocabulary

`ClassAliases()` and `WellKnownFacts()` return the one table of class aliases and well-known cluster
facts, listed in [Vocabulary](https://github.com/go-kure/launcher/blob/main/docs/oam/vocabulary.md).
`ParseClusterProfile` holds a profile's aliases and facts to it. `(*ClusterFacts).Fact(name)` returns what a
profile states for a well-known name or `custom.<name>`, and false where it states nothing.
A profile names no GitOps engine: `ParseClusterProfile` refuses `spec.gitopsEngine` as an unknown field.

The `platform.` functions of a package read a profile's `apis`, `classes` and `facts`. On
`ClusterProfileSpec`, `HasAPI` answers whether the cluster serves a group, a group/version or a
group/version/Kind; `HasClass` whether it has a class of a type and, with an alias, whether one of
that type serves it (a default standing in for the alias does not count); and `RouteDomain` gives the
domain of the route class an alias takes: its preferred wildcard, or its only one, without `*.`,
false where the alias comes to no class or the class to neither, and an error where an IngressClass
and a Gateway both serve it and no default route class picks the type. `ClassTypes()` lists the API
kinds a class may have, and `RouteClassTypes()` those of them that route hosts.

An IngressClass and a Gateway may both serve one alias: a lookup over both types takes the one of
the default class's type. A `TraitLoweringRule` whose trait has a property that picks the type, as
`classType` of `expose` does, implements `ClassTypeNarrower`. `ClassFor` reads no trait property,
so a program that asks it for the class of an `expose` takes the kinds from
`Transformer.TraitClassTypes`, which answers for a trait's property as its lowering rule does.
`ClusterClass.RemoteKey(namespace, application, secret)` is the store key of a secret for which none
is written: the class's `keyPattern` filled in, else `<application>/<secret>`.
`PropertySchema.Clone` copies a schema with everything below it.

A `VolumeSnapshotClass` class may name the StorageClass of a backup's copy (`copyStorageClass`). A
trait that takes such a class by name or default, declares `storageClassName` and writes none gets
that StorageClass, listed in `PolicyResult.Classes` with `How` `copyStorageClass`
(`oam.ClassCopy`) where the output takes it (below). A backup's copy of a claim takes none of
another storage driver than the claim's, except with a `Snapshot` backup's snapshot class of another
driver, which it is warned about. A `restore` (`oam.TraitClaimRestore`) takes a snapshot class chosen
by driver only where its volume is of that driver, and else the pair it gets where no `driver` is
stated.

A `StorageClass` and a `VolumeSnapshotClass` class may state their storage `driver`
(`CheckDriverName`). A trait handler that implements `oam.TraitClaimBackup` (`volsync`) and names no
snapshot class takes the one of the driver of its claim's StorageClass, with `How` `driver`
(`oam.ClassByDriver`) where that is not the default class. The claim is read, as the build makes it
(its object name, its filled class), from the handlers that implement `oam.ComponentClaimer`
(`persistentvolumeclaim`) and `oam.TraitClaimer` (`pvc`).

`PolicyResult.Classes` lists no class that a trait handler which implements `oam.ClassUser` says its
output does not take (`volsync`).

The refusal of an alias that no class serves and nothing stands in for names the profile's classes of
those kinds, in its order, five at the most, and what each serves.

## Parts

The rest of this page is split into parts. Each part holds the full text of its sections.

- [Pipeline](/site/content/api-reference/oam/pipeline.md): How a document goes from YAML to manifests.
- [Component label and ownership](/site/content/api-reference/oam/labels-and-ownership.md): The label that marks what a component owns, and the metadata keys launcher reserves.
- [Names and overrides](/site/content/api-reference/oam/names-and-overrides.md): How object names, labels and annotations are chosen and overridden.
- [Parsing and type identity](/site/content/api-reference/oam/parsing-and-types.md): The parser, the Component Kind allowlist and how a type name resolves.
- [Transform, extension and lowering](/site/content/api-reference/oam/transform-and-lowering.md): The transform step, how to register builtins and the lowering rules.
- [Property schemas and contract metadata](/site/content/api-reference/oam/schemas-and-contract.md): Property schemas, what an explicit null means and the contract metadata.
- [Policy defaults and classes](/site/content/api-reference/oam/policy-and-capability.md): Policy defaults, refusal classes and the classes of the Cluster Profile.
- [Fill report](/site/content/api-reference/oam/fill-report.md): Where a consumer reads who supplies a value the author leaves out, and which policy refusal an authored value can cause.

The headings below stay so that a link to an old section still lands here. Each one links to the part that holds the text. Some also keep the opening lines of the section.

## Pipeline

See [Pipeline](/site/content/api-reference/oam/pipeline.md#pipeline).

## Component label and ownership

Every application of a transformed document belongs to one authored component, or to the
document as a whole (go-kure/launcher#788). The transform records that as its last step, and
two things follow from it: each application reports its owner, and each object it generates
carries the application label and the owner's component label.

Every selector launcher writes (workload, Service, PodDisruptionBudget, monitoring, NetworkPolicy
and its peers) picks pods by those two, `<Domain>/application` and `<Domain>/component`
(go-kure/launcher#2075), so two applications in one namespace with a component of the same name
never select each other's pods. A selector that means one part's pods names `<Domain>/part` too,
the name of the component launcher emitted. Launcher writes no `app` label, and an authored value
under one of the three keys that is not launcher's is refused. A handler builds a workload's
selector from `Component.PartSelectorLabels()`, a budget's from `Trait.PartSelectorLabels(name)`,
and one for the whole component from `SelectorLabels()`. A config that fronts another part's pods,
as a Service does, implements `DefaultSelectorSetter` and takes the selector it is handed. A
consumer with its own `TransformContext.Domain` asks `ComponentEndpointsNamed` about
`comp.WithDomain(domain)`. A
workload whose own selector does not match the labels its pod template ends with is refused when
the application generates.

A trait whose peers are components of the application asks `Trait.ComponentPeers(name)` for their
selectors: the two labels where launcher labels the component's pods, and the selectors its
endpoints declare where an operator or a chart makes them. A config that installs a chart release
whose pods launcher labels implements `ChartReleaseConfig`, so that a release outside the
application's namespace is refused (go-kure/launcher#2077).

A `networkpolicy` trait that selects its own component by launcher's labels asks
`Trait.CheckPolicyPods`, which refuses a component the policy would select no pod of: an operator
makes its pods, launcher cannot tell their labels, it has none, or they run in another namespace
or cluster (go-kure/launcher#2276). Where it selects one part and misses the pods an operator
makes for another, it warns. Outside a transform it refuses nothing. A component
config of a consumer that implements none of the interfaces that say what it runs is judged by the
objects it generates, so the trait calls its `Generate` once more, during the transform. What its
`AugmentLayout`, or a trait of the consumer, adds after that is not read: for such pods the consumer
writes a component of type `networkpolicy` instead of the trait.

The model rule tells each trait a model wrote which model that is (`Trait.InModel`). For such a
trait `ComponentPeers` takes the id of an entry of that model and answers for that part's pods,
`ErrPeerSwitchedOff` where the entry gave no component, and `ModelPartSelectorLabels` returns the
labels of the trait's own part (go-kure/launcher#2209).

A config that adds an author's labels or annotations to ones it set on an object calls
`MergeAuthoredMetadata`, which refuses a key set with another value. Where an application of a
transformed document returns that refusal for a label under a key launcher writes for that
application, `errors.As` finds a `*ComponentLabelError` in it, under the same text
(go-kure/launcher#2134); a source the document as a whole owns has no component key. A config that
renders a sensitive value (`SensitiveRenderer`) keeps the text alone.

With `TransformContext.PackageName` set, objects also carry `app.kubernetes.io/name`, `instance`,
`component`, `version` (from `AppVersion`) and `managed-by`, and pod templates the first three.
These are plain labels: no selector names them and nothing is refused over them.
`component` is the component's `Component.ID`, which the expansion of a package sets, shortened as any
component label value is (`ComponentLabelValue`); it is the name, shortened the same way, where there is
no ID or the shortened ID is no label value.

A component config whose objects are the author's own (`manifests`, `helmtemplate`) implements
`ObjectRenderer`, so that the `networkpolicy`, `rbac`, `ingress` and `httproute` traits can refuse a
workload or Service their object cannot reach (go-kure/launcher#2125).

A component config whose objects can repeat a sensitive value implements `SensitiveRenderer`:
a check of the ownership wrapper that refuses one of them withholds the object's name and the
cause unless the render without those values is refused in the same words, and so do
`CheckInDocumentCollisions` and `WarnForcedVolumes` over a `GenerateApplications` inventory. The
objects without those values get the bundle's labels and annotations where missing, as the
objects as generated do (go-kure/launcher#2038). A trait decorator's refusal is withheld without that comparison (go-kure/launcher#1784). A
sibling group does the same for its members: it withholds a member's failure to generate, and
leaves the object's name out of its two refusals that name one (go-kure/launcher#2025). It is a
`SensitiveRenderer` itself, built from its members, so the ownership wrapper's checks and the two
checks over an inventory withhold an object of a member that renders sensitive values as they do
for a component of its own (go-kure/launcher#2034).

Full text: [Component label and ownership](/site/content/api-reference/oam/labels-and-ownership.md#component-label-and-ownership).

## Reserved metadata keys

A consumer that keeps label and annotation keys to itself names them in
`TransformContext.ReservedMetadataKeys` (go-kure/launcher#790). One rule holds every
application the transform returns to the list, whatever wrote the key: a kind component, a
`passthrough` or `manifests` object, a chart rendered at build time, a trait's `annotations`,
a `postgresql` or `cnpg-cluster` component's `inheritedMetadata`, and the metadata a
`mariadb` or `mariadb-backup` component hands on (`inheritMetadata`, `podMetadata`, the
templates of its Services, Secrets, claims and Jobs; go-kure/launcher#1819). The same holds a
VMUser's `spec.managedMetadata`, which the VictoriaMetrics operator copies onto the Secret it
creates for the user (the shipped `vm-user` definition, or a raw VMUser;
go-kure/launcher#1820). The Garage
operator's objects are read the same way: the Secret template of a key, and the website Ingress
and HTTPRoute of a bucket (go-kure/launcher#1781). It also holds
the Helm values of a chart Flux renders: any map key in a HelmRelease's `spec.values`, and in
the `helm` component's `values` and `secretValues` before they move into a ConfigMap or a
Secret (`LoweringContext.CheckHelmValues`, go-kure/launcher#1857), but the keys of a map right
under `nodeSelector` or `matchLabels`. A values tree has no schema, so a chart value that only
shares its name with a reserved key is refused too. Values an authored `valuesFrom` entry
reads, whatever object it names (a ConfigMap an authored `configmap` trait generates
included), labels a Flux-rendered chart's own templates set, and a HelmRelease's
`spec.postRenderers` stay unread.

Full text: [Component label and ownership](/site/content/api-reference/oam/labels-and-ownership.md#reserved-metadata-keys).

## Names and overrides

See [Names and overrides](/site/content/api-reference/oam/names-and-overrides.md#names-and-overrides).

### Name roles and the `Naming` hook

See [Names and overrides](/site/content/api-reference/oam/names-and-overrides.md#name-roles-and-the-naming-hook).

### Outputs: the names a component's objects get

A consumer that wants to refer to an object a component generates (a Secret an operator
reads, a Service a route points at) needs the object's name before the document is built.
A Component Kind answers with the optional `OutputProvider` interface, which the
`ComponentLoweringRule` claiming the Kind implements, or the handler when no rule claims it,
as for `EndpointProvider`. `Transformer.ComponentOutputs(comp)` returns one `Output` per
declaration, in the provider's order: a `Key`, the object's `Kind` (a `schema.GroupKind`) and
its `Name`. A key is one identifier (a letter or underscore, then letters, digits and
underscores), so a document can address it as the record `components.<id>.<key>` and read its
name as `components.<id>.<key>.name` (the component's own object, key `object`, is `components.<id>.name`);
`name` and `kind` are reserved. A model publishes the records it names in `spec.outputs` as
forwarded outputs, and the build holds each against the component the model emitted. A handler that declares its one object (`ComponentObjectProvider`) and no outputs of
its own publishes that object as the output `object` (`ObjectOutputKey`). A Kind that provides
no outputs and declares no object answers `(nil, nil)`. The query parses nothing for that
default, so it answers for a `configmap` or `secret` whose properties the build refuses; the
build still refuses them. `role-deployment` is lowering-only: a document that names it is
refused by the build, so the query's answer for it is never backed by a build.

Full text: [Names and overrides](/site/content/api-reference/oam/names-and-overrides.md#outputs-the-names-a-components-objects-get).

### Endpoints: what a connection can reach

A Component Kind declares the in-cluster endpoints of its pods (a pod selector, ports and an
optional name) with the optional `EndpointProvider` or `NamedEndpointProvider` interface, and a
consumer reads them with `Transformer.ComponentEndpoints` (or `ComponentEndpointsNamed`, which takes
the `Naming` hook) to build its connection graph. `ComponentEndpoints` knows no application, so
its selector carries the component label alone; a connection graph over several applications
uses `ComponentEndpointsNamed`. A lowering rule that renders other components,
such as a component model, asks about the ones it emitted with `Transformer.ComponentEndpointsWithin`
(`ComponentOutputsWithin` for outputs): the query shares the run state and the build deadline of the
rule's own lowering, so a chain of such rules spends from one budget. A model forwards the endpoints
of the components it emits, so a connection can name a model component as its target; two of them that declare an
endpoint of one name fail the query. A rule that answers the query for the kind it emits (the
derived-defaults Kinds) prepares its member as the engine prepares a plain kind: `ReadObjectMetadata`
reads and checks the member's `labels` and `annotations` as the engine does for the kind.
`ParseObjectMetadata` is the narrower reader under it: it takes the two raw property values and
returns the `ObjectMetadata` after the shape, label, annotation-key and size checks, and nothing about
the component (neither holds the labels to the selector label keys, which the transform's own kind
check does). The `metadata`
trait of `pkg/oam/builtin/traits` reads its `labels` and `annotations` through it, so the trait and
the kinds refuse the same input with the same text. `AppliedSelfAndMembers` returns an object and the
objects Flux applies in its place (the members of an unstructured list envelope, recursively), which
the `metadata` trait stamps as the ownership wrapper labels them.

The platform keys `TransformContext.EgressPeers` and `IngressPeers` by the component it knows, which
for a model is the authored component and not the name of a component it emits. The NetworkPolicy synthesis
reads an entry's egress peers under its emitted name first and under its authored component's name
after, and each emitted entry gets its own egress policy. Endpoint ingress is read for the component
as a whole: where any entry has peers under its own emitted name, only those entries get policies and
the authored component's list is ignored; where none has, the authored list is served by the
component's first entry by name. A key that names an emitted entry of one component and the authored name of
another refuses the build, because it would give one component's peers to the other's pods.

A platform that can name a component's pods (its component label) but not their ports supplies the
all-ports form: `AllPorts` on an `IngressPeers` endpoint or an `EgressPeers` peer opens every TCP port
of the selected pods, as one port entry `{protocol: TCP}` with no port. It excludes `Ports`, needs a
non-empty matchLabels-only selector (an egress peer without one fails the build; such an endpoint
emits nothing) and is TCP only; an empty `Ports` without it never means every port.
`ComponentEndpoints` refuses an endpoint provider that returns it.

Full text: [Pipeline](/site/content/api-reference/oam/pipeline.md).

### `objectName`: the object of a kind component

See [Names and overrides](/site/content/api-reference/oam/names-and-overrides.md#objectname-the-object-of-a-kind-component).

### `labels` and `annotations`: the metadata of a kind component's object

See [Names and overrides](/site/content/api-reference/oam/names-and-overrides.md#labels-and-annotations-the-metadata-of-a-kind-components-object).

## Parsing

See [Parsing and type identity](/site/content/api-reference/oam/parsing-and-types.md#parsing).

Every reader of an authored document reads it the same way: the `Parse` functions,
`ParseClusterProfile`, `model.Load`, `model.LoadTrait`, the component
definitions and the files of `kurel`. An unquoted date or time, such as `2026-01-01`, is its text,
as a value and as a map key. A map key that is a number or a boolean is its text as written, so
`0x10` stays `0x10`. Number and boolean values keep their type.

`Parse`, `ParseWithExtraTraitTypes`, `ParseWithExtraTypes`, `ParseClusterProfile` and
`DecodeAuthored` read one document. A second one is refused with its line
(`ErrMoreThanOneDocument`). An empty or `null` document after a `---` passes, and text there that
does not parse is an error. `ParseMulti` reads a stream. A caller of `AuthoredDecoder` that wants
one document calls `End` after `Decode` (go-kure/launcher#2131).

A type error, an unknown field and a refused key from these readers give their line without the
caller knowing the YAML library: `errors.As` finds the error as `interface{ Line() int }`. Where
the type errors are of several lines, it is the first one. A type error that names no line, such as
one from a caller's own `UnmarshalYAML`, has no `Line`.

A map key is written as plain or quoted text. A key that is null (`null`, `~`, `!!null` or the
empty key of `{? : x}`), that is an alias (`*a`), that has an anchor (`&a k`) or that has a tag (`!!str`,
`!!binary`, `!local`) is refused, and so are two keys that become one text, each with its line. A
null key is refused because the decode can drop it with its value: quote it to keep it as text, or
remove the entry. Anchors, aliases and tags on values, the merge key `<<` and keys that are a map or
a list are outside this rule. In a mapping that a `<<` merges, a quoted `"<<"` key is refused,
because the decode can drop it (go-kure/launcher#2131). The readers of bytes, `AuthoredDecoder` among them, also refuse a key that
is a list or a map in a mapping that has a `<<` or that one merges: the YAML library cannot merge it.
An alias whose anchor is in an earlier document of a stream is refused too: YAML gives an anchor
one document. `ReadAuthored` takes a node tree and checks neither: its caller refuses a list or map key
beside a merge key before it decodes. A caller that reads a document of its
own uses `DecodeAuthored`, `NewAuthoredDecoder` or, on a node tree, `ReadAuthored`.

A `!!binary` value that is not UTF-8 text is refused by these readers, `ReadAuthored` included,
with its path and line and without the value (go-kure/launcher#2131). A reader that decodes into a
typed value gives one written where another type belongs the type error of any value there. Later
steps go through JSON,
which would replace its bytes without a word. Give bytes in base64 under a `secret`'s `data` or a
`configmap`'s `binaryData`; a `secret`'s `stringData` holds text. A `!!binary` value that is UTF-8
text stays allowed, and an escape such as `"\xff"` is the character U+00FF. An `Application` built
in Go is not checked.

A `!!binary` value that is not base64 is refused by the readers of bytes, `AuthoredDecoder` among
them, with its path and line and without the value (go-kure/launcher#2131): the YAML library's own
error names no line. `ReadAuthored` leaves it to its caller's decode.

A library caller's own Component Kind is registered with `Transformer.RegisterAuthoredComponent`
instead of `RegisterComponent`, so that `ParseWithExtraTypes` with that transformer's
`LowerableTypes()` accepts it (go-kure/launcher#1703). A Kind registered with `RegisterComponent`
alone stays refused. The rule is under
[Parsing and type identity](/site/content/api-reference/oam/parsing-and-types.md#parsing).

A component handler whose type is declared by a CRD the build holds can also implement
`KindScopeDeclarer`: it states the kind its type emits and the scope the CRD gives it, and the object
kind check (`ObjectKindPolicy`) reads that scope for the kind, so a kind kure does not register is not of
unknown scope where the definition is loaded (go-kure/launcher#1744). `definition.Handler` implements it.
The check counts a declaration only from a handler marked with `Transformer.MarkScopeTrusted`
(`shipped.Load` marks what launcher ships) or for a kind the policy names in the optional
`TrustedScopePolicy.TrustedScopeKinds()`, so an author's definition cannot relax a policy it does not own
(go-kure/launcher#1758). A counted scope that is not `apiextv1.NamespaceScoped` is taken as cluster-scoped.
The rule is under [Policy and capability](/site/content/api-reference/oam/policy-and-capability.md).

[`pkg/oam/jsonschema`](/pkg/oam/jsonschema/README.md) writes the property schemas and type facts of a
`Transformer`'s registered types as JSON Schema 2020-12, and can hold a schema's equal parts once, under `$defs`.

A path that a document names, such as an environment binding's profile or a component
definition's CRD file, is read through `ResolveInside(dir, rel)`. It resolves every symlink and
returns `ErrPathOutsideDirectory` for a target outside `dir`, which the text of a relative path
cannot show.

### Component type allowlist

See [Parsing and type identity](/site/content/api-reference/oam/parsing-and-types.md#component-type-allowlist).

## Type identity

See [Parsing and type identity](/site/content/api-reference/oam/parsing-and-types.md#type-identity).

The registry's internal `clone` copies the two outer maps at their full size and shares the inner
maps with its original, so `Register` replaces an inner map and never writes to one.

### Grammar

See [Parsing and type identity](/site/content/api-reference/oam/parsing-and-types.md#grammar).

### Resolution

See [Parsing and type identity](/site/content/api-reference/oam/parsing-and-types.md#resolution).

### Declaring and resolving

See [Parsing and type identity](/site/content/api-reference/oam/parsing-and-types.md#declaring-and-resolving).

### Where a refused type stands

Where the type reference of a component or of a trait of an `Application` does not resolve, the refusal is a
`*TypeReferenceError` (`errors.As`): `Component` is the index in `spec.components`, and `Trait` the index of
the trait on it, or -1 for the component's own type. Its text and what it matches are those of the refusal it
holds. A plain name with no `@version` that no declared identity answers to is not refused there, and its later
refusal is none; neither is that of a policy's type.

## Transform & extension

See [Transform, extension and lowering](/site/content/api-reference/oam/transform-and-lowering.md#transform--extension).

`Transformer.TransformWithPolicy` also returns `PolicyResult.Secrets`, the secrets somebody has to
provide for the application: names, keys and where each is read from, never a value
(go-kure/launcher#2078; see the guide above). Each names in `ReadBy` the components that declare
it, and `PolicyResult.Hosts` holds the host names of the `ingress` and `httproute` routes by component
(go-kure/launcher#2081).

A `dependency` or `placement` policy may name a component that lowering left only parts of; the
name stands for the parts, a generated source excepted, and `PolicyResult.Dependencies` and
`PolicyResult.TierOverrides` hold them (go-kure/launcher#2080; see
[the policies README](/pkg/oam/builtin/policies/README.md#a-component-lowered-into-parts)).

`Transform` refuses an application two of whose route objects take one address
(go-kure/launcher#2168; see
[the traits README](/pkg/oam/builtin/traits/README.md#one-address-one-route) for what an address is). A
config that generates a route implements `RouteClaimer` (`RouteClaims() []RouteClaim`), and
`RouteClaimsOf` reads it through every `ConfigWrapper`. A config of a consumer's own that wraps
another one without being a `ConfigWrapper` forwards it, or the route under it is not compared. A
consumer's own route config that implements it is compared too. A claim whose `RedirectTo` is set
is one of a route that only redirects, and `Transform` refuses a redirect whose requests another
redirect of its kind (host name or path) takes again through the same class. A claim whose
`TakesHost` is set takes every path of its host name, so `Transform` refuses another route object
of that class on the host name.

`Transform` sees one application. A caller that puts several separately transformed applications on
one cluster hands all their clusters to `SettleSharedRoutes`, which refuses the same across them,
reports a host name signed in by one and open in another, and writes the patterns of a host name one
application strips a path on into the others' routes (go-kure/launcher#2213; see
[Applications that share a cluster](/site/content/api-reference/oam/pipeline.md#applications-that-share-a-cluster),
also for what it does not cover). A refusal about two routes, from either call, is a `*RouteError`.

`Transform` then has the Ingresses of one host name ask for one certificate where one serves them
(see [One certificate per hostname](/pkg/oam/builtin/traits/README.md#the-expose-trait)), and reports
a host name that is signed in on one path and open on another. A config that generates an Ingress
with a managed TLS entry implements `CertificateSharer` (`ManagedCertificate`, `ShareCertificate`),
read through every `ConfigWrapper`. What such a config generates can change until `Transform`
returns, so a wrapper of a consumer's own generates after it, or forwards both methods and holds
nothing it generated before. A `ConfigWrapper` whose `Generate` changes the Ingress's TLS entries or
adds cert-manager annotations is not seen through: it implements both methods itself. One that moves
the Ingress to another namespace returns false from `ManagedCertificate`, because the namespace
compared is the application's.

Where a route cuts its path off on ingress-nginx (`expose` `stripPath`), that controller reads
every path of its host name as a pattern, so `Transform` has the paths of the application's other
Ingresses of that class and host name written as patterns too, and reports the host name (see
[the traits README](/pkg/oam/builtin/traits/README.md#the-expose-trait)). A config that generates
an Ingress implements `PathPatternRoute`: `StrippedHosts` says where it strips, and `RewritePaths`
takes the `PathWriter` it applies in `Generate`, after calling it once at once for its refusal. It
is read through every `ConfigWrapper`. A route config that does not implement it builds as before,
and is refused where it claims, on such a host name, a path other than a `/` that is not exact. A canary claims none, so
a config of a canary has to implement it.

A caller stops a transform or a lowering with a context in `TransformContext.Cancellation`
(go-kure/launcher#1559): the call returns no result and an error that matches the context's own.
See [Stopping a transform](/site/content/api-reference/oam/pipeline.md#stopping-a-transform), which
also names the work that cannot be interrupted.

`TransformContext.TargetVersion`, with `TargetPatch` for the patch level, is the release the
objects are for (go-kure/launcher#2318). A config that implements `KubernetesVersionSetter`,
which `helmtemplate`'s does, is handed it before its policy runs, so a chart is rendered for that
release. A caller that sets neither gets the release Helm assumes.

A library caller hands properties to `ComponentHandler.ToApplicationConfig`, `Transformer.Transform` and
`Transformer.TransformWithPolicy`. It must not change memory it handed over, a pointee inside the properties
included, until it has used the result. The `passthrough` component copies the maps, slices and arrays of its
properties, and does not copy through a struct or the target of a pointer, so its `Generate` emits what a
pointee, or a map or slice inside a struct, holds at that call. `RegisterComponent`,
`RegisterAuthoredComponent` and `RegisterComponentLowering` panic when the plain name resolves to one
declared type that is registered under another key, as their other collisions do
(go-kure/launcher#1716; see
[Declaring and resolving](/site/content/api-reference/oam/parsing-and-types.md#declaring-and-resolving)).

### Registering the builtins

See [Transform, extension and lowering](/site/content/api-reference/oam/transform-and-lowering.md#registering-the-builtins).

## Package build refusals

A library caller can ask for what a package build refuses (go-kure/launcher#2080). `kurel.Build`
(`pkg/kurel/README.md`, "Building a package") asks for all of it, and `kurel build`, `describe` and `validate`
build a package through it.

1. **Before generation.** With `TransformContext.PackageBuild`, `Transform` asks every component,
   trait and policy handler that implements `PackageBuildRefuser`, after lowering and before any handler
   runs, so before anything is rendered or fetched. It also refuses the `<domain>/tier` annotation.
   A refusal of a component or of a trait is a `*PackageBuildRefusalError` (`errors.As`): the authored
   component, the type it was written with (a version or an identity as the name it resolves to), the
   refused trait with its place among the written traits, and the reason; `errors.HelpOf` gives the
   repair where a handler states one.
2. **On the final objects.** `Transformer.CheckPackageObjects(apps, namespace, spec)` reads what
   `GenerateApplications` returned, a list by its members, and refuses:
   - a `HelmRelease`, `HelmRepository` or `HelmChart` of Flux's Helm API, whatever wrote it;
   - an object whose API the profile does not serve (`spec.ServesAPI`). The kinds an API server
     serves by itself need no entry; a CRD the package brings does not count as one. A
     `NetworkPolicy` needs its exact entry, and under `networkPolicies: unenforced` every one that
     reaches the check is refused;
   - a namespaced object outside `namespace` or with none. An object of unknown scope may have
     none, unless a CRD among the generated objects declares its kind namespaced.

A `spec` that holds both `networkPolicies: unenforced` and the `NetworkPolicy` entry is refused.

**A cluster that enforces no NetworkPolicy.** `TransformContext.NetworkPolicies` carries the
profile's `spec.networkPolicies`. With `PackageBuild` and `unenforced`, `Transform` leaves out every
NetworkPolicy it generates, for routes, routed backends and the platform's `EgressPeers` and
`IngressPeers`, and the CiliumNetworkPolicy it generates for a route's Cilium entity
(`<component>-allow-ingress-entity`). It warns about each and lists it in `PolicyResult.OmittedNetworkPolicies`: name,
authored component (empty for an external backend's) and reason. It leaves out no policy an author
wrote, and without `PackageBuild` none at all.

Each stage returns all its refusals together. The check does not compare a kind's version with
`kubernetesVersion`, and does not read what a layout augmenter adds or a `HelmRelease` held inside
another object's text.

## Restart on change

`SetRestartChecksums(apps, declared)` writes `checksum/<name>` on the pod template of each Deployment,
StatefulSet and DaemonSet for every ConfigMap and Secret of `apps` that the template reads (not a
`kubernetes.io/service-account-token` Secret, which the cluster fills), and returns a
`RestartReport`: in `UnrestartedSecrets` the Secrets whose change restarts no pod of a workload that reads them
(and each of `declared`, the `secret` traits' Secrets, that `apps` does not write or that is not hashed), in `ReadsEachRun` the Jobs
and CronJobs that read a ConfigMap or Secret (`docs/kurel/design.md` §8.4). It reads the objects Flux applies. It
changes `apps`, so it runs after every check of them and before they are encoded: a typed workload gets the
annotation on itself, and an unstructured entry, or a list, that gets one is replaced by an unstructured copy:
only the maps and lists on the way to the annotation are new, and every other value is the one `apps` holds (a
typed value on that way is replaced by the form it is written in). It matches references by name, so `apps` must
be of one namespace. It refuses a template that already has a
key it would write, or one where two objects need one key, and then changes nothing. It does not read a custom
resource or a PodTemplate. `kurel.Build` calls it; `Transform` does not.

## Image references

`CheckImageReference` holds one reference to an `ImageReferenceLevel`. `SplitImageReference` splits one as it
is written into `ImageParts` (registry, repository, tag, digest), adding no default registry or tag; it is what
reads the registry an allowlist is held against and the tag the `version` level reads, and what splits an image
input's string (`pkg/kurel`). It checks no part.

A component lowering rule that chooses an image for a component that names none implements `ImagePicker`;
`Transformer.PickedImage` asks the rule of a component's type and answers `""` where there is none. It builds
nothing. `kurel.Images` lists what it answers.

## Lowering

Some components, traits, and policies are authored in a
vocabulary that has no direct dispatchable handler — a Kind a platform wants expanded
into one or more terminal Kinds before the transform's own component/trait dispatch
runs. Where a component lowering rule places each object it emits (a same-name
sibling member, a trait on one member, or a separately named kind component), and
how a trait builds the same object as its kind twin, is set out in
`docs/oam/design-lowering-engine.md`, section "Where a lowering rule places each
object".

After each lowering round, the engine resolves the types that a rule emitted. A type
written as a declared identity becomes the registered name. A plain name that a handler or
a rule is registered under stays as written, so a rule that emits plain names changes
nothing. Where emission validation runs and the registered name declares a schema, the
properties of an emitted component, trait or policy are checked against that schema, also
when the rule wrote the type as an identity. The same holds for the platform-reserved check
and for the members of a same-name sibling group. A rule reads the Naming hook of the run
through `LoweringContext.NamingHook`.

A trait can carry the whole name of the object it creates beside its properties
(`(*Trait).SetObjectName`). A rule that hands such a trait on copies the trait and does not
rebuild it, or the name is lost: see
[Names and overrides](/site/content/api-reference/oam/names-and-overrides.md).

A lowering refusal reports which element it refused. The origin of the lowering error names
the component, the trait or the authored policy that a rule refused, so a caller reads it from
the error and never from the message. This holds for a type of an emitted element that does
not resolve and for a document that fails validation after the rules settle: each names the
component, the trait or the policy at fault. A failure that no element carries names the
document only, such as one of the apiVersion, kind, name or namespace of the document, or a
document with no components.

`Origin.Position` says which kind of element an origin names: `component`, `trait` or
`policy`. It is empty at the document, and an empty value on an `Origin` built by hand means
not stated, so the name fields decide as they always did. A component with no name, a trait
with no type and a policy with no name are refused by `Parse`, and a programmatic
`Application` that carries one gets the element's index in its message, for example
`policy at index 0 in document "app" (kind "Application")`.

A consumer sees what a configuration-defined model emits through `TransformContext.EmitHook`.
The model rule calls it through `LoweringContext.EmitModelComponent`, once for each component it
emits, in the order of `spec.components` and only after the whole render succeeded. The call carries
a `ModelEmit`: the model key, `ComponentID` (the `id` of the entry of `spec.components`), the type as
the model wrote it, the name the build gave, the properties and the traits the model emitted the
component with. Those are in the order of the entry, each a `Trait`
with only its type, as the model wrote it, and its evaluated properties. A trait whose `when` is
false is not among them, and class resolution and trait lowering have not run on them. A trait
forwarded from the model's own component is not among them either: it is on the component the
consumer authored. Every map,
slice and array in the properties and the traits is copied. A pointer or a struct in them is not
followed: what it refers to is shared, so a hook must not change that. A hook error fails the transform and names the model and the entry. A Go lowering rule
and an authored component never reach the hook, and a nil hook asks nothing. The model rule keeps the
limits of the whole build (components, cost, emitted properties bytes and time) in `LoweringContext.RunState`,
so that they belong to one transform. A caller sets the time limit of a build in
`TransformContext.ModelBuildTimeout` (zero is the default of one second, a negative value is refused);
the model rule reads it through `LoweringContext.ModelBuildTimeout`. A rule whose own work can take
long reads the caller's context with `LoweringContext.Cancellation`, which is never nil.
A rule reads the application's namespace in the build with `LoweringContext.Namespace`:
`TransformContext.Namespace`, else the document's `metadata.namespace`, else `default`
(go-kure/launcher#2336). It is not `TransformContext.FluxNamespace`, where the build places the
Flux objects of its Flux component types when that is set. A component whose ConfigMap or Secret one
of those objects reads by name is built there too (the Flux kinds page of the API reference says which
components move and what is refused). `ComponentOutputs`, `ComponentEndpoints` and their `Named` forms, called outside a
build, answer for the namespace `Component.WithNamespace` gave their component and have none
without it; the `Within` forms keep the one of the context they are given. A caller that drives a
rule directly sets it with `LoweringContext.WithNamespace`.
A component lowering rule seals the traits it writes by hand: their properties are final, and when the
rule's input counted as checked (it declares a property schema, or its input was synthesized) they skip
the platform-reserved refusal. A rule that implements `AuthoredTraitEmitter` and returns `true` from
`EmitsAuthoredTraits()` is the exception. The model rule does, because its traits are written in the
model, as an author writes a trait in `app.yaml`, so its hand-written traits are refused a reserved
value like an authored trait (see [Component Models](/pkg/oam/model/README.md)). A trait lowering rule
that implements it gets the same refusal on the traits it emits: they stay sealed. A trait document's
rule does.
An object-wide trait (`IsObjectWideTrait`) that a trait rule emits on a component is also given,
without `podMetadata` and `workload` (`TraitWithoutPodMetadata`), to the other components that came
of the component it was written on: the other members of its sibling group and, where it was written
on an authored component that lowered into several, the others of them. So it covers what the same
trait covers written there. A component a trait rule added takes none, and neither does a shared
element (`NameAllocator.EmitOrAdopt`). What a rule makes of an object-wide trait is not shared:
that trait is on every component it covers already. A trait the author wrote stays where the
component rule put it.
A component lowering rule whose output counts as checked marks the components it emits `synthesized`, and
the engine then skips the authored property checks of the emitted type, the platform-reserved refusal
included. A rule that implements `AuthoredComponentEmitter` and returns `true` from
`EmitsAuthoredComponents()` is the exception: its components carry the author's own values, with at most
the defaults the rule fills itself (the derived-defaults types of
[`pkg/oam/builtin/components`](/pkg/oam/builtin/components/README.md)), so they stay authored and are
checked as the plain kind is. Class resolution and the class filler run on all of these alike.
`Transformer.CheckComponentTypes` is a dry run of `DeclareComponentTypes`. It checks that
the declaration is valid and declares nothing. It does not need the handler or rule to be
registered yet, and `DeclareComponentTypes` does. A component model registers its rule
only after this check passes (see [Component Models](/pkg/oam/model/README.md)).
Both validate only the identities they are given: what is already declared was validated when it
was declared, and is copied as it is.

Full text: [Transform, extension and lowering](/site/content/api-reference/oam/transform-and-lowering.md#lowering).

## Property schemas

Handlers may implement `PropertySchemaProvider` (`PropertySchema() map[string]PropertySchema`)
to declare a constrained schema for their user-facing properties. `PropertySchema` is launcher's
single schema vocabulary — the same type also declares the inputs of a package, a model and a
`kind: Trait` document. It has `Type` (string/integer/boolean/number/array/object),
`Types`, `Description`, `Required`, `Default`, `Enum`, nested `Properties`, `Items`, `AdditionalProperties`
(default false; escape-hatch fields set it true), `AdditionalPropertiesSchema`, `Exclusive` (at most or
exactly one of a group of keys), `AtLeastOne` (at least one of a group of keys, an empty array not
counted), `RequiredWhen`
(a property required while a sibling key is set, or set to a value, a key nobody wrote holding its
default for that comparison; see "Property schemas" in the API reference) and `EnabledByDefault`
(below).

`Transformer.HandlerSchemas()` returns the schemas of every registered type that declares one, by
registered name. `Transformer.ComponentPropertySchema(ref)` returns that of one component type, named
as an application writes it (`webservice`, or `webservice@v1`), and `TraitPropertySchema(ref)` that of
one trait type. The caller must not change what they return.

`EnabledByDefault` (published as `enabledByDefault`) makes an object property a feature: a group of
settings that its boolean property `enabled` switches, with the field's value while `enabled` is not
written (go-kure/launcher#2072). The schema declares `enabled` itself: `Required` where the feature is
off unless switched on, so a group that is written says which it is, with `Default: true` where the
feature is on (a default that disagrees with the field is a schema error), and a `RequiredWhen` on
`enabled` for each property needed only while the feature is on. An exclusive group counts a feature while it is
on, whether or not it is written. No built-in property is a feature. An input of a model or a trait
document may be one (the engine writes `enabled` itself there, see [`pkg/oam/model`](/pkg/oam/model/README.md)),
and no property below an input may. `CheckFeatureSwitches` gives a rule that reads properties no
document check saw the refusals that decide what is built: a feature written without its required
switch, as no object, or with a switch that is no boolean. It reads the schema's own features and
their switches, not the other properties.

`Types` declares a union, a property that takes more than one type (a Kubernetes int-or-string field, or
a name or a list of names). It lists at least two distinct members, each a scalar type (`string`,
`integer`, `number`, `boolean`) or `array`, and is used instead of `Type`, which stays empty; setting
both is a schema error. A value is accepted when any one member accepts it as a single `Type` would.
An `array` member is checked with the `Items` of the node that lists it, so `Types: [string, array]`
with string `Items` is one name or a list of names, the shape the `workload` and `container`
properties of the `env`, `env-from` and `volume` traits publish (the `sidecar` and `init-container` traits take `workload` only). Those `Items` must be one scalar type
(object, untyped, union and array `Items` are a schema error), because the walks for required keys,
reserved fields and key groups read a single array `Type` and would not reach the items of a union
member. An `object` member is refused: the node has one set of `Properties` for no member in particular.

A value of a wrong type is refused by the name of its type, such as `expected integer, got string`, never
with the value itself: it can be the value of an input, or a credential written under the wrong key.

A value outside an `Enum` is refused with `value not in allowed set [...]`. The refusal does not write the
value: it may be the value of an input, or a credential written in the wrong field. Where the schema check
refuses a whole number as outside the range of `int`, the refusal does not write the number either
(`integer out of range (max ...)`). A `GoValue` integer node takes an unsigned value above that range as
written, for the decode of the property to judge. An unknown class alias is refused without the alias,
except one that differs from a known alias only in letter case (go-kure/launcher#2131). An empty string is
written `""`, by the set's refusal and by the class alias's.
Where a set refuses an empty string and the property is a key that is not `Required`, the refusal adds that
it can be left out; an entry of a list cannot be left out by itself.

`AdditionalPropertiesSchema` (published as `additionalPropertiesSchema`) types the values of the keys an
object leaves open, for a map from a free key to a typed value such as `{"<group>": ["name", ...]}`.
Authored values are checked against it as an array's elements are checked against `Items`, and a null
under such a key is stripped as a declared optional key's null is. A non-nil value schema opens the
object and wins over the boolean `AdditionalProperties`, which stays the shorthand for "any value". It
may sit beside `Properties` (declared keys keep their own schema), and only an object may carry it.

`GoValue` (not published) marks a node whose handler decodes it into a Kubernetes API type: a Go struct,
pointer, `json.Marshaler` or `json.Number` that a lowering rule or a program puts there is taken as written
and left to that decode, where a value read from a document is validated as usual. So are Go bytes on a string, or on
a union that lists `string`, with no fixed set, and, on an object node, a Go map keyed by integers. On an
integer node an unsigned value above the largest `int` is left to the decode as well. The built-in schemas set it on the
nodes they derive from the API types (go-kure/launcher#1946). On an open node with no value schema the check also reads
the declared `Properties` in any letter case, as that decode does: a key written otherwise is held to the schema of the
declared one and left as written (go-kure/launcher#2044).

`Nullable` (published as `nullable`) says the declaration takes a `null` at the node. It is published
only: nothing in the build reads it. A component definition sets it where its CRD says `nullable: true`,
and at a node with no type below a property and its list items (go-kure/launcher#2069). A model input and
a package input refuse `nullable: true`. A handler whose published schema says more than the build checks,
as a component definition's does, declares `BuildPropertySchema` (`BuildSchemaProvider`), and every read
of the build goes through `BuildSchema`.

`BoundedBy` (published as `boundedBy`) names the refusal classes an authored value at a property
can cause under the environment policy, and never the limit. Nothing reads it to accept or refuse
a value. A handler states its bounds with `DeclareBounds`, over fragments it may share with other
schemas. A property declares a class when a value at it alone can cause it: the properties that name a
chart (`source.url`, `chart`, `version` of `helmtemplate`) declare none of the classes of the objects it
renders, which sit on its `values` and `secretValues`. An input of a package, a model or a trait
refuses the key (go-kure/launcher#1580). A `kind: Trait` document refuses it too, and the schema the trait
publishes carries the classes of the property that an input is the whole value of, derived at
registration (go-kure/launcher#1922). A component definition declares the classes of the `podSpecs` and
`markers` paths it lists on the top-level property that holds each path (go-kure/launcher#1818); the
class `marker-class-unstated` is about a definition as a whole, so no property declares it.

`ComponentRef` (published as `componentRef`) marks a string that names a component of the application: its
name, or in a package its id in `spec.components`. A program that renames a component, or a form that offers
the application's components, reads it and keeps no list of fields. A name of an object a component
generates, a Service's for example, carries no mark. A field that names a component carries the mark, and its
description says "name of a component" (or "of the component", "of a sibling component") or "a component of
the application". The transform reads it on a policy handler's schema: only at a marked string may a policy
name a component lowering left only parts of (go-kure/launcher#2080). An input of a package, a model or a
trait refuses `componentRef: true` (go-kure/launcher#2167).

`Derived` (published as `derived`) marks a property launcher computes from other input when it is left
out, and says how in one sentence; `DerivedKind` (published as `derivedKind`) says whether it is the
`name` of an object created for the component or any other computed `value`. A marked property can
still be authored, and the authored value wins. Nothing reads either to accept or refuse a value. A
handler states its marks with `DeclareDerived`. An input of a package, a model or a trait refuses
both keys with a value; `derived: ""` reads as left out (go-kure/launcher#1956).

Full text: [Property schemas and contract metadata](/site/content/api-reference/oam/schemas-and-contract.md#property-schemas).

`ValidateTraitProperties(handler, props)` holds a trait's properties to the schema its handler publishes, as the
document check does, and returns the normalised copy (a string type of its own becomes a string, a null is absent, an
undeclared key is refused by name); `props` is never changed. A trait handler that parses an entry of its own calls it
in `Apply`: the properties it gets there are the document's with what the transform filled into them, which the
document check never saw (go-kure/launcher#102). It holds the handler's top-level key groups in full: a
required exclusive group and an at-least-one group, which the document check leaves to the handler. The `env`,
`env-from`, `volume`, `sidecar` and `init-container` traits use it.

`ValidateInputValues(schema, groups, values)` does the same for the values a user gives a package: `values` against
its input declarations and exclusive groups, required groups included. A refusal is a `*PropertyError` whose path
starts at `inputs`, and its text holds no value: where a value is refused it says what the schema takes, because a
credential written in the wrong place would otherwise reach a log (go-kure/launcher#1878). Where a schema takes
an integer and no number, a whole number outside the 64-bit range is refused. `(*PropertyError).At` gives the path a
refusal's text starts with, without a key the refusal names below it.

`ValidateInputDefault(schema, value, path)` holds the default of one declaration to the types of its schema and to
that integer range, each value by the rule a written one is held to, with a refusal that names `path`. It asks
nothing else: a default may stand outside its `enum`, and may hold keys the schema does not declare and a `null`
in a list.

### What an explicit `null` means on the emitted path

See [Property schemas and contract metadata](/site/content/api-reference/oam/schemas-and-contract.md#what-an-explicit-null-means-on-the-emitted-path).

## Contract metadata

See [Property schemas and contract metadata](/site/content/api-reference/oam/schemas-and-contract.md#contract-metadata).

### Lowering targets and `Seal`

See [Property schemas and contract metadata](/site/content/api-reference/oam/schemas-and-contract.md#lowering-targets-and-seal).

### Lowering keys

See [Property schemas and contract metadata](/site/content/api-reference/oam/schemas-and-contract.md#lowering-keys).

`Transformer.ComponentPlainOwners()` publishes, beside the key maps, the member each of those
Component Kinds emits under the component's own name in every document (`PlainOwner`, declared by a
rule's `PlainOwners()`). Where the report names no member for an entry under that name, the entry
is read under it. See
[The plain owner](/site/content/api-reference/oam/schemas-and-contract.md#the-plain-owner).

### The "no handler" error

See [Property schemas and contract metadata](/site/content/api-reference/oam/schemas-and-contract.md#the-no-handler-error).

## Policy defaults & enforcement

See [Policy defaults and classes](/site/content/api-reference/oam/policy-and-capability.md#policy-defaults--enforcement).

An `EnvironmentPolicy` can also carry the caller's source of bytes for a manifest `url` and for the chart of a
`helmtemplate` component through the optional `ContentSourcePolicy` (`ContentSourceOf` asks for it):
`ContentSource`, `ContentKey` and `Content` (go-kure/launcher#1669). For a `url` with a `digest`
only a copy with that digest is served (go-kure/launcher#2333).

An `EnvironmentPolicy` can name the hosts a build's own fetch may reach although they resolve to a non-public address
through the optional `InternalSourcePolicy` (`InternalSourceHostsOf` asks for it): `InternalSourceHosts()`
returns exact host names or IP literals (go-kure/launcher#1994). The fetch of a `manifests` or `crd` `url`
and the chart render refuse such an address for every other host, with or without a policy.

A config reports the defaults it applied so the provenance report can name their source.
`PolicyDefaultReporter` reports what the policy filled (source `policy`). `BuiltinDefaultReporter`
reports what launcher's own code filled, at parse or at generation (source `builtin`). A path has
one source, the one whose value stands, and `BuiltinDefaults()` is pure: the same call after
`ApplyPolicy` ran twice gives the same answer. The engine reads both on a component's config and on
the config of each sub-application a trait adds, and on the config a decorating trait put in place
of its component's, once every trait of the document has applied. The raw kinds (`deployment`,
`daemonset`, `statefulset`, `job`, `cronjob`) take the upstream spec as authored and fill almost
nothing: a `statefulset` claim template with no `spec.storageClassName` gets the Cluster
Profile's default class, reported as `class` at `volumeClaimTemplates[0].spec.storageClassName`. A lowering rule that fills a value the author left out marks the path on the component it emits
(`Component.Filled`, path to reference), and the report then shows that path as `builtin` with that
reference, not as `rendered` by the rule: the derived-defaults types of
[`pkg/oam/builtin/components`](/pkg/oam/builtin/components/README.md) do. The contract, the fills of each workload kind and
of the traits that report, and what is not reported are
in [Transform and lowering](/site/content/api-reference/oam/transform-and-lowering.md).

### Refusal classes

See [Policy defaults and classes](/site/content/api-reference/oam/policy-and-capability.md#refusal-classes).
Which properties of the built-in types declare a class is under
[Declared bounds](/site/content/api-reference/oam/policy-and-capability.md#declared-bounds).

The refusal of a Secret in the `target.manifest` of an `externalsecret` or `clusterexternalsecret`
is an `*oam.TargetManifestRefusal` around the `PolicyRefusal`: the class is still
`RefusalExplicitSecret`, and `errors.As` finds the type, so a consumer never reads the message to
tell it from the same refusal elsewhere. The other refusal of a `target.manifest`, of a kind the
policy reads, is a bare `PolicyRefusal` of class `RefusalUnreadableObject`.

`RefusalExplicitSecret` also covers an `Authorization` or `Proxy-Authorization` header (in any
case) of a probe's or a lifecycle hook's `httpGet`, which the kubelet sends from the pod spec
(go-kure/launcher#1860); which containers are held is in
[`pkg/oam/builtin/components`](/pkg/oam/builtin/components/README.md#policy-refusal-classes).

The refusal of an object a chart rendered is an `*oam.RenderedObjectRefusal` (go-kure/launcher#2320):
a hook on a list or on one of its items, an undeclared field of a workload or a claim, `items` on a
kind that is no list, a document read as two kinds, a contradicted scope override and every check of
the rendered objects. A `PolicyRefusal` inside stays reachable and the text is unchanged, so a
consumer never reads the message to tell a refused object from a chart that cannot be fetched or
rendered, from output that does not parse or from a refused `kubeVersion`. The transform's later
checks of the built objects are not of this type.

Rendered output that does not parse or decode is an `*oam.RenderedDecodeFailure`
(go-kure/launcher#2330): text that is no YAML or JSON, a document or a list item that cannot be read,
a value a field's type does not take, and whatever else the manifest parser refuses, as an item of
another kind in a typed list. A list item that is read and then refused by launcher's checks is a
`RenderedObjectRefusal`, and no error is of both types. With `secretValues` the withheld report is of
one of these two types exactly when the failure it replaces was, and of that one.

## Policy Trait Kind lists

The `AllowedCapabilities`, `ForbiddenCapabilities` and `RequiredCapabilities` lists of an `EnvironmentPolicy`
judge the Trait Kinds an author wrote. They also judge the traits that a component rule writes onto
the components it emits, and the traits that a trait rule writes, directly or on a component it emits.
Launcher's own rules are exempt, because their traits are launcher's opinions. A library consumer
registers those rules with `RegisterBuiltinComponentLowering` or `RegisterBuiltinTraitLowering`. Any
other rule goes through `RegisterComponentLowering` or `RegisterTraitLowering`, and its emitted traits
count. An entry that reads as a registered key is read as that key and never refused as ambiguous:
it is that key as written, or in the canonical form of the version, whichever way the key is
spelled. An entry that resolves to a declared
Trait Kind, by its full identity or its short name, is read as the key the engine keeps that Kind
under, so `metadata.launcher.gokure.dev@v1` (in any spelling of the version) acts as `metadata` in
all three lists (go-kure/launcher#1931). An entry `name@version` that resolves to nothing is
compared in the canonical form of the version (`x@v1` is `x@v1.0.0`); a plain entry that resolves
to nothing, and an entry that is not a valid type identity, is compared as written. An entry that
names a Trait Kind declared identity-only any way but by its full identity (its short name, its name
with no version, its registered key where that is not its full identity, or a short name it shares
with another Kind) is refused as a
policy error naming the identity to write. An entry that is ambiguous between declared Trait Kinds
(a short name two Kinds share, a qualified name with several versions) is refused as a policy
error naming each candidate, because it would match nothing.

## Capability system

Removed (go-kure/launcher#2074): a Cluster Profile gives a platform value only through a class,
see [Classes of the Cluster Profile](#classes-of-the-cluster-profile).

## Classes of the Cluster Profile

See [Policy defaults and classes](/site/content/api-reference/oam/policy-and-capability.md#classes-of-the-cluster-profile).

A refusal for a class the Cluster Profile does not give is an `*oam.MissingClassError`, which
`errors.Is(err, oam.ErrMissingClass)` matches: `Kinds` are the class types asked for, `Name` the
alias or class name, and its text is the refusal's own. A rule or handler marks its own with
`NewMissingClassError`, and a handler reads the alias a trait wrote with `Trait.ClassAlias`
(go-kure/launcher#2139; details under
[Classes of the Cluster Profile](/site/content/api-reference/oam/policy-and-capability.md#classes-of-the-cluster-profile)).

Some refusals carry help for a person beside their text, which `errors.HelpOf` of `pkg/errors`
reads: how to repair it and a list to choose from, such as the hosts a class accepts, the classes
with what each serves, or the API to add to the profile. A `TransformError` of a property check also
names its `Component` and `Trait`. The error's text is the same with and without it.

What the handler of a written trait refuses, and a warning about it, names the type the author wrote,
which is also `TransformError.Trait`. Where a rule lowered the trait to another type, the refusal names
both, as `trait "expose" (built as "ingress")`: a property in it can be one of either.

`OpenProfilePoints(data)` reads a platform file and returns what a build would miss in it, the list
`kurel profile check` prints (go-kure/launcher#2299): what the file leaves incomplete, and what it
does not offer at all (`ProfileOpenPoint.NotOffered`), each with the line, what a build does without
it, and the places that can take it (`Fixes`, with the line of a `#` suggestion where the file has
one). It refuses what `ParseClusterProfile` refuses and nothing else. Without a ClusterIssuer a build
asks for no certificate for an Ingress; an annotation of the package may still name an issuer.
`ProfileFieldLine(data, "spec.classes[1].serves")` is the line a refusal's field is written on.
A fix whose `#` line stands below `##` lines that say `(example)` has `Example` set (words of
`serves` apart), and so does a fact below a `#facts:` line with such lines above it: its value is
not the cluster's.
A fix that asks for nothing of the cluster's, such as `default: true`, has `Exact` set.
`ProfileOpenPoint.Switches` are the ways the `#` lines of an entry are switched on.

`WriteProfileFixes(data, fixes)` returns the file with each fix written, the lines it wrote
(`ProfileEdit`), and every other byte as it was, for `kurel profile tune` (go-kure/launcher#2300). A
fix with a line has its `#` removed and its `YAML` written there; one without a line replaces the
value of its key or adds a line, below a `spec:` line it adds where the file has no `spec` key and
can take one: a root written as a block, with no `<<` key and no document marker below it.
`ProfileFix.With(value)` is the fix writing another value, `Key` the name it is written under and
`TakesValue` false for a line that only opens a block. It refuses where the file would then say more
than the fixes write, and gives `ErrProfileByHand` where the place cannot be written safely. It does
not ask whether a build takes the result. `UndoProfileFixes` takes fixes out again.
`CheckProfileLineEnds` refuses a file with a line end other than LF or CRLF.

A trait handler that cannot work without a class implements `TraitRequiredClass`:
`RequiredClass(properties)` names the class property it needs from these properties, or `""`. The
engine then refuses a profile with no class to take, naming the property. `Trait.Warnf` adds a
build warning under the component and the trait (go-kure/launcher#2076).
