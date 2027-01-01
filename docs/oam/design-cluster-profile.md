# Cluster Profile

*Status: published prerelease | Issue: [go-kure/launcher#2074](https://github.com/go-kure/launcher/issues/2074)*

| Version | Date | Summary |
|---|---|---|
| 1.4 | 2026-12-27 | Correct what a build does with `networkPolicies` and `facts`; remove the downstream migration section |
| 1.3 | 2026-12-26 | `capabilities` is removed: a trait and a component take platform values from `classes` |
| 1.2 | 2026-12-23 | The profile states what the cluster serves: `apis`, `classes`, `metrics`, `networkPolicies`, `facts` |
| 1.1 | 2026-05-14 | Remove `parameters` field; update GVK to `launcher.gokure.dev/v1alpha1`; add strictness rule; add migration guide |
| 1.0 | 2026-04-19 | Initial draft |

---

## 1. Purpose

A `ClusterProfile` describes one cluster: the APIs it serves, facts about it, and its classes.
The platform team writes it once per cluster, and every application deployed to that cluster
is built against it. An application says what it needs; the profile says what that is here.

**A build reads `kubernetesVersion`, `featureGates`, `classes`, `metrics` and
`networkPolicies`, and a package reads `apis`, `classes` and `facts` through its `platform.`
functions.** `metrics.trafficFrom` is where a monitored component behind a NetworkPolicy is
scraped from.
`apis`, `classes`, `networkPolicies`, `metrics` and
`facts` are checked whenever the profile is read, by `kurel build` too. Beyond that check, the library
call `Transformer.CheckPackageObjects` reads `apis`, `classes` and `networkPolicies`,
`Transformer.CanFill` reads `apis` and `classes`, `kurel.CheckValues` reads `facts`, and a package
transform takes `networkPolicies` from its caller. `kurel.Build`, which `kurel build`, `describe` and
`validate` run, makes the object check, answers the `platform.` functions and is such a caller; no
command calls `CanFill` or `CheckValues`.
`spec.capabilities` is not part of the format: a profile that writes it, empty included, is
refused, and the refusal names `spec.classes`. The whole design is in
[Kurel Design](https://github.com/go-kure/launcher/blob/main/docs/kurel/design.md), §5.1.

---

## 2. Schema

What a cluster states about itself.

```yaml
apiVersion: launcher.gokure.dev/v1alpha1
kind: ClusterProfile
metadata:
  name: production
spec:
  kubernetesVersion: "1.35"
  apis:                                  # only what no class type covers
    - networking.k8s.io/v1/NetworkPolicy # the network plugin enforces policies
    - postgresql.cnpg.io                 # any version, any kind
    - operator.victoriametrics.com/v1beta1/VMServiceScrape # one kind only
  classes:
    - name: ssd-replicated
      type: storage.k8s.io/v1/StorageClass
      default: true
    - name: nvme-local
      type: storage.k8s.io/v1/StorageClass
      serves: [fast]
    - name: public
      type: gateway.networking.k8s.io/v1/Gateway
      namespace: gateway-system
      default: true
      serves: [public]
      tls: gateway
      hostnames: ["*.example.com", "*.example.net"]
      preferred: "*.example.com"
      trafficFrom:
        - namespace: gateway-system
          podSelector:
            matchLabels:
              app.kubernetes.io/name: envoy
    - name: letsencrypt
      type: cert-manager.io/v1/ClusterIssuer
      default: true
      serves: [public]
      zones: [example.com, example.net]
    - name: vault
      type: external-secrets.io/v1/ClusterSecretStore
      default: true
      keyPattern: "apps/{namespace}/{name}/{secret}"
  metrics:
    trafficFrom:
      - namespace: monitoring
        podSelector:
          matchLabels:
            app.kubernetes.io/name: vmagent
  facts:
    clusterName: prod-eu-1
    environment: production
    custom:
      costCenter: cc-4711
```

### Served APIs: `apis`

An entry is a `group`, a `group/version` or a `group/version/Kind`. Listing an API says that a
controller acts on its objects, not only that the CRD is installed. A kind that the API server
alone serves is never listed.

The type of every class is served too, by its API group and version, so a class needs no line
here. `networking.k8s.io/v1/NetworkPolicy` is the exception: only that exact entry counts,
because a cluster stores a NetworkPolicy whether or not anything enforces it. A class of type
`IngressClass` and the entry `networking.k8s.io/v1` do not imply it.

A library caller asks with `ClusterProfileSpec.ServesAPI`, which takes one
`group/version/Kind`.

### Classes: `classes`

A class is one real instance on the cluster, under its real name. Its `type` is one of six:

| `type` | Settings beside `name`, `type`, `serves` and `default` | Property set |
|---|---|---|
| `storage.k8s.io/v1/StorageClass` | none | storage |
| `gateway.networking.k8s.io/v1/Gateway` | `namespace` (required), `tls` (required), `hostnames`, `preferred`, `trafficFrom` | route |
| `networking.k8s.io/v1/IngressClass` | `hostnames`, `preferred`, `certificateHostnames`, `trafficFrom`, `auth`, `controller` | route |
| `cert-manager.io/v1/ClusterIssuer` | `zones` | issuer |
| `external-secrets.io/v1/ClusterSecretStore` | `keyPattern` | store |
| `snapshot.storage.k8s.io/v1/VolumeSnapshotClass` | `copyStorageClass` | snapshot |

- `name`, `type` and `namespace` together are unique. A StorageClass `standard` and an
  IngressClass `standard` are two classes.
- `serves` takes the aliases of the
  [vocabulary](https://github.com/go-kure/launcher/blob/main/docs/oam/vocabulary.md) for the
  class's type. A store and a snapshot class have no aliases.
- An alias is served by at most one class of each type, and within one property set at most one
  class is the default. So an IngressClass and a Gateway may both serve `public`. `ingress` then
  takes the IngressClass and `httproute` the Gateway. `expose` takes the one of the default route
  class's type, or of the type its `classType` (`ingress` or `gateway`) names; with no default
  route class and no `classType` the build stops and names both classes. `platform.domain`
  follows the default route class in the same way and stops where there is none, also where the
  call gives a default.
- `tls` says who holds a Gateway's certificates. It takes `gateway`, the Gateway's own
  listener. `listenerSet` is designed and not built yet.
- `hostnames` are the host names the router takes for the class; on a Gateway, the host names of
  its listeners. A route written without host names answers for the names of those listeners, so
  the class's `hostnames` still bound it.
- `preferred` is one of the class's own `*.` wildcards in `hostnames`.
- `certificateHostnames` are the host names the controller of an IngressClass holds a certificate
  for, and launcher believes the list. An `expose` whose routed hosts they all cover, server
  aliases included, and that writes no `certificateSecret`, gets a TLS entry without `secretName`
  and asks no ClusterIssuer; a `secretName` or a cert-manager annotation on it is refused
  ([the trait](https://github.com/go-kure/launcher/blob/main/pkg/oam/builtin/traits/README.md#the-expose-trait)).
  A wildcard covers one label, unlike in `hostnames`, and `"*"` is refused. The list bounds no
  host: `hostnames` does.
- `trafficFrom` lists where the router connects from. Each source is a `namespace` and, optionally,
  a `podSelector` with `matchLabels`, or `ciliumEntity: ingress` alone, for the traffic of Cilium's
  own Gateways and Ingresses. A class with an entity needs `apis` to serve
  `cilium.io/v2/CiliumNetworkPolicy`, and its routes get a CiliumNetworkPolicy, `<component>-allow-ingress-entity`
  ([design](https://github.com/go-kure/launcher/blob/main/docs/kurel/design.md), §5.1).
- `auth` is the external sign-in of an IngressClass: `url` (required: an absolute `http` or
  `https` address without a query or a fragment), `signinURL` and `responseHeaders`, one header
  name in each entry (letters, digits, `-` and `_`). **It works only with the
  ingress-nginx controller, so a class with `auth` states `controller: ingress-nginx`**; without it
  the class is refused.
- `controller` names the program behind an IngressClass. The only value is `ingress-nginx`, the
  Kubernetes project of that name; any other is refused, `nginx` included, and so is one written
  empty. The word is believed, not checked against the cluster. `auth` needs it, and so do
  `expose` with `redirectTo` or `stripPath`. Without it launcher writes no HTTPS redirect annotation
  on an Ingress with TLS, and the build report says so.
- `copyStorageClass` is the StorageClass of the volume a `volsync` backup copies into, for a
  VolumeSnapshotClass. It names a `StorageClass` class of the same profile. Another name is
  refused, and so is one written empty.
- A setting that the type does not take is refused, also when it is an empty list.
- `keyPattern` names the store key of a secret. It may hold `{namespace}`, `{name}` (the
  application) and `{secret}`. Another brace is refused, and so is a pattern written empty. A
  pattern without `{secret}` gives one store entry to the secrets of an application that use one
  store and write no `remoteKey`, so two keys of one name read the same value unless `properties`
  sets them apart.

**Storage classes in a build.** A `pvc` trait writes `class: fast`, `bulk`, `local` or `shared`.
`fast`, `bulk` and `local` take the class that serves them, else the default class, with a warning.
`shared` needs a class that serves it, and makes the claim `ReadWriteMany` unless
`accessModes` is written. A claim that names no class, from a `pvc` trait, a
`persistentvolumeclaim` component, a `statefulset` claim template or a `webservice` or
`worker` volume, takes the default `StorageClass` class. With no default the name is left
out, and the cluster's own default applies. A claim that exists keeps its class: a change
of the default, or of the class that serves an alias, does not move it, and the API server
refuses the change of `storageClassName`.

**Snapshot classes in a build.** A `volsync` trait writes `volumeSnapshotClassName`, the name of a
`VolumeSnapshotClass` class, or nothing. A written name must be a listed one; a trait that writes
none takes the default class, and the `copyStorageClass` of the class it takes becomes its
`storageClassName` unless one is written. Where the profile lists no snapshot class, neither is
filled, the cluster's own default applies, and a build that takes a snapshot with no class named
warns. `storageClassName`, and the two names of `restore`, are not checked against the profile.
Where it lists some and marks none default, a trait that names none is refused, also with
`copyMethod: Direct` and no `restore`.

**Issuer classes in a build.** A `certificate` trait writes `class: public` or `internal`, and
never an issuer name. `public` needs a class that serves it. `internal` takes the class that
serves it, else the default `ClusterIssuer` class, with a warning. A trait that writes no `class`
takes the default class. Where that leaves no issuer, the build fails.

**Store classes in a build.** An `external-secret` trait writes `store`, the name of a
`ClusterSecretStore` class, or nothing. The written name must be a listed one; a trait that writes
none takes the default class. Where that leaves no store, the build fails. A store has no aliases. `keyPattern` is read by the `secret` trait
only: `{namespace}`, `{name}` (the application) and `{secret}` are filled in to make the key in the
store. A `secret` trait writes `store` too, or nothing; where the profile lists no store at all it
writes no ExternalSecret instead of failing. The `external-secret` trait names a ClusterSecretStore only: for a
namespaced SecretStore, write an `externalsecret` component.

### `networkPolicies`, `metrics` and `facts`

- `networkPolicies: unenforced` says that the cluster stores NetworkPolicies and enforces none.
  It is the only value, and it cannot stand beside the NetworkPolicy entry in `apis`.
- `metrics.trafficFrom` lists where the metrics collector connects from, each source a `namespace`
  and, optionally, a `podSelector`, as in a class's `trafficFrom`. It takes no `ciliumEntity`. A
  `metrics` block needs at least one source.
- `facts` takes the well-known names of the
  [vocabulary](https://github.com/go-kure/launcher/blob/main/docs/oam/vocabulary.md). Any other
  fact goes under `facts.custom`.

In `apis`, `classes`, `metrics`, `networkPolicies` and `facts` a field that is an empty string
reads as left out, and a `null` is refused, also a key or a list entry with nothing after it.
An empty string as a list entry is judged as a value, and as a value under `facts.custom` it
stays an empty string.

### Field reference

| Field | Type | Description |
|---|---|---|
| `metadata.name` | string | Identifies the cluster; referenced in build tooling |
| `spec.kubernetesVersion` | string | The Kubernetes release the cluster runs, optional: `1.35`, `v1.35` or `v1.35.2`, the forms `helm template --kube-version` takes; a feature gate reads major.minor, and only major `1` is accepted. When set, `kurel build` refuses an authored property whose Kubernetes feature gate is off by default at that release, and the version changes what a chart renders: a chart launcher renders itself is rendered for that release, patch level included (see "Target Kubernetes version" below). Absent means unknown: nothing is checked and the build is what it was before the field existed. A release newer than the `k8s.io/api` version launcher is built against is a valid target and reads as every known gate on. |
| `spec.featureGates` | map of string to bool | Optional. Overrides, per gate, the state `spec.kubernetesVersion` implies, for a cluster that sets a gate other than the release default. A gate set `true` is on and a gate set `false` is off, at any version. A name outside the gate table (see "Target Kubernetes version" below) is refused with the known names, and the field needs `spec.kubernetesVersion`: a profile that sets one without the other is refused with `spec.featureGates needs spec.kubernetesVersion`. |
| `spec.apis` | list of strings | Optional. The APIs a controller on the cluster acts on (above). |
| `spec.classes` | list | Optional. The cluster's classes (above). |
| `spec.metrics.trafficFrom` | list | Optional. Where the metrics collector connects from. A build allows that traffic to a monitored component behind a NetworkPolicy. |
| `spec.networkPolicies` | string | Optional. `unenforced`, or absent (above). Under `unenforced`, `kurel build` leaves out the NetworkPolicies launcher generates and its report lists them. A NetworkPolicy the package writes itself is refused: guard it with `when`. |
| `spec.facts` | map | Optional. Well-known facts by name, others under `custom`. A package reads one with `platform.fact`. |
| `spec.policy` | map | Optional. What the cluster allows that a build refuses otherwise: `allowHostNetwork`, `allowPrivileged`, `allowHostPID`, `allowHostIPC`, `allowHostPathVolumes`, each a bool and false when not written. `kurel build` and `kurel validate` build under them; a library caller of the transformer gives its own `TransformContext.Policy`. |

### Target Kubernetes version

`spec.kubernetesVersion` tells a build which Kubernetes release the cluster runs, so a
field the cluster cannot accept is refused at build time instead of at apply time
(go-kure/launcher#1183). It is the same idea as `helm template --kube-version`, and the
same string works in both.

- **Absent means unknown.** Nothing is checked, the published schemas read as before, and
  every existing document and profile builds exactly as it did. The feature-gate check never
  changes what an accepted document renders to.
- **It changes what a chart renders** (go-kure/launcher#2318). A chart launcher renders
  itself (`helmtemplate`, and `helm` with `delivery: template`) is rendered for this
  release, patch level included, and is refused when its `kubeVersion` constraint does not
  fit it. That is `kurel.Render` of an `Application` and a library caller's transform; a
  package build renders no chart.
- **A gated property is refused, never adapted.** Some properties are behind a Kubernetes
  feature gate that is off by default on older releases. The schema names the gate
  (`PropertySchema.Gate`, published as `gate`). When the profile's version is below the
  release where the gate is on by default, an authored value is refused with the
  property's path, the gate, that release and the profile's version. Falling back to
  another shape (an image volume as an init container, say) needs a design per field and
  is not done.
- **The table.** `pkg/oam/featuregates.go` holds one row per gate: its name and the first
  release where its Default is true, read from the Kubernetes feature gates reference. Two
  tests keep it honest: every `Gate` a built-in schema carries names a row, and every row is
  carried by at least one schema or listed in `oam.CodeCheckedGates` (a gate that code
  checks on generated objects, with no property to name it).

  | Gate | On by default from | Properties |
  |---|---|---|
  | `EnvFiles` | 1.35 | `env[].valueFrom.fileKeyRef` |
  | `ContainerRestartRules` | 1.35 | `restartPolicyRules` (an init container's on the workload kinds; any container's on the raw-PodSpec kinds below), and on the workload kinds the values `Never` and `OnFailure` of an init container's `restartPolicy` (`Always` is accepted at every version; on the raw-PodSpec kinds the same values are checked through `valueGatedPaths`, and a regular container's `restartPolicy` is gated whole, go-kure/launcher#1330) |
  | `PodLevelResources` | 1.34 | `podResources` (the pod kinds' `resources`) |
  | `HostnameOverride` | 1.35 | `hostnameOverride` |
  | `PreferSameTrafficDistribution` | 1.34 | the values `PreferSameZone` and `PreferSameNode` of `service`'s `trafficDistribution` (`PreferClose` is accepted at every version) |
  | `RelaxedServiceNameValidation` | 1.36 | no property: the name of a generated Service that starts with a digit, checked on the objects (below) |

  A gate that covers single values of an enum is named per value (`PropertySchema.ValueGates`,
  published as `valueGates`); the refusal then names the value as well
  (go-kure/launcher#1230).

- **A cluster that differs from its release says so in `spec.featureGates`**
  (go-kure/launcher#1231). An entry replaces the table's answer for that gate, in both
  directions: `HostnameOverride: true` accepts the field at 1.34, and
  `HostnameOverride: false` refuses it at 1.36. A refusal an entry caused names
  `spec.featureGates` and the value it set, not the version. The override reaches the
  authored-property check and the Service-name check on the generated objects alike. It
  only refuses or accepts, so an accepted document renders the same with or without it.
  The profile must state `spec.kubernetesVersion` too: with no version nothing is checked,
  and a gate map next to no version would be a half-check, so the parse refuses it. There
  is no lock or removal state: an entry is honoured on either side of a gate's upstream
  lifecycle, including a release where Kubernetes has locked or removed the gate, and
  launcher does not tell the author that the entry no longer changes the cluster.

- **Open schemas name their gated paths.** The check walks the declared schema, so it stops
  at an object that declares no `Properties`. The raw-PodSpec kinds (`pod`, and the kinds
  that take a pod template: `podtemplate`, `replicaset`, `replicationcontroller`) leave
  their containers and template spec open, as does the `template` of `cnpg-pooler`
  (go-kure/launcher#1321), so the open node carries
  `PropertySchema.GatedPaths` (published as `gatedPaths`): gate-relative paths to the gate
  that field needs, such as `env[].valueFrom.fileKeyRef` to `EnvFiles`. The check reads it
  and refuses the same way as for a declared `Gate`, naming the authored path
  (`template.spec.containers[0].env[0].valueFrom.fileKeyRef`). The raw-kind decode matches
  field names case-insensitively, so the check does too: every key of an open object that
  matches a path key in any case is walked, and the refusal names the spelling the author
  wrote (`template.spec.HostnameOverride`). Property validation does not
  read it, so what a document is accepted as is unchanged. The paths are
  `env[].valueFrom.fileKeyRef` and `restartPolicyRules` of `containers[]` and
  `initContainers[]`, the `restartPolicy` of `containers[]`, and `hostnameOverride` and `resources` of the pod
  spec (`template.spec.*` on a pod template and on the `cnpg-pooler` template). A path
  that gates single values sits in `PropertySchema.ValueGatedPaths` (published as
  `valueGatedPaths`), a map from a path to a map from a value to its gate: the
  `restartPolicy` of `initContainers[]` is there with `Never` and `OnFailure`, from the
  same table as the shorthand (go-kure/launcher#1330). Declaring them as nested `Properties`
  instead would make the validator type-check and null-strip them, which changes what is
  accepted (go-kure/launcher#1245). A test holds every gate a `gatedPaths` value names to a
  row of the table and every path to a field of the Kubernetes type.
- **Newer than launcher knows.** A release above the `k8s.io/api` version launcher is built
  against is a valid target: a newer cluster is not wrong. The table then reads every gate
  it knows as on, and says nothing about a gate it does not know.
- **A cluster that changed a gate** against its default says so in `spec.featureGates`,
  which overrides the table per gate (go-kure/launcher#1231, above). Adapting instead of
  refusing is a follow-up (go-kure/launcher#1232).
- **A Service name is checked on the objects, not on a property.** Below 1.36 the API
  server holds a Service name to a DNS-1035 label (`RelaxedServiceNameValidation` is off),
  which refuses a leading digit. The check reads the generated objects, so a default name, a
  `Naming` hook's answer and a role override are held the same as an authored name: a core
  `v1` Service (`metadata.name`), a CloudNativePG `Pooler` (`metadata.name`), a
  CloudNativePG `Cluster` (`spec.managed.services.additional[].serviceTemplate.metadata.name`)
  and the Prometheus operator's `Prometheus`, `PrometheusAgent`, `Alertmanager` and
  `ThanosRuler` (`spec.serviceName`, the only kinds of its API that have the field), whose
  operators create or look up the Service. The check reads the object as the writer writes
  it (its JSON, kind and apiVersion included), so a list or number built in Go is read as a decoded one is; an object of
  these kinds that does not encode as JSON is refused below 1.36 as a violation of its
  owning component, since the name it holds cannot be read. The refusal is a
  violation of the owning component, and names the object, the field, the gate, release 1.36
  and the profile's version. A `statefulset`'s `serviceName` is not checked: the API server
  validates it as a DNS-1123 label at every release, and the Service it names is a
  `service` component's, which is. An Ingress backend naming such a Service is not checked
  separately.
- **Where it runs.** `kurel build` reads the profile's version and its `spec.featureGates`
  and passes both to `ValidateAuthoredPropertiesForTargetWithGates`. A library caller does
  the same itself; `ValidateAuthoredPropertiesForTarget` is that call with no gates, so it
  ignores a profile's overrides, and `ValidateAuthoredProperties` takes no
  version and checks no gate. The Service name check runs later, when the objects are
  generated (`oam.GenerateApplications`), from `TransformContext.TargetVersion` and
  `TransformContext.FeatureGates`: a caller that leaves `TargetVersion` unset gets no check,
  and a caller that transforms and never generates sees no refusal. `kurel build` sets both
  from the same profile.

### Strictness

Launcher rejects unknown fields in `cluster.yaml`. A `ClusterProfile` with unrecognised
keys is a build error. That includes the fields a downstream platform may add to its own cluster
profile, such as delivery wiring, catalog or registry references and component-variant selection.
See `design-gvk.md` for the parser strictness rationale.

---

## 3. Class Resolution

The engine fills a property of a trait or a component from the profile only through a class. A
trait property that takes a
class holds an alias (`class: fast`) or a class name (`store: vault`), or is left unwritten. The
engine resolves it against `spec.classes` before the handler runs, and the handler receives the
class name. What an unwritten property and an unserved alias give depends on the class type: see
"Classes: `classes`" in §2. A component takes a default class only where its handler implements
`ComponentClassFiller`, for the StorageClass of a claim.

---

## 4. Precedence

A value the application writes wins over a default: a claim's `storageClassName`, `""` included,
or a `volsync` trait's `storageClassName`. A class fills only what is left unwritten. A written
class name must be one the profile lists, except where §2 says it is not checked.

---

## 5. Example Cluster Profiles

### nginx ingress + cert-manager (Let's Encrypt) + Vault ESO

```yaml
apiVersion: launcher.gokure.dev/v1alpha1
kind: ClusterProfile
metadata:
  name: prod-nginx
spec:
  classes:
    - name: letsencrypt-prod
      type: cert-manager.io/v1/ClusterIssuer
      default: true
      serves: [public]
    - name: nginx
      type: networking.k8s.io/v1/IngressClass
      controller: ingress-nginx
      default: true
      serves: [public]
    - name: vault-backend
      type: external-secrets.io/v1/ClusterSecretStore
      default: true
```

### Gateway API + cert-manager (internal CA) + AWS Secrets Manager

```yaml
apiVersion: launcher.gokure.dev/v1alpha1
kind: ClusterProfile
metadata:
  name: prod-gateway
spec:
  classes:
    - name: internal-ca
      type: cert-manager.io/v1/ClusterIssuer
      default: true
      serves: [internal]
    - name: prod-gateway
      type: gateway.networking.k8s.io/v1/Gateway
      namespace: gateway-system
      tls: gateway
      default: true
      serves: [public]
    - name: internal-gateway
      type: gateway.networking.k8s.io/v1/Gateway
      namespace: gateway-system
      tls: gateway
      serves: [internal]
    - name: aws-secretsmanager
      type: external-secrets.io/v1/ClusterSecretStore
      default: true
```

### Minimal (ingress only)

```yaml
apiVersion: launcher.gokure.dev/v1alpha1
kind: ClusterProfile
metadata:
  name: staging-minimal
spec:
  classes:
    - name: traefik
      type: networking.k8s.io/v1/IngressClass
      default: true
      serves: [public]
```

---

## 6. Handlers that need a class

A trait handler that takes a class only for some traits, and cannot do without it then,
implements `TraitRequiredClass` (defined in `pkg/oam`):

```go
type TraitRequiredClass interface {
    RequiredClass(properties map[string]any) string
}
```

It returns the class property these properties need a class for, or `""` where the trait takes
none. The build fails where the profile has no class to give that property. Without the
interface, every class property of a trait is resolved, and one of the type `class` with no
class to take is left out. A string that declares `of` takes a class by its name instead: the
build fails where there is none to take. An `ofOptional` property is left out only where it is
unwritten, or null, and the profile lists no class of its types.
