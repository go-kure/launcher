# Component definitions

[![Go Reference](https://pkg.go.dev/badge/github.com/go-kure/launcher/pkg/oam/definition.svg)](https://pkg.go.dev/github.com/go-kure/launcher/pkg/oam/definition)

A `ComponentDefinition` declares a component type for one custom resource kind, with no Go code.
It names the kind it emits and a CustomResourceDefinition file, pinned by SHA-256. `kurel build`
loads the documents of `<app dir>/definitions/` (see the
[kurel CLI reference](https://github.com/go-kure/launcher/blob/main/pkg/cmd/kurel/README.md#component-definitions)); a library caller uses
this package directly.

```go
h, err := definition.Load("definitions/batchjob.yaml") // reads the CRD and checks its digest
if err != nil { /* refused: names the file and the reason */ }
err = definition.Register(transformer, h)              // the type is now authorable
```

`LoadFS(fsys, name)` is `Load` for a definition in a file system, with its CRD read from the same
file system, relative to the definition's directory. It runs every check `Load` runs. It is how the
definitions embedded in the binary load (see [shipped definitions](https://github.com/go-kure/launcher/blob/main/pkg/oam/shipped/README.md)).

A `Handler` does not change after the load, and `PropertySchema` returns a copy, so one handler may
be registered on several transformers and used by them at once.

`Load` refuses a document with a field it does not know, a `crd` path that leaves the definition's
directory (by `..`, an absolute path or a symlink), a digest that differs, a CRD whose `spec.scope` is neither `Namespaced` nor `Cluster`, a CRD that does not define the emitted kind in a served
version, and a schema that is not structural. `Register` refuses a type name the transformer
already holds (the error names the declared type that holds it), and an identity that would take
over a registered type, a handler or a lowering rule: its short name or its qualified name is the
plain name of one, and no declared type claims that name. A name a declared type claims is not
refused here: it resolves to that type, or is reported ambiguous where a document uses it. A declared
type of the same qualified name is another version, which is accepted. It then declares the type's identity, `<kind>.<group>@<version>`, so a model can name it. It uses `Transformer.RegisterAuthoredComponent`, so a document may author the type.

A component of the type takes the resource's `spec` as its properties. The object is checked
against the CRD's schema, unknown fields included, and emitted by the `passthrough` handler,
which applies its own per-object rules. The CRD's `spec.scope` decides whether the object is
namespaced. The environment policy reads the object only where the document says where: the pod
specs in `spec.podSpecs` and the fields of the other classes in `spec.markers`, and a document
states in `spec.markerClasses` which classes it was checked for (see "Field markers": a document
that states none is refused under `NoopPolicy`, which a build with no policy uses).

The scope reaches the object kind policy too. `Handler.DeclaredKindScope` (`oam.KindScopeDeclarer`)
states the kind the definition emits and the scope its CRD gives it. The transform hands the object kind
check that scope only for a handler marked with `Transformer.MarkScopeTrusted` (`shipped.Load` marks the
definitions launcher ships) or for a kind the policy names in the optional `oam.TrustedScopePolicy`
(`TrustedScopeKinds()`, matched like `AllowedObjectKinds()`). A definition an author supplies, registered
with `Register` alone, is neither: its declaration is ignored, so it cannot relax a policy the author does
not own (go-kure/launcher#1758). Under a policy that does not allow cluster-scoped objects, an object of a
kind that counts passes when the CRD is namespaced and is refused when it is cluster-scoped, whatever
component or trait emits it, an opted-in kind included (go-kure/launcher#1744). A kind no counted
definition describes stays of unknown scope and is refused. This holds for a caller that passes an object
kind policy and loads the definition, a library caller: `kurel build` passes no object kind policy and runs no
object kind check.

## What the check is

The API server's structural schema check, run offline: types, required fields, enums, bounds,
patterns, formats, array items, `additionalProperties`, int-or-string values and
`x-kubernetes-preserve-unknown-fields`. Not done:

- CEL rules (`x-kubernetes-validations`) are not evaluated.
- Defaults are not applied. A node listed in `spec.podSpecs` may therefore declare none (see
  "Pod specs inside the resource").
- Only the version the document names is read, from a local file or, for `LoadFS`, from the file
  system it is given. Nothing is fetched.
- An explicit `null` on a property is refused, so a CRD's `nullable` is not reachable.
- A CRD whose `spec` is open (`additionalProperties` or `x-kubernetes-preserve-unknown-fields`
  on `spec` itself) is refused: the published properties are the declared ones. Open
  properties further down are accepted.
- A CRD with a field marked `x-kubernetes-embedded-resource` is refused: the API server checks
  that field's apiVersion, kind and metadata apart from the schema, and this loader does not.
- A definition file and a pinned CRD file each hold one YAML document; a second is refused.

## Pod specs inside the resource

The environment policy reads the pod of a workload kind it knows. A custom resource whose
controller runs pods is a kind it does not know, so a definition says where the pods sit, and the
build holds each one to what a Pod is held to (go-kure/launcher#1705). The paths go in
`spec.podSpecs`:

```yaml
apiVersion: launcher.gokure.dev/v1alpha1
kind: ComponentDefinition
metadata:
  name: broadcast-job
spec:
  emits:
    apiVersion: apps.kruise.io/v1beta1
    kind: BroadcastJob
  schema:
    crd: crds/broadcastjobs.yaml
    sha256: c74d121f38408fc028f2316af398587981502f6f43019baca5334c8976a773ce
  podSpecs:
    - spec.template.spec
  markerClasses: [secret, image, url, replicas, storage, hostPath]   # see "Field markers"
```

- A path runs from the object root, dotted, and starts with `spec.`. It names a node shaped as a
  Kubernetes `PodSpec`. For a `PodTemplateSpec`, name its `spec`: `spec.template.spec`.
- `[]` after a key steps into every item of an array, and `{}` into every value of a map:
  `spec.workers[].template.spec`, `spec.groups{}.template.spec`. A key that holds a dot, a
  bracket or a brace cannot be written.
- `Load` follows each path through the CRD's schema. It refuses a path that does not start with
  `spec.`, one listed twice, one that names a property the CRD does not declare, a `[]` on a
  property that is no array, a `{}` on one that is no map, a key, `[]` or `{}` below a node whose
  declared type cannot hold it, and a path that ends on a node of another type than object, an
  int-or-string node included (a property, an array item or a map value; go-kure/launcher#1807). A map whose values have a
  schema is followed through that schema, for a literal key as for `{}`, also where it preserves
  unknown fields. A node the CRD leaves open (`x-kubernetes-preserve-unknown-fields` or an open
  `additionalProperties`) says nothing about the keys it does not declare: for a key that has no
  declared property and no map-value schema, `Load` accepts the rest of the path, as long as the
  declared type of the node admits the step (an object that preserves unknown fields is still no
  array), and the build judges what the object holds there. A property the open node does declare is
  followed through its own schema.
- `Load` also refuses a node the CRD gives a default (go-kure/launcher#1811). The build applies no
  defaults and the API server adds them after the pod policy has run, so a pod that leaves out a
  defaulted field (`hostNetwork: true`, say) would be checked without it and run with it. The error
  names the path of the default. It is refused on the node itself and on any field below it through
  properties, array items and map values. A default on an ancestor of the node, an open node a
  path stops at included, is refused only when its value reaches toward the node: it holds the next
  key of the path, or, for a `[]` step, at least one item, or, for a `{}` step, at least one entry.
  `spec` with `default: {}`, or a default that holds only sibling keys, still loads, and so does a
  default on a field outside every listed node. One exception, and it fails closed: where a `{}`
  step stops at an open map, each property the map declares is one of the values the step visits,
  and the rest of the path is not followed through them, so a default anywhere below such a
  property is refused whatever the rest of the path. A definition whose open map declares one lists
  no path through that map; the error names the default, and dropping it from the CRD loads the
  definition. A default of `null` is dropped when the schema is read, so
  it reads as none. Remove the default from the CRD, or leave the node out of `podSpecs`, to load
  the definition.
- At build, each node found is read as the spec of a v1 Pod. It meets the refusals of an authored
  workload whatever the policy (a key a `PodSpec` does not declare, a container name used twice, the
  mount and lifecycle rules), then the environment policy: host namespaces, privileged containers,
  hostPath volumes, capabilities, the registry allowlist and image reference level, the cpu, memory
  and storage maxima, and ephemeral containers. The error names the node, with the index or key of
  every array item and map value on the way (`spec.workers[1].template.spec`,
  `spec.groups["gpu"].template.spec`).
- A path the object does not reach (an optional field left out, an empty array) has nothing to
  check. A value of the wrong kind on the way, or a node that is no object, is refused as an
  `unreadable-object`.
- The property at the top of the spec that holds a path publishes the classes those refusals can
  have (`PropertySchema().BoundedBy`): `host-namespace`, `privileged`, `host-path`,
  `container-capability`, `registry`, `resource-maximum`, `storage-maximum` and
  `unreadable-object`.

**A definition with no `podSpecs` does not have its pods checked.** Its object passes the pod part of
the environment policy whatever pods it holds, as a custom resource emitted by `passthrough` does. A resource whose pod settings do
not sit in a `PodSpec`-shaped node (one that mixes pod and container fields in one `securityContext`,
or names its image apart from a container list) cannot be read by a `podSpecs` path. A `podSpecs` path on
such a node is refused at build, since it holds keys a `PodSpec` does not declare. What a
[field marker](#field-markers) can read of such a kind is its image (`image`), its replica count, its
storage size and its volumes, node by node; the rest of its pod settings (security context, host
namespaces, capabilities, resources) are not read, and a kind that has to hold those to the policy needs a Go
type.

The paths reach the `passthrough` config as `PassthroughConfig.PodSpecPaths`; an authored
`passthrough` component has no property for them.

## Field markers

Outside a pod spec the policy reads a custom resource's secret, image, URL, replica count, storage
size and volumes only where the document says where (go-kure/launcher#1818). A definition lists the
nodes in `spec.markers`, and the build holds each to the check launcher already has for its class:

```yaml
spec:
  markerClasses: [secret, image, url, replicas, storage, hostPath]
  markers:
    - path: spec.image
      class: image
    - path: spec.workers[].apiKey
      class: secret
```

A marker is a `path`, in the grammar of `podSpecs` (from `spec`, dotted, `[]` into array items, `{}`
into map values; `components.ParsePodSpecPath` reads both), and a `class`:

| Class | The node holds | Held to |
|---|---|---|
| `secret` | a string, secret material when it is not empty | refused as `explicit-secret` under a policy that forbids explicit secrets; the message quotes nothing |
| `image` | an image reference | the allowed registries (`registry`) and the image reference level |
| `url` | a URL the build's output fetches a source from | the allowed registries, on the host (an `oci://` URL has to name its registry, as a Flux source's does) |
| `replicas` | an integer | the replica maximum (`replica-maximum`) |
| `storage` | a quantity, a string or an int-or-string | the storage maximum (`storage-maximum`) |
| `hostPath` | an array of volumes | refused as `host-path` unless the policy allows hostPath volumes |

- `Load` follows each path through the CRD with the walk `podSpecs` uses, so the two kinds of path
  are read alike. It refuses a path the CRD cannot hold, a node whose declared type cannot hold the
  class (a string for `secret`, `image` and `url`; an integer for `replicas`; a string or an
  int-or-string for `storage`; an array of objects for `hostPath`), a path listed twice, an unknown
  class, a marker whose class `markerClasses` does not state, and a CRD default on the node or below
  it, or on an ancestor that holds the next step: the API server applies defaults after the policy
  has run. A node the CRD leaves open accepts the path, as for `podSpecs`, and the build judges the
  value found there: one of the wrong kind is refused as an `unreadable-object`.
- A node the object does not reach (an optional field left out, an empty array, an empty string
  for a `secret`) has nothing to check. A class the policy leaves free is not read.
- A `hostPath` marker reads each volume by the exact names of the fields of a Kubernetes `Volume`: a key
  that is none of them, a case variant of `hostPath` included, is refused as `unreadable-object`, since the
  decoder would file it under `hostPath` and let a null clear the `hostPath` the object still emits.
- The property at the top of the spec that holds a path publishes the classes of its check
  (`PropertySchema().BoundedBy`): `explicit-secret`, `registry`, `replica-maximum`,
  `storage-maximum`, and `host-path` with `unreadable-object`. Where a property also holds a
  `podSpecs` path, the lists join.

**`markerClasses` states what the author read the CRD for.** A policy that bounds a class refuses a
definition that does not list it, with the class `marker-class-unstated`, so a policy added later
shows as a refusal and never as a silent pass. An empty list says that no class applies. A policy
bounds `secret` when it forbids explicit secrets, `image` when it lists registries or holds an image
reference level other than `any`, `url` when it lists registries, `replicas` and `storage` when it sets
a maximum, and `hostPath` unless it allows hostPath volumes. `NoopPolicy`, which every build without a
policy uses, holds the default level `tagged` and allows no hostPath volume, so it bounds `image` and
`hostPath`: **a definition lists at least those two, and one that states no `markerClasses` is refused
under `NoopPolicy`, so by every build that passes no policy.** A policy of a library caller that bounds
none of the classes refuses no definition. List a class the CRD has no field of too: it says that none
applies.

Not covered, and each stays a Go type: a secret or a URL in a node the CRD leaves open (a
`VMAlertmanagerConfig` is one: no marker can see a field the schema does not declare); a value an operator fills in or
multiplies; a relation between fields (the CRD's CEL rules are not run); and the address of a backup
or a database, since launcher's only host policy is the allowed registries, so there is no `host`
class. A `url` marker is for a source the build's output fetches, not for a connection address: the
shipped scrape definitions mark none of their proxy and token URLs.

`PassthroughConfig.Markers` carries the classes and the nodes to the `passthrough` config, always set
by a definition; an authored `passthrough` component has no property for it.
