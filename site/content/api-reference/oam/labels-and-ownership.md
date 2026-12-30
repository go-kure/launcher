---
title: "Component label and ownership"
weight: 2
---

The implementation, history and tests of the sections below are on the
[contributor page](../../contributing/oam-reference/labels-and-ownership.md).

## Component label and ownership

Every application of a transformed document belongs to one authored component, or to the
document as a whole. The transform records that as its last step, and
two things follow from it: each application reports its owner, and each object it generates
carries the application label and the owner's component label.

| Application | Owner |
|-------------|-------|
| A component's own application, or a same-name sibling group | The component. |
| A component a lowering rule emitted for it, under any name (the `postgresql` pooler `<comp>-pooler`, a database, an object store) | The authored component the rule lowered. |
| A sub-application a trait added | The trait's component. |
| A synthesized policy (`{comp}-allow-ingress-traffic`, `{comp}-allow-ingress-entity`, `{comp}-allow-egress-traffic`, `{comp}-allow-endpoint-ingress`) | The authored component of the entry it was synthesized for. |
| A generated source the application bundle holds, which every consumer shares | None: the document as a whole. |
| The external-backend policies (`{service}-allow-ingress-traffic`, `{service}-allow-ingress-entity`) | None. |

**Provenance.** `GeneratedApplication.Component` is the owner, and empty for an application
the document as a whole owns. After `Transform`, every `stack.Application.Config` is
launcher's ownership wrapper: `ComponentName()` (`ComponentNamed`) answers the same value on
it. The wrapper forwards every optional contract launcher reads on a config after the
transform (`Validate`, the Flux namespace, Service port and routing answers,
`ServiceAccountNamer`, the single-pod claim, pod template labels, identity target ports, the
layout contracts). A caller that needs the
concrete config, or a contract of its own, reads `UnwrapConfig(app.Config)`; the wrapper is a
`ConfigWrapper`
(`WrappedApplicationConfig()`). An application a caller adds to the cluster itself has no
wrapper and reports its `ComponentNamed` answer, else its name, as before.

