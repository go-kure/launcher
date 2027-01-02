---
title: "Workload traits"
weight: 10
---

Five built-in traits change the workload of the component they are attached to: `env`, `env-from`,
`volume`, `sidecar` and `init-container`. They add an environment variable, an `envFrom` source, a
volume with its mounts, a container, or an init container, without a custom handler. An author
writes them on a component under `traits:`, and a [trait document](trait-documents.md) can ask for
them through `carrierTraits`. The set is closed on purpose: launcher has no general patch format,
because each operation here has its own policy check.

Each trait takes **one entry** of the component's own property of the same meaning: `env`,
`envFrom`, `volumes`, `sidecars` and `initContainers` of a `webservice` or `worker`. The component
and the trait read the entry with one parser, so a key means the same on both, and a key the entry
does not have is refused by name. Several entries are several traits. The Trait Kinds of two of
them are written with a hyphen, `env-from` and `init-container`; the component's properties are
`envFrom` and `initContainers`.

## Where a trait writes

A trait writes into the pod of a workload that its component builds: a Deployment, StatefulSet,
DaemonSet, ReplicaSet, ReplicationController, Job, CronJob or Pod, whether a launcher kind built it,
a `manifests` source yields it or a chart renders it. The pods of a custom kind that a definition
declares, and a `passthrough` object, are not read: a trait on such a component is refused.

Two properties name the target. Each takes one name or a list of names.

| Property | Value | May be left out |
|---|---|---|
| `workload` | `<Kind>/<name>`, such as `Deployment/shop`. The kind is matched exactly, so `deployment/shop` names nothing. A name that matches more than one workload (the same name in two namespaces) is refused. | When the component builds exactly one workload. |
| `container` | A container name. A name matches the pod's containers and init containers together. | Only on a `webservice` or a `worker`, where it means the main container, named after the component. |

