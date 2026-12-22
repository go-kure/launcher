# Plan: traits that change the component's own workload

Status: decided on 2026-12-19. Work items 1 (the pod check after each trait), 2 (the shared target resolution), 3 (the `env` and `env-from` traits), 4 (the `volume` trait) and 5 (the `sidecar` and `init-container` traits) and 6 (the reference page and the `redis` example) are built, and so is item 7 (go-kure/launcher#2023). This page records the design for go-kure/launcher#102 after the maintainer
narrowed it to traits that change the workload of the component they are attached to: add a container, an env var or
a volume. It lists what is decided, with the maintainer's answers and the words they rest on, and it ends with the build
steps, each a later pull request. The existing traits that already write into a pod follow the same rule in
go-kure/launcher#2023. The sections keep the words they were written in, so a sentence that says what "would" be, or what
exists "today", describes the code at `186a53d11`. A cite names a file and the function or text to find, never a line,
because lines move.

Words used on this page. A **component** is one thing in `app.yaml`, such as a `webservice`. A **trait** is a capability
attached to a component. The **carrier** is the component a trait is attached to. A **workload** is a Deployment,
StatefulSet, DaemonSet, ReplicaSet, ReplicationController, Job, CronJob or Pod that a component builds
(`pkg/oam/builtin/traits/workload_target.go`, `workloadPodSpec`). A **trait document** is a `kind: Trait` document that
an author writes in YAML, described in
[Plan: a trait defined without Go](https://github.com/go-kure/launcher/blob/main/docs/oam/plan-config-trait.md).

## What is already decided

These are settled, so the page does not ask them again.

- **The issue stays open, narrowed to the component's own workload.** The maintainer, on the status page at 16:59 on
  2026-12-19, answered "B" on closing the issue: go-kure/launcher#102 stays open and covers traits that change the
  component's own workload (add a container, an env var, a volume). The pods of a custom kind that are not shaped like a
  `PodSpec` (a Spark driver, for example) stay a boundary: a field marker reads such a kind's image, replica count, storage
  size, volumes and CPU and memory (`passthrough_markers.go`), and the rest of its pod settings (security context, host
  namespaces, capabilities) are not read by the environment policy (`pkg/oam/definition/README.md`, "needs a Go type").
- **No general patch format.** The issue comment of 2026-11-28 says: "A generic patch format is not proposed: it would
  reopen every policy check." The design starts from a closed set of operations on the carrier, each with its own policy
  check, and the five traits below are that set.
- **Traits run in the order the author wrote them.** A `webservice` lowers to members whose trait lists hold the
  synthesized traits first (`topology-spread`, then the claim traits), then the authored ones in order
  (`pkg/oam/builtin/components/webservice.go`, `LowerComponent`). `componentEntry.traitSteps` (`pkg/oam/sibling_group.go`)
  orders the steps and `Transformer.applyEntryTraits` (`pkg/oam/transform.go`) applies them. A trait that a trait document
  lowers to takes the slot of the trait that lowered to it (`pkg/oam/lowering.go`, `authoredIndex`).
- **The new traits publish the same bounds as the component.** This is the author's choice, not a maintainer answer, and it
  can be reversed. A trait that takes one entry of `sidecars`, `initContainers` or `volumes` declares the same classes as
  the component does for that entry, with the same `DeclareBounds` call
  (`pkg/oam/builtin/components/bounds.go`, `workloadBounds` and `roleBounds`). The bounds of an input that a trait
  document passes to such a trait through `carrierTraits` are not derived: that limit is documented
  ([Trait documents](https://github.com/go-kure/launcher/blob/main/site/content/api-reference/oam/trait-documents.md),
  "Limits"), and the pod check below still refuses what breaks the policy.
- **A profile binding can still fill a sidecar's properties.** A trait document's inputs take a capability binding, and a
  part of such a document is sealed against one (same page). The new traits declare no capability rendering of their own,
  and the design adds no profile route. The engine still merges a binding that names an unsealed trait into its
  properties (`Transformer.applyEntryTraits`, `resolveCapability`), for `sidecar` as for any other trait, so a binding
  can supply an omitted `image`. Whatever it supplies meets the pod check of section 3.
- **Definition kinds with `podSpecs` and model-type components stay out.** (A model-type component takes traits
  since go-kure/launcher#2051: they land on the model's parts.) A definition kind is a passthrough object, and
  `workloadPodSpec` (`pkg/oam/builtin/traits/workload_target.go`) does not recognise it as a workload, so the new traits
  find no target there. What a trait then does is the caller's: the traits that write into a pod refuse the component with
  `noWorkloadError` (`configmap`, `external-secret`), and the new traits do the same. A model-type component took no
  trait when this was decided. The component's own policy check still reads a definition kind's
  declared pod paths and markers (`enforcePassthroughPolicy`), and this design changes none of that.

## What exists today

This section is the baseline before go-kure/launcher#2023 (work item 7): `configmap` and `external-secret` now take
`workload` and `container`, and no trait writes "the first container" or "every workload" by default.

- **A trait document cannot write a container into a pod.** A trait document runs as a lowering rule, and what
  `TraitRule.LowerTrait` returns is components and traits (`pkg/oam/model/trait_rule.go`). Only a Go trait changes a built
  object ([the configuration trait plan](https://github.com/go-kure/launcher/blob/main/docs/oam/plan-config-trait.md),
  section 1: "Nothing at lowering can do this"). A Go trait does so through a decorator that its `Apply` installs and whose
  `Generate` mutates the pod: for `configmap`, `ConfigMapHandler.Apply` and `ConfigMapDecorator.Generate`
  (`pkg/oam/builtin/traits/configmap.go`). No built-in trait adds a container or an init container.
  - `configmap` installs the decorator only when it has a `mountPath`; the decorator adds a pod volume and a mount on the
    first container.
  - `external-secret` adds an `envFrom` on the first container when asked, and a pod volume and a first-container mount when
    it has a `mountPath` (`ExternalSecretDecorator.injectInto`, `external_secret.go`).
  - Both do this on every workload they find.
- **An author can write these on a `webservice` or `worker`.** Both publish `env`, `envFrom`, `volumes`, `initContainers`
  and `sidecars` (`pkg/oam/builtin/components/webservice.go` and `worker.go`, the property schema). The component's own
  `env`, `envFrom` and each `volumes` entry's mount go to the main container only (`role_deployment.go`, `createDeployment`,
  the input to `buildMainContainer`); a sidecar or init container carries its own `env` and names pod volumes in its own
  `volumeMounts`. The pod is built main container first, then the sidecars (`podspec.go`, the pod-template builder).
- **The pod gates run before any trait, in the component handler.** The registry, privileged, capability, host path and
  header credential checks run in `RoleDeploymentConfig.ApplyPolicy` (`enforceExtraContainer` in `components/enforce.go`,
  `enforceVolumeSourcePolicy` in `components/cnpg_common.go`, `enforceHeaderCredentials` for the probes and lifecycle hooks
  of sidecars and init containers). `Component.AfterPolicy` registers a step that the engine runs after that policy and
  before any trait (`pkg/oam/post_policy_step.go`), and `TraitHandler.Apply` takes the trait, the application and the
  bundle, and no policy (`pkg/oam/handler.go`). The engine calls `ApplyPolicy` again only on the sub-applications a
  trait adds (`pkg/oam/transform.go`). So the container, env var or volume that a trait writes into a carrier is held by
  no pod gate today.
- **The component's own parse also runs checks a trait does not pass through.** A container name used twice
  (`checkPodContainerNames`), a port name used by two containers (`checkPodPortNames`), a block device or mount against the
  declared volume mode (`checkExtraContainerVolumeModes`) and a `fileKeyRef` against its volume (`checkFileKeyRefVolumes`)
  all run inside the component's parse (`role_deployment.go`; `common.go`; `block_volumes.go`).

## 1. The five traits and what each takes

Five built-in Go traits: `sidecar`, `init-container`, `env`, `env-from` and `volume`. (The trait type is `env-from`: a type
is its own identity label, which allows lowercase letters, digits and hyphens only, so `envFrom` cannot be registered; the
component's property stays `envFrom`. The same holds for `init-container` and `initContainers`.) Each takes **exactly one entry** of the
matching property of `webservice` and `worker` (`sidecars`, `initContainers`, `env`, `envFrom`, `volumes`), so the trait and
the component share one schema and one parser. The maintainer answered "A" at 18:05 on 2026-12-19. An author who wants
several entries writes several traits.

```yaml
# on a webservice named web: container may be left out and then means the main container, named web (naming it is allowed)
traits:
  - type: volume
    properties: {name: logs, type: emptyDir, mountPath: /logs}
  - type: sidecar
    properties:
      name: shipper
      image: "ghcr.io/example/shipper:1.2"
      volumeMounts: [{name: logs, mountPath: /logs}]
  - type: env
    properties: {name: DB_PASSWORD, valueFrom: {secretKeyRef: {name: db, key: password}}}
```

- **A native sidecar is an `init-container` with `restartPolicy: Always`.** It is a field of `init-container`, not a sixth
  trait. The component accepts `ports`, `probes` and `lifecycle` on an init container only with that policy, and so does the
  trait.
- **A `pvc` volume and an `env` with `fileKeyRef` are refused in a trait at first.** A `pvc` volume that leaves the claim
  to the component needs a claim trait that the component builds from its own `volumes` (`role_members.go`, `roleClaims`;
  a `pvc` with an authored `claimName` needs none, `generatedClaimVolume`). A `fileKeyRef` needs a declared `emptyDir`
  volume that the component's own check reads (`checkFileKeyRefVolumes`). The decision defers every `pvc` volume, and the
  refusal names the entry. A `sidecar` or `init-container` entry parses its own `env` with the container
  (`parseSidecarsAt`, `parseInitContainersAt` in `common.go`), so the refusal also covers a `fileKeyRef` inside such an
  entry: a trait takes no `fileKeyRef` anywhere at first.
- **The checks that run only in the component's parse run again for what a trait adds.** The structural ones are the
  container name and port name clashes (`checkPodContainerNames`, `checkPodPortNames`) and `checkExtraContainerVolumeModes`.
  They run in `RoleDeploymentHandler.ToApplicationConfig`, while the policy gates (registries, privileged, capabilities,
  host paths, volume sources, header credentials) run in `RoleDeploymentConfig.ApplyPolicy`. The pod check of section 3
  runs both kinds, over the pod as built so far, so a trait that adds a container whose name the component or another
  trait already uses is refused.
- **Where a volume mounts.** A `volume` trait adds the volume to the pod once and mounts it on each container it names
  (section 4). A `sidecar` or `init-container` that wants a volume names it in its own `volumeMounts`, as on the component.
  A sidecar that mounts a name no entry declares stays accepted, as on the component: the mode check rejects a declared
  block volume and lets an unknown name through (`checkContainerVolumeModes`, `block_volumes.go`).

## 2. Forms: small Go traits built in, specific traits as external documents

The maintainer answered "A" at 17:49 on 2026-12-19. His words, typed in the same conversation at 17:47: "basic traits,
such as adding a volume to a pod/container, or adding a sidecar, should be supported, and implemented in go", and about a
redis cache trait, "by a data model using the carrierTraits, thoug I would not implement it within launcher, but provide
that as an external traid kind document (for now)".

- **The five traits above are Go code, built in.** Reason: a trait document cannot write into a pod. Only a Go trait's
  `Apply` does.
- **A specific trait is a `kind: Trait` document over them, through `carrierTraits`.** A document may ask for another
  trait, built in or another document's (`site/content/api-reference/oam/trait-documents.md`). A cache trait such as
  `redis` is a document that asks for a `sidecar` on its carrier. **None ships in the binary.** The route for a shipped
  trait exists and holds none (`pkg/oam/shipped`), and this design does not use it.
- **The policy lists judge the trait that runs and the trait that asked.** A forbid, allow or require list judges the
  built-in traits a document asks for. An allow list that names a document trait (`redis.example.org@v1`, the full name that
  `Transformer.checkCapabilityEntries` requires for a trait that is only an identity) must also name `sidecar`.

## 3. The pod is checked after each trait

The maintainer answered "A" at 17:13 on 2026-12-19: the engine checks the pod against the environment policy right after each
trait, and a refusal names the trait, and the trait document that asked for it if any.

- **The check reads the pod as the trait left it.** It holds every container, init container and volume the trait added
  or changed to the same gates the component's own entries meet: registries, privileged, capabilities, host paths, volume
  sources and resource maxima. Header credentials in probes and lifecycle hooks are read only in a container the trait
  added: a chart's own pod is held to the gates without them, so a container a trait only changed is not read for them. It
  covers the traits the author wrote and every trait a document lowered to. The engine runs it, not each trait.
- **The check applies no defaults.** The default limit that policy sets for a request (`RefusalResourceDefaultLimit`) is
  raised by `checkDefaultedLimits`, which `applyContainerPolicyDefaults` calls while it fills a component's own
  containers; the check does not run that step, so it refuses a resource over the maximum and leaves a missing limit as
  it is.
- **A refusal names the trait and the document that asked.** The engine already records which rule produced an emitted
  trait (`pkg/oam/lowering.go`, `traitOrigin.Rule`; `pkg/oam/types.go`, `Trait.origin`), and a lowering error carries the
  chain of rules. The wording is for the build to settle; a refusal could read: `sidecar (asked for by redis.example.org@v1 on component web): image outside
  the allowed registries`. Naming only `sidecar` would send the author to a trait they never wrote, and naming only
  `redis` would hide which operation broke.
- **As built, the check reads the emitted pod.** The check reads the emitted pod; an intermediate pod is not read on a
  successful generation (on a refusal the engine generates them in order until the first trait after which that refusal
  holds). The maintainer's decision was a check after each trait, and this keeps its guarantee for every pod that is
  emitted: a pod an earlier trait wrote and a later trait corrected is not deployed, so it is not refused.
- **Why a check that names the trait, not one at the end of the document.** A closed set of operations protects the policy only if no operation can
  write what a gate refuses. A check on what the traits left puts the gate after every writer, so a new operation needs no
  policy code of its own.

## 4. Which workload and which container

The maintainer rejected every option on 2026-12-19 at 18:56 and wrote: "a trait should be attached to something so it is
clear to what it applies, otherwise it should not just apply to everything, or the first, ... this needs to be
deterministic in all cases; if need be, the trait can take a name to specifiy it's target". He answered "A" at 19:26 on
the shape below.

- **A trait names its target.** `workload` is `<Kind>/<name>`, for example `Deployment/store-api`. `container` is a
  container name. `sidecar` and `init-container` add a container to a pod, so they take `workload`. `env`, `env-from` and
  `volume` write into containers, so they take both.
- **A name may be left out only where the component type fixes the target.** The maintainer's option read: "OMIT container:
  only on a webservice or worker. Both fixed by the component type, never by order or position." So `container` may be
  left out only on a `webservice` or `worker`, where it means the main container, named after the component, which no
  sidecar or init container may take (`common.go`, `checkPodContainerNames`). On every other component it is named.
  `workload` may be left out when the component builds exactly one workload. Never by order, and never "the first".
- **A missing or unknown name is refused, and the refusal lists the real ones.** Examples:
  `env: workload Deployment/shop has 2 containers (app, proxy); set container to one of them`, and
  `sidecar: component "store" has no workload Deployment/api; it has Deployment/store-api, Job/store-migrate`.
- **Several targets.** The maintainer asked at 19:32: "can we also target multiple, if needed? Several containers in a pod
  may need the same trait". The shape is not his answer; the author of this page chose it, and he may reverse it. Each
  target field takes one name or a list. Every listed name must exist. There is no "all" keyword. A `volume` is added once
  to the pod and mounted in each listed container.
- **Through a trait document.** A document passes `workload` and `container` on as inputs (`${ inputs.x }`). It cannot read
  the workload's name from the carrier, because `self.name` is the component's name and the Deployment may be named
  otherwise (`trait-documents.md`). A document with `supports: [webservice]` may leave both out, since a webservice builds
  one workload and its main container is fixed by the component type.

```yaml
# a Helm chart that renders a Deployment and a Job: both names are needed
traits:
  - type: sidecar
    properties: {workload: Deployment/store-api, name: shipper, image: "ghcr.io/example/shipper:1.2"}
  - type: env
    properties: {workload: Deployment/store-api, container: api, name: LOG_LEVEL, value: debug}
```

## 5. An env var set twice

The maintainer answered "A" at 19:29 on 2026-12-19. A trait's env var whose name the container already has, from the
component or from another trait, is **refused, naming both writers**. Repeated volume names and mount paths are already
refused (`decorator.go`, `checkVolumeCollision` and `checkMountPathCollision`, called by `configmap` and
`external-secret`), but those messages name only the incoming operation and the clashing name or path, not the earlier
writer. Naming both writers is new work: the build has to record who wrote each env var. The component's own parse accepts
a repeated env name, so the new rule is the trait's only. It makes two `env` traits for one name order-independent: either
order is refused. It does not make order irrelevant elsewhere: an `env` that targets a container that a `sidecar` trait
adds is refused as an unknown container when it runs first (section 4).

## 6. The existing traits

The maintainer answered "A" at 19:32 on 2026-12-19. `configmap`, `external-secret`, `security-context`, `metadata` and
`topology-spread` follow the same target rule, in go-kure/launcher#2023, after the new traits. Before that change (the
baseline this page was written against; work item 7 built it) they applied to every workload they read, and `configmap`
and `external-secret` wrote only the first container of each. Per the body of that issue, all five
take `workload`; `configmap` and `external-secret` also take `container`; `security-context` keeps "every container of the
named pod", which is its meaning.

## Consequences

Once the work items below are built, an author who needs one more container, env var or volume attaches a trait instead
of writing a custom handler. A trait names its workload and container, with two omissions: `container` may be left out
on a `webservice` or `worker`, and `workload` where the component builds one workload. `sidecar` and `init-container` take
no `container`, because they add one. A trait with a missing or unknown name is refused with the real names. A forbidden
image is refused whoever wrote it, and so is a privileged sidecar unless the policy allows privileged containers
(`AllowPrivileged`), with the trait and the asking document named. A cache such as `redis` is a trait document in the author's own package. The
list of traits and the rule for a name stay the same for the built-in and the document trait.

## Work items

Seven items, in build order. Each is one pull request that merges alone with its tests. An item that changes a
non-test file the format scope counts (`AGENTS.md`) takes the `format` scope, or the `Format-Scope: none (<reason>)`
trailer when the accepted format stays as it was; item 6 is documentation and examples only and takes neither. A line marked "to settle in the
build" is not decided here. Each item gets its own detailed plan when it is filed as an issue.

1. **The pod check after each trait.** Built. When an application whose traits replaced its config generates, the
   engine generates the objects of the component's own config as a baseline (a trait writes a pod in a decorator, so
   the pod changes only when the decorator's `Generate` runs), and holds what the traits added or changed in each typed
   workload's pod to the gates
   `components.EnforcePodSpecGates` runs. The gates stayed where they were; `oam.RegisterPodCheck` is the one hook, and the
   traits package registers it from `init`, so every consumer that links the built-in traits has it. The refusal names the
   trait and the origin rule.
   - Decision: section 3.
   - Files: `pkg/oam/transform.go`, `pkg/oam/pod_check.go`, `pkg/oam/builtin/traits/pod_check.go`,
     `pkg/oam/builtin/components/pod_policy.go`, `pkg/oam/builtin/components/README.md`,
     `pkg/oam/builtin/traits/README.md` and the policy reference page.
   - Proof: a stub trait that writes a sidecar with a forbidden image, a privileged one and a host path volume: each
     refused, naming the trait; the same through a trait document: the refusal names the document too; the component's own
     entries refused as before; the built-in pod-writing traits still accepted under the strictest policy.
   - Depends on nothing. Leaves out: any new trait, and the pods of a trait that edits its config in place.
   - Not settled by the build: the forbid and allow list refusal, which runs before any trait and names only the type
     (`Transformer.enforceCapabilityConstraints`), still does not name the asking document.
2. **The shared target resolution.** Built. Parse `workload` and `container` (one name or a list), apply the omit rule, find the
   pod of each named workload, and refuse a missing or unknown name with the real ones listed. It sits beside
   `workload_target.go`. A list of workloads and a list of containers mean every listed container in every listed
   workload, a container name also matches the pod's init containers, and a name used twice in one list is refused.
   - Decision: section 4.
   - Files: `pkg/oam/builtin/traits/target.go` (new; `workload_target.go` is unchanged), `traits/README.md`.
   - Proof: a webservice with no names, with and without a sidecar; a two-container Deployment from a chart (container needed); a chart with a Deployment and a Job
     (workload needed); a list with one unknown name; a name used twice in a list. The chart cases use a manifests
     source that yields the objects a chart would render; a rendered chart needs a fetched chart, and no case renders one.
   - Depends on nothing. Leaves out: any trait that uses it.
   - Settled in the build: when a chart's workload names change between chart versions, the name the author wrote is
     refused like any unknown name, with the names the chart version in use renders; there is no special case. (On a
     `helmtemplate` component with `secretValues` set the engine withholds a trait's refusal, so the names are not
     listed there.) (A
     document input inside the `<Kind>/<name>` string, as in `Deployment/${ inputs.x }`, is already resolved before
     the target is read: `walker.carrierTrait` and `splitTemplate` in `pkg/oam/model/eval.go`.)
   - Settled by item 3: the property schema publishes "one name or a list" as a union of `string` and `array` with string
     items. `validateUnionValue` in `pkg/oam/property_validate.go` takes an array member (checked with the items of the
     union node, which must be one scalar type) and still refuses an object member; the model loader (`pkg/oam/model/load.go`) takes the same members.
3. **The `env` and `env-from` traits** (built). One entry of the component's `env` or `envFrom`, written into each named container.
   - Decisions: sections 1, 4 and 5.
   - Files: new files in `pkg/oam/builtin/traits`, `pkg/oam/builtin/registry/registry.go`, `traits/README.md`, the trait
     reference page.
   - Proof: a Secret key and a ConfigMap key entry; `fileKeyRef` refused; an env name the component already sets refused,
     naming both; the same name from two traits refused. The bounds rows in `registry/bounded_by_test.go` do not exist:
     the environment policy reads no env value, so neither trait declares a bound, and a test pins that.
   - Depends on 1 and 2. Leaves out: `fileKeyRef`.
   - Settled in the build: the collision check reads the names of the typed `env` of each container, so a container a chart
     built is the same case as a component's. `envFrom` entries are not compared (the keys are unknown at build). The
     first writer is named by a record each `env` trait keeps (`EnvWriters`, forwarded by `decoratorBase`): an earlier
     `env` trait that targets the container, else the component.
   - Settled for item 3 only (items 4 and 5 settle their own): a container a trait writes gets no policy defaults. `env` and
     `env-from` add no container, `Apply` gets no policy, and the pod check of item 1 applies no defaults.
   - The trait type is `env-from`, not `envFrom`: a trait type is an identity label (lowercase letters, digits and hyphens).
4. **The `volume` trait.** One entry of `volumes`: the volume added once, a mount in each named container.
   - Decisions: sections 1 and 4.
   - Files: as item 3.
   - Proof: `emptyDir`, `configMap`, `secret` and `projected` sources; `hostPath` refused where the policy forbids it; `pvc`
     refused; a repeated volume name and a repeated mount path refused; a mount in two containers of one pod.
   - Depends on 1 and 2. Leaves out: `pvc` and claim templates.
   - Settled in the build: the claim template check reads the StatefulSet the trait writes to and no other
     (`decorator.go`, `checkStatefulSetClaimTemplate`; `workloadRef` holds the object for it), so a claim template of a
     StatefulSet the trait does not name never blocks it. `pvc` is added later through `roleClaims`: the trait either
     requires `claimName`, an existing claim that `parseClaimReference` already reads as a reference, or emits the
     synthesized `pvc` claim trait the way `roleClaims` does for a component; nothing of that is built, and the trait
     refuses `type: pvc` by name now. **`image` is refused by name too, as decided:** the policy holds an image volume's
     reference to its image reference level (`ImageReferencePolicy`), and a trait's `Apply` gets no policy, so the check
     the component makes would be skipped; the registry allowlist of the volume source gate checks image volumes only, so
     no source the trait admits meets it, and the volume stays on the component. A container a volume trait writes gets
     no policy defaults: it adds no container. The source check (a `hostPath` volume, the storage of an `ephemeral`
     volume) is the pod check's, on the volume the trait added: it runs the component's own gate
     (`enforceVolumeSourcePolicy`) through `EnforcePodSpecGates`. The trait declares those two bounds (`type`,
     `ephemeral`), with rows in `registry/bounded_by_test.go`.
5. **The `sidecar` and `init-container` traits.** One entry of `sidecars` or `initContainers`, added to each named pod, with
   the name, port and volume mode checks run again. They take `workload` only. The trait type is `init-container`, a
   trait type being an identity label; the component's property keeps the name `initContainers`.
   - Decisions: sections 1 and 4.
   - Files: as item 3.
   - Proof: a sidecar and a native sidecar (`restartPolicy: Always` with probes); a container name or port name already in
     the pod refused; a block device mounted in the wrong mode refused; a `fileKeyRef` in the sidecar's own `env` refused; a
     Job's pod named as a target.
   - Depends on 1 and 2. Leaves out: any specific trait such as `redis`.
   - Settled in the build: a regular `sidecar` on a Job or CronJob is refused, because a container that never exits keeps
     the Job from completing; the refusal names the `init-container` trait with `restartPolicy: Always`, a native sidecar
     that Kubernetes stops when the main containers finish (on by default since Kubernetes 1.29; the component's parser
     applies no version gate to it). `init-container` takes every kind of workload.
   - Settled in the build: a container a trait adds gets no policy defaults, because `Apply` gets no policy. The pod check
     holds it to what the component's parse and defaults would have held: the image to the policy's reference level
     (`CheckImageReference`; the entry is parsed at level `any`), and a cpu limit where the policy defaults one, refused
     as `RefusalResourceDefaultLimit` with "set resources.limits.cpu" and no defaulting machinery. The memory limit needs
     no such rule: the component's build always writes one, and the trait refuses `unlimited`, which would remove it, as
     it refuses `fileKeyRef`.
   - Settled in the build: the name, port and volume mode checks are the component's own, run against the pod of each
     named workload (`CheckAddedContainerName`, `CheckAddedContainerPorts`, `CheckContainerVolumeModes`). A claim the
     component only references has a mode the build does not see, so a mount naming one is not checked.
6. **The reference docs and one example.** Built. A page for the five traits (`site/content/api-reference/oam/workload-traits.md`)
   and one example package with an external `redis` trait document over `sidecar` (`examples/redis-trait`). Nothing
   ships in the binary.
   - Decision: section 2.
   - Files: `site/content/api-reference/oam/`, `site/docs-map.yaml`, `examples/`.
   - Proof: a `kurel build` of the example; the same package under a forbid list for `sidecar`: refused, naming `sidecar`
     (the list refusal names the type; see item 1); the same package with a sidecar image outside the allowed registries:
     refused by the pod check, naming `sidecar` and the document.
   - Depends on 3, 4 and 5. Leaves out: converting a Go trait.
7. **The existing traits take the target rule.** This is go-kure/launcher#2023, listed here for its order. Built.
   - Decision: section 6.
   - Depends on 2, and goes after 3, 4 and 5 so that the shared target code exists once.
   - Built as decided: the five traits call `parseTargets` and `resolve`; each keeps its own decorator. A target on a
     trait that would write no pod is refused. The multi-workload and no-`container` cases that used to build are now
     refused, with no compatibility path (pre-GA).

## What this page does not cover

- **A custom kind's own pods.** A definition kind with `podSpecs` stays out (see "What is already decided"). Reaching a
  CRD's pod nodes is a later design.
- **A `pvc` volume and an `env` with `fileKeyRef` in a trait.** Refused at first (section 1); a later item adds them with
  their claim or volume check.
- **The bounds of an input that a trait document passes to a built-in trait.** They stay the documented limit.
- **A specific trait shipped in the binary.** None ships (section 2).
- **Parts not read in full for this page.** The body of `enforcePodTemplatePolicy` and the Job and CronJob checks in the
  ownership wrapper. This page claims nothing about them. About `roleClaims` and `security-context` it claims only what
  sections 1 and 6 cite.
- **The effort of each work item.** The list gives order and dependencies.

## Decisions

All answers are the maintainer's, given on 2026-12-19, except where a line says otherwise. Two lines are the author's
choices: item 5 here, and the bounds of the new traits in "What is already decided".

1. **The pod check** (17:13, "A", the option "One check after each trait, naming it"): after each trait; a refusal names the
   trait and the document that asked.
2. **Forms** (17:49, "A", the option "Small Go operations only"): small Go traits built in, specific traits as external
   `kind: Trait` documents over them through `carrierTraits`, none shipped.
3. **Fields** (18:05, "A", the option "One entry, as on the component"): five traits, each one entry of the component's
   matching property, with the checks run again.
4. **Target** (18:56, all options rejected; 19:26, "A", the option "Named, except where only one can exist"): a trait names
   its target; a name may be left out only where the component type fixes it (`container` on a `webservice` or `worker`,
   `workload` where the component builds one workload).
5. **Several targets** (his question at 19:32): one name or a list, no "all". The shape was chosen by the author of this page.
   He may reverse it.
6. **An env var set twice** (19:29, "A", the option "Refuse, naming both"): refused, naming both writers.
7. **The existing traits** (19:32, "A", the option "All five follow the rule, in their own issue"): the same target rule, in
   go-kure/launcher#2023, after the new traits.
