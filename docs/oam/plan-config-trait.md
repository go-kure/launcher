# Plan: a trait defined without Go

Status: draft, no decision taken. This page lists the decisions that go-kure/launcher#102 leaves to the maintainer
for one feature, a trait that an author defines in a YAML document instead of Go code. Each decision has its own
section, with its options and a recommendation. The "Decisions" section at the end records each one as open. The
answers go in a later change.

The page reads the code at launcher commit `9a69243d8`. A cite names a file and the function or text to find, never
a line, because lines move.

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
- **A `CapabilityDefinition` does not define a trait.** It declares the rendering schema for a custom trait type that
  a Go handler implements (`pkg/oam/types.go`, `CapabilityDefinition`). The example `examples/custom-capability`
  says so in its own comment: the `redis-sidecar` trait is "implemented by the downstream consumer's handler".
  A trait type that has neither a handler nor a lowering rule fails with "no handler for trait type"; a
  `CapabilityDefinition` provides neither.
- **A model defines a component type, and cannot carry a trait on its own component.** `model.Registry` registers
  a component lowering rule, and `refuseTraits` refuses a trait on a component of a model type
  (go-kure/launcher#1528). A part of a model can carry a trait, and the engine treats it as authored
  (`Rule.EmitsAuthoredTraits`).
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
  judge the trait the author wrote and not the built-in traits it asks for, as for `expose` today (decision 8).
- **(b) (a), and stamp author-supplied labels or annotations on the carrier's objects.** Nothing at lowering can do
  this: the carrier is read-only to a rule, and only a `TraitHandler`'s `Apply` changes a built application. No
  built-in trait takes labels or annotations for the carrier's objects (those that take annotations, such as
  `ingress`, set them on the object they write). So (b) needs a new Go trait first, and that trait is useful with or
  without this feature.
- **(c) A patch format.** Excluded: the issue records that it would reopen every policy check, and a patch can write
  any field of any object.

**Recommendation: (a). Mark: trade-off.** It is the maintainer's recorded start, and the code supports exactly it.
What he trades: a trait document cannot stamp author-supplied labels or annotations on the carrier's objects until a
Go trait for that exists. The idea of a trait that only stamps annotations ("trait passthrough" in the body of
go-kure/launcher#102) stays recorded there, and a new Go trait would serve it whether or not this feature exists.

## 2. The document: a new kind, or a mode of `Model`

**The question.** Where does an author write a trait: in a new document kind, or in the existing `Model` kind with a
switch that says "this one is a trait"?

**What changes for an author of `app.yaml`.** The author of a trait writes a file next to the application's models
(how it is loaded is decided with the build, as models load from `models/` and `--model` today), and the `kind:` line
of that file differs between the options. The author who attaches the trait sees no difference.

**Options.**

- **(a) A new kind, for example `TraitModel`.** It would share the loader's strict decode, the CEL environment, the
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

## 3. What the trait may read about its carrier

**The question.** A trait document runs where a component carries it. What may it know about that component?

**What "the carrier" is.** The component as it stands in the round that lowers the trait. A component of a type a
component rule claims is lowered first, and its custom traits are forwarded to the member the rule chooses. For a
`webservice`, `WebserviceRule` sends `expose`, `ingress`, `httproute` and `monitoring` to the `service` member
(`webserviceServiceTraits` in `pkg/oam/builtin/components/webservice.go`), `prune-protection` and `force-replace` to
every member (`roleObjectTraits`), and every other trait, a configuration trait included, to the `role-deployment`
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

## 4. Where a trait applies

**The question.** Can a trait document say which component types it supports, so that attaching it elsewhere is
refused with a clear message?

**What changes for an author of `app.yaml`.** An author who attaches a trait to a component type it does not
support gets a refusal that names the supported types, as for `scaler` today. Without a restriction the author
gets whatever the trait's parts produce on that carrier, which may be a broken object.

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

**Recommendation: (b), optional, checked when the trait is lowered against the type it lands on. Mark: trade-off.** A
document that writes no list is unrestricted, so authors who do not need it pay nothing, and the one who does gets
the refusal built-ins already give. What he trades is the wording of that refusal: it names a member type such as
`role-deployment`, where the author wrote `webservice`.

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

**Recommendation: (a) now, with the schema field left open for (b). Mark: trade-off.** (a) needs no new test
to hold a declared class, and enforcement does not wait on it. What he trades is form-time warnings for traits: a
user of an editor learns of a limit at build instead of while typing. (b) can be added later without changing any
document, because it only fills a field the schema already has.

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

**Recommendation: (b). Mark: trade-off.** Only a version in the name lets a published trait keep its meaning, and
the resolver already carries it. He weighs longer `type:` strings and a policy entry in canonical form, which a
platform that writes `@v1` gets wrong without a message, against a name that cannot change meaning under a user.

## 7. Capability binding

**The question.** A cluster profile can bind a capability to a trait type, such as `expose`, to supply values that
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

## Consequences

If the recommendations are taken as written: a configuration trait is a new document kind loaded like a model, runs
as a trait lowering rule with the model engine, adds components and asks for built-in traits, reads the name,
application and `app` label of the carrier as lowered, may list the component types it supports, publishes no
`boundedBy`, is named by a declared identity (`<name>.<domain>@<version>`), takes a capability binding through its
inputs, and has the traits it writes judged by the policy's lists as a model's are. The limits of the policy stay
where they are, on the objects the trait adds.

## What this page does not cover

- **Any implementation.** No code, test or example document, and the branch `spike/102-custom-definitions`
  is untouched.
- **A template language or a plugin interface.** Both ideas in the body of go-kure/launcher#102 stay recorded there.
- **A trait on a model component** (go-kure/launcher#1528), which stays refused, and the conversion of the Go
  `monitoring` trait, which is decided against for now.
- **How a trait is shipped**, which follows the route decided for definitions and models.
- **Sizing and order of the work.** The maintainer's answers decide it, and the work then goes into issues.

## Decisions

Each is open. The maintainer's answers go here, with the date, in a later change.

1. What a configuration trait may do to its carrier: open. Recommendation (a), trade-off.
2. The document: a new kind or a mode of `Model`: open. Recommendation (a), trade-off.
3. What the trait may read about its carrier: open. Recommendation (b), trade-off.
4. Where a trait applies: open. Recommendation (b), trade-off.
5. The bounds a configuration trait publishes: open. Recommendation (a), trade-off.
6. The trait's name, and its place in the policy's trait lists: open. Recommendation (b), trade-off.
7. Capability binding: open. Recommendation (a), trade-off.
8. Which trait types the policy's lists judge: open. Recommendation (b), trade-off.