`sidecar` and `init-container` add a container, so they take `workload` and no `container`.
Nothing is chosen by position: there is no "the first container". A name that does not exist is
refused, and the refusal lists the real ones (not for a chart rendered with `secretValues`, see
[below](#what-the-policy-judges)). A name used twice in one list is refused. A list of
workloads and a list of containers mean every listed container in every listed workload.

A chart that renders more than one workload needs the names. The names are those of the chart
version in use, so a chart that renames a workload between versions refuses the old name:

```yaml {check="snippet"}
traits:
  - type: env
    properties: {workload: Deployment/store-api, container: api, name: LOG_LEVEL, value: debug}
  - type: sidecar
    properties: {workload: [Deployment/store-api, Deployment/store-worker], name: shipper, image: "ghcr.io/example/shipper:1.2"}
```

## env

One entry of `env`: `name` (required), and `value` or `valueFrom` with `secretKeyRef`,
`configMapKeyRef`, `fieldRef` or `resourceFieldRef`. An entry with neither sets an empty value, and
a non-empty `value` beside `valueFrom` is refused. The variable is appended after the container's
own.

```yaml {check="build" profile="examples/cluster-profiles/minimal.yaml"}
apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: shop
spec:
  components:
    - name: web
      type: webservice
      properties: {image: "ghcr.io/example/shop:v1.0.0", port: 8080}
      traits:
        - type: env
          properties:
            name: DB_PASSWORD
            valueFrom: {secretKeyRef: {name: db, key: password}}
```

Refused:

- **A variable the container already has**, whoever wrote it. The refusal names the earlier writer
  as "an earlier env trait" where one set it, and as "the component" otherwise (the component's own
  config, a chart, a manifests source, or a container that a `sidecar` or `init-container` trait
  added). It names the variable and never a value. The component's own `env` still accepts a
  repeated name; only the trait adds the rule.
- **`valueFrom.fileKeyRef`.** It reads a file from a volume that the trait would have to check. Set
  it on the component, or use a Secret or ConfigMap key.

## env-from

One entry of `envFrom`: an optional `prefix` and exactly one of `configMapRef` and `secretRef`,
each with a `name`. It is appended to the container's `envFrom`.

```yaml {check="build" profile="examples/cluster-profiles/minimal.yaml"}
apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: shop
spec:
  components:
    - name: web
      type: webservice
      properties: {image: "ghcr.io/example/shop:v1.0.0", port: 8080}
      traits:
        - type: env-from
          properties:
            prefix: APP_
            configMapRef: {name: shop-settings}
```

It makes no collision check: the keys of a ConfigMap or Secret are not known when the package is
built, and Kubernetes lets an explicit `env` variable win over an imported key of the same name.

## volume

One entry of `volumes`: `name`, `type`, `mountPath` (required), the keys of the source, and the mount
keys (`readOnly`, `subPath`, `subPathExpr`, `mountPropagation`, `recursiveReadOnly`). The volume is
added once to each named workload's pod, and mounted in each named container, init containers
included.

```yaml {check="build" profile="examples/cluster-profiles/minimal.yaml"}
apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: shop
spec:
  components:
    - name: web
      type: webservice
      properties: {image: "ghcr.io/example/shop:v1.0.0", port: 8080}
      traits:
        - type: volume
          properties: {name: logs, type: emptyDir, mountPath: /logs}
```

With `type: pvc` and `claimName`, the trait mounts an existing claim. It creates none:

```yaml {check="snippet"}
traits:
  - type: volume
    properties: {name: media, type: pvc, claimName: shop-media, accessModes: [ReadWriteMany], mountPath: /media}
```

`accessModes` states the modes of that claim, `ReadWriteOnce` when left out. A claim with
`ReadWriteOnce` or `ReadWriteOncePod`, and without `ReadWriteMany`, holds every Deployment it is
mounted into to one pod, as with the component's own claim on a `webservice` or `worker`: more than
one replica, a written rolling update and a `scaler` with `maxReplicas` above 1 are refused, and an
unwritten strategy is set to `Recreate`. Write `ReadWriteMany` when the existing claim has it. Other
workload kinds are not checked.

Refused:

- **A volume name the pod already has**, as a volume, a raw block device in any container, a mount
  in the pod's first container, or a claim template of the StatefulSet the trait names; and **a
  mount path** a named container already uses. A mount of that name in a later container or an init
  container is not seen: the name stays accepted there, because a sidecar may mount a volume that a
  trait adds.
- **A `pvc` volume without `claimName`.** This trait creates no claim. The `pvc` trait with
  `mountPath` creates one and mounts it.
- **A raw block device** (`devicePath`, `volumeMode: Block`), and a claim that the named pod
  attaches as one or that the component generates as one. Attach it on the component. The mode of any
  other claim, a `pvc` trait's included, is not checked.
- **`size`, `storageClass` and `claimObjectName` on a `pvc` volume.** They describe a claim to
  create.
- **`type: image`.** The policy holds an image volume's reference to its image reference level,
  which a trait does not see. Set it on the component.
- **A `Bidirectional` mount in a container that is not privileged.**
- **A `hostPath` volume** unless the environment policy allows one, and an `ephemeral` volume over
  the policy's storage maximum: the [pod check](#what-the-policy-judges) reads both.

## sidecar

One entry of `sidecars`: `name` and `image` (required), and the other keys of a container
(`command`, `args`, `env`, `envFrom`, `resources`, `securityContext`, `workingDir`, `volumeMounts`,
`volumeDevices`, `ports`, `probes`, `lifecycle`, `imagePullPolicy`, `terminationMessagePath`,
`terminationMessagePolicy`, `stdin`, `stdinOnce`, `tty`, `resizePolicy`). The container is added to the pod of each named
workload. A volume it mounts is declared by a `volume` trait or by the component; a mount of a
name that no entry declares is accepted, as on the component.

```yaml {check="build" profile="examples/cluster-profiles/minimal.yaml"}
apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: shop
spec:
  components:
    - name: web
      type: webservice
      properties: {image: "ghcr.io/example/shop:v1.0.0", port: 8080}
      traits:
        - type: sidecar
          properties:
            name: shipper
            image: "ghcr.io/example/shipper:1.2"
            ports: [{name: metrics, containerPort: 9100}]
```

Refused:

- **A container name or a port name the pod already uses**, and **a volume used in the wrong mode**
  (a Block volume mounted, or a device that names a volume that is not Block). These are the
  component's own checks, run again against the pod of each named workload. The mode of a claim
  that the component only references, or of a `pvc` or `volume` trait's claim, is read off the pod: a volume a
  container already attaches as a device counts as Block, so a mount of it is refused, and one a
  container already mounts counts as a filesystem, so a device that names it is refused. Where the
  pod does neither, the mode is not known to the build, and a mount or a device that names such a
  volume is left out of the mode check.
- **A regular sidecar on a Job or a CronJob.** A container that never exits keeps the Job from
  completing. The refusal names the alternative: an `init-container` with `restartPolicy: Always`.
- **A limit written `unlimited`, and `fileKeyRef` in the container's `env`.** Set either on the
  component.

## init-container

One entry of `initContainers`, as for `sidecar`, with `restartPolicy` and `restartPolicyRules` (the
rules are not accepted with `restartPolicy: Always`). The container is added to the
init containers of the pod of each named workload. Every kind of workload takes it. With
`restartPolicy: Always` it is a native sidecar, which Kubernetes stops when the main containers
finish: the form to use on a Job or a CronJob. Only then does it take `ports`, `probes` and
`lifecycle`.

```yaml {check="build" profile="examples/cluster-profiles/minimal.yaml"}
apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: shop
spec:
  components:
    - name: web
      type: webservice
      properties: {image: "ghcr.io/example/shop:v1.0.0", port: 8080}
      traits:
        - type: init-container
          properties:
            name: wait-for-db
            image: "ghcr.io/example/tools:1.0"
            command: [sh, -c, "until nc -z db 5432; do sleep 1; done"]
```

The refusals of `sidecar` apply here too, except the one for a Job or a CronJob.

## What the policy judges

A forbid, allow or require list of the environment policy judges these traits as it judges any
trait, by the plain name (`sidecar`) or the full identity (`sidecar.launcher.gokure.dev@v1`). It
judges a trait that a trait document asks for through `carrierTraits` too. So a policy that
forbids `sidecar` refuses an application that reaches it through a trait document, and an allow
list that names the document's trait must name `sidecar` as well. The list refusal names the Trait
Kind only.

When the objects are generated, the engine compares the pod with the one the component's own
config builds, and holds what the traits added or changed to the gates a component's own container
meets: the registries, privileged containers, capabilities, host namespaces and host paths, the
other volume sources, and the cpu and memory maxima. It judges the final pod: a violation that a
later trait corrects is not refused. On a refusal it replays the traits in order and names the
first one after which the refusal holds. Probes and lifecycle hooks of a container that a trait added are held to the credential
header check. A container a trait adds is also held to the policy's image reference level and,
where the policy defaults a cpu limit, must set `resources.limits.cpu`: a trait applies no policy
default. A refusal names the trait and, when a trait document asked for it, the document. It names
a workload by its kind and position, never by its name.

A component of a chart that is rendered with `secretValues` is the exception, for a refusal at
generation: one that reads the rendered objects, such as an unknown workload or container, a
collision, or the pod check. Its text can quote a rendered object, which can repeat a secret, so
the report names only the component and says the cause is withheld. Render with placeholder values
in `values` to read it. The target lists, the writers of a collision and the document are not in
that report. A refusal that reads only the trait's own properties, such as an unsupported `pvc`
volume, is reported as usual.

## A specific trait over them

A trait document builds a specific trait from these five. [`examples/redis-trait`](https://github.com/go-kure/launcher/tree/main/examples/redis-trait)
defines a `redis` trait that asks for a `sidecar` on its carrier:

```yaml {check="snippet"}
carrierTraits:
  - id: cache
    type: sidecar.launcher.gokure.dev@v1
    properties:
      name: redis
      image: "${ inputs.image }"
      ports:
        - {name: redis, containerPort: 6379}
```

The application writes `redis.example.org@v1` under `traits:`, and the Deployment gains a `redis`
container. The document may leave out `workload` because it supports only `webservice`, which
builds one workload. Nothing of this ships in the binary.

## Not covered

- **A claim to create, a raw block device, an `image` volume and `fileKeyRef`, in these traits.**
  Refused; set them on the component, or create and mount a claim with the `pvc` trait.
- **The pods of a custom kind and of a `passthrough` object.**
- **The bounds of an input that a trait document passes to one of these traits.** They are not
  derived, as for any carrier trait ([Trait documents](trait-documents.md#limits)); the pod check
  still refuses what breaks the policy.

## The other traits that write into a pod

Five older traits write into a pod too, and take the same target properties (go-kure/launcher#2023); `pvc`
joins them with its `mountPath` (go-kure/launcher#2074):

| Trait | Takes | Writes |
|---|---|---|
| `configmap`, with `mountPath` | `workload`, `container` | The volume once in each named pod, the mount in each named container. A named workload in a namespace other than the ConfigMap's is refused. |
| `pvc`, with `mountPath` | `workload`, `container` | The claim's volume once in each named pod, the mount in each named container. A `ReadWriteOnce` or `ReadWriteOncePod` claim without `ReadWriteMany` holds each named Deployment to one replica and `Recreate`. A named workload in a namespace other than the claim's is refused. |
| `external-secret`, with `envFrom` or `mountPath` | `workload`, `container` | The `envFrom` and the mount in each named container, the volume once in each named pod. A named workload in a namespace other than the Secret's is refused. |
| `security-context` | `workload` | The security contexts of the named pod, every container and init container of it. |
| `metadata`, with `podMetadata` | `workload` | The pod template metadata of the named workload. `labels` and `annotations` still go on every object. |
| `topology-spread` | `workload` | The spread constraints of the named Deployment. A workload that is not a Deployment is refused. |

The same rules hold: `workload` may be left out only when the component builds one workload, and
`container` only on a `webservice` or a `worker`. A target is refused where the trait would write no
pod: `configmap` or `pvc` without `mountPath`, `external-secret` with neither `envFrom` nor `mountPath`,
`metadata` without `podMetadata`. The ConfigMap, the claim and the ExternalSecret are built as before.

This changes output before GA, with no compatibility path. The five older traits used to write every
workload they found, and the two mount traits wrote the first container. A component that builds
several workloads and asks one of them for a pod write, or a mount with no `container` on a type that
is not a `webservice` or a `worker`, is now refused until the target is named. A trait that asks for no
pod write (an emit-only ConfigMap or ExternalSecret, `metadata` with object `labels` only) needs none.

The full property lists, the refusal texts and the checks are in the
[Trait Handlers](../oam-traits.md) reference.

## The traits that write beside the pods

`networkpolicy`, `rbac`, `ingress` and `httproute` write an object in the application's namespace
that selects pods, grants to a ServiceAccount or sends to Services of that namespace only. On a
`manifests` or `helmtemplate` component, a rendered workload in another namespace is refused by
`networkpolicy`, and a backend Service rendered only in another namespace is refused by `ingress`,
`httproute` and `expose` (go-kure/launcher#2125). `rbac` reads the account from the rendered pods:
every workload must be in the application's namespace, and where they name no account or run as
several, write `serviceAccountName` on the trait. With it written, `rbac` refuses only where the pods
that run as that account are all in another namespace. The full rules are in the
[Trait Handlers](../oam-traits.md) reference.
