# OAM Built-in Component Handlers

[![Go Reference](https://pkg.go.dev/badge/github.com/go-kure/launcher/pkg/oam/builtin/components.svg)](https://pkg.go.dev/github.com/go-kure/launcher/pkg/oam/builtin/components)

Package `components` implements `oam.ComponentHandler` for the built-in component
types. Each handler parses a typed config from a component's `properties` and
produces the corresponding Kubernetes resources via kure's builders. Handlers are
registered with the transformer in `pkg/kurel` (`NewBuiltinTransformer`), each
mapping a component `type` string to a handler implementing `CanHandle` +
`ToApplicationConfig`. Every built-in component handler also implements
`oam.PropertySchemaProvider` (`PropertySchema()`), declaring a constrained schema for its
user-facing properties so the downstream runtime can validate them before invocation. Nested
Kubernetes shapes are modeled field-by-field at full fidelity — closed objects, enums where the
API has them, and the same value validation real admission applies (ADR-036 L1: one PodSpec/
Container projection shared by every kind). Every component kind of the core Kubernetes API,
`apiservice` among them, of the Gateway API, of cert-manager (`certificate`, `issuer`,
`clusterissuer`), of External Secrets (`secretstore`, `clustersecretstore`, `externalsecret`,
`clusterexternalsecret`), of CloudNativePG and its Barman Cloud plugin (the `cnpg-` kinds), of Flux and
the Flux Operator, of Cilium, of MetalLB, of the Garage
operator (`garage-bucket`, `garage-key`), and of the Prometheus operator
(`servicemonitor`, `podmonitor`, `prometheus-probe`, `prometheusrule`, `prometheus`,
`alertmanager`, `thanosruler`), declares the fields of its
API type at every depth, with type, description and fixed value sets, derived from the linked types
(go-kure/launcher#2069); a Cilium rule's `labels` apart, which takes a string or an object per
entry. The Gateway API, cert-manager, External Secrets, CloudNativePG, Barman
Cloud, Flux, Cilium, MetalLB, Garage operator and Prometheus operator types say nothing, or not all,
about their fields, so their descriptions, and the sets launcher does not state itself, are
generated from their CRDs (`zz_generated_crd_fields.go`).
A derived schema is built once per process, and each `PropertySchema()` call returns its own copy,
so a caller may change what it receives (the copy is `oam.PropertySchema.Clone`).
A refused `secret` key is written in the refusal only where it reads as a name (ASCII
letters, digits, `.`, `-`, `_`; at most 253 characters), in the kind and in the `secret` trait
(`ValidateSecretKey`, go-kure/launcher#2080).

The data maps of `configmap` and `secret` declare no value type, and neither do the
[label, annotation and substitution maps of three Flux kinds](https://github.com/go-kure/launcher/blob/main/site/content/api-reference/oam-components/conventions.md#flux-kinds). The
derived objects stay open: an unknown key is left to the strict decode. Below a top-level
property they require the fields the kind's API requires, under an optional parent too, and a
`null` there is refused as a field left out is (see
[Required fields the published schema carries](https://github.com/go-kure/launcher/blob/main/site/content/api-reference/oam-components/conventions.md#required-fields-the-published-schema-carries)).
A value outside a fixed set is refused by the schema check. The fields a kind refuses
are not declared. Only genuine escape-hatch fields (`passthrough.object`,
`manifests`/`crd` inline content), the Helm `values` and `secretValues` trees, whose keys are
the chart's, and key→value maps whose keys are data (`nodeSelector`, `resources.requests`/`limits`) are left open by design. `oci`'s three
source references and each `helm` `valuesFrom` entry are published with the fields of the kind
they are passed to (see
[Launcher's own types](https://github.com/go-kure/launcher/blob/main/site/content/api-reference/oam-components/conventions.md#launchers-own-types)).
The `probes`, `lifecycle` and `volumes`
of `webservice`, `worker` and `role-deployment` declare every field a document may write below
them; their objects stay open, and the parser refuses an unknown key (see
[Workload types](https://github.com/go-kure/launcher/blob/main/site/content/api-reference/oam-components/conventions.md#workload-types)). The
`volumeMounts` and `volumeDevices` items inside an `initContainers`/`sidecars` entry
(go-kure/launcher#1172 closed the first), and a sidecar's `ports` items (go-kure/launcher#660), are
closed, and so is the four-key `affinity` shorthand: its schema declares the four keys and
no other, and since go-kure/launcher#790 its parser refuses any other key too. The
`initContainers`/`sidecars` entries themselves are closed (go-kure/launcher#321, see "Common
config"). The raw `corev1` `affinity` of the raw kinds is
a different schema and is not part of that gap — it is the upstream type. (The `deployment`,
`statefulset`, `daemonset`, `job`, `cronjob`, `replicaset` and `pod` kinds carry no hand-modeled
schema: each decodes its whole spec into the upstream type, and only `webservice` and `worker`
are reshaped.) The
Flux kinds, `helmrelease` and `fluxcd-kustomization` among them, decode the whole property map
strictly into their spec type the same way, refusing an unknown or wrongly typed key at any
depth (see their entries under "Per-type highlights"). Every property
(including nested object fields and array item
schemas at every depth) carries a `Description`, surfaced in the downstream runtime's generated Handler API
Reference.

Every built-in component handler and component lowering rule implements
`oam.ContractDescriber` (go-kure/launcher#789): family is the component type, version is
`builtin.ContractVersion` (`v1alpha1`) and none is deprecated.
Only `postgresql` declares `Prerequisites`: what its `backup` and `recovery` need in the
cluster (see its entry under "Per-type highlights"). It is also the only one that declares
`Readiness` (go-kure/launcher#1144), one entry for each kind it lowers into, each signal read
from the status type of the CloudNativePG v1.30.1 or Barman Cloud plugin v0.15.1 module go.mod
pins (nothing checks it against a live resource). A consumer's naming hook can answer another
name for any kind:

| Kind | Named | Signal | Generic check |
|------|-------|--------|---------------|
| `postgresql.cnpg.io` `Cluster` | the component name, or `clusterObjectName` | condition `Ready` (`ClusterStatus.Conditions`) | judges it |
| `barmancloud.cnpg.io` `ObjectStore` | the component name, or `backup.objectStoreObjectName`; `<component>-recovery-source` for an inline `recovery.source.objectStore` | none: `ObjectStoreStatus` holds only a backup history | cannot judge |
| `postgresql.cnpg.io` `Pooler` | `<component>-pooler`, or `poolerName` | `status.phase` is `active` (`PoolerStatus.Phase`) | cannot judge |
| `postgresql.cnpg.io` `Database` | `<component>-<database>`, or `databases[].objectName` | `status.applied` is `true` (`DatabaseStatus.Applied`) | cannot judge |
| `postgresql.cnpg.io` `ScheduledBackup` | `<component>-<schedule>` | none: `ScheduledBackupStatus` holds schedule times and an error | cannot judge |

The rules (`webservice`, `worker`, `helm`, `postgresql`, `oci`, and the six types of the derived-defaults
table) also implement `oam.LoweringTargetDeclarer`, naming every type they lower into:

| Rule | Components | Traits | Policies |
|------|------------|--------|----------|
| `webservice` | `role-deployment`, `service`, `serviceaccount` | `topology-spread`, `pvc` | |
| `worker` | `role-deployment`, `serviceaccount` | `topology-spread`, `pvc` | |
| `helm` | `helmrelease`, `helmtemplate`, `helmrepository`, `ocirepository`, `gitrepository`, `bucket` | `configmap`, `secret` | |
| `postgresql` | `cnpg-cluster`, `cnpg-objectstore`, `cnpg-pooler`, `cnpg-database`, `cnpg-scheduledbackup` | | `dependency`, `placement` |
| `oci` | `ocirepository`, `fluxcd-kustomization` | | |
| `tls-certificate`, `hardened-cronjob`, `hardened-daemonset`, `hardened-deployment`, `hardened-job`, `hardened-statefulset` | the one kind each is named for | | |

`Transformer.Seal`, which every transform runs first, refuses a registry that holds a rule
without all of its targets, whatever the document: `registry incomplete: lowering rule
component/webservice@v1alpha1 lowers into Component Kind "service", which is not registered`.
**Breaking library change**: a consumer that registers one of these rules with only the
handlers its own documents reach (a `postgresql` without the pooler, say) now fails at the
first transform, and registers the rest. See Contract metadata in
[`pkg/oam`](https://pkg.go.dev/github.com/go-kure/launcher/pkg/oam).

`webservice` and `worker` also implement `oam.LoweringKeyDeclarer`: for every key of their
schema, where its value lands in the members, which is where the provenance report speaks.
Which keys the rule forwards is one decision the map and the rule share (`roleKeys` in
`role_keys.go`), so they cannot disagree on it. The places of the keys the rule evaluates
itself are a table beside it, held to the rule by tests. Every key not listed lands unchanged at the same key of the
`role-deployment` member (the type `webservice` and `worker` lower into, go-kure/launcher#1629):

| Key | Lands at | Unchanged |
|-----|----------|-----------|
| `port` (`webservice`) | `role-deployment` `ports[0].containerPort`, `service` `ports[0].port` | no |
| `affinity` | `role-deployment` `affinity`, as a Kubernetes affinity | no |
| `volumes` | `role-deployment` `volumes`, and a `pvc` trait on it for each claim a volume generates | no |
| `topologySpread` | the `topology-spread` trait on `role-deployment`, which holds no property | no |
| `serviceAccountObjectName` | `role-deployment` `serviceAccountName`: the pods run as the account under the name it was given | no |
| `deploymentObjectName`, `serviceObjectName` (`webservice`) | no place: they name objects | |

A `worker` with an authored `serviceAccountName` emits its `role-deployment` alone, and the report
then names no member: the same places are read under the plain owner. `oci` publishes a
map too: its rule has no loop over its schema, so the places are declared beside the code
that builds its two members (`oci_keys.go`) and held to what the rule emits by a test that
authors every key. The access keys of `source` are listed once, in the slice the schema
and the map both read; the lowering names each of them again.
`helm` publishes one (`helm_keys.go`) whose places are conditional on `delivery`, some
also on `valuesMode`: the forwarded keys come from the slices the rule forwards and
refuses with, and the rest are declared beside it. The report names the `helmrelease` or
`helmtemplate` with no member, so its places are read under the plain owner. `postgresql`
publishes one (`postgresql_keys.go`) whose places are declared beside the builders of its
members; the table is under
[Lowering keys](/site/content/api-reference/oam/schemas-and-contract.md#lowering-keys).
The map says where to read, never which source supplied the value: an omitted `port` and an authored one are both `rendered` at
`ports[0].containerPort`, and no report tells them apart: whether the author wrote such a
key is read from the document.

Each of these types also publishes its plain owner, the member emitted under the
component's own name in every document (`Transformer.ComponentPlainOwners()`, declared by the
rule's `PlainOwners()` beside its `LoweringKeys()`): `role-deployment` for `webservice` and
`worker`, `fluxcd-kustomization` for `oci`, `cnpg-cluster` for `postgresql`, and for `helm`
the `helmrelease`, or the `helmtemplate` under `delivery: template`. It is the member's name
that is meant: an `objectName` can name the object it generates otherwise. An entry that the
report gives under the component's own name with no member is read under this member; a
member emitted under another name (a generated source, a Pooler, a database) is a component
of its own and the report speaks of it by that name. The table is under
[The plain owner](/site/content/api-reference/oam/schemas-and-contract.md#the-plain-owner).

## Traits a lowering rule forwards

A rule that emits several components decides which of them carries each authored trait,
and a trait acts where it is carried: on that member's objects, or on the bundle that
member's group is applied in. The rules of this package forward by what a trait covers
(go-kure/launcher#794, item 8):

- **A trait that covers every object the component generates** (`prune-protection`,
  `force-replace`: a delivery intent on the application of the member that carries it)
  goes to every member the rule emits for that component: each member of `webservice`
  and `worker`, the Kustomization and the own source of `oci`, the Cluster and every
  other member of `postgresql`. A source `helm` generates, and a source several `oci`
  components share, belongs to the document and carries no trait.
- **A trait that stamps labels and annotations on every object** (`metadata`,
  go-kure/launcher#1912) goes to every member of `webservice` and `worker`, to the Cluster and every
  other member of `postgresql`, and to the Kustomization and the own source of `oci`
  (`oam.IsObjectWideTrait`), so the Deployment, the Service
  and the ServiceAccount of a `webservice` each carry them. Its `podMetadata` applies to the
  members that run pods, and so does the workload property that names its pod (go-kure/launcher#2023): a
  member that runs none (the Service, the ServiceAccount, an `oci`
  source) receives the trait without either (`oam.TraitWithoutPodMetadata`), and is not refused; the
  Kustomization of `oci` carries the trait as authored, so a `podMetadata` on an `oci` component
  is refused there. On `postgresql`
  the Cluster keeps the trait as written, `podMetadata` included, and every other member receives it
  without. An object-wide trait that a trait rule emits on one member, as a trait document's carrier
  trait does, reaches every other member too (go-kure/launcher#2303, go-kure/launcher#2308), so it
  covers what the written trait covers.
- **A trait that configures how a bundle is delivered** (`fluxcd-patches`,
  `fluxcd-postbuild`: not built in; a consumer that delivers through Flux registers
  them) goes to one member per bundle, never to two members of one group, so its
  handler sees it once per bundle. `webservice`, `worker` and an `oci` with its own
  source emit one same-name sibling group, which is one bundle: the `role-deployment` member
  carries the trait for the first two, the Kustomization for the third. `helm`, and an
  `oci` on a shared source, emit one component beside the source, and that component
  carries it.
- **Any other trait** goes to the one member whose objects or contracts it acts on; each
  rule's entry under "Per-type highlights" says which. `webservice` forwards `monitoring`
  to its `service` member with the routing traits, since the trait scrapes the Service by
  its port name; `worker` has no Service, so the trait stays with its `role-deployment`
  and scrapes the pods (go-kure/launcher#1736).

**A rule whose members can land in different groups forwards a bundle trait only where
it can tell the groups, and refuses the document where it cannot.** Groups are computed
after lowering has settled, so a rule cannot ask which bundle a member will be applied
in. Applying a forwarded trait once per resulting bundle, whatever the grouping turns out
to be, is not offered: it would have to happen in the engine, after grouping, and the
refusal was kept instead.

`postgresql` is the one built-in case. Its Cluster carries every authored trait. Unless
the document orders its components (a `dependency` policy with a rule), the other
members stay in the Cluster's bundle, which the Cluster's copy configures. When it
does, the Pooler, the Databases and the ScheduledBackups are ordered after the Cluster, wait for nothing else
and are placed where it is, so they share one later group, and the first of them carries
a second copy for that group's bundle. A policy of the document that orders or places
one of those members on its own (a `dependency` rule or a `placement` whose `component`
is a generated name) could move it to a group neither copy reaches, so a document that
authors one of the two traits on the `postgresql` component and holds such a policy is
refused, with this cause:

```text
trait "fluxcd-patches" configures the bundle of every object this component generates, but placement policy "pooler-last" names "db-pooler", a component generated for it, on its own: that component could be applied in a bundle the trait does not reach; name "db" in the policy instead, or remove the trait
```

A policy that makes another component wait for a member separates nothing and is left
alone. A rule an extension registers owes the same: one copy per bundle where the
members provably share a group, a refusal naming the trait and the policy where a
document could separate them.

## How to read the wrong-type notes below

This document states wrong-type handling **per field**, and makes no blanket
guarantee across the package. Where a field says a present-but-wrong-type value
is rejected, that is a claim about the helper named beside it —
`parseStringField`, `parseBoolField`, `parseInt32Field`, `parseInt64Field`,
`parseObjectField`, `parseStringList` — each of which reports presence
separately from value and returns an error naming the field. A parser that
does not use one of those helpers may still reject a wrong type on its own —
several do, with their own error — so its behavior is left unspecified here.
Some fields may still fall through a bare type assertion and silently
discard a wrongly typed value instead of erroring. The shared
`parseAffinity`'s four sub-fields (`enablePodAntiAffinity`, `topologyKey`,
`podAntiAffinityType`, `nodeSelector`) were the documented example until
go-kure/launcher#452 moved them onto the helpers; the absence of a named
example is not a claim that none remain. Do not generalize a rejection note
from one field to its neighbours: adjudicate against the parser that actually
reads it.

## Higher-level types over a kind

A kind component keeps no launcher opinion, so a default that follows from the component belongs to a
higher-level type built on the kind (go-kure/launcher#1631; the design is
`docs/oam/design-derived-defaults.md`). One table holds every row and one rule, `DerivedDefaultsRule`,
applies the rows of its type: it fills each row's field when the author left it out (an absent key and a
null both count), and emits the kind component under the component's own name. The kind then parses what
the rule wrote, so its checks, its environment policy and its bounds apply unchanged, and the published
schema is the kind's with the row's field optional and described. The object name (`objectName`, and the
Naming hook), the endpoints and the outputs are the kind's, and the two queries are prepared as the engine
prepares them for the kind: `objectName` is read as a name, and `labels` and `annotations` are checked
(`oam.ReadObjectMetadata`), so a value the kind's query refuses is refused by the type's.

A type takes a role name of its own, so the plain kind keeps its short name and its meaning: `certificate`
still requires `secretName`. A row fills only where every parent map on its path is authored, and it
addresses a map path in the grammar of `ParsePodSpecPath`, from the root of the emitted object, as the
field markers of a component definition do. The one guard, `unless the pod names a service account`, reads
the effective name: `serviceAccountName`, or the deprecated alias `serviceAccount`; a key written as `""` or
null names none. The walk and the guard read a value as the kind's decode reads it, as the JSON it serializes
to: a Go caller's named map type is walked as a map, and a named string type holding `""` names none. A filled path is reported as `builtin` in the provenance report, with the reference
`<type>.<path>`, and a value the author wrote as `copied` from `authored`, with the rule as its reference. The rule
returns `true` from `EmitsAuthoredComponents` (`oam.AuthoredComponentEmitter`), so the engine treats the kind
component it emits as the kind's own authored component: the kind's class fill (a StatefulSet claim
template takes the Cluster Profile's default storage class) and its authored checks run as they do on the kind. The table, generated from the rows
(`DerivedDefaultsTable`, held equal to this text by a test):

<!-- BEGIN GENERATED: derived-defaults (source: derivedTypes in derived_defaults.go) -->
| Type | Builds on | Path | Value | Class |
|---|---|---|---|---|
| `tls-certificate` | `certificate` | `spec.secretName` | the component name followed by "-tls" | derived |
| `hardened-deployment` | `deployment` | `spec.template.spec.automountServiceAccountToken` | false, unless the pod names a service account (serviceAccountName or the alias serviceAccount) | constant |
| `hardened-statefulset` | `statefulset` | `spec.template.spec.automountServiceAccountToken` | false, unless the pod names a service account (serviceAccountName or the alias serviceAccount) | constant |
| `hardened-daemonset` | `daemonset` | `spec.template.spec.automountServiceAccountToken` | false, unless the pod names a service account (serviceAccountName or the alias serviceAccount) | constant |
| `hardened-job` | `job` | `spec.template.spec.automountServiceAccountToken` | false, unless the pod names a service account (serviceAccountName or the alias serviceAccount) | constant |
| `hardened-cronjob` | `cronjob` | `spec.jobTemplate.spec.template.spec.automountServiceAccountToken` | false, unless the pod names a service account (serviceAccountName or the alias serviceAccount) | constant |
<!-- END GENERATED: derived-defaults -->

A constant row changes what a document that uses its type builds, and nothing else: no document that
writes a plain kind builds differently. The five `hardened-*` types are the constant of the
service-account token the raw workload kinds stopped writing (go-kure/launcher#1629), on a type of its own.
`Transformer.TypeCatalog` lists each type with its qualified name and its level (`base` for a kind,
and for `manifests` and `helmtemplate`, which their handlers build directly, composing no other component
type; `composite` for a type like these, `webservice` or `postgresql`).

## Component types

| `type` | Produces | Summary |
|--------|----------|---------|
| `alertmanager` | Alertmanager | Kind-named Prometheus operator Alertmanager: the whole `AlertmanagerSpec`, strictly decoded; no top-level field is required. The operator runs the pods: what the spec says of them (`image`, `replicas`, `resources`, storage, `containers`, `initContainers`, `volumes`, `securityContext`, `hostNetwork`) is held to the environment policy as a workload's is, and the deprecated `baseImage`, `tag` and `sha` are not in the schema, and are refused when not empty (an empty one writes nothing where the properties are not first validated against the schema, which refuses all three). The replica count and memory request the operator fills where they are unset are held, not written. An image the operator chooses, for `alertmanager` or one of its two reloaders, is refused under a policy with allowed registries. A `containers` patch of `alertmanager` that renames the web port is refused while a liveness or readiness probe the operator writes still names `portName`, whether the name then sits on no port or on a port of another number than 9093, which the probe reaches in place of the web port. An `httpGet` or a `tcpSocket` of the patch's own naming `portName` is refused where no port of the container has it, on any of the three probes and under `listenLocal` too. Without a `serviceName`, the Service the operator creates targets the `portName` (default `web`), `mesh-tcp` and `mesh-udp` ports by name, so each name must resolve, over every container of the pod in order and over ports of the Service port's protocol only, to port 9093, 9094/TCP and 9094/UDP (only the mesh ports where `listenLocal` is set); a name that resolves to no port or to another number is refused (go-kure/launcher#2044). `web.corsOrigin` (read from Alertmanager 0.34.2) and `autoGomemlimit.enabled`, true or false, (0.35.0) are refused below their versions. `autoGomemlimit.ratio` or `.refreshInterval` without `enabled: true` is refused at every version, as the operator passes neither then. `web.corsOrigin` is written as authored, and a regular expression such as `.*` admits every origin. No capability is required — see below. |
| `apiservice` | APIService | Kind-named APIService: the whole `APIServiceSpec`, strictly decoded; `group`, `version`, `groupPriorityMinimum` and `versionPriority` are required, and a `service` names its `namespace` and `name`. The object must be named `<version>.<group>`, by the component's name or `objectName`. It hands a group and version of the API to the Service it names, which is not resolved at build. Cluster-scoped; only the environment policy's object kind rules apply — see below. |
| `artifactgenerator` | ArtifactGenerator | Kind-named Flux ArtifactGenerator: the whole `ArtifactGeneratorSpec`, strictly decoded; `sources`, each with its `alias`, `kind` and `name`, and `artifacts`, each with its `name` and a `copy` of `from` and `to`, are required. A source may be one of another namespace, whose content the generator copies into its artifacts, and an artifact may be written into another namespace, checked only against the RBAC of the account `serviceAccountName` names; launcher gates neither. The API's expression rules are not checked, and `managedNamespaces` is refused. No environment policy applies — see below. |
| `backendtlspolicy` | BackendTLSPolicy | Kind-named Gateway API BackendTLSPolicy: the whole `BackendTLSPolicySpec`, strictly decoded; at least one of `targetRefs`, and `validation` with its `hostname`, are required. No capability is required and no environment policy applies — see below. |
| `bucket` | Bucket | Kind-named: the full Flux `BucketSpec`. |
| `certificate` | Certificate | Kind-named cert-manager Certificate: the whole `CertificateSpec`, strictly decoded; `secretName` and `issuerRef` with its `name` are required, and so is one name, or a `literalSubject`. A name that cert-manager's webhook refuses, or that no certificate can carry, is refused: an IP address or a URL in `dnsNames`, a `commonName` over 64 bytes, an `ipAddresses` or `emailAddresses` entry that is none, a `uris` entry that does not parse or is not ASCII, and the others that the kind's page lists (go-kure/launcher#2131). `privateKey.algorithm: MLDSA` needs cert-manager's `MLDSAPrivateKeys` feature gate, which the build cannot see. A keystore password written into the object is refused under an environment policy that forbids explicit secrets. The issuer is the author's, and no capability is required. Under a delivery whose groups wait for their Flux objects, a Certificate in a later group than a Flux object requiring its `secretName` Secret is refused (go-kure/launcher#1086). Shares its name with the `certificate` trait — see below. |
| `cilium-bgpadvertisement` | CiliumBGPAdvertisement | Kind-named Cilium BGP advertisement: the whole `CiliumBGPAdvertisementSpec` (`advertisements`, required), strictly decoded; an entry's `advertisementType` is required, and its `service`, `interface` and `selector` are held to the type. Cluster-scoped; no environment policy applies and no capability is required — see below. |
| `cilium-bgpclusterconfig` | CiliumBGPClusterConfig | Kind-named Cilium BGP cluster configuration: the whole `CiliumBGPClusterConfigSpec` (`nodeSelector`, `bgpInstances`), strictly decoded; `bgpInstances`, an instance's `name` and a peer's `name` are required. The node selector is the author's. Cluster-scoped; no environment policy applies and no capability is required — see below. |
| `cilium-bgpnodeconfigoverride` | CiliumBGPNodeConfigOverride | Kind-named Cilium BGP per-node override: the whole `CiliumBGPNodeConfigOverrideSpec` (`bgpInstances`, required), strictly decoded; an instance's `name` and a peer's `name` are required. It overrides the CiliumBGPNodeConfig of the same name: `objectName` sets that name. Cluster-scoped; no environment policy applies and no capability is required — see below. |
| `cilium-bgppeerconfig` | CiliumBGPPeerConfig | Kind-named Cilium BGP peer configuration: the whole `CiliumBGPPeerConfigSpec` (`transport`, `timers`, `authSecretRef`, `gracefulRestart`, `ebgpMultihop`, `families`), strictly decoded; no top-level field is required. Cluster-scoped; no environment policy applies and no capability is required — see below. |
| `cilium-cidrgroup` | CiliumCIDRGroup | Kind-named Cilium CIDR group: the whole `CiliumCIDRGroupSpec` (`externalCIDRs`, required), strictly decoded. A Cilium network policy refers to the group by its name: `objectName` sets that name. Cluster-scoped; no environment policy applies and no capability is required — see below. |
| `cilium-clusterwidenetworkpolicy` | CiliumClusterwideNetworkPolicy | Kind-named Cilium cluster-wide network policy: `spec`, `specs` or both (published as an `atLeastOne` group), each a Cilium rule, strictly decoded as the `cilium-networkpolicy` kind decodes them. A rule takes exactly one of `endpointSelector` and `nodeSelector`, and at least one of `ingress`, `ingressDeny`, `egress` and `egressDeny`. Cluster-scoped; no environment policy applies and no capability is required — see below. |
| `cilium-egressgatewaypolicy` | CiliumEgressGatewayPolicy | Kind-named Cilium egress gateway policy: the whole `CiliumEgressGatewayPolicySpec` (`selectors`, `destinationCIDRs`, `excludedCIDRs`, `egressGateway`, `egressGateways`), strictly decoded; `selectors`, `destinationCIDRs`, `egressGateway` and a gateway's `nodeSelector` are required. The selectors are the author's. Cluster-scoped; no environment policy applies and no capability is required — see below. |
| `cilium-loadbalancerippool` | CiliumLoadBalancerIPPool | Kind-named Cilium load balancer address pool: the whole `CiliumLoadBalancerIPPoolSpec` (`serviceSelector`, `allowFirstLastIPs`, `blocks`, `disabled`), strictly decoded; no top-level field is required. The Service selector is the author's. Cluster-scoped; no environment policy applies and no capability is required — see below. |
| `cilium-localredirectpolicy` | CiliumLocalRedirectPolicy | Kind-named Cilium local redirect policy: the whole `CiliumLocalRedirectPolicySpec` (`redirectFrontend`, `redirectBackend`, `skipRedirectFromBackend`, `description`), strictly decoded; the frontend, the backend, its selector and its ports are required, and the frontend takes exactly one of `addressMatcher` and `serviceMatcher`. Namespaced; no environment policy applies and no capability is required — see below. |
| `cilium-networkpolicy` | CiliumNetworkPolicy | Kind-named CiliumNetworkPolicy: its `spec` (one rule) and `specs` (a list of rules), each the whole Cilium rule, strictly decoded. At least one is required, published as an `atLeastOne` group; each rule needs an `endpointSelector` and an entry in `ingress`, `ingressDeny`, `egress` or `egressDeny`, and `nodeSelector` is refused. An authored object, not the `cilium-networkpolicy` trait; no environment policy applies — see below. |
| `cilium-nodeconfig` | CiliumNodeConfig | Kind-named Cilium per-node configuration: the whole `CiliumNodeConfigSpec` (`defaults`, `nodeSelector`, both required), strictly decoded. The keys and values of `defaults` are written as authored. Namespaced; no environment policy applies and no capability is required — see below. |
| `clusterexternalsecret` | ClusterExternalSecret | Kind-named External Secrets Operator ClusterExternalSecret: the whole `ClusterExternalSecretSpec`, strictly decoded; `externalSecretSpec` is required, with what an `externalsecret` requires and what it refuses of a `target.manifest` under the environment policy. Cluster-scoped; no capability is required — see below. |
| `clusterissuer` | ClusterIssuer | Kind-named cert-manager ClusterIssuer: the `IssuerSpec` of `issuer`, strictly decoded, and its policy check. Cluster-scoped. No capability is required — see below. |
| `clusterrole` | ClusterRole | Kind-named RBAC ClusterRole: the object's own fields (`rules`, `aggregationRule`), strictly decoded; a rule's `verbs` are required, and either its `apiGroups` and `resources` or its `nonResourceURLs`; an `aggregationRule` needs a selector. Cluster-scoped. **Ungated: no capability and no environment-policy check restricts what a role grants** — see below. |
| `clusterrolebinding` | ClusterRoleBinding | Kind-named RBAC ClusterRoleBinding: the object's own fields (`subjects`; `roleRef`, required with its `kind` and `name`), strictly decoded; a subject's `kind` and `name` are required, and a ServiceAccount subject's `namespace`. Cluster-scoped. **Ungated: no capability and no environment-policy check restricts what a role grants** — see below. |
| `clustersecretstore` | ClusterSecretStore | Kind-named External Secrets Operator ClusterSecretStore: the `SecretStoreSpec` of `secretstore`, strictly decoded, and its policy check. Cluster-scoped. No capability is required — see below. |
| `cnpg-backup` | CNPG Backup | Kind-named CloudNativePG Backup: the whole `BackupSpec`, strictly decoded; `cluster.name` is required. A one-shot request with a spec the API never lets change: a backup that recurs is a `cnpg-scheduledbackup`. Namespaced; no environment policy applies and no capability is required — see below. |
| `cnpg-cluster` | CNPG Cluster | Operator-CR kind component: the whole `postgresql.cnpg.io/v1` `ClusterSpec`, strictly decoded, with no launcher opinions — see below. A `certificates.serverAltDNSNames` entry that is neither a DNS name nor an IP address is refused (go-kure/launcher#2131). The operator writes an IP address as a DNS name: PostgreSQL's client library (libpq) matches it, a Go client does not. |
| `cnpg-clusterimagecatalog` | CNPG ClusterImageCatalog | Kind-named CloudNativePG cluster-wide image catalog: the same `ImageCatalogSpec`, strictly decoded, and the same policy check and tag rule. Cluster-scoped. No capability is required — see below. |
| `cnpg-database` | CNPG Database | Operator-CR kind component: the whole `DatabaseSpec`, strictly decoded — see below. |
| `cnpg-databaserole` | CNPG DatabaseRole | Kind-named CloudNativePG DatabaseRole: the whole `DatabaseRoleSpec`, strictly decoded; `cluster.name` and `name` are required, and the names the CRD reserves, `ensure: absent`, a password Secret beside `disablePassword: true`, an enabled client certificate without `login: true` and a `password` block that breaks a rule of the CRD are refused. It holds no password value: `passwordSecret` names a Secret, and `password` says how the operator manages one. Namespaced; no environment policy applies and no capability is required — see below. |
| `cnpg-imagecatalog` | CNPG ImageCatalog | Kind-named CloudNativePG image catalog: the whole `ImageCatalogSpec` (`images`, required, and `componentImages`), strictly decoded; an image's `image` and `major` and a component image's `key` and `image` are required. Every image the catalog names is held to the environment policy's allowed registries and, with or without a policy, to the tag rule (a tag or a digest, no `:latest`). Namespaced; no capability is required — see below. |
| `cnpg-objectstore` | Barman Cloud ObjectStore | Operator-CR kind component: the whole `barmancloud.cnpg.io/v1` `ObjectStoreSpec`, strictly decoded — see below. |
| `cnpg-pooler` | CNPG Pooler | Operator-CR kind component: the whole `PoolerSpec`, strictly decoded — see below. |
| `cnpg-publication` | CNPG Publication | Kind-named CloudNativePG Publication: the whole `PublicationSpec`, strictly decoded; `cluster.name`, `name`, `dbname` and `target` are required, and the target publishes all tables or a list of objects, not both. Namespaced; no environment policy applies and no capability is required — see below. |
| `cnpg-scheduledbackup` | CNPG ScheduledBackup | Kind-named CloudNativePG ScheduledBackup: the whole `ScheduledBackupSpec`, strictly decoded; `schedule` and `cluster.name` are required. The schedule is the operator's to read. Namespaced; no environment policy applies and no capability is required — see below. |
| `cnpg-subscription` | CNPG Subscription | Kind-named CloudNativePG Subscription: the whole `SubscriptionSpec`, strictly decoded; `cluster.name`, `name`, `dbname`, `publicationName` and `externalClusterName` are required. Namespaced; no environment policy applies and no capability is required — see below. |
| `configmap` | ConfigMap | Kind-named ConfigMap: `data`, `binaryData`, `immutable`. A workload reads it through a `configMap` volume or `envFrom` — see below. |
| `crd` | CustomResourceDefinition(s) | CRDs from `inline`/`url`; rejects non-CRD docs. |
| `cronjob` | CronJob | Kind-named CronJob: the whole `CronJobSpec`, strictly decoded; `schedule` and `jobTemplate` are required and the pod is `jobTemplate.spec.template.spec` (go-kure/launcher#1629). It fills no default and adds only the selector labels on the pod template — see below. |
| `csidriver` | CSIDriver | Kind-named CSIDriver: the whole `CSIDriverSpec`, strictly decoded. Cluster-scoped, and the object's name (the component's, or its `objectName`) is the driver's name; no environment policy applies — see below. |
| `daemonset` | DaemonSet | Kind-named DaemonSet: the whole `DaemonSetSpec`, strictly decoded; `template` is required, and a `selector` left out is derived from the selector labels. The pod template is held to what the `pod` kind holds its spec to, less `activeDeadlineSeconds`, and it gains the selector labels; the template is held to environment policy, no default filled (go-kure/launcher#1629). Emits no Service. Declares one endpoint per port of `template.spec.containers[0]`. Breaking: the reshaped form is gone from the kind — see below. |
| `deployment` | Deployment | Kind-named Deployment: the whole `DeploymentSpec`, strictly decoded; `template` is required, and a `selector` left out is derived from the selector labels. The pod template is held to what the `pod` kind holds its spec to, less `activeDeadlineSeconds`, and it gains the selector labels; `replicas` and the template are held to environment policy, no default filled (go-kure/launcher#1629). A `scaler` builds it without `spec.replicas`. Declares one endpoint per port of `template.spec.containers[0]`. Breaking: the reshaped form moved to `webservice` and `worker` — see below. |
| `endpointslice` | EndpointSlice | Kind-named EndpointSlice: the object's own fields (`addressType`, required; `endpoints`; `ports`), strictly decoded; an endpoint's `addresses` are required. It belongs to a Service through the `kubernetes.io/service-name` label, authored under `labels` as a literal that does not follow a Service's `objectName`. Namespaced; no environment policy applies and no capability is required — see below. |
| `externalsecret` | ExternalSecret | Kind-named External Secrets Operator ExternalSecret: the whole `ExternalSecretSpec` (`secretStoreRef`, `target`, `refreshPolicy`, `refreshInterval`, `syncWindows`, `data`, `dataFrom`), strictly decoded; no top-level field is required. The store is the author's. The environment policy reaches one field: a `target.manifest` of a kind the policy checks is refused. No capability is required. Under a delivery whose groups wait for their Flux objects, an ExternalSecret in a later group than a Flux object requiring its target Secret is refused, unless `creationPolicy` is `Merge` or `None`, a `target.manifest` is set, or the document holds that Secret by the Flux object's group (go-kure/launcher#1086). The collision checks refuse a Secret the document carries under the target name when `creationPolicy` is unset, `Owner` or `Orphan` and no `target.manifest` is set (go-kure/launcher#2157). Beside the `external-secret` trait — see below. |
| `fluxcd-alert` | Alert | Kind-named Flux Alert: the whole `AlertSpec`, strictly decoded; `providerRef` with its `name` and `eventSources`, each with its `kind` and `name`, are required. A source may name the objects of another namespace, and nothing gates it. No environment policy applies — see below. |
| `fluxcd-kustomization` | Kustomization | Kind-named: the full Flux `KustomizationSpec`, against an existing source; what `oci` lowers to beside an `ocirepository` (`OCIRule`, see below). An authored Flux object, not how an application is delivered. Under a delivery whose groups wait for their Flux objects, a component of a later group making the source its `sourceRef` names is refused (go-kure/launcher#1088). |
| `fluxcd-provider` | Provider | Kind-named Flux Provider: the whole `ProviderSpec`, strictly decoded; `type` is required, and of an authored Secret reference its `name`. A user or a password in `address` is refused under every policy and under none, and an `address` that is itself the credential under a policy that forbids explicit secrets; the host is written as authored, and nothing gates `serviceAccountName` — see below. |
| `fluxcd-receiver` | Receiver | Kind-named Flux Receiver: the whole `ReceiverSpec`, strictly decoded; `type` and `resources`, each with its `kind` and `name`, are required, and of an authored `secretRef` its `name`. A resource without `apiVersion` is refused unless its kind is one the notification controller gives a default version (`Bucket`, `GitRepository`, `HelmChart`, `HelmRepository`, `OCIRepository`, `ImageRepository`, `ArtifactGenerator`; go-kure/launcher#984), and the refusal names the kind's own apiVersion for a kind the API's `kind` enum admits (go-kure/launcher#1010). The Receiver opens an inbound path on the notification controller, and a resource may name the objects of another namespace; nothing gates either. The API's expression rules are not checked. No environment policy applies — see below. |
| `garage-bucket` | GarageBucket | Kind-named Garage operator bucket: the whole `GarageBucketSpec`, strictly decoded; `clusterRef.name` is required, and what the operator's own validation refuses of a new object is refused. No capability is required and no environment policy applies. As the operator's chart installs it, it needs cert-manager — see below. |
| `garage-key` | GarageKey | Kind-named Garage operator access key: the whole `GarageKeySpec`, strictly decoded, checked as `garage-bucket` is. The operator writes the credentials into a Secret. An inline imported secret access key and `secretTemplate.additionalData` are refused under an environment policy that forbids explicit secrets. No capability is required — see below. |
| `gateway` | Gateway | Kind-named Gateway API Gateway: the whole `GatewaySpec`, strictly decoded; `gatewayClassName` and `listeners` are required, and of a listener its `name`, `port` and `protocol`. It is not the Gateway a class names for the `httproute` trait. No capability is required and no environment policy applies — see below. |
| `gatewayclass` | GatewayClass | Kind-named Gateway API GatewayClass: the whole `GatewayClassSpec` (`controllerName`, required, `parametersRef` and `description`), strictly decoded. Cluster-scoped. No capability is required and no environment policy applies — see below. |
| `gitrepository` | GitRepository | Kind-named: the full Flux `GitRepositorySpec`. |
| `grpcroute` | GRPCRoute | Kind-named GRPCRoute: the whole `GRPCRouteSpec` (`parentRefs`, `useDefaultGateways`, `hostnames`, `rules`), strictly decoded, on the `httproute` kind's recipe: nothing required or filled, no NetworkPolicy allow rule and no environment policy — see below. |
| `hardened-cronjob` | CronJob | Composite type over the `cronjob` kind: the kind's whole schema and checks, plus one default: the pod's `automountServiceAccountToken` is `false` when the pod names no service account. See "Higher-level types over a kind". |
| `hardened-daemonset` | DaemonSet | Composite type over the `daemonset` kind, with the service-account token default of `hardened-cronjob`. See "Higher-level types over a kind". |
| `hardened-deployment` | Deployment | Composite type over the `deployment` kind, with the service-account token default of `hardened-cronjob`. See "Higher-level types over a kind". |
| `hardened-job` | Job | Composite type over the `job` kind, with the service-account token default of `hardened-cronjob`. See "Higher-level types over a kind". |
| `hardened-statefulset` | StatefulSet | Composite type over the `statefulset` kind, with the service-account token default of `hardened-cronjob`. See "Higher-level types over a kind". |
| `helm` | via `helmrelease` (+ a values `configmap` trait, a `secretValues` `secret` trait) + a generated `helmrepository`/`ocirepository`/`gitrepository`/`bucket`, or via `helmtemplate` | Role-named Helm component: Flux (`flux`) or client-side `template` delivery. Lowered to the kind-named terminals (`HelmRule`), sharing one generated source per content identity within a document. `endpoints` declares the pods the chart renders (see "Declared endpoints of a chart" below). `secretValues` declares `explicit-secret` in `boundedBy` under both deliveries; under `delivery: template` `values` is bounded as `helmtemplate`'s is. See below. |
| `helmchart` | HelmChart | Kind-named: the full Flux `HelmChartSpec`, a chart from an existing source. Not the composite removed under this name (go-kure/launcher#350); that is `helm`. Under a delivery whose groups wait for their Flux objects, a component of a later group making the source its `sourceRef` names is refused (go-kure/launcher#1088). |
| `helmrelease` | HelmRelease | Kind-named: the full Flux `HelmReleaseSpec`, against an existing source, or an OCI chart helm-controller fetches itself (`chart.kind: OCIRepository`). Under a delivery whose groups wait for their Flux objects, a component of a later group making the source its `chartRef` or its chart template's `sourceRef` names is refused (go-kure/launcher#1088). Beside the Flux fields it takes launcher's own `endpoints` (the pods the chart renders), split off before the decode and never part of the emitted spec. |
| `helmrepository` | HelmRepository | Kind-named: the full Flux `HelmRepositorySpec`, and nothing else. |
| `helmtemplate` | rendered manifests | Kind-named client-side Helm render: `source.url`, `chart`, `version`, `values`, `secretValues`, `scopeOverrides`, and `endpoints` (the pods the chart renders). What `helm` lowers to under `delivery: template`, authorable directly. The source host and every rendered workload are checked against the environment policy, and the address of a rendered Flux source or HelmRelease against its allowed registries (go-kure/launcher#2234) — see below; `values` and `secretValues` publish the classes of the rendered objects in `boundedBy` (go-kure/launcher#1711). The `volumeMounts` of every rendered workload are held to the `app.yaml` mount rules, whatever the policy (go-kure/launcher#1223). A container name used by more than one init or regular container of a rendered workload's pod is refused, whatever the policy, naming both entries (go-kure/launcher#1253). A `lifecycle` or probe on an init container of a rendered workload without `restartPolicy: Always` is refused the same way (go-kure/launcher#1237), as is a `lifecycle` sleep below zero or longer than the pod's `terminationGracePeriodSeconds` (30 when unset; go-kure/launcher#1236); a refused render is not kept (go-kure/launcher#1238). With `secretValues` set, a refusal by these checks, by the component's policy check on a rendered object, of a contradicted scope override, of a hook-group name, by the transform's ownership checks on a rendered object (`oam.SensitiveRenderer`), by the in-document collision check, and a forced-volume warning, is reported only when the render without them reads the same; otherwise the object's name and the cause are withheld. A trait's refusal is withheld without that comparison. The cross-document collision check, an inventory a caller built itself and the base library's layout writer are not covered (go-kure/launcher#1784). With more than one hook group, `AugmentLayout` refuses a layout holding an object the chart did not render, which the hook-group partition would drop, and withholds that object's kind, namespace and name under `secretValues` (go-kure/launcher#1852). A Go caller sets `HelmTemplateConfig.HookPhases` (no property) to keep only the hooks of the listed Helm events; no policy or object check reads what is left out (a chart the decode refuses is still refused), and `AugmentLayout` refuses a render that keeps a test, delete or rollback group, one of a hook with no listed install or upgrade event (go-kure/launcher#2231). |
| `horizontalpodautoscaler` | HorizontalPodAutoscaler | Kind-named HorizontalPodAutoscaler: the whole `HorizontalPodAutoscalerSpec`, strictly decoded; `scaleTargetRef` and `maxReplicas` are required. `maxReplicas` is held to the environment policy's replica maximum, no default filled; the target is the author's and is not checked — see below. |
| `httproute` | HTTPRoute | Kind-named HTTPRoute: the whole `HTTPRouteSpec` (`parentRefs`, `useDefaultGateways`, `hostnames`, `rules`), strictly decoded. An authored object, not the `httproute` trait: no parent is synthesized from a class, no NetworkPolicy allow rule is synthesized for it and no environment policy applies. Its address is compared with every other route's of the application ([one address, one route](/pkg/oam/builtin/traits/README.md#one-address-one-route), go-kure/launcher#2168) — see below. |
| `imagepolicy` | ImagePolicy | Kind-named Flux ImagePolicy: the whole `ImagePolicySpec`, strictly decoded; `imageRepositoryRef` with its `name` and `policy` are required, and of a `semver` policy its `range`. The policy may name the ImageRepository of another namespace, and nothing gates it. The API's expression rules are not checked. No environment policy applies — see below. |
| `imagerepository` | ImageRepository | Kind-named Flux ImageRepository: the whole `ImageRepositorySpec`, strictly decoded; `image` and `interval` are required, and of an authored Secret reference its `name`. The registry of `image` is held to the environment policy's allowed registries; the tag rule is not applied, and nothing gates `accessFrom`, `serviceAccountName` or `insecure` — see below. |
| `imageupdateautomation` | ImageUpdateAutomation | Kind-named Flux ImageUpdateAutomation: the whole `ImageUpdateAutomationSpec`, strictly decoded; `sourceRef` with its `kind` and `name` and `interval` are required, and of an authored `git` its `commit` with the author's `email`. The automation commits and pushes to the repository of the GitRepository it names, which may be one of another namespace, and nothing gates it. Under a delivery whose groups wait for their Flux objects, a component of a later group making the GitRepository is refused (go-kure/launcher#1088). No environment policy applies — see below. |
| `ingress` | Ingress | Kind-named Ingress: the whole `IngressSpec` (`ingressClassName`, `defaultBackend`, `tls`, `rules`), strictly decoded. An authored object, not the `ingress` trait: no NetworkPolicy allow rule is synthesized for it and no environment policy applies. Its address is compared with every other route's of the application ([one address, one route](/pkg/oam/builtin/traits/README.md#one-address-one-route), go-kure/launcher#2168) — see below. |
| `ingressclass` | IngressClass | Kind-named IngressClass: the whole `IngressClassSpec` (`controller`, required, and `parameters`), strictly decoded. Cluster-scoped; no environment policy applies — see below. |
| `issuer` | Issuer | Kind-named cert-manager Issuer: the whole `IssuerSpec` (`acme`, `ca`, `vault`, `selfSigned`, `venafi`), strictly decoded; no top-level field is required. The cpu and memory of an ACME HTTP01 solver's pod template are held to the environment policy's maxima. No capability is required — see below. |
| `job` | Job | Kind-named Job: the whole `JobSpec`, strictly decoded; `template` is required and the pod is `template.spec` (go-kure/launcher#1629). It fills no default and adds only the selector labels on the pod template — see below. |
| `limitrange` | LimitRange | Kind-named LimitRange: the whole `LimitRangeSpec` (`limits`, required), strictly decoded — see below. |
| `listenerset` | ListenerSet | Kind-named Gateway API ListenerSet: the whole `ListenerSetSpec`, strictly decoded; `parentRef` with its `name` and at least one of `listeners`, each with its `name`, `port` and `protocol`, are required. No capability is required and no environment policy applies — see below. |
| `manifests` | any | Raw manifests from `inline`/`url` with namespace stamping + `scopeOverrides`. Every object is checked against the environment policy — see below. An object of a kind whose typed component refuses host network, host PID, host IPC, a privileged container or a hostPath volume is held to that component's own check for those, and refused with its class and words unless the policy allows the access; this check reads field names exactly and ignores an unknown field. A spec it cannot decode, or that the component's check cannot finish on (a `VMDistributed` zone name the component refuses, say), is refused as `unreadable-object`; a `manifests` source or a chart render can refuse a wrong-typed value before that, with its parse error. One in another API version than the typed component reads is not read for host access (`enforceTypedHostAccess`, go-kure/launcher#2246). In a chart render with `secretValues` the message can be withheld, as for every refusal of a rendered object. The same holds in a `passthrough` component and a chart's render. Under a policy with allowed registries, a HelmRepository, OCIRepository, GitRepository, Bucket, HelmRelease or ResourceSetInputProvider object has its address held to them by the check of the component of its kind, and one in another API version than that component reads is refused as `unreadable-object` (`enforceRenderedFluxSource`, go-kure/launcher#2234); the same holds for such an object in a `passthrough` component or a chart's render. Under a policy that forbids explicit secrets, such an object other than a Bucket is refused, as `explicit-secret`, for a user or password in that address (of an `ssh://` url of a GitRepository a password only) by the refusal of the component of its kind, and as `unreadable-object` in another API version than that component reads or with a spec its strict decode refuses (go-kure/launcher#2235); a chart's render is not read for it, nor a Bucket's `endpoint`, where the `bucket` component refuses neither. That check reads the address only: a password inside `values` or `defaultValues` is not looked for. Under a policy that forbids explicit secrets, an object of a kind with a typed component that refuses a credential (SecretStore, ClusterSecretStore, ExternalSecret, ClusterExternalSecret, Certificate, GarageKey, BGPPeer, Provider, Prometheus, ThanosRuler, VLAgent, VLCluster, VLDistributed, VLSingle, VMAgent, VMAlert, VMAlertmanager, VMAlertmanagerConfig, VMAnomaly, VMAuth, VMCluster, VMDistributed, VMEstimator, VMSingle, VTAgent, VTCluster, VTSingle, Alertmanager, Pooler) is held to that component's own check and refused with its class, `explicit-secret`; the workload and pod kinds' credential headers are held by the Secret check below (go-kure/launcher#1860); one in another version than the typed component reads, or whose spec its decode refuses or its check cannot finish on, is refused as `unreadable-object` (`enforceTypedExplicitSecret`, go-kure/launcher#1830); where the spec does not decode because of a key the component does not know, the refusal names the path of one such key it finds and quotes no value (go-kure/launcher#1973). A GarageKey `bucketRef` reads its own JSON, so the decode drops an unknown key there, and one value of a field spelled twice (`name` beside `Name`); the check looks inside it and refuses an unknown key, or two spellings that both set a value, naming the paths (go-kure/launcher#1975); a path writes an empty map key as an empty step, so a key below one is `spec..x` and never the path of the same key at the top, `spec.x` (go-kure/launcher#1984). In a GarageKey that a `manifests` source reads as its Go type, `bucketRef` holds no unknown key and one value per field, and that is what is checked and emitted; one kept as written is checked as written. No other type that reads its own JSON is looked into for an unknown key: a VictoriaMetrics `tlsConfig` refuses one itself, without its path being named. Two spellings that both set a value inside such a type are refused too (`serverName` beside `ServerName` in a `tlsConfig`, `action` beside `Action` in an `inlineRelabelConfig` entry, `bearer_token_file` beside `Bearer_token_file` in an `http_config`), as `unreadable-object` naming both paths and quoting no value. That holds for an object kept as written; a manifests source that reads a VictoriaMetrics object as its Go type keeps one value per field and emits no pair. Where the spec fails to decode for another reason, such as two spellings of a field of a type that does not read its own JSON, the refusal names no pair for any kind but GarageKey. A null beside a set spelling reads as absent and is no pair (go-kure/launcher#1977). The `volumeMounts` of every container and init container of a Pod, PodTemplate, ReplicationController, Deployment, StatefulSet, DaemonSet, ReplicaSet, Job or CronJob are held to the `app.yaml` mount rules, whatever the policy (go-kure/launcher#1212). A `lifecycle` or probe on an init container of those objects without `restartPolicy: Always` is refused the same way (go-kure/launcher#1237), as is a `lifecycle` sleep below zero or longer than the pod's `terminationGracePeriodSeconds` (30 when unset; go-kure/launcher#1236). A container name used by more than one init or regular container of one of those objects is refused the same way, naming both entries (go-kure/launcher#1253). An object that fails several of these checks is refused by the container-name check first, then the mount rules, then the pod rules (the order the typed pod reader applies them in, and a chart render and a `passthrough` component the same), and the first object that fails any check is the one refused (go-kure/launcher#1297). A `manifests` or `helmtemplate` component keeps the namespaces its objects write; the `networkpolicy`, `rbac`, `ingress` and `httproute` traits read its objects (`oam.ObjectRenderer`) and refuse a workload or Service they cannot reach (go-kure/launcher#2125; `../traits/README.md`). |
| `mariadb` | MariaDB | Kind-named mariadb-operator MariaDB (`k8s.mariadb.com/v1alpha1`, operator release 26.10.2): the whole `MariaDBSpec`, strictly decoded; no top-level field is required. The operator runs the pods, so the environment policy is applied by one walk of the decoded type (`mariadb_common.go`): the `replicas` maximum, the registry allowlist on `image`, on each init and sidecar container, on the metrics exporter and on the agent and init container of replication and galera (an image left out of an enabled section is refused under an allowlist, since the operator then chooses it), the cpu and memory maxima of every `resources`, `privileged` and the capabilities of every `securityContext`, the storage maximum on `storage.size` and on every volume claim template, and a `hostPath` volume unless the policy allows it. Namespaced; no capability is required — see below. |
| `mariadb-backup` | Backup | Kind-named mariadb-operator Backup: the whole `BackupSpec`, strictly decoded. The operator runs it as a Job (a CronJob with `schedule`); the pod is held as `mariadb` holds its own: the maxima on `resources`, `securityContext`, the storage request of a claim in `storage` or `stagingStorage`, and a `hostPath` volume. It names no image: the job pods also run the operator's own image, chosen in the operator's configuration, and the referenced MariaDB's; launcher's registry policy does not see either. Namespaced; no capability is required — see below. |
| `mariadb-physicalbackup` | PhysicalBackup | Kind-named mariadb-operator PhysicalBackup: the whole `PhysicalBackupSpec`, strictly decoded, held as `mariadb-backup` is. Namespaced; no capability is required — see below. |
| `mariadb-restore` | Restore | Kind-named mariadb-operator Restore: the whole `RestoreSpec`, strictly decoded, held as `mariadb-backup` is (its `volume` and `stagingStorage` take the host path and claim checks). Namespaced; no capability is required — see below. |
| `mariadb-sqljob` | SqlJob | Kind-named mariadb-operator SqlJob: the whole `SqlJobSpec`, strictly decoded; only its `resources` and `securityContext` reach the policy. Namespaced; no capability is required — see below. |
| `metallb-bfdprofile` | BFDProfile | Kind-named MetalLB BFD profile: the whole `BFDProfileSpec` (`receiveInterval`, `transmitInterval`, `echoInterval`, `detectMultiplier`, `echoMode`, `passiveMode` and `minimumTtl`, none required), strictly decoded. It is the timers of the BFD session of the BGP peers that name it, and so how fast the loss of such a peer is noticed. Namespaced; no environment policy applies and no capability is required — see below. |
| `metallb-bgpadvertisement` | BGPAdvertisement | Kind-named MetalLB advertisement over BGP: the whole `BGPAdvertisementSpec` (`ipAddressPools`, `ipAddressPoolSelectors`, `peers`, `nodeSelectors`, `serviceSelectors`, `aggregationLength`, `aggregationLengthV6`, `localPref`, `asPathPrepend` and `communities`, none required), strictly decoded. It says which pools' addresses MetalLB announces to which BGP peers, for which Services, and with which route attributes; one that authors nothing limits none of them. `serviceSelectors` is refused beside an aggregation length other than 32 (IPv4) or 128 (IPv6), the CRD's expression rule. Namespaced; no environment policy applies and no capability is required — see below. |
| `metallb-bgppeer` | BGPPeer | Kind-named MetalLB BGP peer, at `metallb.io/v1beta2`: the whole `BGPPeerSpec` (`myASN`, required; the peer's AS number, its address or interface, its port and timers, `nodeSelectors`, `password`, `passwordSecret`, `bfdProfile` and the switches of the session), strictly decoded. It is a router the cluster's nodes hold a BGP session with, and so one MetalLB announces addresses to. A `connectTime` outside 1 to 65535 seconds, or not a whole number of seconds read in whole milliseconds, is refused, the CRD's two expression rules on a create, and so is a `peerPort: 0`. A `password` written into the object is refused under an environment policy that forbids explicit secrets. Namespaced; no capability is required — see below. |
| `metallb-community` | Community | Kind-named MetalLB Community: the whole `CommunitySpec` (`communities`, a list of aliases of a `name` and a `value`, none required), strictly decoded. It gives names to BGP community values; a BGP advertisement that names one attaches its value to what it announces. Namespaced; no environment policy applies and no capability is required — see below. |
| `metallb-ipaddresspool` | IPAddressPool | Kind-named MetalLB address pool: the whole `IPAddressPoolSpec` (`addresses`, required, `autoAssign`, `avoidBuggyIPs` and `serviceAllocation`), strictly decoded. It says which Services, in which namespaces, MetalLB gives an address of which range. Namespaced; no environment policy applies and no capability is required — see below. |
| `metallb-l2advertisement` | L2Advertisement | Kind-named MetalLB advertisement on the local network: the whole `L2AdvertisementSpec` (`ipAddressPools`, `ipAddressPoolSelectors`, `nodeSelectors`, `preferredNodeSelectors`, `interfaces` and `serviceSelectors`, none required), strictly decoded. It says which pools' addresses MetalLB announces on the local network, from which nodes and interfaces, for which Services; one that authors nothing limits none of them. Namespaced; no environment policy applies and no capability is required — see below. |
| `mutatingadmissionpolicy` | MutatingAdmissionPolicy | Kind-named MutatingAdmissionPolicy: its `MutatingAdmissionPolicySpec`, strictly decoded; `matchConstraints` with at least one rule, at least one of `mutations`, each with its `patchType` and the patch of that type, and `reinvocationPolicy` are required. It changes objects of any namespace after the build. Served from Kubernetes 1.36. Cluster-scoped; only the environment policy's object kind rules apply — see below. |
| `mutatingadmissionpolicybinding` | MutatingAdmissionPolicyBinding | Kind-named MutatingAdmissionPolicyBinding: its `MutatingAdmissionPolicyBindingSpec`, strictly decoded; `policyName` is required, and a `paramRef` holds exactly one of `name` and `selector` and its `parameterNotFoundAction`. Neither the policy nor the parameter is resolved at build. Served from Kubernetes 1.36. Cluster-scoped; only the environment policy's object kind rules apply — see below. |
| `mutatingwebhookconfiguration` | MutatingWebhookConfiguration | Kind-named MutatingWebhookConfiguration: its `webhooks`, strictly decoded; a webhook's `name`, `clientConfig` (exactly one of `url` and `service`), `sideEffects` and `admissionReviewVersions` are required, and a rule names its operations, API groups, versions and resources. It changes objects of any namespace after the build. Cluster-scoped; only the environment policy's object kind rules apply — see below. |
| `namespace` | Namespace | Kind-named Namespace: the whole `NamespaceSpec` (`finalizers`), strictly decoded. Cluster-scoped, named after the component; its labels are the `labels` property — see below. |
| `networkpolicy` | NetworkPolicy | Kind-named NetworkPolicy: the whole `NetworkPolicySpec` (`podSelector`, `ingress`, `egress`, `policyTypes`), strictly decoded. An authored object, not the `networkpolicy` trait: nothing scopes it to a component's pods, so an unwritten `podSelector` selects every pod of the namespace; no `policyTypes` are derived; a defective match expression of a selector is refused; no environment policy applies — see below. |
| `oci` | OCIRepository, Kustomization | Sync manifests from an OCI artifact (Flux). |
| `ocirepository` | OCIRepository | Kind-named: the full Flux `OCIRepositorySpec`, with no Kustomization (compare `oci`). |
| `passthrough` | any (verbatim) | Emit **one** arbitrary object as-declared; a built-in kind has the scope the Kubernetes API gives it, any other kind the scope an authored `clusterScoped` states, or else the one registered for it (namespaced when unknown); a list is rejected, a workload, claim or autoscaler is held to the environment policy, a Flux source or HelmRelease to its allowed registries, as the `manifests` row says (go-kure/launcher#2234), and under a policy that forbids explicit secrets one other than a Bucket is held to its component's refusal of a credential in the address, as the `manifests` row says (go-kure/launcher#2235), and a Secret is refused under a policy that forbids explicit secrets. Under such a policy an object of a kind with a typed component that refuses a credential is held to that component's check, as the `manifests` row says (go-kure/launcher#1830). The `volumeMounts` of a workload are held to the `app.yaml` mount rules, whatever the policy (go-kure/launcher#1223), and a container name used by more than one init or regular container of its pod is refused, naming both entries (go-kure/launcher#1253). A `lifecycle` or probe on an init container of a workload without `restartPolicy: Always` is refused the same way (go-kure/launcher#1237), as is a `lifecycle` sleep below zero or longer than the pod's `terminationGracePeriodSeconds` (30 when unset; go-kure/launcher#1236; go-kure/launcher#1238). A Go caller must not change memory it handed over, a pointee inside the properties included, until the last `Generate` call of the returned config: the maps, slices and arrays of `object` are copied, and a struct's contents and a pointer's target are not (go-kure/launcher#1715). An object of a kind whose typed component refuses host access is held to that check, as the `manifests` row says (go-kure/launcher#2246). A custom resource's pods are otherwise not read, except at the nodes the config's `PodSpecPaths` names (set by a component definition's `spec.podSpecs`, never authored): each is read as the spec of a v1 Pod and held to the refusals and the policy a Pod is, naming the node (go-kure/launcher#1705; `ParsePodSpecPath` reads a path, `PodSpecBounds` lists the classes). The config's `Markers` (set by a definition's `spec.markers` and `spec.markerClasses`, never authored) names the nodes that hold a secret, an image, a fetch URL, a replica count, a storage size, a volume array, resource requirements or a claim spec, and holds each to the check of its class (`explicit-secret`, the allowed registries and image level, the replica and storage maxima, `host-path`, the cpu and memory maxima for `resources`, the storage maximum for `claimSpec`; the last two read their node by the exact field names of the Kubernetes structure, `decodeMarked`), after the pod spec nodes; a policy that bounds a class the definition does not state refuses the object as `marker-class-unstated` (go-kure/launcher#1818; `MarkerClasses`, `MarkerBounds`). The config's `PolicyView` (set by a component definition, never authored) edits the copy of the object that the pod spec and marker checks read, to what the API server will store: a definition sets it to apply its CRD's defaults, so a default the author never wrote is held to the policy as written, while the emitted object, and the refusals an authored object meets whatever the policy, still read the object as authored (go-kure/launcher#1833). |
| `persistentvolume` | PersistentVolume | Kind-named PersistentVolume: the whole `PersistentVolumeSpec`, its volume sources included, strictly decoded. Cluster-scoped. A `hostPath` or `local` source and `capacity.storage` are held to environment policy — see below. |
| `persistentvolumeclaim` | PersistentVolumeClaim | Kind-named claim: `size`, `storageClassName`, `accessModes`, `volumeMode`, `selector`, `dataSourceRef`, `volumeName`, `volumeAttributesClassName`. A workload mounts it with a `pvc` volume's `claimName` — see below. A `volsync` backup of it takes the snapshot class of its StorageClass's storage driver, where the Cluster Profile states one. |
| `pod` | Pod | Kind-named bare Pod: the whole `PodSpec` less `ephemeralContainers`, `priority` and `overhead`, strictly decoded. Held to environment policy as a rendered Pod is; no default filled. The `volumeMounts` of every container and init container are held to the `app.yaml` mount rules (go-kure/launcher#1212). A `lifecycle` or probe on an init container without `restartPolicy: Always` is refused (go-kure/launcher#1237), and so is a `lifecycle` sleep below zero or longer than `terminationGracePeriodSeconds` (30 when unset; go-kure/launcher#1236). A container name used by more than one init or regular container is refused, naming both entries (go-kure/launcher#1253). Carries the selector labels, so traits and Services select it — see below. |
| `poddisruptionbudget` | PodDisruptionBudget | Kind-named PodDisruptionBudget: the whole `PodDisruptionBudgetSpec` (`minAvailable`, `maxUnavailable`, `selector`, `unhealthyPodEvictionPolicy`), strictly decoded; no top-level field is required and the `selector` is the author's, a defective match expression of it refused. No environment policy applies — see below. |
| `podmonitor` | PodMonitor | Kind-named Prometheus operator PodMonitor: the whole `PodMonitorSpec`, strictly decoded; `selector` is required. The selector is the author's. No environment policy applies and no capability is required — see below. |
| `podtemplate` | PodTemplate | Kind-named PodTemplate: its one field, `template`, strictly decoded into `PodTemplateSpec`. The pod spec is held to what the `pod` kind holds its own to and to environment policy; `activeDeadlineSeconds` is allowed, no default filled. A container name used by more than one init or regular container of the template is refused, naming both entries (go-kure/launcher#1253). Stored, not run: no selector labels of the handler's and not a trait target — see below. |
| `postgresql` | CNPG Cluster, Pooler, ObjectStore, Database, ScheduledBackup | CloudNativePG database (backup/monitoring/pooling). |
| `priorityclass` | PriorityClass | Kind-named PriorityClass: `value` (`0` when unauthored), `globalDefault`, `description`, `preemptionPolicy`, strictly decoded. Cluster-scoped; no environment policy applies — see below. |
| `prometheus` | Prometheus | Kind-named Prometheus operator Prometheus: the whole `PrometheusSpec`, strictly decoded, every field under its upstream name, `externalLabels` included; no top-level field is required. The operator runs the pods: `image` and `thanos.image`, `replicas` times `shards`, `resources` and `thanos.resources`, storage, `containers`, `initContainers`, `volumes`, `securityContext` and `hostNetwork` are held to the environment policy as the Alertmanager's are, the deprecated `baseImage`, `tag` and `sha` are refused (the spec's when not empty, an empty one writing nothing; the sidecar's whenever set, the empty string included), and a literal `bearerToken` of `remoteWrite[]`, `remoteRead[]` or `apiserverConfig` is refused under a policy that forbids explicit secrets. The pod count the operator runs, an unset replica or shard count read as 1, is held, not written. An image the operator chooses, for `prometheus`, its two reloaders or, where `thanos` is set, `thanos-sidecar`, is refused under a policy with allowed registries. A `containers` patch of `prometheus` that renames the web port is refused while a startup, liveness or readiness probe the operator writes still names `portName`, whether the name then sits on no port or on a port of another number than 9090, which the probe reaches in place of the web port. An `httpGet` or a `tcpSocket` of the patch's own naming `portName` is refused where no port of the container has it, under `listenLocal` too. Without a `serviceName`, the Service the operator creates targets the `portName` (default `web`) port and, where `thanos` is set, `grpc` by name, so each name must resolve, over every container of the pod in order and over TCP ports only, to port 9090 and 10901 (only `grpc` where `listenLocal` is set); a name that resolves to no port or to another number is refused (go-kure/launcher#2044). `ruleConfigMapsMinimumCount` (3 where unset) sets how many rule ConfigMaps the operator mounts at least, never none, and the log file checks follow it for the first 1000. A rule ConfigMap's volume name binds no component name: from prometheus-operator v0.96.0 the operator shortens one over 63 characters. The `sigv4.serviceName` of an Alertmanager endpoint and of a `remoteWrite[]` entry is read from Prometheus 3.5.0, `remoteWrite[].googleIAM` from 2.55.0, and `remoteWrite[].mode` and `queueConfig.shardByLabels` from 3.17.0, each refused below. A `volumeMounts` entry at `/etc/prometheus/google-iam/<secret>`, where the operator mounts the Secret of a `googleIAM` credential, is refused; `googleIAM` beside another authentication method, which the operator refuses, is not held. No capability is required — see below. |
| `prometheus-probe` | Probe | Kind-named Prometheus operator Probe: the whole `ProbeSpec`, strictly decoded; `prober.url` is required. The prober and the targets are the author's. No environment policy applies and no capability is required — see below. |
| `prometheusrule` | PrometheusRule | Kind-named Prometheus operator PrometheusRule: the whole `PrometheusRuleSpec` (`groups`), strictly decoded; a group's `name` and a rule's `expr` are required. No environment policy applies and no capability is required — see below. |
| `referencegrant` | ReferenceGrant | Kind-named Gateway API ReferenceGrant: the whole `ReferenceGrantSpec`, strictly decoded; `from` and `to` are required, with the group, kind and namespace of a source and the group and kind of a target. No capability is required and no environment policy applies — see below. |
| `replicaset` | ReplicaSet | Kind-named bare ReplicaSet: the whole `ReplicaSetSpec`, strictly decoded; `template` is required, and a `selector` left out is derived from the selector labels. The pod template is held to what the `pod` kind holds its spec to, less `activeDeadlineSeconds`, a container name used by more than one init or regular container of the template is refused (go-kure/launcher#1253), and it gains the selector labels; `replicas` and the template are held to environment policy, no default filled — see below. |
| `replicationcontroller` | ReplicationController | Kind-named bare ReplicationController: the whole `ReplicationControllerSpec`, strictly decoded; `template` is required, `selector` (a plain label map) optional. The pod template and `replicas` are held as the `replicaset` kind's are, `activeDeadlineSeconds` refused included and a repeated container name too (go-kure/launcher#1253), and the template gains the selector labels — see below. |
| `replicationdestination` | ReplicationDestination | Kind-named VolSync ReplicationDestination: the whole `ReplicationDestinationSpec` (`trigger`, the movers `rsync`, `rsyncTLS`, `rclone` and `restic`, `external`, `paused`), published to the full depth of the type and strictly decoded, with the policy checks of `replicationsource`. No top-level field is required and no capability is required — see below. |
| `replicationsource` | ReplicationSource | Kind-named VolSync ReplicationSource: the whole `ReplicationSourceSpec` (`sourcePVC`, `trigger`, the movers `rsync`, `rsyncTLS`, `rclone`, `restic` and `syncthing`, `external`, `paused`), published to the full depth of the type and strictly decoded; no top-level field is required. An authored capacity is held to the environment policy's storage maximum, a mover's cpu and memory to its maxima, and a mover's `hostProcess` switch is refused unless privileged workloads are allowed. An `rsync` mover is held to the policy's container capabilities for the seven the linked operator version adds to its container. No capability is required. Its object is of the kind the `volsync` trait builds — see below. |
| `resourcequota` | ResourceQuota | Kind-named ResourceQuota: the whole `ResourceQuotaSpec` (`hard`, `scopes`, `scopeSelector`), strictly decoded — see below. |
| `resourcesetinputprovider` | ResourceSetInputProvider | Kind-named Flux Operator ResourceSetInputProvider: the whole `ResourceSetInputProviderSpec`, strictly decoded; `type` is required, of an authored Secret reference its `name` and of a schedule its `cron`. A user or a password in `url` is refused under every policy and under none, and the host of `url` is held to the environment policy's allowed registries, whatever the type. An `ExternalArtifact` provider's selectors may list the ExternalArtifacts of another namespace or of every namespace (`namespace`), or of the namespaces a `namespaceSelector` picks by label, and nothing gates them or `serviceAccountName`. The API's expression rules are not checked — see below. |
| `role` | Role | Kind-named RBAC Role: the object's own field (`rules`), strictly decoded; a rule's `verbs`, `apiGroups` and `resources` are required, and `nonResourceURLs` are refused. Namespaced. **Ungated: no capability and no environment-policy check restricts what a role grants** — see below. |
| `rolebinding` | RoleBinding | Kind-named RBAC RoleBinding: the object's own fields (`subjects`; `roleRef`, required with its `kind` and `name`), strictly decoded; a subject's `kind` and `name` are required. The names of the role and of the subjects are the author's literals. Namespaced. **Ungated: no capability and no environment-policy check restricts what a role grants** — see below. |
| `runtimeclass` | RuntimeClass | Kind-named RuntimeClass: `handler` (required), `overhead`, `scheduling`, strictly decoded. Cluster-scoped; no environment policy applies — see below. |
| `secret` | Secret | Kind-named Secret: `stringData`, `data`, `type`, `immutable`. Every entry is emitted under `data`, base64-encoded and not encrypted. Refused under an environment policy that forbids explicit secrets. A workload reads it through a `secret` volume, `envFrom` or a `secretKeyRef` — see below. |
| `secretstore` | SecretStore | Kind-named External Secrets Operator SecretStore: the whole `SecretStoreSpec` (`provider`, `controller`, `retrySettings`, `refreshInterval`, `conditions`), strictly decoded; `provider` with exactly one provider is required, and of that provider what the API requires. A credential written into the object is refused under an environment policy that forbids explicit secrets. No capability is required — see below. |
| `service` | Service | Kind-named Service in front of pods another component owns: `selector`, the full `ports` list (with `nodePort` and `appProtocol`), all four `type` values, `clusterIP: None` for a headless one, `externalName`, the traffic policies, session affinity, the IP families and the load-balancer fields. Emits nothing else — see below. |
| `serviceaccount` | ServiceAccount | Kind-named ServiceAccount: `automountServiceAccountToken`, `imagePullSecrets`. A workload names it with `serviceAccountName` — see below. |
| `servicecidr` | ServiceCIDR | Kind-named ServiceCIDR: the whole `ServiceCIDRSpec` (`cidrs`, required, at least one), strictly decoded. Cluster-scoped; no environment policy applies — see below. |
| `servicemonitor` | ServiceMonitor | Kind-named Prometheus operator ServiceMonitor: the whole `ServiceMonitorSpec`, strictly decoded; `endpoints` and `selector` are required. The selector is the author's. No environment policy applies and no capability is required — see below. |
| `statefulset` | StatefulSet | Kind-named StatefulSet: the whole `StatefulSetSpec`, strictly decoded; `template` is required, and a `selector` left out is derived from the selector labels. `volumeClaimTemplates` are raw PersistentVolumeClaim objects; `serviceName` names a governing `service` authored beside it. The pod template is held to what the `pod` kind holds its spec to, less `activeDeadlineSeconds`, and it gains the selector labels; a claim template that authors no `spec.storageClassName` gets the name of the Cluster Profile's default `StorageClass` class. `replicas`, the template and each claim template's storage request are held to environment policy, no default filled (go-kure/launcher#1629). A `scaler` builds it without `spec.replicas`. Emits no Service (go-kure/launcher#690). Declares one endpoint per port of `template.spec.containers[0]`. Breaking: the reshaped form is gone from the kind — see below. |
| `storageclass` | StorageClass | Kind-named StorageClass: the object's fields beside its identity (`provisioner`, required, `parameters`, `reclaimPolicy`, …), strictly decoded. Cluster-scoped; no environment policy applies — see below. |
| `tcproute` | TCPRoute | Kind-named Gateway API TCPRoute: the whole `TCPRouteSpec`, strictly decoded; `rules` and a rule's `backendRefs` are required, with the `name` of a backend and the `port` of one that is a Service. An authored object, as the `httproute` kind is: no parent is synthesized from a class, no NetworkPolicy allow rule is synthesized for it, no capability is required and no environment policy applies — see below. |
| `thanosruler` | ThanosRuler | Kind-named Prometheus operator ThanosRuler: the whole `ThanosRulerSpec`, strictly decoded, with the spec's `labels` (Prometheus external labels) published as `externalLabels`; no top-level field is required. The operator runs the pods: `image`, `replicas`, `resources`, storage, `containers`, `initContainers`, `volumes` and `securityContext` are held to the environment policy as the Alertmanager's are, and a literal `remoteWrite[].bearerToken` under a policy that forbids explicit secrets. The replica count and memory request the operator fills where they are unset are held, not written. An image the operator chooses, for `thanos-ruler` or its config-reloader, is refused under a policy with allowed registries. A `containers` patch of `thanos-ruler` that renames the web port is refused while the readiness probe the operator writes still names `portName`, whether the name then sits on no port or on a port of another number than 10902, which the probe reaches in place of the web port. An `httpGet` or a `tcpSocket` of the patch's own naming `portName` is refused where no port of the container has it, on any of the three probes and under `listenLocal` too. Without a `serviceName`, the Service the operator creates targets the `portName` (default `web`) and `grpc` ports by name, so each name must resolve, over every container of the pod in order and over TCP ports only, to port 10902 and 10901 (only `grpc` where `listenLocal` is set); a name that resolves to no port or to another number is refused (go-kure/launcher#2044). A remote write field is read from the Thanos version whose equivalent Prometheus version reaches the field's minimum (`googleIAM` 0.37.0, `sigv4.serviceName` 0.40.0); one that no Thanos version reaches, `mode` and `queueConfig.shardByLabels` among them, is refused at every version. A `volumeMounts` entry at `/etc/thanos/google-iam/<secret>`, where the operator mounts the Secret of a `googleIAM` credential, is refused. No capability is required — see below. |
| `tls-certificate` | Certificate | Composite type over the `certificate` kind: the kind's whole schema and checks, with `secretName` optional and derived as the component name followed by `-tls` when left out. See "Higher-level types over a kind". |
| `tlsroute` | TLSRoute | Kind-named Gateway API TLSRoute: the whole `TLSRouteSpec`, strictly decoded; `hostnames` is required, and the rest as on a `tcproute`. An authored object on the same terms — see below. |
| `udproute` | UDPRoute | Kind-named Gateway API UDPRoute: the whole `UDPRouteSpec`, strictly decoded; required as on a `tcproute`, and an authored object on the same terms — see below. |
| `validatingadmissionpolicy` | ValidatingAdmissionPolicy | Kind-named ValidatingAdmissionPolicy: its `ValidatingAdmissionPolicySpec`, strictly decoded; `matchConstraints` with at least one rule and at least one of `validations` and `auditAnnotations` (published as an `atLeastOne` group) are required. It can deny the requests of any namespace its rules match, once bound. Served from Kubernetes 1.30. Cluster-scoped; only the environment policy's object kind rules apply — see below. |
| `validatingadmissionpolicybinding` | ValidatingAdmissionPolicyBinding | Kind-named ValidatingAdmissionPolicyBinding: its `ValidatingAdmissionPolicyBindingSpec`, strictly decoded; `policyName` and at least one of `validationActions` are required, and a `paramRef` as on a `mutatingadmissionpolicybinding`. Neither the policy nor the parameter is resolved at build. Served from Kubernetes 1.30. Cluster-scoped; only the environment policy's object kind rules apply — see below. |
| `validatingwebhookconfiguration` | ValidatingWebhookConfiguration | Kind-named ValidatingWebhookConfiguration: its `webhooks`, strictly decoded, required as on a `mutatingwebhookconfiguration`. The API server calls it to admit or deny the requests of any namespace its rules match. Cluster-scoped; only the environment policy's object kind rules apply — see below. |
| `vl-agent` | VLAgent | Kind-named VictoriaMetrics operator VLAgent (`operator.victoriametrics.com/v1`, operator v0.76.0), the VictoriaLogs agent: the whole `VLAgentSpec`, strictly decoded as `vm-single`'s spec is. `remoteWrite` is required. Namespaced; the environment policy holds what it holds of a `vm-single`, the claim templates, and refuses what the operator adds for its log collector; see below. |
| `vl-cluster` | VLCluster | Kind-named VictoriaMetrics operator VLCluster (`operator.victoriametrics.com/v1`, operator v0.76.0), the clustered VictoriaLogs database: the whole `VLClusterSpec`, strictly decoded. Namespaced; the environment policy holds each pod section on its own; see below. |
| `vl-distributed` | VLDistributed | Kind-named VictoriaMetrics operator VLDistributed (`operator.victoriametrics.com/v1alpha1`, operator v0.76.0), the VictoriaLogs counterpart of `vm-distributed`: one VLCluster or VLSingle (`backendType`) and one VLAgent for each zone behind one VMAuth. The whole `VLDistributedSpec`, strictly decoded as `vm-single`'s spec is. Held as `vm-distributed` is, section by section for each zone's merged settings; the operator creates no ClusterRole and starts no config reloader beside a zone's agent. Namespaced; see below. |
| `vl-single` | VLSingle | Kind-named VictoriaMetrics operator VLSingle (`operator.victoriametrics.com/v1`, operator v0.76.0), the single-node VictoriaLogs database: the whole `VLSingleSpec`, strictly decoded as `vm-single`'s spec is. Namespaced; the environment policy holds what it holds of a `vm-single`; see below. |
| `vm-agent` | VMAgent | Kind-named VictoriaMetrics operator VMAgent (`operator.victoriametrics.com/v1beta1`, operator v0.76.0), the agent that scrapes targets and writes to remote storage: the whole `VMAgentSpec`, strictly decoded as `vm-single`'s spec is. `remoteWrite` is required. Namespaced; the environment policy holds what it holds of a `vm-single`, the claim templates, the `hpa` bounds, and refuses the operator's ClusterRole where cluster-scoped objects are forbidden; see below. |
| `vm-alert` | VMAlert | Kind-named VictoriaMetrics operator VMAlert (`operator.victoriametrics.com/v1beta1`, operator v0.76.0), the rule evaluator: the whole `VMAlertSpec`, strictly decoded as `vm-single`'s spec is. `datasource` is required. Namespaced; the environment policy holds what it holds of a `vm-single`; see below. |
| `vm-alertmanager` | VMAlertmanager | Kind-named VictoriaMetrics operator VMAlertmanager (`operator.victoriametrics.com/v1beta1`, operator v0.76.0), the Alertmanager the operator runs: the whole `VMAlertmanagerSpec`, strictly decoded as `vm-single`'s spec is. Namespaced; the environment policy holds what it holds of a `vm-single`, the claim templates, and a configuration written into the object; see below. |
| `vm-alertmanager-config` | VMAlertmanagerConfig | Kind-named VictoriaMetrics operator VMAlertmanagerConfig (`operator.victoriametrics.com/v1beta1`, operator v0.76.0), the routes and receivers a VMAlertmanager reads: the whole `VMAlertmanagerConfigSpec`, strictly decoded. It starts no pod. Namespaced; the environment policy holds the credentials written into it; see below. |
| `vm-anomaly` | VMAnomaly | Kind-named VictoriaMetrics operator VMAnomaly (`operator.victoriametrics.com/v1`, operator v0.76.0), the anomaly detector: the whole `VMAnomalySpec`, strictly decoded as `vm-single`'s spec is. `reader` and `writer` are required; the operator refuses the object without a licence and fails its reconciliation without a configuration (`configRawYaml` or `configSecret`), and launcher checks neither. Namespaced; the environment policy holds what it holds of a `vm-single` (the replica count for each shard, one pod where unset, and the default resources the operator fills), the claims, and a configuration written into the object; see below. |
| `vm-auth` | VMAuth | Kind-named VictoriaMetrics operator VMAuth (`operator.victoriametrics.com/v1beta1`, operator v0.76.0), the authenticating proxy: the whole `VMAuthSpec`, strictly decoded as `vm-single`'s spec is. Namespaced; the environment policy holds what it holds of a `vm-single`, the `hpa` bounds, and the credentials written into its routing; see below. |
| `vm-cluster` | VMCluster | Kind-named VictoriaMetrics operator VMCluster (`operator.victoriametrics.com/v1beta1`, operator v0.76.0), the clustered database: the whole `VMClusterSpec`, strictly decoded. Namespaced; the environment policy holds each pod section on its own; see below. |
| `vm-distributed` | VMDistributed | Kind-named VictoriaMetrics operator VMDistributed (`operator.victoriametrics.com/v1alpha1`, operator v0.76.0): for each of its `zones` the operator runs one database (a VMCluster, or a VMSingle under `backendType: VMSingle`) and one VMAgent, built from `zoneCommon` with the zone's own settings merged over it, behind one VMAuth. The whole `VMDistributedSpec`, strictly decoded as `vm-single`'s spec is. Namespaced; the environment policy holds each part as written and the merged result of each zone as the standalone kinds are held, the VMAuth where it is not disabled, and a Secret in a remote write is refused under a registry allowlist, and under a cpu or memory maximum unless the agent sets `useDefaultResources: false` (the operator then runs a config reloader it chooses the image and resources of); see below. |
| `vm-estimator` | VMEstimator | Kind-named VictoriaMetrics operator VMEstimator (`operator.victoriametrics.com/v1`, operator v0.76.0), the cardinality estimator: the whole `VMEstimatorSpec`, strictly decoded. The operator also needs `streams` or `streamsConfigMap`, not both, which launcher leaves to it. Namespaced; the environment policy holds `storage` and `select` each on its own, as a `vm-cluster`'s sections, and the storage pods' config reloader (its image and its resources); `storage` is held even where it is left out, since the operator creates it (one pod, and its default resources, refused under a cpu or memory maximum unless named or `useDefaultResources: false`); see below. |
| `vm-single` | VMSingle | Kind-named VictoriaMetrics operator VMSingle (`operator.victoriametrics.com/v1beta1`, operator v0.76.0), the single-node database the operator runs: the whole `VMSingleSpec`, strictly decoded into the base library's types of the operator's API (kure's `pkg/kubernetes/victoriametrics`). Nothing is filled for the operator: a field on which an authored `0` or `false` differs from an absent one is a pointer, so it is written as authored. Namespaced; the environment policy holds `replicaCount` (one pod where unset), `hostNetwork`, every image (`image`, `configReloaderImage`, `vmBackup.image`, each container's), every cpu and memory block, the default resources the operator fills (refused under a maximum unless named or `useDefaultResources: false`), the security context, volumes and the storage claim; see below. |
| `volumeattributesclass` | VolumeAttributesClass | Kind-named VolumeAttributesClass: `driverName` and `parameters` (both required, `parameters` with at least one entry), strictly decoded. Cluster-scoped; no environment policy applies — see below. |
| `vt-agent` | VTAgent | Kind-named VictoriaMetrics operator VTAgent (`operator.victoriametrics.com/v1`, operator v0.76.0), the VictoriaTraces agent: the whole `VTAgentSpec`, strictly decoded as `vm-single`'s spec is. `remoteWrite` is required. Namespaced; the environment policy holds what it holds of a `vm-single`, the claim templates; see below. |
| `vt-cluster` | VTCluster | Kind-named VictoriaMetrics operator VTCluster (`operator.victoriametrics.com/v1`, operator v0.76.0), the clustered VictoriaTraces database: the whole `VTClusterSpec`, strictly decoded. Namespaced; the environment policy holds each pod section on its own; see below. |
| `vt-single` | VTSingle | Kind-named VictoriaMetrics operator VTSingle (`operator.victoriametrics.com/v1`, operator v0.76.0), the single-node VictoriaTraces database: the whole `VTSingleSpec`, strictly decoded as `vm-single`'s spec is. Namespaced; the environment policy holds what it holds of a `vm-single`; see below. |
| `webservice` | Deployment, Service, ServiceAccount (+PVC) | HTTP service with replicas, probes, env, volumes. Lowered to a same-name `role-deployment`, `service` and (unless `serviceAccountName` is authored) `serviceaccount` group plus a `topology-spread` trait (`WebserviceRule`) — see below. |
| `worker` | Deployment, ServiceAccount (+PVC) | Background workload (no Service/port). Lowered to a same-name `role-deployment` and (unless `serviceAccountName` is authored) `serviceaccount` group plus a `topology-spread` trait (`WorkerRule`) — see below. |

Only the two role kinds, `webservice` and `worker`, emit a per-component
ServiceAccount, and only when the component does not author
`serviceAccountName`. The pod kinds (`deployment`, `statefulset`,
`daemonset`, `job`, `cronjob`) emit no ServiceAccount and no claim of their own
(go-kure/launcher#702). The raw `deployment`, `statefulset`, `daemonset`, `job` and `cronjob` also set no
`automountServiceAccountToken`, so a pod with no account mounts the default account's
token, as the `pod` and `replicaset` kinds do; `webservice` and `worker` still switch it
off. See "Pod-level properties" and "Referencing an existing
claim" below.

## Kind inventory

Every object the base library can construct, and how a document reaches it
(go-kure/launcher#790). A row is one of the base library's generated constructors
(`pkg/kubernetes/**/zz_generated_create.go` in `github.com/go-kure/kure`), written
`<package directory>.Create<Kind>`. Two tests hold the table to the code:

- `TestKindInventory_CoversEveryConstructor` reads those files from the linked module and
  fails when a constructor has no row, a row has no constructor, or a row's Kind cell is not
  the API version, kind and scope the constructor's doc comment gives. A base-library bump
  that adds a kind, or moves one to another API version, therefore fails until the table
  says so.
- `TestKindInventory_MatchesCallSites` holds the Status and Type columns to this package and
  `../traits`: a `kind` row's constructor is called here, a `trait` row's there or here (a
  trait may build through this package, as `configmap` does), and a `missing`, `held` or
  `not authorable` row's by neither. A `kind` or `component` row's Type is a type a handler
  or lowering rule of this package declares contract metadata for, a `trait` row's one of
  `../traits`, so a row stops passing when its handler is removed.

Not held by a test: which handler makes the call, so a `kind` row passes while its Type has a
handler and any component of this package calls its constructor; whether a `component` row's
constructor is called; the step from `trait` to `kind`, which the change that adds the kind
component makes in the row; the Decode and Notes columns, checked for presence only; and code
outside the two packages, which is not read.

Status is one of:

- `kind`: a kind component projects the object; Type is its component `type`.
- `component`: a component that is not a kind component emits it; Notes says why there is no
  kind component.
- `trait`: a trait emits it and no component does; Type is the trait `type`.
- `missing`: authorable, with no component of this package yet. go-kure/launcher#790 adds these
  group by group. Notes names the definition (`pkg/oam/shipped`) where one ships the kind.
- `held`: authorable, with no component until something named is in place; Notes gives the
  reason. A component for it would not do what the kind is authored for, or would act
  where no check of the build reaches.
- `not authorable`: no component is planned; Notes gives the reason.

**Cluster-wide admission and API registration** (go-kure/launcher#943). The
ValidatingWebhookConfiguration, MutatingWebhookConfiguration, APIService,
ValidatingAdmissionPolicy, ValidatingAdmissionPolicyBinding, MutatingAdmissionPolicy and
MutatingAdmissionPolicyBinding kinds are `kind` rows. No dimension of the environment policy
reads what they match, where they send a request or what a policy checks. They are gated as every emitted object is, by the policy's object kind rules
(`ObjectKindPolicy`): an environment that must not emit them forbids their group, their kind,
or cluster-scoped objects, and the build refuses them on every path. What they do once
applied is out of the build's reach, and each kind's entry states it:

- **They act on every other document's objects, or on the API itself.** The API server
  applies a webhook configuration, or a bound admission policy, to the requests its rules
  match, in any namespace and from any author; an APIService hands a group and version of the
  API to the Service it names.
- **A mutating webhook or a mutating admission policy changes objects after the build,** so
  what the build checked need not hold of the object that is stored.
- **Where they send a request is not resolved at build:** a webhook's `clientConfig` (a URL
  or a Service) and an APIService's `service` are written as authored.
- **What a binding names is not resolved at build:** neither the policy of its `policyName`
  nor the parameter resources of its `paramRef`. A policy does nothing until a binding names
  it.
- **CEL is compiled by the API server,** not at build: a match condition's expression, and an
  admission policy's validations, audit annotations, variables and mutations.
- **An admission policy kind is served from a Kubernetes version:** ValidatingAdmissionPolicy
  and its binding at `admissionregistration.k8s.io/v1` from 1.30, MutatingAdmissionPolicy and
  its binding from 1.36. A cluster below that refuses the object at apply. The build does
  not check it, even for a `ClusterProfile` that states `spec.kubernetesVersion`: the build
  reads that version for the feature-gated properties and the charts it renders, never for
  the release a kind is served from. Each kind's schema and entry state it.

An RBAC grant, which launcher also emits, differs: it names its subjects, and the document
that makes the grant states it. These kinds act on objects no document of the build names.
What `manifests`, `passthrough` and template delivery do with such a document is said in
their own entries.

Decode is how the properties become the object: `hand-written parser` (a schema and parser this
package or `../traits` maintains) or a strict decode into the named upstream type, where an
unknown or wrongly typed key is an error at every depth the decoder reaches. It does not reach
inside an upstream type that unmarshals itself, where an unknown nested key is dropped unless
the row says the type is checked separately, as the CiliumNetworkPolicy row does.

| Constructor | Kind | Status | Type | Decode | Notes |
|---|---|---|---|---|---|
| `kubernetes.CreateAPIService` | apiregistration.k8s.io/v1 APIService (cluster-scoped) | kind | `apiservice` | strict decode of `APIServiceSpec` | `group`, `version`, `groupPriorityMinimum` and `versionPriority` must be written, and a `service` its `namespace` and `name`. The object is named after the component unless `objectName` names it, and the kind refuses any name but `<version>.<group>`, which the API requires. It hands a group and version of the API to the Service it names, which is not resolved at build. The priorities' ranges, the port and how `caBundle` and `insecureSkipTLSVerify` combine are left to the API server. Only the object kind rules of the environment policy apply. See "Cluster-wide admission and API registration" above. |
| `kubernetes.CreateBackendTLSPolicy` | gateway.networking.k8s.io/v1 BackendTLSPolicy | kind | `backendtlspolicy` | strict decode of `BackendTLSPolicySpec` | `targetRefs`, at least one, and `validation` with its `hostname` must be written; of a target, a CA certificate reference and a subject alternative name that are authored, the fields the API requires that the type would write empty. The hostnames it validates are not held to the allowed registries. No capability is required. No environment policy applies. |
| `kubernetes.CreateBinding` | v1 Binding | not authorable | - | - | A request body for a pod's `binding` subresource, not a stored object. |
| `kubernetes.CreateCSIDriver` | storage.k8s.io/v1 CSIDriver (cluster-scoped) | kind | `csidriver` | strict decode of `CSIDriverSpec` | The object's name, the component's or its `objectName`, is the CSI driver's name. The API documents a limit of 63 characters for it and the API server does not hold the object to that limit. Its labels and annotations are the `labels` and `annotations` properties. No environment policy applies. |
| `kubernetes.CreateCSINode` | storage.k8s.io/v1 CSINode (cluster-scoped) | not authorable | - | - | Written by the kubelet for the CSI drivers on its node. |
| `kubernetes.CreateCSIStorageCapacity` | storage.k8s.io/v1 CSIStorageCapacity | not authorable | - | - | Written by a CSI driver's provisioner. |
| `kubernetes.CreateClusterRole` | rbac.authorization.k8s.io/v1 ClusterRole (cluster-scoped) | kind | `clusterrole` | strict decode of the object, less `kind`, `apiVersion` and `metadata` | **Ungated: no capability and no environment-policy check restricts what a role grants.** A rule's `verbs` must be written, and either its `apiGroups` and `resources` or its `nonResourceURLs`; an `aggregationRule` needs a selector. The `rbac` trait emits one too, through its own hand-written parser. |
| `kubernetes.CreateClusterRoleBinding` | rbac.authorization.k8s.io/v1 ClusterRoleBinding (cluster-scoped) | kind | `clusterrolebinding` | strict decode of the object, less `kind`, `apiVersion` and `metadata` | **Ungated: no capability and no environment-policy check restricts what a role grants.** `roleRef` with its `kind` and `name` must be written, a subject's `kind` and `name`, and a ServiceAccount subject's `namespace`. The names are the author's literals. The `rbac` trait emits one too, through its own hand-written parser. |
| `kubernetes.CreateComponentStatus` | v1 ComponentStatus (cluster-scoped) | not authorable | - | - | Read-only: the API server computes it. |
| `kubernetes.CreateConfigMap` | v1 ConfigMap | kind | `configmap` | hand-written parser | The `configmap` trait builds through the same path. |
| `kubernetes.CreateControllerRevision` | apps/v1 ControllerRevision | not authorable | - | - | Written by the StatefulSet and DaemonSet controllers. |
| `kubernetes.CreateCronJob` | batch/v1 CronJob | kind | `cronjob` | strict decode of `CronJobSpec` | - |
| `kubernetes.CreateCustomResourceDefinition` | apiextensions.k8s.io/v1 CustomResourceDefinition (cluster-scoped) | component | `crd` | the manifest parser, CustomResourceDefinition documents only | The stated exception: an application takes its CRDs from upstream files (`inline` or `url`), so no kind component projects the spec. |
| `kubernetes.CreateDaemonSet` | apps/v1 DaemonSet | kind | `daemonset` | strict decode of `DaemonSetSpec`, as `replicaset` | - |
| `kubernetes.CreateDeployment` | apps/v1 Deployment | kind | `deployment` | strict decode of `DeploymentSpec`, as `replicaset` | `webservice` and `worker` build theirs through a hand-written parser of their own, as the member `role-deployment`, which no document authors. |
| `kubernetes.CreateDeviceClass` | resource.k8s.io/v1 DeviceClass (cluster-scoped) | missing | - | - | - |
| `kubernetes.CreateDeviceTaintRule` | resource.k8s.io/v1 DeviceTaintRule (cluster-scoped) | missing | - | - | - |
| `kubernetes.CreateEndpointSlice` | discovery.k8s.io/v1 EndpointSlice | kind | `endpointslice` | strict decode of the object, less `kind`, `apiVersion` and `metadata` | A slice belongs to a Service only through its `kubernetes.io/service-name` label, authored under `labels` as a literal that does not follow the Service's `objectName`. `addressType` and an endpoint's `addresses` must be written. The addresses and FQDNs of its endpoints are not artifact sources. No environment policy applies. |
| `kubernetes.CreateEndpoints` | v1 Endpoints | not authorable | - | - | Not offered: deprecated upstream in favour of EndpointSlice. |
| `kubernetes.CreateEvent` | v1 Event | not authorable | - | - | A record the system writes at run time. |
| `kubernetes.CreateEviction` | policy/v1 Eviction | not authorable | - | - | A request body for a pod's `eviction` subresource, not a stored object. |
| `kubernetes.CreateFlowSchema` | flowcontrol.apiserver.k8s.io/v1 FlowSchema (cluster-scoped) | missing | - | - | - |
| `kubernetes.CreateGRPCRoute` | gateway.networking.k8s.io/v1 GRPCRoute | kind | `grpcroute` | strict decode of `GRPCRouteSpec` | On the `httproute` kind's recipe: nothing required or filled, no environment policy, parent and backend references carried as authored, their namespaces included. The API requires no rule, backend or hostname of a GRPCRoute, as of an HTTPRoute, unlike the TCP, UDP and TLS routes. No type under `GRPCRouteSpec` unmarshals itself, so the decode reaches every depth. |
| `kubernetes.CreateGateway` | gateway.networking.k8s.io/v1 Gateway | kind | `gateway` | strict decode of `GatewaySpec` | `gatewayClassName` and `listeners` must be written, and of a listener its `name`, `port` and `protocol`; of what is authored below them, the fields the API requires that the type would write empty. `defaultScope` is an experimental-channel field. The pods a controller starts for a Gateway are not the object's to size. No capability is required: the Gateway an `httproute` trait takes from a class is not this component. No environment policy applies. |
| `kubernetes.CreateGatewayClass` | gateway.networking.k8s.io/v1 GatewayClass (cluster-scoped) | kind | `gatewayclass` | strict decode of `GatewayClassSpec` | `controllerName` must be written, and of a `parametersRef` that is authored its `group`, `kind` and `name`. No capability is required. No environment policy applies. |
| `kubernetes.CreateHTTPRoute` | gateway.networking.k8s.io/v1 HTTPRoute | kind | `httproute` | strict decode of `HTTPRouteSpec` | No type under `HTTPRouteSpec` unmarshals itself, so the decode reaches every depth. The `httproute` trait, which `expose` lowers onto, builds its own HTTPRoute with a hand-written parser. Only the trait feeds the NetworkPolicy synthesis, takes its parent from a Gateway class and is held to the policy's capability lists. |
| `kubernetes.CreateHorizontalPodAutoscaler` | autoscaling/v2 HorizontalPodAutoscaler | kind | `horizontalpodautoscaler` | strict decode of `HorizontalPodAutoscalerSpec` | `scaleTargetRef` and `maxReplicas` must be written. `maxReplicas` is held to the environment policy's replica maximum. The `scaler` trait emits one for its workload too, through its own parser. |
| `kubernetes.CreateIPAddress` | networking.k8s.io/v1 IPAddress (cluster-scoped) | not authorable | - | - | Allocated by the API server for a Service. |
| `kubernetes.CreateIngress` | networking.k8s.io/v1 Ingress | kind | `ingress` | strict decode of `IngressSpec` | The `ingress` trait, which `expose` lowers onto, builds its own Ingress with a hand-written parser. Only the trait feeds the NetworkPolicy synthesis and is held to the platform's hostname constraint and the policy's capability lists. |
| `kubernetes.CreateIngressClass` | networking.k8s.io/v1 IngressClass (cluster-scoped) | kind | `ingressclass` | strict decode of `IngressClassSpec` | The object is named after the component unless `objectName` names it. Its labels and annotations are the `labels` and `annotations` properties, the default-class annotation (`ingressclass.kubernetes.io/is-default-class`) included. `controller` must be written. No environment policy applies. |
| `kubernetes.CreateJob` | batch/v1 Job | kind | `job` | strict decode of `JobSpec` | - |
| `kubernetes.CreateLease` | coordination.k8s.io/v1 Lease | not authorable | - | - | Written at run time by its holder: a leader-election client, or the kubelet for its node's heartbeat. |
| `kubernetes.CreateLimitRange` | v1 LimitRange | kind | `limitrange` | strict decode of `LimitRangeSpec` | - |
| `kubernetes.CreateListenerSet` | gateway.networking.k8s.io/v1 ListenerSet | kind | `listenerset` | strict decode of `ListenerSetSpec` | `parentRef` with its `name` and `listeners`, at least one, must be written, and of each listener its `name`, `port` and `protocol`, as on a Gateway's. No capability is required. No environment policy applies. |
| `kubernetes.CreateMutatingAdmissionPolicy` | admissionregistration.k8s.io/v1 MutatingAdmissionPolicy (cluster-scoped) | kind | `mutatingadmissionpolicy` | strict decode of `MutatingAdmissionPolicySpec` | As the `validatingadmissionpolicy` row for `matchConstraints`, `paramKind`, match conditions and variables, its rules taking only CREATE, UPDATE and CONNECT; at least one of `mutations` must be written, each with its `patchType` and, for ApplyConfiguration or JSONPatch, the patch of that type with its `expression`, and `reinvocationPolicy`, which the API server does not default. It changes objects of any namespace after the build, so what the build checked need not hold of what is stored. Served from Kubernetes 1.36. Only the object kind rules of the environment policy apply. See "Cluster-wide admission and API registration" above. |
| `kubernetes.CreateMutatingAdmissionPolicyBinding` | admissionregistration.k8s.io/v1 MutatingAdmissionPolicyBinding (cluster-scoped) | kind | `mutatingadmissionpolicybinding` | strict decode of `MutatingAdmissionPolicyBindingSpec` | As the `validatingadmissionpolicybinding` row, without `validationActions`. It puts a MutatingAdmissionPolicy into effect. Served from Kubernetes 1.36. See "Cluster-wide admission and API registration" above. |
| `kubernetes.CreateMutatingWebhookConfiguration` | admissionregistration.k8s.io/v1 MutatingWebhookConfiguration (cluster-scoped) | kind | `mutatingwebhookconfiguration` | strict decode of the object, less `kind`, `apiVersion` and `metadata` | As the `validatingwebhookconfiguration` row, and it changes objects of any namespace after the build, so what the build checked need not hold of what is stored. `reinvocationPolicy` is written as authored. See "Cluster-wide admission and API registration" above. |
| `kubernetes.CreateNamespace` | v1 Namespace (cluster-scoped) | kind | `namespace` | strict decode of `NamespaceSpec` | The component name is the Namespace's name. Its labels and annotations are the `labels` and `annotations` properties. |
| `kubernetes.CreateNetworkPolicy` | networking.k8s.io/v1 NetworkPolicy | kind | `networkpolicy` | strict decode of `NetworkPolicySpec` | No type under `NetworkPolicySpec` unmarshals itself except `intstr.IntOrString` (a port), a scalar with no nested key to drop. The `networkpolicy` trait builds its own NetworkPolicy with a hand-written parser and scopes it to its component's pods; the kind selects what the author wrote. The transform's NetworkPolicy synthesis in `pkg/oam` emits NetworkPolicies of its own and reads neither. |
| `kubernetes.CreateNode` | v1 Node (cluster-scoped) | not authorable | - | - | Registered by the kubelet. |
| `kubernetes.CreatePersistentVolume` | v1 PersistentVolume (cluster-scoped) | kind | `persistentvolume` | strict decode of `PersistentVolumeSpec` | Held to environment policy on every path that produces one. |
| `kubernetes.CreatePersistentVolumeClaim` | v1 PersistentVolumeClaim | kind | `persistentvolumeclaim` | hand-written parser | The `pvc` trait builds through the same path. |
| `kubernetes.CreatePod` | v1 Pod | kind | `pod` | strict decode of `PodSpec` | Held to environment policy by the check the rendered paths run on a Pod; `ephemeralContainers`, `priority` and `overhead` refused. |
| `kubernetes.CreatePodDisruptionBudget` | policy/v1 PodDisruptionBudget | kind | `poddisruptionbudget` | strict decode of `PodDisruptionBudgetSpec` | No top-level field is required; a defective match expression of `selector` is refused. No environment policy applies. The `scaler` trait emits one for its workload too (`enablePDB`), through its own parser. |
| `kubernetes.CreatePodTemplate` | v1 PodTemplate | kind | `podtemplate` | strict decode of the object's `template` (`PodTemplateSpec`) | Held to environment policy by the check the rendered paths run on a PodTemplate; the pod spec is held to the `pod` kind's refusals, and `activeDeadlineSeconds` is allowed. Stored, not run: no selector labels of the handler's, not a trait target. |
| `kubernetes.CreatePriorityClass` | scheduling.k8s.io/v1 PriorityClass (cluster-scoped) | kind | `priorityclass` | strict decode of the object, less `kind`, `apiVersion` and `metadata` | The object is named after the component unless `objectName` names it. Its labels and annotations are the `labels` and `annotations` properties. An unauthored `value` is emitted as `0`. No environment policy applies. |
| `kubernetes.CreatePriorityLevelConfiguration` | flowcontrol.apiserver.k8s.io/v1 PriorityLevelConfiguration (cluster-scoped) | missing | - | - | - |
| `kubernetes.CreateRangeAllocation` | v1 RangeAllocation (cluster-scoped) | not authorable | - | - | The API server's own allocation record. |
| `kubernetes.CreateReferenceGrant` | gateway.networking.k8s.io/v1 ReferenceGrant | kind | `referencegrant` | strict decode of `ReferenceGrantSpec` | `from` and `to` must be written, and of a source its `group`, `kind` and `namespace`, of a target its `group` and `kind`. The grant is emitted in the build namespace, which is the namespace it allows references into. No capability is required. No environment policy applies. |
| `kubernetes.CreateReplicaSet` | apps/v1 ReplicaSet | kind | `replicaset` | strict decode of `ReplicaSetSpec` | Held to environment policy by the check the rendered paths run on a ReplicaSet; the pod template is held to the `pod` kind's refusals, `activeDeadlineSeconds` is refused, and the template gains the selector labels. |
| `kubernetes.CreateReplicationController` | v1 ReplicationController | kind | `replicationcontroller` | strict decode of `ReplicationControllerSpec` | Held to environment policy by the check the rendered paths run on a ReplicationController; the pod template is held as the `replicaset` kind's is, `activeDeadlineSeconds` is refused, and the template gains the selector labels. `selector` is optional. |
| `kubernetes.CreateResourceClaim` | resource.k8s.io/v1 ResourceClaim | missing | - | - | - |
| `kubernetes.CreateResourceClaimTemplate` | resource.k8s.io/v1 ResourceClaimTemplate | missing | - | - | - |
| `kubernetes.CreateResourceQuota` | v1 ResourceQuota | kind | `resourcequota` | strict decode of `ResourceQuotaSpec` | - |
| `kubernetes.CreateResourceSlice` | resource.k8s.io/v1 ResourceSlice (cluster-scoped) | missing | - | - | - |
| `kubernetes.CreateRole` | rbac.authorization.k8s.io/v1 Role | kind | `role` | strict decode of the object, less `kind`, `apiVersion` and `metadata` | **Ungated: no capability and no environment-policy check restricts what a role grants.** A rule's `verbs`, `apiGroups` and `resources` must be written; `nonResourceURLs` are refused. The `rbac` trait emits one too, through its own hand-written parser. |
| `kubernetes.CreateRoleBinding` | rbac.authorization.k8s.io/v1 RoleBinding | kind | `rolebinding` | strict decode of the object, less `kind`, `apiVersion` and `metadata` | **Ungated: no capability and no environment-policy check restricts what a role grants.** `roleRef` with its `kind` and `name` must be written, and a subject's `kind` and `name`. The names are the author's literals. The `rbac` trait emits one too, through its own hand-written parser. |
| `kubernetes.CreateRuntimeClass` | node.k8s.io/v1 RuntimeClass (cluster-scoped) | kind | `runtimeclass` | strict decode of the object, less `kind`, `apiVersion` and `metadata` | The object is named after the component unless `objectName` names it. Its labels and annotations are the `labels` and `annotations` properties. No environment policy applies. |
| `kubernetes.CreateSecret` | v1 Secret | kind | `secret` | hand-written parser | The `helm` component's `secretValues` synthesizes a `secret` trait with literal values, which builds through the same path. Refused under a policy that forbids explicit secrets, on either path. |
| `kubernetes.CreateService` | v1 Service | kind | `service` | hand-written parser | - |
| `kubernetes.CreateServiceAccount` | v1 ServiceAccount | kind | `serviceaccount` | hand-written parser | - |
| `kubernetes.CreateServiceCIDR` | networking.k8s.io/v1 ServiceCIDR (cluster-scoped) | kind | `servicecidr` | strict decode of `ServiceCIDRSpec` | The object is named after the component unless `objectName` names it. Its labels and annotations are the `labels` and `annotations` properties. At least one of `cidrs` must be written. No environment policy applies. |
| `kubernetes.CreateStatefulSet` | apps/v1 StatefulSet | kind | `statefulset` | strict decode of `StatefulSetSpec`, as `replicaset` | A claim template is a raw PersistentVolumeClaim; the Cluster Profile's default storage class fills one that authors none. |
| `kubernetes.CreateStorageClass` | storage.k8s.io/v1 StorageClass (cluster-scoped) | kind | `storageclass` | strict decode of the object, less `kind`, `apiVersion` and `metadata` | The object is named after the component unless `objectName` names it. Its labels and annotations are the `labels` and `annotations` properties, the default-class annotation (`storageclass.kubernetes.io/is-default-class`) included. No environment policy applies. |
| `kubernetes.CreateTCPRoute` | gateway.networking.k8s.io/v1 TCPRoute | kind | `tcproute` | strict decode of `TCPRouteSpec` | No type under `TCPRouteSpec` unmarshals itself, so the decode reaches every depth. The kind refuses a route without `rules`, a rule without `backendRefs` and a Service backend without its `port`, which the API server refuses too; of a parent and a backend that are authored, the `name` must be written. A parent and a backend of another namespace are written as authored, as the `httproute` kind writes them. No capability is required. No environment policy applies. |
| `kubernetes.CreateTLSRoute` | gateway.networking.k8s.io/v1 TLSRoute | kind | `tlsroute` | strict decode of `TLSRouteSpec` | As the `tcproute` row, and the kind refuses a route without `hostnames` too, which the API requires of a TLSRoute. The host names are not held to the allowed registries, and their form is left to the API server. |
| `kubernetes.CreateUDPRoute` | gateway.networking.k8s.io/v1 UDPRoute | kind | `udproute` | strict decode of `UDPRouteSpec` | As the `tcproute` row: the decode reaches every depth, the kind refuses a route without `rules`, a rule without `backendRefs` and a Service backend without its `port`, and a parent and a backend of another namespace are written as authored. No capability is required. No environment policy applies. |
| `kubernetes.CreateValidatingAdmissionPolicy` | admissionregistration.k8s.io/v1 ValidatingAdmissionPolicy (cluster-scoped) | kind | `validatingadmissionpolicy` | strict decode of `ValidatingAdmissionPolicySpec` | The object is named after the component unless `objectName` names it. `matchConstraints` must be written with at least one rule, and a rule names at least one operation, API group, API version and resource; at least one of `validations` and `auditAnnotations`; a validation its `expression`, an audit annotation its `key` and `valueExpression`, a match condition and a variable their `name` and `expression`, and an authored `paramKind` its `apiVersion` and `kind`; a selector's match expression is checked as every selector's is. Once bound, it can deny writes for the whole cluster. CEL is compiled by the API server, and the form of every other value (the enumerations the schema does not declare, names and their uniqueness) is left to it. Served from Kubernetes 1.30. Only the object kind rules of the environment policy apply. See "Cluster-wide admission and API registration" above. |
| `kubernetes.CreateValidatingAdmissionPolicyBinding` | admissionregistration.k8s.io/v1 ValidatingAdmissionPolicyBinding (cluster-scoped) | kind | `validatingadmissionpolicybinding` | strict decode of `ValidatingAdmissionPolicyBindingSpec` | `policyName` and at least one of `validationActions` must be written; an authored `paramRef` holds exactly one of `name` and `selector`, and its `parameterNotFoundAction`; an authored `matchResources` is checked as a policy's `matchConstraints`, without requiring a rule. It puts a ValidatingAdmissionPolicy into effect. Neither the policy nor the parameter is resolved at build. Served from Kubernetes 1.30. Only the object kind rules of the environment policy apply. See "Cluster-wide admission and API registration" above. |
| `kubernetes.CreateValidatingWebhookConfiguration` | admissionregistration.k8s.io/v1 ValidatingWebhookConfiguration (cluster-scoped) | kind | `validatingwebhookconfiguration` | strict decode of the object, less `kind`, `apiVersion` and `metadata` | The object is named after the component unless `objectName` names it. A webhook's `name`, `clientConfig`, `sideEffects` and at least one of `admissionReviewVersions` must be written; `clientConfig` holds exactly one of `url` and `service`, and a service its `namespace` and `name`; a rule names at least one operation, API group, API version and resource; a match condition its `name` and `expression`; a selector's match expression is checked as every selector's is. The API server calls the webhooks on the requests of any namespace their rules match. Neither the URL nor the Service is resolved at build, and a match condition's CEL expression is compiled by the API server. The form of every other value (a webhook's name, the enumerations the schema does not declare, the timeout's range) is left to the API server. Only the object kind rules of the environment policy apply. See "Cluster-wide admission and API registration" above. |
| `kubernetes.CreateVolumeAttachment` | storage.k8s.io/v1 VolumeAttachment (cluster-scoped) | not authorable | - | - | Written by the attach/detach controller. |
| `kubernetes.CreateVolumeAttributesClass` | storage.k8s.io/v1 VolumeAttributesClass (cluster-scoped) | kind | `volumeattributesclass` | strict decode of the object, less `kind`, `apiVersion` and `metadata` | The object is named after the component unless `objectName` names it. Its labels and annotations are the `labels` and `annotations` properties. `driverName` and at least one of `parameters` must be written. No environment policy applies. |
| `certmanager.CreateCertificate` | cert-manager.io/v1 Certificate | kind | `certificate` | strict decode of `CertificateSpec` | Its labels and annotations are the `labels` and `annotations` properties. `secretName` and `issuerRef` with its `name` must be written. A keystore password in the object is refused under a policy that forbids explicit secrets. No capability is required. The Secret `secretName` names is the one the late-maker check sees it make (go-kure/launcher#1086). The `certificate` trait builds a Certificate for a workload through the same constructor, from a hand-written parser. |
| `certmanager.CreateCertificateRequest` | cert-manager.io/v1 CertificateRequest | not authorable | - | - | A one-shot request cert-manager creates for a Certificate. |
| `certmanager.CreateChallenge` | acme.cert-manager.io/v1 Challenge | not authorable | - | - | Created by cert-manager's ACME issuer. |
| `certmanager.CreateClusterIssuer` | cert-manager.io/v1 ClusterIssuer (cluster-scoped) | kind | `clusterissuer` | strict decode of `IssuerSpec` | Its labels and annotations are the `labels` and `annotations` properties. No top-level field must be written; of an issuer type that is authored, the fields the API requires that the type would write empty. The cpu and memory of an ACME HTTP01 solver's pod template are held to the policy's maxima. No capability is required. |
| `certmanager.CreateIssuer` | cert-manager.io/v1 Issuer | kind | `issuer` | strict decode of `IssuerSpec` | As `clusterissuer`, in the build namespace. Its labels and annotations are the `labels` and `annotations` properties. |
| `certmanager.CreateOrder` | acme.cert-manager.io/v1 Order | not authorable | - | - | Created by cert-manager's ACME issuer. |
| `cilium.CreateCiliumBGPAdvertisement` | cilium.io/v2 CiliumBGPAdvertisement (cluster-scoped) | kind | `cilium-bgpadvertisement` | strict decode of `CiliumBGPAdvertisementSpec` | The object is named after the component unless `objectName` names it. Its labels and annotations are the `labels` and `annotations` properties; a peer configuration selects it by its labels. The CRD's five rules on an entry's type are checked. No environment policy applies. |
| `cilium.CreateCiliumBGPClusterConfig` | cilium.io/v2 CiliumBGPClusterConfig (cluster-scoped) | kind | `cilium-bgpclusterconfig` | strict decode of `CiliumBGPClusterConfigSpec` | The object is named after the component unless `objectName` names it. Its labels and annotations are the `labels` and `annotations` properties. A peer's address is not held to the allowed registries. No environment policy applies. |
| `cilium.CreateCiliumBGPNodeConfig` | cilium.io/v2 CiliumBGPNodeConfig (cluster-scoped) | not authorable | - | - | Generated by the Cilium operator from a CiliumBGPClusterConfig. |
| `cilium.CreateCiliumBGPNodeConfigOverride` | cilium.io/v2 CiliumBGPNodeConfigOverride (cluster-scoped) | kind | `cilium-bgpnodeconfigoverride` | strict decode of `CiliumBGPNodeConfigOverrideSpec` | The object overrides the CiliumBGPNodeConfig of the same name: `objectName` sets it where the component name is not that name. Its labels and annotations are the `labels` and `annotations` properties. No environment policy applies. |
| `cilium.CreateCiliumBGPPeerConfig` | cilium.io/v2 CiliumBGPPeerConfig (cluster-scoped) | kind | `cilium-bgppeerconfig` | strict decode of `CiliumBGPPeerConfigSpec` | The object is named after the component unless `objectName` names it. Its labels and annotations are the `labels` and `annotations` properties. The CRD's rule on `timers` is checked on its two fields as authored or as the CRD defaults them. `authSecretRef` names a Secret and holds no secret. No environment policy applies. |
| `cilium.CreateCiliumCIDRGroup` | cilium.io/v2 CiliumCIDRGroup (cluster-scoped) | kind | `cilium-cidrgroup` | strict decode of `CiliumCIDRGroupSpec` | The object is named after the component unless `objectName` names it, and a Cilium network policy refers to it by that name. Its labels and annotations are the `labels` and `annotations` properties; a policy selects a group by its labels. No environment policy applies. |
| `cilium.CreateCiliumClusterwideEnvoyConfig` | cilium.io/v2 CiliumClusterwideEnvoyConfig (cluster-scoped) | held | - | - | As the CiliumEnvoyConfig row, which shares its spec type, and cluster-scoped: its `resources` are raw Envoy configuration no build-time rule can read, and its `services` forward the traffic of the Services they name to an Envoy listener (go-kure/launcher#790). |
| `cilium.CreateCiliumClusterwideNetworkPolicy` | cilium.io/v2 CiliumClusterwideNetworkPolicy (cluster-scoped) | kind | `cilium-clusterwidenetworkpolicy` | strict decode of `spec` and `specs` into the Cilium `Rule` | The decode and the unknown-key check of the `cilium-networkpolicy` kind (`builtin.UnknownCiliumKeyPath`). A rule selects endpoints or nodes, exactly one of the two. The fields a rule requires are read from the CRD of the linked module. Its labels and annotations are the `labels` and `annotations` properties. No environment policy applies. |
| `cilium.CreateCiliumEgressGatewayPolicy` | cilium.io/v2 CiliumEgressGatewayPolicy (cluster-scoped) | kind | `cilium-egressgatewaypolicy` | strict decode of `CiliumEgressGatewayPolicySpec` | The object is named after the component unless `objectName` names it. Its labels and annotations are the `labels` and `annotations` properties. The CRD's rule on `egressIP` is a value rule and the API server's. No address or CIDR is held to the allowed registries. No environment policy applies. |
| `cilium.CreateCiliumEndpoint` | cilium.io/v2 CiliumEndpoint | not authorable | - | - | Written by the Cilium agent. |
| `cilium.CreateCiliumEnvoyConfig` | cilium.io/v2 CiliumEnvoyConfig | held | - | - | Its `resources` are raw Envoy configuration, in the API's words "Envoy xDS resources" (listeners, routes, clusters, endpoints and TLS secrets), each an opaque `Any` the CRD keeps unpruned, and its `services` forward the traffic of the Services they name to an Envoy listener. No build-time rule can read that configuration: the kind would be a way round every rule a policy holds a route, a network policy or a Secret to (go-kure/launcher#790). |
| `cilium.CreateCiliumIdentity` | cilium.io/v2 CiliumIdentity (cluster-scoped) | not authorable | - | - | Written by Cilium when it allocates an identity. |
| `cilium.CreateCiliumLoadBalancerIPPool` | cilium.io/v2 CiliumLoadBalancerIPPool (cluster-scoped) | kind | `cilium-loadbalancerippool` | strict decode of `CiliumLoadBalancerIPPoolSpec` | The object is named after the component unless `objectName` names it. Its labels and annotations are the `labels` and `annotations` properties. An authored `disabled: false` is the API's default and is not written. No environment policy applies. |
| `cilium.CreateCiliumLocalRedirectPolicy` | cilium.io/v2 CiliumLocalRedirectPolicy | kind | `cilium-localredirectpolicy` | strict decode of `CiliumLocalRedirectPolicySpec` | The object is named after the component unless `objectName` names it. Its labels and annotations are the `labels` and `annotations` properties. The CRD's choice of one frontend matcher is checked; its three rules against a change are the API server's. No environment policy applies. |
| `cilium.CreateCiliumNetworkPolicy` | cilium.io/v2 CiliumNetworkPolicy | kind | `cilium-networkpolicy` | strict decode of `spec` and `specs` into the Cilium `Rule` | The endpoint selector, the ICMP field and the rule label unmarshal themselves and drop an unknown key; the kind refuses one by its path at every position that holds any of them (`builtin.UnknownCiliumKeyPath`), and a test holds the list of such types to the Cilium API. The `cilium-networkpolicy` trait builds its own CiliumNetworkPolicy from one rule's `endpointSelector`, `ingress` and `egress`, with the same decode, the same check and the kind's required list cut to those three fields. |
| `cilium.CreateCiliumNode` | cilium.io/v2 CiliumNode (cluster-scoped) | not authorable | - | - | Written by the Cilium agent for its node. |
| `cilium.CreateCiliumNodeConfig` | cilium.io/v2 CiliumNodeConfig | kind | `cilium-nodeconfig` | strict decode of `CiliumNodeConfigSpec` | The object is named after the component unless `objectName` names it. Its labels and annotations are the `labels` and `annotations` properties. The keys and the values of `defaults` are not checked. No environment policy applies. |
| `cnpg.CreateBackup` | postgresql.cnpg.io/v1 Backup | kind | `cnpg-backup` | strict decode of `BackupSpec` | The object is named after the component unless `objectName` names it. Its labels and annotations are the `labels` and `annotations` properties. A one-shot request: the API refuses every change of its spec, and applied again it runs nothing. No environment policy applies. |
| `cnpg.CreateCluster` | postgresql.cnpg.io/v1 Cluster | kind | `cnpg-cluster` | strict decode of `ClusterSpec` | `postgresql` lowers onto it. |
| `cnpg.CreateClusterImageCatalog` | postgresql.cnpg.io/v1 ClusterImageCatalog (cluster-scoped) | kind | `cnpg-clusterimagecatalog` | strict decode of `ImageCatalogSpec` | As `cnpg-imagecatalog`, with no namespace. Its labels and annotations are the `labels` and `annotations` properties. |
| `cnpg.CreateDatabase` | postgresql.cnpg.io/v1 Database | kind | `cnpg-database` | strict decode of `DatabaseSpec` | `postgresql` lowers onto it. |
| `cnpg.CreateDatabaseRole` | postgresql.cnpg.io/v1 DatabaseRole | kind | `cnpg-databaserole` | strict decode of `DatabaseRoleSpec` | The object is named after the component unless `objectName` names it. Its labels and annotations are the `labels` and `annotations` properties. The CRD's rules on a new object are checked, those on a client certificate's `duration` and `renewBefore` among them; its rules against a change are the API server's. `passwordSecret` and `password` hold a Secret's name, a mode and generation criteria, and no secret. No environment policy applies. |
| `cnpg.CreateFailoverQuorum` | postgresql.cnpg.io/v1 FailoverQuorum | not authorable | - | - | Written by the CloudNativePG operator. |
| `cnpg.CreateImageCatalog` | postgresql.cnpg.io/v1 ImageCatalog | kind | `cnpg-imagecatalog` | strict decode of `ImageCatalogSpec` | The object is named after the component unless `objectName` names it, and a Cluster refers to it by that name. Its labels and annotations are the `labels` and `annotations` properties. The CRD's two rules (one image per major version, one component image per key) are checked. Every image it names is held to the policy's allowed registries. |
| `cnpg.CreateObjectStore` | barmancloud.cnpg.io/v1 ObjectStore | kind | `cnpg-objectstore` | strict decode of `ObjectStoreSpec` | `postgresql` lowers onto it. |
| `cnpg.CreatePooler` | postgresql.cnpg.io/v1 Pooler | kind | `cnpg-pooler` | strict decode of `PoolerSpec` | `postgresql` lowers onto it. |
| `cnpg.CreatePublication` | postgresql.cnpg.io/v1 Publication | kind | `cnpg-publication` | strict decode of `PublicationSpec` | The object is named after the component unless `objectName` names it. Its labels and annotations are the `labels` and `annotations` properties. The CRD's three rules on a target are checked; its four against a change are the API server's. No environment policy applies. |
| `cnpg.CreateScheduledBackup` | postgresql.cnpg.io/v1 ScheduledBackup | kind | `cnpg-scheduledbackup` | strict decode of `ScheduledBackupSpec` | The object is named after the component unless `objectName` names it. Its labels and annotations are the `labels` and `annotations` properties. The schedule is not parsed (`postgresql`, which lowers onto it, parses its `backup.schedules`). No environment policy applies. |
| `cnpg.CreateSubscription` | postgresql.cnpg.io/v1 Subscription | kind | `cnpg-subscription` | strict decode of `SubscriptionSpec` | The object is named after the component unless `objectName` names it. Its labels and annotations are the `labels` and `annotations` properties. The CRD's three rules refuse a change and are the API server's. No environment policy applies. |
| `externalsecrets.CreateClusterExternalSecret` | external-secrets.io/v1 ClusterExternalSecret (cluster-scoped) | kind | `clusterexternalsecret` | strict decode of `ClusterExternalSecretSpec` | The object is named after the component unless `objectName` names it. Its labels and annotations are the `labels` and `annotations` properties; those of the ExternalSecrets it creates are `externalSecretMetadata`. `externalSecretSpec` must be written, with what an `externalsecret` requires. `externalSecretSpec.target.manifest` is held to the environment policy as on an `externalsecret`. |
| `externalsecrets.CreateClusterSecretStore` | external-secrets.io/v1 ClusterSecretStore (cluster-scoped) | kind | `clustersecretstore` | strict decode of `SecretStoreSpec` | The object is named after the component unless `objectName` names it. Its labels and annotations are the `labels` and `annotations` properties. `provider` must be written with exactly one provider; of that provider, the fields the API requires that the type would write empty, and the four it would default. A credential written as a `value`, and the data of the `fake` provider, are refused under a policy that forbids explicit secrets. No capability is required. |
| `externalsecrets.CreateExternalSecret` | external-secrets.io/v1 ExternalSecret | kind | `externalsecret` | strict decode of `ExternalSecretSpec` | Its labels and annotations are the `labels` and `annotations` properties. No top-level field must be written. A generator named as the source of one key of `data` is refused. A `target.manifest` whose `apiVersion` is no API version is refused. A `target.manifest` of a kind the environment policy checks (a workload, a claim, a PersistentVolume, a HorizontalPodAutoscaler) is refused, and a core Secret there under a policy that forbids explicit secrets. No capability is required. Its target Secret (`target.name`, else the object's name), under a `creationPolicy` that creates it and with no `target.manifest`, is the one the late-maker check sees it make (go-kure/launcher#1086). The `external-secret` trait builds an ExternalSecret for a workload through the same constructor, from a hand-written parser. |
| `externalsecrets.CreateSecretStore` | external-secrets.io/v1 SecretStore | kind | `secretstore` | strict decode of `SecretStoreSpec` | As `clustersecretstore`, in the build namespace. Its labels and annotations are the `labels` and `annotations` properties. |
| `fluxcd.CreateAlert` | notification.toolkit.fluxcd.io/v1 Alert | kind | `fluxcd-alert` | strict decode of `AlertSpec` | `providerRef` with its `name` and `eventSources` must be written, and of a source its `kind` and `name`: the fields the linked Go source marks required, not held to a CRD. A source's `namespace` is written as authored. It lands in the Flux namespace when one is set. No environment policy applies. The type name carries a prefix: an alert, in this package, also reads as an alerting rule. |
| `fluxcd.CreateArtifactGenerator` | source.extensions.fluxcd.io/v1beta1 ArtifactGenerator | kind | `artifactgenerator` | strict decode of `ArtifactGeneratorSpec` | `sources` and `artifacts` must be written; of a source its `alias`, `kind` and `name`, of an artifact its `name` and `copy`, of a copy its `from` and `to`: the fields the linked Go source marks required, not held to a CRD. A source's `namespace`, an artifact's `namespace` and `serviceAccountName` are written as authored. The API's expression rules, which hold an artifact's `name` to an object name and its `namespace` to a namespace name where no `pathPattern` is set, are not checked. Of the five fields the v2.3 source-watcher API adds, four are written as authored, and `managedNamespaces` is refused whatever its value: it hands the controller the lifecycle of cluster-scoped Namespaces, which it creates, adopts and, with `prune`, deletes with everything in them (below). It lands in the Flux namespace when one is set. No environment policy applies. |
| `fluxcd.CreateBucket` | source.toolkit.fluxcd.io/v1 Bucket | kind | `bucket` | strict decode of `BucketSpec` | - |
| `fluxcd.CreateExternalArtifact` | source.toolkit.fluxcd.io/v1 ExternalArtifact | not authorable | - | - | Written by the controller that produces the artifact. |
| `fluxcd.CreateFluxInstance` | fluxcd.controlplane.io/v1 FluxInstance | held | - | - | A FluxInstance is the installation of Flux itself, not an application's object: its spec lists "the controllers to install", and the API accepts one name for it, `flux`. A component type would let an application author the cluster's Flux (go-kure/launcher#790). |
| `fluxcd.CreateFluxReport` | fluxcd.controlplane.io/v1 FluxReport | not authorable | - | - | Written by the Flux operator. |
| `fluxcd.CreateGitRepository` | source.toolkit.fluxcd.io/v1 GitRepository | kind | `gitrepository` | strict decode of `GitRepositorySpec` | - |
| `fluxcd.CreateHelmChart` | source.toolkit.fluxcd.io/v1 HelmChart | kind | `helmchart` | strict decode of `HelmChartSpec` | - |
| `fluxcd.CreateHelmRelease` | helm.toolkit.fluxcd.io/v2 HelmRelease | kind | `helmrelease` | strict decode of `HelmReleaseSpec` | `helm` lowers onto it. Against an existing source, or an OCI chart helm-controller fetches itself (`chart.kind: OCIRepository`), whose `chart.spec.url` is held to the allowed registries. |
| `fluxcd.CreateHelmRepository` | source.toolkit.fluxcd.io/v1 HelmRepository | kind | `helmrepository` | strict decode of `HelmRepositorySpec` | - |
| `fluxcd.CreateImagePolicy` | image.toolkit.fluxcd.io/v1 ImagePolicy | kind | `imagepolicy` | strict decode of `ImagePolicySpec` | `imageRepositoryRef` with its `name` and `policy` must be written, and of a `semver` policy its `range`: the fields the linked Go source marks required, not held to a CRD. The repository's `namespace` is written as authored. `interval` is held to the pattern of a Flux duration; the API's two expression rules, which tie it to `digestReflectionPolicy: Always`, are not checked. It lands in the Flux namespace when one is set. No environment policy applies. |
| `fluxcd.CreateImageRepository` | image.toolkit.fluxcd.io/v1 ImageRepository | kind | `imagerepository` | strict decode of `ImageRepositorySpec` | `image` and `interval` must be written, and of an authored `secretRef`, `proxySecretRef` or `certSecretRef` its `name`, of an authored `accessFrom` its `namespaceSelectors`: the fields the linked Go source marks required, not held to a CRD. `interval` and `timeout` are each held to the pattern of their field; `timeout` takes no `h`, and one of an hour or more is written in minutes. It lands in the Flux namespace when one is set. The registry of `image` is held to the allowed registries of the environment policy; no tag rule applies. |
| `fluxcd.CreateImageUpdateAutomation` | image.toolkit.fluxcd.io/v1 ImageUpdateAutomation | kind | `imageupdateautomation` | strict decode of `ImageUpdateAutomationSpec` | `sourceRef` with its `kind` and `name` and `interval` must be written, and of an authored `git` its `commit` with the author's `email`: the fields the linked Go source marks required, not held to a CRD. `sourceRef.kind` is defaulted by the API and required here, since the type writes it empty. The source's `namespace` is written as authored, and so is where the automation pushes. `interval` and `policyChangeDelay` are each held to the pattern of a Flux duration. It lands in the Flux namespace when one is set. No environment policy applies. |
| `fluxcd.CreateKustomization` | kustomize.toolkit.fluxcd.io/v1 Kustomization | kind | `fluxcd-kustomization` | strict decode of `KustomizationSpec` | `oci` lowers onto it. `targetNamespace` is never defaulted. |
| `fluxcd.CreateOCIRepository` | source.toolkit.fluxcd.io/v1 OCIRepository | kind | `ocirepository` | strict decode of `OCIRepositorySpec` | `oci` lowers onto it. |
| `fluxcd.CreateProvider` | notification.toolkit.fluxcd.io/v1 Provider | kind | `fluxcd-provider` | strict decode of `ProviderSpec` | `type` must be written, and of an authored `secretRef`, `proxySecretRef` or `certSecretRef` its `name`: the fields the linked Go source marks required, not held to a CRD. `timeout` is held to the pattern of its field: it takes no `h`, and one of an hour or more is written in minutes. It lands in the Flux namespace when one is set. A user or a password in `address` is refused. Under a policy that forbids explicit secrets an `address` that is the credential is refused too: that of `discord`, `generic`, `generic-hmac`, `googlechat`, `lark`, `msteams`, `rocket` and `slack`, and an `azureeventhub` address that holds `SharedAccessKey`. |
| `fluxcd.CreateReceiver` | notification.toolkit.fluxcd.io/v1 Receiver | kind | `fluxcd-receiver` | strict decode of `ReceiverSpec` | `type` and `resources` must be written, of each resource its `kind` and `name`, of an authored `secretRef` its `name`, and of an OIDC provider its `issuerURL` and `validations` with the fields of each validation and variable: the fields the linked Go source marks required, not held to a CRD. A resource's `apiVersion` must be written unless the controller defaults it for the kind. `interval` is held to the pattern of a Flux duration. It lands in the Flux namespace when one is set. No environment policy applies. |
| `fluxcd.CreateResourceSet` | fluxcd.controlplane.io/v1 ResourceSet | held | - | - | Its `resourcesTemplate` is, in the API's words, "a Go template that generates the list of Kubernetes resources to reconcile". The operator renders it on the cluster, so no build sees the objects and none can be held to a rule: the kind would be a way round every rule a policy holds a workload or a Secret to (go-kure/launcher#790). |
| `fluxcd.CreateResourceSetInputProvider` | fluxcd.controlplane.io/v1 ResourceSetInputProvider | kind | `resourcesetinputprovider` | strict decode of `ResourceSetInputProviderSpec` | `type` must be written, of an authored `secretRef` or `certSecretRef` its `name` and of a schedule its `cron`: the fields the linked Go source marks required. A schedule's `window` is held to the pattern of a Flux duration by its authored text; `filter.limit` cannot be authored as 0, nor a schedule's `timeZone` as empty. It lands in the Flux namespace when one is set. A user or a password in `url` is refused, and the host of `url` is held to the allowed registries of the environment policy. |
| `garage.CreateGarageBucket` | garage.rajsingh.info/v1beta1 GarageBucket | kind | `garage-bucket` | strict decode of `GarageBucketSpec` | The object is named after the component unless `objectName` names it, which is also the bucket's name in Garage unless `globalAlias` is set. Its labels and annotations are the `labels` and `annotations` properties. What the Garage operator's validation refuses of a new object without reading the cluster is refused. No environment policy applies. |
| `garage.CreateGarageKey` | garage.rajsingh.info/v1beta1 GarageKey | kind | `garage-key` | strict decode of `GarageKeySpec` | As `garage-bucket`. The operator writes the credentials into a Secret named by `secretTemplate.name`, else by the object. An inline `importKey.secretAccessKey` and a value in `secretTemplate.additionalData` are refused under an environment policy that forbids explicit secrets. |
| `mariadb.CreateBackup` | k8s.mariadb.com/v1alpha1 Backup | kind | `mariadb-backup` | strict decode of `BackupSpec` | See `mariadb-backup` above. |
| `mariadb.CreateConnection` | k8s.mariadb.com/v1alpha1 Connection | missing | - | - | Ships as the `mariadb-connection` definition (`pkg/oam/shipped`), not as a component of this package. |
| `mariadb.CreateDatabase` | k8s.mariadb.com/v1alpha1 Database | missing | - | - | Ships as the `mariadb-database` definition. |
| `mariadb.CreateExternalMariaDB` | k8s.mariadb.com/v1alpha1 ExternalMariaDB | missing | - | - | Ships as the `mariadb-externalmariadb` definition. |
| `mariadb.CreateGrant` | k8s.mariadb.com/v1alpha1 Grant | missing | - | - | Ships as the `mariadb-grant` definition. |
| `mariadb.CreateMariaDB` | k8s.mariadb.com/v1alpha1 MariaDB | kind | `mariadb` | strict decode of `MariaDBSpec` | See `mariadb` above. |
| `mariadb.CreatePhysicalBackup` | k8s.mariadb.com/v1alpha1 PhysicalBackup | kind | `mariadb-physicalbackup` | strict decode of `PhysicalBackupSpec` | See `mariadb-physicalbackup` above. |
| `mariadb.CreatePointInTimeRecovery` | k8s.mariadb.com/v1alpha1 PointInTimeRecovery | missing | - | - | Ships as the `mariadb-pointintimerecovery` definition. |
| `mariadb.CreateRestore` | k8s.mariadb.com/v1alpha1 Restore | kind | `mariadb-restore` | strict decode of `RestoreSpec` | See `mariadb-restore` above. |
| `mariadb.CreateSqlJob` | k8s.mariadb.com/v1alpha1 SqlJob | kind | `mariadb-sqljob` | strict decode of `SqlJobSpec` | See `mariadb-sqljob` above. |
| `mariadb.CreateUser` | k8s.mariadb.com/v1alpha1 User | missing | - | - | Ships as the `mariadb-user` definition. |
| `metallb.CreateBFDProfile` | metallb.io/v1beta1 BFDProfile | kind | `metallb-bfdprofile` | strict decode of `BFDProfileSpec` | The object is named after the component unless `objectName` names it, and a MetalLB BGPPeer refers to it by that name. No field is required. Every field is a pointer, so an authored 0 or false is written; the bounds of the numbers are not checked. It is written in the build namespace; MetalLB reads its objects in the one namespace it is configured to watch, by default the one it runs in. No capability is required. No environment policy applies. |
| `metallb.CreateBGPAdvertisement` | metallb.io/v1beta1 BGPAdvertisement | kind | `metallb-bgpadvertisement` | strict decode of `BGPAdvertisementSpec` | The object is named after the component unless `objectName` names it. No field is required: one that authors nothing is the widest advertisement, of every pool, to every peer, for every Service, with no node excluded. A service selector beside an aggregation length other than the API's default is refused, as the CRD's expression rule refuses it. It is written in the build namespace; MetalLB reads its objects in the one namespace it is configured to watch, by default the one it runs in. The communities and the pool and peer names are not read. No capability is required. No environment policy applies. |
| `metallb.CreateBGPPeer` | metallb.io/v1beta2 BGPPeer | kind | `metallb-bgppeer` | strict decode of `BGPPeerSpec` | The object is named after the component unless `objectName` names it, and a MetalLB BGPAdvertisement refers to it by that name. `myASN` must be written. A `peerPort: 0` is refused: the type would leave it out and the API server would fill 179. A `connectTime` is held to the CRD's two expression rules; the CRD's rule against a change of `enableGracefulRestart` is the API server's. A `password` is refused under a policy that forbids explicit secrets; `passwordSecret` names a Secret and holds no secret, and is written as `{}` where it is not authored. It is written in the build namespace; MetalLB reads its objects in the one namespace it is configured to watch, by default the one it runs in. The addresses and the profile's name are not read. No capability is required. |
| `metallb.CreateCommunity` | metallb.io/v1beta1 Community | kind | `metallb-community` | strict decode of `CommunitySpec` | The object is named after the component unless `objectName` names it; a MetalLB BGPAdvertisement refers to an alias by the alias's own `name`, not the object's. No field is required, of the spec or of an alias. The form of a value is not read, and neither is a name defined twice. It is written in the build namespace; MetalLB reads its objects in the one namespace it is configured to watch, by default the one it runs in. No capability is required. No environment policy applies. |
| `metallb.CreateConfigurationState` | metallb.io/v1beta1 ConfigurationState | not authorable | - | - | Status MetalLB writes. |
| `metallb.CreateIPAddressPool` | metallb.io/v1beta1 IPAddressPool | kind | `metallb-ipaddresspool` | strict decode of `IPAddressPoolSpec` | The object is named after the component unless `objectName` names it, and a MetalLB advertisement refers to it by that name or selects it by its labels, the `labels` property. It is written in the build namespace; MetalLB reads its objects in the one namespace it is configured to watch, by default the one it runs in. The addresses are not read. No capability is required. No environment policy applies. |
| `metallb.CreateL2Advertisement` | metallb.io/v1beta1 L2Advertisement | kind | `metallb-l2advertisement` | strict decode of `L2AdvertisementSpec` | The object is named after the component unless `objectName` names it. No field is required: one that authors nothing is the widest advertisement, of every pool, on every interface, for every Service, with no node excluded. It is written in the build namespace; MetalLB reads its objects in the one namespace it is configured to watch, by default the one it runs in. The pool and interface names are not read. No capability is required. No environment policy applies. |
| `metallb.CreateServiceBGPStatus` | metallb.io/v1beta1 ServiceBGPStatus | not authorable | - | - | Status MetalLB writes. |
| `metallb.CreateServiceL2Status` | metallb.io/v1beta1 ServiceL2Status | not authorable | - | - | Status MetalLB writes. |
| `prometheus.CreateAlertmanager` | monitoring.coreos.com/v1 Alertmanager | kind | `alertmanager` | strict decode of `AlertmanagerSpec` | Held to the environment policy as a workload is, for what the spec says of the pods the operator runs: `image`, `replicas`, `resources`, the storage of the claim the operator makes, and `containers`, `initContainers`, `volumes`, `securityContext` and `hostNetwork` as a pod's; the replica count and memory request the operator fills where they are unset are held, not written. `baseImage`, `tag` and `sha` are refused when not empty, and so are a `retention` and a cluster duration of 0 or less. An image the operator chooses, for `alertmanager` or one of its two reloaders, is refused under a policy with allowed registries. `podMetadata` is read for reserved keys and takes no label: the operator's pods carry the component label only where the author writes it there. No capability is required. |
| `prometheus.CreatePodMonitor` | monitoring.coreos.com/v1 PodMonitor | kind | `podmonitor` | strict decode of `PodMonitorSpec` | `selector` must be written, and the three required fields of an endpoint's `oauth2`. No environment policy applies, and no capability is required. |
| `prometheus.CreateProbe` | monitoring.coreos.com/v1 Probe | kind | `prometheus-probe` | strict decode of `ProbeSpec` | `prober.url` must be written, and the three required fields of an `oauth2`. No environment policy applies, and no capability is required. The type name carries a prefix: a probe, in this package, is a container's. |
| `prometheus.CreatePrometheus` | monitoring.coreos.com/v1 Prometheus | kind | `prometheus` | strict decode of `PrometheusSpec` | Held to the environment policy as a workload is, for what the spec says of the pods the operator runs: `image` and `thanos.image`, `replicas` times `shards`, `resources` and `thanos.resources`, the storage a claim template requests, and `containers`, `initContainers`, `volumes`, `securityContext` and `hostNetwork` as a pod's; and the deprecated `bearerToken` of `remoteWrite[]`, `remoteRead[]` and `apiserverConfig` under a policy that forbids explicit secrets. A credential in a header or a URL is not read. `baseImage`, `tag` and `sha` are refused when not empty, and the same three of `thanos` whenever set. The pod count the operator runs, an unset replica or shard count read as 1, is held, not written. An image the operator chooses, for `prometheus`, its two reloaders or, where `thanos` is set, `thanos-sidecar`, is refused under a policy with allowed registries. `podMetadata` is read for reserved keys and takes no label: the operator's pods carry the component label only where the author writes it there. No capability is required. |
| `prometheus.CreatePrometheusRule` | monitoring.coreos.com/v1 PrometheusRule | kind | `prometheusrule` | strict decode of `PrometheusRuleSpec` | A group's `name` and a rule's `expr` must be written. No environment policy applies, and no capability is required. |
| `prometheus.CreateServiceMonitor` | monitoring.coreos.com/v1 ServiceMonitor | kind | `servicemonitor` | strict decode of `ServiceMonitorSpec` | `endpoints` and `selector` must be written, and the three required fields of an endpoint's `oauth2`. No environment policy applies, and no capability is required. |
| `prometheus.CreateThanosRuler` | monitoring.coreos.com/v1 ThanosRuler | kind | `thanosruler` | strict decode of `ThanosRulerSpec`; its `labels` is the `externalLabels` property | Held to the environment policy as a workload is, for what the spec says of the pods the operator runs: `image`, `replicas`, `resources`, the storage of the claim the operator makes, and `containers`, `initContainers`, `volumes` and `securityContext` as a pod's; the replica count and memory request the operator fills where they are unset are held, not written; and the deprecated `remoteWrite[].bearerToken` under a policy that forbids explicit secrets. A credential in a header or a URL is not read. An image the operator chooses, for `thanos-ruler` or its config-reloader, is refused under a policy with allowed registries. `podMetadata` is read for reserved keys and takes no label: the operator's pods carry the component label only where the author writes it there. No capability is required. |
| `victoriametrics.CreateVLAgent` | operator.victoriametrics.com/v1 VLAgent | kind | `vl-agent` | strict decode of `VLAgentSpec` | See `vl-agent` above. |
| `victoriametrics.CreateVLCluster` | operator.victoriametrics.com/v1 VLCluster | kind | `vl-cluster` | strict decode of `VLClusterSpec` | See `vl-cluster` above. |
| `victoriametrics.CreateVLDistributed` | operator.victoriametrics.com/v1alpha1 VLDistributed | kind | `vl-distributed` | strict decode of `VLDistributedSpec` | See `vl-distributed` above. |
| `victoriametrics.CreateVLSingle` | operator.victoriametrics.com/v1 VLSingle | kind | `vl-single` | strict decode of `VLSingleSpec` | See `vl-single` above. |
| `victoriametrics.CreateVMAgent` | operator.victoriametrics.com/v1beta1 VMAgent | kind | `vm-agent` | strict decode of `VMAgentSpec` | See `vm-agent` above. |
| `victoriametrics.CreateVMAlert` | operator.victoriametrics.com/v1beta1 VMAlert | kind | `vm-alert` | strict decode of `VMAlertSpec` | See `vm-alert` above. |
| `victoriametrics.CreateVMAlertmanager` | operator.victoriametrics.com/v1beta1 VMAlertmanager | kind | `vm-alertmanager` | strict decode of `VMAlertmanagerSpec` | See `vm-alertmanager` above. |
| `victoriametrics.CreateVMAlertmanagerConfig` | operator.victoriametrics.com/v1beta1 VMAlertmanagerConfig | kind | `vm-alertmanager-config` | strict decode of `VMAlertmanagerConfigSpec` | See `vm-alertmanager-config` above. |
| `victoriametrics.CreateVMAnomaly` | operator.victoriametrics.com/v1 VMAnomaly | kind | `vm-anomaly` | strict decode of `VMAnomalySpec` | See `vm-anomaly` above. |
| `victoriametrics.CreateVMAuth` | operator.victoriametrics.com/v1beta1 VMAuth | kind | `vm-auth` | strict decode of `VMAuthSpec` | See `vm-auth` above. |
| `victoriametrics.CreateVMCluster` | operator.victoriametrics.com/v1beta1 VMCluster | kind | `vm-cluster` | strict decode of `VMClusterSpec` | See `vm-cluster` above. |
| `victoriametrics.CreateVMDistributed` | operator.victoriametrics.com/v1alpha1 VMDistributed | kind | `vm-distributed` | strict decode of `VMDistributedSpec` | See `vm-distributed` above. |
| `victoriametrics.CreateVMEstimator` | operator.victoriametrics.com/v1 VMEstimator | kind | `vm-estimator` | strict decode of `VMEstimatorSpec` | See `vm-estimator` above. |
| `victoriametrics.CreateVMSingle` | operator.victoriametrics.com/v1beta1 VMSingle | kind | `vm-single` | strict decode of `VMSingleSpec` | See `vm-single` above. |
| `victoriametrics.CreateVTAgent` | operator.victoriametrics.com/v1 VTAgent | kind | `vt-agent` | strict decode of `VTAgentSpec` | See `vt-agent` above. |
| `victoriametrics.CreateVTCluster` | operator.victoriametrics.com/v1 VTCluster | kind | `vt-cluster` | strict decode of `VTClusterSpec` | See `vt-cluster` above. |
| `victoriametrics.CreateVTSingle` | operator.victoriametrics.com/v1 VTSingle | kind | `vt-single` | strict decode of `VTSingleSpec` | See `vt-single` above. |
| `volsync.CreateReplicationDestination` | volsync.backube/v1alpha1 ReplicationDestination | kind | `replicationdestination` | strict decode of `ReplicationDestinationSpec` | As `replicationsource`, without a Syncthing mover. Its labels and annotations are the `labels` and `annotations` properties. |
| `volsync.CreateReplicationSource` | volsync.backube/v1alpha1 ReplicationSource | kind | `replicationsource` | strict decode of `ReplicationSourceSpec` | No top-level field must be written; of a volume mounted into a mover that is authored, its `mountPath` and `volumeSource`, of a Syncthing peer its `address`, `ID` and `introducer`, and of a match expression in a label selector of a mover's `moverAffinity` its `key` and `operator`. An authored capacity is held to the policy's storage maximum, a mover's cpu and memory to its maxima, and a mover's `hostProcess` switch is refused unless privileged workloads are allowed. An `rsync` mover is held to the policy's container capabilities for the seven the linked operator version adds to its container. No capability is required. The `volsync` trait builds a ReplicationSource for a workload's claim through the same constructor, from a hand-written parser. Its labels and annotations are the `labels` and `annotations` properties. |

## Parts

The rest of this page is split into parts. Each part holds the full text of its sections and entries.

- [Common config](/site/content/api-reference/oam-components/common-config.md): The properties every workload kind shares: containers, volumes, pod-level and deployment-level properties, and the StatefulSet-level properties.
- [Policy defaults, endpoints and outputs](/site/content/api-reference/oam-components/policy-and-endpoints.md): Policy defaults and their order, refusal classes, the pod view of a monitoring object, declared endpoints and declared outputs.
- [Kinds: core workloads](/site/content/api-reference/oam-components/kinds-core-workloads.md): webservice, worker, deployment, service, the core objects, statefulset, daemonset, cronjob, job, autoscaling and passthrough.
- [Kinds: networking](/site/content/api-reference/oam-components/kinds-networking.md): Ingress, Gateway API, network policies and the Cilium kinds.
- [Kinds: access and admission](/site/content/api-reference/oam-components/kinds-access-and-admission.md): API services, admission webhooks and policies, and the RBAC kinds.
- [Kinds: Flux](/site/content/api-reference/oam-components/kinds-flux.md): The Flux notification and image kinds, the Flux Kustomization and the Flux source kinds.
- [Kinds: Helm](/site/content/api-reference/oam-components/kinds-helm.md): helm, helmchart, helmrelease, helmtemplate and oci.
- [Kinds: monitoring](/site/content/api-reference/oam-components/kinds-monitoring.md): Alertmanager, Thanos ruler, Prometheus and the monitoring objects.
- [Kinds: MetalLB](/site/content/api-reference/oam-components/kinds-metallb.md): The MetalLB kinds.
- [Kinds: PostgreSQL and CloudNativePG](/site/content/api-reference/oam-components/kinds-postgres.md): postgresql and the CloudNativePG kinds.
- [Kinds: secrets, certificates and backup](/site/content/api-reference/oam-components/kinds-secrets-certs-backup.md): Issuers and certificates, the External Secrets kinds, the VolSync kinds and the Garage bucket and key.
- [Adding a kind component: where its lines go](/site/content/api-reference/oam-components/adding-a-kind.md): Where the lines of a new kind component go.
- [Upstream fields a hand-parsed kind does not read](/site/content/api-reference/oam-components/upstream-fields-not-read.md): The upstream fields a hand-parsed kind refuses or reads in another shape.
- [Extending](/site/content/api-reference/oam-components/extending.md): How to extend the handler set.
- [The null contract and two spellings of one field](/site/content/api-reference/oam-components/null-and-spellings.md): What an explicit null means and the fields that have two spellings.
- [Conventions](/site/content/api-reference/oam-components/conventions.md): The conventions every kind follows: the selector labels, object names, metadata, selectors and unauthored required fields.

The headings below stay so that a link to an old section still lands here. Each one links to the part that holds the text. Some also keep the opening lines of the section or of an entry.

## Adding a kind component: where its lines go

See [Adding a kind component: where its lines go](/site/content/api-reference/oam-components/adding-a-kind.md#adding-a-kind-component-where-its-lines-go).

## Common config

`env`, `command`, `args`, `initContainers`, `sidecars` and `affinity` each read
their property with a bare comma-ok type assertion and, when that failed,
returned the zero value with no error. So a property authored with the **wrong
container type** — a mapping where the schema wants a list, a list or scalar
where it wants an object — built cleanly and emitted nothing for the property,
and nothing in the output said it had been seen. Closed in go-kure/launcher#423
by routing those six through presence-reporting helpers (`common.go`), which
report presence separately from value, so each of the six now rejects a
mistyped value by name instead of discarding it. (go-kure/launcher#444 later
folded the dedicated `optionalObject`/`optionalObjectList`/`optionalStringList`
wrappers those six originally used into the base `parseObjectField`/
`parseStringField`/etc. helpers themselves — callers now use the base helpers
directly, and the null-as-absence behavior applies uniformly rather than only
through the wrappers.) Those helpers were already how several other properties on the
same components are read, so the six behaved differently from properties an
author writes beside them in the same document. This covers those six parsers;
it is not a claim that every property in this package is read through the
helpers.

Full text: [Common config](/site/content/api-reference/oam-components/common-config.md#common-config).

### Container fields

See [Common config](/site/content/api-reference/oam-components/common-config.md#container-fields).

`ParseEnvEntry`, `ParseEnvFromEntry`, `EnvEntrySchema` and `EnvFromEntrySchema` (`trait_entries.go`) are the one
entry of `env` and `envFrom` that the `env` and `env-from` traits carry, and `ParseVolumeEntry` and `VolumeEntrySchema`
the one entry of `volumes` that the `volume` trait carries (`ParseVolumeEntry` also returns the claim of a `pvc` entry
with `claimName`, and refuses a claim to generate and a block device): the parser and the
schema are the component's own, so an entry means the same in a trait. A refusal names the entry as `env[0]` or
`envFrom[0]`. `ParseSidecarEntry`, `ParseInitContainerEntry`, `SidecarEntrySchema` and `InitContainerEntrySchema` are
the one entry of `sidecars` and `initContainers` that the `sidecar` and `init-container` traits carry. The parse is at
image reference level `any`, because the level is the policy's, which a trait does not see, and the trait's pod check
holds each added image to it. A trait's container is refused a limit written `unlimited` (the pod check reads limits
off the built container) and a `fileKeyRef`. `CheckAddedContainerName`, `CheckAddedContainerPorts` and
`CheckContainerVolumeModes` run the pod-wide checks of the component's own `sidecars` and `initContainers` against the
pod a trait adds the container to, with the same text, and `CheckPodWithAddedContainer` runs the checks of the assembled
pod (the `os` fields, a resize policy under `Never`, a lifecycle sleep against the grace period, `runAsUser` 0 under
`runAsNonRoot`) on the pod with the container added. The entry parsers also return the paths the build filled (a port
protocol, the requests and the memory limit), for the trait to report. The
parser assumes an entry already held to its schema: a trait gets that from `oam.ValidateTraitProperties`, which also
covers an entry a Go caller or a lowering rule built (a `value` that is not a string, or a key beside a `valueFrom`
selector, is refused there, not here; so is an entry that leaves a required or at-least-one key group of its
trait unset).

### Referencing an existing claim (`pvc.claimName`)

See [Common config](/site/content/api-reference/oam-components/common-config.md#referencing-an-existing-claim-pvcclaimname).

### Raw block volumes (`volumeMode: Block`)

See [Common config](/site/content/api-reference/oam-components/common-config.md#raw-block-volumes-volumemode-block).
The published schema marks `volumeMode` required (`requiredWhen`) when a `volumes[]` entry
authors `devicePath`; the value `Block` stays the handler's rule. A `statefulset` claim template
is a raw PersistentVolumeClaim and carries `volumeMode` itself.

### Pod-level properties

The two reshaped kind components (`webservice`, `worker`)
also share one pod-level property surface
(go-kure/launcher#342, ADR-036 L1), parsed by `parsePodSpec` (`podspec.go`)
straight into a `corev1.PodSpec` and rendered by the shared `buildPodSpec`,
which each of them assigns to its pod template. The raw `deployment`, `statefulset`,
`daemonset`, `job` and `cronjob` take their pod spec as `template.spec`
(`jobTemplate.spec.template.spec` on a `cronjob`) instead (go-kure/launcher#1629). Property names are the
`corev1.PodSpec` JSON names, except two that carry a `pod` prefix because
the bare name is already a property at some kind: `podSecurityContext`
(container `securityContext` exists everywhere) and `podResources` (container
`resources`). Each accepted value is validated the way real
admission validates it when that check is deterministic from the document
alone (DNS-1123 names, enums, IP literals, duplicate names, the cross-field
exclusions listed below, and the `os.name` contract: a `windows` pod may not
set the Linux-only pod and container fields, a `linux` pod may not set
`windowsOptions`); checks needing cluster state (host ports under
`hostNetwork`, RuntimeClass existence) are left to the cluster, and so are feature
gates, with one exception: a `ClusterProfile` that states `spec.kubernetesVersion` has
a property whose gate is off by default at that release (or set off in `spec.featureGates`) refused (go-kure/launcher#1183):
`hostnameOverride` below 1.35 (`HostnameOverride`) and `podResources` below 1.34
(`PodLevelResources`), and a container's `env[].valueFrom.fileKeyRef` below 1.35
(`EnvFiles`) and an init container's `restartPolicyRules` below 1.35
(`ContainerRestartRules`), on the kinds whose schema declares them. The gate and the
release are in the property's published schema (`gate`). With no version stated nothing
is checked, and a profile's `spec.featureGates` replaces the release default for a gate it
names: set on, the property is accepted below its release; set off, it is refused at any
release (go-kure/launcher#1231). The `Never` and `OnFailure` values of an init container's `restartPolicy`
are refused below 1.35 by the same gate, and `service`'s `trafficDistribution` values
`PreferSameZone` and `PreferSameNode` below 1.34 (`PreferSameTrafficDistribution`); the
other values are accepted at every version, and the gate is named per value in the
schema (`valueGates`, go-kure/launcher#1230). The raw-PodSpec kinds (`pod` and the kinds that take a pod
template: `podtemplate`, `replicaset`, `replicationcontroller`), and the `template` of
`cnpg-pooler` (go-kure/launcher#1321), declare the fields below a container or a template with
no gate of their own (go-kure/launcher#1946); the top node names the
gated paths in `gatedPaths` instead: `env[].valueFrom.fileKeyRef` and `restartPolicyRules` of `containers[]` and
`initContainers[]`, the `restartPolicy` of `containers[]` (Kubernetes forbids the field on a regular
container with the gate off, `Always` included), and `hostnameOverride` and
`resources` of the pod spec (`template.spec.*` on a pod template and on the `cnpg-pooler` template). A path is refused the
same way, naming the authored path (go-kure/launcher#1245). Field names match
case-insensitively, as in the decode, so a key spelled in another case is refused too and
is named as written; property validation does not read `gatedPaths`, so what a document is
accepted as does not change. A path that gates a value, not the field, sits in
`valueGatedPaths`: a map from a gate-relative path to a map from a value to its gate. The
`restartPolicy` of `initContainers[]` is there, so `Never` and `OnFailure` are refused
below 1.35 on these kinds as on the workload kinds, and `Always` is accepted at every
version. The match is exact and only a string is looked up, so a null, a number or a
string that the table does not name is not refused. The workload kinds and the raw-PodSpec
kinds share one table, so the two cannot differ. The refusal names the authored path and
the value (go-kure/launcher#1330). This check does not read whether a value such as
`never` reaches a cluster. It only refuses the values the table names.

Full text: [Common config](/site/content/api-reference/oam-components/common-config.md#pod-level-properties).

### Deployment-level properties (`webservice`, `worker`)

See [Common config](/site/content/api-reference/oam-components/common-config.md#deployment-level-properties-webservice-worker).

#### Main container ports

See [Common config](/site/content/api-reference/oam-components/common-config.md#main-container-ports).

#### Raw scheduling properties

See [Common config](/site/content/api-reference/oam-components/common-config.md#raw-scheduling-properties).

## Policy defaults & enforcement ordering

A container's effective cpu/memory requests and limits are assembled in three
tiers, in precedence order:

1. **Authored** — whatever the component's `resources` property set explicitly.
   The string `unlimited` under `limits.cpu` or `limits.memory` is an authored
   opt-out (go-kure/launcher#1181): the container gets no limit for that
   resource, because neither a policy default limit (tier 2) nor, for memory,
   the limit mirror (tier 3) is applied to it. It is accepted where a built-in
   default exists to opt out of: the main container of `webservice` and
   `worker`, and their `initContainers` and `sidecars`
   entries. It is refused by name under `requests`, under `podResources` and on
   `postgresql` ("no intrinsic default to opt out of"), under any resource name
   other than cpu and memory, and, with the `resource-maximum` refusal class,
   when the policy sets `MaxCPU()`/`MaxMemory()` for that resource: an absent
   limit is no bound, so it is never read as under the maximum. `null` is still
   absence, not an opt-out. A policy sub-option to accept `unlimited` as a
   policy default is not provided.

The policy defaults (tier 2) reach every container of those kinds (the raw
`deployment`, `statefulset`, `daemonset`, `job` and `cronjob` take none): the
main container and each `initContainers` and `sidecars` entry, reported at the
entry's own path (go-kure/launcher#1581). A default limit that lands under the
container's request fails the build, naming the container and the remedy
(go-kure/launcher#1582); under an authored request it carries the
`resource-default-limit` refusal class (go-kure/launcher#1580).

What the handler itself fills at generation (tier 3: the cpu and memory
requests and the mirrored memory limit of every container, and the token
automount it switches off) is reported to the provenance report as `builtin`
entries (go-kure/launcher#1580).

The parser of `webservice` and `worker` fills a few
values when the author wrote none (`replicas`, a port's `protocol`, the
`accessModes` of a claim). Each config reports them through `BuiltinDefaults()` as
`builtin`, at the path the author would have written, and never at a path where the policy
default stands. The raw `deployment`, `statefulset`, `daemonset`, `job` and `cronjob` fill none of them and report none (the one thing `statefulset` fills, a claim template's `storageClassName` from the Cluster Profile's default class, is reported as `class`, not as a parser default). A `webservice`
or `worker` with a non-RWX claim and no authored `strategy` also reports
`strategy.type`: the `Recreate` strategy is decided when the object is generated, by the
predicate the report shares with the generator. `ClaimAccessModesOmitted` is the test of a
claim's `accessModes` being left out, exported for the `pvc` trait, which reports the same
fill for the claim it builds through `ParseClaimProperties`, and for the `volume` trait, which
reports it for the existing claim it mounts. `NonRWXClaim` and
`ApplyNonRWXConstraint` are the single-pod rule of a component's own claim, exported for
the `pvc` trait's `mountPath` and the `volume` trait, which mount a claim into a Deployment
already built.

`allowedRegistries` is compared with the registry an image writes, as `oam.SplitImageReference` reads it: the
first segment where it holds `.` or `:` or is `localhost`, else `docker.io`.

Full text: [Policy defaults, endpoints and outputs](/site/content/api-reference/oam-components/policy-and-endpoints.md#policy-defaults--enforcement-ordering).

**Fetching a `url`** (go-kure/launcher#2333). `FetchManifestURL(ctx, url, digest, policy)` is the fetch
of a `crd` or `manifests` url for a caller that reads the file before the component is built; the
components run the same fetch with what `manifestConfig.ApplyPolicy` read of the policy. It applies
neither the CRD-only check nor the policy's object checks: fetched bytes are returned unparsed, and a
stored copy is served only if it passes the manifest decoder. A nil policy means no allowlist, no
internal host and no content source. With a `digest`,
fetched bytes with another one are refused before they are parsed or stored; `errors.Is` finds
`ErrDigestMismatch` there and `ErrDigestMalformed` for a digest of another form, on the function and
on the component, and neither for a policy refusal or a failed download.

**A stored copy of a `url`** (go-kure/launcher#1669). `manifestConfig.ApplyPolicy` keeps the policy's
`oam.ContentSource` (the optional `ContentSourcePolicy`) beside the allowed registries, and
the fetch asks it after the url's scheme and host pass the policy and before any request. A copy is
served only if it is within `maxManifestBytes`, `Content.Hosts` is not empty, every host in it passes the allowed
registries, it has the digest where one is written, and it parses as manifests; any other answer is a
miss and the url is fetched with a client
that records every host it goes to, once each, which `Store` then receives. An error of the source,
from `Lookup` or `Store`, never fails a build or changes its output; a copy it serves is the caller's word for
what the url holds, and the component checks it as it checks a fetched body.

**A stored copy of a chart** (go-kure/launcher#1669). `HelmTemplateConfig.ApplyPolicy` takes the
policy's `oam.ContentSource` after the one host check a chart fetch has (the host of `source.url`) and
before the render; `chartSource.renderOptions` hands it to kure as `helm.WithContentSource` through the
adapter `chartContent`, which converts `oam.ContentKey` and `oam.Content` field for field. A stored chart
is held to what a fetched one is: a fetch is checked once, on `source.url`, so the hosts of `Content.Hosts`
(a token service, a blob redirect, an archive host) are not compared with the allowed registries. The one
rule on them is that a copy recording no host is a miss, as for a `url`. Kure applies its own checks to a
copy (a manifest pinned by digest, the chart layer's digest, a chart that loads); any other answer, an
error of the source included, is a miss and the chart is fetched.

**Stopping a fetch** (go-kure/launcher#1559). `manifestConfig` and `HelmTemplateConfig` implement
`oam.CancellationBound`. A `url` request ends when the context is done, and the contexts handed to
the `oam.ContentSource` derive from it. A chart render stops between its steps and during the pull of
an OCI chart; an HTTP repository download, of an OCI archive its index names too, and the rendering
of a template run to their end first. See
[Stopping a transform](/site/content/api-reference/oam/pipeline.md#stopping-a-transform).

**The address a fetch connects to** (go-kure/launcher#1994). The `url` of a `manifests` or `crd`
component (`getURL`) and the chart of a `helm` component under template delivery or a `helmtemplate`
component (`chartSource.renderOptions`) are fetched under a check that refuses a connection to a
non-public address: unspecified, loopback, private, link-local, shared, multicast or reserved, as kure's
`helm.CheckPublicAddress` says, through `pkg/internal/addrcheck`. The check runs at dial time, after the
name is resolved, so it holds on the first request and on every redirect hop (the render hands it to kure as
`helm.WithAddressCheck`, which also covers the archive an index names and a registry's hops). It is apart
from the allowed registries: an empty list still allows every host name, and a host the list names still
has to resolve to a public address. A plain `http://` request is refused too: the first request of a `url` and
each of its redirect hops (`addrcheck.CheckURL`), and every request of the render (`helm.WithURLCheck`), the
archive an `https://` index names included. A policy that implements
`oam.InternalSourcePolicy` names the hosts reached on purpose (`InternalSourceHosts()`, exact host names or IP
literals): such a host is reached whatever it resolves to, and a `url` or a chart may be fetched from it over
`http://`.
A refusal is a `RefusalRegistry` policy refusal naming the host and the class. A `url` whose name has
a refused address and an allowed one that never answers fails with that refusal and not with the
timeout the fetch ends in, when its dial has recorded the refusal by the cutoff (go-kure/launcher#1998).
The cutoff is the read of the refusal the dial recorded, taken once the request has failed, and not the
fetch's deadline: a dial the deadline left running can record a refusal after the deadline and before
that read, and it is reported. A dial that has recorded none by then, a redirect that leaves less than
Go's 300 ms fallback delay say, ends as a timeout. A refusal of a redirect hop takes precedence over a dial's, and a dial that
recorded a refusal on one address can still be waiting on the other when the fetch ends. For a `url` the
refusal names the host of the first request (`connection to host 127.0.0.1 refused: loopback address is not public`, or
`request to host 127.0.0.1:8080 refused: plain http:// is refused: use https`; the fetch error shows that
url by scheme and host only, as every other `url` fetch error does), and no host for a redirect hop, whose
host is the server's and can carry a credential reflected into it (`redirect to a host refused:
loopback address is not public`). For a request of the chart
render (`helmtemplate "web": rendering chart: connection to host 127.0.0.1 refused: loopback address is not
public`, or `request to host 127.0.0.1:8080 refused: plain http:// is refused: use https`), where the resolved
address and the rest of kure's own message are left out. The host is named only when it is the host and port
of the author's own chart url (a port the url does not write is its scheme's default); for any other host or
port, the archive an index names, a redirect or a registry hop, which the server chooses, the refusal reads `chart fetch refused: loopback address is not public` (or `chart fetch
refused: plain http:// is refused: use https`). With `secretValues` set, a refusal of the render
that has them is returned as it is (it holds nothing the chart wrote), and one that only the diagnostic
render meets, which runs after another failure, is wrapped in that diagnostic's message. A chart fetch that
fails for any other reason (a repository index that cannot be read or does not list the chart version, an
archive that answers an HTTP error or cannot be reached, a registry pull that fails, a token service
oras-go refuses) shows one fixed sentence for the step that failed and names no host at all, since kure's
error and the Helm or oras-go error behind it can carry a url, a host or an address the server chose
(go-kure/launcher#1997): `helmtemplate "web": rendering chart: chart fetch failed: the chart archive could
not be downloaded`. The sentence ends in the class where the failure has one (`: timed out`, `: dial failed:
connection refused`, `: host lookup failed`). The error keeps only that class as its cause: a timeout
matches `context.DeadlineExceeded`, a failed network operation its `syscall.Errno`, and nothing else of
kure's error is in the chain. The steps are told apart by the prefix of kure's own wraps (`chartFetchStages`)
until kure has a typed fetch error. A downloaded archive that Helm cannot load reads `the downloaded chart
archive cannot be read as a chart`, since the loader's text can quote an entry name of the archive. A
template failure of the chart and kure's own digest and manifest checks of the chart the author names are
not fetch failures and keep their text. For an `oci://` archive a repository's index names, a failure of
those checks, or of the pull of an image index's child, reads `the chart archive the repository's index
names could not be pulled, or failed a check`, since the reference is the server's choice; a failed first
pull of that archive reads `the chart archive could not be downloaded`. With `secretValues` set a failed
fetch or load is returned as it is, with no second render: its text holds no value. `InternalSourceHosts()` cannot lift one refusal of an OCI
registry's token service: before launcher's checks are asked, oras-go refuses a token realm on a host
other than the registry's that is, or resolves to, a loopback, link-local, private, unspecified or
carrier-grade NAT address (a narrower set than launcher's own check refuses), and a realm over plain
`http://` for a registry reached over `https://`, so such a pull fails closed whatever the policy names. A
realm oras-go accepts is fetched through launcher's own checks, where the policy applies as to every other
request. A token service refused this way, its realm or a redirect of the token request, is a class of its
own (`helm.TokenRealmError` of kure's): the sentence ends in `: the registry sends the login to an
address, or over a scheme, that is not allowed`, and the error keeps no cause. No
policy, `NoopPolicy` and a policy without the interface name no host.
Not covered: a proxy set in the environment (the check sees the proxy's address), an internal service on a
public address, a host named by `InternalSourceHosts()` (reached wherever its name resolves), and a body a
content source serves (no request is made).

**The gates run again after each trait** (go-kure/launcher#102). A trait that wraps a component's config
writes a pod in the decorator's `Generate`, after every gate above has run, so the engine, when the application generates, runs
`EnforcePodSpecGates` (the pod gates of `enforcePodGates`: host namespaces, volume sources, registries, the cpu and
memory maxima, privileged and capabilities) over the containers, init containers and volumes the traits added or
changed, and `EnforcePodSpecHeaderCredentials` over the containers they added. A chart's own container that a trait only
mounts into is not read for a credential header, as a chart's rendered pod is not. The check applies no defaults, so a
container a trait writes keeps a missing limit. The refusal names the trait and, for a trait a trait document asked for,
that document. The pod read is the one the application emits, so a pod a later trait corrected is not refused. The traits README, "The pod check after each trait", describes what it reads.

## What a package build refuses

These types implement `oam.PackageBuildRefuser`, asked only under
`TransformContext.PackageBuild` (go-kure/launcher#2080), which `kurel.Build` sets:

| Type | Refused |
|---|---|
| `helmtemplate` | always: kurel renders no Helm chart |
| `helmrelease`, `helmrepository`, `helmchart` (so `helm` too, which lowers to them) | always: a package holds no object of Flux's Helm API |
| `manifests`, `crd` | with `url`: a package build does not fetch, so the content is copied into the package |

The Helm refusals carry a repair (`errors.HelpOf`): render the chart yourself and put its objects in a
`manifests` component (`inline`).

## Policy refusal classes

See [Policy defaults, endpoints and outputs](/site/content/api-reference/oam-components/policy-and-endpoints.md#policy-refusal-classes).

The refusal of a Secret that an `externalsecret` or `clusterexternalsecret` would write (its
`target.manifest`) is an `*oam.TargetManifestRefusal`: it keeps the class
`oam.RefusalExplicitSecret`, and `errors.As` finds the type. The refusal of a kind the policy reads
there is a bare `PolicyRefusal` of class `oam.RefusalUnreadableObject`.

A refusal of an object written elsewhere that does not decode (a `manifests` or `crd` source, a
rendered chart, a `passthrough` object) quotes none of its values: the decoder's text is rebuilt
from the shapes `decode_error.go` lists, and any other shape is left out whole. An unknown key is
quoted only where it is readable (ASCII letters, digits, `.`, `-` and `_`) and is `[a key that could
not be read]` otherwise (go-kure/launcher#1878). The decoder's error
types are not in the chain, so `errors.As` does not find them; the refusal class is
(go-kure/launcher#1862). For a rendered chart alone, the failure as a whole has the type for
rendered output that does not decode, which the OAM package README describes. A type error that
names a type a pinned decoder declares inside its own
method (`rcfg` and `pc` of the VictoriaMetrics types, `alias` of the Garage operator's `BucketRef`)
is not left out for that name: those names are a fixed list (`decoderLocalTypes`), and a test reads
the `UnmarshalJSON` and `UnmarshalYAML` bodies of every package that declares a type the scheme
reaches, so a pin bump that adds a local type of an unlisted name there fails it; a local type in a
helper declared outside those bodies is not read. The kind of a list is printed only where it is a kind
of the scheme (`DeploymentList`); the kind of any other list is the document's own text, with or
without a space (`Widget List`), and the refusal keeps its reason and says `a list (its kind is left
out)`: the nesting limit (`is nested too deep`, with no count), the metadata it carries (its keys are
left out), the items or metadata that cannot be read, and the position of a failing item. A message
that could be two of these reasons, since a kind or a metadata key holds the words of the other, is
left out whole, before any of them is read (go-kure/launcher#1889).

The refusals of a kind component's own properties, which run before any environment policy, quote
none of the author's values or keys either (go-kure/launcher#1878). The required-field check names a
map key only where it is readable (ASCII letters, digits, `.`, `-` and `_`) and otherwise says
`[a key that could not be read]`, so a header name that is a URL with a password is located and not
written. A decode error of the properties comes from `builtin.DecodeStrictJSON`, which names the
kind of a value a type refused, keeps the field and the Go type where the text of the decoder
quoted a string that is not readable, and quotes an unknown key only where it is readable (the
rules are in that package's README). A plain wrong value keeps the decoder's own text. What is
refused does not change. `garage-bucket` and `garage-key` pass on the Garage operator's own
validation message, which can quote a name, a label or a data key as written; every part of the
message that a value that is not readable or a secret covers, as written or as quoted, is replaced
(`[a value that could not be shown]`).

A quantity a component parses itself, or one its decoded type holds, is refused outside the signed
64-bit range with `quantity is outside the signed 64-bit range`, the property named, and so is a
decimal exponent beyond 1000 (go-kure/launcher#1958), and more than 1000 digits after the decimal
point (go-kure/launcher#1967): `persistentvolumeclaim` and `pvc` volume sizes,
`emptyDir` `sizeLimit`, container `resources`, a `resourceFieldRef`
`divisor`, the database storage sizes and the quantity fields of a strictly decoded kind.
The policy maximum comparison also refuses such an exponent or fraction in the text it is given. A
value that another decoder has read first, as in a manifest or a marked field of a custom kind,
reaches it as that decoder left it.

A `hugepages-<size>` name whose page size does not parse, is zero or negative, or is above the range
(`hugepages-foo`, `hugepages-0`, `hugepages-16Ei`) is refused as `invalid hugepage resource name` in
container `resources`, in a `resourceFieldRef` `resource`, and in the resource blocks of a decoded
type that the build checks for hugepages, `cnpg-cluster` `resources` among them
(go-kure/launcher#1967).

Under a policy that forbids explicit secrets, an `httpGet` header named `Authorization` or
`Proxy-Authorization` (in any case) in a probe or a lifecycle hook is refused as `oam.RefusalExplicitSecret`:
the kubelet sends its value from the pod spec, where it is held in the clear, and an `httpHeaders` entry has no
form that reads a Secret (go-kure/launcher#1860). One check (`enforceHeaderCredentials`, with the predicate
`credentialHeader`) holds every container a type builds: the main container, init containers and sidecars of
the types built from the shared container fragment (`probes.<readiness|liveness|startup>`,
`lifecycle.<postStart|preStop>`), every container of the kinds that take a pod as the API type (through
`enforcePodTemplatePolicy`: the workload kinds, `pod`, `podtemplate`, `replicaset`, `replicationcontroller`,
`cnpg-pooler`'s template, and the `containers` and `initContainers` of `prometheus`, `alertmanager` and
`thanosruler`), the listed containers and the spec's own probes of `vm-agent`, `vm-alert` and `vm-single` (and of the `vl-` and `vt-` kinds), and a workload object a
`passthrough` or `manifests` document carries, or a custom resource's `podSpecs` node
(`enforceExplicitSecretObject`). The same holds for `vm-alertmanager`, `vm-auth` and `vm-cluster`. The refusal names the header's path and name, never its value. A chart's
rendered pod is not held (`enforcePodGates` is the rendered-object check's), as a Secret a chart renders is
not. Not read: a header of another name, a credential in the probe's `path` or `host` or an exec command, a
probe an operator generates itself, a cnpg-cluster's probes and a MariaDB kind's (neither type has a header
field), and an operator custom resource a `passthrough` carries outside a declared `podSpecs` node, other
than a kind the raw objects' typed check holds (`enforceTypedExplicitSecret`: Prometheus, ThanosRuler,
Alertmanager, VLAgent, VLCluster, VLDistributed, VLSingle, VMAgent, VMAlert, VMAlertmanager, VMAlertmanagerConfig,
VMAnomaly, VMAuth, VMCluster, VMDistributed, VMEstimator, VMSingle, VTAgent, VTCluster, VTSingle, Pooler;
go-kure/launcher#1830).

The workload types that keep the reshaped form, the kinds that take a pod as the API type, the
source types `helm`, `gitrepository`, `helmrepository`, `ocirepository`, `oci`, `bucket`, `helmrelease`,
`imagerepository`, `resourcesetinputprovider` and `manifests`, the `fluxcd-provider` type, `passthrough`,
`helmtemplate`, `crd`, `horizontalpodautoscaler`, `persistentvolume`, `persistentvolumeclaim`, `metallb-bgppeer`,
`certificate`, `issuer`, `clusterissuer`, `secretstore`, `clustersecretstore`, `externalsecret`,
`clusterexternalsecret`, `prometheus`, `alertmanager`, `thanosruler`, `replicationsource`,
`replicationdestination`, `postgresql` and
the CloudNativePG kinds `cnpg-cluster`, `cnpg-pooler`, `cnpg-objectstore`, `cnpg-imagecatalog` and
`cnpg-clusterimagecatalog` publish, in
`boundedBy`, which classes an authored value at a property can cause (`bounds.go`,
go-kure/launcher#1580, go-kure/launcher#1711). No schema fragment carries a bound: each type states its own.
The source types declare `registry` on the property that names where they are fetched from (a `bucket`
also on `provider`, for the gcp host; `helmrelease` on its `chart` node). A document the handler reads
object by object declares the classes of the refusals of those objects (`documentClasses`): `manifests` on
`inline` and `url`, and `passthrough` on its open `object` node. `helmtemplate` declares `registry` on
`source.url`, and on its open `values` node the classes of the objects its chart renders
(`renderedClasses`, the classes of `documentClasses` except `explicit-secret`: a Secret a chart renders is not
refused); `secretValues` lists the same and `explicit-secret`. `source.url`, `chart` and `version` declare none of
the rendered classes. `helm` declares `explicit-secret` on `secretValues` under both deliveries (`helmBounds`) and
nothing on `values`: under `delivery: template` it is bounded as `helmtemplate` is, which its description says and
`TestBoundedBy_HelmValuesUnderTemplate` holds (the refusal under template, no refusal under flux, and the place `values`
lowers to). `fluxcd-provider` is not a
source: it declares `explicit-secret` on `address`. `crd` declares `registry` on `url` (its `inline` source
declares nothing), `horizontalpodautoscaler` `replica-maximum` on `maxReplicas`, `persistentvolume`
`host-path` on `hostPath` and `local` and `storage-maximum` on its open `capacity` node (the bound applies to
its `storage` key), and `persistentvolumeclaim` `storage-maximum` on `size` (`persistentVolumeBounds`).
`metallb-bgppeer` declares `explicit-secret` on `password`, and `certificate` on its open `keystores` node (the
keystore passwords). `issuer` and `clusterissuer` declare `resource-maximum` on their open `acme` node, for the
cpu and memory of an HTTP01 solver's pod (`issuerBounds`). `secretstore` and `clustersecretstore` declare
`explicit-secret` on their open `provider` node, for a credential written as a `value` and for the data of the
`fake` provider (`secretStoreBounds`). `externalsecret` declares `explicit-secret` and `unreadable-object` on
its open `target` node, and `clusterexternalsecret` on `externalSecretSpec`, for the object `target.manifest` has
the operator write (`targetManifestBounds`): a Secret is refused under a policy that forbids explicit secrets,
and a kind the policy reads is refused under any applied policy, no limit lifting it. The other five MetalLB
kinds raise no policy refusal and declare nothing.
`prometheus`, `alertmanager` and `thanosruler` declare what their workload check raises
(`enforceMonitoringWorkloadPolicy`; `monitoringBounds`): `replica-maximum` on `replicas` (and, for a
Prometheus, on `shards`, since the pods are replicas times shards), `registry` on `image` (an unset image is
refused under an allowlist, since the operator then chooses it), `storage-maximum` on `storage`,
`resource-maximum` on `resources`, and, on the open `volumes`, `containers` and `initContainers` nodes, the classes of
a pod's volumes and containers, `explicit-secret` for a credential header in a probe or hook included (a patch of the
reloader the operator generates included: unpatched, its image is the operator's own, which an allowlist cannot hold).
The types built from the shared container fragment declare `explicit-secret` on each container's open
`probes.readiness`, `probes.liveness`, `probes.startup`, `lifecycle.postStart` and `lifecycle.preStop` nodes, and a
pod written as the API type on `containers` and `initContainers` (`containerBounds`, `podBounds`). A Prometheus declares `registry` and `resource-maximum` on `thanos`
(the sidecar's image and resources) and `explicit-secret` on `remoteWrite`, `remoteRead` and `apiserverConfig`
(a `bearerToken`); a thanosruler declares `explicit-secret` on `remoteWrite`. A prometheus and an alertmanager
declare `host-namespace` on `hostNetwork` and `privileged` on `securityContext` (`windowsOptions.hostProcess`).
A thanosruler declares no `securityContext` class: its HostProcess switch needs a host network it has no field for,
so it is refused as invalid before the policy. The operator-filled memory request of 200Mi (alertmanager and
thanosruler, where `resources` names none) is held to the memory maximum and sits on `resources`; the test row shows
the authored form only. `podmonitor`, `prometheus-probe`, `prometheusrule` and `servicemonitor` raise no policy
refusal and declare nothing.
`replicationsource` and `replicationdestination` declare what `enforceVolsyncMovers` raises, on the field each
limits (`volsyncBounds`): `storage-maximum` on the capacity of each volume a mover provisions (`capacity`, restic's
`cacheCapacity`, and a source's syncthing `configCapacity`) and `resource-maximum` on each `moverResources`. The
`rsync` mover (over SSH) is run as root with seven added capabilities whenever it is authored, so the mover itself
declares `container-capability`, and it has no security context; `rsyncTLS`, `rclone`, `restic` and, on a source,
`syncthing` declare `privileged` on `moverSecurityContext.windowsOptions.hostProcess`.
`postgresql` and the CloudNativePG kinds declare what their
policy check raises (`cnpg_cluster.go`, `cnpg_pooler.go`, `cnpg_common.go`): `replica-maximum`,
`resource-maximum`, `storage-maximum` and `registry` on a Cluster's own properties, and the classes of a
pod, on the one open `template` node, for a Pooler; their structured properties are open nodes, so a class
sits on the node and a value below it raises it. `object-kind` (the transform's) is declared on none.

## Pod view of a monitoring workload object (`MonitoringPodSpec`)

`MonitoringPodSpec` returns the pod fields the author wrote, and `MonitoringGeneratedContainers` the names
of the containers the operator generates beside them.
See [Policy defaults, endpoints and outputs](/site/content/api-reference/oam-components/policy-and-endpoints.md#pod-view-of-a-monitoring-workload-object-monitoringpodspec).

## Declared endpoints of a chart

See [Policy defaults, endpoints and outputs](/site/content/api-reference/oam-components/policy-and-endpoints.md#declared-endpoints-of-a-chart).

A `networkpolicy` peer that names a `helmrelease` component selects the labels launcher puts on the
release's pods, and each declared endpoint selector. A release with `targetNamespace` outside the
application's namespace, or with `kubeConfig`, is refused
([NetworkPolicy peers by component](/pkg/oam/builtin/traits/README.md#networkpolicy-peers-by-component);
go-kure/launcher#2077).

The `networkpolicy`, `cilium-networkpolicy`, `cilium-clusterwidenetworkpolicy` and `passthrough` kinds
mark themselves (`WritesNetworkPolicy`), so the transform reads the policy they emit when it decides on
`<component>-allow-metrics`
([The monitoring trait](/pkg/oam/builtin/traits/README.md#the-monitoring-trait);
go-kure/launcher#2077).

## Declared outputs

Every kind component (a type that takes `objectName`) publishes its one object as the output
`object`: the engine does it, so a handler declares nothing, and a new type cannot join the
registry without it (`TestOutputs_EveryObjectTypePublishesItsRecord`). `postgresql`,
`webservice` and `worker` declare the objects they lower into. `postgresql` also declares the
two objects CloudNativePG creates from its Cluster, derived from the Cluster's name: the
application Secret (`app_secret`, absent when `credentialsSecret` or `recovery.secret.name`
is set) and the
read-write Service (`rw_service`, always present).

See [Policy defaults, endpoints and outputs](/site/content/api-reference/oam-components/policy-and-endpoints.md#declared-outputs).

## Per-type highlights

Wrong-type handling for the optional top-level properties go-kure/launcher#405
moved onto the presence-reporting helpers: `port` on `webservice`, `daemonset`
and `statefulset` (the latter two have since dropped it, go-kure/launcher#690,
and both are raw kinds now, go-kure/launcher#1629;
`parseInt32Field`; on `webservice` the `Endpoints` declaration runs the
rule's whole parse, so a wrong type is not declared as an endpoint on port 80
either, and neither is a component without an `image`; what the rule's
lowering refuses after the parse is one of the four things an endpoint entry
does not see, `pkg/oam`, "Name roles and the `Naming` hook"), `topologySpread` on `webservice` and
`worker` and `prune` on `oci` (`parseBoolField`), and `path`, `interval` and `targetNamespace` on `oci`
(`parseStringField`, so an authored `""` still reads as absent). A present value of the wrong type is rejected by
name (`topologySpread: must be a boolean, got string`) and a null reads as
absence. Before, each fell back to its default as though the key had been
omitted — `topologySpread: "false"` kept the spread constraints and
`prune: "false"` pruned — for a handler called directly; schema validation
already refused these shapes in an authored document. One authored shape does
change: `port` is declared `integer` with no maximum, so an integer outside the
int32 range (`port: 5000000000`) passed validation and built as though no port
were authored (80 on `webservice`, none on `daemonset`/`statefulset`); it is
now refused by value, not by type (`port: must be an integer within int32
range, got 5000000000`). `parseInt32Field` words that case apart from a wrong
type for every field it reads, so an out-of-range `replicas` or
`minReadySeconds` gets the same range message. `postgresql`'s other top-level
reads (`storageSize`, `backup`, `pooler`, …) were converted separately, in
go-kure/launcher#512 (see the `postgresql` entry below).

Opening lines of an entry:

- **cnpg-imagecatalog**, **cnpg-clusterimagecatalog**, **cnpg-backup**,
  **cnpg-scheduledbackup**, **cnpg-databaserole**, **cnpg-publication**,
  **cnpg-subscription** (go-kure/launcher#790) are the kind-named projections
  of seven objects of the CloudNativePG API, `postgresql.cnpg.io/v1`, beyond
  those of **cnpg-cluster** and **cnpg-pooler**, below: an
  ImageCatalog, a ClusterImageCatalog, a Backup, a ScheduledBackup, a
  DatabaseRole, a Publication and a Subscription. Each emits that one object,
  named after the component unless `objectName` names it; the handler adds no
  label, no annotation and no default of its own. **The ClusterImageCatalog
  is cluster-scoped**: the object carries no namespace, whatever namespace the
  application is built for, and its name is claimed cluster-wide. The other
  six are namespaced and are written in the build namespace. One rule lowers
  onto one of them: `postgresql` emits a `cnpg-scheduledbackup` for each
  `backup.schedules` entry (go-kure/launcher#1001, below); it emits none of
  the other six.

Full entry: [Kinds: PostgreSQL and CloudNativePG](/site/content/api-reference/oam-components/kinds-postgres.md).

Opening lines of an entry:

- **alertmanager** (go-kure/launcher#790) is the kind-named projection of an
  Alertmanager of the Prometheus operator's `monitoring.coreos.com/v1` API. It
  is built on `policyHeldKind` (`policyFreeKind` with a policy check, see
  **storageclass**, below) and emits that one object in the build namespace,
  named after the component unless `objectName` names it; the handler adds no
  label, no annotation and no default, and declares the object as namespaced. Launcher
  emits no pod, no StatefulSet, no Service and no Secret for it: the operator
  builds a StatefulSet from the object and runs the pods. What the spec says
  of those pods is held to the environment policy as a workload kind's own
  fields are.

Full entry: [Kinds: monitoring](/site/content/api-reference/oam-components/kinds-monitoring.md).

Opening lines of an entry:

- **mariadb**, **mariadb-backup**, **mariadb-physicalbackup**, **mariadb-restore**,
  **mariadb-sqljob** (go-kure/launcher#1819) are the kind-named projections of the
  mariadb-operator's `k8s.mariadb.com/v1alpha1` MariaDB, Backup, PhysicalBackup, Restore and
  SqlJob (operator release 26.10.2, `github.com/mariadb-operator/mariadb-operator/v26`,
  MIT licence). Each takes the whole spec type, strictly decoded, under its json names,
  and emits its one object in the build namespace, named after the component unless
  `objectName` names it. These are the five kinds of that API that start pods. Their
  handlers declare no kind scope: the object kind check takes the base library's table
  (namespaced) unless another counted handler declares the kind. The operator's API type
  is the only source of the schema's key set
  (`TestMariadbKinds_SchemaCoversSpec` holds it both ways), so a field the operator adds,
  removes or retypes fails a test at the next version bump. All five publish every
  field below the top level too (`withAPIDepth`), with the CRD's required marks. The kinds are built on
  `policyHeldKind` and applied by **one walk of the decoded type**
  (`mariadb_common.go`, `mariadbWalk`), not by a list of paths: every `ResourceRequirements`
  gets the cpu and memory maxima, every `SecurityContext` gets `privileged` and the
  capability lists, every `hostPath` volume is refused unless the policy allows host
  paths, every volume claim spec and `storage.size` gets the storage maximum, and a
  MariaDB's `replicas` gets the replica maximum. Its images (the instance, each init and
  sidecar container, the metrics exporter, and the agent and init container of replication
  and galera) are held to the registry allowlist, and one of an enabled section left out is
  refused under an allowlist, since the operator then chooses it. The bounds the schema
  declares are derived from the same types (`TestMariadbKinds_BoundsAreTheWalks`), and
  `TestMariadbKinds_WalkPlaces` pins the places each kind reaches, so a place a dependency
  bump adds shows as a failing test. The four job kinds name no image: the job pods also run
  the operator's own image, chosen in the operator's configuration, and the image of the
  MariaDB they refer to; launcher's registry policy does not see either. **Defaulted zeros.**
  A scalar the author writes as 0 or "" that the operator's type omits, or that its
  SetDefaults reads as unset, gets a default in its place, so an authored zero cannot be
  carried and is refused, naming the default. The lists are the CRD's non-zero defaults,
  read mechanically (`TestMariadbKinds_EveryCRDDefaultIsHeld`), and the fields the
  operator's own SetDefaults fills, swept from operator 26.10.2
  (`TestMariadbKinds_EveryOperatorFillIsHeld`): on a MariaDB `replicas`, `port`,
  `maintenance.drainGracePeriodSeconds`, the three service `type` fields,
  `updateStrategy.type`, `bootstrapFrom.logLevel`, `image` and, unless it recovers to a point in time,
  `bootstrapFrom.backupContentType`, and, only where
  their section is enabled, `metrics.exporter.port`, `metrics.exporter.image`, `metrics.username`, the agent `port`, `image`
  and `probePort` and `basicAuth.username` (when basic auth is enabled) of Galera and
  replication (and an authored empty init container `image`), and `galera.replicaThreads`, `galera.sst` and `galera.galeraLibPath`; on
  the job kinds `backoffLimit`, `restartPolicy`, `logLevel`, `compression` and, on a Backup
  and a PhysicalBackup, a zero `maxRetention`. The operator's own SetDefaults, not the CRD,
  fills the ports, `replicaThreads`, the strings it derives, `compression`, `maxRetention` and
  the `backoffLimit` of a Backup and a PhysicalBackup. A PhysicalBackup of volume snapshots
  keeps its `compression` and `backoffLimit`, as the operator applies no default there. A
  pointer field is no member of the class: a zero behind a pointer is carried. The job kinds'
  `mariaDbRef.waitForIt` fill is reported as a built-in default (`TransformWithProvenance`);
  an authored value is not.
  The kinds are namespaced, which
  kure's scope table knows, so a policy that forbids cluster-scoped objects builds them. Under
  a policy that requires image digests, a MariaDB with an enabled
  `galera` or `replication` and `updateStrategy.autoUpdateDataPlane: true` is refused, naming
  both fields: the operator then sets the agent and init container images to the tag or
  digest of its own configured image, so a pinned digest can come out as a tag. **Not held:** the operator's `PodSecurityContext` (the
  type has no `windowsOptions`, so no `hostProcess` switch), an `emptyDir` `sizeLimit`, the
  operator's admission webhooks and controller code (not read), and a `mariadb` lowering
  rule or model, which is a separate layer. The metadata the operator copies onto the pods it
  runs and onto the objects it creates is held to the reserved keys (`mariadbHolders`).
  Required fields follow the rule of the other CRD-backed kinds (go-kure/launcher#883): the
  list is generated from the CRDs the linked module ships. The five kinds build their objects
  with the base library's constructors. The kinds of the API that start no pod (`Database`, `User`,
  `Grant`, `Connection`, `PointInTimeRecovery`, `ExternalMariaDB`) are no Go kinds: they
  ship as definitions (`mariadb-database` and the five others, see
  [`pkg/oam/shipped`](https://github.com/go-kure/launcher/blob/main/pkg/oam/shipped/README.md)),
  and `MaxScale` is out of scope. No capability is required.
- **webservice / worker** — `image`, `replicas` (default 1), `port` (webservice),
  plus the `DeploymentSpec`-level surface the two share —
  `strategy`, `minReadySeconds`, `revisionHistoryLimit`, `paused` and
  `progressDeadlineSeconds` (go-kure/launcher#341, see "Deployment-level
  properties" above). These two own the reshaped form of a Deployment alone
  (go-kure/launcher#1629); the kind-named `deployment` takes the upstream spec.
  They keep launcher's own opinions: `topologySpread` and the four-key
  `affinity` shorthand, and on `webservice` the `port` that drives the Service.
  Neither publishes the raw `corev1` `affinity`. Both publish `tolerations` and
  `topologySpreadConstraints` as the `corev1` shapes (go-kure/launcher#1473, see
  "Raw scheduling properties" above); authored constraints need
  `topologySpread: false`.
  The `webservice` rule implements the optional `oam.EndpointProvider`: it declares its own
  pods (by the two selector labels) on the declared `port` (its single `port` property drives both
  the container port and the Service port), letting a downstream platform synthesize generic
  app→app connections targeting a webservice. `worker` declares no in-cluster port and emits no
  Service, so it deliberately advertises no endpoint (not an `EndpointProvider`).

Full entry: [Kinds: core workloads](/site/content/api-reference/oam-components/kinds-core-workloads.md).

Opening lines of an entry:

- **ingress** (go-kure/launcher#790) is the kind-named projection of a
  networking.k8s.io/v1 Ingress, on the recipe of `resourcequota`: one
  schema key per json field of `networkingv1.IngressSpec` (`ingressClassName`,
  `defaultBackend`, `tls`, `rules`), the property map decoded strictly into
  that type under the null contract, two spellings of one field refused, and
  `TestCoreKindSchemas_CoverSpec` holding the schema to the linked type. It
  emits one Ingress named after the component in the build namespace, with the
  authored spec and nothing else. No field is required by the decode and none
  is filled: an Ingress with neither a `defaultBackend` nor a rule, a path
  without a `pathType` and the API's other value rules are left to the API
  server. A null list element (`rules: [null]`, a null path or TLS entry) is
  refused by its path. Beside an `expose` that strips a path on ingress-nginx,
  on the same class and host name, its paths are written as patterns (see
  [the expose trait](/pkg/oam/builtin/traits/README.md#the-expose-trait)).

Full entry: [Kinds: networking](/site/content/api-reference/oam-components/kinds-networking.md).

Opening lines of an entry:

- **issuer**, **clusterissuer**, **certificate** (go-kure/launcher#790) are
  the kind-named projections of three objects of cert-manager's
  `cert-manager.io/v1` API: an Issuer, a ClusterIssuer and a Certificate. Each
  is built on `policyHeldKind` (`policyFreeKind` with a policy check, see
  the **storageclass** entry) and emits that one object, named after the component unless
  `objectName` names it; the handler adds no label, no annotation and no
  default. An `issuer` and a `certificate` are emitted in the build namespace
  (a `certificate` whose Secret a Flux object reads, under a Flux namespace, in
  that namespace)
  and declare their object as namespaced. A `clusterissuer` is emitted with no
  namespace and declares its object as cluster-scoped, so its name is claimed
  in no namespace. An Issuer and a ClusterIssuer share one spec type
  (`IssuerSpec`), and what is said of an issuer below holds for both kinds.

Full entry: [Kinds: secrets, certificates and backup](/site/content/api-reference/oam-components/kinds-secrets-certs-backup.md).

Opening lines of an entry:

- **helm** (go-kure/launcher#349, `helm.go`) — the role-named Helm component: a
  component-position lowering rule (`HelmRule`), not a handler, that lowers to the
  kind-named terminals. Properties: `chart`, `version`, `delivery`
  (`flux` default | `template`), `source` (inline `url` with optional `kind` and,
  for a GitRepository, `ref`, for an OCI chart, `digest`; an inline Bucket's `kind`, `endpoint`, `bucketName`,
  `provider`, `region`, `prefix`; beside any of these a `name` for the generated
  source; or a reference `{name, kind, namespace}` to an
  existing HelmRepository, GitRepository, Bucket, OCIRepository or HelmChart),
  `values`, `valuesMode` (`inline` |
  `configMap`), `valuesConfigMapName`, `secretValues` (the sensitive part of the
  values tree, see below), `valuesSecretName`, `helmReleaseName` (the name of
  the HelmRelease object, see below),
  `scopeOverrides`, `hookGroupNamePrefix` and `layoutKustomizationName` (each under
  `delivery: template` only, see below),
  and the HelmRelease keys `interval`, `releaseName`,
  `targetNamespace`, `driftDetection`, `install`, `upgrade`, `valuesFrom`.
  **Values text:** `go.yaml.in/yaml/v3` writes the text of the values ConfigMap and Secret. A text
  that starts with a line break can be written as a block (`|2-`), and the name of the object is
  computed from the written text.
  **Action fields (go-kure/launcher#1992):** `helm` and `helmrelease` declare the fields of
  `driftDetection`, `install` and `upgrade` in their property schema, and `helmrelease` those of
  `test`, `rollback` and `uninstall` too: names and types derived from the Flux types, descriptions
  generated from the HelmRelease CRD (`zz_generated_crd_fields.go`). The objects stay open.
  `helmrelease` requires below them the fields the CRD requires (a `driftDetection.ignore` rule's
  `paths`, a test filter's `name`, a `strategy.name`); `helm` requires none. A null entry of a declared list is refused
  (`driftDetection.ignore`, a rule's `paths`, `test.filters`), and so is a value outside a
  field's fixed set, among them `install.strategy.name` and `upgrade.strategy.name`
  (`RemediateOnFailure`, `RetryOnFailure`) and `upgrade.remediation.strategy` (`rollback`,
  `uninstall`). An authored `""` is refused on those three, since the object would carry it and
  the CRD's set lacks it (go-kure/launcher#2131), and stays accepted where the object leaves it out.
  **Reserved metadata keys (go-kure/launcher#1857):** under `delivery: flux`, `helm` holds
  every map key of its own `values` and `secretValues` to `TransformContext.ReservedMetadataKeys`
  when lowered (`LoweringContext.CheckHelmValues`), in every `valuesMode`, except the keys of a
  map right under `nodeSelector` or `matchLabels`. The refusal names the component and the key's
  path, never a value. A `helmrelease`'s `spec.values` is checked the same way by the ownership
  wrapper. Values an authored `valuesFrom` entry reads stay unchecked. Under `delivery: template`
  the values are not read; the rendered objects are checked instead.

Full entry: [Kinds: Helm](/site/content/api-reference/oam-components/kinds-helm.md).

Opening lines of an entry:

- **postgresql** — `provider: cnpg`, `version` (default `16`), `storageSize`
  (precedence: authored > policy default `storageSize` > `1Gi`), `replicas`,
  `backup` (`objectStore`, `objectStoreObjectName`, `retentionPolicy`,
  `serverName`, `schedules`; see "Backup" below), `monitoring.enabled`,
  `pooler.enabled`, `poolerName`, `managedRoles`, `databases` (each with an
  optional `objectName`), `clusterObjectName`, `storage.class` (a StorageClass
  alias of the Cluster Profile; unwritten takes its default class) and
  `credentialsSecret` (the Secret with the owner's login).
  The schema publishes what the parser refuses: `recovery.source` is required,
  its `objectStoreName` and `objectStore` are an exactly-one group, and
  `recovery.target`'s five selectors and `bootstrap`'s `initdb` and
  `pg_basebackup` are at-most-one groups.
  The schema publishes every block's keys and no other, and a key a block does not
  read is refused by its path (go-kure/launcher#2069).
  Without `imageName` the Cluster runs `ghcr.io/cloudnative-pg/postgresql:<version>`,
  which the rule also answers as its `oam.ImagePicker`, so `kurel.Images` lists it.
  **`clusterObjectName` names the Cluster in place of the component name.
  CloudNativePG derives the Cluster's Services and Secrets from the Cluster's
  name, the default backup path moves with it, and renaming an existing
  Cluster creates a new one: the old one is pruned with its data unless it is
  protected** (see "The Cluster's and the ObjectStore's names" below).

Full entry: [Kinds: PostgreSQL and CloudNativePG](/site/content/api-reference/oam-components/kinds-postgres.md).

Opening lines of an entry:

- **passthrough** — `object` (full apiVersion/kind/metadata/spec), `clusterScoped`.
  Its config exposes `ComponentName() string` (the `oam.ComponentNamed` interface) so
  consumers can attribute the emitted resource to its owning OAM component.
  **`object` must be a single object; a list is rejected.** `Generate` emits the map
  verbatim as one resource and fills in metadata it finds missing: `metadata.name`
  defaults to the component name when it is absent, empty, **or not a string**, and
  on a namespaced object `metadata.namespace` likewise — so an inline *non-empty
  string* namespace survives untouched, while a non-string one is replaced rather
  than emitted. The values of the emitted object are JSON values (`int64`, `float64`,
  `json.Number`, `map[string]any`, `[]any`), whatever Go types the authored object
  held, so the emitted `Unstructured` can be deep-copied (go-kure/launcher#1162); the
  config's own `Object` keeps the authored values. A number is an `int64` where it
  fits, a `float64` where a `float64` holds it exactly, and otherwise a `json.Number`
  with its own digits (an integer beyond the `int64` range, `9.223372036854775809e18`,
  a `1e-9999999`), so no digit is rounded; an authored `json.Number` takes the type its
  text has, and an empty one is `0`, as `encoding/json` writes it
  (go-kure/launcher#1167, go-kure/launcher#1170). A value with no JSON form (a func, a
  chan, a complex number, a NaN or infinity, a `json.Number` that is not a number) is refused,
  naming the field, instead of being emitted for a deep copy to panic on
  (go-kure/launcher#1166). An object with a key given twice in one JSON object, at any
  depth (a `json.RawMessage` a Go caller built), is refused, naming the field: the
  policy check and the emitted object would otherwise read it differently. The
  field is named by the path every passthrough error uses (`fieldPath`): keys
  joined by dots, and a key that is empty or holds a dot, a bracket or a quote
  written as a quoted index, `labels[""]` or `labels["a.b"]`, so that two different
  fields never share a path. A number
  beyond `float64` range in that object is read as text and is not refused
  (go-kure/launcher#1176).

Full entry: [Kinds: core workloads](/site/content/api-reference/oam-components/kinds-core-workloads.md).

- **vm-single** (go-kure/launcher#1820, `vmsingle.go`, `vm_common.go`) is the kind-named
  projection of a VictoriaMetrics operator VMSingle (operator v0.76.0). Its properties are the
  top-level fields of `VMSingleSpec`, decoded strictly into the base library's types of the
  operator's API (kure's `pkg/kubernetes/victoriametrics`), which kure holds to the release's
  CRD. A field on which an authored `0` or `false` differs from an absent one (the operator fills it when absent)
  is a pointer there, as in the operator's own type, so it reaches the object as written and
  launcher fills nothing. A string the operator defaults when it is empty is unset to the operator
  too, so an authored `""` loses nothing.
  - `vm-single`, `vm-agent`, `vm-alert`, `vm-alertmanager`, `vm-alertmanager-config`, `vm-auth`,
    `vm-anomaly`, `vm-cluster`, `vm-estimator`, `vm-distributed`, `vl-single`, `vl-agent`,
    `vl-cluster`, `vl-distributed`, `vt-single`, `vt-agent` and `vt-cluster` publish the fields
    below the top level too (`withAPIDepth`), with descriptions, the CRD's fixed sets, and a
    required mark on each published field the build refuses left out. Where a CRD leaves an object
    open, the fields below it gain no fixed set (`TestVMKinds_KeepSetsAndMarks`), and a
    distributed kind publishes none of its CRD's sets that it did not publish before (a zone's
    `trafficMode` keeps its own), since the build takes other values. `vpa` stays an open object,
    in a pod section too; what else has no schema is named, with its reason, in `fullDepthLeftOut`
    (`full_depth_test.go`).
  - The policy walks the decoded value: every `ResourceRequirements` (cpu and memory
    maxima), each container of `containers` and `initContainers` (image registry, privileged,
    capabilities, and a credential header in a probe or lifecycle hook where the policy forbids
    explicit secrets), the spec's own `livenessProbe`, `readinessProbe` and `startupProbe` (the
    same header, go-kure/launcher#1860), `securityContext` (the privileged and capability fields the operator
    copies onto every container it builds, and the pod's `windowsOptions.hostProcess`),
    `volumes` (hostPath, an ephemeral claim's storage, an image volume's reference) and the
    `storage` claim. `TestVMSingle_WalkPlaces` pins every place, so a field a version bump
    adds that the walk would reach fails there.
  - An image is `{repository, tag, pullPolicy}`; the build composes the reference as the
    operator does, a digest in `tag`, and holds it to the registry allowlist and the image
    level; with the licence the operator adds to a tag it derives from `componentVersion`.
    Under an allowlist a repository left out of `image`, an empty `configReloaderImage` where
    the operator starts a reloader (`ingestOnlyMode: false`, a relabel rule or a
    stream-aggregation rule: `VMSingle.HasConfigReloader`) and a `vmBackup` with no image are
    refused, naming the field, since the operator then chooses the image; with no allowlist
    they stay unset, and a default VMSingle, which starts no reloader, needs no reloader image.
  - A credential written in the clear is refused, without quoting it, where the policy forbids
    explicit secrets: `apiServerConfig.bearerToken`, `license.key`, an `Authorization` or
    `Proxy-Authorization` entry of any `headers` list, and a URL with a password in its user info
    in any string of the operator's types, whatever the field is named: a field, a list element
    (`rulePath`) or a map value (`extraArgs`, `oauth2.endpoint_params`). A `...File` field can name
    a URL that VictoriaMetrics fetches. The forms that name a Secret pass. A relabel `regex` or `if`
    and a stream-aggregation `match` hold patterns, not URLs, and are not read. `inlineScrapeConfig`
    is read as one string, not as the YAML it holds.
  - Under the same policy a flag in `extraArgs` or `configReloaderExtraArgs`, and an OAuth2
    parameter in `endpoint_params` (`endpointParams` of the `operator/v1` kinds), is refused by its
    name where it has a value (go-kure/launcher#1877). Only a name made of ASCII letters, digits, `.`,
    `-` and `_` can be read; a name with any other character (`tenant/name.password`, a
    percent-encoded `client%5Fsecret`) is refused where it has a value, since it can name a credential
    the rule cannot see, and the refusal says the name could not be read without writing it. No
    VictoriaMetrics flag or OAuth2 parameter name has such a character. A name is read by its last segment (after the
    last `.`), in any case and with `-` and `_` dropped, so `-httpAuth.password`,
    `reload-url-auth-key` and `client_secret` match. The segments that name a credential are
    `password`, `bearertoken`, `token`, `accesstoken`, `refreshtoken`, `apikey`, `license`,
    `clientsecret`, `clientassertion`, `assertion`, `subjecttoken` and `actortoken`, and any segment
    ending in `authkey`; the list is a choice, not a standard. A form that names a file or a Secret
    (`passwordFile`, `bearerTokenFile`) is not in it and passes, as does a flag with no value. A
    literal environment value (`extraEnvs[].value`, and a container's or init container's `env`) is
    refused where it is a URL with a password in its user info; a variable's name is not read, and
    `valueFrom` passes. The refusal names the flag, the parameter or the variable's place, never the
    value.
  - With `serviceAccountName` unset and `ingestOnlyMode: false`, the operator creates a
    ClusterRole and a ClusterRoleBinding for the VMSingle. A policy that allows no
    cluster-scoped object refuses that VMSingle; a named service account, or the default
    `ingestOnlyMode`, passes. An operator configured to watch some namespaces creates Roles
    instead; the build cannot see that setting and refuses in both cases.
  - A `vpa` section is refused where the policy bounds cpu or memory, and passes as authored
    where it does not.
  - Where `useDefaultResources` is not `false`, the operator fills its own default cpu request
    and limit into a block that names neither the request nor the limit of cpu, and the same for
    memory, one resource at a time (go-kure/launcher#1883). The values come from the operator's
    configuration (its `VM_<KIND>DEFAULT_RESOURCE_*` settings; for a VMSingle at v0.76.0, by
    default, requests 150m and 500Mi, limits 1200m and 1500Mi), which the build cannot read, so
    under a cpu maximum such a block is refused for cpu, and under a memory maximum for memory:
    `resources`, `configReloaderResources` where the operator starts a reloader, and
    `vmBackup.resources` where `vmBackup` is set. Name a request or a limit of that resource, which
    the maxima then hold, or set `useDefaultResources: false`, which switches the defaults off for
    all three. A `containers` entry that patches the operator's own container by name does not
    count: the block itself must name it. With no maximum, nothing is refused.
  - An unset `replicaCount` runs one pod (the API server's default for the Deployment the
    operator builds), which is held to the replica maximum, as an unset `replicas` of a
    `deployment` is; only a maximum of 0 refuses it.
  - A VictoriaMetrics object carried raw (a `passthrough` object, a `manifests` source) is a
    custom resource the document passes as it is: neither the resources and replica count it
    writes nor those the operator fills are held to the maxima. The kind-named components hold
    both.
  - A field the CRD requires in a node it describes, which the type writes whether or not it
    was authored, is refused where its parent is authored and it is not (the generated required
    list of `kind_required.go`, derived from the pinned CRD); a label selector's `key` and
    `operator` are held the same way, below the open nodes too. An authored null reads as
    absent everywhere, in a relabel `regex`, `if` and a stream-aggregation `match` too.
  - Limits: the CRD leaves `affinity`, `containers`, `initContainers`, `volumes`,
    `topologySpreadConstraints`, `extraEnvs`, `serviceSpec.spec`, the three probes,
    `dnsConfig`, `securityContext` and `serviceScrapeSpec` open, so the build holds the
    Kubernetes types there and not the schema, and the fields the Kubernetes API requires
    below them (a container's `name`) are not refused at build. An image the operator starts
    with no field to name it, and the operator's own configuration (a default image, a global
    registry prefix on a short repository), are not seen.

- **vm-agent** and **vm-alert** (go-kure/launcher#1820, `vmagent.go`, `vmalert.go`) are the
  kind-named projections of a VMAgent and a VMAlert, built as `vm-single` is, with the same walk,
  image, credential and `vpa` rules. What differs:
  - The CRDs require `remoteWrite` (each with a `url`) of a VMAgent and `datasource` (with a
    `url`) of a VMAlert; the schema publishes both required.
  - A default VMAgent starts a config reloader (`ingestOnlyMode` absent reads as false), so under
    an allowlist its `configReloaderImage` must be named. A VMAlert starts one only where it
    selects rules (`selectAllByDefault`, `ruleSelector` or `ruleNamespaceSelector`).
  - With `serviceAccountName` unset, the operator creates a ClusterRole and a
    ClusterRoleBinding for a VMAgent, unless `ingestOnlyMode` is true and no remote write names
    a Secret. A policy that allows no cluster-scoped object refuses that VMAgent. The operator
    creates no Role or ClusterRole for a VMAlert.
  - The storage request of each `claimTemplates` entry and of `statefulStorage` is held to the
    storage maximum. `hpa.maxReplicas` and `hpa.minReplicas` are held to the replica maximum, and
    an empty `hpa.metrics`, `hpa.behaviour.scaleUp.policies` or `scaleDown.policies` is refused,
    since the API server then applies its default metric or policies.
  - Limits: each of `shardCount` shards is a workload held to the replica maximum on its own,
    and `daemonSetMode` runs one pod per node, which no replica maximum bounds.

- **vm-alertmanager** and **vm-alertmanager-config** (go-kure/launcher#1820,
  `vmalertmanager.go`, `vmalertmanagerconfig.go`) are the kind-named projections of a
  VMAlertmanager and of the VMAlertmanagerConfig it reads. What differs from `vm-single`:
  - A VMAlertmanager always starts a config reloader, so under an allowlist its
    `configReloaderImage` must be named. The storage request of `storage.volumeClaimTemplate` and
    of each `claimTemplates` entry is held to the storage maximum.
  - Under a policy that forbids explicit secrets, a VMAlertmanager is refused for any
    `configRawYaml` (a whole configuration in the object can hold any credential; use
    `configSecret` or a `vm-alertmanager-config`), for `webConfig.basic_auth_users`, and for an
    `Authorization` or `Proxy-Authorization` value in `tracingConfig.headers`.
  - Under the same policy, either kind is refused for such a header in an HTTP client config's
    `http_headers`, and a VMAlertmanagerConfig for a literal `webhook_url` of a Discord or
    Microsoft Teams receiver (the URL is the credential; use `webhook_url_secret`) and for a URL
    with a password anywhere in a child route or in a Jira receiver's `custom_fields`.
  - A refusal never writes a header name, a Jira custom field name or a map key that is not made
    of ASCII letters, digits, `.`, `-` and `_`: a placeholder stands for it
    (go-kure/launcher#1982). A readable key that holds a dot is quoted in brackets in
    `http_headers` and `custom_fields` (`custom_fields["a.b"]`), and the labels that write a key
    in brackets, such as `nodeSelector`, keep it as `[a.b]`.
  - A VMAlertmanagerConfig starts no pod: no replica, resource, image or storage rule applies.
    The CRD requires a Webex receiver's `room_id` and a time interval's `name`; both are
    refused when left out.
  - Limits: a webhook URL of another receiver whose path holds a token is not recognised. For
    every VictoriaMetrics kind, a credential in a flag map or in OAuth2 `endpoint_params` under a
    readable name the list above does not hold passes, unless the value is a URL with a password,
    which the URL check refuses; so does an environment value that holds a credential
    and is no URL with a password (a bare token), and a variable's name is not read, including the
    flag names `-envflag.enable` reads from the environment.

- **vm-auth** and **vm-cluster** (go-kure/launcher#1820, `vmauth.go`, `vmcluster.go`) are the
  kind-named projections of a VMAuth and a VMCluster. What differs from `vm-single`:
  - A VMAuth starts a config reloader only where the operator writes its configuration (none
    of `configSecret`, `externalConfig.secretRef` and `externalConfig.localPath` set).
    `hpa` bounds are held to the replica maximum. Under a policy that forbids explicit secrets,
    a URL with a password is also refused in a `url_prefix` (a backend URL) and anywhere in
    `httpRoute.extraRules`, as is a value given there to an `Authorization` or
    `Proxy-Authorization` header. The header rule reads `headers`, `response_headers` and
    `src_headers`; a VMAuth header element is one header, read up to its first colon as vmauth
    reads it (`^^` is part of the value there, so `X-Note: ^^Authorization:` names only
    `X-Note`), and one written with no value (`Authorization:`) removes the header and passes.
    `access_log.headers` names headers to log and is not read as one. In `httpRoute.extraRules`
    every `name` of `Authorization` or `Proxy-Authorization` with a `value` is refused, wherever
    it sits and whatever the type of the match that holds it, a `RegularExpression` match
    included, and the keys `name` and `value` are read in any case, as the operator may decode the
    rule without regard to it. A query
    argument a request must match (`src_query_args`, `name=value`) and one vmauth adds
    (`query_args`, a `name` with `values`) is refused where its name is one the flag rule of
    `vm-single` names, or one that rule cannot read (`api%5Fkey`), and it has a value
    (go-kure/launcher#1877): `authKey=<value>` and `api_key=<value>` are refused, `db=prod`
    passes, and the refusal names the argument, or says its name could not be read, never its
    value. Limits: a credential under another readable argument name passes, unless the value is a
    URL with a password, which the URL check refuses, and so does a credential in a query parameter
    of another name in `httpRoute.extraRules`. A regular-expression match on `Authorization` or
    `Proxy-Authorization` is refused even when it holds no credential (for example
    `^Bearer .+`), because launcher cannot tell a pattern from a written token.
  - A VMCluster is held section by section: `vmstorage`, `vmselect`, `vminsert`, and
    `requestsLoadBalancer.spec` where `enabled` is true (a disabled one is held only to the
    explicit-secret rules). Each has its own replica count (one pod where unset), `hpa`
    bounds, host network, `vpa`, default resources (`<section>.resources`, its own
    `useDefaultResources`, and `vmstorage.vmBackup.resources`, held as `vm-single`'s are) and
    images; under a registry allowlist every present section
    must name an image repository. An image with no tag takes the section's
    `componentVersion`, else `clusterVersion`; the load balancer only its own.
  - `vmselect.claimTemplates` is refused under every policy: the operator's CRD keeps nothing
    of a claim set there, so the API server drops it.
  - Neither kind makes the operator create a Role or ClusterRole. The Ingress and HTTPRoute it
    creates for a VMAuth are not seen by object kind rules.

- **vl-single**, **vl-agent**, **vt-single** and **vt-agent** (go-kure/launcher#1820,
  `vlsingle.go`, `vlagent.go`, `vtsingle.go`, `vtagent.go`) are the kind-named projections of the
  operator's `v1` instance kinds, built as `vm-single` is, with the same walk. What differs:
  - None starts a config reloader, and only a `vl-agent` makes the operator create a
    cluster-scoped object or a mount of a node directory, both for its log collector.
  - With `k8sCollector.enabled` the operator runs a DaemonSet, which ignores `replicaCount`.
    Under a policy that forbids host path volumes the collector is refused where `logsPath` is
    unset or `/var/log/containers` (the operator mounts the node's `/var/log` and `/var/lib`),
    and where `tmpDataPath` is unset (it mounts a node directory for the buffer).
  - With the collector enabled and `serviceAccountName` unset the operator creates a ClusterRole
    and a ClusterRoleBinding: a policy that allows no cluster-scoped object refuses that.
  - A syslog or OTLP listener opens a port on the pod and its Service, none on the node.

- **vl-cluster** and **vt-cluster** (go-kure/launcher#1820, `vlcluster.go`, `vtcluster.go`) are
  the kind-named projections of a VLCluster and a VTCluster. Each is held section by section as a
  `vm-cluster` is: `vlstorage`, `vlselect` and `vlinsert`, or `storage`, `select` and `insert`,
  and `requestsLoadBalancer.spec` where `enabled` is true (a disabled one is held only to the
  explicit-secret rules). An image with no tag takes the section's `componentVersion`, else
  `clusterVersion`; the load balancer only its own. Neither makes the operator create a Role or
  ClusterRole, or mount a directory of the node.

- **vm-anomaly** and **vm-estimator** (go-kure/launcher#1820, `vmanomaly.go`, `vmestimator.go`)
  are the kind-named projections of the `v1` VMAnomaly and VMEstimator. Neither makes the
  operator create a Role or ClusterRole, or mount a directory of the node.
  - `vm-anomaly` is held as a `vl-single` is, with its claims (`storage`, `claimTemplates`). The
    operator runs one StatefulSet per shard (`shardCount`), so `replicaCount` is held for each
    shard and no total is held; an unset one runs one pod. Where `useDefaultResources` is not
    `false`, a `resources` block that names neither a request nor a limit of cpu (memory) is
    refused under a cpu (memory) maximum, since the operator then fills its own default. It
    starts no config reloader. Its image takes
    `componentVersion` as its tag, with the enterprise suffix where a licence is given.
    `configRawYaml` is refused where the policy forbids explicit secrets: a whole configuration
    can carry the reader's and writer's credentials; `configSecret` names a Secret instead. A
    URL with a password in `reader.datasourceURL`, `writer.datasourceURL` or
    `monitoring.push.url` is refused the same way. Launcher checks neither the licence nor a
    configuration. The operator refuses the object without a licence (operator v0.76.0
    `VMAnomaly.Validate`), but not without a configuration: that fails later, in the
    reconciliation (`configRawYaml` or `configSecret` is required there), so admission does not
    catch it.
  - `vm-estimator` is held as a `vm-cluster` is, section by section: `storage` and `select`.
    The operator creates `storage` where it is left out (operator v0.76.0 build/defaults.go
    `addVMEstimatorDefaults`), so `storage` is held whether written or not: under a registry
    allowlist an estimator that leaves it out, or leaves out its `image.repository`, is refused,
    since the operator then chooses the image. The storage pods always run a config reloader,
    whose image (`storage.configReloaderImage`, else `storage.configReloaderImageTag`) is held
    to the allowlist the same way, and whose `configReloaderResources` is held to the default
    resources rule of `storage.useDefaultResources` as `vm-single`'s reloader is. Each section
    is held to that rule and to the replica maximum (one pod where `replicaCount` is unset). Both sections take the spec's `componentVersion` as the tag
    of an image with none. That `streams` or `streamsConfigMap` is set, not both, is left to the
    operator.

- **vm-distributed** and **vl-distributed** (go-kure/launcher#1820, `vmdistributed.go`,
  `vldistributed.go`, `vm_distributed_build.go`, `vm_distributed_merge.go`) are the kind-named projections of the
  `v1alpha1` VMDistributed and VLDistributed. For each zone the operator builds one database
  and one agent from `zoneCommon` with the zone's own settings merged over it. The merge is of
  JSON: the zone's settings are written as JSON first, a key absent from it keeps the `zoneCommon`
  value, and a key it holds replaces the value, an object being merged key by key. A field is
  absent when it is unset or empty and its type has `omitempty` (as `matchExpressions` does). A
  list is then read element by element: element `i` of a zone's list keeps each key it leaves out
  from element `i` of the `zoneCommon` list, and the `zoneCommon` elements past the end of a
  non-empty zone list are dropped. `%ZONE%` in `zoneCommon` is replaced
  by the zone's name in its JSON text, unescaped (operator v0.76.0 `internal/podutil` `MergeSpecs`,
  `build.MergeDeep`). Every zone's agent also gets the merged `remoteWrite` of every zone. The
  environment policy holds both what is written and what the operator builds. It reads the built
  objects from one function (`buildVMDistributed`, `buildVLDistributed`), which follows the
  operator's order: the top-level `license` copied into the VMAuth, the agent and the database of
  `zoneCommon` that name none (`build/defaults.go`), then `%ZONE%` rendered into `zoneCommon`'s text
  and each zone merged over it (the merged JSON is decoded into the struct the text was rendered
  into, so a list element a zone writes keeps the keys it leaves out), then, for a read-only or
  maintenance zone of a cluster backend, the insert replicas set to zero (`zone.go`). Every check
  but the walk of the written spec reads that output:
  - Each part as written is held by the walk of `vm_common.go`, at the path it is written:
    a credential in `zoneCommon`, in a zone, in `remoteWrite` (`headers`, `proxyURL`, `oauth2`,
    `aws`), in a licence key, in a container's environment or in the VMAuth, under a policy
    that forbids explicit secrets. A part of the backend not in use is read for credentials too.
  - Each zone's merged settings are held as the standalone kinds hold theirs: the cluster
    sections as `vm-cluster` is, a single-node database as `vm-single` is, the agent's replica
    count (one where unset), autoscaler, host network, images and default resources. What the
    document leaves unset is refused under a maximum or an allowlist as for those kinds, so a
    value that neither `zoneCommon` nor the zone sets is refused where the operator would choose
    it. A value that every zone replaces is never built and is not held. The insert replicas of a
    read-only or maintenance zone are zero, so what is written there is not held to the replica
    maximum. The images are read the same way: a tag a zone overrides alone makes an image no
    written part shows, and the policy's image level holds it (a tag, never `latest`, at the
    default level `tagged`; `any` accepts both).
  - **A limit of both kinds: zone names and `%ZONE%`.** The operator writes a zone's name unescaped
    into the JSON text of `zoneCommon`, so a name holding a quote, a brace or a comma could close a
    string and add a key to any part of that zone's settings, and a `%ZONE%` in the name of a key
    would make a key that differs for each zone. The checks of keys (the reserved metadata keys, the
    component label, the names of flags and of query arguments that name a credential) read the
    written text and could not see either. So a zone name must be a DNS-1123 subdomain (the
    operator needs one for the objects it names after the zone) and `%ZONE%` is refused in the name
    of a key anywhere in `zoneCommon`; rendering then makes no key, the key set the checks read is
    the key set the operator builds, and a `%ZONE%` in a value changes that value alone.
  - An unset `backendType` builds clusters (operator v0.76.0 `vmdistributed/zone.go`), so the
    single-node settings are held under `backendType: VMSingle` only. A zone with no settings
    still builds a database and an agent with the operator's defaults, and is held for them.
  - The VMAuth (`vmauth.spec`) is held as a `vm-auth` is, with the licence the operator gives it.
    Where `vmauth.enabled` is `false` or the document has no `zones` the operator builds none, and
    its pods, resources, replicas and images are held to nothing, only its credentials to the
    explicit-secret rule (an unset `enabled` is enabled).
  - A `vm-distributed` for which the operator creates a ClusterRole is refused where cluster-scoped
    objects are forbidden: a zone's agent with no service account where a remote write names a
    Secret, or a zone's single-node database that scrapes with none. `vl-distributed` creates none.
  - **A limit of `vm-distributed`.** The operator forces each agent's `ingestOnlyMode` and starts
    a config reloader beside it all the same where a remote write names a Secret
    (`factory/vmagent/vmagent.go:735`, `HasConfigReloader`). A zone's agent spec has no field for
    the reloader's image or resources, so the operator chooses both. Under a registry allowlist,
    or under a cpu or memory maximum while the agent's `useDefaultResources` is not `false`,
    such a document is refused, and the refusal says so. A `vl-distributed` has no reloader.
  - **Selectors are read on what each zone builds** (go-kure/launcher#1904). The CRD leaves the
    settings of a zone's database and agent open, and a `matchExpressions` entry in them must name
    a `key` and an `operator`. That is asked of the zone's merged settings, so an entry `zoneCommon`
    leaves without an `operator` is fine where every zone's list gives that position an
    `operator` of its own or is non-empty and ends before it (a list merges element by element, and
    an empty `matchExpressions` is left out of the merge), and a refusal names the zone that
    builds it (`zones[1].vmcluster.spec: …`).
    A selector in the part of the backend not in use, or in `zoneCommon` of a document with no
    zones, builds nothing and is not asked for. The VMAuth's own selectors are still read as written.
  - **A limit of both kinds: a `%ZONE%` in the value of the component-label key.** The
    component-label check reads the object as the kind emits it, with the `%ZONE%` still in it, and
    refuses a value that is not the component's. So a component-label key valued `%ZONE%` under `podMetadata.labels` in `zoneCommon`
    is refused, though it renders to the component's name
    for a zone named like the component. A `%ZONE%` in any other label passes. A fix would need the
    metadata check to read a rendered view of the object, which is a change of `pkg/oam` and not of
    these kinds, so this stays a limit.
  - Not held: `paused`, `retain` and the ready and update timeouts, which size no resource, and
    `trafficMode` except for the insert replicas above; the operator's own validation of the
    object; the `VM_CONTAINERREGISTRY` prefix of an image; and the cluster-wide permission
    answer, which over-approximates.

## StatefulSet-level and claim-template properties

The `statefulset` kind is a raw kind (go-kure/launcher#1629): its properties are the
`appsv1.StatefulSetSpec` fields (`replicas`, `selector`, `template`, `serviceName`,
`volumeClaimTemplates`, `podManagementPolicy`, `updateStrategy`, `minReadySeconds`,
`revisionHistoryLimit`, `persistentVolumeClaimRetentionPolicy`, `ordinals`), strictly decoded,
and each `volumeClaimTemplates` entry is a raw PersistentVolumeClaim. Launcher fills no
default value, so an unauthored StatefulSet leaves `podManagementPolicy` and the
`updateStrategy` type to the apiserver (an empty `updateStrategy: {}` can still appear in the
emitted manifest, because the upstream type does not omit it). The `updateStrategy` type is
`RollingUpdate`, `OnDelete` or `Recreate`; `Recreate` is alpha and needs the cluster's
`StatefulSetRecreateStrategy` feature gate. The reshaped claim entry (`mountPath`, `size`, `storageClass`,
`accessModes`, `devicePath`) is gone; the mount is a `volumeMounts` entry of a container, and
the default StorageClass class fills only a claim template that authors no
`spec.storageClassName`. Until go-kure/launcher#361 kure's `CreateStatefulSet` wrote
`podManagementPolicy: OrderedReady` into the object itself; the line left the emitted
manifest then, and the effective policy is unchanged, since `OrderedReady` is the API
default.

Full text: [Common config](/site/content/api-reference/oam-components/common-config.md#statefulset-level-and-claim-template-properties).

## Upstream fields a hand-parsed kind does not read

See [Upstream fields a hand-parsed kind does not read](/site/content/api-reference/oam-components/upstream-fields-not-read.md#upstream-fields-a-hand-parsed-kind-does-not-read).

### The two paths

See [Upstream fields a hand-parsed kind does not read](/site/content/api-reference/oam-components/upstream-fields-not-read.md#the-two-paths).

### Below the top level

See [Upstream fields a hand-parsed kind does not read](/site/content/api-reference/oam-components/upstream-fields-not-read.md#below-the-top-level).

### Refused, with the reason

See [Upstream fields a hand-parsed kind does not read](/site/content/api-reference/oam-components/upstream-fields-not-read.md#refused-with-the-reason).

### Read in another shape

See [Upstream fields a hand-parsed kind does not read](/site/content/api-reference/oam-components/upstream-fields-not-read.md#read-in-another-shape).

### One level down

See [Upstream fields a hand-parsed kind does not read](/site/content/api-reference/oam-components/upstream-fields-not-read.md#one-level-down).

### Outside the properties

See [Upstream fields a hand-parsed kind does not read](/site/content/api-reference/oam-components/upstream-fields-not-read.md#outside-the-properties).

### An explicit null on a refused key

See [Upstream fields a hand-parsed kind does not read](/site/content/api-reference/oam-components/upstream-fields-not-read.md#an-explicit-null-on-a-refused-key).

### What holds this

See [Upstream fields a hand-parsed kind does not read](/site/content/api-reference/oam-components/upstream-fields-not-read.md#what-holds-this).

## Extending

See [Extending](/site/content/api-reference/oam-components/extending.md#extending).

## The null contract

Every table above answers "what does an explicit `null` mean here?" one field at a
time. This is the rule they are all instances of:

> A value that serializes to JSON null is absent, at every depth, on every path; a
> null is never a member of any `Items` type, so a null array element is a type
> error; reservation is about the KEY being written.

It is written down because "null" has several readers — the emission validator's
requiredness check and its optional-key strip, its array-element guard,
`enforcePlatformReserved`, this package's parsers, and the Kubernetes API itself —
and each was aligned separately, so each round of review found the reader the last
round had not touched.

Full text: [The null contract and two spellings of one field](/site/content/api-reference/oam-components/null-and-spellings.md#the-null-contract).

## Two spellings of one field

See [The null contract and two spellings of one field](/site/content/api-reference/oam-components/null-and-spellings.md#two-spellings-of-one-field).

## Conventions

See [Conventions](/site/content/api-reference/oam-components/conventions.md#conventions).

A kind component declares every property whose type is a fixed set as `enum`, from the sets
in `fixed_sets.go`, and the fixed-set fields one level inside an object it leaves open, from
`nested_sets.go`.

A property a handler or a rule computes when it is left out (a name built from the component
name, the `selector` of the workload kinds, `targetPort` of a `service` port) carries
`derived` in the published schema, with the rule in a sentence, and `derivedKind` (`name` for the
name of an object it creates, else `value`) (go-kure/launcher#1956, see
[Derived properties](/site/content/api-reference/oam/schemas-and-contract.md#derived-properties)).
A constant is a `Default`, not a mark. A new derivation takes its mark and its row in
`TestDerived_Rows` (`pkg/oam/builtin/registry`) in the same change.

A kind that emits a custom resource declares the API group it needs the platform to serve, as
its `ContractMetadata.PlatformNeeds`, whether or not any platform provides it
(go-kure/launcher#2035). The one list is `kindsByNeededGroup` in `contract.go`; a lowering rule
declares the groups of the kinds it lowers into (`postgresql` its two, `tls-certificate`
`cert-manager.io`). A kind of a base group declares none: core Kubernetes, and Flux, through
which a launcher package is delivered (the source, helm, kustomize, notification and image
toolkit groups, `source.extensions.fluxcd.io` and `fluxcd.controlplane.io`). A kind whose
emitted object depends on its input (`helmtemplate`, `manifests`, `crd`, `passthrough`)
declares none. A new kind of a custom group takes its row in that list in the same change:
`pkg/kurel/platform_needs_test.go` renders every kind and fails on a custom group a kind
emits and does not declare, and on one it declares and does not emit. The traits that emit a
custom resource declare their group the same way, from the six exported constants of
`contract.go` (`CertManagerGroup`, `CiliumGroup`, `ExternalSecretsGroup`, `GatewayAPIGroup`,
`VictoriaMetricsGroup`, `VolsyncGroup`), so a kind and a trait of one group name one constant
(go-kure/launcher#2036; `pkg/oam/builtin/traits/README.md`, "The API group a trait declares").

### The selector labels

A workload handler builds its pod template and its selectors from
`Component.PartSelectorLabels()` (application, component and part). The transform sets a
`service`'s default selector (`oam.DefaultSelectorSetter`), and the endpoints it declares keep
`Component.SelectorLabels()`, the two that name the whole component. See
[Conventions](/site/content/api-reference/oam-components/conventions.md#the-selector-labels).

### The app label

Launcher writes none. The section on the selector labels, above, leads to what it writes instead.

### The object name (`objectName`)

See [Conventions](/site/content/api-reference/oam-components/conventions.md#the-object-name-objectname).

### The object's labels and annotations (`labels`, `annotations`)

See [Conventions](/site/content/api-reference/oam-components/conventions.md#the-objects-labels-and-annotations-labels-annotations).

### The pod template's labels and annotations (`podMetadata`)

See [Conventions](/site/content/api-reference/oam-components/conventions.md#the-pod-templates-labels-and-annotations-podmetadata).

A Go caller writes it with `PodMetadata.ApplyTo(obj, template)`, where `obj` is the object that
holds the template. The call's own refusal is plain; it keeps `obj` for the typed refusal a
transformed document's application can give (see `MergeAuthoredMetadata` in the `oam` package
README; go-kure/launcher#2134).

### A label selector's match expressions

See [Conventions](/site/content/api-reference/oam-components/conventions.md#a-label-selectors-match-expressions).

### Required fields a kind writes unauthored and does not refuse

See [Conventions](/site/content/api-reference/oam-components/conventions.md#required-fields-a-kind-writes-unauthored-and-does-not-refuse).

### Required fields the published schema carries

See [Conventions](/site/content/api-reference/oam-components/conventions.md#required-fields-the-published-schema-carries).

### Every spec field is this package's to write

See [Conventions](/site/content/api-reference/oam-components/conventions.md#every-spec-field-is-this-packages-to-write).

The package comment in `doc.go` gives the one-paragraph summary this page opens with.