**The labels.** Every selector launcher writes for pods it generates (a workload's, a Service's, a
PodDisruptionBudget's, a monitoring resource's, a NetworkPolicy's and its peers') picks pods by
these labels (go-kure/launcher#2075):

- `<Domain>/application`: `ComponentLabelValue(<application name>)`;
- `<Domain>/component`: `ComponentLabelValue(<owner>)`;
- `<Domain>/part`: `ComponentLabelValue(<emitted component>)`, where the selector means one
  part's pods.

`<Domain>` is `TransformContext.Domain`, else `gokure.dev`; `kurel` sets
`launcher.gokure.dev`. The domain `app.kubernetes.io` is refused: the plain labels are under it.
A component name is unique only within its application, so it takes the first two
to keep apart two applications in one namespace that have a component of the same name. The
third keeps apart the parts of one component: a model or a lowering rule may emit several that
run pods. The part is the emitted name, so the members of a same-name sibling group share it. A
selector on a workload, a Service, a PodDisruptionBudget, a monitoring object, a pod
anti-affinity or a spread term uses all three; a NetworkPolicy, its peers, `ComponentEndpoints`
and a model's `self.selector` use the first two, and so mean the whole component. A
`networkpolicy` trait written in a model is the exception: its policy and its peers mean parts,
with all three where launcher labels the pods (go-kure/launcher#2209). Which part a
Service or a trait on a part without pods means is in ["The selector
labels"](/api-reference/oam-components/conventions/#the-selector-labels).

A handler that builds a workload reads `Component.PartSelectorLabels()`, and one that builds a
budget `Trait.PartSelectorLabels(name)`; one that means the whole component reads
`SelectorLabels()`. A config that fronts the pods of another part, as a Service does, implements
`oam.DefaultSelectorSetter`: the transform hands it the selector. A consumer that sets its own `Domain` asks
`ComponentEndpointsNamed` about `comp.WithDomain(domain)`. A config generated without the
transform carries no part label: there the component label is the component's own name.

Both label values are shortened past 63 characters, as every label value is: a long application
name is readable up to its first 52 characters and ends in a digest.

The component label goes on:

- every object the application generates, in `metadata.labels`;
- the pod template of a `Deployment`, `StatefulSet`, `DaemonSet`, `Job`, `ReplicaSet`,
  `ReplicationController` or `PodTemplate`, and the job template's pod template of a
  `CronJob`, typed or unstructured;
- a `CronJob`'s job template (`spec.jobTemplate.metadata.labels`), typed or unstructured, so
  every Job the CronJob creates carries the label;
- the same places on every object the config adds to a layout it augments
  (`layout.LayoutAugmenter`): the objects that were not on the layout, or on a layout below
  it, before the config's `AugmentLayout` ran. What was on the layout already is left as it
  is: the layout walker puts there what the application generated, which carries the label;
- nothing an application without an owner generates.

The application label goes on the same places, and on what the document as a whole owns. A
transform of an application with no name is refused. The part label goes on the same places as
the component label.

**Recommended labels.** An application built from a package (`TransformContext.PackageName`;
`kurel build` sets it from the `Package`'s metadata) also carries `app.kubernetes.io/name` (the package),
`app.kubernetes.io/instance` (the application), `app.kubernetes.io/component` (the id of the
package entry that gave the owner, `oam.Component.ID`; the components of one `forEach` share it,
and a component with no id, or one that no label value can hold, gives its name),
`app.kubernetes.io/version` (the package version without a leading `v`, `+` written `_`, left
out when there is none or no label can hold it) and `app.kubernetes.io/managed-by: kurel`. Pod templates and job
templates take name, instance and component only, so a new package version restarts no pods.
These are plain labels: no selector names one, a value already there stays, nothing is refused
over them, and the pod templates of a chart Flux renders get none.

**The three labels are authoritative**. Before it writes them, the
wrapper holds every object the application generates to them: a value the object already holds
under one of the keys is the one launcher would write, or generation fails. That holds whatever wrote
the value: a `manifests` or `passthrough` document, an authored pod label, a kind's property, a
chart rendered at build time. The synthesized NetworkPolicies select by the labels, so a pod
that carried another component's value would be let in wherever that component's pods are. The
kinds' `labels` property refuses the same value in the transform ([`labels` and
`annotations`: the metadata of a kind component's object](names-and-overrides.md#labels-and-annotations-the-metadata-of-a-kind-components-object)). The three keys must therefore be
ones nothing else writes.

The value is read, on every object and on each member of an unstructured list envelope:

| Where | On | Launcher writes the label there when the key is absent |
|-------|----|----|
| `metadata.labels` | every object | yes |
| the pod template's labels | `Deployment`, `StatefulSet`, `DaemonSet`, `Job`, `ReplicaSet`, `ReplicationController`, `PodTemplate`, and the job template's pod template of a `CronJob`, each in its own API group | yes |
| `spec.jobTemplate.metadata.labels`, the labels of each Job the CronJob creates | a `batch` `CronJob` | yes |
| `spec.inheritedMetadata.labels` | a `postgresql.cnpg.io` `Cluster` | no |
| `spec.template.metadata.labels` | a `postgresql.cnpg.io` `Pooler` | no |
| `spec.podMetadata.labels` | a `monitoring.coreos.com` `Prometheus`, `PrometheusAgent`, `Alertmanager` or `ThanosRuler` | no |
| `spec.<mover>.moverPodLabels` | a `volsync.backube` `ReplicationSource` (`rsync`, `rsyncTLS`, `rclone`, `restic`, `syncthing`) or `ReplicationDestination` (`rsync`, `rsyncTLS`, `rclone`, `restic`) | no |
| `spec.acme.solvers[].http01.ingress.podTemplate.metadata.labels`, and the same under `http01.gatewayHTTPRoute`, in every solver | a `cert-manager.io` `Issuer` or `ClusterIssuer` | no |
| `spec.infrastructure.labels` | a `gateway.networking.k8s.io` `Gateway` | no |
| `spec.commonMetadata.labels` | a `kustomize.toolkit.fluxcd.io` `Kustomization`, a `helm.toolkit.fluxcd.io` `HelmRelease` or a `fluxcd.controlplane.io` `ResourceSet` | no |

The six rows after the CronJob's are metadata an operator puts on the pods it creates (a
Gateway's `spec.infrastructure` on whatever the controller creates for it, which may be
pods). The last row is what the Flux controller puts on every object it applies or renders,
and the Flux Operator on every object a ResourceSet generates, pods among them. Launcher reads
them and writes nothing there: such pods carry the component label only where the document or
a kind puts it. A typed object of a `monitoring.coreos.com`, `volsync.backube`,
`cert-manager.io` or `gateway.networking.k8s.io` kind is recognized when it states its kind; a
typed Flux `Kustomization` or `HelmRelease` by its Go type as well. The component label and
reserved-key checks read a typed object in its JSON form with numbers kept exact, so a
`HelmRelease` whose `values` hold a number no float64 holds is not refused for it; so does the claim a chart template makes, for a typed object other
than the Flux `HelmRelease` type, whose `spec.chart` alone it reads. A `ResourceSet` has no
Component Kind: the row holds one that a `manifests` or `passthrough` document carries, as
every row does. A refusal names the labels by their path, with the index of the solver where
they are in the list (`spec.acme.solvers[1].http01.ingress.podTemplate.metadata.labels`). Not
read: `spec.commonMetadata` of an `ArtifactGenerator` and a `FluxInstance`, which go onto the
ExternalArtifacts it generates and onto the objects of the Flux installation, no pods, and a
`StatefulSet`'s volume claim templates (`spec.volumeClaimTemplates[].metadata`), which go onto
the PersistentVolumeClaims the StatefulSet controller creates, and the
claim template of the storage of a `Prometheus`, `PrometheusAgent`, `Alertmanager` or
`ThanosRuler` (`spec.storage.volumeClaimTemplate.metadata`), which the operator copies onto
the volume claim template of the StatefulSet it creates. The reserved
metadata keys are read in all four; the storage claim template only where neither
`spec.storage.emptyDir` nor `spec.storage.ephemeral` is set, since the operator uses the first
storage arm set and makes no claim from the template beside either. Launcher writes no label into a volume claim template
either: the API server refuses a change to a StatefulSet's
`spec.volumeClaimTemplates`, so a label written there would fail the apply of a StatefulSet the
cluster holds already, and the controller does not relabel a claim it created before. The
controller puts the `matchLabels` of the StatefulSet's selector on each claim it creates.

The five Flux holders of `spec.commonMetadata` put it on the top-level metadata of each object
they apply, never on a pod template. A `Kustomization`, `HelmRelease` or `ResourceSet` may
apply a `Pod`, so the label reaches pods there and both checks read it. What an
`ArtifactGenerator` or a `FluxInstance` applies is no `Pod`, so only the reserved metadata
keys are read there.

The label and the reserved metadata keys are held wherever an object holds labels that reach
pods. Metadata an operator copies onto other objects it creates (the Ingress of a solver, the
Secret of a Certificate, the Services of a Cluster, the Secret the VictoriaMetrics operator
creates from a VMUser's `spec.managedMetadata`) is held to the reserved keys alone
([Reserved metadata keys](#reserved-metadata-keys)): nothing selects those objects by the
component label, so another component's value there builds, and launcher writes nothing
there.

A workload whose own selector **requires** another value for the key is refused too: a
`matchLabels` entry, an `In` expression that does not hold the component's value, or the
entry of a `ReplicationController`'s label map. Its pods could not carry the component's
value.

So is a workload whose own selector **rules the label out** of a pod template that carries no
value for the key: a selector that matches the template and would stop matching it with the
label, by a `DoesNotExist` on the key or a `NotIn` holding the component's value. The cluster
refuses a workload whose selector does not match its template, so launcher could not write the
label there, and no synthesized policy would select its pods. The refusal names the selector
(`spec.selector`, a CronJob's `spec.jobTemplate.spec.selector`) and says to take the label out
of it. A selector that rules out only another value is not refused by this check, nor is a
`ReplicationController`'s, a plain label map that a further label on its pods never fails.

**A workload's selector has to match its pod template.** Whatever the key, a selector that
does not match the labels the template ends with is refused, on every workload launcher
generates, one from a chart rendered at build time or from a passthrough component included: the cluster refuses such a workload. Those labels are
the author's, a `metadata` trait's `podMetadata` labels and launcher's own. Launcher adds no
`app` label, so a selector on `app: <name>` needs that label written on the pods.

A refusal of a label value names the object, the path and the component, and its text is the
document author's to read:

```text
Deployment "web": spec.template.metadata.labels["launcher.gokure.dev/component"]: "db" is not the component label of component "web" ("web"): launcher sets that label on everything the component generates, and the NetworkPolicies generated for the component select by it; remove the label, or write that value
```

It comes from generation (`GenerateApplications`, or `Generate` on an application), as the
reserved-key refusal does. An application the document as a whole owns has no component, and
its objects are held to the application label's value only.

**Recognising it.** The error is a `*ComponentLabelError`, and answers to the sentinel
`ErrComponentLabelValue`, which it unwraps to:

```go
var refused *oam.ComponentLabelError
if errors.As(err, &refused) {
    // refused.Refused, refused.Component, refused.Kind, refused.Namespace,
    // refused.Name, refused.Object, refused.Path, refused.Key, refused.Value,
    // refused.Required, refused.Want, refused.Application
}
```

The refusal of a selector that does not match its pod template (above) is not one of these: it
is an ordinary error.

**A value authored over one that is there.** The `metadata` trait (`labels`, `podMetadata.labels`)
and the `podMetadata` property refuse, where they merge, a value other than the one the component
set, under any key. Under the application, component or part label's key that refusal is a
`ComponentLabelForeignValue` too, found the same way, with the object, the `Path` of its labels
and the `Value` that is not launcher's. The text stays the merge's, which quotes the value the
component set; the extracted error's own `Error()` reads as above. A refusal under another key,
or in the annotations, is an ordinary error, and so is this one from a config built and generated
without a transform.

```text
metadata: Deployment "web": labels["launcher.gokure.dev/component"]: "db" is not the value the component sets on its object ("web"); remove the key, or write that value
```

`Refused` says which of four refusals it is, and all four answer to `ErrComponentLabelValue`:

| `Refused` | What is refused | Returned by | Fields beside `Component`, `Key` and `Want` |
|-----------|-----------------|-------------|----------------------------------------------|
| `ComponentLabelForeignValue` | a value an object holds under the key, or one authored over it | generation | the object, `Path` (the labels, `spec.template.metadata.labels`), `Value` |
| `ComponentLabelSelectorRequiresAnother` | the values a workload's selector requires | generation | the object, `Path` (the selector, `spec.selector`), `Required` |
| `ComponentLabelSelectorRulesOut` | a workload's selector that rules the label out | generation | the object, `Path` (the selector, `spec.selector`) |
| `ComponentLabelInLabelsProperty` | a value a kind component's `labels` property holds under the key | the transform | `Path` (`labels`), `Value` |

`Component` is the owning component, `Key` the refused label's key and `Want` launcher's value
for it; `Application` is the application's name where the key is the application label's. The
object is `Kind` (group and kind), `Namespace`, `Name` and
`Object` (the object as the text names it), read as the reserved-key refusal's are: the
namespace is empty when the object states none, and on a list envelope they are the
member's. They are empty where the transform refuses, which has no object yet: for a
property. A reserved-key refusal is not one, and neither is metadata the check cannot read or
a label value that is no string, which fail generation with another error.

**A withheld refusal.** The objects of a config that implements `SensitiveRenderer` (a
`helmtemplate` chart rendered with `secretValues`) can repeat a sensitive value, so a
refusal of one is reported as it came only when the same checks refuse the render without
those values in the same words (go-kure/launcher#1784). Otherwise the text names the
component, the check and, for an object of a type launcher decodes, its kind, and withholds
the object's name and the cause. It is still a `*ComponentLabelError`, holding `Refused`,
`Component`, `Key`, `Want` and that `Kind`, and the application's name where the key is the
application label's; every other field is empty. A violation (the
object kind policy, the Service name rule) keeps its component and its class. The transform
reads the interface on the config the component's handler returns, so a trait decorator
forwards nothing. A refusal of an object of a trait's sub-application is reported as it came.

**A trait decorator's refusal over such objects** is not compared. Where an error of the
wrapped config's `Generate` reads the same as the one the component's own config fails with,
the wrapper returns that config's own error, not the decorator's. Any other, a trait's refusal
over the rendered objects among them, is replaced by `component "<name>": a trait refuses the
manifests rendered with secretValues; the cause is withheld because it can quote a rendered
object, which can repeat a sensitive value; render with placeholder values in values to read
it`. The error is untyped: a typed error of a consumer's own decorator is not kept. A merge's
refusal of such a config (the `metadata` trait's, or the config's own) is no
`*ComponentLabelError` either, because the object's name can repeat a value. The
in-document collision check and the forced-volume warnings compare as the wrapper does
([Lowering](transform-and-lowering.md#lowering)).

**A sibling group's members** are not wrapped, so the group withholds for them
(go-kure/launcher#2025). A member's failure to generate gets the text above, naming the
member's component, where a trait replaced the member's config and the config before the trait
renders sensitive values, except that the member's own config's error is returned where it reads
the same as the decorator's. A member no trait decorated reports its own config's error, which
that config withholds itself. The group's refusal of an object with no kind, and of one that two
members both generate, name the members and leave the object's name out when a member they name
renders sensitive values: `member "<type>" generates an object with no kind (its name is
withheld: the member renders sensitive values)` and `members "<a>" and "<b>" both generate the
same <kind> object (name withheld: a member renders sensitive values)`. The kind is named only
for an object of a registered Go type, and the refusal says `object` for any other, as the
wrapper's withheld refusal does. Where no member they name renders sensitive values, the refusal
names the object as before.

The group is one `SensitiveRenderer` as well (go-kure/launcher#2034): it renders without the
sensitive values what its members render without them, each member read before any trait, and
the objects of a member that renders none as it generates them. The ownership wrapper's own
checks, the in-document collision check and the forced-volume warnings then withhold an object
of such a member in the words they use for a component of its own, naming the group's
component and not the member. Where the group cannot generate a member again, or a member that
renders sensitive values yields no objects without them, the group renders none and they withhold
what they would otherwise quote. A group's own failure to generate reaches the caller as it came.

The label is written into a label map of the object's, or the pod template's, own. A config
that uses one map for an object's labels, its selector and its pod template keeps that map
as it is, so a selector never gains the key.

An unstructured object's labels are read as written, on the object and on a workload's pod
template. Null `metadata` or `labels` are absent ones, as is a null pod `template`, and a null
label value is the empty string the cluster reads it as. A nil map, which a config built in
Go can hold in such a place, reads as a null. A label that is not a string is
refused, with the object named, whether or not the key is there already: generation fails
rather than drop a label an author wrote. So does a workload's own selector that the check
cannot read: one that is no object, a label selector that does not decode as one (a
`matchLabels` that is no map of strings, a number among them on a typed object as on an
unstructured one, an expression whose `values` is no list), or a
`ReplicationController` label map whose entry for the key is no string. A check that read
nothing from it would pass a workload it never held to the label. A null selector is an
absent one. The kinds refuse such a selector at their strict decode, and a `passthrough`
document is refused when the environment policy reads it, as an object that cannot be read,
both before generation; a config a consumer builds in Go reaches the check with it.

An unstructured list envelope stands for its members when Flux applies it (as the force
warning reads one: Kustomize's build inlines a `List`, Flux's reader expands what is left, one
level). Each such member is labelled as an object handed out on its own is, a workload on its
pod template and a `HelmRelease` with its post-renderer, beside the envelope itself.

**Chart output.** A chart Flux installs is rendered in the cluster, where launcher cannot
label it. Its `HelmRelease` gets one kustomize post-renderer, after any authored ones, with
a strategic-merge patch per kind with a pod template (`Deployment`, `StatefulSet`,
`DaemonSet`, `Job`, `CronJob`, `ReplicaSet`, `ReplicationController`, `PodTemplate`) that
sets the label on the pod template, and one for a bare `Pod` that sets it on the Pod's own
labels. Each patch targets its kind in that kind's own API group: a custom resource of
another group whose kind has the same name is left alone. Flux applies it to whatever the
chart rendered, so here the component's value
**replaces** one the chart set. The entry is added once, however often the document is
transformed or generated.

The post-renderer reaches what Helm hands it, and that depends on the Helm version the
helm-controller runs. With helm-controller v1.7.1 (Flux 2.10), read on a cluster, a chart's
pre-install hook Job and its test Pod reach it, and their Pods carry the component label like
the chart's other Pods. So a policy that selects the component label, the all-ports form
included, selects them too. Another helm-controller version is not verified: there such a Pod
may carry no component label.

The patch sets the pod template's labels and touches no selector, and launcher does not look
into a chart. The post-renderer replaces a value the chart set under `<Domain>/application` or
`<Domain>/component` or `<Domain>/part`; no chart should set any of them.

A chart rendered at build time
(`helm` under `delivery: template`, `helmtemplate`) yields objects launcher generates, which
are held to the label and labelled like any other. So one chart is treated two ways: a value
it sets under the key that is not the component's is **refused under template delivery,
overwritten when Flux installs**. Either way the key is one no chart should set.

**What a synthesized policy selects.** A synthesized inbound or egress policy selects the
application label and the authored component's label, also for an entry a lowering rule
emitted under a name of its own. The policy keeps the entry's name. A rule that emits several
pod-running entries from one component therefore gets policies that each select the pods of
all of them, as a sibling group's does.

No built-in rule emits a pod-running entry under another name: `webservice` and `worker`
emit theirs under the component's own name, as a same-name sibling group. The `postgresql`
pooler, `<component>-pooler`, is an entry under another name, but it runs no pods launcher
generates: the operator creates the Pooler's pods, and `postgresql` writes no labels on the
Pooler's pod template, so those pods carry neither label. The entry owns no Service and so
gets no synthesized inbound policy; it gets an egress policy only where the consumer supplies
egress peers under the entry's name, and that policy selects none of the Pooler's pods. The
endpoint-ingress policy selects them by `cnpg.io/poolerName`. The databases run no pods.

**What the label does not reach.**

- Pods an operator creates from a custom resource (a CloudNativePG `Cluster`'s instance pods,
  a `Pooler`'s pods): the custom resource carries the label, its pods do not. This is not a
  goal. The endpoint-ingress policy selects those pods by the operator's own labels for that
  reason. Where the custom resource does hand labels on to its pods, another component's
  value there is refused (the table above).
- Pods of a kind the post-renderer has no patch for in a Flux-installed chart.

**Breaking library changes** (the part label, go-kure/launcher#2075):

- Output: every object and pod template a component owns gains `<Domain>/part`, and a selector
  that means one part's pods names it, so such a selector is another one and the object holding
  it, where immutable, must be deleted and created again. A value under the part key that is not
  launcher's is refused.
- A consumer's own workload handler takes its selector and pod labels from
  `Component.PartSelectorLabels()`, and its budget trait from `Trait.PartSelectorLabels(name)`. A
  Service-like config takes the selector the transform hands its `DefaultSelectorSetter`. One that
  still calls `SelectorLabels()` keeps the overlap between the parts of one component.
- New: `Component.PartSelectorLabels`, `Trait.PartSelectorLabels`, `Trait.EntrySelectorLabels`,
  `PartLabelKeyForDomain`, `ComponentLabelError.Part` and `DefaultSelectorSetter`.

**Breaking library changes** (two selector labels, go-kure/launcher#2075):

- Output: every selector launcher writes names `<Domain>/application` and `<Domain>/component`,
  and launcher writes no `app` label. A `Deployment`'s, `StatefulSet`'s or `DaemonSet`'s selector,
  and that of a replica set, is immutable, so one a cluster holds from before must be deleted and created again.
  This is about pods launcher generates: pods an operator creates are selected by the operator's labels.
- A raw workload kind whose authored selector matched only the `app` label launcher added no
  longer matches its pod template. Write the label in `template.metadata.labels`.
- An authored selector on `app: <name>` (a `service` component's `selector`, a `networkpolicy`
  peer, a monitoring resource's selector) no longer matches another component's pods, because
  they carry no `app` label. Select the two selector labels, or a label the workload authors.
- A value under the application key that is not the application's is refused, as one under the
  component key is.
- Removed: `TransformContext.ComponentLabelKey` (`Domain` alone names both keys) and
  `ComponentLabelOfAnotherComponent`.
- New: `Component.SelectorLabels`, `Component.WithDomain`, `Trait.SelectorLabels`,
  `ApplicationLabelKeyForDomain`, `ComponentLabelError.Application` and
  `TransformContext.PackageName`, and the package name and version of a render input.
- A workload config generated without the transform refuses a pod template label that replaces
  the component label.

**Breaking library changes**:

- Output: every owned object and pod template gains the component label, a `HelmRelease`
  gains the post-renderer, and a component's synthesized NetworkPolicies gain the label.
- A `Job` that a cluster already holds from before this change, and that nothing recreates,
  cannot take the label on its pod template: the cluster keeps a Job's pod template
  immutable, so the apply, or the Helm upgrade, fails on it with the API's immutable-field
  error. This holds for a Job a chart renders, under Flux delivery (the post-renderer) and
  under template delivery, and for one launcher generates (the `job` component, a
  `manifests` Job). Once: delete the Job so that it is recreated with the label, or apply
  with force where the deployer supports it. A `CronJob` is not affected: its job template
  may change, and the Jobs it creates afterwards carry the label. The rule is read from
  Kubernetes 1.37's Job update validation (`validatePodTemplateUpdate` in
  `pkg/apis/batch/validation`), not run against a cluster here. Its exception is a suspended
  Job with no active pods, whose template labels may change: in 1.37 with its default
  features, one that never started or that carries the `JobSuspended` condition. Which
  suspended Jobs qualify depends on the cluster's version and feature gates.
- `GeneratedApplication.Component` changes from the application's name to empty for a
  generated source the application bundle holds and for the external-backend policy, and
  from the application's own name to the authored component for a lowered component named
  differently and for a synthesized NetworkPolicy. A collision error names those
  applications accordingly (`sub-application "db-pooler" of component "db"`).
- `stack.Application.Config` is the ownership wrapper after `Transform`: a type assertion on
  a concrete config type goes through `UnwrapConfig`.

**Breaking library changes** (the authoritative label):

- A document that built before is refused at generation when an object it generates holds
  the component label's key with a value that is not its component's: on the object, on a
  pod template, in a `Cluster`'s `spec.inheritedMetadata`, a `Pooler`'s pod template,
  `spec.podMetadata` of a Prometheus operator kind, the `moverPodLabels` of a VolSync mover,
  the pod template of a cert-manager issuer's HTTP01 solver or a Gateway's
  `spec.infrastructure`, or as the value a workload's selector requires. Before, such a
  value stayed as written.
- The reserved metadata keys are read in five more places, which the two checks share: a
  `Pooler`'s pod template, `spec.podMetadata` of a `Prometheus`, `PrometheusAgent`,
  `Alertmanager` or `ThanosRuler`, the `moverPodLabels` of each mover of a VolSync
  `ReplicationSource` or `ReplicationDestination`, the pod template of each HTTP01 solver of
  a cert-manager `Issuer` or `ClusterIssuer`, and a Gateway's `spec.infrastructure`
  ([Reserved metadata keys](#reserved-metadata-keys)). A document that set a reserved key
  there built before and is refused now.
- The reserved metadata keys are also read in the metadata an operator copies onto objects
  it creates that are no pods: a solver's Ingress template and HTTPRoute labels, a
  Certificate's `secretTemplate`, the Service, ServiceAccount and VolumeSnapshot templates of
  a CloudNativePG `Cluster`, a `Pooler`'s `serviceTemplate`, the Secret template of an
  `ExternalSecret` and a `ClusterExternalSecret`, the `externalSecretMetadata` of a
  `ClusterExternalSecret`, a `HelmRelease`'s `spec.chart.metadata`, `spec.commonMetadata` of
  an `ArtifactGenerator` and a `FluxInstance`, and the `serviceAnnotations` of a VolSync
  `ReplicationDestination`'s `rsync` and `rsyncTLS` movers
  ([Reserved metadata keys](#reserved-metadata-keys)). A document that set a reserved key
  there built before and is refused now. The component label is not read there.
- Both checks read `spec.commonMetadata` of a Flux `Kustomization` or `HelmRelease`, which
  the controller puts on every object it applies or renders, and of a Flux Operator
  `ResourceSet`, which goes onto every object it generates. A document that set a reserved
  key there, or the component label's key with a value that is not its component's, built
  before and is refused now. Launcher writes nothing there. A `ResourceSet` and a
  `FluxInstance` have no Component Kind: the checks read them in a `manifests` or
  `passthrough` document.

**Breaking library changes** (a CronJob's job template):

- Output: every `CronJob` an owned application generates, typed or unstructured, gains the
  component label on its job template (`spec.jobTemplate.metadata.labels`), and the
  post-renderer of a `HelmRelease` puts it there on a chart's CronJobs too, so each Job a
  CronJob creates carries the label. The cluster lets a CronJob's job template change: the
  apply updates a CronJob it holds already, and the Jobs it created before keep their labels.
- A document that built before is refused at generation when a CronJob's job template holds
  the component label's key with a value that is not its component's, or a reserved metadata
  key as a label or an annotation. Before, the job template's own metadata was not read.
- New exported API: `ReservedKeyInJobTemplate`, the `ReservedKeyHolder` of a CronJob's job
  template (`job template label "…"`).

**Breaking library changes** (a selector that rules the label out):

- A document that built before is refused at generation when an owned workload's own selector
  rules the component label out of a pod template that carries no value for the key (a
  `DoesNotExist` on the key, or a `NotIn` holding the component's value). Before, the pod
  template stayed as written: its pods carried no component label, and no synthesized
  NetworkPolicy selected them. Take the label out of the selector. A chart Flux installs is
  not read: its post-renderer still sets the label on the pod template.
- Generation fails on an owned workload whose own selector the check cannot read (no object,
  a label selector that does not decode, a `ReplicationController` entry for the key that is
  no string), with the object and the selector's path named. Before, such a selector was
  read as requiring nothing. The error is no `*ComponentLabelError`: no value is refused. A
  `passthrough` document with such a selector is refused already, when the environment policy
  reads it; this reaches a consumer's own config.
- New exported API: `ComponentLabelSelectorRulesOut`, the `ComponentLabelRefusal` of that
  refusal.

**New exported API** (the authoritative label): the sentinel
`ErrComponentLabelValue`, the error type `ComponentLabelError`, the type
`ComponentLabelRefusal` with its values `ComponentLabelForeignValue`,
`ComponentLabelSelectorRequiresAnother` and `ComponentLabelInLabelsProperty`, five values of
`ReservedKeyHolder`: `ReservedKeyInPodMetadata`, `ReservedKeyInMoverPodLabels`,
`ReservedKeyInSolverPodTemplate`, `ReservedKeyInInfrastructure` and
`ReservedKeyInCommonMetadata`, and the field `ReservedMetadataKeyError.Path`. The refusal of
a kind component's `labels` property that holds another value under the key, which the
transform returned before as an error of no type, is a `*ComponentLabelError` now, with the
same text.

**New exported API** (metadata that reaches no pods): nine values of
`ReservedKeyHolder`: `ReservedKeyInSolverIngressTemplate`, `ReservedKeyInSolverHTTPRoute`,
`ReservedKeyInSecretTemplate`, `ReservedKeyInServiceTemplate`,
`ReservedKeyInServiceAccountTemplate`, `ReservedKeyInVolumeSnapshot`,
`ReservedKeyInExternalSecretMetadata`, `ReservedKeyInChartTemplate` and
`ReservedKeyInMoverService`.

**Breaking library changes** (a StatefulSet's volume claim templates):

- A document that built before is refused at generation when a volume claim template of a
  `StatefulSet` (`spec.volumeClaimTemplates[].metadata`) holds a reserved metadata key as a
  label or an annotation. Before, a volume claim template's metadata was not read. The
  reshaped `statefulset` kind wrote nothing there but the claim's name, so this reached a
  `passthrough` or `manifests` document, a chart rendered at build time and a consumer's own
  config. The raw `statefulset` kind takes the claim template's `metadata` as authored, so a
  reserved key written there is refused too.
- The component label is neither read nor written there, as before: another component's
  value builds, and the output does not change.
- New exported API: `ReservedKeyInVolumeClaimTemplate`, the `ReservedKeyHolder` of a volume
  claim template (`volume claim template label "…"`).

**Breaking library changes** (a Prometheus operator kind's storage claim
template):

- A document that built before is refused at generation when the storage claim template of a
  `monitoring.coreos.com` `Prometheus`, `PrometheusAgent`, `Alertmanager` or `ThanosRuler`
  (`spec.storage.volumeClaimTemplate.metadata`) holds a reserved metadata key as a label or an
  annotation, and neither `spec.storage.emptyDir` nor `spec.storage.ephemeral` is set (beside
  either, the operator makes no claim from the template). Before, it was not read. This
  reaches the `alertmanager` kind's `storage`
  property, a `passthrough` or `manifests` document, a chart rendered at build time and a
  consumer's own config. The refusal names the holder `ReservedKeyInVolumeClaimTemplate`
  (`volume claim template label "…"`); no new API.
- The component label is neither read nor written there, as before, and the claim template of
  ephemeral storage (`spec.storage.ephemeral.volumeClaimTemplate`) stays unread.

**Breaking library changes** (Helm values, go-kure/launcher#1857):

- A document that built before is refused when a Helm values tree holds a reserved metadata key
  as a map key, outside a map right under `nodeSelector` or `matchLabels`: a
  `helm.toolkit.fluxcd.io` `HelmRelease`'s `spec.values`, at generation, from the `helmrelease`
  component, a `passthrough` or `manifests` document or a consumer's own config; and the `helm`
  component's `values` or `secretValues` under `delivery: flux`, when it is lowered, in every
  `valuesMode`. Before, none was read, so a reserved label passed through values reached the
  pods of a chart Flux renders.
- New exported API: `ReservedKeyInHelmValues`, the `ReservedKeyHolder` of a values tree
  (`Helm values key "…" (<path>)`), and `LoweringContext.CheckHelmValues`, which a lowering rule
  calls on a values tree it moves out of the HelmRelease it emits. A context the transform did
  not build carries no reserved keys, so the method refuses nothing there.

## Reserved metadata keys

A consumer that keeps label and annotation keys to itself names them in
`TransformContext.ReservedMetadataKeys`. One rule holds every
application the transform returns to the list, whatever wrote the key: a kind component, a
`passthrough` or `manifests` object, a chart rendered at build time, a trait's `annotations`,
a `postgresql` or `cnpg-cluster` component's `inheritedMetadata`.

**The list.** Each entry is one of:

- a key: a Kubernetes qualified name (`example.org/tenant`, `team`), which reserves that key;
- a prefix followed by `/`: a DNS-1123 subdomain (`platform.example/`), which reserves every
  key under that prefix. It does not reserve the prefix's own name as a key, or a key under
  another domain that ends alike (`sub.platform.example/zone`).

`Transform` refuses any other entry, naming it by index
(`invalid TransformContext.ReservedMetadataKeys[1] "not a key": ...`). A repeated entry, or a
key a prefix entry already covers, is accepted. An empty list reserves nothing, and the
transform and its output are then as without the field.

**Where it is refused.** At generation, not in `Transform`: the check sits in the ownership
wrapper ([Component label and ownership](#component-label-and-ownership)), so it reads each
object as its config generated it, in `GenerateApplications` (or `Generate` on an
application), and each object the config adds to a layout it augments
(`layout.LayoutAugmenter`): one that was not on the layout, or on a layout below it, before
the config's `AugmentLayout` ran. The error names the component, the object, the key and the
entry that reserves it. Its text is the document author's to read, so it names no Go field
and says the key is reserved for the platform:

```text
component "web": Ingress "web-ingress": annotation "platform.example/zone" may not be set: the prefix "platform.example/" is reserved for the platform: oam: metadata key is reserved
```

A key reserved by an entry of its own reads `the key is reserved for the platform`. An
application the document as a whole owns (a generated source several components share) is
checked too, and the refusal names `the document` in place of a component.

**Recognising it.** The error is a `*ReservedMetadataKeyError`, and answers to the sentinel
`ErrReservedMetadataKey`, which it unwraps to:

```go
var refused *oam.ReservedMetadataKeyError
if errors.As(err, &refused) {
    // refused.Component, refused.Kind, refused.Namespace, refused.Name,
    // refused.Holder, refused.Path, refused.Annotation, refused.Key, refused.Entry
}
```

A refusal of an object that can repeat a sensitive value can be withheld, as a component
label refusal is ([above](#component-label-and-ownership)). It is still a
`*ReservedMetadataKeyError`, holding `Component`, `Entry` and, for an object of a type
launcher decodes, `Kind`; every other field is zero, `Holder` and `Annotation` included, and
says nothing of the object.

`Component` is empty for an object the document as a whole owns. `Kind` (group and kind),
`Namespace` and `Name` are the object's as it was generated: the namespace is empty when the
object states none, and the kind is zero for a typed object that states none and that the
check reads only the metadata of, which `Object` (the object as the text names it) then names
by its Go type. On a list envelope they are the member's. `Holder` says which metadata holds
the key: `ReservedKeyInObjectMetadata`, `ReservedKeyInPodTemplate`, `ReservedKeyInJobTemplate`,
`ReservedKeyInInheritedMetadata`, `ReservedKeyInPodMetadata`, `ReservedKeyInMoverPodLabels`,
`ReservedKeyInSolverPodTemplate`, `ReservedKeyInInfrastructure` or
`ReservedKeyInCommonMetadata` (an ArtifactGenerator's as well, which reaches no pods), or, of
metadata that reaches no pods, `ReservedKeyInSolverIngressTemplate`, `ReservedKeyInSolverHTTPRoute`,
`ReservedKeyInSecretTemplate`, `ReservedKeyInServiceTemplate`,
`ReservedKeyInServiceAccountTemplate`, `ReservedKeyInVolumeSnapshot`,
`ReservedKeyInExternalSecretMetadata`, `ReservedKeyInChartTemplate`,
`ReservedKeyInMoverService`, `ReservedKeyInVolumeClaimTemplate`, `ReservedKeyInWebsiteIngress`
or `ReservedKeyInWebsiteHTTPRoute`; or, of a Helm values tree,
`ReservedKeyInHelmValues`, where `Annotation` is false and the key is neither a label nor an
annotation. `Path` is where the labels
or the annotations that hold the key are on the object (`metadata.labels`,
`spec.template.metadata.annotations`), the map itself where the field is a map of labels or
of annotations (`spec.rsync.serviceAnnotations`), with the index of the element where they
are in a list (`spec.acme.solvers[1].http01.ingress.podTemplate.metadata.labels`); the text
prints it only there, in parentheses after the key. `Annotation` is false for a label. `Entry` is the entry
that reserves `Key`: the key itself, or the prefix it is under.
Metadata the check cannot read fails generation with another error, which is neither.

**What is read.** On every object, and on each member of an unstructured list envelope as
Flux applies it (a `List`, or an envelope with `items`):

- the object's own `metadata.labels` and `metadata.annotations`;
- the pod template's labels and annotations, on a `Deployment`, `StatefulSet`, `DaemonSet`,
  `Job`, `ReplicaSet`, `ReplicationController` or `PodTemplate`, and the job template's pod
  template on a `CronJob`, each in its own API group: they become the metadata of the pods;
- the job template's labels and annotations on a `batch` `CronJob`
  (`spec.jobTemplate.metadata`), which become the metadata of each Job it creates: `job
  template label "…"`;
- `spec.inheritedMetadata` of a `postgresql.cnpg.io` `Cluster`, which the operator copies
  onto every object it creates for the cluster;
- the pod template's labels and annotations of a `postgresql.cnpg.io` `Pooler`
  (`spec.template.metadata`), named as a pod template's;
- `spec.podMetadata` of a `monitoring.coreos.com` `Prometheus`, `PrometheusAgent`,
  `Alertmanager` or `ThanosRuler`, which the operator puts on the pods it creates;
- `moverPodLabels` of each mover of a `volsync.backube` `ReplicationSource` or
  `ReplicationDestination` (`spec.restic.moverPodLabels` and its like), labels of the pods
  that move the data: `mover pod label "…"`;
- the pod template's labels and annotations of each HTTP01 solver of a `cert-manager.io`
  `Issuer` or `ClusterIssuer` (`spec.acme.solvers[].http01.ingress.podTemplate.metadata`,
  and the same under `gatewayHTTPRoute`), in every solver of the list: `solver pod template
  label "…"`;
- the labels and annotations of `spec.infrastructure` of a `gateway.networking.k8s.io`
  `Gateway`, which the controller applies to what it creates for the Gateway;
- the labels and annotations of `spec.commonMetadata` of a `kustomize.toolkit.fluxcd.io`
  `Kustomization` or a `helm.toolkit.fluxcd.io` `HelmRelease`, which the Flux controller puts
  on every object it applies or renders, and of a `fluxcd.controlplane.io` `ResourceSet`,
  which the Flux Operator puts on every object it generates: `spec.commonMetadata label
  "…"`;
- the Helm values of a `helm.toolkit.fluxcd.io` `HelmRelease` (`spec.values`), which Flux hands
  to the chart it renders in the cluster, where launcher reads nothing: `Helm values key "…"`,
  always followed by where the key is (`(spec.values.podLabels)`). A values tree has no schema,
  so the check cannot tell a label from any other key: every map key in the tree is read, in
  nested maps and in list elements, but the keys of a map right under `nodeSelector` or
  `matchLabels`, which select by a label and set none; what such a map holds below its own
  keys is read like the rest. A reserved key that is a value in the tree, not a map key, is
  not read. Where the tree holds several, the refusal names the first: every key of a map
  before any map below it, keys in sorted order, list elements in order. So a chart value that only shares its name with a reserved
  key (an entry of its own, such as `team`) is refused too; rename the value, or render the
  chart at build time (`delivery: template`), where the rendered objects are read instead. The
  application and component label exemption below is of labels, and does not reach a values tree.
  The `helm` component's `values` and `secretValues` are read the same way when the component
  is lowered, before `valuesMode: configMap` or `secretValues` moves them into the ConfigMap or
  the Secret its HelmRelease reads through `valuesFrom`; that refusal names the authored
  property (`(values.podLabels)`, `(secretValues.podLabels)`) and the kind `HelmRelease` with no
  name, since the release is named after its last refusal, and it never quotes a value;
- metadata an operator copies onto objects it creates that are no pods:
  - of each HTTP01 solver of an `Issuer` or `ClusterIssuer`, in every solver of the list,
    the Ingress template's labels and annotations
    (`spec.acme.solvers[].http01.ingress.ingressTemplate.metadata`: `solver ingress template
    label "…"`) and the labels of the HTTPRoute of a solver on a Gateway
    (`spec.acme.solvers[].http01.gatewayHTTPRoute.labels`: `solver HTTPRoute label "…"`);
  - the Secret template of a `cert-manager.io` `Certificate` (`spec.secretTemplate`), an
    `external-secrets.io` `ExternalSecret` (`spec.target.template.metadata`), a
    `ClusterExternalSecret` (`spec.externalSecretSpec.target.template.metadata`) and a
    `garage.rajsingh.info` `GarageKey` (`spec.secretTemplate`): `secret template label "…"`;
  - the website Ingress and HTTPRoute of a `GarageBucket`
    (`spec.websiteExposure.ingress`: `website ingress label "…"`;
    `spec.websiteExposure.gateway`: `website HTTPRoute label "…"`);
  - `spec.externalSecretMetadata` of a `ClusterExternalSecret`, which goes onto the
    ExternalSecrets it creates;
  - of a `postgresql.cnpg.io` `Cluster`, the service template of each additional Service
    (`spec.managed.services.additional[].serviceTemplate.metadata`) and of a `Pooler`
    (`spec.serviceTemplate.metadata`): `service template label "…"`; the service account
    template (`spec.serviceAccountTemplate.metadata`) and the labels and annotations of the
    VolumeSnapshots it takes (`spec.backup.volumeSnapshot`);
  - `spec.chart.metadata` of a `helm.toolkit.fluxcd.io` `HelmRelease`, which goes onto the
    HelmChart the controller creates: `chart template label "…"`;
  - `spec.commonMetadata` of a `source.extensions.fluxcd.io` `ArtifactGenerator`, which goes
    onto the ExternalArtifacts it generates, and of a `fluxcd.controlplane.io`
    `FluxInstance`, which goes onto the objects of the Flux installation (Deployments,
    Services and the like, not their pod templates): `spec.commonMetadata label "…"`;
  - `serviceAnnotations` of the `rsync` and `rsyncTLS` movers of a `volsync.backube`
    `ReplicationDestination`, which go onto the mover's Service: `mover service annotation
    "…"`;
  - the metadata of each volume claim template of an `apps` `StatefulSet`
    (`spec.volumeClaimTemplates[].metadata`), in every template of the list, which the
    StatefulSet controller copies onto each PersistentVolumeClaim it creates: `volume claim
    template label "…"`;
  - the metadata of the storage claim template of a `monitoring.coreos.com` `Prometheus`,
    `PrometheusAgent`, `Alertmanager` or `ThanosRuler`
    (`spec.storage.volumeClaimTemplate.metadata`), which the operator copies onto the volume
    claim template of its StatefulSet: `volume claim template label "…"`,
    where neither `spec.storage.emptyDir` nor `spec.storage.ephemeral`
    is set, the operator using the first storage arm set. The claim template of its ephemeral storage
    (`spec.storage.ephemeral.volumeClaimTemplate`) goes onto a claim of a pod and is not read.

These are the places the component label is held to its value in
([Component label and ownership](#component-label-and-ownership)), but the metadata that
reaches no pods: one list serves both checks. A typed object of a `monitoring.coreos.com`,
`volsync.backube`, `cert-manager.io`, `gateway.networking.k8s.io` or `external-secrets.io`
kind is recognized when it states its kind. A typed Flux `Kustomization`, `HelmRelease` or
`ArtifactGenerator` is recognized by its Go type as well, whether or not it states its kind.
A `ResourceSet` and a `FluxInstance` have no Component Kind; the checks read them in a
`manifests` or `passthrough` document by the kind it states.

A key is read whatever its value: a value the API server would refuse, or a null, does not
hide it. Metadata that cannot be read (a `labels` that is a list) fails generation with the
object named, and is not read as holding no key.

**What launcher writes itself is exempt.**

- The selector label keys (`<Domain>/application`, `<Domain>/component`, `<Domain>/part`), as
  label keys, wherever the check reads labels: a consumer may well set a `Domain` under a prefix
  it reserves. Both stay checked as annotation keys, and another key under the same prefix stays
  reserved. The exemption is of the key: the value is held to launcher's by the wrapper's other
  check.
- The labels the wrapper stamps, and a bundle's labels and annotations, are added after the
  check and never read.
- The annotations the platform sets on an Ingress: the ones the `expose` rule writes from a
  class of the profile or one of its typed properties (`cert-manager.io/cluster-issuer`,
  `nginx.ingress.kubernetes.io/ssl-redirect`, `force-ssl-redirect`, `auth-url`,
  `auth-signin`, `auth-response-headers`), and the ones another lowering rule
  writes there (a map of strings, a `map[string]string` as well as a
  `map[string]any`). They reach the `ingress` trait in its platform-reserved
  `platformAnnotations` property, apart from the authored `annotations`, and pass as that key
  **and value**, on the Ingress's own annotations only. An authored annotation of such a key
  must hold the same value (it then says what the platform says, and passes); another value
  is refused by the trait, naming the annotation and where the platform's value comes from.
  Any other annotation under a reserved prefix is an authored one and is refused, so a
  consumer can reserve `nginx.ingress.kubernetes.io/` and keep `expose` working.

**What the check does not cover.**

- A chart Flux installs (`helmrelease`, `helm` under `flux` delivery) is rendered in the
  cluster, where launcher reads nothing. The `HelmRelease` object itself is checked, its
  inline values included, and so are the `helm` component's own `values` and `secretValues`
  wherever they go: inline, or into the ConfigMap or Secret that `valuesMode: configMap` and
  `secretValues` generate. Two routes stay open: values an authored `valuesFrom` entry reads,
  whatever object it names (an object in the cluster, or a ConfigMap a `configmap` trait of the document generates, the Secret of `secretValues`, whose data is not read as values), and labels
  the chart's own templates set. A consumer that needs those closed renders the chart at
  build time (`delivery: template`), or adds an admission check in the cluster. A
  HelmRelease's `spec.postRenderers` are not read either.
- Metadata an object hands on to others in a field of its own: the claim template of an
  ephemeral volume, in a pod spec or a CloudNativePG `Cluster`'s
  `spec.ephemeralVolumeSource`.
- What a controller or an admission webhook adds in the cluster.
- An application a caller adds to the cluster itself after `Transform`: it has no ownership
  wrapper.
- What a config that a caller wraps around an application's config after `Transform` adds: a
  key on an object the application generated, or an object of its own. The check reads below
  the ownership wrapper, never above it, so a consumer can label the objects under a prefix
  it reserved, on a component that augments its layout as on any other.
- On a layout the config augments, what was there before its `AugmentLayout` ran. The layout
  walker puts there what the application generated, checked at generation. Two cases follow:
  an object already on the layout that the config's `AugmentLayout` edits in place is not read
  again (no built-in component edits one), and a caller that calls `AugmentLayout` itself on
  a layout holding objects that never came from `Generate` gets them unchecked.

**Library changes**: a new exported field,
`TransformContext.ReservedMetadataKeys`, the sentinel `ErrReservedMetadataKey`, the error
type `ReservedMetadataKeyError` with its `ReservedKeyHolder` values, and the
method `PlatformAnnotations()` on the `ingress` trait's config (`traits.IngressConfig`).
The check reads that method through an unexported contract of this package, which a config
of another package can only meet with an exported method. A consumer's own config that
writes annotations from the platform's input, apart from authored ones, may implement the
same method. The check asks the application's config and every config under it that a
`ConfigWrapper` says it holds, down to what `UnwrapConfig` returns (at most 32 layers, and a
nil one ends it), and passes a pair any of them states. So a trait that wraps a
sub-application's config (none of the built-in ones does: `prune-protection` and
`force-replace` set a delivery intent and leave the config) keeps `expose` working under a
reserved prefix by being a `ConfigWrapper`, with no method to hand on. Under a wrapper that
does not say it wraps, the pairs are checked as authored.
**Breaking for documents:** an `expose` trait whose authored annotation
contradicts a value the trait writes is now refused where the trait's value used to win
silently (`pkg/oam/builtin/traits/README.md`, "The expose trait").

