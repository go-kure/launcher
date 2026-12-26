# Plan: a trait defined without Go

Status: decided on 2026-12-06, and built. All seven work items are merged (go-kure/launcher#1924, go-kure/launcher#1925,
go-kure/launcher#1926, go-kure/launcher#1927, go-kure/launcher#1928, go-kure/launcher#1929, go-kure/launcher#1930, and the
last one, go-kure/launcher#1923, which loads a `kind: Trait` document from a package). No trait ships in the binary yet:
the route exists and nothing uses it. This page lists the decisions that go-kure/launcher#102 left to the
maintainer for one feature, a trait that an author defines in a YAML document instead of Go code. Each decision has
its own section, with its options, the recommendation and the maintainer's answer. The "Decisions" section records
all eight answers, and "Work items" splits the build into issue-sized steps. The reference for an author is
`site/content/api-reference/oam/trait-documents.md`. The sections below keep the words they were written in, so a
sentence that says what "would" be, or what exists "today", describes the code at `eba942e77`.

Capability bindings and the `CapabilityDefinition` document, which section 7 and "What exists today" describe,
have since been removed: a Cluster Profile gives a trait a platform value only through a class
(go-kure/launcher#2074).

The questions read the code at launcher commit `9a69243d8`. The answers and the work items read it at `eba942e77`.
A cite names a file and the function or text to find, never a line, because lines move.

## What is already decided

These are settled, so the page does not ask them again.

- **A trait stays Go code until this feature is built, and the first shape is a configuration trait on the model
  engine.** The maintainer, typed 2026-11-28 18:42 CET, on go-kure/launcher#102: "have a ticket track this feature,
  take it into account when designing and coding related things, but refrain from starting any implementation now".
  The deferral was lifted on 2026-12-02. The issue names go-kure/launcher#1705 and go-kure/launcher#1631 as the work
  that shapes the rule for a trait's bounds, and says it gets a design plan when the first merges. Both are closed.
- **A generic patch format is not proposed**, because it would reopen every policy check. The page lists it once,
  under decision 1, as excluded.
- **Custom components are built.** A `ComponentDefinition` over a pinned CRD adds a component type today
  (go-kure/launcher#1712). A configuration model composes types (go-kure/launcher#1261, go-kure/launcher#1570).
- **Shipped definitions and models travel in the binary** (decided 2026-11-28, go-kure/launcher#1735), and a name
  that clashes with a shipped type is refused. A configuration trait follows that route when it ships.
- **No existing Go trait is converted for now** (decided 2026-11-28). The `monitoring` trait stays Go.
- **The `metadata` built-in trait exists** (go-kure/launcher#1912, merged in go-kure/launcher#1913). It stamps labels
  and annotations an author chose on what a component generates, and it is how decision 1 is met.
- **The eight answers are decided** (2026-12-06, on the status page). Each is recorded in its section and in the
  "Decisions" list, with the comment on go-kure/launcher#102 that states it.

## What exists today

An author attaches a trait in `app.yaml` under a component:

```yaml
spec:
  components:
    - name: api
      type: webservice
      properties: {image: registry.example.org/api:1.0.0, port: 8080}
      traits:
        - type: monitoring
          properties: {path: /metrics, interval: 30s}
```

- **A trait is Go code.** A trait is either a `TraitHandler`, whose `Apply` changes the carrier's built application
  and may add sub-applications (`pkg/oam/handler.go`), or a `TraitLoweringRule`, whose `LowerTrait` returns
  components, traits and policies for the engine to lower in the next round (`pkg/oam/lowering.go`, `expose`
  is one). A rule at trait position changes nothing of the carrier itself: `loweringPositionRules` lets it emit
  Traits, Components and Policies and nothing else. A trait it emits is applied by that trait's own handler, or
  lowered by its own rule, and a handler can change the carrier (decision 1).
- **A `CapabilityDefinition` does not define a trait.** It declares the rendering schema for a custom Trait Kind that
  a Go handler implements (`pkg/oam/types.go`, `CapabilityDefinition`). The `custom-capability` example, since
  removed, said so in its own comment: the `redis-sidecar` trait is "implemented by the downstream consumer's handler".
  A Trait Kind that has neither a handler nor a lowering rule fails with "no handler for Trait Kind"; a
  `CapabilityDefinition` provides neither.
- **A model defines a component type, and could not carry a trait on its own component** when this page was
  written: `refuseTraits` refused one (go-kure/launcher#1528). go-kure/launcher#2051 forwards such a trait to
  the model's parts (`pkg/oam/model/README.md`, "Traits on a model component"). A part of a model can carry a
  trait, and the engine treats it as authored (`Rule.EmitsAuthoredTraits`).
- **Bounds are published, and nothing reads them.** `oam.PropertySchema.BoundedBy` names the classes of refusal by the
  environment policy that a value at a property can cause. Its own comment says it is a published fact that nothing
  reads to accept or refuse a value. A test holds each class a built-in type declares
  (`pkg/oam/builtin/registry/bounded_by_test.go`). The refusals themselves come from a handler's `ApplyPolicy`, where
  its config has one, and from checks the engine owns, such as the object kind policy (`checkObjectKind` in
  `pkg/oam/object_kind_policy.go`). A
  model input may not declare `boundedBy` (`validateSchema` in `pkg/oam/model/load.go`), because no test holds one
  a document states. A `ComponentDefinition` publishes bounds from the markers it lists, and states the marker
  classes it was checked for, so a policy refuses a definition that did not state a class it bounds
  (`MarkerBounds` in `pkg/oam/builtin/components/passthrough_markers.go`, `RefusalMarkerClassUnstated`).

What a configuration trait would be, in one paragraph: a YAML document with inputs, CEL values and parts, like a
model. Where the authored trait appears on a component, the engine runs the document with the trait's properties as
inputs and the carrier as `self`. The parts it emits are components, which the engine builds, and built-in traits,
which the engine applies to the carrier. Each is held to the environment policy by the checks that already apply to
it. The author of the trait states nothing about the policy.

The eight decisions follow in dependency order, the last one after the others because it concerns the policy. An
earlier answer narrows a later one. Each section reads on its own.

## 1. What a configuration trait may do to its carrier

**The question.** A trait document writes the objects it adds next to the carrier, and may ask for built-in traits on
the carrier. Beyond that, may it change the carrier's own objects, for example by stamping labels or annotations the
author of the trait supplies?

**What changes for an author of `app.yaml`.** Nothing for the author who only attaches the trait. For the person who
writes a trait document, it decides whether they can write "add an annotation to the Deployment" or only "add a
ServiceMonitor next to it".

**Options.**

- **(a) Add objects, and ask for built-in traits on the carrier.** This is the start shape the maintainer recorded.
  It is what a rule at trait position can do (`loweringPositionRules`). The rule itself changes nothing of the
  carrier, but a built-in trait it asks for does what that trait does: `configmap` with `mountPath` adds a volume and
  a mount to the carrier's workloads (`pkg/oam/builtin/traits/configmap.go`). So the carrier can be changed as far as
  the built-in traits allow, and no further. Every object added is held to the checks that already apply to it, so
  the limits of the environment policy are not reopened. The policy's lists of trait types are another matter: they
  judge the trait the author wrote and also the built-in traits it asks for (decision 8, answer (b)); only the
  built-in rules, `expose` among them, are judged as authored.
- **(b) (a), and stamp author-supplied labels or annotations on the carrier's objects.** Nothing at lowering can do
  this: the carrier is read-only to a rule, and only a `TraitHandler`'s `Apply` changes a built application. When the
  question was asked, no built-in trait took labels or annotations for the carrier's objects (those that take
  annotations, such as `ingress`, set them on the object they write). So (b) needed a new Go trait first, and that
  trait is useful with or without this feature. It now exists: the `metadata` trait (go-kure/launcher#1912, merged in
  go-kure/launcher#1913).
- **(c) A patch format.** Excluded: the issue records that it would reopen every policy check, and a patch can write
  any field of any object.

**Recommendation (not taken): (a). Mark: trade-off.** It is the maintainer's recorded start, and the code supports
exactly it. What he trades: a trait document cannot stamp author-supplied labels or annotations on the carrier's
objects until a Go trait for that exists. The idea of a trait that only stamps annotations ("trait passthrough" in the
body of go-kure/launcher#102) stays recorded there, and a new Go trait would serve it whether or not this feature
exists.

**Answer: (b), 2026-12-06 14:02 CET, on the status page; differs from the recommendation**
(https://github.com/go-kure/launcher/issues/102#issuecomment-7457846508). A trait document may add objects next to the
carrier, ask for built-in traits on it, and stamp labels and annotations its author chose. The stamp is the built-in
`metadata` trait, which a trait document asks for like any other built-in trait, so the answer needs no new engine
rule. Work items 1 and 4.

## 2. The document: a new kind, or a mode of `Model`

**The question.** Where does an author write a trait: in a new document kind, or in the existing `Model` kind with a
switch that says "this one is a trait"?

**What changes for an author of `app.yaml`.** The author of a trait writes a file next to the application's models
(how it is loaded is decided with the build, as models load from `models/` and `--model` today), and the `kind:` line
of that file differs between the options. The author who attaches the trait sees no difference.

**Options.**

- **(a) A new kind, for example `TraitModel`** (asked under that name, and answered as `kind: Trait`). It would share the loader's strict decode, the CEL environment, the
  budgets and the limits with `Model`, and have its own list of fields. `outputs`, which publishes the records of a
  model's parts for other components to read, has no meaning for a trait and would not be in it. Each kind refuses
  the other's fields by being unknown to it, so the format needs no rule of the form "this field is refused in that
  mode". The cost is one more document kind in the list of documents and its docs.
- **(b) `Model` with `spec.position: trait`.** One kind, one loader. A field that means nothing for a trait, such
  as `outputs`, must be refused in code when the switch is set, and the next field added to `Model` must be
  considered for both modes.
- **(c) Keep `Model` unchanged and add a small binding document** (`TraitDefinition`) that names a model and says
  which trait type it implements. Two files for one trait, and a model that is both a component type and a trait
  body has two identities.

**Recommendation: (a). Mark: trade-off.** The code favours (a): `Load` decodes strictly with `KnownFields`, so a
separate kind is refused field by field for free, and the format has no stability promise before GA
(`AGENTS.md`, document-format changes). What he weighs is the size of the public format: a new kind is a new word to
learn and document, where (b) adds one field to a kind authors know.

**Answer: (a), 2026-12-06 16:00 CET, on the status page; same as the recommendation, with a new name**
(https://github.com/go-kure/launcher/issues/102#issuecomment-7459480382). At 15:59 CET he remarked "I think given the
overview, kind: Trait is the more logical name", and option (a) was renamed from `TraitModel` to `kind: Trait`. A trait
is its own document kind under `apiVersion: launcher.gokure.dev/v1alpha1`, separate from `kind: Model`, with its own
field list, loaded the way models are. The comment records that the name clashes with no existing launcher document
kind and no built-in trait type. Work item 1.

## 3. What the trait may read about its carrier

**The question.** A trait document runs where a component carries it. What may it know about that component?

**What "the carrier" is.** The component as it stands in the round that lowers the trait. A component of a type a
component rule claims is lowered first, and its custom traits are forwarded to the member the rule chooses. For a
`webservice`, `WebserviceRule` sends `expose`, `ingress`, `httproute` and `monitoring` to the `service` member
(`webserviceServiceTraits` in `pkg/oam/builtin/components/webservice.go`), `prune-protection` and `force-replace` to
every member (`oam.IsObjectWideTrait`), and every other trait, a configuration trait included, to the `role-deployment`
member, whose properties hold `ports` where the author wrote `port`. The members are the `role-deployment`, the
`service`, and a `serviceaccount` that the rule adds unless the author names an existing `serviceAccountName`
(`roleServiceAccount` in `pkg/oam/builtin/components/role_members.go`). Every member keeps the component's name. So
what the trait can read is the member, and not always what the author wrote.

**What changes for an author of `app.yaml`.** The author of a trait document decides what the trait can adapt to.
For example, whether a scrape object written by a trait can select the carrier's pods correctly. The author who
attaches the trait sees what the trait does with the carrier's name, nothing more.

**Options.**

- **(a) Only `self.name` and `self.application`.** This is what a model reads of its component today
  (`pkg/oam/model/README.md`). The trait writes an object whose selector uses `self.name`. That is wrong for a
  carrier whose name is over 63 characters: the pods' `app` label carries `oam.ComponentLabelValue(name)`, which
  shortens the name (`componentLabels` in `pkg/oam/builtin/traits/labels.go`), and the model environment has no
  function that computes it.
- **(b) (a), and the value of the `app` label that the built-in traits select the carrier's pods by**
  (`componentLabels`). One more string in `self`. It removes the case above.
  It is additive: a field added to `self` later breaks no existing trait document.
- **(c) (b), and the carrier's type and properties as a read-only map.** The engine hands a rule the carrier as it
  stands (`LoweringContext.Component`), so this is cheap and pure, and the enclosing context is an input the
  lowering engine allows a rule (D5 in `design-lowering-engine.md`). What it hands over is the member described
  above, not the component the author wrote: a trait on a `webservice` reads the `role-deployment` member's type and
  its `ports`. Giving a trait the authored component instead would need a new field: `LoweringContext` carries the
  document as it stands, the carrier, the origin and the allocator, and no copy of the component as authored. The
  cost is coupling: a trait that reads `self.properties.ports` works for the member types that name the property so,
  and for the others it either fails the build (the evaluator reports a missing key as an error, `siteError` in
  `pkg/oam/model/eval.go`) or must guard every read. Every trait document then carries knowledge of the carrier
  types and of how their rules lower them.
- **(d) Facts about the objects the carrier builds** (does it have a Service, which port). Not possible. A rule
  runs before the carrier's objects exist; only `TraitHandler.Apply` sees them. This is the part of the Go
  `monitoring` trait that no configuration trait can reproduce. Listed as excluded.

**Recommendation: (b). Mark: trade-off.** (b) fixes a real defect of (a) with one string and closes nothing:
(c) can be added later without breaking a document. He weighs what a configuration trait cannot do until then, which
is adapt to the carrier's properties, against a surface that couples every trait document to the carrier types.

**Answer: (b), 2026-12-06 16:05 CET, on the status page; same as the recommendation**
(https://github.com/go-kure/launcher/issues/102#issuecomment-7459558871). A trait document reads the name and the
application of the component that carries it, as a model reads today, and the value of the `app` label that the
carrier's pods carry (the shortened form for a name over 63 characters). The carrier's type and properties stay unread,
and can be added later without breaking a document. Work item 4.

## 4. Where a trait applies

**The question.** Can a trait document say which component types it supports, so that attaching it elsewhere is
refused with a clear message?

**What changes for an author of `app.yaml`.** An author who attaches a trait to a component type it does not
support gets a refusal that names the supported types, as for `scaler` today. A trait that supports every
component, as under (a), gives the author whatever the trait's parts produce on that carrier, which may be a broken
object.

**Options.**

- **(a) No restriction field: a configuration trait applies to any component**, as most built-in traits do.
- **(b) An optional list of supported component types in the document, refused elsewhere.** The check exists
  for built-ins as the map `traitComponentRestrictions` in `pkg/oam/validate.go` (`scaler`, `disruption`,
  `monitoring`). That map is package state keyed by trait name, so a configuration trait needs the restriction
  held per transformer. `validateTrait` also skips the check when the carrier is a type a lowering rule
  claims (`componentIsLowerable`), so for such a carrier the check would have to run when the trait is lowered, against
  the carrier as it stands then, because the lowering replaces the trait. What the list names is part of the choice:
  there a `webservice` is its `role-deployment` member (decision 3), so a list written in authored types would never
  match, and one written in member types names types the author did not write.

**Recommendation (not taken): (b), optional, checked when the trait is lowered against the type it lands on. Mark:
trade-off.** A document that writes no list is unrestricted, so authors who do not need it pay nothing, and the one who
does gets the refusal built-ins already give. What he trades is the wording of that refusal: it names a member type such
as `role-deployment`, where the author wrote `webservice`.

**Answer: (b) with a required list, 2026-12-06 16:08 and 16:23 CET, on the status page; differs from the
recommendation** (https://github.com/go-kure/launcher/issues/102#issuecomment-7459812674). At 16:08 CET he answered "B
but why optional? I'd say required?", and at 16:23 CET settled it: "A: required, with an explicit any entry". So every
trait document must state the component types it supports, and a trait that fits every component writes one explicit
"any" entry. A document without the list is refused. The list is matched against the type the author wrote in
`app.yaml` (for example `webservice`) as well as the member type the trait lands on, so authors write the names they
know, and attaching the trait to another type is refused with a message that names the supported types. The spelling
of the "any" entry is a proposal for the build to settle: `supports: ["*"]`. The authored type is already in the
lowering context (`Origin.ComponentType`, beside the member type in `Component.Type`), so no new field is needed; the
page read that from the code and work item 5 pins it with a test. Work items 1 and 5.

## 5. The bounds a configuration trait publishes

**The question.** The environment policy limits what a trait's inputs can ask for (an image registry, a replica
count, a storage size). Does the trait's published schema say which inputs are limited?

**What changes for an author of `app.yaml`.** Nothing for the build: a value that breaks a limit is refused when the
kind it ends up in is built, whatever the trait's schema says. It changes what a form or editor built on the
published schema can warn about before the build runs.

**What the code shows.** Every object a trait adds is built by a component or by a built-in trait, and is held to
the checks that already apply to it: a handler's `ApplyPolicy` where its config has one (the `monitoring` and
`configmap` configs have none), and the engine's own checks, such as the object kind policy. A part of a
`ComponentDefinition` kind that did not state a marker class the policy bounds is refused
(`RefusalMarkerClassUnstated`). The limits therefore do not depend on what the trait publishes. The maintainer's
note of 2026-11-28, that such a trait needs a rule for deriving its bounds, concerns the published `boundedBy` only,
because `BoundedBy` is read by nothing.

**Options.**

- **(a) Publish none, and say so.** A configuration trait declares no `boundedBy`, as a model does today
  (`validateSchema` still refuses one on an input) and as the Go `monitoring` trait does when it raises no
  refusal. A form cannot warn about this trait's inputs. The checks at build time are unchanged.
- **(b) Derive the simple case.** An input that is the whole value of one property of a part takes the classes that
  part's type declares for that property. Any other use of an input (a CEL expression, a list element) publishes
  none. The `BoundedBy` contract allows this under-declaring: "a property that declares none is not shown to be
  unbounded". The contract also says a built-in type declares only what a test holds, and the derivation of an
  author's own trait has no such test, unless the build checks it.
- **(c) The author states the classes, and the build checks them.** The document may list `boundedBy` on an input,
  and the build refuses a class that the parts it flows into cannot cause. The check needs the same flow analysis
  as (b), so (c) costs more than (b) and publishes no more than the author wrote.

**Recommendation (not taken): (a) now, with the schema field left open for (b). Mark: trade-off.** (a) needs no new
test to hold a declared class, and enforcement does not wait on it. What he trades is form-time warnings for traits: a
user of an editor learns of a limit at build instead of while typing. (b) can be added later without changing any
document, because it only fills a field the schema already has.

**Answer: (b), 2026-12-06 17:00 CET, on the status page; differs from the recommendation**
(https://github.com/go-kure/launcher/issues/102#issuecomment-7460359513). Launcher derives the published `boundedBy`
of a trait input that is the whole value of one property of a part: the input takes the classes that part's type
declares for that property. Any other use of an input (a CEL expression, a list element, a second place) publishes
none, which the contract allows. An author still may not declare `boundedBy` on an input. The limits themselves stay
enforced at build on the objects the trait adds, whatever is published. The `BoundedBy` contract says a type declares
only what a test holds, so the derivation needs its own test: rows in the shape of `TestBoundedBy_Rows`
(`pkg/oam/builtin/registry/bounded_by_test.go`) that build a trait document, break the class at the property the input
flows into, and read the refusal's class, plus rows showing that other uses publish none. Work item 6.

## 6. The trait's name, and its place in the policy's trait lists

**The question.** What does an author write as the `type:` of a configuration trait, and how does a policy that
forbids, allows or requires trait types name it?

**What changes for an author of `app.yaml`.** The string after `type:` in `traits:`. And, for the platform that
writes the environment policy, which exact string goes into its lists.

**What the code shows.** Handlers and rules are registered under a plain key, and a document's trait is dispatched
by that key (`t.traitLoweringRules[trait.Type]` in `pkg/oam/lowering.go`). A type that has a declared identity
(`DeclareTraitTypes` in `pkg/oam/typeid_transformer.go`) can be written as its identity or, when unique, its short
name. `Transform` rewrites every authored type to its registered key first (`resolveTypes`), then collects the trait
types the document uses (`collectTraitTypes`) and compares them with the lists the policy returns,
`ForbiddenCapabilities`, `AllowedCapabilities` and `RequiredCapabilities` (`enforceCapabilityConstraints` in
`pkg/oam/transform.go`). So both spellings of one declared trait reach the lists as one key, and a list entry names
that key. The "captured before lowering" comment concerns a rule that renames a
trait (`expose` to `ingress`), not these spellings. For a model, the registered key is its identity in canonical form
(`Model.Key`, where `v2` and `v2.0.0` are one version); a configuration trait keyed the same way would be listed by
that form.

**Options.**

- **(a) A plain name, like the built-ins** (`monitoring`), with no declared identity. A clash with a built-in name
  or another configuration trait is refused, as decided for definitions and models on 2026-11-28. No version in the
  name: a changed trait is the same name with different behaviour.
- **(b) A declared identity, `<name>.<domain>@<version>`, as a model has.** The author may write the identity or the
  unique short name, as for components today, and no new resolution step is needed. The version lets a published
  trait keep its meaning: the compositions note on go-kure/launcher#102 (a direction under discussion, not decided)
  says a published definition version never changes, and a change is a new version. The cost is on the policy side:
  a list entry must be the registered key in canonical form, so an entry written as `x.example@v1` does not match a
  trait keyed `x.example@v1.0.0` (read from how `Model.Key` is built, not from a test of a trait).
- **(c) A declared identity, with the short name refused in documents.** One spelling for authors as well as the
  lists. It needs code the resolver does not have: it accepts a unique short name for every declared type.

**Recommendation (not taken): (b). Mark: trade-off.** Only a version in the name lets a published trait keep its
meaning, and the resolver already carries it. He weighs longer `type:` strings and a policy entry in canonical form,
which a platform that writes `@v1` gets wrong without a message, against a name that cannot change meaning under a
user.

**Answer: (c), 2026-12-06 17:11 CET, on the status page; differs from the recommendation**
(https://github.com/go-kure/launcher/issues/102#issuecomment-7460516277). A trait has a declared identity,
`<name>.<domain>@<version>`, as a model has, and a document must write that full identity as the trait's `type:`. A
short name is refused for a trait type, so authors and the policy lists use one spelling, and a published version keeps
its meaning. The answer covers trait types only: component types from `kind: Model` keep their current resolution.
The refusal needs resolver code that does not exist today, because the resolver accepts a unique short name for every
declared type: it would go in `resolveRef` (`pkg/oam/typeid_transformer.go`), behind a flag the type index holds for a
position's identity-only types (work item 2, built as a per-name flag that `Transformer.DeclareIdentityOnlyTraitTypes` sets). The policy lists compare strings, so an entry written `x@v1` would never
match a trait keyed `x@v1.0.0`, and a forbid entry would then forbid nothing. Work item 3 brings a `name@version` list
entry to the canonical key form before it compares.

## 7. Capability binding

**The question.** A cluster profile can bind a capability to a trait type, such as `volsync`, to supply values that
differ per cluster. May a configuration trait take such a binding?

**What changes for an author of `app.yaml`.** A trait that takes a binding gets values from the cluster profile for
the inputs the author leaves out, and refuses an authored value for an input the profile reserves.

**What the code shows.** The engine merges the bound rendering into the trait's properties before a trait rule runs,
and warns, or refuses in strict mode, when a custom trait type has a binding and no `CapabilityDefinition`
(`lowerDocumentBody` trait branch in `pkg/oam/lowering.go`). For a rule that publishes a property schema it also
refuses an authored value for a `platformReserved` property. A model input may declare
`platformReserved` (`pkg/oam/model/load_schema_fields_test.go`). A rule's `CapabilityRequired` makes a missing
binding an error: the check tests only that a binding matched, and says nothing of what it holds, so a binding with
an empty rendering passes it. A required key of a capability-bound trait is checked on the merged properties, so a
key the profile supplies is not refused, and a trait no binding matches is checked as written
(`validateAuthoredTrait` in `pkg/oam/property_validate_authored.go`). That function's comments describe a trait
handler. `TestTransform_TopLevelRequiredAfterMerge` (`pkg/oam/top_level_required_test.go`) covers a Go trait rule
through the transform. A YAML-defined configuration trait has no test until one is built, so its top-level case is
future verification.

**Options.**

- **(a) Take the engine's behaviour as it is.** The trait's inputs are its schema, so a binding for the trait's
  type merges with no extra field. An input that must come from the profile is declared `required` and
  `platformReserved` together: an authored value is refused, and a value neither the author nor the profile
  supplies is refused as a missing required input. A trait with no binding in the profile runs on its authored
  inputs.
- **(b) (a), and a document field that makes a missing binding an error**, the document form of
  `CapabilityRequired`. It differs from a required, reserved input: it asks that the profile bind the trait, and not
  that the binding hold a value. A trait with no input the profile must supply can still require the binding. A
  required, reserved input instead forces the platform to supply a value, and changes which documents are accepted.
- **(c) Refuse bindings for configuration traits.** The engine would have to be told to skip them.

**Recommendation: (a). Mark: trade-off.** It needs no new field and no new rule: the engine already does it for
every rule that publishes a schema. What he weighs is a trait whose only need is that the cluster profile mentions
it: (a) cannot say that, and (b) can be added later as one optional field without changing any document. (c) would
add code to remove a behaviour that costs nothing.

**Answer: (a), 2026-12-06 17:25 CET, on the status page; same as the recommendation**
(https://github.com/go-kure/launcher/issues/102#issuecomment-7460713539). A trait takes a cluster profile's capability
binding with the engine's behaviour as it is, and no new document field. A binding for the trait's type merges into its
inputs before it runs. An input that must come from the profile is declared `required` and `platformReserved`
together: an authored value for it is refused, and a value that neither the author nor the profile supplies is refused
as missing. A trait that no binding matches runs on its authored inputs. A field that makes a missing binding an error
can still be added later as one optional field. Work item 4 holds this with tests, because a YAML-defined trait has
none until it is built.

## 8. Which trait types the policy's lists judge

**The question.** An environment policy can forbid trait types, allow only some, or require one (for example "no
`ingress`", or "the application uses a `networkpolicy`", which one component carrying it satisfies for the whole
application). When a configuration trait asks for built-in traits, does the policy judge those built-in traits too,
or only the configuration trait the author wrote?

**What changes for an author of `app.yaml`.** Under (a), a document that reaches `ingress` through a configuration
trait passes a policy that forbids `ingress`, and the same document with `ingress` written out is refused. Under (b)
both are refused alike, and a policy that allows only some trait types must also allow the built-in traits a
configuration trait writes: allowing the trait's own name is not enough, so a change to what the trait writes can
refuse an `app.yaml` that did not change. For the platform that writes the policy, it decides whether a forbidden
type can be reached through a trait document.

**What the code shows.** The lists are compared with the authored trait types plus the traits a component-position
rule that is not built in wrote itself (`withEmittedTraitTypes` in `pkg/oam/transform.go`). The engine records those
in the component branch of `lowerDocumentBody` (`recordEmittedTrait`, skipped for a built-in rule and for a trait
the rule forwarded), which is how a model's part traits are judged. The trait branch records nothing: the comment on
`withEmittedTraitTypes` says a trait-position rule's output is never in the emitted set, so that `expose` is judged
as `expose` and not as the `ingress` it becomes. Only `enforceCapabilityConstraints` reads the three lists. That is
today's rule for `expose`, and the user documentation states it
(`site/content/api-reference/oam/policy-and-capability.md`: "A trait-position rule's output is not judged: the
authored type is"). A platform that wants no `ingress` at all forbids `expose`. A configuration trait differs in one
respect: its author writes the trait document, where `expose` is launcher's own rule steered by the cluster profile,
so what a configuration trait writes is the author's choice, and not judging it leaves a way round a forbid list. The limits and the object kind policy still hold the objects such a trait writes.

**Options.**

- **(a) Judge the configuration trait alone, as `expose` is judged.** No engine change. A platform that wants to
  constrain what configuration traits reach forbids the trait by its key, or relies on the checks on the objects.
  It cannot say "no `ingress`" and have that hold through a trait document.
- **(b) Also judge the traits a trait rule that is not built in writes**, as a model's part traits are judged: record
  them in the trait branch the way the component branch does. A small engine change. `expose` and the other built-in
  rules are unchanged (`RegisterBuiltinTraitLowering` marks them), and no document that exists today uses a
  configuration trait.
- **(c) Refuse a configuration trait that writes traits.** Excluded: it contradicts the start shape the maintainer
  recorded (a trait that asks for built-in traits on its carrier).

**Recommendation: (b). Mark: trade-off.** It closes a path around a forbid list with the mechanism the engine already
uses for a model, and it changes nothing for a built-in trait. (a) leaves a platform with no way to forbid a type for
every route to it. What he trades: under an allow list, the platform must allow what each configuration trait writes
as well as the trait, so a trait that starts writing another type can refuse an unchanged `app.yaml`, as a model's
part traits can today.

**Answer: (b), 2026-12-06 17:48 CET, on the status page; same as the recommendation**
(https://github.com/go-kure/launcher/issues/102#issuecomment-7461052742). The environment policy's forbid, allow and
require lists also judge the built-in traits that a trait document asks for, the way a model's part traits are judged
today. The built-in rules such as `expose` are unchanged. The trait branch of `lowerDocumentBody` needs to record each
trait a non-built-in trait rule writes, as the component branch does with `recordEmittedTrait`, and the comment on
`withEmittedTraitTypes` and the user-documentation sentence quoted above ("A trait-position rule's output is not
judged") then speak of built-in trait rules only. Work item 3.

## Consequences

Once the work items below are built, a configuration trait is a new document kind, `kind: Trait`, loaded like a model,
and it runs as a trait lowering rule on the model engine. It lists the component types it supports, or one explicit
"any" entry, and the list is matched against the type written in `app.yaml` and the member type it lands on. It adds
components and asks for built-in traits, `metadata` included, so it can stamp labels and annotations its author chose.
It reads the name, the application and the selector labels of the carrier as lowered. It publishes the `boundedBy`
that launcher derives for an input that is the whole value of one property of a part, and no other. It is named by a
declared identity, `<name>.<domain>@<version>`, which every document writes in full: a short name is refused. It takes
a class through a class input. The policy's forbid, allow and require lists judge the
built-in traits it writes as they judge a model's part traits, and a `name@version` entry in those lists is read in
canonical form. The limits of the policy stay where they are, on the objects the trait adds.

## Work items

Seven items, in build order. Each is one pull request that merges alone with its tests, and each changes the document
format, so each takes the `format` scope. Items 1, 2 and 3 depend on nothing, so they can go at the same time. A name
marked as a proposal is settled by the item that builds it. The file names are where the code goes today or, for a new
file, a proposal. Each item gets its own detailed plan when it is filed as an issue.

1. **The document kind and its loader.** A `kind: Trait` document under `launcher.gokure.dev/v1alpha1`: `metadata`
   with name and version, and a `spec` with `celEnv`, a required `supports` list, `inputs`, `exclusive`, `values` and
   `parts`, and no `outputs`. Decoding is strict, with the same indirection and null checks as `Load`.
   - Decisions: 2, and the document half of 4. The "any" entry is proposed as `supports: ["*"]`, alone in the list.
   - Files: new `trait_types.go` and `trait_load.go` in `pkg/oam/model`, tests beside them, `pkg/oam/model/README.md`.
   - Proof: `TestLoadTrait_Valid`, `_UnknownFieldRefused`, `_SupportsRequired`, `_SupportsAnyEntry` (`*` mixed with
     other entries refused), `_OutputsRefused`, `_BoundedByRefusedOnInput`; `Load` still refuses `kind: Trait`.
   - Depends on nothing. Leaves out: registering or running a trait.
2. **Identity-only trait types.** The type index holds, per position, the types that must be written as a full
   identity. A short or versionless reference to one is refused with a message naming the identity, and `@v1` still
   equals `@v1.0.0`.
   - Decision: 6.
   - Files: `pkg/oam/typeid_transformer.go` (`typeIndex`, `resolveRef`), `pkg/oam/typeid.go` only if the registry needs
     a lookup, and the "Type identity" section of `pkg/oam/README.md`.
   - Proof: `TestResolveTypes_IdentityOnlyTrait`: short name refused, full identity resolves, other trait types and every
     component type keep their short names, and `resolveEmitted` keeps a registered key.
   - Depends on nothing. Leaves out: any trait that sets the flag.
3. **The policy lists judge what a non-built-in trait rule writes, and read canonical entries.** The trait branch of
   `lowerDocumentBody` records each emitted trait with `recordEmittedTrait` when its rule is not built in
   (`builtinTraitTypes`). Before `enforceCapabilityConstraints` compares, a forbid, allow or require entry of the form
   `name@version` is brought to the canonical key form that `Model.Key` uses; a plain entry such as `expose`, and an
   entry that is not a valid identity, is left as written.
   - Decisions: 8, and the policy-list half of 6.
   - Files: `pkg/oam/lowering.go`, `pkg/oam/transform.go` (`withEmittedTraitTypes`, `enforceCapabilityConstraints`), and
     `site/content/api-reference/oam/policy-and-capability.md`.
   - Proof, in `capability_emitted_test.go`, through a stub trait rule that is not built in: forbidden, outside the
     allowed list, and satisfying a required entry; `expose` unchanged; a forbid, an allow and a require entry written
     `x@v1` act on a trait keyed `x@v1.0.0`; plain entries unchanged.
   - Depends on nothing. Leaves out: resolving a short-name entry to its identity, which still matches nothing for an
     identity-only trait.
4. **The trait rule and its registration.** A rule in `pkg/oam/model` that implements `oam.TraitLoweringRule` for a
   loaded trait: the property schema comes from `inputs`; the model engine evaluates `values` and `parts` with `self`
   holding the name, the application and the `app` label value (proposed as `self.appLabel`, computed with
   `oam.ComponentLabelValue` of the carrier's name; since go-kure/launcher#2075 it is `self.selector`, the two
   selector labels); the parts become components and built-in traits. A registry method
   registers the rule, declares its identity and sets item 2's flag.
   - Decisions: 1, 3 and 7.
   - Files: new `trait_rule.go` and `registry.go` in `pkg/oam/model`, tests, `pkg/oam/model/README.md`.
   - Proof: a trait that emits a component and a built-in trait; a `metadata` part that stamps labels on the carrier's
     objects; the `app` label value for a name over 63 characters; a capability binding through `Transform` (an input
     declared `required` and `platformReserved`: an authored value refused, a profile value accepted, neither refused;
     no binding runs on authored inputs; a top-level required key checked after the merge); a trait on a model
     component still refused (go-kure/launcher#1528).
   - Depends on 1 and 2. Leaves out: the `supports` check, derived bounds, loading from a package.
5. **The `supports` check.** The rule matches the list against the authored type (`Origin.ComponentType`) or the
   member type (`Component.Type`) of the carrier; the "any" entry always matches; the refusal names the supported
   types. The restriction is held per transformer, not in the package map `traitComponentRestrictions`.
   - Decision: 4.
   - Files: the rule of item 4 and its tests, `pkg/oam/model/README.md`.
   - Proof: a trait on a `webservice` with `supports` of `webservice`, of `role-deployment`, of `service` (refused,
     message names the list) and of the "any" entry; a carrier no rule claims; a test that pins `Origin.ComponentType`
     for a trait forwarded to a member, because this page read it and did not run it.
   - Depends on 4. Leaves out: reading the carrier's type or properties from the document.
6. **Derived `boundedBy`.** At registration, an input that is the whole value of one property of one part takes that
   property's classes from the part type's schema, on the published copy of `inputs`. Any other use publishes none.
   - Decision: 5.
   - Files: new `trait_bounds.go` in `pkg/oam/model`, rows for a trait in `pkg/oam/builtin/registry/bounded_by_test.go`,
     the `BoundedBy` comment in `pkg/oam/schema.go`, `pkg/oam/model/README.md`.
   - Proof: rows in the shape of `TestBoundedBy_Rows`: the document passes, one change breaks the class, and the
     refusal carries the derived class; rows where the input is used in an expression, as a list element or in two
     places publish none; every derived class has a row; the loader still refuses an authored `boundedBy`.
   - Depends on 4. Leaves out: any bound the author states.
7. **Loading from a package, an example and the reference docs.** `kurel build` loads `kind: Trait` documents from the
   `models/` directory and `--model` files (`pkg/cmd/kurel/models.go`), a shipped trait travels in the binary on the
   route of go-kure/launcher#1735, and there is one example package and one reference page for the kind.
   - Decisions: 2, 6 and 8, end to end.
   - Files: `pkg/cmd/kurel/models.go` and its README, an example under `examples/`, a page under
     `site/content/api-reference/oam/`, `site/docs-map.yaml`.
   - Proof: a `kurel build` test of a trait on a `webservice`; the same package under a forbid list for a built-in trait
     the trait writes; a short-name `type:` refused with the identity named.
   - Depends on 3, 4, 5 and 6. Leaves out: converting a Go trait. The pull request says "Part of
     go-kure/launcher#102", because the issue also covers custom components.

## What this page does not cover

- **The spike branch.** `spike/102-custom-definitions` is untouched.
- **A template language or a plugin interface.** Both ideas in the body of go-kure/launcher#102 stay recorded there.
- **A trait on a model component** (go-kure/launcher#1528), refused when this page was written and forwarded
  since go-kure/launcher#2051, and the conversion of the Go `monitoring` trait, which is decided against for now.
- **Which trait ships.** The route follows the one decided for definitions and models (`pkg/oam/shipped`), and no trait
  uses it yet.
- **The effort of each work item.** The list gives the order and the dependencies. Each item gets its own plan when it
  is filed as an issue.

## Decisions

All eight were answered by the maintainer on 2026-12-06, on the status page. Each answer is in its section, with the
comment on go-kure/launcher#102 that states it.

1. What a configuration trait may do to its carrier: answered (b), the stamp through the `metadata` trait. Differs from
   the recommendation (a).
2. The document: a new kind or a mode of `Model`: answered (a), a new kind named `kind: Trait`. Same as the
   recommendation, renamed from `TraitModel`.
3. What the trait may read about its carrier: answered (b), the name, the application and the `app` label value. Same
   as the recommendation.
4. Where a trait applies: answered (b) with a required list and an explicit "any" entry, matched against the authored
   type and the member type. Differs from the recommendation, which made the list optional and checked it against the
   member type.
5. The bounds a configuration trait publishes: answered (b), launcher derives the whole-value case. Differs from the
   recommendation (a).
6. The trait's name, and its place in the policy's trait lists: answered (c), the full declared identity and no short
   name. Differs from the recommendation (b).
7. Capability binding: answered (a), the engine's behaviour as it is. Same as the recommendation.
8. Which trait types the policy's lists judge: answered (b), the lists also judge the built-in traits a trait document
   asks for. Same as the recommendation.
