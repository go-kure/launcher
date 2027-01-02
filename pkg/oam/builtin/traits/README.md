# OAM Built-in Trait Handlers

[![Go Reference](https://pkg.go.dev/badge/github.com/go-kure/launcher/pkg/oam/builtin/traits.svg)](https://pkg.go.dev/github.com/go-kure/launcher/pkg/oam/builtin/traits)

Package `traits` implements `oam.TraitHandler` for most built-in trait types, plus one
`oam.TraitLoweringRule` (`expose`, see below). A trait decorates or augments a
component — adding networking, security, storage, scaling, or operational behavior.
Handlers are listed by `TraitHandlers()` in `pkg/oam/builtin/registry` and registered
with the transformer (in `pkg/cmd/kurel`, as by any consumer) via
`RegisterBuiltinTrait(type, handler)`; each implements `CanHandle` + `Apply`. `expose`
is registered separately, via `RegisterBuiltinTraitLowering` (`TraitLoweringRules()`
in `pkg/oam/builtin/registry`) — it lowers into a terminal `ingress` or `httproute` trait rather
than building a resource itself, so it is never also present in the dispatchable
trait-handler map (a lowerable type and a dispatchable handler type are mutually
exclusive by construction; see the [OAM model](https://pkg.go.dev/github.com/go-kure/launcher/pkg/oam)'s
Lowering section for the general mechanism). Some traits draw platform choices from
the `ClusterProfile`: `expose`, `certificate`, `pvc`, `external-secret` and `secret` from its
`classes` (so do `ingress`, `httproute` and `volsync`) —
this applies to both dispatchable handlers and lowering rules.
Every built-in trait handler also implements `oam.PropertySchemaProvider`
(`PropertySchema()`), declaring a constrained schema for its user-facing properties so
the downstream runtime can validate them before invocation. This includes the platform-reserved keys a
handler reads (e.g. `networkPolicy`, `platformClass`,
the `ingress` trait's `platformAnnotations`). Some deeply nested or K8s-adjacent shapes are kept shallow/open
(`additionalProperties`) rather than modeled field-by-field, but strictness-sensitive traits are
**closed**: the `rbac` rule object
enumerates its fields and sets `additionalProperties: false` (unknown keys rejected), matching the
downstream single-owner adoption of these builtins. `prune-protection` and
`force-replace` accept no properties of their own and so declare an empty schema; any
authored key is a build error. `topology-spread` declares `workload` alone (go-kure/launcher#2023). Every property (including nested object fields and
array item schemas at every depth) carries a `Description`, surfaced in the downstream runtime's generated Handler
API Reference.

Every built-in trait handler, and the `expose` rule, implements `oam.ContractDescriber`
(go-kure/launcher#789): family is the Trait Kind, version is `builtin.ContractVersion`
(`v1alpha1`). The
`expose` rule also implements `oam.LoweringTargetDeclarer`: it lowers into the `ingress` and
`httproute` traits, so `Transformer.Seal`, which every transform runs first, refuses a
registry that holds `ExposeRule` without both, with `registry incomplete: lowering rule
trait/expose@v1alpha1 lowers into Trait Kind "httproute", which is not registered`.
**Breaking library change**: a consumer that registered `ExposeRule` with one of the two
handlers only now fails at the first transform.

The `expose` rule also implements `oam.LoweringKeyDeclarer`: it publishes where the value of
each of its properties lands on the trait it emits, read through
`Transformer.TraitLoweringKeys()`
([Lowering keys](/site/content/api-reference/oam/schemas-and-contract.md#lowering-keys)).

Fields the platform fills are **not** marked `Required` in a handler's schema, because
the OAM author need not write them — e.g. `volsync`'s `volumeSnapshotClassName`, which takes
the profile's default class. Marking such a field user-required would make a consumer's schema
preflight reject every valid use of the trait.

## Trait catalog

### Networking
| `type` | Produces | Key properties |
|--------|----------|----------------|
| `ingress` | Ingress | `rules[]` (`host`, `paths[]`), `class` (see [The ingress and httproute traits take a class](#the-ingress-and-httproute-traits-take-a-class)), `tls[]`, `annotations`; `platformAnnotations`, `managedTLS` and `platformClass` are platform-reserved (see below). A rule or path is [read whole or refused](#a-routing-rule-is-read-whole-or-refused). A path's `pathType` is `Prefix` (the default where it is left out or holds a null), `Exact` or `ImplementationSpecific`; another word is refused. **Pre-GA tightening** (go-kure/launcher#1598): the handler used to read a `pathType` that is not a string (a number, a list, a map, a bool) as left out, and now refuses it, with the path and the accepted words. A backend Service the component renders only in another namespace is refused ([what these traits reach](#what-networkpolicy-rbac-ingress-and-httproute-reach)) |
| `httproute` | Gateway API HTTPRoute | `rules[]` (`name`/`matches`/`backendRefs`/`filters`/`timeouts`/`retry`; a rule is [read whole or refused](#a-routing-rule-is-read-whole-or-refused)), `hostnames[]`, `annotations`, `class` (see [The ingress and httproute traits take a class](#the-ingress-and-httproute-traits-take-a-class)); `parentRefs[]` optional — built from the Gateway class when omitted. A match's `path.type` is `PathPrefix` (the default where it is left out), `Exact` or `RegularExpression`, and a header's `type` is `Exact` (the default) or `RegularExpression`. **Pre-GA tightening** (go-kure/launcher#1592, go-kure/launcher#1598): any other word, the empty string included, and a value that is not a string (a number, a list, a map, a bool) used to build with the default type and are now refused, with the path and the accepted words. A `type` that is left out or holds a null keeps the default. A backend Service the component renders only in another namespace is refused ([what these traits reach](#what-networkpolicy-rbac-ingress-and-httproute-reach)) |
| `expose` | Ingress **or** HTTPRoute | `class` (`public` or `internal`), `classType` (`ingress` or `gateway`), `rules[]`, `hostnames[]`, `httpsRedirect`, `allowedGroups`, `secretName`, `certificateSecret`; see [The expose trait](#the-expose-trait) |
| `networkpolicy` | NetworkPolicy | `ingress[]`/`egress[]` (`from`/`to`, `ports`), `name` (optional; the policy's name, default `<component>-allow`). A rendered workload in another namespace is refused ([what these traits reach](#what-networkpolicy-rbac-ingress-and-httproute-reach)) |
| `cilium-networkpolicy` | CiliumNetworkPolicy | `name`, `endpointSelector` (required), `ingress`/`egress` (raw Cilium rules, at least one rule between them — decoded strictly, and a field the CRD requires must be authored where its parent is, see below) |

### Security
| `type` | Produces | Key properties |
|--------|----------|----------------|
| `certificate` | cert-manager Certificate | `name`, `dnsNames[]` (host names: an IP address, a URL, a path, a name written twice and a `*` outside the whole first label are refused; upper case and `_` pass, which a private CA signs and a public issuer lowercases and refuses), `class` (`public` or `internal`: an alias the Cluster Profile's classes resolve to a ClusterIssuer; see [The certificate trait's issuer](#the-certificate-traits-issuer)), `duration`, `renewBefore`, `privateKey` (`algorithm`/`size`/`encoding`/`rotationPolicy`; `algorithm` RSA, ECDSA, Ed25519 or MLDSA, the last with `size` 44, 65 or 87 and only on a cert-manager with the `MLDSAPrivateKeys` feature gate, which the build cannot see) |
| `rbac` | Role/RoleBinding (+ClusterRole/Binding) | `rules[]` (`apiGroups`/`resources`/`verbs`), `clusterWide`, `name` (optional), `serviceAccountName` (optional). The binding subject is the account the component's pods run as, via `oam.ServiceAccountNamer`: an authored `serviceAccountName` (for the raw `deployment`, `statefulset` and `daemonset`, the `template.spec.serviceAccountName`), or a `webservice`/`worker`'s generated account. A pod kind (`deployment`, `statefulset`, `daemonset`, `job`, `cronjob`) without `serviceAccountName` generates no account (go-kure/launcher#702), so `rbac` on it is refused (`rbac: component "x" runs as no ServiceAccount of its own; set serviceAccountName to the existing ServiceAccount the rules are granted to`) rather than bound to an account that does not exist. A component that runs no pods keeps the component name as the subject, except a `serviceaccount` component given an `objectName`: the subject is the account under that name. `serviceAccountName` on the trait grants the rules to an existing ServiceAccount of the application's namespace; it is refused on a component that runs pods or names its account, which states it itself. On a `manifests` or `helmtemplate` component the account is read from the rendered pods: every workload must be in the application's namespace, and the pods must run as one account that at least one of them names (a pod that names none runs as `default`). Otherwise write `serviceAccountName` on the trait, which is refused only where the pods that run as that account are all in another namespace (go-kure/launcher#2125; [what these traits reach](#what-networkpolicy-rbac-ingress-and-httproute-reach)). The objects are named after the component unless `name` is authored: the one `name` names the Role, the RoleBinding and, with `clusterWide`, the ClusterRole and the ClusterRoleBinding, and is the `roleRef.name` of both bindings (go-kure/launcher#787; see Conventions). It names neither the subject nor the selector labels, which stay the component's. The `role`, `rolebinding`, `clusterrole` and `clusterrolebinding` kind components (go-kure/launcher#790; `../components/README.md`) are for the grants this trait does not write: a role several bindings share, a binding to a role that already exists, a grant to a user or a group, an aggregated ClusterRole; a kind component's object and this trait's of one kind and name are refused as a name collision. |
| `external-secret` | ESO ExternalSecret (+ optional envFrom / volume mount) | `secretName`, `data[]`/`dataFrom[]`, `refreshInterval`, `envFrom`, `mountPath`, `store` (a ClusterSecretStore class of the profile, else the default one), `workload` and `container`: where `envFrom` and `mountPath` write, see [Target fields](#target-fields-workload-and-container); with neither of the two they are refused, and the ExternalSecret itself is never targeted. With either of the two, a named workload in a namespace other than the Secret's is refused, under every `creationPolicy`: a pod reads a Secret of its own namespace only. For a Secret of the workload's namespace that you name yourself, use the `env-from` or `volume` trait |
| `secret` | ESO ExternalSecret (with a secret store) + env and file delivery | Which secret the component reads, and how (go-kure/launcher#2078). `name`, `keys[]` (`key`, `env` or `file`, `required`), `description`, `optional`, `store`, `secretName`, `remoteKey`, `properties`, `workload`, `container`. It holds no value. See [The secret trait](#the-secret-trait). |
| `security-context` | (modifies PodSpec) | `psaLevel` (`restricted`\|`baseline`\|`privileged`), optional: `runAsNonRoot`, `allowPrivilegeEscalation`, `readOnlyRootFilesystem`, `runAsUser`, `runAsGroup`, `fsGroup`, and `workload`, which chooses the pod (every container and init container of it); there is no `container`, see [Target fields](#target-fields-workload-and-container). Under `restricted`, `allowPrivilegeEscalation: true` is refused when the trait is applied, and `runAsNonRoot: false` is refused when the build generates the workload (the error names it) unless the pod sets `hostUsers: false` (go-kure/launcher#1201); `readOnlyRootFilesystem: false` is accepted and replaces the read-only default, since the restricted Pod Security Standards profile does not constrain it (go-kure/launcher#998). **Merges into the security contexts the workload already carries** (go-kure/launcher#1171; precedence and the checks in `../components/README.md`, under `securityContext`): a property that differs from an authored value, or from a container's `runAsUser`/`runAsGroup`, fails the build; every field without a property is kept; the result is checked against `psaLevel` at `baseline` and `restricted` (privileged mode, capabilities beyond the level's list, `hostProcess`, `procMount`, `Unconfined` seccomp/AppArmor, SELinux options, unsafe sysctls, and at `restricted` privilege escalation, non-root, `ALL` dropped, seccomp), covering init containers and sidecars and any `manifests`/`helmtemplate` workload; at every level it also refuses `allowPrivilegeEscalation: false` with `privileged: true` or `CAP_SYS_ADMIN`, and `runAsNonRoot: true` with an effective `runAsUser` of 0, which Kubernetes or the kubelet would refuse. **A pod with `hostUsers: false`** (a user namespace) is checked as Pod Security Admission checks it from policy 1.35: `procMount` is allowed at `baseline` only (it stays refused at `restricted`), and at `restricted` `runAsUser: 0` and a non-root requirement (`runAsNonRoot` unset or `false`, pod or container) are allowed; nothing else is relaxed. A namespace pinned to an older policy version still refuses such a pod at deploy time. The `runAsNonRoot: false` trait property follows the same rule: accepted at `restricted` on a pod with `hostUsers: false`, refused on any other. **Pre-GA output change**: the trait used to replace an authored context. An explicit `runAsNonRoot` is now written at every level. Applies to the pod spec of a Deployment, StatefulSet, DaemonSet, ReplicaSet, ReplicationController, Job, CronJob, or a `pod` component's Pod. On a component that generates none of these, `psaLevel` alone is accepted as a declaration and any other property is refused (see [Pod-spec traits on a component without a workload](#pod-spec-traits-on-a-component-without-a-workload)). On a pod whose component set `os.name: windows` only the Windows-legal subset is written and the `psaLevel` check skips only the three restricted controls admission exempts a Windows pod from (see below). |

#### The certificate trait's issuer

The trait names no issuer. The Certificate's `issuerRef` is the `ClusterIssuer` the Cluster
Profile's [classes](/site/content/api-reference/oam/transform-and-lowering.md) resolve `class` to
(go-kure/launcher#2074):

- `class: public` needs a `cert-manager.io/v1/ClusterIssuer` class that serves `public`. The default
  does not stand in.
- `class: internal` takes the class that serves `internal`, else the default ClusterIssuer class,
  with a warning.
- Without `class`, or with a `null`, the trait takes the default ClusterIssuer class.
- Where that leaves no issuer, the build fails.

A refusal of `certificate`, `external-secret`, `expose` or `secret` for a class the profile does not
give is an [`*oam.MissingClassError`](/site/content/api-reference/oam/policy-and-capability.md#classes-of-the-cluster-profile)
(go-kure/launcher#2139). Where `expose` refuses a host, a missing class or no default, and where
`secret` finds no store, the refusal also carries the repair, for a printer (`errors.HelpOf` of
`pkg/errors`); its text does not change. A refused host comes with the hosts that can be used: those
that both the class's `hostnames` and the issuer's `zones` take.

`issuerRef` and `scope` are refused. For a namespaced `Issuer`, or an issuer named by its real name, write a `certificate`
component.

The Certificate and the Secret cert-manager writes are both named `<component>-<name>`, from
the required `name`, and the Secret is claimed under kind `Secret` with no `Naming` role: a
required name leaves no default for a hook to replace, and what refers to the Secret (a secret
volume, an `ingress` trait's `tls[]` entry) is authored apart and would not follow a rename. A
second owner of that Secret in the document (another `certificate`, or the Secret an
`external-secret` produces) is refused with both named.

### A routing rule is read whole or refused

A part of a rule that is not read makes the route match more than was written, so since
go-kure/launcher#2146 `httproute` (and `expose` on a Gateway) checks each `rules[]` entry
against the Gateway API `HTTPRouteRule` type. A misspelled key of a rule is named before the
rule is read, and a `port` that is no port number is refused. Also refused, with
the path:

- a key the type does not have, a capitalised one (`Matches`) included and whatever it
  holds, and a value of another type
  (`rules[0].matches[0].path.value: expected string, got number`);
- `sessionPersistence` and a backend's `filters`, which the trait does not render;
- a `group` other than `""`, a `kind` other than `Service` and a `namespace` other than
  the application's on a backend, mirror or external-auth reference;
- a filter block that is not the one of the filter's `type`, and the path value of the
  other path modifier `type`.

A match's `method` and `queryParams`, a rule's `name` and `retry`, a backend's `weight`
(`0` takes the backend out of the traffic) and a timeout of `0s` (which disables it) are
rendered; they used to be dropped. `backendSelector` stays launcher's own backend key.

`ingress` checks each `rules[]` and `paths[]` entry the same way, and `parentRefs[]`
takes `name` and `namespace` only. `hostnames` or `parentRefs` that are not a list are
refused.

A host name is held to what Kubernetes takes (go-kure/launcher#2131), on `expose`, `ingress` and
`httproute`. A rule host, a `tls[].hosts` or `managedTLS.hosts` entry and a `hostnames` entry is a
lower-case DNS-1123 subdomain, or one behind `*.`; `requestRedirect.hostname` and
`urlRewrite.hostname` take no `*.`. A dotted IPv4 address passes in `tls[].hosts` and
`managedTLS.hosts`, where Kubernetes takes it, and is refused everywhere else; an IPv6 address is no
name and is refused everywhere. The refusal names the field, the entry (a list is counted from 0)
and what is wrong, and does not print the name, as for certificate names. A `redirectTo` that does
not start with `/` and is no full host name is not printed either. **Pre-GA tightening:**
such a name used to be written as it was. The platform file holds a class's `hostnames` and `zones`
to the same rule when it is read.

`expose` with neither `hostnames` nor `rules` is refused as `expose needs "hostnames" or "rules"`.

On `expose`, a key of the rule itself that the class's type does not take is refused by the
expose rule ([The expose trait](#the-expose-trait)). The rest of a rule on a Gateway is read by
`httproute`, the one `expose` emits, from what is written under `expose`.

A Go caller passes `rules` as a decoded document holds them: `nil`, `bool`, `string`, a
built-in int, uint or float, `[]any` and `map[string]any`. Inside `rules`, a typed slice or
map, a named string or number, a struct, a non-nil pointer, `[]byte` and `json.Number` are
refused on `httproute` and `ingress`, where `parentRefs` and `hostnames` may be typed. A nil
pointer is read as a written null is, and `expose` reads any typed nil as null first. Text that
is not UTF-8 is refused; the `httproute` and `ingress` handlers also refuse a value that
contains itself.

### What `networkpolicy`, `rbac`, `ingress` and `httproute` reach

The namespaced objects these traits write sit in the application's namespace, and what they select or
grant to is there too: the pods of a policy, the backend Services of a route and the ServiceAccount of a binding
(with `clusterWide`, that account gets the rules in every namespace). A route's parent reference may
name a Gateway of another namespace. A
`manifests` or `helmtemplate` component keeps the namespaces its objects write, so the traits read
what it renders (`oam.ObjectRenderer`, go-kure/launcher#2125) and refuse the build, where they used
to write an object that did nothing:

| Trait | Refused |
|---|---|
| `networkpolicy` | A rendered workload is in another namespace. |
| `rbac` | As its row above says: a workload in another namespace, pods that name no account or several, without `serviceAccountName` on the trait. |
| `ingress`, `httproute` (and `expose`) | A backend Service name the component renders in another namespace and not in the application's. A name it renders no Service of builds. |

An object that writes no namespace is in the application's. The workloads these refusals read are the
typed ones (Deployment, StatefulSet, DaemonSet, ReplicaSet, ReplicationController, Job, CronJob, Pod);
a custom resource's pods are not read. The `networkpolicy` refusal of the next section reads
unstructured workloads and operator objects too. A chart's hooks count, except those the build drops (the
`helmtemplate` entry of `site/content/api-reference/oam-components/kinds-helm.md` says which). Over `secretValues`
the refusals above name no rendered object, kind or namespace.

### A `networkpolicy` trait that would select no pod

The policy selects the pods that carry launcher's application and component labels. Where the
component has no such pod, the build is refused (go-kure/launcher#2276):

| The component's pods | What to write instead |
|---|---|
| An operator makes them, and the object has a field that labels all of them: `postgresql`, `cnpg-cluster`, `cnpg-pooler`, `mariadb`, `mariadb-backup` and its siblings, the Prometheus operator's workload kinds, the VictoriaMetrics kinds of one workload | Both labels in that field, or a `networkpolicy` component with the operator's labels. Either way, let the operator in |
| launcher cannot tell: a custom resource, `oci`, an operator's kind with no such field (`vm-cluster`, `gateway`) | A `networkpolicy` component whose `podSelector` holds their labels. Let an operator that manages them in |
| There are none: `configmap`, `service`, a `mariadb-physicalbackup` with `storage.volumeSnapshot` | Remove the trait |
| A release in another namespace or on another cluster | Remove the trait |
| A workload, or an operator's object, in another namespace | Move it to the application's namespace, or remove the trait. An operator's object there needs both labels too, unless launcher labels another part of the component (see below) |

The field is `spec.inheritedMetadata.labels` of a Cluster, `spec.template.metadata.labels` of a
Pooler, `spec.inheritMetadata.labels` of a MariaDB, and `spec.podMetadata.labels` of the others. Both
labels written where they reach only some of the pods, such as a MariaDB's `spec.podMetadata`, is
refused as "cannot tell". A chart release in the application's namespace is admitted without
reading the chart, which may render no pod.

Of a component of several parts, one part launcher labels admits the trait. Where an operator makes
the pods of another part and they lack the labels, the build warns that the policy does not reach them;
beside a part launcher cannot tell there is no warning. A release in another namespace or on another
cluster is refused beside any part, and so is a workload in another namespace, or an operator's object
there whose kind has such a field. A trait a model wrote is held by the refusals of its own part
instead.

### Storage
| `type` | Produces | Key properties |
|--------|----------|----------------|
| `pvc` | PersistentVolumeClaim | The `persistentvolumeclaim` kind's twin: every claim field below is parsed, defaulted and built by the kind's own code, so both build the same claim; the trait adds only the claim's name (`<component>-<name>`), the owner's selector labels, namespace and bundle (go-kure/launcher#741). `name` (a DNS-1123 subdomain), `size` (optional; policy default `storageSize`; the effective size must be a positive quantity — zero or negative fails the build, as `ValidatePersistentVolumeClaimSpec` would refuse the claim), `class` (`fast`, `bulk`, `local` or `shared`: an alias the Cluster Profile's classes resolve to a StorageClass name; without it the claim takes the default `StorageClass` class, and with no default the name is left out and the cluster's own default applies. `fast`, `bulk` and `local` fall back to the default class with a warning; `shared` fails when no class serves it, and makes the claim `ReadWriteMany` unless `accessModes` is written. A claim that exists keeps its class: a changed default or serving class does not move it, and the API server refuses the change of `storageClassName`. The trait takes no `storageClassName` and no `scope`; a claim that must name its class, or write `""` for none, is a `persistentvolumeclaim` component (go-kure/launcher#2074)), `accessModes[]` (`ReadWriteOncePod` must be the only mode), `volumeMode` (optional `Filesystem`\|`Block`; omitted leaves the claim's mode unset, which the apiserver defaults to `Filesystem`; any other value or type fails the build), and the kind's `selector`, `dataSourceRef`, `volumeName` and `volumeAttributesClassName`, each with the kind's rules (go-kure/launcher#790; `site/content/api-reference/oam-components/kinds-core-workloads.md`, the `persistentvolumeclaim` entry). **`volumeName` has no policy check and no capability gate**: a claim that names a PersistentVolume binds to that volume only, with no dynamic provisioning (the volume must still match the claim's class, size, access modes and volume mode), so whoever may author the trait may ask for any PersistentVolume of the cluster by name. `dataSource` and a whole `resources` are refused with the kind's reason for each: the trait answers the document check's `UnsupportedFieldHint` with the kind's, so the refusal of either key ends with `; <reason>` in a document as it does for the kind (go-kure/launcher#790; `site/content/api-reference/oam/schemas-and-contract.md`, "A reason on a refused key") (policy: `maxStorageSize`). `mountPath`, with `workload` and `container`, also mounts the claim (below); a named workload in a namespace other than the claim's is refused. **Pre-GA tightening** (go-kure/launcher#741): a `name` or `storageClassName` that is not a DNS-1123 subdomain, and `ReadWriteOncePod` combined with another mode, used to build and are now refused, as the kind refuses them; a zero or negative `size` is refused when the trait is applied instead of at generation |
| `volsync` | VolSync ReplicationSource, and a ReplicationDestination with `restore` | `name`, `sourcePVC`, `schedule`, `copyMethod`, `storageClassName`, `volumeSnapshotClassName`, `retain.{daily,weekly,monthly}` (the two class fields also come from the profile's `classes` and are written `copyMethod`-aware, see [The volsync trait's classes](#the-volsync-traits-classes)); `restore.{name,capacity,accessModes,storageClassName,volumeSnapshotClassName,restoreAsOf,previous,trigger}` (see [The volsync trait's restore](#the-volsync-traits-restore)) |

On the `pvc` trait, a `null` `class` counts as not written, also in a trait a lowering rule emits: the
claim then takes the class that rule set, or else the profile's default.

With `mountPath`, the `pvc` trait also mounts its claim, as `configmap` mounts its ConfigMap: the containers that
`workload` and `container` name (see [Target fields](#target-fields-workload-and-container)) get a mount at that path,
of a volume named `<name>`. Without `mountPath` the trait writes no pod, and `workload` and `container` are refused.
With it, `volumeMode: Block` and a `name` that is not a DNS-1123 label are refused. The trait takes no `readOnly` and
no `subPath` (go-kure/launcher#2074).

A claim that asks for `ReadWriteOnce` or `ReadWriteOncePod` and not for `ReadWriteMany`, mounted into a Deployment, holds
that Deployment to one pod, as a component volume does: more than one replica and a written rolling update are refused, an unwritten strategy is set to `Recreate`
(reported as `pvc.strategy.type`), and `scaler` refuses a `maxReplicas` above 1, whichever of the two traits is listed
first. No other workload kind is checked: whether the pods of a StatefulSet or a DaemonSet can share the claim is the
author's to decide.

### Configuration & scaling
| `type` | Produces | Key properties |
|--------|----------|----------------|
| `configmap` | ConfigMap (+ optional volume mount) | The `configmap` kind's twin: `data`, `binaryData` and `immutable` are parsed and the ConfigMap built by the kind's own code, so both build the same ConfigMap and refuse the same input; the trait adds only the ConfigMap's name (`<component>-<name>`), the owner's selector labels, namespace and bundle, and the mount (go-kure/launcher#741). `name`, `mountPath` (mounts into a Deployment, StatefulSet, DaemonSet, ReplicaSet, ReplicationController, Job, CronJob, or a `pod` component's Pod, in the containers `workload` and `container` choose, see [Target fields](#target-fields-workload-and-container); both are refused without `mountPath`, and the ConfigMap itself is never targeted; with `mountPath`, a named workload in a namespace other than the ConfigMap's is refused; a component that generates no workload is refused at generation, see [Pod-spec traits on a component without a workload](#pod-spec-traits-on-a-component-without-a-workload)), `data` (string values only), `binaryData` (base64; a key may not also appear in `data`), `immutable`. The `data` values and decoded `binaryData` values may total at most 1,048,576 bytes, the API server's ConfigMap limit; more is refused at build time. Keys must be valid ConfigMap keys (alphanumerics, `-`, `_`, `.`, at most 253 characters, not `.` or `..` or starting with `..`); an invalid key is refused at build time, the first in sorted order. **Pre-GA tightening** (go-kure/launcher#741): a number or boolean `data` value used to be stringified and is now refused, as the kind refuses it; quote it. |
| `env` | (modifies the containers it names) | One entry of the component's `env`: `name` (required), and `value` or `valueFrom` (`secretKeyRef`, `configMapKeyRef`, `fieldRef`, `resourceFieldRef`; `fileKeyRef` is refused), read by the component's own parser. `workload` and `container` choose where it is written, see [Target fields](#target-fields-workload-and-container). A variable the container already has is refused, naming both writers: see [The env and env-from traits](#the-env-and-env-from-traits) (go-kure/launcher#102). |
| `env-from` | (modifies the containers it names) | One entry of the component's `envFrom`: `prefix` (optional) and exactly one of `configMapRef` and `secretRef`, read by the component's own parser, with `workload` and `container` as for `env`. No collision check: see [The env and env-from traits](#the-env-and-env-from-traits) (go-kure/launcher#102). |
| `volume` | (modifies the pods and containers it names) | One entry of the component's `volumes`: `name`, `type` and `mountPath` (all required), the keys of the source (`emptyDir`, `configMap` and `secret` flat or in the object of the same name; `hostPath` flat, as `path`; `csi`, `downwardAPI`, `ephemeral` and `projected` in the object of the same name), and the mount keys (`readOnly`, `subPath`, `subPathExpr`, `mountPropagation`, `recursiveReadOnly`), read by the component's own parser. `workload` and `container` choose where it goes. The volume is added once to each named workload's pod and mounted in each named container. A `pvc` volume mounts an existing claim (`claimName`); `image` is refused by name: see [The volume trait](#the-volume-trait) (go-kure/launcher#102). |
| `sidecar` | (adds a container to the pods it names) | One entry of the component's `sidecars`: `name` and `image` (required), and the container's other keys (`command`, `args`, `env`, `envFrom`, `resources`, `securityContext`, `workingDir`, `volumeMounts`, `volumeDevices`, `ports`, `probes`, `lifecycle` and the shared container fields), read and built by the component's own code. `workload` chooses the pods; there is no `container`. A Job or CronJob refuses it. See [The sidecar and init-container traits](#the-sidecar-and-init-container-traits) (go-kure/launcher#102). |
| `init-container` | (adds an init container to the pods it names) | One entry of the component's `initContainers`, as `sidecar`, with `restartPolicy` and `restartPolicyRules`. With `restartPolicy: Always` it is a native sidecar, the only form that takes `ports`, `probes` and `lifecycle`. Every kind of workload takes it. See [The sidecar and init-container traits](#the-sidecar-and-init-container-traits) (go-kure/launcher#102). |
| `topology-spread` | (modifies the Deployment's PodSpec) | `workload` (`Deployment/<name>`, or a list), the only property. Stamps launcher's default topology spread constraints — the ones `webservice` and `worker` apply from `topologySpread` — onto the typed Deployment `workload` names, or the component's only workload (one a launcher kind builds, or one decoded from a `manifests` source or a `helmtemplate` chart render); a component that builds several workloads needs `workload`, and naming another kind is refused, see [Target fields](#target-fields-workload-and-container). The count is read from its post-policy `spec.replicas`, or from the `minReplicas` of the `scaler` that scales the Deployment, wherever in the bundle that `scaler` sits (a launcher-built Deployment under a `scaler` has no `spec.replicas`; an adopted one keeps its own, which is then ignored): none at 1 replica, a hostname spread from 2, a zone spread added from 3. Refuses a Deployment that already carries constraints or whose selector is not `matchLabels` alone, and a component with no typed Deployment (a `pod` component, for one: the trait is Deployment-only); a Deployment passed through as raw, unstructured output (`passthrough`) is not inspected (see below). |
| `scaler` | HorizontalPodAutoscaler (+ optional PDB) | `minReplicas`, `maxReplicas` (both optional; policy defaults `scalerMinReplicas`/`scalerMaxReplicas`, each reported to the provenance report as a `policy` entry at `minReplicas`/`maxReplicas`; policy cap `maxReplicas`), `cpuUtilization`, `memoryUtilization`, `enablePDB`, `hpaName` and `pdbName` (optional; the objects' names, default `<component>-hpa` and `<component>-pdb`; `pdbName` without `enablePDB: true` names no object and is refused; a `null` value of `minReplicas`, `maxReplicas`, `cpuUtilization` or `memoryUtilization` reads as the key left out, so a model can write `${ inputs.x }` for a property whose input is not set, go-kure/launcher#1759). Admitted on `webservice`, `worker`, `deployment` and `statefulset` only; the HPA's `scaleTargetRef` takes its kind from the component's settled type (`Deployment`, or `StatefulSet` for a `statefulset`). On a `webservice` or `worker` with a non-RWX claim (the claims that cap the component at one replica, see the components README's "Non-RWX volumes"), an effective `maxReplicas` above 1 fails the build, naming the trait and the claim: the HPA would otherwise scale the Deployment past the one pod the claim allows. The raw `deployment` has no `pvc` volume type and reports no claim for its own volumes; a single-pod claim that the `pvc` trait's `mountPath` or a `volume` trait mounts into it is held to the same limit. A `statefulset` has no such check: its `volumeClaimTemplates` give one claim per pod, and a claim shared through `template.spec.volumes` stays as unguarded under a `scaler` as it is under authored replicas. The HPA owns the replica count, so the Deployment or StatefulSet it scales is built without `spec.replicas`, and a component that authors `replicas` beside a `scaler` is refused (go-kure/launcher#1179); see the components README's "Replicas under a `scaler`". |
| `metadata` | (modifies the metadata of the component's objects and of its pod templates) | `labels` and `annotations` (maps of strings) go on the metadata of every object the component generates, typed or unstructured; `podMetadata` (`labels` and `annotations`) goes on the pod template of the typed workload `workload` names, or of the component's only workload (a component that builds several needs `workload`, which reaches `podMetadata` only: `labels` and `annotations` still go on every object; see [Target fields](#target-fields-workload-and-container)), and applies to the members that run pods. The same rules the kind components' `labels`, `annotations` and `podMetadata` follow, written once: see "The metadata trait" below (go-kure/launcher#1912). |
| `disruption` | PodDisruptionBudget | `minAvailable` or `maxUnavailable` (exactly one, required, no default; a whole number from 0 or a percentage string from `"0%"` to `"100%"`), `unhealthyPodEvictionPolicy` (optional; `IfHealthyBudget` or `AlwaysAllow`), `pdbName` (optional; the object's name, default `<component>-pdb`). Any other key is refused. Admitted on `webservice`, `worker`, `deployment` and `statefulset` only. Selects the component's pods by the selector labels. Refused beside a `scaler` with `enablePDB: true` on the same component: see "The disruption trait" below (go-kure/launcher#1266). |
| `monitoring` | VMServiceScrape (a component with a Service) or VMPodScrape (one without), and a VMRule when `rules` is given | `port` (a name or a number from 1 to 65535; default on a component with a Service: its first Service port, by name, else by the pod port behind it (UDP or SCTP: the Service port's number); required without one), `path` (starts with `/`), `interval`, `rules[]` (groups of `name`, optional `interval` and `rules[]` of `alert` or `record`, `expr`, `for`, `labels`, `annotations`), `scrapeName` and `ruleName` (optional; default `<component>` and `<component>-rules`). Any other key is refused. Admitted on `webservice`, `worker`, `service` and `role-deployment`. Selects the component's Service or pods by the selector labels. VictoriaMetrics operator kinds only: see "The monitoring trait" below (go-kure/launcher#1736). |

### Operational (FluxCD)
| `type` | Effect | Key properties |
|--------|--------|----------------|
| `prune-protection` | Sets the `PruneProtection` delivery intent on the component's applications (`stack.Application.Delivery`): their objects stay in the cluster when they are removed from the source. Writes nothing on the objects; kure's Flux workflow turns the intent into `kustomize.toolkit.fluxcd.io/prune: disabled` on each of them. | (no properties) |
| `force-replace` | Sets the `ForceReplace` delivery intent: an object whose update fails on an immutable field (a `job`'s pod template) may be deleted and recreated. Writes nothing on the objects; kure's Flux workflow turns the intent into `kustomize.toolkit.fluxcd.io/force: enabled` on each of them. Replacing a Job re-runs it and stops any run in progress. Replacing a PersistentVolumeClaim or PersistentVolume can lose its data, so each one under the intent gets a build warning. Opt-in: without the trait launcher states no intent. | (no properties) |

`fluxcd-patches` and `fluxcd-postbuild` are not built in. They set `spec.patches` and
`spec.postBuild` of the Flux Kustomization that delivers a bundle, and launcher sets no Flux
delivery field on the bundles it returns (go-kure/launcher#781; see `docs/delivery-scope.md`).
A document using one fails the transform with `no handler for Trait Kind "fluxcd-patches" (on
component "<name>"): it configures delivery, which launcher leaves to the consumer that
delivers the application; a consumer that delivers through Flux registers its own handler`. Such a consumer registers its
own trait handler (`RegisterTrait`) and applies the result to the delivery objects it generates.

`prune-protection` and `force-replace` cover every object the component owns, by a delivery
intent rather than by an annotation (go-kure/launcher#782). Each sets its field of
`stack.DeliveryIntent` on the component's application and on every sub-application its other
traits append to the bundle — the applications of `pvc`, `configmap`, `secret`, `volsync`,
`certificate`, `ingress`, `httproute`, `rbac`, `scaler`, `networkpolicy`, `cilium-networkpolicy`
and `external-secret`. The `secret` trait's ExternalSecret is left out: it belongs to the
application, not to a component. Trait order does not matter: both implement `oam.SubApplicationDecorator`,
and the engine applies them to the component's sub-applications in a last build step, after every
trait of every component has run. A sibling group is delivered as one application, and that
application takes each intent that any of its members has: a lowering rule that forwards the
trait to one member only still covers the whole group, its sub-applications included.
The NetworkPolicies the engine synthesizes (default-deny, inbound and egress allows) are not
covered: they belong to no component's traits and are regenerated on every build, so pruning
them stays correct. Neither is another component's sub-application.

The traits write nothing on the objects launcher returns. The workflow that delivers an
application reads its intent. kure's Flux workflow annotates everything the application's layout
holds, where it integrates a layout (`CreateLayoutWithResources`, `IntegrateWithLayout`): what
the application generates, wherever a layout augmenter places it (a `helmtemplate` component's
hook groups, which its `Generate` returns and its augmenter moves into child layouts), what an
augmenter adds outside `Generate` and, as `options.annotations`, the `configMapGenerator`s of
those layouts. kure refuses a set intent where it cannot map it: its Flux
`GenerateFromCluster`, which returns none of the application's objects, and a workflow with no
mapping. Under prune protection each content change of a
generator-built ConfigMap leaves the old hash-named ConfigMap behind: kustomize names such a
ConfigMap with a hash of its content, so a change makes a new object, and the previous one, no
longer in the source, is kept. That is the base library's behaviour (kure's `pkg/stack/fluxcd`
maps the intent, in `applyDeliveryIntents`), not launcher's; no built-in component adds a
generator. A consumer that applies launcher's objects without such a workflow reads
`Application.Delivery` itself, or the two traits have no effect.

`force-replace` covers claims too — a component's `volumes` claims and the `pvc`
sub-application's (`volsync` generates none; it backs up an existing claim, and its `restore` fills a new one only through that claim's `dataSourceRef`): where the
delivery workflow maps the intent, a claim whose immutable field changes is deleted and
recreated, losing its data unless its volume is retained, so `Transformer.WarnForcedVolumes`
(which `kurel build` runs) warns once per PersistentVolume and PersistentVolumeClaim under
the intent: in those conditional terms when the intent is its only reason, as force-applied
when the object also carries the Flux force annotation or its bundle sets `Force`
(go-kure/launcher#720; see the `pkg/oam` README).

## The ingress and httproute traits take a class

An authored `ingress` writes `class`, an alias the Cluster Profile's `classes` resolve to a
`networking.k8s.io/v1/IngressClass` class; an authored `httproute` resolves it to a
`gateway.networking.k8s.io/v1/Gateway` class (go-kure/launcher#2076).

- Without `class` the trait takes the default class of its type. With none, the build fails.
  `class: public` and `class: internal` each need a class that serves the alias.
- The class states the host names the route may take (`hostnames`; a host outside them is
  refused) and where its traffic comes from (`trafficFrom`). Where it states neither, the build
  report says so.
- An `httproute` may name its Gateway in `parentRefs` instead. It then takes no class: host
  names are not checked, which the report says where `hostnames` are written, and no
  NetworkPolicy rule is added for its traffic, which the report always says
  (go-kure/launcher#2131). `class` beside `parentRefs` is refused, and a package build refuses
  `parentRefs`, which name a Gateway of one cluster.
- Both traits refuse `ingressClassName`, `gatewayName` and `gatewayNamespace` (write `class`),
  `allowedHostnameWildcard` (`hostnames` on the class) and `scope` (write `name`).
- Neither trait signs a user in or gets a certificate by itself: that is `expose`, or what the
  trait's own `annotations` and `tls[]` say.

## The expose trait

`expose` is a `TraitLoweringRule`, not a dispatchable handler (see above). Its `class` is an
alias the Cluster Profile's [classes](/site/content/api-reference/oam/transform-and-lowering.md)
resolve to a `gateway.networking.k8s.io/v1/Gateway` or `networking.k8s.io/v1/IngressClass`
class; the type of the class decides between an `httproute` and an `ingress` trait.

- `class: public` and `class: internal` each need a class that serves the alias. The default does
  not stand in for either.
- Where an IngressClass and a Gateway both serve the alias, the one of the default route class's
  type is taken (go-kure/launcher#2170). `classType: ingress` or `classType: gateway` takes the
  class of that type for this exposure, whatever the default is; it names a type, never a class. With no default route class and no
  `classType` the build fails and names both classes. A `classType` whose type serves the alias
  with no class fails and names the class that does.
- Without `class` the trait takes the default class of the two types, or of the `classType`
  written. With none, the build fails.
- `platform.domain` follows the default route class and not `classType`: an application that sets
  `classType` writes its host itself where the two classes have different domains.

`rules` take the form of the class's type: an `ingress` rule (`host`, `paths`) on an
IngressClass, an `httproute` rule (`name`, `matches`, `backendRefs`, `filters`, `timeouts`,
`retry`) on a Gateway.
A key of the other form is refused, so that no host or path is dropped. `hostnames` alone builds
on both, and so does `hostnames` with `path`.

- **`path`** (go-kure/launcher#2168) is a path prefix: the route takes the requests under it, on
  each of `hostnames`, as a `Prefix` path of an Ingress or a `PathPrefix` match of an HTTPRoute.
  It needs `hostnames` and is not written beside `rules`. It starts with `/` and holds letters,
  digits, `.`, `_`, `-` and `/` only, at most 1024 characters, with no `//`, `.` or `..` segment
  and no `/` at its end. `/` is the same as none. A component without `path` takes what no other
  path of the hostname takes: the longest path wins on both kinds of class.

      - name: web
        traits:
          - {type: expose, properties: {class: public, hostnames: [www.example.com]}}
      - name: api
        traits:
          - {type: expose, properties: {class: public, hostnames: [www.example.com], path: /api}}

- **`stripPath: true`** (go-kure/launcher#2168) cuts `path` off before a request reaches the
  component: with `path: /api`, the component receives `/users` for `/api/users` and `/` for
  `/api`. It needs `path` and is not written beside `redirectTo` or `rules`. It builds on a Gateway
  class, and on an IngressClass whose `controller` is `ingress-nginx`; another IngressClass refuses
  it. A component that does not know its prefix links to `/login` where the visitor needs
  `/api/login`.

  On a **Gateway** class the route's rule gets a `URLRewrite` filter with `ReplacePrefixMatch: /`,
  which changes the path and not the query string.

  On an **ingress-nginx** class, `stripPath` changes how the whole host name is read, **also for
  other applications on it**: the controller then reads every path of the host name as a pattern,
  matched from the start of the address without regard to upper and lower case. Launcher writes
  the paths of this application so that they take the requests they took before, case aside. It
  does not write another application's: where that one strips nothing on the host name itself, its
  path `/x` then takes `/xyz` and `/X` too. The build
  report says that the host name is read so, once for each IngressClass and host name. Here `api` receives `/users` for `/api/users`:

      - name: web
        traits:
          - {type: expose, properties: {class: public, hostnames: [www.example.com]}}
      - name: api
        traits:
          - {type: expose, properties: {class: public, hostnames: [www.example.com], path: /api, stripPath: true}}

  The Ingress of `api` gets the path `/api(/|$)(.*)`, of type `ImplementationSpecific`, and the
  annotation `rewrite-target: /$2`. Every other Ingress of the application with that host name and
  IngressClass, from `expose`, the `ingress` trait or an `ingress` component, gets its paths
  written too:

  | Written | Becomes |
  |---|---|
  | `Prefix` `/x` or `/x/` | `/x(/\|$)(.*)` |
  | `Exact` `/x` | `/x(?:$)(?:$)` |
  | `/`, unless `Exact` | unchanged |

  A `Prefix` path written with a last `/` also takes the path without it, as the Kubernetes API
  says; ingress-nginx did not send that one there before.

  On such a host name these stop the build: an `ImplementationSpecific` path other than `/` or an
  empty one; a `rewrite-target` or `use-regex` annotation written by hand (other than a copy of
  one the platform writes); `affinity: cookie` without `session-cookie-path` written in the same
  place (for an `ingress` component, its `annotations` or its `metadata` trait, not one in each);
  two paths that differ in case and would take each other's requests; a path redirect whose
  target, without regard to case, is redirected again (`/old` to `/OLD` would never end); an
  Ingress with no `ingressClassName` (the controller may take it by its class annotation or as
  the cluster's default) that has a path other than a root one (a `Prefix` of `/` characters
  alone, or an `ImplementationSpecific` `/` or empty path); and a route of a config that does not
  implement `oam.PathPatternRoute`, on a path other than a `/` that is not `Exact`. The two
  annotation stops read an Ingress that names the class;
  one with no `ingressClassName` is held to its paths alone. `stripPath` on a canary stops the
  build on every host name: the canary is handed requests as the route it shadows rewrites them.

  Launcher writes the paths of the Ingresses it builds itself, from `expose`, the `ingress`
  trait and the `ingress` component. It does not reach an Ingress carried by a `manifests` or
  `passthrough` component or rendered by a chart, or another IngressClass of the same controller.
  A build reaches its own application; the Ingresses of another one on the cluster are written by
  [`oam.SettleSharedRoutes`](/site/content/api-reference/oam/pipeline.md#applications-that-share-a-cluster).
  Where a `manifests` component or a chart that `helmtemplate` renders carries an Ingress on such
  a host name, of that class or of none and no canary, with a path other than a root one, a report
  line names the component and the host name; the Ingress stays as written, and is read as the
  component renders it, before a trait such as `metadata` changes it. Nothing reads a
  `passthrough` component or a chart that Flux renders. The controller settings
  `no-auth-locations` and `no-tls-redirect-locations` are compared with the path as written here,
  so an entry for a path with a `.` or another character of a regular expression stops matching.

  A canary that sends to the same Service and port as the route that strips its path can take that
  route away: ingress-nginx leaves the route out where it reads the canary first, and with the
  route's rewrite gone the other paths of the host name that are written as patterns can stop
  answering. Launcher does not stop such a build. Give the canary a Service of its own. This is
  read in the controller's source (v1.15.1), not measured.

- **`redirectTo`** (go-kure/launcher#2168) sends visitors on instead of serving them. A full
  host name keeps the request's path, and a value that starts with `/` sends everything under
  `path` to that one page. Nothing reaches the component through such a route: it needs no
  Service or port, and nothing is opened in the network rules. It builds on a Gateway class, and
  on an IngressClass whose `controller` is `ingress-nginx`; another IngressClass refuses it. Here
  `example.com` goes to `www.example.com`:

      - name: web
        traits:
          - {type: expose, properties: {class: public, hostnames: [www.example.com]}}
          - {type: expose, properties: {name: apex, class: public, hostnames: [example.com], redirectTo: www.example.com}}

  The field needs `hostnames` and is not written beside `rules`, `allowedGroups`, `servicePort`
  or `serviceName`. The target host name is not held to the class. A path follows the rules of
  `path`, but may end in one `/`. Refused as a redirect to itself: a path at or below `path`, any
  path where `path` is left out, and a host name that is one of `hostnames` or that a wildcard
  among them takes: any number of labels below its domain on a Gateway, one on an Ingress, also
  where another route serves that host name. Also refused, through the same class, is a host name redirect whose requests another
  host name redirect of the application takes again, and likewise a path redirect into another
  path redirect: change one of the two so that no request is redirected twice. A request that
  a route serves, on either host name, makes no chain. A route that matches by regular
  expression is not counted, because Gateway API leaves its precedence to the controller, so
  a chain it would shadow is refused all the same. A host name redirect followed by a path
  redirect is allowed. A loop through another application is found by
  [`oam.SettleSharedRoutes`](/site/content/api-reference/oam/pipeline.md#applications-that-share-a-cluster),
  not by a build, where the same loop inside one application would be. Neither finds a loop through
  another class, the DNS or a redirect written by hand (a `RequestRedirect` filter in `rules`, an
  annotation), one that alternates a host name and a path redirect, or one through a redirect whose
  target only another redirect's wildcard hostname matches.

  On a **Gateway** class the route is a `RequestRedirect` filter with status 301 and no scheme,
  so the request keeps its own, and it has no backend. A path redirect keeps the query string
  (as measured on a Cilium Gateway).

  On an **ingress-nginx** class the trait writes one annotation on an Ingress of its own:

  - A host name redirect takes the whole host name: `path` is not written, and no other route of
    the application takes a path of it through the same class. The Ingress has the path `/(.*)`
    and `rewrite-target` with the new address, so the status is 302, the path and query are kept,
    and `%2F` in the address arrives as `/`. The address is `https://` with a managed certificate
    or `certificateSecret`, and `httpsRedirect`, else it keeps the request's scheme. ingress-nginx then reads every path
    of the host name as a pattern, those of other applications too, and the build report says so.
  - A path redirect takes one host name, written in full. The annotation is
    `permanent-redirect`: status 301, and the query string is **dropped**. The address is
    `https://` with a managed certificate or `certificateSecret`, else `http://`, also behind a
    proxy that ends TLS.
  - An Ingress path must name a Service, whether or not it exists: the trait names the
    component's (its own name where it has none, `redirect-backend` where that can be no
    Service's) and the port launcher routes to on it, else 80.

### One address, one route

`Transform` refuses an application two of whose route objects take one address, and names both
components. An address is:

- where the route attaches: an Ingress's `ingressClassName` (without one, its
  `kubernetes.io/ingress.class` annotation), or a parent of an HTTPRoute (kind, namespace, name,
  `sectionName` and `port`) and the default Gateways where `useDefaultGateways` asks for them;
- the host name as written (a wildcard is another host name; a route without one takes every
  host name);
- what the route matches: an Ingress path and its type (an omitted path is `/`, and the
  `defaultBackend` of an Ingress with no rule is the prefix `/` of every host name), or an
  HTTPRoute path, method, headers and query parameters. A `/` at the end of a prefix says nothing.
  Of two header entries whose names differ in case alone, the first counts.

This covers what `expose`, `ingress` and `httproute` emit and the `ingress` and `httproute`
components. So two components that expose one hostname on one class each need their own `path`
(before, such an application built, and the controller chose which component answered).

Not compared: one route object that lists an address twice; an Ingress annotated
`nginx.ingress.kubernetes.io/canary` with a value that reads as true, which takes an address
beside another one on purpose (the annotation says nothing on an HTTPRoute); two parent
references that reach one listener in two wordings (one naming `sectionName`, one not); a default
Gateway and the same Gateway named as a parent, since which Gateway is a default is the cluster's
to say. The build of one application does not compare its routes with another's; a caller that
transforms several applications of a cluster does so with
[`oam.SettleSharedRoutes`](/site/content/api-reference/oam/pipeline.md#applications-that-share-a-cluster).

The class also says which host names it accepts (`hostnames`), where its traffic comes from
(`trafficFrom`: namespaces, or `ciliumEntity: ingress` for a CiliumNetworkPolicy; without it the
trait adds no NetworkPolicy rule for that traffic, and warns; a route with `redirectTo` has no such
traffic) and, on an
IngressClass, which sign-in it offers (`auth`) and which controller runs it (`controller`, only
`ingress-nginx`: `auth`, `redirectTo` and `stripPath` need it, and the trait writes the HTTPS
redirect annotations only with it). The trait refuses these properties, each with
where its value is stated: `controllerType`, `ingressClassName`, `gatewayName` and `gatewayNamespace`
(write `class`); `certManagerClusterIssuer` (a ClusterIssuer class); `allowedHostnameWildcard`
(`hostnames` on the class, `zones` on the ClusterIssuer); `authURL`, `authSigninURL` and
`authResponseHeaders` (`auth` on the IngressClass); `sslRedirect` and `forceSslRedirect`
(`httpsRedirect`); `scope` (write `name` to expose one component twice); `networkPolicy`
(`trafficFrom` on the class).

A component that needs both an Ingress and an HTTPRoute on one host writes `expose` with a
class that is an IngressClass, and an `httproute` trait with its own `parentRefs`.

The build also names these ways past what a class states (go-kure/launcher#2131). A class
restricts host names where it states `hostnames` and `"*"` is not one of them.

- **No host name, on a Gateway.** A route that names none, on a class that restricts host names,
  has host names that are not limited to them. The build report says so, for `expose` and for the
  `httproute` trait.
- **Server aliases, on an IngressClass.** Where the class restricts host names, each name of an
  authored `nginx.ingress.kubernetes.io/server-alias` annotation is held to its `hostnames` like
  any other host, on `expose` and on the `ingress` trait; `.example.com` counts as `example.com`
  and `*.example.com`. A pattern (`~…` or `name.*`) is refused there, because it cannot be
  compared with them. A refusal prints a name of the annotation only where it has the form of a
  host name, a leading `.` allowed; else it says which of the comma-separated names it is,
  counted from 1.
- **A second issuer.** Where a ClusterIssuer class signs for `expose`, an authored
  `cert-manager.io/issuer`, `cert-manager.io/issuer-kind` or `cert-manager.io/issuer-group` is
  refused: cert-manager issues no certificate for an Ingress that has one of them beside
  `cert-manager.io/cluster-issuer`.

- **TLS on an IngressClass** is platform-managed. The ClusterIssuer class that serves the
  written alias signs for the route; without a written one, the alias is the one the class
  serves, and where it serves none or both, the default ClusterIssuer class signs. A profile that
  lists ClusterIssuer classes but none for `public` fails the build; for `internal` the default
  stands in. The trait then, unless `certificateSecret` is written or the controller holds the
  certificate of every host (both below), derives `spec.tls[]`
  from the rule hosts under a `<component>-tls`
  Secret (`<component>-<name>-tls` with `name`), and emits the `cert-manager.io/cluster-issuer`
  annotation. A host outside the class's
  `hostnames` or the issuer's `zones` is refused; where neither is stated, the build report says
  that host names are not checked. Where neither of the two below applies and the profile gives no
  ClusterIssuer class for the route (it lists
  none, also for `public`, or has no default to take) the Ingress serves plain HTTP, and the
  build report says so. The signed entry lists the rule hosts alone: where a certificate for them,
  and for the names of an authored `cert-manager.io/alt-names` annotation, does not cover a name of
  an authored `nginx.ingress.kubernetes.io/server-alias` annotation (by the rules of a certificate
  the controller holds, below), the build report says so, also where the route shares a wider
  certificate that holds the name. Write a host name the certificate must hold in `hostnames`, or,
  where `rules` is written, in a rule's `host`. Users do **not**
  author the TLS block on the expose trait (use the low-level `ingress` trait for full TLS
  control), but may write `secretName` to override the Secret's name; a `secretName` on a
  Gateway or without a signing class is a `ValidationError`. This lets a component carry several
  expose Ingresses (distinct `name`), each with a certificate Secret of its own name.
- **A certificate of your own** (go-kure/launcher#2307). `certificateSecret` names a TLS Secret
  the author made. The Ingress lists every routed host under it in one `spec.tls[]` entry, and no
  ClusterIssuer is asked: no `cert-manager.io/cluster-issuer` annotation, no issuer `zones`, also
  where the profile has a default ClusterIssuer. The class's `hostnames` still hold the hosts, and
  the redirect works as with an issuer. The name is used as written: no `Naming` hook, no claim of
  the name (so a `certificate` or `external-secret` trait may be what makes the Secret), no
  certificate sharing, and `kurel` does not check that the Secret exists. The Ingress keeps its
  name. Refused: on a Gateway, beside `secretName`, without a routed host, and beside any
  cert-manager annotation (`cert-manager.io/*`, `acme.cert-manager.io/*`,
  `kubernetes.io/tls-acme`). Such an annotation is for a certificate that cert-manager makes; with
  `cert-manager.io/issuer`, `cert-manager.io/cluster-issuer` or a true
  `kubernetes.io/tls-acme`, it can write that certificate into the Secret.
  A null is absence, so a package writes `certificateSecret: "${ inputs.certificateSecret }"` for
  an input with no default.
- **A certificate the controller holds** (go-kure/launcher#2335). An IngressClass class lists in
  `certificateHostnames` the host names its controller holds a certificate for, and launcher
  believes the list. Where it covers every routed host, the Ingress lists those hosts in one
  `spec.tls[]` entry without `secretName`, and no ClusterIssuer is asked: no
  `cert-manager.io/cluster-issuer` annotation, no issuer `zones`, and no error where the profile
  has no issuer to give. A wildcard covers one label, as in a certificate: `*.apps.example.com`
  covers `a.apps.example.com`, not `a.b.apps.example.com` and not `apps.example.com`. That is
  narrower than in `hostnames`, where a wildcard holds every depth. With one host not covered, the
  whole exposure is built as with no list. A name in an authored
  `nginx.ingress.kubernetes.io/server-alias` is such a host too. A wildcard or a pattern there is
  never covered, since nginx matches a wildcard name at any depth, and launcher does not evaluate a
  pattern. An IP address there is never covered, since a wildcard stands for a DNS label. The
  `spec.tls[]` entry lists the rule hosts. The class's `hostnames` still hold the hosts, and the
  redirect works as with an issuer. Refused where every host is covered: `secretName`, and any
  cert-manager annotation, as beside `certificateSecret`. `certificateSecret` wins for the
  exposure that writes it. The `ingress` trait does not read the list.
- **One certificate per hostname** (go-kure/launcher#2168). On an IngressClass, one Ingress
  asks for the certificate of a hostname. Another with the same issuer, whose hostnames it all
  lists, names its Secret and carries no `cert-manager.io/cluster-issuer`, also across two
  IngressClasses. The one that asks is:
  one with a written `secretName` or with `tls[]` entries beside the managed one; else one that
  is no canary; then the one with the most hostnames, then the one that takes `/`, then the
  first component name. An Ingress of another namespace names no Secret of this one. An
  Ingress with other cert-manager or `kubernetes.io/tls-acme`
  annotations keeps its certificate, and nobody names its Secret. The order of the document
  plays no part.

  | An application with | The build |
  |---|---|
  | one route per hostname, or routes on a Gateway | is unchanged, Secret names included |
  | equal or contained hostnames on one issuer | one Ingress asks; the others lose the annotation and name its Secret, also one the `Naming` hook had named |
  | hostnames that overlap in part, two issuers, two written names or own annotations | is unchanged, and the report says the hostname gets two certificates and what would make them one |
  | one hostname signed in on one component and open on another | is unchanged, and the report names the open paths |

  A consumer's trait handler that calls `Generate` on the Ingress during the transform keeps
  what it generated then. A **running application** that shares for the first time switches the
  other Ingresses to the Secret of the asking one, which already lists their hostnames. An
  Ingress switches to another Secret later when a new Ingress that is no canary covers the same
  hostnames with more of them, or with as many and takes `/` or sorts first, or when the one it
  shares from is removed, becomes a canary, changes its `secretName`, or no longer covers it.
  Where that Secret holds no certificate yet, the hostname has no valid one until it is issued.
  A written `secretName` pins it. See
  [the design](https://github.com/go-kure/launcher/blob/main/docs/oam/design-expose-paths.md).
  **The managed TLS entry** (go-kure/launcher#787). The rule does not write the managed entry
  into the emitted `ingress` trait's `tls[]`: it reaches that trait in the platform-reserved
  `managedTLS` property (`hosts`, and `secretName` when authored), which the trait adds after
  its own `tls[]` entries. Its Secret's name is resolved under the `Naming` hook role
  `tls-secret` (`site/content/api-reference/oam/names-and-overrides.md`): the expose `secretName` when authored, else the hook's
  answer, else `<component>-tls`, or `<component>-<name>-tls` with `name`. Another lowering rule may write `managedTLS` too:
  it is consumer-supplied, never author-supplied. Authored on an
  `ingress` trait it is refused (`ErrPlatformReserved`). An `ingress` trait's own
  `tls[].secretName` is used as written, and no hook is asked for it.
- **Names** (go-kure/launcher#2076). The Ingress or HTTPRoute is `<component>`, or
  `<component>-<name>`, shortened as under Conventions; the `Naming` hook may rename it. Two
  `expose` traits of one component whose classes are of one type need a `name`: without one
  they name one object. The `name collision` error shows each as an `ingress` or `httproute`
  trait, the type `expose` lowered it to, with its place in the component's traits.
- **Hosts** of both routes are held to the class's `hostnames`, and on an IngressClass also to
  the signing issuer's `zones`. Where neither is stated, they are not checked, with a warning.
  Both accept a bare `hostnames: [...]` shorthand when `rules` is
  absent, each expanding it the way its own controller expects: an Ingress gets one rule per
  host with `path: /` + the component service port and drops `hostnames`; an HTTPRoute gets a
  single catch-all rule backed by the component service and keeps `hostnames` on the route,
  which is where a Gateway API route matches them (supply `rules` for finer control; both
  together keep `rules` for routing while all hosts are still checked). A blank entry in
  `hostnames` or `allowedGroups` is refused. So is, from a library caller, a value of any Go type
  that a decoded document does not have, at any depth (a typed map or slice, a named string).
- **`httpsRedirect`** (default `true`) writes `ssl-redirect` and `force-ssl-redirect` on an
  Ingress with TLS whose class states `controller: ingress-nginx`. Under a class with no
  `controller` the trait writes neither, also not for a written `true` or `false`: the class's
  controller decides, the build report says so for each route whose Ingress has TLS, and an
  annotation of either key that you write is kept. ingress-nginx on its default
  settings still sends plain HTTP to HTTPS there; `httpsRedirect: false` does not reach it, and
  neither does the redirect where its ConfigMap sets `ssl-redirect: "false"`. On a Gateway the
  listener decides, and a written value draws a warning.
- **Sign-in** (`auth` on the class): writing `allowedGroups: [...]` emits the nginx `auth-url` /
  `auth-signin` / `auth-response-headers` annotations from the class's `auth.url`,
  `auth.signinURL` and `auth.responseHeaders`. launcher writes a sign-in for ingress-nginx only,
  so a class with `auth` and no `controller: ingress-nginx` is refused when the classes are
  checked, at load and at every build; the word is believed, not checked against the cluster.
  `allowedGroups` must be non-empty, and the
  class must state `auth` or the trait is rejected. The groups go to the sign-in as one
  comma-separated list, each name query-escaped except for `:` and `/`; a name that holds a
  comma is refused. A name that needs escaping gives the URL a `%` or a `+`, which
  ingress-nginx refuses while its annotation check is on. A
  null `allowedGroups` written in a document is refused; a null from a model or another
  rule leaves the route without a sign-in.
- **The annotations expose writes** (go-kure/launcher#790). On the ingress path the rule
  writes up to six annotations: `cert-manager.io/cluster-issuer`, and under
  `nginx.ingress.kubernetes.io/` the keys `ssl-redirect`, `force-ssl-redirect`, `auth-url`,
  `auth-signin` and `auth-response-headers`. It does not write them into the authored
  `annotations`: they reach the emitted `ingress` trait in that trait's platform-reserved
  `platformAnnotations` property, and the authored map is left as written. An authored
  annotation of one of these keys must hold the value the rule writes; another value is a
  `ValidationError` on `annotations.<key>` that names where the rule's value comes from
  (`annotation nginx.ingress.kubernetes.io/ssl-redirect is platform-managed by the expose
  trait and cannot be overridden: the trait writes "true" from the httpsRedirect property;
  remove the annotation`). Where the rule does not write a key (no signing class, no
  `allowedGroups`, no `controller` on the class for the two redirect keys), an annotation of that
  key is an authored one and is left as written.
  `platformAnnotations` is not a property of `expose`: authored there it is a
  `ValidationError`, on either path.
  **Breaking for documents:** a raw `ssl-redirect`, `force-ssl-redirect`, `auth-url`,
  `auth-signin` or `auth-response-headers` annotation that contradicts the trait's value was
  overridden silently and is now refused. A contradicting `cluster-issuer` already was when
  the authored value was a string; one that is no string (a number, a boolean) was
  overridden silently and is now refused too. An authored value that is not null is compared
  by its text, as the `ingress` trait writes it: `ssl-redirect: true` says the same as
  `"true"`. A null states no value: it is not refused and the trait's value is written, as
  before.
  Remove the annotation, or set `httpsRedirect` to the value meant.

## The external-secret trait

The Cluster Profile lists the stores an application may name:

- **external-secret** → `store`: the name of a `ClusterSecretStore` class of the profile
  (`external-secrets.io/v1/ClusterSecretStore` under `spec.classes`), or nothing for the default
  one. A name the profile does not list, or no default where `store` is left out, is a build error.
  The ExternalSecret's `secretStoreRef.kind` is always `ClusterSecretStore`. `secretStoreRef`,
  `provider` and `scope` are refused: for a namespaced SecretStore, or a store the profile does not
  list, write an `externalsecret` component.

  A `dataFrom[]` entry takes `extract` (`key`, `decodingStrategy`, `conversionStrategy`,
  `metadataPolicy`) and `find` (`name.regexp`, `tags`); an `extract` needs its `key`, and a `name`
  its `regexp`. Any other key is refused with its path, and one that External Secrets has and the trait does not support,
  `sourceRef` among them, is named as such (go-kure/launcher#2131). A value of another type is
  refused, except a tag's: a tag is written as its text, and a null one is left out. These are
  checks of the published property schema, which `ValidateAuthoredProperties` holds a document to.
  The build alone refuses an entry with neither `extract` nor `find`, an empty `key`, and a `find`
  without `name` or `tags`.
  **Pre-GA tightening:** a build used to drop such a key, or such a value where the rest of the
  entry still built.

  `data[]` entries derive by absence: a bare `- secretKey: FOO` defaults
  `remoteRef.key` to `"<namespace>/<secretName>"` and `remoteRef.property` to
  `secretKey`; author any `remoteRef` field to override. Because absence is meaningful,
  unknown keys in an entry or its `remoteRef` are rejected (naming the supported
  fields) rather than silently ignored. See
  [External Secret Shorthand](/concepts/oam-external-secret-shorthand/).

  The produced Secret's name is resolved under the `Naming` hook role `external-secret`
  (go-kure/launcher#787, `site/content/api-reference/oam/names-and-overrides.md`): `targetSecretName` when authored, else the
  hook's answer, else `secretName`. It is resolved before anything reads it, so the
  ExternalSecret's `target.name`, the `envFrom` secretRef and the secret volume below all
  carry it. A reference to the produced Secret the author wrote elsewhere does not follow a
  rename. Under `target.creationPolicy: Merge` or `None` ESO creates no Secret (`Merge`
  writes into one that exists apart, `None` writes none): the name refers to a Secret the
  trait does not make, and is used as written, neither resolved nor claimed, and the trait
  reports no production of it (`ProducesFluxNamespaceInput`). The
  ExternalSecret itself is named by the required `secretName` and claimed with no role.

  The produced Secret is otherwise emit-only — nothing references it unless the trait is told
  to. Set `envFrom: true` and/or `mountPath: <path>` to inject it into the component's workload
  (Deployment, StatefulSet, DaemonSet, ReplicaSet, ReplicationController, Job, CronJob, or a `pod` component's Pod): `envFrom` wholesale-injects the Secret into
  each named container via `envFrom[].secretRef`, and `mountPath` adds the volume once to each named workload's pod and
  mounts it in each named container at that path. `workload` and `container` choose them (see
  [Target fields](#target-fields-workload-and-container)): `container` may be left out only on a `webservice` or `worker`,
  where it means the main container, and never means "the first". They apply only with `envFrom` or `mountPath`, and
  are refused without either. Both may be set together. On a component that generates no such
  workload either is refused at generation (see
  [Pod-spec traits on a component without a workload](#pod-spec-traits-on-a-component-without-a-workload)).
  `envFrom` cannot be combined with the
  top-level `remoteRef` shorthand: the shorthand derives its single `data[]` entry's `secretKey`
  from `secretName`, which is a Secret *name*, not a valid environment variable name — author
  explicit `data[]` entries with their own `secretKey` values instead. When `envFrom` is set,
  every authored `data[].secretKey` (and any `target.template.data` key) must satisfy
  Kubernetes' `IsEnvVarName`, since it becomes an env var name in the container; `dataFrom[]`
  keys are exempt from this check because they are extract/find queries resolved by ESO at
  runtime, so the keys they ultimately produce aren't known at render time. When `mountPath` is
  set, the produced Secret's name (as resolved, below) must be a
  valid DNS-1123 label, because it becomes the injected volume's name; a dotted or otherwise
  non-label-safe name is rejected at render time rather than producing an invalid Volume. A
  `mountPath` already used by another decorator's volume (e.g. `configmap`) is also rejected at
  render time — even when the two volumes have different names, Kubernetes requires every
  `VolumeMount.mountPath` in a container to be unique. The same applies, for both `external-secret`
  and `configmap`, to a path a container already uses as the `devicePath` of a
  raw block volume (`volumeMode: Block`): Kubernetes refuses a `devicePath` that is also a
  `mountPath` in the same container. Both path checks read each container the mount goes to, and
  the traits that make a mount (`configmap`, `external-secret`, `pvc`, `secret` and `volume`) hold
  its path to them **however either is spelled** (go-kure/launcher#2131): `/etc/app/` or `etc/app`
  beside `/etc/app` is one directory, which the API takes twice and where one mount hides the
  other. The other mount may be one the component's author wrote. A component's own lists compare
  the paths as written, and the lists of a `sidecar` or `init-container` trait are taken as a
  component's are. Both
  traits also refuse a volume name that any container or init container already lists under
  `volumeDevices`, or the main container under `volumeMounts`, even when the pod has no volume
  of that name (the API server checks the backing volume, launcher does not): the decorator's
  volume would back that entry silently, and Kubernetes refuses a volume listed under both
  `volumeMounts` and `volumeDevices`. A sidecar or init container's `volumeMounts` entry is
  accepted, since it may mount the volume the trait adds. A claim template of a raw `statefulset` has no pod volume of its own, so both
  traits also read the StatefulSet's `volumeClaimTemplates` names and refuse a volume named like
  one, whichever container mounts the claim and even when none does: the StatefulSet controller
  replaces a pod volume named like a claim template with the claim, and the ConfigMap or Secret
  would never be mounted.

## Ingress implicit backend ports

An `ingress` path with no `backend`, or with a `backend` naming the trait's default
one (its `serviceName`, else the component's Service, else the component name), routes
to the implicit backend. On a component that exposes a Service port, that backend's
port is the Service's first one. A path may address it by number (`port`) or by name
(`portName`), and either must be that port's; a `portName` beside a `port` key is
ignored. Any other number is refused (`cannot route implicit backend to port N`), and
so is any other name (`cannot route implicit backend to port "name"`), at build time
instead of building an Ingress whose backend port cannot resolve
(go-kure/launcher#545). The name each kind's Service gives that port:

| Component kind | Implicit backend port name |
|----------------|----------------------------|
| `webservice` | `http` |
| `service` | the first port's own `name` (so a later port's name is refused too) |

A `backend` naming any other Service is explicit: its `port`/`portName` is not
compared with the implicit port, though the path still needs one, and a number must
be 1–65535. A component that exposes no Service port — `deployment`, `statefulset` and
`daemonset` (which dropped `port` and its Service in go-kure/launcher#690), or another
kind that generates no Service such as `helmrelease` — has no implicit
backend unless the trait sets `servicePort` (and optionally `serviceName`); a path
`port` on that backend must then equal it, and since it carries no name a `portName`
is not checked against it. Two
kinds of `service` component are the exception: a port-less headless one
(`clusterIP: None` with no `ports`, go-kure/launcher#690) and an `ExternalName`
one, with or without `ports`. Their Service has no port to route to, so no port
is derived and a trait-level `servicePort` on them is refused (`servicePort may
not be set on component "db": its Service has no ports to route to`).

## NetworkPolicy peers by component

A `networkpolicy` peer can name a component of the application instead of
labels. It stands alone in its peer (go-kure/launcher#2077):

```yaml
ingress:
  - from:
      - component: web
    ports:
      - port: 8080
```

The trait asks the transform (`oam.Trait.ComponentPeers`) and writes one
`podSelector` peer for each answer, all in the policy's own namespace:

| The named component | Peers |
| --- | --- |
| runs pods launcher labels (a workload kind, or a `manifests` workload) | one, the application and component labels |
| runs pods an operator makes, and declares endpoints (`postgresql`, `cnpg-cluster`, `cnpg-pooler`, a rendered chart of custom resources) | one for each distinct endpoint selector |
| is a chart release (`helmrelease`, or `helm` under Flux), or a rendered chart with a workload (`helmtemplate`, or `helm` under `delivery: template`) | the labels, and one for each other distinct declared endpoint selector |
| runs no pods (a Service or a ConfigMap alone, whatever endpoints it declares) | refused |
| has pods launcher cannot tell the labels of, and declares no endpoint | refused |
| runs a workload or release in another namespace or on another cluster | refused |

A name that is no component of the application is refused. A peer adds no
order between components. The published schema marks the peer's `component`, of
`from` and of `to`, as naming a component (`x-launcher-component-ref`,
go-kure/launcher#2167).

A `HelmRelease` written out in a `manifests` or rendered chart component
counts as a chart release where it stands.

A declared endpoint selector is written as it stands, so pods of another
component that carry the same labels match it too.

Pods an operator starts from a custom resource carry no launcher label. Where
the component runs other pods too, a chart release among them, the peer selects
those with no warning: a peer that must reach the operator's pods needs the
chart's `endpoints`, or a `podSelector` of its own.

A `passthrough` object is not read for where it runs. On its own, its
component is refused as one whose pod labels launcher cannot tell; beside pods
launcher labels, the peer selects only those of the application's namespace.

A package writes the id of `spec.components`, and `kurel.Expand` turns it into
names (see [`pkg/kurel`](https://pkg.go.dev/github.com/go-kure/launcher/pkg/kurel)).

### In a model

A trait that a [model](https://pkg.go.dev/github.com/go-kure/launcher/pkg/oam/model)
writes on an entry means parts of that model (go-kure/launcher#2209):

- `component` names an id of the model's `spec.components`: that part's pods, by
  the part label beside the other two. A looped entry is every component it gave,
  and a part that is a model is every pod it makes. Pods a trait adds beside a
  part are not the part's. An operator's or a chart's part gives its declared
  selectors as in the table above.
- The policy selects the pods of the trait's own part, or, where that part runs
  no pods, those of the one part beside it, as a budget does.
- A switched-off entry is left out of the peers with a warning, and a rule left
  with no peer is left out too. The policy still lists its direction.
- Pods launcher cannot tell the labels of, beside pods it labels, are selected by
  neither the peer nor the policy, except that the peer also carries the part's
  declared endpoint selectors. Where a part is a model and such pods come from a
  second entry of that model, the part has two sets of pods, so a policy on it is
  refused.
- A list the model computes that comes out empty is an empty `from` or `to`,
  which allows every source or destination, as a written one does.
- Refused: a name that is no id of an entry of the model (the name of a
  component of the application is looked up there too), and a policy on a part
  that is a model of more than one part with pods, on one whose pods launcher
  cannot tell, or on one whose pods carry no launcher label. The last would select nothing. Such pods also need the operator's own
  traffic let in, which this rule does not know: write a component of kind
  `networkpolicy` with the operator's labels.
- A component of the application is let in with a rule written on the model's
  component from outside, or with a `podSelector`.

A trait written from outside on a component of a model type, and one that a
`kind: Trait` document writes, mean the whole component and components of the
application, as above.

## NetworkPolicy nulls: null, empty and absent

In a `networkpolicy` peer (`ingress[].from[]` / `egress[].to[]`), `podSelector`,
`namespaceSelector` and `ipBlock` (beside `component`, described above) are
optional objects where **absent and empty are opposite answers**, because that is what `networking.k8s.io/v1` means by them: an
**empty** `namespaceSelector` (`{}`) matches **every** namespace, while an **absent**
one does not constrain namespaces at all — which, for a peer that *also* sets
`podSelector`, leaves it scoped to the policy's own namespace (`k8s.io/api`
`networking/v1/types.go:199-222`).

The "own namespace" reading belongs to that pairing, not to the null on its own. A
peer with **no** selector, no `ipBlock` and no `component` is not a narrow peer:
it names no peer at all, and the type's own summary is that "only certain
combinations of fields are allowed" (`types.go:197-198`). The API server refuses it, so the parser does
too (see [Peer shape](#peer-shape) below). Read a null selector as absence first,
then ask what the peer has left.

An explicit `null` is **absence**, following the contract `oam.IsNullValue` carries
(see [`pkg/oam`](https://pkg.go.dev/github.com/go-kure/launcher/pkg/oam)) — so
`namespaceSelector:` with no value is the same as omitting the key, and never the
same as `namespaceSelector: {}`:

```yaml
from:
  - podSelector: {matchLabels: {role: web}}
    namespaceSelector:            # null -> absent: web pods in the policy's own namespace
  - podSelector: {matchLabels: {role: web}}
    namespaceSelector: {}         # empty -> web pods in EVERY namespace
  - namespaceSelector:            # populated -> every pod in namespaces carrying the label
      matchLabels: {env: prod}
```

This holds for a **typed** nil too — an uninitialized Go map from a lowering rule
that constructs peer properties directly, which a plain type assertion would accept
as an authored empty object and silently widen to every namespace
(go-kure/launcher#430). A `null` `ipBlock` is likewise absent rather than an
`ipBlock: 'cidr' is required` error; a **present** `ipBlock` still requires `cidr`.

A value of the **wrong type** is the third answer, and it is an error rather than a
silent drop — `namespaceSelector: prod`, or a `matchLabels` that is not a mapping,
is rejected as `…: expected object, got string`. Discarding it left the selector
allocated with no labels, and an empty selector matches every namespace, so a
malformed constraint used to widen the peer to the maximum at render time.

An **unrecognized key** is the same answer for the same reason, at every object
depth this parser reads: the rule (`from`/`to`, `ports`), the peer
(`component`, `podSelector`, `namespaceSelector`, `ipBlock`), the selector (`matchLabels`),
the `ipBlock` (`cidr`, `except`) and a `ports` item (`port`, `protocol`). Each is
rejected as `…: unsupported key "…"`, naming the lexicographically first offender
so the diagnostic is the same on every run:

```yaml
from:
  - namespaceSelector:
      matchExpressions: [...]     # rejected: this parser implements matchLabels only
  - ipBlock: {cidr: 10.0.0.0/8, exclude: [10.1.0.0/16]} # rejected: the key is `except`
```

`matchExpressions` is the case worth spelling out: it is a real
`metav1.LabelSelector` field, so a document written against Kubernetes' own schema
used to parse into a selector with **no** labels — which matches every namespace.
A constraint this parser cannot honour must fail, never widen. `endPort` on a
`ports` item is the same case: a real `NetworkPolicyPort` field this parser does
not implement, which accepted silently would render a single port where a **range**
was authored.

The trait's own **top-level** property map — `ingress` and `egress` — is closed one
layer further out, by the engine's schema check rather than by this parser, so a
typo'd `egres` is reported as `unsupported field "egres"` rather than dropped along
with the whole direction it carried. `kurel build` runs that check over the
authored document before transform (`pkg/cmd/kurel/build.go`), and the lowering
fixpoint runs it over every emitted trait (`pkg/oam/lowering.go`). A consumer that
calls `NetworkPolicyHandler.Apply` directly, without either, is the gap tracked in
go-kure/launcher#394.

The same applies one depth further down, to a `matchLabels` **value**. `env:` with
no value is rejected as `…matchLabels: "env" has no value`, and a **composite**
value — a mapping or a list — as `…matchLabels: "env" must be a string, number or
boolean, got …`. Both used to reach `%v` and render `<nil>`, `map[a:1]` or `[x y]`
into a label the API server then refuses, one layer away from the cause. A scalar
still renders as before — `port: 8080` is the label value `"8080"`, and booleans
and every numeric kind a YAML or JSON decoder produces render the same way — but
the result must then pass the content check described under "Label and CIDR
content" below.

The peer **envelope** itself is the one place in this section where a null is an
**error**, not absence:

```yaml
from:
  -                               # null: rejected, `ingress[0].from[0]: expected object`
```

A peer sits in a list, so "absent" has no meaning for it — dropping the element
would silently shrink the rule. This is what an untyped `nil` in that position
always did; the typed nil now agrees with it instead of being accepted as a peer
that names no source at all. An authored `- {}` is present but names no peer
either, and is rejected by the shape rule under [Peer shape](#peer-shape).

The same holds one level up, for an element of the `ingress`/`egress` **rule**
list, where it matters more: a rule with neither `from`/`to` nor `ports` matches
**all** sources on **all** ports, so a silently-accepted null rule widens the
policy to allow-all rather than narrowing it.

```yaml
ingress:
  - {}                            # a present, empty rule: allow-all, authored on purpose
  -                               # null: rejected, `ingress[1]: expected object`
```

A rule's `from`/`to` and `ports` are read the same way, and for the same reason:
each is a **constraint**, so a mistyped one used to be discarded and leave the
rule matching everything on that axis. A null is absence (an absent `from` *is*
the authored allow-all), an authored `[]` is that same value written down, and a
wrong-typed value is an error:

```yaml
ingress:
  - from:                         # null -> absent: this rule allows all sources
    ports: [{port: 8080}]
  - from: web                     # rejected: `ingress[1].from: expected array, got string`
  - frm: [...]                    # rejected: `ingress[2]: unsupported key "frm"`
```

Parsing stops at the first rule that fails, so this document reports the
`ingress[1]` error and never reaches `ingress[2]`; the index in each diagnostic is
the offending rule's own position in the list it was authored in.

`ipBlock.except` behaves the same, one level down, and is the clearest case of the
class: `except` is an **exclusion**, so a dropped one renders a block strictly
wider than the document authored. A mistyped `cidr` now reports itself as mistyped
(`…ipBlock.cidr: expected string, got int`) instead of as missing.

A `ports` item is the last depth. `port` is an int-or-string union, published
as `Types: [integer, string]` (go-kure/launcher#383) like the rolling-update
`maxUnavailable`/`maxSurge` knobs of the workload components, so a value of any
other type — `port: true` — is rejected by property validation before the
parser sees it. It is a declared property (not left to
`AdditionalProperties`), so the schema closes this key set too and a `protcol`
typo is rejected before ever reaching the parser (go-kure/launcher#440 round
3). Both of its fields carry the same rule as everything above:

```yaml
ports:
  - {port: 53, protocol: [UDP]}   # rejected: `…ports[0].protocol: expected string, got []interface {}`
  - {port: 53, protcol: UDP}      # rejected: `…ports[1]: unsupported field "protcol" (allowed: port, protocol)`
  - {port: 80.9}                  # rejected: `…ports[2]: 'port' must be a whole number, got 80.9`
  - {port: 4294967376}            # rejected: `…ports[3]: 'port' 4294967376 is out of range (1-65535)`
```

A wrong-typed `protocol` was **discarded**, and an absent protocol means TCP, so
`protocol: [UDP]` rendered a policy permitting TCP and denying the UDP the document
asked for. A numeric `port` went through a bare `int32(…)` conversion, which
truncates a fractional value and is implementation-defined outside `int32` range:
`80.9` rendered port 80, and `4294967376` also rendered port 80. A null or absent
`protocol` still means TCP, and every integer, float, or string kind a decoder
or a lowering rule can produce is accepted — including a named Go numeric or
string type, matching `matchLabels`' reach (go-kure/launcher#440 rounds 2-3):
a named-port string and a `protocol` assembled as a `corev1.Protocol` both
parse the same as their builtin-typed equivalents.

### Label and CIDR content

Everything above checks **type** and **nullity**. A well-typed value is also
checked for **content**, against the validators the API server applies to a
NetworkPolicy peer's labels and CIDRs, so a label or CIDR that renders is one
the cluster admits (go-kure/launcher#469). The combination of fields a peer
sets is a separate check, under [Peer shape](#peer-shape). The content rules:

- A `matchLabels` **key** must be a qualified name (`app.kubernetes.io/name`), and
  the rendered **value** a valid label value: empty, or at most 63 characters of
  alphanumerics, `-`, `_` and `.`, starting and ending with an alphanumeric. A
  number is checked as rendered, so `1000000.0` (`"1e+06"`), `-1` and `.inf`
  (`"+Inf"`) are rejected, and the diagnostic names the type they were rendered
  from.
- `ipBlock.cidr` and each `except` entry must be a CIDR, and each exception a
  **strict subset** of `cidr`: inside it, with a longer prefix, in the same address
  family. The check follows the pinned Kubernetes minor, where strict CIDR
  validation is on by default (it is from 1.36), so `10.0.0.1/8` (bits set past the prefix),
  `010.0.0.0/8` and an IPv4-mapped IPv6 CIDR are rejected as well. Non-canonical
  IPv6 text such as upper-case hex is still accepted, as it is upstream.

```yaml
from:
  - podSelector: {matchLabels: {size: 1000000.0}}      # rejected: `…matchLabels: "size" has invalid label value "1e+06" (rendered from float64): …`
  - podSelector: {matchLabels: {"bad key": web}}       # rejected: `…matchLabels: invalid label key "bad key": …`
  - ipBlock: {cidr: not-cidr}                          # rejected: `…ipBlock.cidr: invalid CIDR "not-cidr": …`
  - ipBlock: {cidr: 10.0.0.0/8, except: [10.0.0.0/8]}  # rejected: `…ipBlock.except[0]: "10.0.0.0/8" must be a strict subset of cidr "10.0.0.0/8"`
```

Each of these used to render, and fail only when the manifest was applied.

### Peer shape

A peer must name something, and an `ipBlock` stands alone. These are the two
structural rules the API server applies to a peer (`ValidateNetworkPolicyPeer`),
and the parser applies them in the same words, after treating a null
`podSelector`, `namespaceSelector` or `ipBlock` as absent (go-kure/launcher#470).
Each row is shown as if authored on its own:

```yaml
from:
  - {}                                            # rejected: `…: must specify a peer`
  - podSelector:                                  # null -> absent, so no peer is named: rejected the same way
  - ipBlock: {cidr: 10.0.0.0/8}
    podSelector: {matchLabels: {role: web}}       # rejected: `…: may not specify both ipBlock and another peer`
  - podSelector: {}                               # every pod in the policy's own namespace: accepted
  - podSelector: {matchLabels: {role: web}}
    namespaceSelector: {matchLabels: {env: prod}} # the one legal pair: accepted
```

An empty selector (`{}`) counts as set, so `- podSelector: {}` is a peer. A null
selector does not, so an `ipBlock` beside a `podSelector:` with no value is still
legal. Each rejected shape is one where every value is legal on its own, so the
per-field checks above could not see it; both used to render and fail only when
the manifest was applied.

### Null `ingress` / `egress`

The trait's two top-level rule keys are optional individually and **required
jointly** — `at least one of 'ingress' or 'egress' must be specified`. A null reads
as absence *before* that requirement is evaluated, so it cannot satisfy it:

```yaml
ingress:                          # null -> absent, so this document is rejected
```

```yaml
ingress:                          # null -> absent; the policy is the egress rules
egress:
  - to: [...]
```

An **authored empty list** is a different value and still satisfies the requirement:
`ingress: []` means "select this component's pods and permit no ingress", which is a
default-deny somebody asked for. A **typed** nil `ingress` — an uninitialized Go
slice from a lowering rule that builds trait properties directly — used to produce
exactly that policy without anyone asking, because it satisfied the `[]any`
assertion with `ok=true` and a nil slice. An **authored** `ingress:` with no value
never reached that point: it failed the same assertion and reported `'ingress' must
be an array`, a mistyped-key diagnostic for a key that is absent. The two shapes now
agree, and a genuinely non-null value of the wrong type keeps that
`'ingress' must be an array` diagnostic for itself.

### `policyTypes` follows key presence

The rendered `spec.policyTypes` lists a direction when its key is **present** in the
document, not when it has rules. In `networking.k8s.io/v1` a set `policyTypes` is
authoritative: a direction missing from it is not isolated at all. Per direction:

| document | `policyTypes` | rules for that direction |
|---|---|---|
| key absent | not listed | none |
| key null | not listed (null is absence, above) | none |
| key `[]` | **listed** | none — deny all for that direction |
| key with rules | listed | the rules |

```yaml
ingress: []                       # policyTypes: [Ingress, Egress]; no ingress permitted
egress:
  - to:
      - ipBlock: {cidr: 10.0.0.0/8}
```

This used to follow rule count, so the document above rendered `policyTypes:
[Egress]` and left ingress completely open — the opposite of what `ingress: []`
says. A single `ingress: []` with no `egress` hid the defect: it rendered no
`policyTypes` at all, and the API server defaults that to `Ingress`. It now renders
`policyTypes: [Ingress]` explicitly, which enforces the same thing. The same
defaulting made a single `egress: []` isolate **ingress** and leave egress open; it
now renders `policyTypes: [Egress]` (go-kure/launcher#467).

## Auto-synthesized NetworkPolicy

Every integer property is read through `oam.IntegerValue`, so any Go integer kind
(a plain `int32`/`int64` or an unsigned kind from a lowering rule or a Go caller)
renders the same as the `int` a YAML literal decodes to. The value is then
range-checked against its target and refused if it does not fit, never truncated or
wrapped. For routing ports this covers the trait-level `servicePort`, an ingress
`rules[].paths[].port`, and an httproute `rules[].backendRefs[].port`: each must be
1–65535, and an error names the field. A present-but-invalid path or backendRef
`port` used to fall back to the component's port (ingress) or render as-is
(httproute); it is now an error. `externalAuth.forwardBody.maxSize` is 0 to 2147483647 (an `int32`, minimum 0).

Routing traits (`ingress`/`httproute`/`expose`) can surface platform-reserved
`networkPolicy.trafficSources`, which the OAM layer collects to synthesize a
matching `NetworkPolicy` (see [`pkg/oam/netpol`](https://pkg.go.dev/github.com/go-kure/launcher/pkg/oam/netpol)).

A source is a `namespace`, with an optional `podSelector`, or `ciliumEntity: ingress` alone,
Cilium's reserved identity for the traffic of its own Gateways and Ingresses, which no NetworkPolicy
names. For an entity source synthesis writes `{comp}-allow-ingress-entity`, a CiliumNetworkPolicy
with `fromEntities: [ingress]`, on the same pods and ports as the `NetworkPolicy` it writes for a
namespace source, retargeted and external backends included (`{service}-allow-ingress-entity`).

When a routing trait's `backendRefs` (httproute) or path `backend` (ingress) names a **separate**
in-bundle backend Service rather than the exposing component's own, the synthesized
`{comp}-allow-ingress-traffic` allow is **retargeted onto the backend component's pods** + the
backendRef port — so router→backend traffic is allowed under a namespace default-deny. The backend
Service name is resolved to a sibling OAM component in the same bundle (a component's Service name
is its `BackendServiceName()` when it declares one, else its component name); a backendRef that
resolves to no in-bundle component is **left authored**. Resolution assumes the sibling's Service
port equals its container port, which holds for all builtin components (e.g. webservice sets
`TargetPort == Port`).

The same holds for a trait-level `serviceName` (with `servicePort`) that names a Service the
routing component does not own: every path/backendRef that names no backend of its own routes there,
and synthesis treats it as an external backend. The allow is retargeted onto the component that owns
that Service, on `servicePort`, and the routing component gets none. When no component owns it, it
takes the bare-external-Service path below and — since a trait-level Service carries no
`backendSelector` — stays authored. "Own" is the Service of the component the trait runs on (its
`BackendServiceName()`, else its component name). A route to that Service (`servicePort` without
`serviceName`, or a `serviceName` equal to it) is allowed on the pods of whichever component owns
that Service: the routing component when it does, otherwise the owner, on the owner's target
ports (go-kure/launcher#1157). A route that names a Service the routing component owns under a
different name is allowed on the routing component's pods, not skipped.

A backend that names a **bare external Service** (no owning OAM component in the bundle) cannot be
resolved to a selector by name. To synthesize an allow for it, add an explicit authorable
`backendSelector` (matchLabels only) beside the backend reference —
`rules[].paths[].backendSelector` (ingress/expose) or `rules[].backendRefs[].backendSelector`
(httproute):

```yaml
paths:
  - path: /
    backend: external-svc      # a Service with no OAM component
    port: 8081
    backendSelector:
      matchLabels:
        app.kubernetes.io/name: external
```

This emits a `{service}-allow-ingress-traffic` policy in the router's namespace selecting the
backend's pods on the backend ports. Without a `backendSelector`, an external backend stays authored
(no selector is ever inferred from the Service name). A `backendSelector` on a self/implicit backend
is rejected (it could never take effect), and a `backendSelector` on a ref that resolves to a
sibling component is ignored (component-label retargeting wins). Same-namespace only.

Where each of these routes lands, resolved through the same lookups, is reported by
`Transformer.RoutedBackends` (see `site/content/api-reference/oam/pipeline.md`): the Service a route names, the component
that owns it, the pods it selects, and whether the Service has each routed port. The traits'
route-to-own-Service name (`BackendServiceName()`, else the application's name) is the `Service`
it reports for a route to the component's own Service.

### Null `trafficSources` and `matchLabels`

`networkPolicy.trafficSources` is required once `networkPolicy` is present, and
`trafficSources: []`, which only a lowering rule can write, switches synthesis off; a
class that states no `trafficFrom` adds none. A `null`
is **not** `[]`: it is rejected (`expected array, got null`), whatever its Go shape. A
**typed** nil list from a lowering rule used to take the `[]` opt-out path and disable
synthesis with no diagnostic, where an authored null was already an error
(go-kure/launcher#468).

`matchLabels` is likewise required in every matchLabels-only selector parsed here — a
traffic source's `podSelector` and a routing trait's `backendSelector`. A null
`matchLabels` is rejected (`expected object, got null`). In a `podSelector` a typed nil
map used to pass the presence check and render an empty selector, which matches every
pod; a `backendSelector` already refused it, as an empty `matchLabels`.

### Validating `trafficSources` before lowering

`traits.ValidateTrafficSources(props)` runs the checks above on a routing trait's
merged properties without rendering, so a caller that validates an application
before lowering can refuse a malformed entry at submit time
(go-kure/launcher#997). It returns nil when `networkPolicy` is absent, and
otherwise the same refusal the trait raises when it renders, as an
`*errors.ValidationError` for the first refused value. Its `Field` is the deepest
of `networkPolicy`, `networkPolicy.trafficSources`,
`networkPolicy.trafficSources[i]`, `networkPolicy.trafficSources[i].namespace`,
`networkPolicy.trafficSources[i].podSelector` and
`networkPolicy.trafficSources[i].ciliumEntity` that holds that value: an
unsupported key is reported at the object that holds it, a `ciliumEntity` other
than `ingress`, or one beside another key, at `ciliumEntity`, and anything wrong
inside a `podSelector` (an unsupported key, a missing, null or non-object
`matchLabels`, a non-string label value) at the `podSelector`. The message
names the inner key or label. The error names no component; the caller
attaches the one it is checking.

## Extending

Custom traits implement `oam.TraitHandler` (`CanHandle` + `Apply`). One that takes a class
of the Cluster Profile declares a `class` property, and implements `TraitRequiredClass` where it
cannot do without one. A trait that
needs to expand into one or more OTHER traits (or components/policies) before any
handler runs — rather than building a resource itself — implements
`oam.TraitLoweringRule` (`TraitType` + `LowerTrait`) instead, registered via
`RegisterTraitLowering`; `expose` (`expose_rule.go`, above) is the built-in example.
See the [OAM model](https://pkg.go.dev/github.com/go-kure/launcher/pkg/oam)'s Lowering
section for the full mechanism (registration, the fixpoint, and
`PropertySchemaProvider` enforcement). Work a lowering rule must
do after the environment policy, which no author should write, is not a trait: the
rule attaches a post-policy step to the component it emits
(`oam.Component.AfterPolicy`, in the same Lowering section).

See [pkg.go.dev](https://pkg.go.dev/github.com/go-kure/launcher/pkg/oam/builtin/traits)
for the full config-field reference, the [OAM model](https://pkg.go.dev/github.com/go-kure/launcher/pkg/oam)
for the interfaces, and `pkg/kurel/testdata/applications/`
for `Application` documents.

## Pod-spec traits on a component without a workload

Four traits write to a pod spec: `security-context`, a `configmap` with a
`mountPath`, a `pvc` with a `mountPath`, and an `external-secret` with `envFrom`
or a `mountPath`. All four
read one list of workloads (`workloadPodSpec`, `workload_target.go`): a
Deployment, StatefulSet, DaemonSet, ReplicaSet, ReplicationController, Job,
CronJob or Pod, as a typed object. That is one a launcher kind builds, a
`manifests` source yields or a `helmtemplate` chart renders.

A component may generate none of these: a `service`, a `helmrelease` (Helm
creates the pods in the cluster), a custom resource a controller turns into
pods, a `podtemplate` (stored, never run), a ReplicationController without a
`template`, and every `passthrough` object. A Deployment passed through is one
of them too: `passthrough` emits its object as written, unstructured, and no
trait looks into it.

On such a component (go-kure/launcher#794, item 14):

- A `configmap` or `pvc` trait's `mountPath`, an `external-secret` trait's
  `envFrom` and `mountPath`, and a `secret` trait's `env` and `file` are refused at
  generation.
- `security-context` is refused when it carries any of `runAsNonRoot`,
  `allowPrivilegeEscalation`, `readOnlyRootFilesystem`, `runAsUser`,
  `runAsGroup` or `fsGroup`: each is a write to a pod spec, and there is none.
- `security-context` with `psaLevel` alone is accepted and writes nothing.
  `psaLevel` on such a component is a declaration only: the build writes no
  security context for it, and whoever applies admission labels reads the level
  from the document.

The refusal names the trait, the component and the properties that nothing
would apply, for example:

```
security-context: component "api" generates no workload the trait can act on, so runAsUser and fsGroup apply to nothing; the trait writes to the pod spec of a Deployment, StatefulSet, DaemonSet, ReplicaSet, ReplicationController, Job, CronJob or Pod that a launcher kind builds, a manifests source yields or a helmtemplate chart renders, and an object passed through as raw, unstructured output (passthrough) is not inspected; psaLevel alone is accepted on such a component, as a declaration of the level it requires
```

A component that generates a workload next to other objects (a `manifests`
source holding a Deployment and a Service, a chart) is not refused. Each trait
writes the workload it names, or the component's only workload, and leaves the
component's other objects as they are, an object it does not read included. A
component that builds several workloads (a chart with a Deployment and a Job)
refuses a trait that asks for a pod write and names none, and lists the real names.
A trait that asks for none (a ConfigMap, claim or ExternalSecret with no
`mountPath` or `envFrom`, `metadata` with object `labels` or `annotations` only) writes no pod and
needs no name.

**Pre-GA output change** (go-kure/launcher#2023): `configmap`, `external-secret`,
`security-context`, `metadata` and `topology-spread` used to write every workload
they found, and the two mount traits wrote the first container. A document that
used one of them for a pod write with no name on a component that builds several
workloads is now refused, and so is `mountPath` or `envFrom` with no `container` on a component
that is not a `webservice` or a `worker`, whatever its container count; name the
workload and the container. There is no compatibility path.

**Pre-GA tightening** (go-kure/launcher#794, item 14): a document that set one
of the six pod-spec properties of `security-context` on a component without a
workload used to build, with the property applied to nothing, and is now
refused. `psaLevel` alone builds as before. The two mount refusals existed
already; only their wording changed.

## The pod check after each trait

A trait that writes a pod does it in a decorator that replaces the component's config (`configmap`,
`external-secret`, `metadata`, `security-context`, `topology-spread`), so the pod changes only when the
decorator's `Generate` runs, after every policy gate of the component ran. So when an application whose traits
replaced its config generates (go-kure/launcher#102), the engine generates the objects of the component's own config
first, as the baseline, and holds what the traits added or changed in the pod of each typed workload
(`workloadRefs`) to the gates the component's own entries meet: registries, privileged, capabilities, host
namespaces, host paths and the other volume sources, and the cpu and memory maxima
(`components.EnforcePodSpecGates`). Header credentials in a probe or lifecycle hook are read only in a container a
trait added (`components.EnforcePodSpecHeaderCredentials`), because a chart's rendered pod is not held to that gate
and a trait that only mounts into a chart's container did not write the probe. The check runs on the objects the
application emits, in `ownedConfig.Generate` and, for each member, in a sibling group's `Generate`, so it sees the
configs after every step of the transform and the refusal is the generation's. A decorating trait applied to the
sub-application of another trait is recorded and checked the same way.

- **The pod read is the one the application emits.** A pod an earlier trait wrote and a later trait corrected is not
  deployed, so it is not refused; the refusal is the emitted pod's own, and it names the first trait after which that
  same refusal holds. The check returns one refusal at a time, so where an earlier trait wrote two refusals and a
  later one fixed only the first, the remaining one is named for the later trait.

- **The refusal names the trait and its document.** The `*oam.ViolationError` of the gate's refusal class reads
  `component "web": trait "podwriter" on component "web", emitted by lowering rule <rule> for <component>: <the gate's
  refusal>`. A trait the author wrote names the trait and the component alone; a trait lowered from another
  component's document names that component too (`authored on …`). When several traits ran, the engine finds the
  first one after which the refusal holds by generating the configs in order; that generation happens only on a
  refusal. The gate's own path names the kind and the workload's place among the component's workloads
  (`Deployment 1`), never the object's name: a chart can derive that name from a secret value.
- **One registration.** `oam.RegisterPodCheck` installs the check from this package's `init`, so a consumer that
  links the built-in traits has it, and a second registration panics. It is a gate: one a consumer had to remember
  to install would fail open for the one that forgot.
- **No defaults, and two rules for a container a trait added.** The check applies none of the policy defaults a
  component's own containers get; a resource over the maximum is refused. For each container or init container the
  trait added (not one it only changed, and none of a chart's own) it also holds two things the component meets in its
  parse and defaults: the image to the policy's reference level (`oam.CheckImageReference` at
  `oam.ImageReferenceLevelOf`, a plain error with no class, since the component's own is one), and a cpu limit where
  the policy defaults one, refused as `oam.RefusalResourceDefaultLimit` with "set resources.limits.cpu"
  (`checkAddedContainers`). A trait's `Apply` gets no policy, so the trait parses the entry at level `any` and leaves
  both to this check. The memory limit needs no such rule: the component's own build always writes one.
- **A component's own failure is the generation's.** The baseline is generated before the real objects, so a
  `Generate` that fails there fails the generation with its own error, and a source that fails once and then
  succeeds never lets a pod through unread.
- **Cost.** An application whose traits replaced its config generates its component's own objects once more on each
  generation, and a refusal generates the layers in order until the first match. An application with no such trait pays nothing.
- **Built-in traits are not refused.** The built-in traits write a volume, a mount, an `envFrom`, labels, topology
  spread constraints and security context fields, none of which a gate refuses. A test builds a component that
  carries all five under a policy that forbids explicit secrets, other registries, privileged containers and hostPath
  volumes. A document that asks a consumer's own trait for a refused entry is refused.
- **Not covered.** A component whose `Generate` keeps the objects it returns, with a trait that changes them in
  place: each generation then starts from objects an earlier one, the transform's own included, may have changed, so
  the baseline can already hold the trait's change and the check sees none. The built-in components return new
  objects on each generation (a chart render and a manifests source copy theirs, the kinds and `passthrough` build
  theirs), and a test edits a generated container in place under `deployment` and `webservice` and is refused on every
  generation. A trait that changes the config it was given in place and does not replace it is not recorded. A
  source whose content, and not only its success, changes between the baseline and the real generation is held by
  the component's own generation-time policy, not by this check. The pods of a definition kind or of a `passthrough`
  object are not read (`workloadRefs` reads typed workloads).

## Target fields: `workload` and `container`

The author's reference for the five traits that change a component's own workload (`env`, `env-from`, `volume`,
`sidecar`, `init-container`) is `site/content/api-reference/oam/workload-traits.md`, with one example of each and
`examples/redis-trait` for a trait document that asks for a `sidecar`. This README holds the properties and the
checks.

The traits that write into one workload's pod name their target with two properties
(go-kure/launcher#102). The shared code is `target.go`: `parseTargets` reads the properties in `Apply`, and `resolve`
finds the pods and containers in the `Generate` of the trait's decorator, after the inner config generated. Two groups
of traits call it. The `env`, `env-from`, `volume`, `sidecar` and `init-container` traits carry one entry and write it
where the target says (see [The env and env-from traits](#the-env-and-env-from-traits), [The volume trait](#the-volume-trait) and
[The sidecar and init-container traits](#the-sidecar-and-init-container-traits)). The six other traits that write into
a pod name their target too: `configmap`, `pvc` and `external-secret` take `workload` and `container`; `security-context`
(every container of the pod), `metadata` (the pod template only, never the object metadata) and `topology-spread`
(Deployments only) take `workload` (go-kure/launcher#2023). Each trait documents its own properties. A target on the
second group reaches only the pod write: the ConfigMap, the claim and the ExternalSecret are built as before, and `labels` and
`annotations` of `metadata` still go on every object.

- **`workload`** is `<Kind>/<name>`, such as `Deployment/shop`. The kind is the Go type of the object (`Deployment`,
  `StatefulSet`, `DaemonSet`, `ReplicaSet`, `ReplicationController`, `Job`, `CronJob`, `Pod`), written as it is, so
  `deployment/shop` names nothing. It may be left out only when the component builds exactly one workload; with more,
  the refusal lists them.
- **`container`** is a container name. A name matches the pod's containers and its init containers together, because a
  pod's container names are unique across both. It may be left out only on a `webservice` or a `worker`, where it means
  the main container, the regular container named after the component (an init container of that name is not it). On
  every other component type a trait that takes a `container` refuses it left out, even where the pod has one
  container, and the refusal lists the pod's containers. A trait that takes no `container` (it adds a container, as
  `sidecar` does) has no such rule.
- **Each is one name or a list.** A list of workloads and a list of containers mean every listed container in every
  listed workload, in the order written; a workload that lacks one of them is refused, naming it. A name used twice in
  one list is refused, so a typo is not read as a second target.
- **A name that does not exist is refused with the real ones listed**, for a workload, a container and the main
  container alike. Nothing is chosen by position: there is no "the first container" and no "the last workload".
- **A chart that renames a workload between versions** is refused the same way, with the names the chart version in
  use renders. Name the workload as that version renders it; a document may pass the name in as an input
  (`Deployment/${ inputs.x }`), which is resolved before the target is read. On a `helmtemplate` component with
  `secretValues` set, the engine withholds a trait's refusal because it can quote a rendered object,
  so the real names are not listed there. Render the chart with placeholder values in `values` to read its names; a chart
  that derives a workload name from a `secretValues` entry may render a different name that way.

## The env and env-from traits

Each trait carries one entry of the component's own `env` or `envFrom` property and writes it into each container its
`workload` and `container` properties name (go-kure/launcher#102; the target rules are in the section above). Several
entries are several traits. The entry is read by the component's own parser, so `value` with `valueFrom` is refused
here as it is there, and a typo in a key is refused by name. The trait type is `env-from`, hyphenated like every
multi-word trait type, while the component's property stays `envFrom`.

- **`env`** takes `name` (required) and `value` or `valueFrom`, with the sources `secretKeyRef`, `configMapKeyRef`,
  `fieldRef` and `resourceFieldRef`. Each trait holds its properties to its published schema in `Apply`
  (`oam.ValidateTraitProperties`), also when a Go caller or a lowering rule built them, which the document
  check never saw: a value of the wrong type, or a key the schema does not declare (such as `optional`
  beside `secretKeyRef`), is refused by name and never dropped or built as an empty variable, and a string type of
  its own is read as a string. `valueFrom.fileKeyRef` is refused at every Kubernetes version, because the trait
  would have to check the volume the file is read from; set it on the component. The entry is appended after the
  container's own variables.
- **A variable is set once.** A name the container already has is refused, whether a launcher kind, a `manifests`
  source or a chart built it, or an earlier `env` trait wrote it. The refusal names both writers ("the component" or
  "an earlier env trait", and "this env trait") with the container and workload, in either order of the traits, and
  never a value. The component's own `env` still accepts a repeated name; only the trait adds the rule. The check reads
  the names of the container's typed `env`. The same name in two different containers is fine.
- **`env-from`** takes `prefix` and exactly one of `configMapRef` and `secretRef`, and appends the entry to the
  container's `envFrom`. It makes no collision check: the keys of a ConfigMap or Secret are not known when the document
  is built, and Kubernetes lets an explicit `env` variable win over an imported key of the same name.
- **No policy defaults.** Neither trait adds a container, `Apply` gets no policy, and the pod check applies none; the
  one default the policy fills is a resource limit, which these traits never touch. Neither trait declares a bound:
  the environment policy reads no value of an env entry.
- **Who wrote a variable** is recorded by the traits themselves: each `env` trait reports its variable through a
  forward on `decoratorBase` (`EnvWriters`), so a later trait finds the earlier ones in its own config chain, including
  through a layout-augmenting wrapper.
- **Not covered.** A source whose `Generate` keeps the objects it returns would show a trait its own earlier write on
  the second generation and refuse it, as the pod check's "Not covered" says; the built-in components return new
  objects. A document with a bad entry fails in `Apply`, before any object exists.

## The volume trait

The trait carries one entry of the component's own `volumes` property and adds it to each workload its `workload`
property names (go-kure/launcher#102; the target rules are in the section above): the volume once to the pod, and a
mount of it in each container its `container` property names, init containers included. Several volumes are several
traits. The entry is read by the component's own parser, so the keys of a source mean what they mean on a component,
and a typo in a key is refused by name. Its properties are held to the trait's published schema in `Apply`
(`oam.ValidateTraitProperties`); `mountPath` is required (checked in `Apply`, after
the refusals of a `pvc` volume). A property written as null counts as absent. The schema is
the component's entry, so it declares the keys of every source and the fields below them.

- **A volume is added once.** A name the pod already has is refused, whether a volume, a raw block device, a mount in the
  first container or, on a StatefulSet, a claim template of that StatefulSet; a claim template of a StatefulSet the trait
  does not name never blocks it. A mount path a named container already uses is refused, however it is spelled, checked in each
  named container and not only the first. Both refusals name the property to change. A `Bidirectional` mount in a container that is not
  `privileged` is refused at that container.
- **A `pvc` volume mounts an existing claim** named by `claimName`; the trait generates none. `accessModes` states the
  claim's modes, `ReadWriteOnce` when left out (reported as `volume.accessModes`). A claim that asks for `ReadWriteOnce`
  or `ReadWriteOncePod` and not for `ReadWriteMany` holds every Deployment it is mounted into to one pod, as the `pvc`
  trait's `mountPath` does: more than one replica and a written rolling update are refused, naming the claim and the way
  out (`accessModes: [ReadWriteMany]`), an unwritten strategy is set to `Recreate` (`volume.strategy.type`), and
  `scaler` refuses a `maxReplicas` above 1, whichever of the two traits is listed first. The rule holds for the
  Deployment of a `deployment` component too, which has none for a claim of its own `volumes`.
- **Refused for a `pvc` volume:** one without `claimName` (the `pvc` trait with `mountPath` creates a claim and mounts
  it); a raw block device (`devicePath`, `volumeMode: Block`); a claim that the named pod already attaches as a device or
  that the component generates in that mode; and `size`, `storageClass` and `claimObjectName`, which the component's
  parser refuses beside `claimName`. The mode of any other claim, a `pvc` trait's included, is not seen. The keys the
  trait does not support stay declared, as not supported, so a document that writes one reaches its refusal.
- **`image` is refused by name, and that is decided, not missed.** The policy holds an image volume's reference to its
  image reference level (`oam.ImageReferencePolicy`), and a trait's `Apply` gets no policy, so the check the component
  makes would be skipped. Set an `image` volume on the component. The registry allowlist in the volume source gate
  checks image volumes only, so no source this trait admits meets it.
- **The source is held to the policy by the pod check.** The check after the trait runs the component's own volume
  source gate (`enforceVolumeSourcePolicy`, through `EnforcePodSpecGates`) on the pod: a `hostPath` volume is refused
  unless the policy allows it, and the storage of an `ephemeral` volume is held to the storage maximum (`pod_check.go`).
  The trait declares those two bounds, `type` (hostPath) and `ephemeral` (storage maximum), with rows in
  `registry/bounded_by_test.go`.
- **No policy defaults.** A volume adds no container, `Apply` gets no policy, and the pod check applies none.
- **Not covered.** The workload kinds are those of `workloadPodSpec`; a pod of a custom kind or a `passthrough` object is
  not read. A document with a bad entry fails in `Apply`, before any object exists, and a collision at `Generate`,
  before the pod is changed.

## The sidecar and init-container traits

Each trait carries one entry of the component's own `sidecars` or `initContainers` property and adds the container
it builds to the pod of each workload its `workload` property names (go-kure/launcher#102; the target rules are in
[Target fields](#target-fields-workload-and-container)). They take no `container`: the container is what they add,
and a document that writes one is refused as an unknown property. The entry is read and built by the component's own
code (`components.ParseSidecarEntry`, `ParseInitContainerEntry`), so a key means what it means on a component and a
typo is refused by name. Several containers are several traits. The type of the second is `init-container`, a
trait type being an identity label (lowercase letters, digits and hyphens); the component's property keeps the name
`initContainers`.

- **What the component checks across the pod, the trait checks again** against the pod of each workload, before any
  pod is written: a container name already used by a container or init container (a chart's, the component's or an
  earlier trait's), a port name another container declares, and a volume used in the wrong mode (a Block volume
  mounted, or a device naming a volume that is not Block or that no volume declares). The text is the component's. A
  volume's mode is read from the objects the component built: a volume a container attaches as a device, a claim it
  generated (in the namespace of the pod), an ephemeral volume's template, and last a StatefulSet's claim template,
  which replaces a pod volume of the same name. A claim that is not among those objects, one the component only
  references or a `pvc` trait's, counts as a filesystem where a container of the pod mounts it; where none does, this
  build does not see its mode, and a mount or device naming it is not checked. The checks the component makes on its assembled pod run on the
  pod with the container added (`components.CheckPodWithAddedContainer`): an `os` field the pod's os does not take, a
  resize policy a `Never` pod refuses, a lifecycle sleep longer than the grace period, and a `runAsUser` of 0 under
  `runAsNonRoot`.
- **A Job or a CronJob refuses a regular sidecar.** A container that never exits keeps the Job from completing, and the
  trait cannot know whether the image exits. The refusal names the alternative: an `init-container` trait with
  `restartPolicy: Always`, a native sidecar, which Kubernetes stops when the pod's regular containers finish (on by
  default since Kubernetes 1.29; the component's parser applies no version gate to it). `init-container` takes every
  kind of workload, a regular init container and a native sidecar alike. A bare Pod takes a regular sidecar.
- **`unlimited` and `fileKeyRef` are refused by name.** A limit written `unlimited` leaves the built container with no
  limit for the pod check to compare with a maximum, and `fileKeyRef` reads a file from a volume the trait would have to
  check. Set either on the component. Both keys stay declared, so a document that writes one reaches that refusal, and
  the published schema describes each as not supported in a trait.
- **No policy defaults, and what holds the container instead.** `Apply` gets no policy, so the container takes none
  (the component's own intrinsic fills, a cpu and memory request and a memory limit, are built as for its own
  sidecars). The pod check after the trait holds it to every gate a component's container meets (registry,
  privileged, capabilities, the cpu and memory maxima, a credential header in a probe) and to the two rules above for
  a container a trait added: the image reference level of the policy, and a cpu limit where the policy defaults one. A
  container with no cpu limit, or a zero one (which the kubelet turns into no cap), under such a policy is refused
  with `resources.limits.cpu` named, so a trait is not a
  way to run a container without the limit the component's own would get.
- **Fills.** A port's `protocol` the entry leaves out is `TCP`, and the build adds the cpu and memory requests and
  the memory limit the entry leaves out; each is reported as a fill at its path in the entry (`ports[0].protocol`,
  `resources.requests.cpu`, `resources.requests.memory`, `resources.limits.memory`), as the component reports them
  for its own sidecars (`BuiltinDefaults`).
- **Bounds.** The trait declares the classes the component declares for the entry (`components.ContainerEntryBounds`),
  but for the request above the policy's default limit, which a trait does not apply: the class
  `resource-default-limit` sits on `resources.limits.cpu` instead. Rows are in `registry/bounded_by_test.go`.
- **Not covered.** A HostProcess container the policy allows, in a pod of others, is refused by the API server and not
  by the build; the component's own refuses it. The workload kinds are those of `workloadPodSpec`.

## The security-context trait on a Windows pod

`security-context` writes its profile at `Generate` time, after the component
has already produced the pod template, so it is the last writer of every
`SecurityContext` in the pod. When that template declares `os.name: windows`
(the pod-level `os` property on any workload kind), Kubernetes rejects a pod
carrying `seccompProfile`, `capabilities`, `allowPrivilegeEscalation`,
`readOnlyRootFilesystem`, `runAsUser`, `runAsGroup` or `fsGroup`, so the trait
writes at most `runAsNonRoot`, in the pod's context and in each container's:
where the trait's property is set, or at `restricted`. What the component
authored stays. The component's own `os` validation cannot cover this
— it runs before the decorator. The `psaLevel` check on a Windows pod skips
exactly the three restricted controls that upstream Pod Security Admission
exempts a Windows pod from: `seccompProfile` (required, and at `restricted`
the `Unconfined` refusal too), `capabilities` (drop `ALL` and the add list) and
`allowPrivilegeEscalation`. Every other control applies to it: SELinux options,
AppArmor, sysctls, `procMount`, `privileged`, `hostProcess`, `runAsUser: 0`, and
at `baseline` the `Unconfined` seccomp refusal and the `capabilities.add` list
(go-kure/launcher#1191). An override the author set
*explicitly* that Windows forbids is an error rather than a silent drop, so a
Windows workload asking for `fsGroup` fails at `Generate` instead of emitting a
manifest the API server refuses.

### What the report holds for it

`TransformWithProvenance` reports the properties the profile fills as `builtin` under the
trait, with the ref `security-context.<property>`: `runAsNonRoot`, `allowPrivilegeEscalation`
and `readOnlyRootFilesystem`, at `psaLevel: restricted` only. A property is reported when
the trait did not set it and the workload had none of its own: for `runAsNonRoot`, the
pod or any container, init container included, had none; for the other two, any container
did. The workload's own values are read from the objects the inner config generates, so
they include what a trait applied earlier wrote. `baseline` and `privileged` add nothing,
a Windows pod is filled for `runAsNonRoot` only, and a document the trait refuses reports
nothing. The seccomp profile and `capabilities.drop` the profile also writes have no
property of the trait and are not reported. As for `topology-spread`, the report is read
once every trait has applied and generates the component's objects once more (the render
or the fetch of a `helmtemplate` or `manifests` URL source then runs during a report
call), and it changes nothing the transform produces. Observed in the probes of
`pkg/oam/builtin/probe`: for `readOnlyRootFilesystem` the probe shows that authoring `true`
gives the fill's objects and `false` changes them. The opposite value of the other two is
refused at `restricted`, so their probe rows state a source only, and a registry test holds
the objects of the three authored values equal to the fill's.

## The topology-spread trait

`topology-spread` makes launcher's default spread opinion available on a kind
that carries none of its own. `webservice` and `worker` apply that opinion from
their `topologySpread` property; `deployment` does not (it takes the upstream spec,
go-kure/launcher#1629), and without this trait the only way to spread a `deployment`
is to author `template.spec.topologySpreadConstraints`. The trait and the two role kinds share one
definition, `components.BuildTopologySpreadConstraints`, so the output is
identical. The trait takes one property, `workload` (`Deployment/<name>`, or a list): with it the
trait writes the Deployments named, without it the component's only workload; a component that
builds several workloads refuses the trait with no `workload`, and a named workload that is not a
Deployment is refused (go-kure/launcher#2023). `worker` and `webservice` go further and apply their opinion through
this very trait: their component lowering rules (`components.WorkerRule` and
`components.WebserviceRule`, go-kure/launcher#280) emit a `role-deployment` and,
unless `topologySpread: false`, attach a synthesized `topology-spread` in front
of its authored traits, so it is the innermost decorator — where the former
handlers applied the constraints. An authored `topology-spread` on either
therefore meets the "no merging" rule below exactly as it did before.

| effective replicas | constraints |
|---|---|
| 1 (or unset) | none |
| 2 | `kubernetes.io/hostname`, `maxSkew: 1`, `DoNotSchedule` |
| 3 or more | the above, plus `topology.kubernetes.io/zone`, `maxSkew: 1`, `ScheduleAnyway` |

Under a `scaler` a launcher-built Deployment is built without `spec.replicas`
(go-kure/launcher#1179); an adopted one keeps its own, which is then ignored.
Either way the trait counts the pods the scaler always keeps: the scaler's
`minReplicas`, after the environment policy ran. The count is the same in
either trait order. A `scaler` that scales another Deployment does not
count. At a `minReplicas` of 1 the trait applies no constraints.

Each constraint's `labelSelector` is a copy of the Deployment's own
`spec.selector.matchLabels` with the selector labels added (the latter alone
for `webservice` and `worker`; for a `deployment` also what its author wrote, and
for a `manifests` Deployment what the manifest declares), so a constraint counts
this component's pods and no other application's (go-kure/launcher#2075).
Outside a transform (a handler and the trait called directly) the copy is the
`matchLabels` alone: nothing puts the selector labels on such a manifest's pods.

Without a `scaler` that scales the Deployment (matched by name and namespace,
as above), the replica count is the one the generated Deployment carries,
which is the count **after** the environment policy ran: the transformer
applies the policy to the component before any trait, and the decorator reads
the object at `Generate` time. A document that authors no `replicas` under a
policy defaulting to 3 therefore gets both constraints, the same as a `worker`
would. Under a `scaler` the count is the scaler's `minReplicas` instead (the
paragraph above): the policy default does not reach the Deployment, and the
HPA's live replica count is never read. A policy default of 3 with a
`minReplicas` of 1 gives no constraints.

The trait is strict in four ways, each an error at build time:

- **One property, `workload`.** Any other key under the trait is refused by name.
- **No merging.** A Deployment that already has `topologySpreadConstraints` is
  refused rather than merged, whatever put them there: `template.spec.topologySpreadConstraints`
  on a `deployment`, or the `topologySpread` default of `webservice`/`worker` at 2
  or more replicas (the `scaler`'s `minReplicas` when the component has one).
  The same holds for `topologySpreadConstraints` authored on a role kind
  (go-kure/launcher#1473): set `topologySpread: false` to own the constraints,
  or to use the trait instead. At one replica, or a `minReplicas` of 1, the
  role kinds' own default produces no constraints, so it conflicts with
  nothing; authored constraints conflict at any replica count.
- **Reported as a fill.** `TransformWithProvenance` reports the constraints the trait
  writes as `builtin` under the trait, at `topologySpreadConstraints` (ref
  `topology-spread.topologySpreadConstraints`), for a Deployment that gets some: nothing at one
  replica or fewer, and nothing where the trait is refused. The report is read once every
  trait of the document has applied, because the count can come from a scaler applied
  after this trait. It decides with the function `Generate` uses, so the report and the
  object cannot disagree, and it changes nothing the transform produces. To decide it, the
  report generates the component's objects once more, so on a `helmtemplate` chart or a
  `manifests` URL source the render or the fetch runs during a report call, not only when the
  consumer generates; the config caches the result and a failure reports nothing. Observed in
  the probes of `pkg/oam/builtin/probe`.
- **A typed Deployment is required.** The trait acts on the typed Deployment
  objects a component's `Generate` returns: the one `deployment`, `webservice`
  or `worker` builds, and any `apps/v1` Deployment in a `manifests` source or
  in the render of a `helmtemplate` chart, which is decoded into that type. A
  component whose output contains none (`statefulset`, `daemonset`, a
  `manifests` source or a chart without a Deployment, …) fails, rather than
  carrying a trait that does nothing. A Deployment passed through as raw,
  unstructured output — a `passthrough` object — is not inspected, as for the
  other Deployment-decorating traits, so such a component fails the same way.
- **A `matchLabels` selector is required.** A Deployment whose selector is
  missing, has no `matchLabels`, or also carries `matchExpressions` is refused,
  since the spread selector could not select exactly its pods. The check runs
  at every replica count, including 1 and unset where no constraint would be
  written, so a document does not build in one environment and fail in
  another whose policy raises the count. `webservice` and
  `worker` always select on the selector labels; a `deployment` selects on what its
  author wrote, or on those where its author wrote none, and a
  `manifests` Deployment can declare any selector. A `deployment` or `manifests`
  selector is refused when it does not meet this rule.

## The disruption trait

`disruption` gives a workload a PodDisruptionBudget without an autoscaler. The
`scaler` trait also generates one, but only with `enablePDB: true`, only beside
its HorizontalPodAutoscaler, and only as `minAvailable: 50%`. `disruption` takes
the budget from the author and works on `statefulset`, as `scaler` does.

```yaml
traits:
  - type: disruption
    properties:
      maxUnavailable: "25%"
```

- **The budget is a required choice.** Set `minAvailable` or `maxUnavailable`,
  never both and never neither: there is no default, because a default would be
  a silent decision about how many pods may go. Each takes a whole number from 0
  or a percentage string from `"0%"` to `"100%"`. `maxUnavailable: 0` allows no
  voluntary eviction.
- **Strict properties.** `unhealthyPodEvictionPolicy` (`IfHealthyBudget` or
  `AlwaysAllow`) and `pdbName` are the only others. An unknown key is refused by
  name.
- **The selector** is the component's application, component and part labels
  (`Trait.PartSelectorLabels`), which the component handlers put on the pod
  template, so it matches a Deployment, a StatefulSet and the Deployment a
  `webservice` or `worker` lowers to, and no other part of the component. It is
  not configurable.
- **One budget per component.** A `scaler` with `enablePDB: true` and a
  `disruption` trait on the same component both generate a PodDisruptionBudget,
  so the component is refused: the error names `enablePDB` and `disruption` and
  says to drop one. A `scaler` without `enablePDB` beside `disruption` is the
  usual HPA-plus-budget case and is allowed. The check runs when the budget is
  generated, when every application and every merged property is final. A
  consumer decorator that wraps the scaler's config without implementing
  `oam.ConfigWrapper` hides `enablePDB` from it; the conflict is then not seen
  and both budgets are emitted when their names differ.
- **The config is checked again at generation** (go-kure/launcher#1278), as the
  `scaler`'s is: a `DisruptionConfig` built by hand, or changed after it was
  parsed, is refused for the same reasons and in the same words as the
  properties (no budget, both budgets, a count or percentage out of range, an
  unknown `unhealthyPodEvictionPolicy`, a `pdbName` that is not a DNS-1123
  subdomain). The name checked is the one generation uses: `PDBName`, else the
  default `<component>-pdb`. A config built by hand carries no component name,
  so it must set `PDBName`: the default it would fall back to, `-pdb`, is refused.
- **Not covered.** DaemonSet, Job and CronJob are refused as host components, and
  one budget across several components is not expressible. The scaler's fixed
  50% budget is unchanged.

## The monitoring trait

`monitoring` writes the VictoriaMetrics objects of a workload from what the
workload already states, so an author does not repeat its labels and port. It
writes VictoriaMetrics operator (`operator.victoriametrics.com/v1beta1`) kinds
only: launcher supports no native Prometheus backend. The Prometheus Operator
kinds stay hand-written types (`servicemonitor`, `podmonitor`, `prometheusrule`).

```yaml
traits:
  - type: monitoring
    properties:
      path: /metrics
      interval: 30s
      rules:
        - name: availability
          rules:
            - alert: WebDown
              expr: up{job="web"} == 0
              for: 5m
```

- **The scrape follows the component.** A component with a Service (a
  `webservice`, whose trait is routed to its Service member) gets a
  `VMServiceScrape` that selects the Service by the component's application, component
  and part labels and
  scrapes its port: the Service port's name, else the pod port behind it as
  `targetPort` (for a UDP or SCTP port, the Service port's number; see `port`
  below). A component without a Service (a `worker`) gets a `VMPodScrape` that
  selects its pods by the same labels. The selector is not a property.
- **`port`** is a name or a number from 1 to 65535. On a Service a name is the
  Service port's name (`endpoints[].port`) and must be the name of the
  Service's first port (any other name is refused, as a routing trait refuses
  one for an implicit backend). Left out, the scrape takes that port's name. For
  a port with no name it writes, in `endpoints[].targetPort`, the pod port that
  Service port forwards to: the port's `targetPort`, a number or a container
  port name, else its own number. A UDP or SCTP port is the exception: its
  Service port number is written whatever its `targetPort`, since the scrape
  runs over TCP. **Pre-GA output change** (go-kure/launcher#1778): an unnamed
  TCP port whose `targetPort` differs from its number used to be scraped on the
  Service port number; the same `app.yaml` now generates the `targetPort`. A
  number set as `port` is the pod's port
  (`endpoints[].targetPort`) and need not be the first port's. On pods a name is
  a container port's name (`podMetricsEndpoints[].port`) and a number is the
  pod's port too (`podMetricsEndpoints[].portNumber`).
  A worker declares no port of its own, so `port` is required there. A Service
  with no ports, and an `ExternalName` Service even with `ports`, is refused
  unless `port` is a number.
- **`path` and `interval` are written only when set**, so VictoriaMetrics' own
  defaults (`/metrics`, its global interval) apply otherwise. The trait writes
  one endpoint: no `scheme`, `scrapeTimeout`, relabeling or client
  authentication, which stay by hand through the generic route.
- **`rules`** writes a `VMRule` named `<component>-rules`: groups with a
  `name` (unique), an optional `interval` and at least one rule. A rule is an
  `alert` or a `record` (exactly one), with an `expr`, and optionally `for`,
  `labels` and `annotations`. No `rules`, or an empty list, writes no `VMRule`.
  `expr` is not parsed: the operator refuses an invalid MetricsQL expression.
- **Names.** `scrapeName` and `ruleName` are used as written or refused, and
  resolve under the roles `monitoring-scrape` and `monitoring-rule`, so a
  `Naming` hook can rename them. Two components that name one object are refused
  with both named. A `ruleName` with no rule group is refused: no VMRule would
  carry it.
- **Written unstructured, held to the CRD.** The objects are built as
  unstructured objects, so launcher takes no dependency on the operator's Go
  API module. `monitoring_crd_test.go` holds every object the trait can write to
  the CustomResourceDefinitions of operator release v0.76.0
  (`testdata/upstream/victoria-metrics-operator`): every field is one the CRD
  declares, with its type, and every required field is written.
- **No policy class.** The trait writes no image, resource, storage, capability,
  host namespace or secret, so its schema declares no `boundedBy`.
- **The object kind policy reads the shipped scopes.** The base library does
  not know the scope of the VictoriaMetrics kinds, but launcher's shipped
  definitions pin a namespaced CRD for each. A caller that passes a policy with
  an object kind check that does not allow cluster-scoped objects, and loads
  them (`shipped.Load`), builds these objects. With none loaded the build
  refuses them as of unknown scope (class `object-kind`), as it refuses any
  custom resource of a kind it does not know. A policy that allows
  cluster-scoped objects, or sets no object kind policy, builds them either
  way. `kurel build` passes no object kind policy, so it runs no such check.
  `TestMonitoring_ObjectKindPolicyReadsShippedScopes` pins both
  (go-kure/launcher#1744).
- **The collector is let in.** A NetworkPolicy that selects the scraped pods for
  ingress would block the scrape. Where a policy of the build does, the
  transform adds `<component>-allow-metrics` from the profile's
  `metrics.trafficFrom` (`TransformContext.Metrics`, which `kurel build`
  passes), on the pod ports the scrape targets. The package author writes
  nothing.
  - It reads the policies launcher synthesizes, the `networkpolicy` trait, the
    `networkpolicy` and `passthrough` kinds, and the NetworkPolicies and Cilium
    policies of `manifests` and `helmtemplate` output, with the
    `cilium-networkpolicy` trait and the Cilium kinds. A policy in another
    namespace does not count, a cluster-wide Cilium one always does. Reading a
    `url` source for this fetches it during the transform.
  - The allowance selects the scraped pods alone, so it isolates no pod that was
    not isolated.
  - Where launcher cannot tell whether a policy selects the pods (a label it
    does not know of them, or an expression), and no other policy settles it, no
    allowance is written and `PolicyResult.OmittedNetworkPolicies` says so.
  - A Cilium policy with ingress rules never brings an allowance. It is reported
    the same way unless the `matchLabels` of each such rule's
    `endpointSelector` (keys bare, `any:` or `k8s:`) surely rule the pods out,
    under `unenforced` too.
  - A Cilium `ingressDeny` rule that selects, or may select, the scraped pods is
    named in a warning, beside an allowance that is written too: what it denies,
    no allowance takes back.
  - It says so too where a policy isolates the pods and launcher cannot tell the
    pod port: a `service` component whose scraped port name is no TCP port, or a
    caller's own component handler that names a port with no number.
  - Without a source no allowance is ever written. A package build for a cluster
    that enforces NetworkPolicy is then refused, or lists the policy it cannot
    judge; under `unenforced` it is left out as the other generated policies
    are.
  - Not read: a policy a chart release creates on the cluster, and one written
    outside this application. A scrape object written as a component brings no
    allowance.
- **Not covered.** One endpoint per trait. A `deployment` or
  `statefulset` with a separate `service` component does not admit the trait.
  The workload model's monitoring part (go-kure/launcher#1737) follows this
  property shape, with three differences: it writes `path` and `interval` as
  `/metrics` and `30s` when unset, `scrapeName` and `ruleName` are the suffix
  of the object name, and `job` mode is scraped too (a `VMPodScrape`). A test
  holds its scrape to this trait's. Instance kinds (`VMAgent` and the others), alerting
  configuration and dashboards are not written.

## The volsync trait's classes

A `VolumeSnapshotClass` entry of the Cluster Profile's `classes` gives a backup its snapshot class,
and its `copyStorageClass` the StorageClass of the point-in-time copy:

```yaml
spec:
  classes:
    - name: copies
      type: storage.k8s.io/v1/StorageClass
    - name: csi-snapshots
      type: snapshot.storage.k8s.io/v1/VolumeSnapshotClass
      default: true
      copyStorageClass: copies
```

- A trait that writes no `volumeSnapshotClassName` takes the default entry, unless the storage
  driver of the claim picks another (below). A written one must be a listed entry, so it is refused
  on a profile that lists no `VolumeSnapshotClass`.
- A `StorageClass` and a `VolumeSnapshotClass` entry may state `driver`. Where the package declares
  the claim of `sourcePVC` (a `persistentvolumeclaim` component, a `pvc` trait or a workload's `pvc`
  volume) and its StorageClass states a `driver`, an unwritten `volumeSnapshotClassName` takes the
  entry of that driver: the default one, else the only one; several and no default are refused.
  - No entry of the driver, and every entry states one: the build is refused. The refusal names the
    two ways out: list an entry of the driver, or write `copyMethod: Direct`. A `restore` still takes
    a snapshot class then: where it writes no `volumeSnapshotClassName` of its own and no entry is
    the default, the refusal says that it needs one.
  - No entry of the driver, and one states none: as without drivers, with a warning where the
    default is of another driver.
  - Only a backup that takes a snapshot of the claim (`copyMethod: Snapshot`, the unwritten method)
    is refused or warned for its driver.
  - A copy of the claim (`Snapshot` or `Clone`) takes no `copyStorageClass` that states another
    driver, and a `Clone` takes none of a snapshot class of another driver. A `Snapshot` backup keeps
    the pair of a snapshot class of another driver, which it was warned about.
  - A `restore` takes a snapshot class chosen this way only where its own volume is of that class's
    driver. Its volume is the StorageClass it writes, else the trait's written one, else the
    `copyStorageClass` of the chosen class, else the default one. Else it gets the pair it gets where
    no `driver` is stated: the default snapshot class and that class's `copyStorageClass`, each
    written on the `restore` where it takes it. Where that class has no copy class and the `restore`
    writes no `storageClassName`, the backup's copy takes none either. With no default entry, a
    `restore` that writes no `volumeSnapshotClassName` is refused and asked for one.
  - A written entry of another driver stays, with a warning under `Snapshot`.
  - A claim the package only names, a `statefulset`'s claim templates, and a StorageClass with no
    `driver` or an in-tree `kubernetes.io/` one change nothing.
- A trait that writes no `storageClassName` takes the `copyStorageClass` of its snapshot class,
  where that class has one, except where a rule above leaves it out. A written one wins.
- `PolicyResult.Classes` lists the snapshot class, written or default, and a `copyStorageClass`,
  each only where an object takes it; the StorageClass row's `How` is `copyStorageClass`. A written
  `storageClassName` is no class of the profile and is not listed. A backup takes the StorageClass
  unless `copyMethod` is `Direct`, and the snapshot class only under `Snapshot`; a `restore` takes
  each of the two for which it writes no non-empty value (go-kure/launcher#2131). A class only the
  `restore` takes is listed at `restore.storageClassName` or `restore.volumeSnapshotClassName`.
- A profile that lists no `VolumeSnapshotClass` fills neither, so the cluster's own default
  applies. A snapshot taken with no class named then warns: a `copyMethod: Snapshot` backup, or a
  `restore` that writes no class of its own.
- A profile that lists entries and marks none default refuses a trait that names none and for which
  the storage driver picks none. Where the driver of the claim is not known, that is **also with
  `copyMethod: Direct` and no `restore`**, which takes no snapshot; where it is known, such a trait
  takes none and builds. Mark one entry `default: true`, or write `volumeSnapshotClassName` on the
  trait.
- `storageClassName`, the trait's and `restore`'s, and `restore.volumeSnapshotClassName` are plain
  strings: none is checked against the profile.

A written `scope` is refused.

## The volsync trait's restore

`volsync` backs up an existing claim (`sourcePVC`) to a restic repository, on a `schedule`. Its
optional `restore` object adds the way back: a second object, a VolSync `ReplicationDestination`,
that reads the repository Secret the backup writes to (`repository`, or its default
`<component>-volsync-secret`). Without `restore` the trait writes the ReplicationSource alone, as
before. `sourcePVC` and `schedule` stay required with it. The schema's description of `restore` is
a summary held to 400 characters, as every built-in trait's property descriptions are; this section
is its full reference.

The destination is always a `Snapshot` and has no copy method to choose: VolSync v0.16.0's volume
populator fills a claim only from a VolumeSnapshot
(`internal/controller/volumepopulator_controller.go`, which refuses any other latest image), so a
claim filled through a `Direct` destination would stay Pending. A restore that needs another copy
method, a `destinationPVC` or another mover is a `replicationdestination` component, which writes
any of them. A `restore.copyMethod` is refused whatever its value, `null` included, and the refusal
of a document ends with this reason.

The trait names no `destinationPVC`, so it fills no existing claim. A claim is filled from the
destination when it is created, through its `dataSourceRef`. The destination's name is a stable
function of `sourcePVC`, `<sourcePVC>-restore`, so the claim can write it without running the
build; `restore.name` or the naming hook (role `volsync-replicationdestination`) rename it, and
the claim then writes that name. A name over 225 characters is refused, and the default is
shortened to fit with `-restore` kept whole: VolSync derives its staging claim
`volsync-<name>-dest`, its cache claim `volsync-dst-<name>-cache` and the snapshot
`volsync-<name>-dest-<YYYYMMDDHHMMSS>` from it.

**Reserve the staging claim's name.** VolSync provisions the claims `volsync-<name>-dest` and
`volsync-dst-<name>-cache`, and adopts a claim of that name that has no controller owner, so a
restore would then run into it. A document that builds a claim of either name is refused, with both
producers named, whichever producer it is: the `pvc` trait, a kind component, or a `passthrough`
object, because the transform holds the two names for every `ReplicationDestination` with a restic
mover that a document generates (the staging claim only where it names no `destinationPVC`). A claim
already in the cluster is not visible to a build: check that neither name is in use in the
namespace before applying.

```yaml
traits:
  - type: pvc
    properties:
      name: data
      size: 10Gi
      dataSourceRef:
        apiGroup: volsync.backube
        kind: ReplicationDestination
        name: db-data-restore       # <sourcePVC>-restore
  - type: volsync
    properties:
      sourcePVC: db-data            # the whole claim name: component "db", name "data"
      schedule: "@daily"
      restore:
        capacity: 10Gi
```

`pkg/kurel/testdata/volsync-restore` builds this document, with the workload that mounts the
claim. The workload must mount it: with a `WaitForFirstConsumer` StorageClass VolSync waits for a
pod that uses the claim before it fills it, and with immediate binding nothing reads the restored
data otherwise. The `apiGroup` is required: the `pvc` trait refuses a `dataSourceRef` with no group
unless its kind is `PersistentVolumeClaim`. A claim's `dataSourceRef` cannot change once the claim
exists, so adding it to a claim that is already there fails at apply instead of restoring into it.

**For a recovery, keep the application stopped until the restored data is checked.** The example
mounts the claim in the application's own workload, which starts as soon as the claim binds and so
before anyone has read the mover log or the data (see the checks below). For a recovery, leave the
workload out of the first apply, or at zero replicas, and let a temporary inspection pod that mounts
the claim be its first consumer: with a `WaitForFirstConsumer` class that pod is what VolSync waits
for. Start the application only after the snapshot and the data are checked.

The `volsync` trait always writes the `ReplicationSource` with the restore, and VolSync starts a
source's first backup as soon as the source exists, so that backup can add a snapshot of restored
data nobody has checked to the repository. For a recovery, leave the source out of the first apply:
write the destination with the `replicationdestination` component instead of the trait's `restore`,
and add the `volsync` trait after the data is checked. To hold a source that already exists, set
`paused: true` in its spec (the `replicationsource` component takes it; the trait has no key for
it): VolSync then starts no mover pod.

| key | default | meaning |
|---|---|---|
| `name` | `<sourcePVC>-restore` | The ReplicationDestination's name, used as written or refused; at most 225 characters, and never one whose staging or cache claim name is `sourcePVC` (`volsync-<name>-dest`, `volsync-dst-<name>-cache`), which VolSync would adopt and write into |
| `capacity` | required | Size of the volume the data is received into, a positive quantity within the signed 64-bit range (go-kure/launcher#1958); held to the policy's `maxStorageSize` |
| `accessModes` | `[ReadWriteOnce]` | Access modes of that volume; `ReadWriteOncePod` must be the only mode |
| `storageClassName` | the trait's | Class of the volume the data is received into |
| `volumeSnapshotClassName` | the trait's | Class of the snapshot the restored data is kept in |
| `restoreAsOf` | unset | Restore the backup most recent as of this RFC 3339 date-time |
| `previous` | unset | Backups to skip, newest first, before the one restored |
| `trigger` | `restore-once` | Value of the manual trigger: the restore runs once for each new value, and a restore never runs on a schedule |

A key written as `null` takes its default, and `restore: null` is no restore. The two class
defaults are the trait's own `storageClassName` and `volumeSnapshotClassName`, authored or from
the profile's classes, except where storage drivers keep the two apart
([The volsync trait's classes](#the-volsync-traits-classes)). Each one a restore takes from the trait
is reported as a fill (`restore.storageClassName`, `restore.volumeSnapshotClassName`). A
`VolsyncConfig` built in Go and passed to `Generate` is held to the same rules as a document: the
same refusals of capacity, access modes, `restoreAsOf`, `previous` and name, a destination named
`Restore.Name` else `<sourcePVC>-restore`, and `ReadWriteOnce` for no access modes.

**A new restore needs a fresh destination.** VolSync keeps the staging claim
`volsync-<name>-dest` between runs, and the restic mover restores the selected backup into it
without removing files the backup does not have: `enableFileDeletion` and `cleanupTempPVC`, the
fields that would, are not set by the trait (the `replicationdestination` component writes them).
Changing `trigger` on the same destination therefore restores into whatever the last restore left,
and the new snapshot can hold files the selected backup does not. Give each new restore its own
`restore.name`, which gives VolSync a new staging claim; VolSync deletes the claims it provisioned
for a destination when the destination is removed, so remove the old one once nothing reads its
snapshot.

**Changing `trigger` and creating the claim in one apply can fill the claim from the previous
snapshot.** The populator reads the destination's current `status.latestImage`, which the new
trigger has not replaced yet. A fresh destination has no earlier snapshot, so it does not have this
problem either.

**One restic repository for each source claim.** The restic mover picks the snapshot to restore
from every snapshot of the repository whose path contains `/data`, not from those of one claim, so
two `volsync` traits on one component that both use the default Secret (or two Secrets that point at
one repository) can restore the other claim's data. Give each source claim its own repository, or
its own path inside one, in its Secret.

**A restore that finds no backup still finishes.** When no snapshot matches `restoreAsOf` and
`previous`, the mover logs `No eligible snapshots found` and `No data will be restored` and does
not fail, so on a fresh destination the snapshot it publishes can be empty and a claim filled from
it binds with no data. A bound claim is therefore no proof of recovery: before the workload uses the
restored claim, read `status.latestMoverStatus.logs` of the destination (VolSync deletes the mover
Job when the run ends, and keeps only a filtered log there). A restore that selected a snapshot has
a line starting `restoring`, which names the snapshot by its short id (`restoring <Snapshot
0ff74383 of [...] at ... by ...> to .`); one that found none has `No eligible snapshots found` and
`No data will be restored`. Then check the data.

Launcher reads nothing of the cluster, so a cluster without VolSync's CRDs or its populator refuses
the object or leaves the claim pending at apply. The rsync, rclone and Syncthing movers are out of
scope; the `replicationdestination` kind writes any mover.

## The metadata trait

The `metadata` trait stamps labels and annotations an author chose on what a component generates
(go-kure/launcher#1912). It is a decorator: it wraps the component's config and edits the objects the
config's `Generate` returns. It is the building block a trait written without Go needs to change the
objects of the component it is attached to (the design page, `docs/oam/plan-config-trait.md`,
decision 1).

```yaml
traits:
  - type: metadata
    properties:
      labels: {team: payments}
      annotations: {example.com/owner: payments-oncall}
      podMetadata:
        labels: {sidecar.example.com/inject: "false"}
        annotations: {example.com/scrape: "true"}
```

- **What it stamps.** `labels` and `annotations` go on the metadata of every object the component's
  own application generates, an object passed through as raw, unstructured output included; the
  members of an unstructured list envelope, which Flux applies in its place, are stamped as well
  (`oam.AppliedSelfAndMembers`). A
  `webservice`, a `worker` and an `oci` component pass the trait to every member they emit (the
  Deployment, the Service and the ServiceAccount of a `webservice`), so each of those objects carries
  them. `podMetadata` goes on the pod template of the typed workload `workload` names, or of the
  component's only workload (Deployment, StatefulSet, DaemonSet, ReplicaSet, ReplicationController,
  Job, and the job template of a CronJob), and on nothing else. A component that builds several
  workloads refuses `podMetadata` with no `workload`, and lists them; `workload` is refused without
  `podMetadata`, and a `Pod` has no template to name (go-kure/launcher#2023). A `webservice`, a
  `worker` and an `oci` component pass `workload` with `podMetadata` to the members that run pods and
  drop both for the others. `PodTemplateLabels` still reports the pod labels without regard to
  `workload`. It applies to the members that run pods, and a member that runs none (the Service, the
  ServiceAccount) receives the trait without it and is not refused. A component that generates no
  typed workload at all is refused when it carries `podMetadata` (an `oci` component's
  Kustomization keeps the trait as authored, so `podMetadata` on an `oci` component is refused there,
  and only its own source receives the trait without it); `labels` and `annotations` alone
  are accepted on any component. A change of `podMetadata` is a pod template change: the
  controller's update strategy decides whether it reaches the pods that exist (a CronJob only
  changes the Jobs it creates later; the API server refuses the change on a Job that is not
  suspended).
- **What it does not stamp.** The objects another trait of the component generates (a `configmap`,
  an `ingress`, a `scaler`: each is its own application); the pod template of an object passed
  through as raw, unstructured output; what a chart renders; and the metadata an operator hands on
  (a CloudNativePG `inheritedMetadata`, a Prometheus `podMetadata`). A component type whose rule
  emits several members gives the trait to all of them, `postgresql` included; a Flux source that
  belongs to the document (the one `helm` generates, one that `oci` components share) takes none.
- **A selector never changes.** The trait writes `metadata.labels`, `metadata.annotations` and the
  pod template's `metadata`, and never a selector of a workload, a Service, a PodDisruptionBudget or
  a NetworkPolicy. After it stamps a pod template it checks that the workload's own selector still
  selects that template, and refuses a workload where a label would take its pods out of it (a
  `matchExpressions` of `NotIn` the value, for one). A sibling group still learns a member's pod
  template labels correctly: the decorator reports them with the stamped ones.
- **A key already set is never replaced.** A key the component set to another value (a label of the
  kind, one set by another `metadata` trait) is refused with the key and the two values, and the same
  value is accepted as it stands, so the result does not depend on the order of the traits. The
  three selector labels are launcher's: another value under any of them is refused, and under a
  transform that refusal is an `oam.ComponentLabelError`, this trait's own included
  (go-kure/launcher#2134). Over a config that renders a sensitive value (`secretValues`) the
  trait's refusal is withheld and untyped. Where a trait rule wrote a `metadata` trait that stamps
  the object, as a trait document does, the refusal also names the component and that trait, whose
  value may be the one already there (go-kure/launcher#2303).
- **Reserved keys.** The label and annotation keys a consumer reserves
  (`TransformContext.ReservedMetadataKeys`) are refused at generation, on an object's metadata and on a
  pod template alike, with `oam.ReservedMetadataKeyError` (`oam.ErrReservedMetadataKey`), by the check
  every application's config gets after the traits have run; a pair of annotations the platform wrote
  itself is exempt only for the config that wrote it, never for the trait. The same check refuses
  the component label key with another value than the component's (`oam.ComponentLabelError`). The
  trait cannot refuse either at parse: the list is a transform input, not a property of the document.
- **Checks on the values.** The same as for the kinds: a label key and value and an annotation key the API server
  would accept, annotations within its size limit, a value that is a string (a null entry reads as
  left out), and no key beside `labels` and `annotations` in `podMetadata`.
- **Policy.** `metadata` is a trait type like the others: a policy's allow, forbid and require lists
  may name it.

## Decorator forwarding for layout-augmenting components

A component config that also implements kure's `layout.LayoutAugmenter` (e.g. any `helmtemplate`)
can carry any trait. `wrapIfAugmenter`
(`decorator.go`) is the shared construction-site helper every trait decorator calls: if the
wrapped inner config implements `layout.LayoutAugmenter`, it returns an `augmentingDecorator`
wrapping the trait-specific decorator instead of the plain one, so the wrapper itself also
satisfies `layout.LayoutAugmenter` and forwards `AugmentLayout` straight through to the inner
config. Without this forward, kure's layout walker — which keys a structural decision off
`layout.LayoutAugmenter`'s mere *presence* on the concrete config it walks — would never see the
capability on a decorated (trait-carrying) config, silently losing the augmenter's layout-level
effect (the hook-group repartitioning) the moment any trait is added.

An inner config that also implements kure's `layout.LayoutIntentAugmenter` keeps that too:
`wrapIfAugmenter` then returns an `intentAugmentingDecorator`, which forwards `WantsOwnLayout`.
The walker treats an absent `WantsOwnLayout` as "wants its own layout", so without the forward an
augmenter that answers `false` (stay in the parent's layout) would get a child layout as soon as a
trait decorated it. The method is present only when the inner has it, like `AugmentLayout`. No
built-in component config implements `LayoutIntentAugmenter`; this keeps a registered handler's
config, or a future built-in's, placed where it asks.

The forward is all `augmentingDecorator` does there. A decorator's own processing never sees the
resources the augmenter adds: those are created inside `AugmentLayout`, after every decorator's
`Generate` has returned. No decorator needs to: `configmap`, `external-secret`,
`security-context` and `topology-spread` rewrite the workload their inner `Generate` returns and
have nothing to do for an augmenter-added resource. `prune-protection` and `force-replace`, which
did annotate those resources through a post-augment hook, are no longer decorators: they set a
delivery intent on the application, and the delivering workflow covers what the layout holds
(go-kure/launcher#782). The hook is removed with them.

Every trait decorator also embeds `decoratorBase`, which forwards the optional
interfaces a component config may implement — `stack.Validator`,
`fluxNamespaceSettable`, `fluxNamespaceReader`, `servicePortProvider`,
`serviceBackendNamer`, `servicePortNamer`, `oam.ServiceAccountNamer`, `nonRWXClaimer`,
`serviceRoutingTargeter`, `podTemplateLabeler`, `identityPortMapper` and `oam.ComponentNamed` —
so a decorated config keeps answering them. The `oam.ComponentNamed` forward keeps a decorated
config attributed to its component (see "Component attribution" below). The NetworkPolicy
synthesis collectors of the routing traits are deliberately not forwarded: they are contracts of
trait sub-applications, which no built-in decorator wraps, and
forwarding them would make every decorated component look like a router. The `ServiceAccountNamer` forward is what keeps the
`rbac` row above true once a second trait is present: without it a workload
that authored `serviceAccountName` would stop reporting its account, and that
it runs pods, as soon as any trait wrapped it, and `rbac` would silently bind
the component name instead. A config that is not a `ServiceAccountNamer`
forwards `("", false)`: no account, and no pods. The `nonRWXClaimer` forward does the same for the `scaler` row: a
decorating trait declared before `scaler` must not hide the claim that caps
`maxReplicas` at 1; a `pvc` mount answers with its own claim where the config it wraps has none. The `serviceRoutingTargeter` forward keeps a decorated `service`
component's synthesized ingress allow on its `selector` pods rather than on the component
label, which none of its pods carry. The `podTemplateLabeler` and `identityPortMapper` forwards
keep a sibling group able to tell a `service` member routing to its own `role-deployment` member's pods
(see the sibling group section of `site/content/api-reference/oam/transform-and-lowering.md`) when a trait wraps either member.
The `metadata` trait is the one trait that writes pod template labels, so its decorator answers
`PodTemplateLabels` itself, with the labels it stamped added to the inner config's. The `servicePortNamer` forward keeps an `ingress` path's
`portName` on a decorated component held to its Service port's name (the first port, on a
`service` component), the same rule a port number is held to. A config that implements none of them gets the zero
answer (`nil`, `0`, `""`, `false`), which every reader treats as "not set".

`augmentingDecorator` also forwards `oam.LayoutAugmentationCoverage`'s
`GenerateCoversAugmentLayout() bool` — the interface `kurel build`'s guard consults before
rejecting a `LayoutAugmenter` config it cannot walk (see the [OAM model
README](https://pkg.go.dev/github.com/go-kure/launcher/pkg/oam)). Unlike the `AugmentLayout`
forward, this one is **unconditional**: it type-asserts the inner augmenter to
`oam.LayoutAugmentationCoverage` and returns `false` if that assertion fails, rather than omitting
the method. `AugmentLayout`'s forward is conditional because kure's walker treats the method's
*presence* as a structural signal; `GenerateCoversAugmentLayout`'s presence carries no such
meaning, and the guard already treats "method absent" and "method returns `false`" identically —
so a conditional forward here would only reintroduce the exact silent-loss failure mode the method
exists to prevent, this time for any trait-decorated `delivery: template` component (e.g. one
carrying `security-context`), which would otherwise be wrongly rejected by `kurel build`.

## Trait objects under a Flux namespace

Under `TransformContext.FluxNamespace` a trait's objects stay in the application namespace,
except a `configmap` trait's ConfigMap, the Secret of `secretValues`, or the Secret an `external-secret` trait's ExternalSecret
or a `certificate` trait's Certificate writes, when the component's own Flux object reads it by
name from the namespace that object moves to: a `helmrelease`'s `valuesFrom`, a `helmrepository`'s
`secretRef` or `certSecretRef` and the like. That one moves with it — the ExternalSecret or
Certificate moves, and with it the Secret it writes; the remote key an ExternalSecret defaults from
the application namespace does not change (go-kure/launcher#740). The `ClusterSecretStore` the
`external-secret` trait names and the `ClusterIssuer` of the `certificate` trait's Certificate are
cluster-scoped, so both references stay as written. The transform cannot see which stores or issuers
a cluster has, or which namespaces a store admits (`spec.conditions`), so it checks neither. The four
sub-application
configs name their object through `FluxNamespaceInput() (kind, name string)`, and say through
`ProducesFluxNamespaceInput() bool` whether their trait makes it: true for the literal `secret`,
`certificate` and `configmap` traits, and for `external-secret` except under creationPolicy `Merge`
or `None`. A test holds every built-in `FluxNamespaceInput` to having both. The component configs
report what they read through `FluxNamespaceReads()`, which every decorator forwards. See the
`pkg/oam` README for the full rule, and for the late-maker refusal the producer answer feeds,
which holds for every Flux object that requires the trait's object (go-kure/launcher#1039,
go-kure/launcher#1079). The literal `secret` and the `configmap` configs also say through
`IsFluxNamespaceInputObject() bool` that their object is the ConfigMap or Secret itself, with the
content the author gave it; the `certificate` and `external-secret` configs, whose object's
controller makes it, do not. Such a trait object in the group of the Flux object that requires it,
or an earlier one, satisfies the order check for a Certificate or ExternalSecret component of a later
group that writes into that Secret: it is already there (go-kure/launcher#1086). The collision check
still refuses the two where the operator creates that Secret: a Certificate, and an ExternalSecret
under `creationPolicy` `Owner` or `Orphan`. Under `CreateOrMerge` the two build
(go-kure/launcher#2157).

The `helm` component's `valuesMode: configMap` relies on this: its rule appends a synthesized
`configmap` trait holding the values to the `helmrelease` it lowers to, and names that ConfigMap
in `valuesFrom`, so it follows the HelmRelease (go-kure/launcher#702). Synthesized, the trait goes
through the same `configmap` checks as an authored one (key validity, the size limit), and its
ConfigMap is emitted after the HelmRelease. Its `secretValues` works the same way through a
synthesized `secret` trait (go-kure/launcher#786), appended after the `configmap` one.

## The secret trait

`secret` (go-kure/launcher#2078) says which secret a component reads, and how. **It holds no
value.** A document that carries values writes a `secret` component; `stringData`, `data`, `type`
and `immutable` on the trait are refused with that hint.

```yaml
traits:
  - type: secret
    properties:
      name: db
      description: Login for the database
      keys:
        - key: password
          env: PGPASSWORD
        - key: ca.crt
          file: /etc/db/ca.crt
          required: false
```

| Property | Meaning |
|----------|---------|
| `name` (required) | The secret's name in this application: a DNS-1123 label of at most 47 characters. |
| `keys` (required) | The keys the Secret holds, at least one. Each has `key`, at most one of `env` and `file`, and `required` (default `true`). A key with neither is part of the Secret and is not delivered. |
| `description` | What the secret is. It changes nothing the build writes. |
| `optional` | Whether the application works without this secret. It is part of what defines the secret and changes nothing the build writes. |
| `store` | A ClusterSecretStore class of the Cluster Profile; unwritten, its default one. |
| `secretName` | The Secret the workload reads. Default `<application>-<name>`. |
| `remoteKey` | The key in the store. Default: the class's `keyPattern` filled in, else `<application>/<name>`. Only with a store. |
| `properties` | The store's property for a key, by key. A key left out uses its own name. Only with a store. |
| `workload`, `container` | Where `env` and `file` are written, see [Target fields](#target-fields-workload-and-container). Refused when no key has either. |

**What the build writes depends on the profile.** The pod template is the same either way.

- **With a secret store** (a class of type `external-secrets.io/v1/ClusterSecretStore`): one
  `ExternalSecret` named as the Secret, `refreshInterval` 1h, `data` sorted by key. The External
  Secrets operator creates the Secret from the store.
- **Without one:** nothing for the Secret; whoever runs the application creates it. A
  `store`, `remoteKey` or `properties` is refused, whether the trait writes it or a package's values give it.

**In a kurel package** the trait writes none of `store`, `secretName`, `remoteKey` and `properties`: the
user gives them in the values, under `secrets.<name>` (`pkg/kurel/README.md`).

**The store's keys.** `keyPattern` on the store class fills `{namespace}`, `{name}` (the
application) and `{secret}`; `oam.ClusterClass.RemoteKey` is that filling, and `kurel.Describe` uses it too. A pattern without `{secret}` is accepted, and then the secrets of an
application that use one store and write no `remoteKey` read one store entry: two keys of one name
get the same value unless `properties` sets them apart. **Every declared key needs its property in the store,
a `required: false` one too**: an empty value is enough, and the pod then gets an empty variable or
an empty file. A missing property can fail the sync of the whole Secret.

**Delivery.**

- `env`: `valueFrom.secretKeyRef`, with `optional: true` for `required: false`.
- `file` (a clean absolute path): a volume `secret-<name>` with `items`, mounted with `subPath`, so
  the image's other files stay visible. Optional file keys beside required ones go in
  `secret-<name>-optional`, which is `optional: true`.
- An optional `file` key that the Secret lacks leaves an **empty directory** at the path.
- A `subPath` mount does not receive updates of a changed Secret; the pod sees them when it
  restarts.
- Refused: a target without a pod template launcher can write, a variable a container already has, a
  mount path or volume name already in use, and a workload of another namespace.
- Refused too, in the containers the trait writes to: any mount below a `file` path of the trait,
  and another mount at that path in another spelling (`tls` or `/tls/` for `/tls`). A transform
  checks both on the finished pods, so the order of the traits does not matter. What another mount
  makes a file is not judged: a `secret` file below a file that another mount puts there is not
  refused, and the pod then does not start.

**Several components, one secret.** Each carries a `secret` trait with the same `name`. There is one
Secret and at most one `ExternalSecret`. `name`, `description`, `optional`, each key with its
`required`, `store`, `secretName`, `remoteKey` and `properties` must be equal in every declaration;
`env`, `file`, `workload` and `container` are each component's own. A difference is refused, naming
both components; so are two secrets that are one Secret.

**Ownership.** The `ExternalSecret` belongs to the application and to no component: it carries the
application labels only, no `gokure.dev/component` label, and `metadata`, `prune-protection` and
`force-replace` of a component do not reach it. It goes in the bundle of the first component that
declares it, so moving a declaration does not change the object. In a build ordered in groups it goes
in no group but in the root bundle, applied ahead of every group: a component of an earlier group may
read the Secret, as a database reads its login. Under a consumer that waits for the root's objects
to be ready, one that never becomes ready then holds every group, and the store and its operator
must be in the cluster before the application is applied.

**What to provide.** `TransformWithPolicy` lists each secret once in `PolicyResult.Secrets`
(`oam.RequiredSecret`), with a store or without one: its description, whether it is optional,
the Secret's namespace and name, its keys, with a store where each key is read from, and the
components that declare it (`ReadBy`). It
holds no value, and the trait prints nothing. The Secret of `secretValues` is not in the list.

**Cluster limits the build cannot see.** It does not check that the Secret or the store key exists,
and a changed Secret restarts no pod. The name of the Secret the operator creates is compared with
what the build generates: a Secret that a `manifests` or `passthrough` component carries under that
name is refused (go-kure/launcher#2157).

### A Secret with literal values

A lowering rule can give the trait the values of the Secret to write, with
`(*oam.Trait).SetLiteralSecretData`; no document can. The `helm` component does this for
`secretValues`. Such a trait takes `name` and `keys` written as an empty list (the engine refuses
`keys` left out or null), and no other property. It writes one
Secret, named `<component>-<name>` unless the rule set the object's whole name (`SetObjectName`, as
`helm` does), owned by the component: its selector labels, the application namespace
(or the Flux namespace, when the component's Flux object reads it by name, see above), and the
component's pruning and replacement traits.

- Keys must be valid Secret keys (the ConfigMap key rule), values are strings, emitted under `data`,
  and together at most 1,048,576 bytes, the API server's Secret limit.
- No refusal repeats a value, and printing the trait does not print one. A refused key is written
  only where it reads as a name (`ValidateSecretKey`, go-kure/launcher#2080).

**Security note.** The Secret is in the build output in clear form; base64 is an encoding, not
encryption. The output is therefore as sensitive as the input document, wherever it is written.

**Policy.** A policy may forbid explicit secrets through the optional interface
`oam.ExplicitSecretPolicy` (`AllowExplicitSecrets() bool`). The literal trait's sub-application
asks it in `ApplyPolicy` and, on `false`, fails the transform with a `ViolationError` naming the
component, of class `oam.RefusalExplicitSecret`. **The default is to allow.** The `secret` kind
component, the `helm` component's `secretValues` and the `helmtemplate` kind's are held to the same
answer, and so is a core Secret the `passthrough` or `manifests` component carries. A `secret` trait
a document writes holds no value, so the policy does not reach it.

## Component attribution

Every trait sub-app config exposes the OAM component it was emitted for via
`ComponentName() string` (the `oam.ComponentNamed` interface) — always the component
name, never the sub-app or K8s Service name. Consumers use it to stamp per-resource
provenance (the derived `<domain>/component` label) without re-deriving the component
from sub-app names, which several handlers author from properties rather than
`<component>-<suffix>`. `prune-protection` and `force-replace` leave a sub-app's config as it
is (they set a delivery intent on its application), so it answers directly. The routing traits' existing `TargetComponentName()` (used by
auto-NetworkPolicy synthesis) delegates to the same accessor; auto-synthesized
NetworkPolicies target that `<domain>/component` label by default (domain from
`TransformContext.Domain`, library default `gokure.dev`),
with `<domain>/application` beside it. The accessor returns the raw name;
the label and selector value is `oam.ComponentLabelValue` of it, which differs from
the name only past 63 characters (see Conventions). The transform puts that label on
every object a trait's sub-application generates, with its component's value
(go-kure/launcher#788); after `Transform` the sub-application's config is the ownership
wrapper, so a caller reaches a trait config's concrete type through `oam.UnwrapConfig`.

## Fills in the provenance report

Thirteen handlers report the values they fill when the properties they are handed
hold none (`oam.BuiltinDefaultReporter`, go-kure/launcher#1580): `certificate`,
`external-secret`, `volsync`, `scaler`, `disruption`, `monitoring` (its two object names), `rbac`, `networkpolicy`,
`ingress`, `httproute`, `pvc`, `topology-spread` and `security-context`. The config of the sub-application the
trait adds names each fill at the path the author would have written, with the ref
`<trait>.<path>`, and the engine records it as a `builtin` entry under the trait once the
policy ran on that config. `topology-spread` and `security-context` add no sub-application: the engine reads the
config it puts in place once every trait of the document has applied (see their sections), and so it reads the
`strategy.type` that `pvc` sets where its `mountPath` mounts a non-RWX claim into a Deployment. The paths are
listed in [Transform and lowering](/site/content/api-reference/oam/transform-and-lowering.md).

Six configs embed `oam.BuiltinDefaultLog` and report through `reportFill`
(`builtin_defaults.go`): in `parseProperties` for a value the parser fills, in `Apply`
for an object's name, which is resolved there. Most parse-time fills are reported in the
`else` of the branch that reads the authored value, so the report and the fill cannot
disagree. The others are reported by a condition of their own, which has to stay in
step with the fill:

- the `retain` counts of `volsync`, in a loop over the same keys ahead of the block that
  reads them;
- the `restore` fills of `volsync` (`accessModes` and `trigger`), each in the
  `else` of the branch that reads the authored value, and the destination's name, in `Apply`;
- the `accessModes` of `pvc`, by `components.ClaimAccessModesOmitted`, the predicate
  the claim parser fills by;
- the backend and port of an `ingress` path and the name and port of an `httproute`
  backendRef, once the entry passed its checks: where no service name was read, and
  where neither `port` nor (for `ingress`) `portName` gave the port;
- the remote key and property of an `external-secret` `data[]` entry, in the branch
  that sets each.

`ScalerConfig` keeps plain fields so that it stays comparable, `NetworkPolicyConfig`
answers from its parsed ports and a plain field, and `DisruptionConfig` and the rbac
config keep one plain field each.

A value the handler computes from the component or from another property is a fill like
a fixed one: an object's name, the service and port of a backend that names none, the
repository Secret of `volsync`, the remote key and property of an `external-secret`
entry. A name is resolved in `Apply`, through helpers that also return whether
launcher's default stood (`resolveObjectName`, `oam.Trait.ResolveNameDefaulted`), and
is reported only then: a name the consumer's Naming hook gave is not launcher's fill.
The one `name` of `rbac` names up to four objects, and is reported only where every
one of them kept the default.

Not reported: the name of the sub-application a trait adds, the trait-level
`serviceName` and `servicePort` of `ingress` and `httproute`, the entry the `remoteRef`
shorthand of `external-secret` stands for, the `targetSecretName` of `external-secret`
under creationPolicy `Merge` or `None` (the name is then of a Secret the trait does not
make, and no name is resolved for it), the seccomp profile and `capabilities.drop` that
`security-context` writes into the workload, and what the `expose` rule fills before it
emits its trait.

A handler that gains a schema `Default` either reports the fill or is listed with its
reason in `traitDefaultExemptions` (`builtin/registry/trait_fill_provenance_test.go`):
`TestTraitFills_EverySchemaDefaultIsReportedOrExempt` fails otherwise.

## The object kind policy

A trait's objects are held to the object kind policy (`oam.ObjectKindPolicy`,
go-kure/launcher#922) like every other producer's: the ownership wrapper checks each
object its sub-application generates and each object its layout augmenter adds. A policy
whose allowed kinds are listed and leave out `Role` or `RoleBinding` (an empty list allows
every kind; a `Kind` of `*` matches its whole group), or whose forbidden kinds match either,
refuses `rbac`, and one that disallows cluster-scoped objects refuses `rbac` with
`clusterWide` (its ClusterRole and
ClusterRoleBinding); `ingress`, `httproute`, `certificate`, `scaler`, the network policy
traits and the rest are held to the kinds they write the same way. A refusal names the
owning component, class `object-kind`. A policy without the interface changes nothing.
The rules: `pkg/oam/README.md` and `docs/delivery-scope.md` §5.4.

## Raw Cilium rules are decoded strictly

`cilium-networkpolicy` passes `endpointSelector`, `ingress` and `egress` through to
Cilium's `api.Rule` as opaque shapes, so the trait schema cannot validate them. They are
decoded with `DisallowUnknownFields`, through the shared `builtin.DecodeStrictJSON`: a property the linked Cilium API version does not
recognise makes the build fail, naming the rejected field.

This is deliberate. Lenient decoding silently **widened** policies whenever Cilium removed
an API field — v1.20 dropped `kafka`, `l7proto` and `l7` from `api.L7Rules`, so a rule
carrying them would have rendered as L4-only with no error, producing a policy more
permissive than authored. Failing the build is the safe direction for a policy generator.

Practical consequence: a package pinned to rule shapes from an older Cilium release will
fail to build after a Cilium major bump rather than quietly losing its L7 constraints.
Rewrite the affected rules to the shapes the new API supports.

**Selectors are checked too.** `encoding/json` does not propagate `DisallowUnknownFields`
into a type that defines its own `UnmarshalJSON`, and Cilium's `EndpointSelector` is one: it
drops a key it does not know. A selector whose only key is misspelt (`matchLabel` for
`matchLabels`) would then build as the empty selector, which matches every endpoint of the
namespace. The trait therefore refuses an unknown key inside a selector by its path, for
example `unknown field "ingress[0].fromEndpoints[1].matchLabel"`, at every position of the
three properties the trait takes (`endpointSelector`, `ingress`, `egress`) that holds one:
`endpointSelector`, `fromEndpoints`, `toEndpoints`, `fromNodes`, `toNodes` and a CIDR
entry's `cidrGroupSelector`. The positions are found from the Cilium types by
`builtin.UnknownCiliumKeyPath`, which knows every type under a Cilium rule that decodes
itself, a rule label and the deny rules included; the trait takes neither. A test fails
when a Cilium bump adds such a type and it is not checked. An ICMP field (`icmps[].fields[]`, which declares
`family` and `type`) decodes like any plain type since Cilium v1.20.6, so a key it does not
declare, such as `code`, is refused by the strict decode: `json: unknown field "code"`.

**Breaking**: a `cilium-networkpolicy` trait whose selector holds an unknown key built
before, with a selector wider than written, and is now refused.

**An ICMP field needs its `type`.** The build refuses an `icmps[].fields[]` entry whose
`type` is absent or null, by its path (`egress[0].icmps[0].fields[0].type: required (…)`).
Cilium's own decoding of such an entry panicked until v1.20.6.

**Required fields.** Cilium's rule type writes some fields the CiliumNetworkPolicy CRD
requires whether or not they were authored, so a rule that left one out built, and its
policy carried a value the document does not hold: a match expression without its
`operator` was emitted as `operator: ""`, an `authentication: {}` as `mode: ""`, a
`terminatingTLS: {}` as `secret: null`. The API server refuses each of these, and nothing
in the build showed the omission. The trait refuses such a field where its parent is
authored, by its path (`cilium-networkpolicy "api-edge": ingress[0].authentication.mode:
required (…)`), under the three properties it takes:

- the `key` and `operator` of a match expression, in every selector: `endpointSelector`,
  `fromEndpoints`, `toEndpoints`, `fromNodes`, `toNodes`, a CIDR entry's
  `cidrGroupSelector`, a `k8sServiceSelector`'s `selector`;
- a `k8sServiceSelector`'s `selector`;
- an `authentication`'s `mode`;
- a port's `listener` `name`, its `envoyConfig` and that configuration's `name`;
- the `secret` of a port's `terminatingTLS` and `originatingTLS`, and that Secret's
  `name`;
- an HTTP header match's `name`, and the `name` of its `secret` where one is authored.

One more is optional to the API and required here, the `kind` of a listener's
`envoyConfig`: the type writes an unauthored one as the empty string, and the API refuses
it (a kind is `CiliumEnvoyConfig` or `CiliumClusterwideEnvoyConfig`). A listener's
`priority` is optional: since Cilium v1.20.6 the type leaves an unauthored one out.

A field is required only where its parent is authored: a rule with no `authentication`
needs no `mode`. A null is absence, so `operator:` with no value is a field left out, and
a null entry of a list (`matchExpressions: [null]`) is an entry with nothing authored in
it. An authored empty value is not checked: it is the API server's to refuse. The `type`
of an `icmps` field is required too and is refused earlier, by Cilium's own decoding
(above).

Field names match case-insensitively in the decode, so a rule can write one field in two
spellings (`fromEndpoints` and `FromEndpoints`); the decode would keep one of them, or
merge the two, without a message. The trait refuses a rule that does, even when both spellings
are complete, in the decode of the rule: `decode into api.Rule (a rejected field is not
supported by the linked Cilium API version): ingress[0].fromEndpoints: sets the same field as
ingress[0].FromEndpoints (field names match case-insensitively, so one value would be
dropped)`. A rule with one spelling, whatever its case, still reaches the required list and is
refused by the path of the field it leaves out
(`ingress[0].FROMENDPOINTS[0].matchExpressions[0].operator`).

The list is the `cilium-networkpolicy` kind's, cut to what the trait publishes
(`requiredfields.CiliumTraitRule` in the internal `pkg/oam/internal/requiredfields`), and
`TestCiliumNetworkPolicyTrait_RequiredMatchCRD` holds it to the CiliumNetworkPolicy CRD
of the linked Cilium module: it fails when the CRD requires a field under a published
property that the list lacks.

**Breaking**: a `cilium-networkpolicy` trait that leaves one of these fields out built
before, into a policy the API server refuses, and is now refused at build time.

**No literal secret is checked.** An HTTP header match's `value` is written into the
policy as authored and is not refused, since a header value cannot be told from a
credential. A header match's `secret` refers to a Secret by name and keeps the value out
of the document.

### Null or empty `endpointSelector` / `egress` / `ingress`

A `null` is **absence**, whatever its Go shape — the same contract as the
`networkpolicy` trait above. The trait refuses at build time, by name, every document
that would render a CiliumNetworkPolicy the cluster rejects on apply
(go-kure/launcher#468):

- `egress` and `ingress` are **required jointly, and must carry at least one rule
  between them** (`at least one of 'egress' or 'ingress' must be specified with at
  least one rule`). Cilium renders both as `omitempty` lists, so a null and an empty
  list alike produce no rule key, and the CRD (anyOf
  `ingress`/`ingressDeny`/`egress`/`egressDeny`) rejects that. `egress: []` alone, or
  `egress: []` beside a null `ingress`, is therefore an error. An empty or null key
  beside a direction that does carry a rule is simply absent.
- `endpointSelector` is **required**. The trait synthesizes no default selector and
  exposes no `nodeSelector`, so an omitted selector would render a policy the CRD
  rejects (oneOf `endpointSelector`/`nodeSelector`). A null is refused the same way as
  an omitted key. To select every endpoint, author `endpointSelector: {}`. A **typed**
  nil — an uninitialized Go map from a lowering rule — used to be emitted as
  `endpointSelector: null`, which Cilium decodes to an empty selector matching
  **every endpoint**, so a null silently became select-all.

### Typed nils in the other trait parsers

A **typed** nil (`map[string]any(nil)`, `[]any(nil)`) is what an uninitialized Go map
or slice produces when a lowering rule or a Go-API caller assigns it into a property.
A bare `v.(map[string]any)` succeeds on it, so it used to read as an authored empty
value where an untyped null (`key:` with no value in a document) did not. Since
go-kure/launcher#465, the parsers of `httproute`, `ingress`, `external-secret`,
`rbac`, `certificate`, `pvc` and `expose`, and the
shared `networkPolicy.trafficSources` parser, give a typed nil the answer an untyped one
gets. The rule is the untyped answer, whatever it is:

- **Refused, with the untyped message:** a list entry (`httproute` `parentRefs[]`,
  `rules[]`, `matches[]`, `headers[]`, `backendRefs[]`, `filters[]` and header-modifier
  entries; `ingress` `rules[]`, `paths[]`, `tls[]`; `external-secret` `data[]` and
  `dataFrom[]`; `rbac` `rules[]`; `trafficSources[]`), and a required or typed-when-present block (the `httproute`
  filter blocks and their `backendRef`s, `ingress`/`httproute` `backendSelector`,
  `data[].remoteRef`, `rbac` `apiGroups`/`resources`/`verbs`,
  `networkPolicy`, `podSelector`). Before, a typed nil there became a catch-all rule, a
  `/` path, an empty TLS block, or an empty value that let a valid sibling carry the
  document.
- **Absent:** an optional block (`httproute` `annotations`, `backendRefs`, `timeouts`,
  a match or redirect/rewrite `path`, mirror `fraction`, `externalAuth`
  `grpc`/`http`/`forwardBody`; `ingress` `annotations`; `external-secret` `remoteRef`,
  `dataFrom[].extract`/`find`/`find.tags`, `target.template` and its `data`; `pvc`
  `accessModes`, which takes the `ReadWriteOnce` default; `expose` `annotations`, which
  used to panic when `sslRedirect` wrote into it).

Each remaining comma-ok assertion in these files is safe for one of three reasons:
- a required list's `len == 0` check fires first with the same message for both
  shapes (`httproute` `parentRefs`/`rules`, `ingress` `rules`/`paths`, `rbac` `rules`,
  `certificate` `dnsNames`);
- the value is filtered through `oam.IsNullValue` first (the `networkpolicy` trait
  parser via `nonNullObject`/`nonNullArray`, `trafficSources`, `backendSelector`), or
  read in the forms a document holds, where a typed nil is null (`httproute`
  `parentRefs`, `hostnames` and `rules`, `ingress` `rules`);
- a nil map is only read by key and a nil list only ranged, so both shapes parse the
  same (`certificate` `privateKey`, `external-secret` `target`, `expose` `rules[]`, and
  the optional string lists).

`TestTypedNilSweep` and `TestTypedNilSweepFollowUp` pin each fixed site against the
untyped answer.

### Null entries in a string map

Four properties are maps whose values are written as strings: `ingress` and `httproute`
`annotations`, and `external-secret` `target.template.data` and `dataFrom[].find.tags`.
An entry authored with a null value, typed or untyped, is **absent**: it is left out of
the object (go-kure/launcher#790). **Pre-GA output change:** such an entry used to be
written as the text `<nil>`, or `map[]` for a typed nil map. Any other value is still
written as its text (`8080`, `true`).

```yaml
annotations:
  example.com/owner:              # null -> absent: the object carries no such annotation
  example.com/team: checkout
```

A map holding only null entries reads as an empty one, so a `find` with such `tags` and
no `name` is refused as one with neither. An `ingress` annotation the platform also sets
takes the platform's value, as before (see `platformAnnotations` above). An entry
authored as null under a key the consumer reserves (`ReservedMetadataKeys`) is absent
like any other, so it is not refused; the same key with a value is.
`TestNullStringMapValue_IsAbsence` pins the four maps at their parsers, a typed nil
included, `TestBuild_NullStringMapValueIsAbsent` in the output of `kurel build`, and
`TestReservedMetadataKeys_NullEntryIsAbsent` the reserved key.

## The API group a trait declares

A trait that emits a custom resource declares the API group it needs the platform to serve,
as its `ContractMetadata.PlatformNeeds`, whether or not any platform provides it
(go-kure/launcher#2036), by the rule the component kinds follow
(`pkg/oam/builtin/components/README.md`, "Conventions"). The group is one of the exported
constants of `pkg/oam/builtin/components` (`contract.go`), so a kind and a trait that emit
objects of one group name one constant. `PolicyResult.PlatformNeeds` reports the needs of
the traits of each lowered component beside the component's own, one name where both
declare it. A handler that implements `oam.TraitPlatformNeeds` answers for each trait instead of
with that list: the `secret` trait reports its need only where it writes an `ExternalSecret`.

Each need also states the kinds the trait can write, as `group/version/Kind`, the optional ones
included (`PlatformNeed.Kinds`). Of a need without a When, `Transformer.CanFill` asks a ClusterProfile
for each of them, and `pkg/oam/jsonschema` publishes them as `x-launcher-api-kinds`.

| Trait | Group it declares | Emits |
|---|---|---|
| `certificate` | `cert-manager.io` | `Certificate` |
| `external-secret` | `external-secrets.io` | `ExternalSecret` |
| `volsync` | `volsync.backube` | `ReplicationSource`, and `ReplicationDestination` with `restore` |
| `cilium-networkpolicy` | `cilium.io` | `CiliumNetworkPolicy` |
| `httproute` | `gateway.networking.k8s.io` | `HTTPRoute` |
| `monitoring` | `operator.victoriametrics.com` | `VMServiceScrape` or `VMPodScrape`, and `VMRule` with `rules` |
| `expose` | `gateway.networking.k8s.io`, with When `a Gateway class` | nothing itself: it lowers into `ingress` or `httproute` |
| `secret` | `external-secrets.io`, with When `the Cluster Profile lists a ClusterSecretStore` | `ExternalSecret`, with a secret store |

Every other trait declares none: its objects are of core Kubernetes (`ingress`,
`networkpolicy`, `scaler`, `pvc`, `configmap`, `rbac`, `disruption`) or it writes
no object of its own. The `ingress` trait with `managedTLS`, or the cert-manager issuer
annotation `expose` sets, emits an Ingress and no Certificate (cert-manager's ingress
shim creates it in the cluster), so it declares nothing.

`expose` is a lowering rule, so it declares the superset of what it may lower into, as
`postgresql` does. The report reads the traits left on the component after lowering, so an
`expose` that lowered into an `ingress` adds no need, and one that lowered into an
`httproute` adds the Gateway API group (the needs of the application's other components
and traits are reported as they are).

A new trait that emits a custom resource declares its group in `contract.go` in the same
change: `pkg/kurel/platform_needs_test.go` renders every trait on its host and fails on a
custom group the trait adds and does not declare, and, for a trait that is not a rule, on
one it declares and does not add. A rule's declaration is a superset, so for `expose` the
test requires instead that it declares the union of the traits it lowers into, with the
`When` text above.

## Conventions

Handlers use `k8s.io/api` constants for well-known Kubernetes enum values (access
modes, restart policies, etc.) rather than string literals — never re-define values
that already exist upstream.

A refusal by the environment policy that a trait's sub-application raises in `ApplyPolicy`,
which takes the `oam.EnvironmentPolicy`, is an `oam.PolicyRefusal` with a class, which a consumer reads from
`oam.ViolationError.Class` (go-kure/launcher#849; `site/content/api-reference/oam/policy-and-capability.md`, "Refusal classes"):
`oam.RefusalExplicitSecret` for the Secret of `secretValues`, `oam.RefusalReplicaMaximum` for a
`scaler` over the policy's `maxReplicas`, and `oam.RefusalStorageMaximum` for a `pvc` over
its `maxStorageSize`. The violation names the component the trait is on. A trait type the
policy forbids, does not allow, or requires and does not find is refused by the transform,
with `oam.RefusalTraitCapability`.

Two trait properties publish their bound in the schema, as `boundedBy`
(go-kure/launcher#1580): `maxReplicas` of `scaler` (`replica-maximum`) and `size` of `pvc`
(`storage-maximum`). The `pvc` trait states its own bound on the schema it takes from the
`persistentvolumeclaim` kind, which declares none. The `secret` trait declares nothing: a
document can write no value on it.

A property a trait computes when it is left out (an object name built from the component
name, the Service and port a route sends to) carries `derived` in the published schema, with
the rule in a sentence, and `derivedKind`: `name` for the name of an object the trait creates,
else `value` (go-kure/launcher#1956). The property can still be authored, and the authored
value wins.

A trait that generates several objects gives each one its own label map, never one map
shared between them. These maps leave the package on objects the caller owns and edits,
so a shared map turns a label added to the Role into a label on the RoleBinding, or one
added to the HPA into a label on the PDB. The same rule and the reason behind it are in
the Conventions page of the component handlers
(`site/content/api-reference/oam-components/conventions.md`).

The same holds for every slice, map and pointer a trait keeps in its config. Generate
copies each one into the object it builds: the `ingress` TLS hosts and annotations, the
`rbac` rule API groups, resources and verbs, the `networkpolicy` peer selectors and IP
block, the `httproute` annotations, the `external-secret` template data and find tags,
and the `security-context` pointers, which each container, init container and the pod
get as their own copy. Two Generate calls on one config then return objects that share nothing, and the
Role and the ClusterRole share nothing with each other. A caller that edits a returned
object does not change the config or a later result (go-kure/launcher#1163).
`config_aliasing_test.go` checks this for each of these traits with
`stacktest.AssertGeneration`.

Every selector label and selector a trait generates to identify its component — on
the `configmap`, `secret`, `pvc`, `rbac`, `scaler`, `ingress`, `httproute`, `networkpolicy` and
`external-secret` objects, and the PodDisruptionBudget and NetworkPolicy `podSelector`
that pick the component's pods — comes from `Trait.SelectorLabels` (the application and
component labels, valued by `oam.ComponentLabelValue`), through the unexported
`componentLabels` (`labels.go`). Authored selectors, such as a `networkpolicy` peer's `podSelector`,
are emitted as written.

The PodDisruptionBudget (`disruption`, and `scaler` with `enablePDB`), the `monitoring` scrape and the
topology spread constraints pick one part of the component and add the part label
(`Trait.PartSelectorLabels`; `Trait.EntrySelectorLabels` for the scrape of the component's own
Service). On a component whose own objects run no pods, the part is the one beside it that does; with
two, the build fails and names them; where what is searched may run pods launcher cannot see, the
selector keeps the two component labels
(`site/content/api-reference/oam/labels-and-ownership.md`). An object a trait emits takes the pods
that trait emitted (its own before those of the traits it emitted), else those of the part the
trait is on; a component a trait emitted that is itself split is searched first. NetworkPolicy
selectors keep the two, except in a trait a model wrote ("In a model" above).

The functions are the ones the component handlers label their pods with, so a trait's selector
matches them. A component name may be up to 253 characters and a label value at most
63; the function returns a name of 63 characters or fewer unchanged and projects a
longer one onto a prefix of at most 52 characters plus a 10-hex-character digest
(go-kure/launcher#572). A trait on a component whose type accepts a longer name (a
`passthrough`, for one) reaches the projection.

The object names a trait generates by default follow the same shortening rule at 253
characters (`oam.ShortenNameWithSuffix`, go-kure/launcher#793): the `scaler` HPA and PDB
(`<component>-hpa`, `<component>-pdb`), the `networkpolicy` trait's policy
(`<component>-allow`), the `ingress` Ingress and the `httproute` HTTPRoute
(`<component>-ingress`, `<component>-httproute`; from `expose`, `<component>` or
`<component>-<name>`), the managed TLS Secret
default (`<component>-tls`, or `<component>-<name>-tls` from `expose`), the `volsync`
ReplicationSource (`<sourcePVC>-backup`), the `volsync` ReplicationDestination of `restore`
(`<sourcePVC>-restore`) and the `volsync` default repository Secret name
(`<component>-volsync-secret`). A name that fits is unchanged; a longer one keeps a prefix of
the name before the suffix, a `-`, 10 hex characters of its sha256, and the suffix whole.

**The object a `configmap`, `pvc`, `certificate` or `cilium-networkpolicy` trait
creates is named `<component>-<name>`** (go-kure/launcher#2075), `name` being the trait's
required property, so, for names that fit without shortening, two components with different
names that write one `name` do not write one object. It does not keep apart two applications in one namespace with a same-named
component, or two pairs that join to one string (`shop` + `api-data`, `shop-api` + `data`): one
build refuses such a pair, two separate builds do not see each other. It is shortened as above
when it is too long. A property that refers to the object
(a volume's `claimName`, `configMapName` or `secretName`, `envFrom`, `valueFrom`, a `volsync`
`sourcePVC`, a Flux `valuesFrom`, an `ingress` `tls[].secretName`) is written with the whole
name and is not rewritten: a short name refers to whatever else has it, and waits in the
cluster where nothing does. The volume a `configmap` trait mounts keeps the trait's `name`. A
lowering rule that already holds the whole name sets it with `(*Trait).SetObjectName`, as the
`helm` rule does for its values ConfigMap and Secret and a role component's rule for its
volume claims; the name is carried beside the properties, so a rule copies such a trait and
does not rebuild it. A rule outside launcher has to add that call itself.

Any other authored name is used as written or refused: it is never shortened and never changed, and
one that cannot be the name of its object fails the transform with the property in the error
(go-kure/launcher#787). The check is the DNS-1123 subdomain rule every one of these objects
can be named by (at most 253 characters, lower-case alphanumerics, `-` and `.`, starting and ending
with an alphanumeric). An authored empty string is refused too. For an optional override
(`name` on a routing trait, on `rbac`, on `networkpolicy` and on `volsync`, `hpaName`, `pdbName`,
`targetSecretName`, `repository`) it is not a way to ask for the
default: leaving the property out, or null, gets that. The `expose` `secretName` is optional
too and gets its default when left out. The other names are required.

The `rbac` `name` is held to the same subdomain rule, which is stricter than the cluster's
own rule for the RBAC kinds: the cluster also accepts a name such as `web:reader`, and
launcher refuses it. The name also becomes a file name and a `kustomization.yaml` entry in
the written tree, and a colon has not been shown to be safe there. An author who needs such
a name cannot write it today.

The names of the `scaler`, `rbac`, `networkpolicy`, `ingress` and `httproute` objects and
the `volsync` ReplicationSource and ReplicationDestination are resolved under a name role (`site/content/api-reference/oam/names-and-overrides.md`, "Name roles and the `Naming` hook"): the
author's property, else the consumer's `TransformContext.Naming` hook, else the default. The
`ingress` and `httproute` traits an `expose` trait lowers to are resolved the same way, with
the name `expose` composed as their default, which the hook may change also where the author
wrote `name`.
`Transform` keeps those names apart and refuses two that name one object, naming both: an
`hpaName` equal to another component's HPA, two `scaler` traits on one component, two
`ingress` traits under one name, on one component or two, or a trait and the kind component
of the same kind whose object carries the trait's name (an `ingress` trait and an `ingress`
component).

The CiliumNetworkPolicy has no name role, and the hook is not asked, by design: the
`cilium-networkpolicy` `name` is required and the object's name follows from it. The trait
claims it (`(*Trait).ClaimGeneratedObjectName`), so `Transform` refuses a second owner of that
object with both named, as under a role. The `certificate` trait's Secret and the
`external-secret` trait's ExternalSecret are claimed too (`<component>-<name>` and the required
`secretName`), in the namespace they land in (go-kure/launcher#787), so a `certificate` trait
and an `external-secret` trait that write the same Secret are refused in `Transform`. The
`configmap`, `secret` and `pvc` traits have no role either, by design: each `name` is required.
The `secret` trait claims its ExternalSecret and Secret only with a secret store.
Each trait claims its object's name (`(*Trait).ClaimGeneratedObjectName`), the ConfigMap's and
the Secret's in the namespace they land in, the claim's in the application namespace, so a second
owner of the object, a second trait or a kind component, is refused in `Transform` with both
named. A trait a lowering rule emits adds no claim of the name of an object it generates when
its component's rule already resolved and claimed that name under a role, as the `helm` rule
does for its values ConfigMap and Secret and a role component's rule for its volume claims: the
object is that rule's. The Secret a `certificate` trait has cert-manager write is not one the
trait generates, so a rule-emitted `certificate` trait's Secret is always claimed as an
authored trait's.

Every other authored name in the
table below is checked as a name, not against the other objects of the document:
`oam.GenerateApplications` and `oam.CheckInDocumentCollisions` report those (`kurel build`
runs both; see `site/content/api-reference/oam/transform-and-lowering.md`, "Nothing above compares the applications inside one
document").

Every trait's sub-application name is resolved under the `sub-application` role, so the hook
can rename it. That name is not the object's: the `configmap`, `secret`, `ingress`,
`httproute` and `volsync` objects keep their own name when their sub-application is renamed.
Two applications of one name in one bundle are refused, so a `configmap` and a `pvc` trait of
one `name` on one component, or a trait sub-application named after another component, fail
the transform (`site/content/api-reference/oam/names-and-overrides.md`, "Name roles and the `Naming` hook"; go-kure/launcher#787).

| Trait | Property | What it names |
|-------|----------|---------------|
| `ingress`, `httproute` | `name` | The Ingress or HTTPRoute. |
| `expose` | `name` | Part of the name of the Ingress or HTTPRoute the trait lowers to, `<component>-<name>`; checked by that trait. |
| `expose` | `secretName` | The managed TLS Secret (a `ValidationError` on the component). |
| `certificate` | `name` | The Certificate and the Secret it writes, both `<component>-<name>`. |
| `external-secret` | `secretName`, `targetSecretName` | The ExternalSecret, and the Secret it produces. |
| `configmap` | `name` | The ConfigMap, `<component>-<name>`. |
| `secret` | `secretName`, else `name` | The Secret `secretName`, else `<application>-<name>`, and the ExternalSecret of that name. |
| `cilium-networkpolicy` | `name` | The CiliumNetworkPolicy, `<component>-<name>`. |
| `pvc` | `name` | The PersistentVolumeClaim, `<component>-<name>`. |
| `volsync` | `name` | The ReplicationSource. Without it the name is `<sourcePVC>-backup`, else the hook's (role `volsync-replicationsource`). Two `volsync` traits backing up one claim in one namespace need a `name` on one of them. |
| `volsync` | `restore.name` | The ReplicationDestination of `restore`. Without it the name is `<sourcePVC>-restore`, else the hook's (role `volsync-replicationdestination`). A claim's `dataSourceRef` writes this name, so the default is stable: it depends on `sourcePVC` alone. |
| `volsync` | `repository`, `sourcePVC` | The repository Secret, which launcher only references and never generates (no role, by design), and the claim to back up (which also starts the default ReplicationSource name). |
| `scaler` | `hpaName`, `pdbName` | The HorizontalPodAutoscaler, and the PodDisruptionBudget (`pdbName` needs `enablePDB: true`). Neither names the Deployment or StatefulSet the HPA scales: `scaleTargetRef` names the component's object, its `objectName` where it has one. |
| `rbac` | `name` | The Role, the RoleBinding and, with `clusterWide`, the ClusterRole and the ClusterRoleBinding: one name for all four, and the `roleRef.name` of both bindings. The ClusterRole and the ClusterRoleBinding are claimed with no namespace (`oam.NameSpec.ClusterScoped`), so a lowering rule's cluster-scoped object of the same kind and name is refused with both named. |
| `monitoring` | `scrapeName`, `ruleName` | The VMServiceScrape or VMPodScrape (roles `monitoring-scrape`), and the VMRule (`monitoring-rule`). The selector names no object: it is the component's selector labels. |
| `networkpolicy` | `name` | The NetworkPolicy. |

A kind component's `objectName` renames its object and nothing a trait names: every default
above is still built from the component name, as are the labels and selectors a trait writes.
What a trait writes to the component's own object follows the object name: the `scaler`
trait's `scaleTargetRef`, a routing trait's own backend Service, and the `rbac` subject on a
`serviceaccount` component. A trait handler reads that name with
`(*Trait).ComponentObjectName()`: the component name where the object carries it, and empty
on a trait built outside a transform.

A property that only refers to an
object launcher never names (a `parentRefs[].name`, an `ingress` `tls[].secretName`, `expose`'s
`certificateSecret`, which is checked as a name) is passed through as written.

The same holds for the traffic sources a routing trait retains (`TrafficSources()`):
NetworkPolicy synthesis in `pkg/oam` gives every emitted peer, and every synthesized
policy's `spec.podSelector`, its own deep copy of the source or backend selector. So a
label a caller stamps on one generated NetworkPolicy never reaches another policy
built from the same source, or the trait configuration (go-kure/launcher#396).

Since go-kure/launcher#361 these handlers build against kure's release-1 builder
contract (`go-kure/kure` ≥ `v0.2.0-beta.11`), under which a `Create<Kind>`
constructor returns TypeMeta plus `metadata.name`/`metadata.namespace` and nothing
else — no labels, no annotations, no defaults. Every other field on a generated
object is therefore set by the trait itself, either as a direct field assignment
(`np.Spec.PodSelector`, `rb.RoleRef`, `crb.RoleRef`, `es.Spec.Target`,
`cm.Labels`) or through the remaining typed sugar kure still exposes for
appending to a list (`AddRoleRule`, `AddRoleBindingSubject`,
`AddNetworkPolicyPolicyType`, `AddConfigMapData`, `AddLabel`). Two practical
consequences: the `Annotations = nil` lines in `configmap`, `networkpolicy`,
`rbac` and `scaler` (both the HPA and the PDB) no longer strip anything a
constructor stamped and are now defensive only;
and a *new* trait that emits a selector-bearing kind must write that selector
itself, because nothing upstream of it will. `CreateIngress` is the one
constructor in this package whose signature changed with the contract — it no
longer takes an ingress class, so `ingress` writes `spec.ingressClassName` via
`SetIngressClassName` only when one was authored, leaving it nil otherwise
(unchanged output: the old call passed the class in and then nil'd the field back
out when it was empty).

kure `v0.2.0-beta.13` (release 2 of the builder contract) retired the
config-struct layer the remaining four traits still went through
(`certmanager.Certificate`, `cilium.CiliumNetworkPolicy`,
`externalsecrets.ExternalSecret`, `volsync.ReplicationSource` and their `*Config`
types). `certificate`, `cilium-networkpolicy`, `external-secret` and `volsync` now
call the generated `CreateCertificate` / `CreateCiliumNetworkPolicy` /
`CreateExternalSecret` / `CreateReplicationSource` and set the spec themselves —
through `AddCertificateDNSName`, `SetCertificateDuration`,
`SetCertificateRenewBefore` and `SetCiliumNetworkPolicySpec`, or by assigning
`es.Spec.SecretStoreRef` and the upstream `ReplicationSourceResticSpec` /
`ReplicationSourceTriggerSpec` directly. None of those layers injected a value, so
the emitted manifests are unchanged.

The package comment in `doc.go` gives the one-paragraph summary this page opens with.
