---
title: "Write a platform file"
weight: 5
---

A platform file says what one cluster offers. It holds one `ClusterProfile`. A package says what
it needs; the platform file says what that is on this cluster.

Building a package is a **published prerelease** (see the [status words](../../#status-words)).
Use `kurel` from `v0.2.0-beta.29` or later; the [install page](install/) shows how to get it.

## The package this page uses

This page uses the package that [Write a package](write-a-package/) ends with. If you followed
that page, keep your files. If not, save this as `hello/package.yaml`, the only file in `hello`.

```yaml {check="build" profile="examples/cluster-profiles/getting-started.yaml"}
apiVersion: launcher.gokure.dev/v1alpha1
kind: Package
metadata:
  name: hello.example.org
  version: v1.0.0
spec:
  inputs:
    image:
      type: image
      default:
        registry: example.org
        repository: hello
        tag: 1.0.0
    replicas:
      type: integer
      default: 1
      description: How many copies of the web component run
    worker:
      type: object
      enabledByDefault: false
      properties:
        replicas:
          type: integer
          default: 1
    host:
      type: string
      default: hello.example.com
  checks:
    - expr: "${ inputs.replicas >= 1 }"
      message: "replicas must be at least 1"
  components:
    - id: web
      type: webservice@v1
      properties:
        image: "${ inputs.image.ref }"
        port: 8080
        replicas: "${ inputs.replicas }"
      traits:
        - type: secret@v1
          properties:
            name: api
            description: The token the web component reads
            keys:
              - key: token
                env: API_TOKEN
        - type: expose@v1
          properties:
            class: public
            hostnames:
              - "${ inputs.host }"
    - id: worker
      type: worker@v1
      when: "${ inputs.worker.enabled }"
      properties:
        image: "${ inputs.image.ref }"
        replicas: "${ inputs.worker.replicas }"
```

## 1. Start with the empty file

`profile.yaml`:

```yaml {check="snippet"}
apiVersion: launcher.gokure.dev/v1alpha1
kind: ClusterProfile
metadata:
  name: my-cluster
spec: {}
```

It says that the cluster offers nothing beyond plain Kubernetes. Many packages build with it.

**No platform team?** Start with the empty file, ask what the package needs, and add what it
asks for.

```bash
kurel describe hello --profile profile.yaml
```

```text
...
Classes
  web  expose@v1 class  Gateway or IngressClass  public
      public  -> (none)
        if needed, a build says: no Gateway or IngressClass class of the Cluster Profile serves "public", and the default does not stand in: the default might be internal, and the application would be unreachable; the Cluster Profile lists no Gateway or IngressClass class
...
Secrets
  {name}-api  The token the web component reads
    keys token
    no secret store in the platform file
    read by web
...
```

A build stops for the same reason:

```bash
kurel build hello --profile profile.yaml
```

```text
Error: the package does not build

  component hello-web, trait expose, property class
    no Gateway or IngressClass class of the Cluster Profile serves "public", and the default does not stand in: the default might be internal, and the application would be unreachable; the Cluster Profile lists no Gateway or IngressClass class
    repair: add a Gateway or IngressClass class with serves: [public] under spec.classes in the cluster profile.
...
```

## 2. Classes and aliases

A **class** is one real thing on your cluster, such as an ingress class, a storage class, a
certificate issuer or a secret store. You give its real name and its full type.

A package need not know your names. It can write an **alias**, a word from a fixed list, and
the class says which aliases it serves:

| Kind of class | Aliases |
|---|---|
| StorageClass | `fast`, `bulk`, `local`, `shared` |
| Gateway, IngressClass | `public`, `internal` |
| ClusterIssuer | `public`, `internal` |

`default: true` marks the class that is used when a package names no alias.

Add the ingress class that the package asked for. Use the name of your own:

```yaml {check="snippet"}
spec:
  classes:
    - name: traefik
      type: networking.k8s.io/v1/IngressClass
      default: true
      serves:
        - public
```

`hello` now builds. `kurel` prints what you have to do:

```text
namespace "default": no -n given
Create these Secrets in namespace default before you apply (no secret store in the platform file):
  hello-api with token   (The token the web component reads)
...
```

### Backups on a cluster with two storage drivers

A backup takes a volume snapshot, and a snapshot works only with the storage driver of its volume.
Where your cluster has more than one driver, state it on each storage class and each snapshot class,
as `driver`. A storage class's driver is its `provisioner`, and a snapshot class has a `driver` of
its own:

```yaml {check="snippet"}
spec:
  classes:
    - name: block
      type: storage.k8s.io/v1/StorageClass
      default: true
      driver: rbd.csi.example.com
    - name: files
      type: storage.k8s.io/v1/StorageClass
      serves:
        - shared
      driver: files.csi.example.com
    - name: block-snapshots
      type: snapshot.storage.k8s.io/v1/VolumeSnapshotClass
      default: true
      driver: rbd.csi.example.com
    - name: files-snapshots
      type: snapshot.storage.k8s.io/v1/VolumeSnapshotClass
      driver: files.csi.example.com
```

A backup that names no snapshot class then takes the one of its volume's driver. Where your file
lists none of that driver, and states a driver for every snapshot class, a backup that takes a
snapshot stops the build, which says what is missing. A volume whose driver has no snapshots at all
can still be backed up with `copyMethod: Direct`.
[`kurel profile discover`](#start-from-your-cluster) writes `driver` from what your cluster shows.

## 3. Domains, certificates and a secret store

- `hostnames` on an ingress class says which host names it can serve.
- A `ClusterIssuer` class signs certificates; its `zones`, if you list them, say for which domains.
- A `ClusterSecretStore` class is a secret store. With one marked `default: true`, the build
  writes an `ExternalSecret` for the Secret of `hello` and tells you what to put in the store, so
  you do not create that Secret by hand.

`kurel` checks the names in this file when it reads it. One that Kubernetes would refuse, such as a
host name with upper case, stops every build, and the error says where in the file it is.

```yaml {check="snippet"}
spec:
  classes:
    - name: traefik
      type: networking.k8s.io/v1/IngressClass
      default: true
      serves:
        - public
      hostnames:
        - "*.example.com"
    - name: letsencrypt
      type: cert-manager.io/v1/ClusterIssuer
      default: true
      serves:
        - public
      zones:
        - example.com
    - name: vault
      type: external-secrets.io/v1/ClusterSecretStore
      default: true
```

With this file, the build asks for a value in the store:

```text
namespace "default": no -n given
Put these values in store "vault" before you apply:
  put token at hello/api in store vault   (The token the web component reads)
...
```

The warnings left out are not errors. Read them: some say what `kurel` could not decide from your
file, such as the HTTPS redirect of a class that names no `controller`.

## 4. Traffic rules and served APIs

`trafficFrom` says which pods the ingress controller runs in. With it, `kurel` writes a
NetworkPolicy that lets them reach your application.

```yaml {check="snippet"}
      trafficFrom:
        - namespace: traefik
          podSelector:
            matchLabels:
              app.kubernetes.io/name: traefik
```

Cilium's own Gateway and Ingress controllers run as no pods you can select. Their traffic is
Cilium's `ingress` entity, so write this entry instead, and add `cilium.io/v2/CiliumNetworkPolicy`
to `spec.apis`:

```yaml {check="snippet"}
      trafficFrom:
        - ciliumEntity: ingress
```

`kurel` then writes a CiliumNetworkPolicy for this traffic instead of a NetworkPolicy. The
entity stands for every Gateway and Ingress that Cilium runs, not only the one of this class.
`networkPolicies: unenforced`, below, leaves this policy out too.

A NetworkPolicy does nothing on a cluster whose network plugin does not enforce it. A build
that writes one needs the file to say which kind of cluster this is. With a `trafficFrom` that
names a namespace, and neither statement below, the build stops:

```text
Error: the package does not build

  component hello-web
    NetworkPolicy "hello-web-allow-ingress-traffic" (networking.k8s.io/NetworkPolicy) is refused in a package build: this build generates NetworkPolicies; the profile lists neither networking.k8s.io/v1/NetworkPolicy nor networkPolicies: unenforced
```

Where your network plugin enforces NetworkPolicy, add this:

```yaml {check="snippet"}
spec:
  apis:
    - networking.k8s.io/v1/NetworkPolicy
```

`apis` lists the API kinds your cluster serves and acts on. A class's type counts already, so
you need not list it. Where the plugin does not enforce NetworkPolicy, write
`networkPolicies: unenforced` instead.

## 5. Facts

A **fact** is something about your cluster that you state: `clusterName`,
`environment`, `region`, `baseDomain`, `provider`, or one of your own under `custom`. A package
reads it with `platform.fact('clusterName')`.

This is the whole file:

```yaml {check="snippet"}
# The cluster of the guide "Write a platform file": Traefik for public hosts, Let's Encrypt certificates
# and a Vault secret store. No StorageClass and no database operator.
apiVersion: launcher.gokure.dev/v1alpha1
kind: ClusterProfile
metadata:
  name: my-cluster
spec:
  apis:
    - networking.k8s.io/v1/NetworkPolicy
  classes:
    - name: traefik
      type: networking.k8s.io/v1/IngressClass
      default: true
      serves:
        - public
      hostnames:
        - "*.example.com"
      trafficFrom:
        - namespace: traefik
          podSelector:
            matchLabels:
              app.kubernetes.io/name: traefik
    - name: letsencrypt
      type: cert-manager.io/v1/ClusterIssuer
      default: true
      serves:
        - public
      zones:
        - example.com
    - name: vault
      type: external-secrets.io/v1/ClusterSecretStore
      default: true
  facts:
    clusterName: prod-eu-1
```

It is also `examples/cluster-profiles/getting-started.yaml` on launcher's `main` branch. In a
checkout of it:

```bash
kurel build hello --profile examples/cluster-profiles/getting-started.yaml
```

## 6. Host access

A package may need the node itself, such as a log collector or a network agent. A build refuses
the pods that ask for it unless the platform file allows it, and the refusal names the line to
write:

```text
Error: the package does not build

  component agent-api
    hostNetwork is not allowed by environment policy (a platform file allows it with spec.policy.allowHostNetwork: true)
```

```yaml {check="snippet"}
spec:
  policy:
    allowHostNetwork: true
```

Each line gives every package built with this file access to the node. Only the platform file can
set it: a package cannot, and neither can a values file or a flag.

| Line | What you give away |
|---|---|
| `allowHostNetwork` | A pod uses the node's network: it can reach what listens on the node, and take its ports. |
| `allowHostPID` | A pod sees the node's processes. |
| `allowHostIPC` | A pod shares memory and other inter-process channels with the node. |
| `allowPrivileged` | A container runs with the node's own privileges, which is full control of the node. |
| `allowHostPathVolumes` | A pod reads and writes directories of the node, also through a `local` or `hostPath` PersistentVolume. |

`allowHostPathVolumes: true` also lets through an object that was refused only because `kurel`
could not see whether it mounts a host path.

These lines hold what the build itself reads, not everything that runs on the cluster later:

- A custom resource written as it is, under `manifests` or `passthrough`, or rendered from a
  chart by the build, is read only in part. A kind that has a component of its own, such as a
  `VMAgent` or an `Alertmanager`, is refused for the host access that component refuses. Any
  other custom resource is not read for it, and neither is one written in another API version
  than its component reads. Written under `manifests` or `passthrough`, such an object builds
  only where the file serves its API: by an `apis` entry for its kind, its version or its group,
  or by a class of the same group and version.
- A chart that Flux renders on the cluster is not rendered by the build.
- A claim that already exists can be backed by a directory of the node.
- A CSI or FlexVolume volume is not judged: only its driver says what it reaches on the node.

## Start from your cluster

Where the cluster already runs, `kurel` can write the first draft:

```bash
kurel profile discover > platform.yaml
```

The command is in `kurel` from `v0.2.0-beta.31` on. It reads the cluster of your kubeconfig's current context; `--context` and
`--kubeconfig` choose another. It only reads, and asks for no Secret.

You finish the draft by removing `#` characters. A line that starts with `##` explains. A line with
a single `#` directly before YAML is a suggestion: remove that `#` and it is part of the file.
Lines with `#` that stand next to each other go together, and an indented one needs the `#` line it
stands under.

```yaml
  ## Keep the words that are true; one class of a type for each word.
  #serves: [public, internal]
```

Finish the draft by hand:

1. Read its `##` lines: what was guessed, what could not be read, what was left out.
2. Switch on `serves` for the words your packages ask for, and remove the words that are not true.
   The package of this page asks for `public`, and no class serves it until you say so
   ([classes and aliases](#2-classes-and-aliases)).
3. Switch on one of the two NetworkPolicy lines ([traffic rules](#4-traffic-rules-and-served-apis)).
4. Switch on `trafficFrom` where it is right. Without it a route adds no NetworkPolicy rule for its
   traffic. Switch on `metrics` and write where your metrics collector runs: without it a build of a
   component with monitoring and a NetworkPolicy stops.
5. State the facts you know ([facts](#5-facts)). A value marked as an example is not true until you
   have written yours.

To see what is left, at any point, on this draft or on a file you wrote by hand:

```bash
kurel profile check platform.yaml
```

It reads that file only. It prints the open points under the class they belong to, with its line in
the file: each says what a build does without it and how to settle it, and where the draft has a `#`
line for it, that line's number. Under
"Not in this file" it lists what the file does not have at all, which is right where your cluster has
none, such as a secret store or a metrics collector. The exit status is 0 with no open point, 2 with
open points, and 1 for a file `kurel` refuses.

Instead of editing the `#` lines by hand, you can go through them on a terminal:

```bash
kurel profile tune platform.yaml
```

It goes through the open points of `check`, and what else the file has a `#` line for. A `#` line
is shown before and after: accept it, edit its value or skip it. Where only some of the words or names
on a line are true, edit it. A value the draft marks as an example cannot be accepted, except the
words of `serves`: you see the line and type yours. Where a point has no `#` line, you type the value too, as one line
of YAML without the key, such as `['*.apps.example.com']`, or take the one thing it asks for, as
`default: true`. Nothing is written until you answer yes at the end.

Your login has to list the kinds the draft is written from. A cluster administrator can. For another
user or a service account, bind this `ClusterRole` with a `ClusterRoleBinding`; the built-in `view`
role is not enough.

```yaml {check="snippet"}
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: kurel-profile-discover
rules:
  - {apiGroups: [""], resources: [nodes], verbs: [list]}
  - {apiGroups: [apps], resources: [deployments], verbs: [list]}
  - {apiGroups: [storage.k8s.io], resources: [storageclasses], verbs: [list]}
  - {apiGroups: [networking.k8s.io], resources: [ingressclasses, ingresses], verbs: [list]}
  - {apiGroups: [gateway.networking.k8s.io], resources: [gateways], verbs: [list]}
  - {apiGroups: [cert-manager.io], resources: [clusterissuers], verbs: [list]}
  - {apiGroups: [external-secrets.io], resources: [clustersecretstores], verbs: [list]}
  - {apiGroups: [snapshot.storage.k8s.io], resources: [volumesnapshotclasses], verbs: [list]}
```

A kind you may not list is named in the draft, and the rest is written.

## What a missing line does

Where a build cannot do without a line, it stops and names what is missing. Elsewhere it goes on,
sometimes with a warning. Another package, `ask.example.org`, reads
`platform.domain('public')` and `platform.fact('clusterName')`. On a file with no `hostnames`:

```text
Error: the package does not build

  package.yaml, line 9
    package ask.example.org: evaluate spec.locals[0].expr: platform.domain('public'): the platform file has no domain for it: a Gateway or IngressClass class has one by its one wildcard hostname, or by `preferred`; or give a default as a second argument
```

With `hostnames` added, but no facts:

```text
Error: the package does not build

  package.yaml, line 18
    package ask.example.org: evaluate spec.components[0].properties.env[0].value: platform.fact('clusterName'): the platform file has no fact clusterName; or give a default as a second argument
```

A package can give its own default (`platform.fact('region', 'unknown')`), or skip a part:
`when: "${ platform.hasAPI('...') }"`.

## Next

- `kurel describe <package> --profile <file>` shows what each alias the package asks for gets on your
  cluster.
- [`dev.yaml`](https://github.com/go-kure/launcher/blob/main/examples/cluster-profiles/dev.yaml) and
  [`prod.yaml`](https://github.com/go-kure/launcher/blob/main/examples/cluster-profiles/prod.yaml):
  a small development cluster and a production cluster.
- Every field of a platform file, with the reasons:
  [Kurel Design, the platform file](https://github.com/go-kure/launcher/blob/main/docs/kurel/design.md#5-the-platform-file).
