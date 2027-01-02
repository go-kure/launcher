# OAM Component Models

[![Go Reference](https://pkg.go.dev/badge/github.com/go-kure/launcher/pkg/oam/model.svg)](https://pkg.go.dev/github.com/go-kure/launcher/pkg/oam/model)

Package `model` defines the document format of a configuration-defined component model
(go-kure/launcher#1261). A model is a YAML document. It declares inputs, computes locals with
CEL, and lists the components (with their traits) that a component of the model's Component Kind expands to.
The [terms page](https://github.com/go-kure/launcher/blob/main/docs/terms.md) defines Component
Model and Trait Model.
A user can add a Component Kind without writing Go. A package build (`kurel build`, see the
[kurel CLI reference](https://pkg.go.dev/github.com/go-kure/launcher/pkg/cmd/kurel)) registers the
`Model` and `Trait` documents of the package, through `pkg/kurel`. Loading
models there relies on the evaluation budget: every call that copies a value pays for it,
including `format`, `sort` and `reverse`. The budget bounds the work of an evaluation, and not
the memory it allocates in total (see "What the budgets bound").

This release step covers the format, the expression environment and the evaluation of one expression.
`model.Load` decodes a document and checks its shape. It does not compile or run any expression.
`model.LoadTrait` does the same for a `kind: Trait` document, which a package build reads from the package
(go-kure/launcher#1923).
`model.Compile` compiles every expression of a loaded model against the environment below, and
`Compiled.Eval` runs one of them. `Compiled.Expand` builds the components of `spec.components` and binds
the outputs that a later entry reads. `model.Registry` registers a model as a Component Kind, and its rule
lowers a component of that Kind into those components. The emit hook and the limits of a whole build are
in. A trait a model writes on an entry of `spec.components` is resolved like an authored one: `Rule` implements
`oam.AuthoredTraitEmitter`, so the engine refuses a platform-reserved value in it, as in an
authored trait. A trait that a
trait document writes, on a part or as a carrier trait, is held to the platform-reserved keys only:
`TraitRule` implements the same interface. The hostile
corpus is in too: `rule_hostile_expr_test.go` for the limits of one expression and
`rule_hostile_build_test.go` for the limits of one build.

## Document

```yaml
apiVersion: launcher.gokure.dev/v1alpha1
kind: Model
metadata:
  name: webapp.acme.example   # <name>.<domain>
  version: v2                 # v<major>[.<minor>[.<patch>]]
spec:
  inputs:
    image: {type: string, required: true}
    replicas: {type: integer, default: 2}
  locals:
    - name: full
      expr: "${inputs.image + ':latest'}"
  outputs:
    deployment: "${components.app.name}"   # the record the model publishes under `deployment`
  components:
    - id: app
      type: deployment.apps@v1
      properties:
        replicas: "${inputs.replicas}"
      traits:
        - type: expose.launcher.gokure.dev@v1
          properties: {port: 80}
```

| Field | Rule |
|---|---|
| `apiVersion`, `kind` | `launcher.gokure.dev/v1alpha1` and `Model`. |
| `metadata.name` | `<name>.<domain>`. It must have a domain, so a model never takes the name of a Kubernetes kind. It follows the type identity grammar in `pkg/oam` (`oam.ValidateTypeIdentity`). |
| `metadata.version` | `v<major>`, `v<major>.<minor>` or `v<major>.<minor>.<patch>`. A short version is exact: `v2` is `v2.0.0`. |
| `spec.inputs` | Map of input name to `oam.PropertySchema`. Each name is a CEL identifier. Each schema has a `type` or `types`. A schema may set `additionalPropertiesSchema`, the schema of the values of an object's open keys, on an object only; the loader checks it as it checks `properties` and `items`. A schema may not set `boundedBy`, at any depth, `additionalPropertiesSchema` included, an empty list included: a bound is published where a test holds it, and nothing holds one a model states (go-kure/launcher#1580). It may not set `componentRef: true`, the mark on a string that names a component (go-kure/launcher#2167). It may not set `nullable: true`, since an input written `null` is the input left out (go-kure/launcher#2069). It may not set `derived` or `derivedKind` to a value either, and `derived: ""` reads as left out (go-kure/launcher#1956), nor `ofOptional`, which is for a `string` that takes a class by its own name (go-kure/launcher#2078). A schema of `type: class` holds a class alias (go-kure/launcher#2074): it names the class kinds in `of`, its `default` and each `enum` value are aliases of those kinds, and `class` is not a member of `types`. No other type sets `of`. A `default`, at any depth, has the type its schema states, and for an `integer` is inside the 64-bit range (`oam.ValidateInputDefault`); one that does not refuses the document. It may stand outside its `enum`, and may hold keys the schema does not declare and a `null` in a list. An `enum` member may not hold a `null` where no value keeps one, since it matches nothing: the loader refuses the document (go-kure/launcher#2131). See "Class inputs" below. |
| `spec.locals` | Ordered list of `{name, expr}`. A local reads inputs and earlier locals only; a local of a package reads more (see "Reads and order in a package"). Each name is a CEL identifier and is unique. |
| `spec.checks` | Optional list of `{expr, message}`, each of which must be true. `expr` is exactly one `${ }` hole that gives a bool. `message` is required plain text with no `${ }`. See "Checks" below. |
| `spec.outputs` | Required: the key must be there, and a model with no `outputs` (left out, or `null`) is refused when it is registered, naming the model. `outputs: {}` says the model publishes nothing. Otherwise a map of output key to exactly one `${ }` hole that is one read of the name of a record of an entry of `spec.components`, `${ components.<id>.name }` or `${ components.<id>.<key>.name }` (see `components[].id`); text around the hole, a computed name, a read of a record itself and an entry with `when` or `forEach` are refused when the model compiles, and the error names `spec.outputs.<key>` and the two forms. A key is a CEL identifier and is neither `name` nor `kind`. The model publishes each as an output of its own component, with the kind and the name the emitted component publishes: a model that emits this one reads it as `components.<id>.<key>.name`. The build holds each against the component the model emitted. Computed outputs are not supported: a string carries no provenance, so the build could not tell two objects of one name apart. |
| `spec.exclusive` | Optional list of groups `{keys: [a, b]}` of top-level input names, of which a component sets at most one. The shape and the rules are those of an exclusive group of an input's `properties` (`oam.ExclusiveGroup`): at least two keys, each a declared input, no key in two groups, no key `required`. A group's own `required` is refused at load, naming `spec.exclusive[i].required`: the engine enforces at most one at the top level of a component and does not enforce "exactly one". The model publishes the groups (`oam.ExclusivePropertiesProvider`), so the engine refuses a component that sets two keys of a group, naming both: `ValidateAuthoredProperties` (which `kurel build` runs) refuses an authored component before any component is evaluated, and the lowering refuses a component another model emits before it lowers it. `Transform` alone does not run the authored check, for a model or for any handler. Where the emitted model publishes `outputs` and the entry that emits it has no `forEach`, the outer model's expansion asks for them first, and that query renders the model, so a component that fails when it is evaluated is reported before the group is refused; the group is refused all the same. An entry with `forEach` is not queried, so the group is refused before the model is rendered. A group is checked on what the author wrote, so an input that only has a default does not count as set, and a `null` counts as not set. `HandlerSchemas().Exclusive` lists the groups. |
| `spec.components` | At least one entry. A model that expands to nothing is an error. |
| `spec.traitsTo` | Optional list of ids of `spec.components`: the entries that take the traits of the model's component. Exactly one of them is emitted in a build, and it receives every trait that is not object-wide (see "Traits on a model component"). Left out, or `null`, the model takes the object-wide traits only. An empty list, an id of no entry, an id listed twice and an entry with `forEach` are refused at load, naming the entry. A `kind: Trait` document has no such field. |
| `components[].id` | A CEL identifier, unique in the model. A later entry reads the outputs of this one as records. The component's own object is `components.<id>.name`, and every other output the component declares is a record under its key, `components.<id>.<key>.name`: for a `postgresql` entry, `components.<id>.cluster.name`, `components.<id>.app_secret.name` and `components.<id>.rw_service.name`. Only the name of a record can be read: `components.<id>`, a record without `.name`, and any other field fail when `Expand` runs, and the error names the site, the read and what the component declares. An entry reads only an earlier entry, and never one with `forEach`. An earlier entry with a `when` is read only where its `when` holds (see `components[].when`). A read of any other entry, or of the entry itself, fails when the model compiles, and the error names the site and the entry. A key the component does not declare fails when `Expand` runs, and the error names the site, the entry and the key. This is the rule of a model; a package orders by its reads (see "Reads and order in a package"). |
| `components[].type`, `traits[].type` | A full identity, `name@version`. A short name and a missing version are refused. |
| `components[].when` | Optional. Exactly one `${ }` hole that gives a bool. The component is emitted only when it is true. It does not see the loop variable. A later entry reads this one only where the `when` holds, and `Compile` checks it, so a model that registers is safe for every input set. It holds in the true branch of a conditional whose test holds every top-level `&&` term of the `when` (for `when: ${ inputs.db }`, a whole value is `${ inputs.db ? components.db.name : null }`, and text around a hole is `host-${ inputs.db ? components.db.name : 'none' }`, which gives `host-none` when the entry is skipped, because null in text is an error, see "Null" below; `inputs.db && inputs.x` also holds it); the right side of `&&` where the left side holds them, and of `||` where a `!x` on the left gives them (`!inputs.db || components.db.name == 'db'`); any site of an entry whose own `when` holds them (that `when` itself only through these operators); and the properties of a trait whose `when` holds them. Terms are compared as CEL parses them, ignoring parentheses and order: an entry whose own `when` holds a comprehension or a map literal is read by no other entry and no local (its own traits may read it), though such a term in a test or in a reader's `when` does not stop the other terms from guarding, and a conditional inside the body of a comprehension or a `cel.bind` grants nothing (its range and its initializer are outside that scope, so a conditional there grants as usual). Any other read is refused when the model compiles, and so is a read of an entry whose `when` can give null. A `when` can give null through an optional input read as it is, in a conditional or not, or a value that holds one. Write `inputs.x == true`. The check reads the text of the `when` and fails closed: a chain of `&&`, a comparison, `||`, `!`, `in`, a string test, a bool literal, a required or defaulted bool input, and a conditional or a value built only of those are known not to give null; anything else is refused as a read. A `when` that reads a name other than `inputs`, `self`, `locals` and `components`, and in a package `secrets`, (the type name `bool`, which a loop variable of that name hides) is no guard either, because the same text could mean another condition in the reader. A skipped entry has no outputs, so the branch that reads it is never evaluated, and a key the component does not declare fails only in a build that emits the component. |
| `components[].traits[].when` | Optional. The same form as `components[].when`: exactly one `${ }` hole that gives a bool, compiled with the same checks and with the same scope, so it does not see the loop variable and reads an earlier entry that has a `when` only where that entry's own `when` holds. The trait is emitted on the component only when it is true; a trait whose `when` is false is left out, its properties are not evaluated, and the component is emitted either way. A `null` is false. The error of a bad `when` names `spec.components[i].traits[j].when`. In an entry with `forEach` the `when` is evaluated once for each instance and gives the same answer each time. |
| `components[].forEach` | Optional `{as, in}`. `in` is exactly one `${ }` hole that gives a list. `as` is the loop variable, a CEL identifier. A filter per element goes in `in`. |
| `components[].name`, `properties`, `annotations` | Optional. Strings may hold `${ }` expressions. `name` is a string template. A single hole whose type can give no string, such as `${ 3 }`, and the literal null, as the whole value (`${ null }`) or in a text (`web-${ null }`), are refused when the model compiles. A single hole of type `dyn` or `null_type` that is not the literal null, such as `${ [inputs.tag, null][0] }`, is judged by its value when it is built. A hole inside a text follows **Text** below. |

A string that is exactly one `${ expr }` keeps the CEL type of the result. A string with `${ }`
inside is a string template. `$${` writes a literal `${`. So `$$${X}` writes `$${X}`, the
form that [Flux post-build variable
substitution](https://fluxcd.io/flux/components/kustomize/kustomizations/#post-build-variable-substitution)
turns into a literal `${X}` where it runs over the object. `locals[].expr`, `when` and
`forEach.in` take exactly one hole and no other text. `Load` stores all these strings as
written and compiles none of them.

Loading is always strict. An unknown field fails with its name and line. There is no `extends`
and no `patches`. A file with more than one YAML document is refused. YAML anchors, aliases to
an anchor defined earlier and merge keys (`<<` as a mapping key) are refused with their line,
because they hide duplicate keys. The same text `<<` as a value is the string `<<` and loads.
An alias whose anchor is not defined earlier in the document is refused by the
YAML parser, with its own error and no line. A file is read as every authored document is
(`oam.ReadAuthored`): an unquoted date or time, such as `2026-01-01`, is its text, as a value and
as a map key, and a map key that is a number or a boolean is its text as written. A map key with a
tag, such as `!!str` or `!!binary`, is refused with its line: a key is written as plain or quoted
text. Each entry of
`types` must be a known type name, so `types: [""]` is refused. A union needs at least two
different types, each a scalar type (`string`, `integer`, `number` or `boolean`) or `array`, at every
depth of a schema. An `array` member takes the `items` of the node that lists it. So
`types: [string, array]` with `items: {type: string}` is a name or a list of names (the `items` must be
one scalar type, so an object `items` there is refused), while `types: [string]`, `types: [string, string]` and `types: [string, object]` are refused. These
are the union rules of the shared validator in `pkg/oam`. A malformed exclusive group on any node of an
input schema is refused too, with the path of that node: a group of fewer than two keys, a key the
node does not declare, a key in two groups, a `Required` key, or groups on a node that is not an
object. These are the group rules of the same validator. A schema may set `atLeastOne` on an
object: groups `{keys: [a, b]}` of its `properties` of which a value sets at least one, an empty
array not counted (`oam.AtLeastOneGroup`); a malformed one is refused the same way. There is no
`spec.atLeastOne`: the engine enforces no "at least one" on the top level of an authored component,
which is why `spec.exclusive` refuses `required`. A schema may set `requiredWhen` on a
property of an object: `{key, equals}`, the property being required while the sibling `key` is set,
or set to `equals` (a string or a boolean). The loader refuses a malformed rule with the path of the
object: a key the object does not declare, the property itself, a `required` property, or an `equals`
of another type than the key's or outside its `enum`. It refuses a `requiredWhen` on a node that is
no property of an object (an input itself, an array's `items`, an `additionalPropertiesSchema`), which
has no sibling to name. A rule with `equals` reads the sibling's `default` while the sibling is not
written. The loader takes `enabledByDefault` on an input that is an object with declared fields, and
refuses it on anything else and at any depth below an input; see "Settings groups and features"
below (go-kure/launcher#2072). A node that sets both `default` and `required: true` is refused with its
path: a field with a default is never missing. For the same reason a `default` that leaves out a
`required` field of an object in it is refused. So is a default that has a key that is no string
in an object with declared fields or a value schema. The defaults of all inputs, expanded with the
defaults nested in them, hold at most 1,000,000 values together. The filling of the inputs of one
build or trait has the same limit, and past it the model is not expanded. It counts what it fills:
declared fields, items of a typed list and copies of a default. A free-form object or list that the
component wrote is passed as it is and counts as one.
A null entry in a list of strings or of objects with fixed fields is refused with its path,
because YAML would drop it. Examples are `types`, `locals`, `components`, `traits`, `exclusive` and the
`keys` of an exclusive group. A list of free-form items keeps its nulls. Examples are
any list inside a `default` or inside the `properties` of a component or a trait. An `enum` member
keeps a null only where a value keeps one too.
An optional text written as `""` is refused with its path, because it would read as left out: the
`name` and `when` of a component, and the `when` of a trait and of a carrier trait. Write a value
or leave the key out. A `when:` with no value, or `when: null`, is left out (go-kure/launcher#2131).
A number, boolean or date key is the text written, in every mapping, so `1` and `01` are two
keys, and so are `true` and `True`. `Load` refuses two keys that read as one text, such as `image`
and `"image"`, with the line of the second and, below the top
of the document, the path of the mapping. A null key is refused in the same way, in every mapping,
because go.yaml.in/yaml/v3 can drop it with its value: it is written `~`, `null`, `Null`, `NULL`, with the
`!!null` tag, or left empty, as in `{? : x}`. Quote it to keep it as text, or remove the entry
(go-kure/launcher#2131).

### Image inputs

`type: image` is an input type of a `Package` only (`pkg/kurel`, README "Image inputs"): `CheckInputs` takes
it and returns it as the free-form object its value is, its default as `ImageValue` gives it. A model or a
trait input of that type is refused.

### Class inputs

An input of `type: class` lets a user pick a class alias and hands it on
(go-kure/launcher#2074). Its value is the alias, checked where it is written, so a real class
name is refused, under `Transform` alone too. The inputs of a model and of a trait document
work alike, and a field of an object input or an element of a list may be one.

```yaml
inputs:
  storage:
    type: class
    of: [storage.k8s.io/v1/StorageClass]
components:
  - id: app
    # ...
    traits:
      - type: pvc.launcher.gokure.dev@v1
        properties:
          name: data
          size: 1Gi
          class: "${ inputs.storage }"
```

An input left unwritten that has no `default` stays unwritten, so the property takes the
profile's default class.

**Wiring.** Where a property of `type: class` (of a component, of a trait on it, or of a carrier
trait) is filled by exactly one read of an input, or of a field selected below an object input
(`${ inputs.storage.class }`), that input or field must be `type: class` with an `of` inside the
property's. Registration refuses anything else, naming the input and the property; a lazy model
is refused at its first compile. A field has the schema of its `properties` entry, or else the
object's `additionalPropertiesSchema`. An expression, a local, a loop variable, a read by key
(`inputs.storage['class']`) and a field with neither schema are not judged here: the build holds
their result to the property's aliases. A class input read into a plain string property is
accepted, and hands over the alias.

**A trait document** is handed the alias (`oam.ClassAliasReader`), where a trait lowering rule
is otherwise handed the class name: its inputs go to the traits it emits, on its parts or as
carrier traits, which resolve them.

## Checks

A check says what a schema cannot: a rule over more than one input, or over a computed value.

```yaml
spec:
  inputs:
    mode: {type: string, default: service, enum: [service, worker]}
    port: {type: integer}
  checks:
    - expr: ${ inputs.mode != 'service' || inputs.port != null }
      message: port is required in service mode
```

A check runs after the locals and before the first entry of `spec.components`. It reads the
inputs, `self` and the locals, and no component. A check that gives `true` passes. `false` or
`null` fails it, and so does an error of its expression, which follows the message.

All failing checks of one component are reported together, one line each:

```text
model webapp.example.test@v1.0.0: component "web": port is required in service mode (spec.checks[0])
```

A trait's lines begin with `trait <key>` and name the carrier. In a build a line names the component
the application wrote; for a model inside a model it adds the inner name where that differs, as in
`component "web" (part "web-db")`. A direct call of `Compiled.Expand` or `Compiled.ManifestInlines`
has no application, so its lines name the `self.name` of its scope. The transformer's own prefix
stays before the first line. The checks of a package (`(*Package).Expand`) name the package and no
component: `package shop.example.org: <message> (spec.checks[0])`.

A local that fails does not hide the checks: they run over the locals computed before it, a check
that then errors is left out, and the local's error follows the lines of the failed checks. A check
that hits a build limit stops the run: the failures found before it are reported, the failed local's
among them, and the limit's error is the last line. A local that hits a build limit ends the run
before any check.

A check is part of the expansion, so `Transform` runs it; `ValidateAuthoredProperties` does not.
The queries `Outputs` and `EndpointsNamed` render the model, so a failing check fails them, except
that `Outputs` of a model with `outputs: {}` renders nothing. `Compiled.ManifestInlines` runs none
of the model's own checks. Where a component it asks for outputs is a model that publishes outputs,
that model is rendered, so its checks run and can fail the call.

## Trait document

A trait is its own document kind, `kind: Trait` under `launcher.gokure.dev/v1alpha1`
(go-kure/launcher#1917, the first step of go-kure/launcher#102). It is written like a model and
loaded like one, and it describes what a component that carries the trait expands to. **A trait can
be registered and run through the Go API** (`Registry.RegisterTrait`, see "Trait lowering" below);
`Load` refuses a `kind: Trait` document, and a package build reads one from the package
(go-kure/launcher#1923). The `supports` list
is checked against the component that carries the trait when the trait is lowered (see "Trait lowering").

```yaml
apiVersion: launcher.gokure.dev/v1alpha1
kind: Trait
metadata:
  name: scrape.acme.example   # <name>.<domain>, as for a model
  version: v1
spec:
  supports: [webservice, role-deployment]   # required; ["*"] names every Component Kind
  inputs:
    path: {type: string, default: /metrics}
  components:
    - id: scrape
      type: servicemonitor.monitoring.coreos.com@v1
      properties:
        path: "${inputs.path}"
  carrierTraits:
    - id: team
      type: metadata.launcher.gokure.dev@v1
      properties:
        labels: {team: acme}
```

`metadata`, `spec.inputs`, `spec.exclusive`, `spec.locals`, `spec.checks` and `spec.components` take the
rules of the table above, including the refusal of `boundedBy` and `derived` on an input: neither a
model nor a trait document can state what bounds an input or whether launcher computes it, because
nothing holds such a statement (go-kure/launcher#1956). A trait has no `spec.traitsTo`, and it
differs from a model in three more fields:

| Field | Rule |
|---|---|
| `spec.carrierTraits` | Optional when `spec.components` has an entry, and a document needs at least one such entry or one carrier trait. Each entry asks for one trait on the component that carries the trait (the carrier), as an entry of `spec.components` asks for one component. It has `id`, `type` and optionally `when` and `properties`, and nothing else: `forEach`, `name`, `traits` and `annotations` are refused as unknown fields, so a carrier trait is not repeated. `type` is a full identity, and it is resolved as a Trait Kind only, so `configmap@v1` is the component in `spec.components` and the trait in `spec.carrierTraits`. The `id` is an identifier that no entry of `spec.components` and no other carrier trait has. Its `when` and `properties` take the expressions of an entry's, and read the same scope, including the outputs of the components a site may read. |
| `spec.supports` | Required: a document without it, with `null` or with an empty list is refused, naming `spec.supports`. Each entry is a Component Kind name with no version, as a Kind is written in `app.yaml` (`webservice`) or as a member Component Kind (`role-deployment`): lowercase letters, digits, hyphens and dots, and no entry twice. A trait that fits every component writes the one entry `"*"`, alone: `*` with any other entry is refused, naming the entry. No Component Kind can be written `*`, so it never names a real one. The loader checks the form of each name and looks none up: the rule matches the list to the carrier ("Trait lowering"). |
| `spec.outputs` | There is none. A trait publishes no record for another component to read, so a document that writes `outputs` is refused as an unknown field, naming it and its line. |

`model.LoadTrait` decodes strictly and checks as `model.Load` does: one document, no anchors,
aliases or merge keys, an unknown field refused with its name and line, a null entry in a typed
list refused with its path. Its checks run in this order: the metadata,
`spec.supports`, the inputs in alphabetical order of their names, the exclusive groups, the
locals and the checks, then that the document has an entry of `spec.components` or a carrier trait, then the
entries of `spec.components` and the carrier traits.

### Trait lowering

`Registry.RegisterTrait(t)` compiles the trait and registers it on the Transformer as a trait
lowering rule (`oam.TraitLoweringRule`, through `RegisterTraitLowering`, so a policy's forbid,
allow and require lists judge each trait the document writes, as they judge the trait of a model's
components). It then declares its Kind **identity-only**: a document writes the trait by its full identity,
`scrape.acme.example@v1`, and `@v1` equals `@v1.0.0` (the registry key `scrape.acme.example@v1.0.0`
is the same identity, spelled with its full version); the short name `scrape` and the name with no
version are refused with `oam.ErrTypeIdentityRequired` naming the identity. A registration is refused, with nothing left
registered, when the Kind is registered or declared already, when its name is the plain name of a
registered Trait Kind that no declared Kind claims, when the Kind of an entry of `spec.components` is not a declared Component Kind,
when a Trait Kind on a component or a carrier trait is not a declared Trait Kind (the error names
`spec.components[i].traits[j].type` or `spec.carrierTraits[i].type`), or when the models its components name
nest deeper than `model.MaxNestingDepth`.

Where a component carries the trait, the rule builds the document as a model rule builds one, with
the same limits of the build, the same component names (`<carrier>-<name>`, from the allocator of
the run) and the same reads of `components.<id>.name`:

- The properties of the trait are its inputs: an input the carrier does not set takes its default,
  and an explicit null reads as not set. A class input holds the alias as written, and the trait that
  takes it resolves it.
- `self.name` is the name of the carrier, `self.application` the name of its document, and
  `self.selector` the map of the two labels launcher selects the carrier's pods by,
  `<domain>/application` and `<domain>/component`, so `matchLabels: "${ self.selector }"` matches
  them. A model declares it too, for the component it lowers. `self.namespace` is the
  application's namespace in the build ([Lowering](#lowering)).
- Each entry of `spec.components` is a component the engine builds in the next round, and each carrier trait is a trait the
  engine applies to the carrier. The `metadata` trait as a carrier trait stamps the labels and
  annotations its author chose on the objects the carrier generates. Where the carrier is one of
  several members of one name (the `role-deployment` member of a `webservice`), the other members
  take it too, without `podMetadata` and `workload`. A carrier trait counts as one component
  against `model.MaxComponents`. When no component and no carrier trait is emitted, the render fails with
  `model.ErrInvalid`.
- A trait on an added component is sealed at trait position, as the engine seals the output of any trait rule.
  Its class properties are resolved from the profile's `spec.classes`, as for any trait.
- The carrier is the component as the engine holds it in the round that lowers the trait. Where a
  component rule forwarded the trait to one of its members (a `webservice` sends a trait of a
  custom type to its `role-deployment` member), the carrier is that member, which keeps the
  component's name.
- A trait written on a component of a model type is forwarded to the components the model emits (see "Traits on a
  model component"), so the carrier is the component it lands on.
- The rule checks `spec.supports` against the carrier before it builds anything. The list names the
  carrier when one entry equals the Component Kind the author wrote in `app.yaml` (`webservice`) or the member Kind
  the trait lands on (`role-deployment`), or when the list is `["*"]`. The Component Kind of a model, which carries a
  version (`redis.acme.example@v1.0.0`), is named by its qualified name or its short name
  (`redis.acme.example`, `redis`), never by its version. Otherwise the trait is refused when it is lowered, not
  when the document is parsed or validated, with an error that names the carrier, its Kinds and the list:
  `component "web" of Component Kind "webservice" (member "role-deployment") does not support this trait; supported
  Component Kinds: service`. The restriction is the trait's own, held in its rule, and not in the package map of the
  built-in traits.

`kurel build` loads a trait document from a package, and the shipped route takes one
(go-kure/launcher#1923); no trait ships in the binary yet.

### Published bounds

A trait document cannot state `boundedBy` on an input, because a bound is published where a test holds
it. `Registry.RegisterTrait` derives one case instead, and the schema the trait publishes
(`TraitRule.PropertySchema`, and so `Transformer.HandlerSchemas`) carries it: an input that is the
**whole value of one property of one entry of `spec.components`** takes the `boundedBy` classes that the entry's type declares
for that property. Any other use of an input publishes none, which `oam.PropertySchema.BoundedBy`
allows: a property that declares none is not shown to be unbounded. The loaded `Trait` is not changed.
The limits themselves stay enforced when the build lowers the component, whatever the schema publishes.

An input takes the classes when all of these hold:

| Condition | Case that publishes none |
|---|---|
| The input is read once in the whole document: in every property, `when`, `forEach.in`, `name`, annotation, local, carrier trait and trait on a component | A second read anywhere, a read inside a comprehension included; an input read through a local (`locals.x`) |
| The read is the whole value of a string of the entry's `properties`: one hole that is exactly `inputs.x`, so `${ inputs.x }` and `${ ( inputs.x ) }` count | Text around the hole (`${ inputs.x }Gi`), an expression (`${ inputs.x + "Gi" }`) |
| Between the entry and the string lie map keys only | A list element, at any depth |
| Each key is a property the entry's type declares, the first at the top level and each next below the one before it | A key an open object takes without declaring it, a property the type does not declare, a type that declares no bounds, an entry whose type is a model |

Two more limits. Only a property of an entry of `spec.components` counts: an input written into a property of a carrier trait or
of a trait on a component publishes none, though built-in traits declare bounds (`scaler`, `pvc`, `volsync`).
And only the classes of the property's own schema node go on the input: the properties of an object
input publish none, even where the keys of the entry's schema carry their own.

`TestBoundedBy_TraitDerived` (`pkg/oam/builtin/registry`) holds every derived class: for each component
row of `TestBoundedBy_Rows` whose path no list lies on, a trait whose input is the whole value at that path
publishes the classes, a carrier that gives the input the row's changed value is refused with the row's class,
and the refusal is gone once the row's one policy setting is relaxed. `TestBoundedBy_TraitDerivedComplete`
holds that every such declared class has a row, and `TestBoundedBy_TraitUses` the uses above that publish
none.

## CEL environment

The `apiVersion` of a document fixes the environment, so no document names it: a model means the
same later. The environment is the CEL standard library, the optional values and seven extension
libraries. Each has a pinned version, because cel-go defaults every library to its newest version
and a model would then change meaning on an upgrade. The versions are `ext.Strings` 5,
`ext.Lists` 3, `ext.Bindings` 1, `ext.Encoders` 2, `ext.Math` 3, `ext.Regex` 0, `ext.Network` 1 and
`cel.OptionalTypes` 0. A golden file lists every function and overload of the environment. A test
fails when the list changes. No other library is available, so `sets` is refused.

**Added functions.**

| Functions | What they give |
|---|---|
| `base64.encode`, `base64.decode`, `base64.encodeUrl`, `base64.decodeUrl` | Base64 text of bytes, and the bytes of a base64 text: `base64.encode(bytes(inputs.name))` |
| `math.greatest`, `math.least`, `math.abs`, `math.sign`, `math.sqrt`, `math.ceil`, `math.floor`, `math.round`, `math.trunc`, `math.isNaN`, `math.isInf`, `math.isFinite`, `math.bit*` | The math of cel-go |
| `sha256` | The SHA-256 of a string or of bytes, as 64 lower case hex characters |
| `quantity`, `isQuantity`, `sign`, `isGreaterThan`, `isLessThan`, `compareTo`, `asInteger`, `isInteger`, `asApproximateFloat`, `add`, `sub`, `string` | Kubernetes quantities such as `80Gi` and `200m`, see below |
| `isIP`, `ip`, `ip.isCanonical`, `family`, `isUnspecified`, `isLoopback`, `isLinkLocalMulticast`, `isLinkLocalUnicast`, `isGlobalUnicast`, `isCIDR`, `cidr`, `containsIP`, `containsCIDR`, `masked`, `prefixLength`, `isMask`, `string` | IP addresses and CIDRs, see below |
| `regex.extract`, `regex.extractAll`, `regex.replace` | A part, all parts, or a replacement by an RE2 pattern. `regex.extract` gives an optional value |
| `json.encode`, `yaml.encode` | The text of a value, with map keys in byte order at every depth |
| `json.parse`, `yaml.parse` | The value of a text, as an optional value: none when the text does not parse. A second argument, `list` or `map`, gives none for a text of another kind |

`json.encode` and `yaml.encode` are written by launcher, because cel-go writes map entries in Go
map order. A map key must be a string. A timestamp, a duration and a type are refused: write
`string(value)`. An optional value is refused: take its value with `.orValue(x)` or `.value()`.
`NaN` and an infinity are refused. A bytes value is base64 text. `json.encode` writes `<`, `>` and `&`
as they are. `yaml.encode` indents by two spaces and ends with a newline.

**Times.** A package builds the same on every machine, so nothing is read from the machine's time
zones. `timestamp` of a text gives a time whose zone is the offset written in the text, so
`string()` of it, and of a sum or difference with a duration, keeps that offset. The same holds for a
`time.Time` that a Go program puts in a property or a default; a document gives a date or a time as
its text. (cel-go alone gives the
machine's zone where the offset is that zone's, and the sum then follows its summer time.) A time
function with a zone takes `'UTC'`, the empty text or an offset such as `'+01:00'`. A zone name
such as `'Europe/Brussels'` or `'Local'` is refused when the call runs, because cel-go would read its
rules from the machine's files.

**Quantities.** The functions are those of the Kubernetes CEL library, ported, with `string` added:
`string(quantity('80Gi').add(quantity('80Gi')))` gives `160Gi`, the text form of
`resource.Quantity`. `add` and `sub` take a quantity or an int. A quantity is read as a quantity
property is: one outside the signed 64-bit range is refused, also as the result of `add` or `sub`,
and a text of more than 100 characters is refused before it is parsed. A result is held to what
`quantity` reads back, so `-4Ei` plus `-4Ei`, whose text `-8Ei` it refuses, is refused. `format`
prints no quantity. `isQuantity` is true exactly
when `quantity` reads the text. A quantity lives inside one expression: a hole and a local hold no
quantity, at any depth, so end it with `string(value)`. `isInteger` and `asInteger` follow the
Kubernetes library, where the answer depends on how the quantity is held: both say no for `1000m`,
`1.0` and a number written with 19 digits, leading zeros not counted. `asApproximateFloat` of a
zero is `0`, also where the Kubernetes library gives `NaN` (`quantity('0e999')`).

**Addresses.** The functions are those of cel-go's network library, which has the names and the
meaning of the Kubernetes CEL library, and adds `isMask`. A test compares the two. An IPv4-mapped
IPv6 address, an address with a zone and an IPv4 number with a leading zero are refused. A CIDR may
have bits set beyond its prefix: `masked` clears them. A text written in `ip(...)` or `cidr(...)`
that does not parse is refused when the model compiles, in cel-go's words, which quote it: it is the
author's own text. Any other text that does not parse, computed or given to another function, fails
when the expression runs, and the failure quotes no value; `isIP` and `isCIDR` give `false`.
A text given to `containsIP` or `containsCIDR` is priced by its length, also where the type of the
argument is not known. As a quantity, an address and a CIDR live inside one expression, so end them
with `string(value)`, and `format` prints neither. The library's type names `net.IP` and `net.CIDR`
are not identifiers here, so that a `forEach` variable named `net` reads its fields `IP` and
`CIDR`. A `netip` value that a Go caller gives to `Eval` is refused: an address arrives as text.

**Parsed values.**

- `json.parse` gives an int for a number without a point or an exponent and a double for any other.
  `yaml.parse` gives an int for every whole number, also for `1.0`. A whole number above the int
  range (9223372036854775807) is a double from both, so its last digits are lost with no error: write
  such a number as a string in the text. A number with a point is read as a double first, so
  `yaml.parse` rounds `9007199254740993.0` to 9007199254740992.
- `yaml.parse` reads a number as YAML does: `010` is 8, `0x1A` is 26 and `1_000` is 1000. Quote a
  text such as a postal code to keep it.
- `json.parse` reads a `\u` escape of half a surrogate pair as U+FFFD.
- `json.parse` refuses a number written with more than 100 characters: its text is converted again
  at every read, which the price of the parse does not cover.
- `yaml.parse` reads a date, and a map key that is a number or a boolean, as a document does: each
  is its text, so `d: 2026-01-01` gives `2026-01-01` and `010: x` has the key `010`. For such a text
  cel-go reads a copy written again, with block collections indented by two spaces. The copy is held
  to 1,000,000 bytes, and reading it is paid from the steps of the evaluation too.
- `yaml.parse` gives none for a text with a second document (`---`), so `.orValue({})` hides it.
- `json.parse` gives none for a text that is no JSON. It refuses an object with two members of one
  name. `yaml.parse` refuses an alias, a merge key (`<<`), a map key that is null or has an anchor
  or a tag, a map with two keys that have the same text, such as `1` and `"1"`, `.inf` and `.nan`, and a `!!binary`
  value that is not UTF-8 text. It gives that error wherever the refused part stands, in a later document and inside a key
  that is a map or a list too. An alias whose anchor does not exist is a text that does not parse,
  so it gives none.
- The second argument of `json.parse` and `yaml.parse` is `list` or `map`, written as such: the
  compile refuses another type. For another type, convert the value: `int(json.parse(x).value())`.
  A text of another kind gives none, a null included: cel-go would give an empty list or map. Below
  the top a null stays a null. `yaml.parse` gives none for a text with no document (empty, blank or
  comments only), with a type and without one.

**Optional values.** A document holds no optional value, so a hole that gives one, at any depth, is
refused: end it with `.orValue(x)`. Where the type of the hole shows the optional value, `Compile`
refuses it, and in a list or a map of mixed types the build does.

The exception is a property. A string below the `properties` of an entry, a trait or a carrier
trait that is exactly one hole may give an optional value: `none` gives null, as an input that
nobody wrote does, and a value is itself, so the property is checked, withheld and held to the size
of a result as without the optional. One thing differs: a `files` or `filesBase64` read alone is
not copied as a result, and inside `optional.of` it is, so its text is held to the 1,000,000 bytes
of a result. The
type of the hole is then the type of what it holds, and where CEL types it as `dyn`, the value
decides. An optional value inside a list or a map is still refused, and so is one in every other
site. `none` as an item of a list is a null item, which the property check refuses in a list that a
schema declares, and under a key that a schema leaves free the null stays. `Compile` also refuses a conditional, at any depth of any hole, with a
branch of type null and one of an optional type: CEL types `c ? null : optional.of(x)` as null,
which only a build with the input set would meet. Where CEL refuses a null branch beside a
value in a property, the message adds how to leave the property out.

Each `.or` and `.orValue` pays
one step of the budget. The optional syntax (`.?key`, `[?key]`, `[?x]`, `{?k: v}`) is
refused, and so is `.field` or `[k]` on an optional value: take the value with `.orValue(x)` or
`.value()` first. Each would give a default for a misspelled key, and the first would give null for
a field that nobody wrote. Where the compiler knows a value only as `dyn`, such as an optional value
in a list of mixed types, it cannot refuse the selection.

The golden file pins what the environment holds. Some names in it start with `@`:
`cel.@block`, `@in`, `@not_strictly_false` and `@sortByAssociatedKeys`. CEL source cannot spell
an identifier with `@`, so a model cannot call them. Macros reach them. The function
`__not_strictly_false__` is declared but disabled. So are `_in_` and `in`, the legacy names of
the `in` operator. The type checker refuses a call of a disabled function in source, and only the
runtime binding of a macro or an operator uses it. The `in` operator itself works through `@in`,
so `x in list` and `k in map` compile. The golden file marks each disabled function
`[disabled]`, so a change of that state fails the test.

A variable has a type from the input schema. `inputs.<name>` has the type of its schema. An
`object` input is `map(string, dyn)` and a `types` union is `dyn`. A list inside an object
input is therefore `dyn`. `self.name`, `self.application` and `self.namespace` are strings, and `self.selector` is a map of strings. `locals.<name>` has
the type of its expression. A local of a model reads inputs and earlier locals only.

A comment in a hole runs from `//` to the end of the line, as in CEL. A `}` or a quote inside a
comment does not close the hole and does not open a string. A comment with no newline after it
runs to the end of the text, so the hole is not closed.

The same text is not a comment inside a string, a bytes literal or an escaped identifier. These
forms may hold `//`: single, double and triple quoted strings, the raw form of each (`r'...'`),
the bytes form of each (`b'...'`, `br'...'`) and an identifier in backticks, such as
`` {'a//b': 1}.`a//b` ``. An escaped identifier ends at the next backtick. It holds no quote, brace or
new line, so one that is not closed before the end of the line or text leaves the hole not closed.

**The three states of a field.** A field has a `default`, or `required: true`, or neither; with
neither it is null when the component does not write it. An explicit null reads as not written. This
holds at every depth: every declared field of an object is there as its written value, its default
or null, and so are the fields of the values of an `additionalPropertiesSchema` and of the items of
a list. A default that is itself an object or a list is filled the same way. So an expression reads
`inputs.obj.key` and tests it with `inputs.obj.key == null`; `'key' in inputs.obj` is always true
for a declared key, and still tests a key that an open object does not declare. `has(inputs.x)` is
refused, because an input is a variable and not a map field. A null in an operator or a method
call, such as `inputs.x + 'a'`, compiles and fails at run time.

An object below an input that nobody wrote and that has no default is null as a whole:
`inputs.obj.sub.key` fails on it, so test `inputs.obj.sub != null` first. Writing it, as `sub: {}`
does, fills its fields. A nested field is `dyn`, so a `when` cannot be the bare field: write
`${ inputs.obj.flag == true }`.

**Settings groups and features.** An input that is an object with declared fields is a settings
group, and it is there in every expression: a group nobody wrote reads its defaults. A group with a
`required` field must be written, unless it is a feature that is off by default. A group that
declares `enabledByDefault` is a feature, switched by the boolean field `enabled` that the loader
adds; a group may not declare that field itself. A feature that is off by default and written says
`enabled: true` or `enabled: false`, an empty group included, and the document check and the build
refuse it otherwise. Both also refuse a feature written as no object, and an `enabled` that is no
boolean. A `required` field of a feature is required only while it is on. A feature may
not be declared `required` or with a `default`, and a group that must always be written may not be a
key of `spec.exclusive`.

An expression reads the switch as `inputs.<group>.enabled`, which is never null. A field that is
required only while the feature is on, and a whole group that holds one, is read only where the
switch is known to be true: below a `when` of the component or trait that holds
`inputs.<group>.enabled` as a term of `&&`, in the true branch of `inputs.<group>.enabled ? a : b`,
right of `!inputs.<group>.enabled ||` and right of `inputs.<group>.enabled &&`. A comparison of the
switch with `true`, a local that holds it and a test inside a comprehension grant nothing.
`inputs.<group> == null`, `!= null` and `'field' in inputs.<group>` with a declared field are refused
when the model is registered, since their answer never changes.

A field that is null only because the input did not write it is not written into a property. A
model can pass an input object on whole (`resources: ${ inputs.resources }`), and the component
gets what was written and what has a default, with no new `key: null`, which an open object such as
a chart's values would read as a value. A null under a key that the object does not declare stays.
Under an `additionalPropertiesSchema` it reads as not written and the key is not there, as after the
validation of a build. `json.encode` and `yaml.encode` leave out the same keys. A comparison,
`size()`, `in`, a macro over an input and `format` see them, so `inputs.obj == {'a': 'z'}` is false
where `obj` declares a second field that nobody wrote, and `'%s'.format([inputs.obj])` prints that
field as `null`.

The groups of an object (`exclusive`, `atLeastOne`, `requiredWhen`, `required`) judge what the
component wrote, before anything is filled. A filled default does travel with an object passed on,
and the component that receives it reads it as written. A default whose type does not match its
field is not checked when the model loads. A class default is the exception: a value of a
`type: class` field in a default must be one of the aliases of its kinds.

A local that is exactly one reference to an input or to an earlier local has the declared type
of that reference. If the input is optional, the local is also nullable, so `locals.x == null`
compiles. Any other expression has the type that the checker reports. The checker drops the
nullable wrapper of a list or map result, so `inputs.tags + []` is not nullable. It keeps the
wrapper of a scalar result, so `cel.bind(x, inputs.nick, x)` with an optional string `nick` is
still nullable. A name `locals` bound by a `cel.bind` or a comprehension hides the model's locals
inside its scope, as in CEL.

Four rules keep an expression deterministic and bounded:

- A comprehension (`map`, `filter`, `exists`, `all` and the like) ranges over a list only. A map
  has no fixed key order. A `dyn` value has no known element type.
- The function `dyn()` is refused, because it hides a type from the rule above.
- An expression has at most 4096 code points, a parser recursion depth of 64 and 10000 nodes.
  The node limit is a defensive bound. No input was found that reaches it under the size limit,
  and that is not proven.
- A bind nests at most 8 deep. The limit counts every macro that expands to a bind, not only the
  `cel.bind` calls you write. In this environment these are `cel.bind`, `sortBy` and `optMap`. Chained `sortBy` calls
  nest, because the target of each call is the initializer of the bind before it. So
  `[1].sortBy(x, x)` repeated 9 times is refused, and so are 4 `cel.bind` calls around 5 `sortBy`
  calls. The `optFlatMap` macro expands to a bind too, and the environment does not load it.

The four numbers are start values. Raising a limit later breaks no model. Lowering one can.

## Evaluation

`model.Compile(m)` compiles every expression site of a loaded model. `Compiled.Eval(path, scope)`
runs one site and returns the Go value, the actual cost and an error. A site is named by its
path: `spec.locals[0].expr`, `spec.checks[0].expr`, `spec.components[0].when`, `spec.components[0].forEach.in`,
`spec.components[0].name`, `spec.components[0].properties.a.b`, `spec.components[0].properties.list[1]`,
`spec.components[0].traits[0].properties.a` and `spec.components[0].annotations.k`. Every string in
`properties`, in `traits[].properties` and in `annotations` is a site, with or without a hole. An
unknown path is an error.

Two sites never share a path. A key that holds a dot or a bracket can write the path of another
property, such as `a.b` beside `a: {b: ...}`, or `a[0]` beside a list `a`. The model is refused
when it compiles, and the error names the path. A free-form map whose keys are not all strings,
which YAML gives for a key such as `1` or `true`, is read like any other map. The text of the key is
the path segment, so the key `1` gives `.1`. The integer key `1` and the string key `"1"` give one
path, so a map that holds both is refused.

A read of `inputs.<name>` where `<name>` is no input is refused as that, and the refusal lists the inputs
by name, the first eight where there are more.

`Compile` returns the first failure, which wraps `ErrInvalid` and names the site. A failure at a site is a
`*model.FieldError`, whose `Path` is the site. A failure to evaluate a site of a compiled `Package` is one
too. A failure that the expansion meets inside a component model has the path of the package's entry, never a
path of the model. A check of the package that fails to evaluate gives a `*model.FieldError` with the path of its `expr`, or,
in a report of several checks, with an empty `Path`; a report of checks that only do not hold is none. The
order is the
locals, the checks, then for each entry of `spec.components`: `when`, `forEach.in`, `name`, the properties (keys sorted at every
level), for each trait its `when` and then its properties, and the annotations. The scope of a site is the inputs, `self`, the
earlier locals, the earlier entries that have no `forEach` (`components.<id>`; one with a `when` only where its `when` holds) and, for `name`, the properties, the traits and the annotations of a `forEach`
entry, the loop variable. `when` (of an entry and of a trait) and `forEach.in` do not see the loop variable. The loop variable
has the element type of `forEach.in`.

**Components.** `Compiled.Expand(tr, scope, naming, componentName)` evaluates the locals, the checks, then each entry of
`spec.components` in document order. An entry whose `when` is false emits nothing, and a trait whose `when` is false is not put on its component. An entry with `forEach` emits one component for
each element. An entry without a `name` takes its id. After it builds an entry that has no
`forEach`, `Expand` asks the Transformer for the outputs of that component
(`ComponentOutputsNamed`, with `naming` as the Naming hook) and stores each as a record under the
entry's id: the component's own object (key `object`) is `name`, and every other output is a record
`{name}` under its key. An entry that its `when` skips gets no query and no record. A later entry reads `components.<id>.name` or `components.<id>.<key>.name`, so the name
follows an authored object name and the Naming hook, as the name of the built object does. The Go
API keeps the whole answer (`oam.Output`: key, kind, name). `tr` must declare the type
identities of the components (`registry.DeclareTypes`): a type that does not resolve declares no output,
so a read of it fails as an undeclared key. `Eval` takes the same records in `Scope.Components`, and it
refuses a key that is not there with the same error. `Expand` reads the inputs and `self` from the
scope and sets the other fields itself. `componentName` turns the name of an entry into the name of
its component. The lowering rule passes the name allocator here. A nil `componentName` keeps the
name. More than 50 components and carrier traits together in one call fail with `model.ErrLimit`. The
count comes after `when` and `forEach`. `Expand` resolves no class and runs no transform.

**Reads and order in a package.** A model computes its locals and builds its entries in document order, and a
site reads only what is earlier. A package (`CompilePackage`) orders them by their reads:

- Each local and entry comes after what it reads; where no read decides, in document order, the locals
  first. So a local may read a later local and `components.<id>`, and an entry a later entry.
- A local passes its order to each entry that reads it, wherever the entry reads it, its traits included.
- A read cycle is refused when compiled, naming each read and its site, also one through an entry that a
  build would skip: the order follows the text, not the values.
- An entry with `forEach` is not read. A check reads no component, directly or through a local.
- In its traits, and only there, an entry without `forEach` reads its own outputs, and the read adds no
  order. Its component is asked for its outputs before its traits are built and again with them, and a
  build where the traits change them (a name or a kind, one output more or less) is refused.
- An entry with a `when` is read only where that `when` holds, in a local as in an entry, and
  `CompilePackage` checks it. It holds in the true branch of a conditional whose test holds every
  top-level `&&` term of the `when`; on the right of `&&` where the left side holds them, and of `||` where
  a `!x` on the left gives them; in any site of an entry whose own `when` holds them (that `when` itself
  only through these operators); and in the properties of a trait whose `when` holds them. Terms are
  compared as CEL parses them, ignoring parentheses and order: an entry whose own `when` holds a
  comprehension or a map literal is read by no other entry and no local (its own traits may read it), though such a term in a test or in a reader's `when` does
  not stop the other terms from guarding; and a test inside the body of a comprehension or a `cel.bind`
  grants nothing. A guarding `when` may read
  `inputs`, `self`, `locals`, `components`, in a package `secrets`, and ask the platform, so
  `${ platform.hasAPI('postgresql.cnpg.io') }` guards; one that reads any other name is no guard. A read of
  an entry whose `when` can give null is refused, except by that entry's own traits, which are not built
  where it is skipped. Known not to give null are a comparison, `&&`, `||`, `!`, `in`, a string test,
  `platform.hasAPI`, `platform.hasClass`, a bool literal, a required or defaulted bool input, and a
  conditional or a local built only of those, so write `inputs.x == true` for an optional bool.

`(*Package).Order()` gives the reads between entries, as `ComponentOrder{Component, After, Path}`, and
`(*Package).Expand` gives the components in the order it built them.

**Manifest inlines.** `Compiled.ManifestInlines(tr, scope, naming, componentName, timeout)` evaluates the
`inline` property of every `manifests` component and returns the text for each, as `ManifestInline`
(`ComponentID`, `Index`, `Inline`), in the order of `spec.components` and then element order. It evaluates without emitting,
and it judges nothing: what to make of the text is the caller's. It runs the expansion of `Expand`
with the `when` of every entry treated as true, so an entry whose `when` is false is evaluated and
returned, and a later entry that reads it finds it bound. It runs under the limits of one build,
from a budget of its own: 500 components and carrier traits, 10,000,000 cost units, 1 MiB of properties and a deadline of
`timeout` (`BuildTimeout`, one second, where `timeout` is zero; a negative one is refused). Those
limits stop it whatever `scope.Ctx` holds, and `scope.Ctx`, where set, stops it too. An entry with no
`inline` (one that sets a `url`) gives no entry, and an `inline` that is not a string is refused. A
failure returns no output. `naming` is the Naming hook of the build, and the outputs of a component are
asked as an emit asks them, about a member the model emits, so a read of `components.<id>.name` holds
the name an emit gives. The `scope` of a model comes from
`model.ModelScope(m, properties, component, application)`, which fills the inputs as the lowering does.
Its `self.selector` is the one of `component`; for a model that another model emits, set
`scope.Self.Selector` to the labels of the component the document names. Its `self.namespace` has
no value until the caller sets `scope.Self.Namespace`. A `Scope` built by hand is not
filled, so a read of a declared field that the component did not write
fails there although the build works. It applies no image policy: an image reference is held to no level, so a
component that an emit under a stricter level would refuse does not stop the call. Three limits, each
fail-closed:

- A `when` that guards its own expressions (`when: inputs.db != null` over `${ inputs.db.name }`)
  makes the whole call fail when `db` is null, because the expression runs unguarded. What that
  means is the caller's to decide. An entry behind `inputs.<group>.enabled` is evaluated too where
  the feature is off: it reads what was written, and for a field nobody wrote, or one written
  `null`, its default, or `null` without one. The switch reads the feature's own default where
  nobody wrote it.
- The limits count the entries whose `when` is false, so a model that emits within them can be
  refused here.
- `Index` is the element of `forEach` and reads 0 for an entry with no `forEach`.

**Manifest inlines of a trait.** A `kind: Trait` document is read the same way, with the same call
and so the same reading, limits and fail-closed rules: `model.CompileTrait(t)` compiles the trait
as a `Registry` does, `model.TraitScope(t, properties, carrier, application)` builds the scope a
lowering builds for the trait written with `properties` on the component named `carrier`, and
`ManifestInlines` takes both. To match an emit, `componentName` gives an entry the name that
`oam.GeneratedName(carrier, name)` gives, which is the name the name allocator gives it
(`<carrier>-<name>`, shortened by the one rule for generated names where it is too long).
The scope holds every input as `properties` writes it, filled with the defaults at every depth
(an explicit null reads as absent and never overwrites a default), and `self` names the carrier, the application
and `selector`; `scope.Ctx` is nil and `scope.Self.Namespace` empty until the caller sets them. `TraitScope` validates nothing: not
the properties against the inputs, not the `exclusive` groups, and not whether the trait supports
the carrier's type. It resolves no class: a class input holds the alias as `properties` writes it.

## Lowering

`model.NewRegistry(tr)` returns a registry for one Transformer. `Register(m)` compiles the model and
refuses it in these cases.

- The type of the model is already declared, or the Transformer refuses to declare it. The error
  names the model.
- The name of the model or its short name (the first label of its name) is a plain type name that a
  handler or a lowering rule is registered under, and no declared type claims that name. An identity resolves
  before a plain name, so the model would be built in that type's place. The error names the model
  and the plain name. A short name that a declared type claims is not refused: the reference
  resolves, or is reported ambiguous. The other order is refused too: `Transformer.RegisterComponent`,
  `RegisterAuthoredComponent` and `RegisterComponentLowering` panic on a plain name that a declared
  type already claims as its short name, and `definition.Register` returns an error.
- The model has no `spec.outputs` (left out, or `null`). The error names the model. `outputs: {}`
  registers a model that publishes nothing.
- The Component Kind of a component or the Trait Kind of a trait is not declared on the Transformer. The error names the path of the
  component or the trait. A model can name only a model registered before it, so no cycle exists.
- The models nest more than 4 deep. A model with no entry of a model type has depth 1. The depth is read from
  the rules the Transformer holds, so it counts a model that another registry registered. The error
  names the model.

Then `Register` registers the rule and declares the type of the model. The Transformer checks the
declaration first (`Transformer.CheckComponentTypes`), so a refused model leaves nothing registered.

The rule states its contract (`oam.ContractDescriber`, go-kure/launcher#1871): level
`composite`, because a model composes other types and may add values of its own, and the
identity of its metadata as family and version, the version in the canonical form of its key
(`webapp.acme.example`, `v1.0.0`). `Transformer.TypeCatalog` lists the model at that level and
`Transformer.HandlerContracts` returns the contract. The rule's identity in `Origin.Rule` and in a
lowering error stays `component/<key>`: the key already ends in the version, so it takes no second
suffix.

A component of the model type lowers into the components of its `spec.components`.

- A field that the component does not set, or sets to an explicit null, takes its default, or is
  null without one, at every depth. `self.name` is the component name and
  `self.application` is the name of its document.
- `self.namespace` is the application's namespace in the build: `TransformContext.Namespace`,
  else the document's `metadata.namespace`, else `default`. It is the same at every depth, for a
  model a model emits and for a trait on an emitted component, and a lowering rule reads it as
  `LoweringContext.Namespace`. It is not `TransformContext.FluxNamespace`, where the build places
  the Flux objects of its Flux component types when that is set. Outside a build no default is put
  in. A query (`ComponentOutputs`,
  `ComponentEndpoints` and their `Named` forms) answers for the namespace `Component.WithNamespace`
  gave the component, and a caller of `Expand` or `ManifestInlines` sets `scope.Self.Namespace`.
  Without one, reading it is a CEL error, which the expression treats as any other.
- An emitted component is named `<component>-<name>`, where `<name>` is the `name` of its entry, or
  the `id` where the entry sets none. The name allocator of the run gives it, so two that want one
  name fail the build, and the error names the name.
- The model publishes its `spec.outputs` (`oam.OutputProvider`): the rule renders the model once
  on the allocator of the query and answers each output as the record of one of the components it emits, forwarded
  under the key of the output (`oam.OutputDecl.ForwardOf`, `ForwardKey`). A consumer reads
  `components.<id>.<key>.name` of an entry whose type is a model as it reads one of a built-in type. The build then holds
  each against the component the model emitted, asked as a consumer asks it, and refuses a build in
  which the two differ, naming the model component, the output and the entry. A model with
  `outputs: {}` renders nothing for the query.
- The model forwards the endpoints of the components it emits (`oam.NamedEndpointProvider`), so a connection can
  name a model component as its target and a consumer builds its connection graph from the
  model as from a typed component. The rule renders the model once on the allocator of the query
  and asks the Transformer for the endpoints of each component the render emitted
  (`Transformer.ComponentEndpointsWithin`), as it asks for their outputs: each is asked as a
  consumer would ask that component, under the name the build gives it and under the
  Naming hook of the run. The endpoints come in the order the components are emitted, one that declares none adds none,
  and a model whose components declare none declares none, so a connection to it is refused as before.
  Two components that declare an endpoint of one name fail the query, and the error names the model
  component, both entries and the endpoint name. The pods of every emitted component carry the label of the
  authored component, so a platform keys the egress and endpoint-ingress peers of a model
  application by the component it wrote (`TransformContext.EgressPeers`, `IngressPeers`): the
  NetworkPolicy synthesis reads the peers of the authored component when the emitted component's own name has
  none. Every emitted component gets its own egress policy, which selects its own pods. Endpoint ingress is read
  for the model component as a whole: where any emitted component has peers under its own name only those components
  get policies and the authored component's list is ignored, and where none has, the authored list
  is served by the first component by name. A peers key that is the emitted name of a component of one authored component
  and the authored name of another component refuses the build.
- `components.<id>.name` and `components.<id>.<key>.name` read the name that the build gives, under the Naming hook of the run where one
  is set (`LoweringContext.NamingHook`). The hook sees the name of the document as it stands in that
  round. The lowering rule emits a component of a kind type (a Secret or a ConfigMap), and the build names its object
  after the component and never asks the hook for it. So the rule's read does not ask the hook for the
  role `object` either. A component whose type is itself a lowering rule (a model, for one) keeps the whole
  hook, because the build gives it to that rule. A direct `Expand` keeps the hook, because a later
  `Transform` asks it.
- The rule tells the `TransformContext.EmitHook` of the run about each component it emits, with the
  model, the id of the entry, the type as written, the name, the properties and the traits of the component.
  Each trait has its type as written and its evaluated properties, in the order of the entry, and a
  trait whose `when` is false is not reported. The traits are told as the model emitted them, before
  class resolution and trait lowering; a trait forwarded from the model's component is not among them, because it
  is on the component the consumer authored. Every map, slice and array in the properties and the traits is copied. A
  pointer or a struct in them is not followed: what it refers to is shared, so a hook must not change
  that. The rule tells the hook
  after the whole render succeeded, so a render that fails reports nothing. A direct `Expand` calls no hook:
  its components are not emitted by a build. A hook error fails the build and names the model and the
  entry.
- A trait on the model's component is forwarded to the emitted components, as "Traits on a model component" says.
- The Component Kind of a component and the Trait Kind of a trait stay as the model wrote them. The engine resolves an identity to the
  registered name after each round, as it does for an authored component. A plain name that a handler
  or a rule is registered under stays as written. A model that emits no component is refused with
  `model.ErrInvalid`.

### Traits on a model component

A component of a model type takes traits, written in the document or by an outer model in the
`traits:` of an entry whose type is itself a model. The rule gives each to the emitted components, after
the traits the model wrote on them, in the order the component has them.

- **Object-wide traits** (`metadata`, `prune-protection`, `force-replace`; `oam.IsObjectWideTrait`)
  go to every component of any model, with or without `spec.traitsTo`.
- **Every other trait** goes to the one entry of `spec.traitsTo` that the build emits. That component takes
  it as a component of its own type would, so a trait that does not fit the type is refused there. A
  build that emits none or two of the listed entries is refused with `model.ErrInvalid`, naming the
  component, the model and the list, whether or not the component carries a trait. Two emitted
  targets that share a `name` are refused before that, by the name check any two components meet: the
  error names the model and the later entry (`spec.components entry "<id>"`) and says that the generated name
  `<component>-<name>` collides.
- **A model with no `traitsTo`** refuses every other trait with `model.ErrTraitsUnsupported`, naming
  the component, the model and the Trait Kind: no component is the one the trait belongs to, and dropping
  it would ignore what somebody wrote. It refuses a `metadata` trait that sets `podMetadata` or
  `workload` in the same way, because pod labels and annotations belong to the pods of one component; a
  null sets nothing. Where the model has a
  target, the target takes the `metadata` trait as written, and every other component takes it without
  `podMetadata` and `workload`: its objects carry the labels, its pods do not.
- **A target that is a model** forwards again by its own `traitsTo`. The limits on components and on
  nesting are unchanged.
- **A `networkpolicy` trait the model writes** on an entry means parts of the model: the policy
  selects that part, and `component` in a peer is looked up among the ids of `spec.components`
  only (go-kure/launcher#2209). A component of the application is not found there, so
  `"${ self.name }"` is refused unless an entry has that id. The same trait
  forwarded from outside means the whole component. A model with no `traitsTo` takes none from
  outside, so a component of the application is then let in with a `podSelector` only.
- **The records a model reads about its components** (`components.<id>`) are made before forwarding, so they do
  not see a trait of the model's component.
- **The build and the endpoints query enforce these rules.** An outputs query (`ComponentOutputs`)
  answers names and is no validation: it enforces the one-target rule only for a model that
  publishes outputs, and does not check a trait forwarded into a component whose type is a model.

**Where a forwarded trait meets one the model wrote**, both are on one component, and they are judged
as two traits on that component are. Two that claim one object name (`scaler`, `rbac`,
`certificate`), one variable set twice by `env` and two values for one label are refused. The
message does not say which of the two the model wrote. A `scaler` trait on a target that writes
`replicas` is refused, as on a plain component: the autoscaler owns the count.

One case changes what takes effect with no message. An `env-from` trait (or `external-secret` with
`envFrom`) is appended after the model's `envFrom`, and at run time the later source wins a
duplicate key. An `env` trait wins over a key the model imported. This is Kubernetes behaviour, as
on a plain component.

A table in the model that routes each kind of trait to a component of its own, and routing by the role of
a component, are possible future extensions. Neither is built.

The rule enforces the limits of a render and of a build, and `Register` enforces the nesting depth. One
render gives at most 50 components and carrier traits together, and the models nest at most 4 deep.

**Limits of a whole build.** A build is one `Transform`. Every model render in it spends from one budget
that the run keeps, so two builds on one rule never share it. A limit that is broken fails the build with
`model.ErrLimit` and names the limit.

| Limit | Value | What counts | Where it is checked |
|---|---|---|---|
| `MaxBuildComponents` | 500 | Components and carrier traits that all renders of the build give, after `when` and `forEach` | Before the components of a `forEach` are built, and before each carrier trait |
| `MaxBuildCost` | 10,000,000 | Actual CEL cost units that all expressions of the build spent | After each expression |
| `MaxBuildPropertyBytes` | 1 MiB | The size as JSON of the properties of the components and of their traits that the build emitted | After each render |
| `BuildTimeout` | 1 s, or `TransformContext.ModelBuildTimeout` where the caller sets it | Time from the first model render of the build | Before and after each expression, and inside a long comprehension |

A caller sets the time limit of its builds in `TransformContext.ModelBuildTimeout`: zero keeps the
default `BuildTimeout`, a positive value replaces it, and a negative value is refused when the
transform starts. The limit holds for every render of a build, the query for the outputs of a
component that the transform makes included, and a refusal names the limit that was in force. It holds
inside a transform only: a query for the outputs of a model component made outside one
(`ComponentOutputs`, `ComponentOutputsNamed`) renders under its own budget and keeps the default, because
neither function takes a transform context. The other limits of a build are constants.

A caller's context stops a comprehension too (go-kure/launcher#1559): `TransformContext.Cancellation`
in a transform, the `ctx` of `Package.Expand` and `Scope.Ctx` of `ManifestInlines`. The call then
fails with an error that matches that context's own under `errors.Is`, not with `ErrLimit`. So does a
model asked for outputs or endpoints inside one of those calls, but for the outputs a package entry
asks for in `Package.Expand`: that model renders under its own budget, and the expansion fails once it
returns. Compiling a model and one function call of an expression are not interrupted. The context is
also looked at before each component an entry builds, before that component is named and before its
outputs are queried; one query may ask the naming hook for several names with no look between them.

The byte limit is a proxy and is named for what it measures: the size of the emitted properties.
launcher puts no limit on the size of a build's rendered YAML: a `Transform` returns the cluster and not
its YAML, so a caller that writes the output bounds it where it needs a bound. `kurel build` writes its
output with no such bound. The deadline stops a long
comprehension through the context of the evaluation (`Scope.Ctx`; a nil context reads as
`context.Background()`), and the program checks it every 100 steps of the comprehension. The stop is
cooperative: one long call of a function and a compile are not interrupted, and memory is not bounded. The
deadline starts at the first model render of the build and not at the start of the `Transform`. A direct
`Expand` or `Eval` has no build and so no build limit. The deadline can bind long before the cost limit: on
a loaded development host, one expression of 700,000 cost units (`lists.range(50000).map(i, i)`) ran for
about 2.8 s. The tests of the hostile builds (`rule_hostile_build_test.go`) set each limit against a control
under it: 510 components against 459 across nested models, 100,000 components against 50 in one render, one input byte
more than fits in 1 MiB against the longest input that fits, and a build of about 3,000 units against one of
about 4,500 for the cost sum, which runs at a lowered limit of 3,500. At the real limit they show only that a
build of slow expressions fails with a limit error, at the deadline or at the cost, whichever comes first.
One long comprehension is stopped while it runs, by a clock that leaves the evaluation 2 ms, and a short
build of the same model on a later clock then builds. A build of eight such comprehensions on the real clock
is skipped on a host that is fast enough to pass it, because a pass shows nothing about the deadline.

**Result.** A string that is exactly one hole gives the value with its type: `int64`, `uint64`,
`float64`, `bool`, `string`, `[]byte`, `[]any` (in order), `map[string]any` or `nil`. A string
with text around a hole, or with several holes, gives a string. A `[]byte` result is a copy: a
write to it does not change the next result of the site. A map key must be a string. The compile
check reads the type of the result and refuses a map whose key type is not a string, at every site
that gives a value: a property, a local and a `forEach.in` list (a map in its elements included).
A map literal with a key of another type, such as `{1: 'a', 'b': 'c'}`, has the key type `dyn`,
which the check cannot read. Such a map compiles and fails when the site is evaluated, with the
same words: map keys must be strings.

**Text.** Inside text a hole must give a string, an int, a uint, a double or a bool. A list, a
map or a `dyn` value is refused when the model compiles ("not allowed in text"). The type of a
`dyn` value is not known when the model compiles, so even a `dyn` value that holds a string is
refused: write `string(x)` around it. A double takes
the form of CEL `string(x)`: `1.0` gives `1`, `0.1` gives `0.1`, `100000000.0` gives `1e+08`,
`1e21` gives `1e+21`, `-0.0` gives `-0`. A bool gives `true` or `false`. Text and a number or a
bool do not join with `+`: `'a' + 1.0` is a compile error, and `'a' + string(1.0)` works.

**Null.** A single hole keeps null: the result is `nil` and a property with a null value stays
null downstream. The one key that a result drops is a declared field of an input object that is
null because the input did not write it (see "The three states of a field"). An input that is
absent from `Scope.Inputs` is null. Null in
mixed text is an error that names the site, never the text `null` and never an empty string.

**Errors.** A failed expression names the site and a reason, not the text of cel-go and not a
value of an input: a credential written in the wrong place would reach a log. Some other refusals
of a build are not held to that (go-kure/launcher#2131). Asking a component without `forEach` for
its outputs can fail in words that quote what a property holds: its kind's own refusal, or that of
an invalid `objectName`, label or annotation, or of a generated name for a component whose type is
a model. In a package, where that call fails and the component's property schema refuses a property
too, the error is the schema check's, and its `*model.FieldError` names that property, or the entry's
`properties` where the entry writes none. That check writes no value that it refuses, except an empty
string, written `""`, and a class alias that differs from a known one only
in letter case. And a refusal of a read of an output can list the output keys that the component declares,
which can hold a volume name. A refusal that this
package words for an expression (a
cost limit, a quantity or an address where none can stand, `json.parse`, `yaml.parse`, a time zone
name) is printed as written. A
failure of cel-go is printed as one of a fixed list of reasons, such as `no such key`, `index out
of bounds` or `invalid type conversion`, and any other as `evaluation failed`. The error does not
wrap the cel-go error. The message of a check is the author's own text: it is printed on one line,
with each run of spaces and line breaks as one space.

**Numbers.** A NaN or an infinity has no place in a document. A single hole, or a list or map
inside it, that holds one fails with `ErrNonFinite`, and so does a double of that kind in text. An
explicit `string(1.0 / 0.0)` is text and is not refused: the author asked for the conversion.

**Map keys.** A key in `properties`, in `traits[].properties` and in `annotations` is literal
text. A key that holds `${` is refused when the model compiles, whether it is a hole or the
escape `$${`.

**Cost.** One hole has a cost limit of 1,000,000. An evaluation that spends more fails with
`ErrCostLimit`, which names the site and the limit. The cost of a site is the sum of its holes.
The charge by size stops a `replace`, a `join` or a `format` that would build a result of more than
1,000,000 bytes before it builds it (a test pins each). `lists.range(1000000)` is stopped by the cost limit. A list of more than
1,000,000 elements is refused by cel-go, which has its own cap for `lists.range`, and not by the
cost limit. The charge by size (see "Charge by size") also bounds every value.

**Format.** A `format` is refused before it runs when the most its arguments can print passes 1,000,000
bytes. The bound is the length of the format string, plus the length of each string or bytes argument
(twice it when the format string holds an `x`, for `%x`), 420 for a double, 64 for a timestamp, a
duration or a type, 20 for every other scalar (130 when the format string has a clause with a
precision, `%f`, `%b` or `%o`, which print a number in more digits), 4 for each list element and 6 for each
map entry. A list
or map argument is walked as a tree. The walk spends one step of the comparison budget (1,000,000
values for one evaluation) for each value it reads, so a shared nest is never walked in full and a
loop of calls cannot walk without limit. The bound is above the real
size, so a `format` whose real result is within that slack of 1,000,000 bytes can be refused though
it would fit. The walk also refuses three things: a quantity or an address; a map key that is no string, int, uint
or bool, the key types of CEL (cel-go would print a list or a map as a key and build its text again at
every map that holds it, outside the budget); and a map with two keys that print alike, such as `1`
and `'1'`, because cel-go sorts the entries by the printed keys, so their order would not be fixed.
Every other result and error is that of cel-go.

**Comparisons and flatten.** The cost does not bound a comparison of nested lists that share their elements:
cel-go compares them element by element at every depth and charges the outer length only, so `d == d`
on four levels of shared lists of 200 elements reports a cost of 8,739 and runs for about a minute
(go-kure/launcher#1451). The `flatten` of the lists extension (version 3) has the same flaw: it copies
every element it reaches and charges the outer length times the depth. So the evaluation replaces five
calls, `==`, `!=`, `in`, `distinct` and `flatten`, with versions that count the values they visit: a list,
a map, a list element and a map value are one step each, and a string or bytes value costs one more step for
each 1,024 bytes it holds, because cel-go compares it by its content. A map comparison reads every key,
also after one differs, because cel-go gives the keys in Go map order and an early stop would make a stop by the budget
depend on that order. All of them in one site evaluation
share a budget of 1,000,000 steps with the charge by size. It also replaces `join`, only for its error: the `join` of a list that
holds a non-string fails in cel-go with an error built from the text of the whole list, which prints every
shared child and reached 7 GB, so the replacement names the type of the element and prints no value. That
`join` does not spend the budget. A site that needs more fails with `ErrCostLimit`, which names the site. The stop holds
even where CEL would drop the error, as in `(a == b) || true`: the evaluation checks the budget when the
program ends. **A comparison or flatten of more than 1,000,000 values is refused even where stock cel-go
finishes it**: `d == d` on four levels of shared lists of 50 elements holds 6.25 million values, and cel-go
answers it in about 0.2 s. Every other call gives what cel-go gives, with the cost cel-go reports: a test
compares 52 expressions with cel-go's own result and cost. The first four calls are every caller of `Equal`
that a model reaches in cel-go v0.33.2, read again at v0.33.4 and v0.33.5 with no new caller, and in the pinned extension versions, `flatten` is the one list function that copies
nested elements under the legacy cost tracker, and `join` is the one call whose error prints a nested value. A test reads the cel-go version and fails on another one,
so that the calls are read again when cel-go moves. Since v0.33 each cel-go node reports its own cost from its own `Exec`,
so every replacement node reports its cost to the cost tracker of the evaluation with the operands and the result that cel-go's node would pass.

**The added functions.** cel-go prices `json` and `yaml` as unbounded, so none of them would run
under the cost limit. Launcher sets their cost: one unit for each 32 bytes of a JSON text and for
each 4 bytes of a YAML text, so one site parses about 32 MB of JSON or 4 MB of YAML at most, and the
usual cost of its length for an encoded text. `json.encode` pays one step of the budget for each
value it visits and `yaml.encode` four, and both stop before they write more than 1,000,000 bytes,
by a bound that can refuse a value whose text is somewhat smaller. go.yaml.in/yaml/v3 compares the keys of a
mapping in pairs, so `yaml.parse` also pays one step for each 256 pairs: one mapping holds at most
about 22,600 keys. It gives none for a key that is a map or a list, and refuses a text with a
`%TAG` directive, a line that starts with `%TAG`: the parser copies the prefix of the directive into
every node that uses it. `regex.replace` stops before it builds a result over that size, by a
bound that is loose where the replacement holds `\1`. The limit of 1,000,000 bytes is on the values
an expression holds: inside one call, the text being written can be up to six times as long before
the call refuses it (`json.encode` and `yaml.encode` of control characters), about seven times for
`yaml.encode` and ten times for `json.encode` of a long list of large integers, four thirds as long
for `base64.encode`, and cel-go's `yaml.parse` builds a JSON text of up to six times the YAML text,
which the price of the parse covers. `math.greatest` and `math.least` of a list pay one step for
each element, because cel-go charges one step where the type of the list is not known. `sha256` is
priced by the length of its operand, also where its type is not known. An optional value is compared
by the value it holds, under the same budget.

**The price of a match.** cel-go prices a match by the length of the text times the length of the
pattern, but the work is the length of the text times the size of the compiled program, and 12
characters such as `(?:a?){1000}` compile to about 2,000 instructions. So `matches` and the three
`regex` functions price a match by the size of the program where that is larger: a match over the
cost limit is refused before it runs, and the part that the price by length leaves out is paid on
the budget. `regex.extractAll` and `regex.replace` also search again after every match, and one
search can read to the end of the text, as `a*b|a` does, so they pay matches × characters of the
text × size of the program ÷ 800 steps before they search, whatever the `count` of the replace is
above 0.
`a*b|a` over 100,000 characters is refused, and a replace in a text of 12,000 characters with ten
matches pays a few thousand steps. One hole that spends the budget took 1.3 s with a large program
and 4.7 s with many matches on a CI-sized runner.

**Charge by size.** cel-go charges a call by the length of its operands and reads the cost after the call
returns, so a value that many places share, or a call that builds a big output from small operands, ran
below the cost limit (go-kure/launcher#1461). The evaluation now charges every call result and every
identifier read by size, against the same budget of 1,000,000 steps as the comparisons. A string or bytes
value costs one step for each 1,024 bytes. No string or bytes value may hold more than 1,000,000 bytes,
and no list or map more than 1,000,000 elements: a value at the cap is allowed, and a value over it stops
the evaluation with `ErrCostLimit`. A list or a map costs nothing more, because cel-go charges a call by
the element count of its operands where it knows the overload. Three calls copy what their operands hold
and pay for it themselves. cel-go charges a `sort` or a `reverse` one step when the type does not pick one
overload (a `dyn` element for `sort`, a `dyn` receiver for `reverse`, because a string has a `reverse` too),
and the lists extension then never reads the elements. A `reverse` of a list pays one step for each
element, after it ran: it cannot fail on a list, and one copy holds at most 1,000,000 elements. A `sort`
or `sortBy` of n keys pays n times the number of bits of n, about n log2 n, which is the number of
comparisons it makes. Its keys also cost the bytes of the string and bytes elements they hold, because a
sort compares them by content. **So one `sort` of a list whose type is not fully known when the model
compiles holds at most 62,500 elements**, where nothing else in the evaluation spends: 62,500 keys have 16
bits and pay 1,000,000 steps (a test pins 62,500 and 62,501). cel-go charges a sort of a known type by the
square of its length and refuses it far below that, and the cost limit refuses a `sortBy` of that length
too. A `format` copies the strings inside its argument list, which no read has charged, so it pays the
most its arguments can print (see "Format"), one step for each 1,024 bytes. `sort` and `format` pay before
they run, so a call that fails after it worked, in `xs.sort() == [] || true`, is paid for too. `join` checks that every element is a
string before it writes the first byte, so a join that fails copies nothing, and it checks its buffer
before each write, against the bytes that the next write adds (the first element has no separator before it).
`replace` is replaced by a version that computes the size of its result from the number of matches
and stops before it builds a result over the cap. `indexOf` and `lastIndexOf` are replaced by a version that refuses a search
before it runs when cel-go would charge it over the cost limit: cel-go runs two nested loops and charges one tenth of a step for each
pair of characters, but only after the call returns, so a string of 1,000,000 bytes and a search text of 500,000 ran 250 billion
comparisons first. `matches` has the same replacement, in its member and its global form: cel-go charges the length of the string
times a quarter of the length of the pattern, only after the match ran, so a string of 100,000 bytes and a pattern of 40,000 that an
input holds ran for minutes. Each replacement gives the result and the cost that cel-go gives for every call under that limit. An identifier that is the key of an index, as in
`m[k]`, is charged by its size at every lookup, because cel-go reads it through the attribute and not
as a value. So is every other key attribute, such as `m[c ? k : k]` and `m[(xs + [])[0]]`: the key is
resolved once, and the cost that the evaluation reports does not change. A map comparison charges the length of each key. `&&`, `||`, the conditional and the
comprehensions are not calls, so they stay lazy: a branch that does not run is not charged. **A value over
the cap is refused even where stock cel-go finishes it.** A test names a class for every function of the
pinned environment, so that a new cel-go version fails two lists and not one. The wrapper of an
identifier read skips a node that cel-go already watches, and it finds that node by the name of an
unexported cel-go type. Without the skip, cel-go reports one more step of cost for each index or select
on a computed value. Three rows of the comparison test guard the name: `[1, 1.0][0] == [1, 1.0][1]`,
`[1u, 1][0] == [1u, 1][1]` and `[[1], {'a': 1}][0] == [[1], {'a': 1}][1]` must report the cost of cel-go
(25, 25 and 105, and 27, 27 and 107 without the skip). A cel-go version that renames the type fails them.

**What the budgets bound.** A call that copies or compares the contents of a value pays for them, also
when it fails afterwards, and a test pins each such call found so far (`sort`, `sortBy`, `reverse`,
`join`, `replace`, `format`, the comparisons, `flatten` and the keys of a result copy). A test runs every
function of the environment that takes a list, with `==` and `!=`, on a list whose type is not fully known
or on operands that make it fail, and fails on a new one that has no row. The size of a successful
`format` result is bounded by the check above.

**The budgets bound the work of an evaluation, not the memory it allocates in total.** A step pays for
about 1,024 bytes, so an evaluation reads about 1 GB of strings before the budget stops it, and a call
can allocate several times what it reads. These figures are totals over a whole evaluation, and not
memory held at once, and the race detector raises some of them. Three loops over a string of 999,990
bytes, each run until the budget refused it (a development host, without the race detector, the
largest heap sampled every 2 ms):

| Loop | Allocated in total | Largest sampled heap |
|---|---|---|
| A `format` that copies the string and then fails | 2,946 MB | 48 MB |
| A `reverse` of the string, its type unknown | 2,443 MB | 35 MB |
| A `getHours` with the string as its time zone | 7,897 MB | 48 MB |

A build also has a deadline, which stops a long comprehension (see "Limits of a whole build"). A direct
`Eval` has none. One call is not interrupted, and no limit bounds the memory an evaluation holds.

**Result size.** The Go copy of a single-hole result holds at most 1,000,000 units, counted at every
depth. A list element or a map entry is one unit, and so is each byte of a bytes value. A map key
costs a further unit for each 1,024 bytes, twice, because the copy hashes it to read the entry and to insert it. The copy is
made after the evaluation. An expression can share one list or one bytes value in many places at a
small cost, and the copy counts it once for each place. So the cost limit does not bound the copy. A result over the limit fails with `ErrCostLimit`, which names the
site. A string or a map key in the result, at any depth, holds at most 1,000,000 bytes, as a string read by name
does: an input that nests a longer one fails when the result exports it. A comparison that only reads such an
input is charged by its size against the budget and exports nothing.

**Cache.** `Cache.Compile` keeps a compiled site under the model identity (`Model.Key()`), the
site path and the template text. A second compile of a model reuses the sites. The same text at
another path, or in a model of another identity, is another entry, because its types differ. An
identity names one definition: a changed model under the same identity must use a new cache. A
`Compiled` and a `Cache` are safe for concurrent use.

## API

| Call | Does |
|---|---|
| `model.Compile(m)` | Compiles every expression site of `m` with a cache of its own. |
| `(*Cache).Compile(m)` | The same, with a shared cache from `model.CreateCache()`. `Len()` counts the cached sites. |
| `(*Compiled).Eval(path, scope)` | Runs one site. Returns the Go value, the actual cost and an error. |
| `(*Compiled).Expand(tr, scope, naming, componentName)` | Builds the components of `spec.components` in document order and binds `components.<id>.name` and `components.<id>.<key>.name` from `Transformer.ComponentOutputsNamed`. It runs no transform. |
| `(*Compiled).ManifestInlines(tr, scope, naming, componentName, timeout)` | Returns the evaluated `inline` of every `manifests` component with each `when` treated as true, under the limits of one build. It emits nothing and judges nothing. |
| `model.NewRegistry(tr)` | Returns a registry for one Transformer. |
| `(*Registry).Register(m)` | Compiles `m`, refuses it as the Lowering section says, then registers its rule and declares its type. |
| `(*Registry).RegisterLazy(m, source)` | `Register` for a model that ships with the program: every check but the compile is made now, and the expressions compile once, at the first build that uses the model (`sync.Once`, safe for concurrent first use). A model that does not compile fails that build, and every later one, with `source` in the error. The caller proves the model compiles, as `pkg/oam/shipped` does with a test that compiles each embedded model. |
| `(*Registry).Rule(key)` | Returns the rule registered under a `Key()`, or nil. |
| `(*Rule).LowerComponent(comp, lctx)` | Lowers a component of the model type into the components of its `spec.components`. |
| `(*Rule).ContractMetadata()` | The model's contract (`oam.ContractDescriber`): its identity as family and canonical version, level `composite`. |
| `(*Rule).Outputs(comp, lctx)` | Answers the records of `spec.outputs` as forwarded outputs (`oam.OutputProvider`). |
| `(*Rule).EndpointsNamed(comp, lctx)` | Answers the endpoints of the emitted components, in the order of `spec.components`, as the endpoints of the model component (`oam.NamedEndpointProvider`). |
| `model.Load(data)` | Decodes one document and checks it. A failure of a decoded document wraps `model.ErrInvalid` and names the field, for example `spec.components[1].id`. A tagged key and two keys of one text wrap it too; another YAML failure, and an `apiVersion` or `kind` failure, does not. A YAML type error, such as a list where a string belongs, names the line of the field and not its path. An explicit tag that does not fit its value, such as `!!bool notabool`, names its line too, when one tagged value is at fault; with two or more, the error has no line. A document that fails on a `!!binary` value that is not base64 is refused with the path and line of the first such value in it, without the value. A failure of the checks on a field is also a `*model.FieldError` (`errors.As`): `Path` is the field, and `Line` the line the text itself names, or 0. |
| `model.LoadTrait(data)` | The same for a `kind: Trait` document (see "Trait document"): returns a `*model.Trait`, and wraps `model.ErrInvalid` for a failure of a decoded document as `Load` does. It registers nothing. |
| `(*Registry).RegisterTrait(t)` | Compiles a trait, refuses it as "Trait lowering" says, then registers its rule as a trait lowering rule and declares its type identity-only. |
| `(*Registry).TraitRule(key)` | Returns the trait rule registered under a `(*Trait).Key()`, or nil. |
| `(*TraitRule).LowerTrait(trait, lctx)` | Lowers a trait on a component into the components of its `spec.components` and the traits of its carrier traits. |
| `model.CompileTrait(t)` | Compiles a trait as a `Registry` does, so that its `Compiled` can be given to `ManifestInlines` with a `TraitScope`. It registers nothing. |
| `model.ModelScope(m, properties, component, application)` | The `Scope` a lowering builds for a model written with `properties` as the component named `component`: the inputs filled with their defaults, and `self`. Give it to `ManifestInlines`; a `Scope` built by hand is not filled. `properties` holds `map[string]any` and `[]any`, as a decoded document does: a typed Go map or slice is not filled below. It validates nothing. |
| `model.TraitScope(t, properties, carrier, application)` | The `Scope` a lowering builds for a trait written with `properties` on the component named `carrier`: the inputs as `properties` writes them, filled with their defaults, and `self` with its `selector`. It validates nothing and resolves no class. |
| `(*TraitRule).ContractMetadata()` | The trait's contract (`oam.ContractDescriber`): its identity as family and canonical version, and no level. |
| `(*Trait).Identity()`, `(*Trait).Key()` | As for a model: the identity as written, and with the version in the canonical form. |
| `(*Model).Identity()` | The model identity as written in `metadata`. |
| `(*Model).Key()` | The identity with the version in the canonical form (`name@v2.0.0`). The registry returns a version as it was registered, so compare and store this form (`oam.TypeID.Canonical`). |
| `model.CheckInputs(inputs, groups)` | Holds the input declarations of a document that is no model, and its exclusive groups, to the rules of a model's inputs, with the same refusals, and returns the declarations to use for the values; those given are not changed. A group may be `required: true`, which the caller enforces. For `pkg/kurel`. |
| `model.FillInputs(schemas, written)` | Returns `written` with every declared default filled in, at every depth, as a build of a model fills them. It validates nothing and does not change `written`. |
| `model.CompilePackage(d)` | Compiles the expressions of a package document, for `pkg/kurel`. The scope is a model's, except `self`: `self.name` is the application name, with `self.package.name` and `self.package.version`, and no `self.application` or `self.selector`; `self.namespace` is `PackageBuild.Namespace`, and the empty string where the build gives none. A package also reads the data files `PackageDocument.Files` names, as `files['<path>']` (text only) and `filesBase64['<path>']`, the path a literal and the two maps used in no other way. It reads the name of a Secret of each secret `PackageDocument.Secrets` declares as `secrets.<name>.name`, in backticks where the name has a hyphen (``secrets.`oidc-client`.name``), and nothing else of `secrets`; `PackageBuild.Secrets` gives the names, and a secret marked optional there whose name it leaves out reads `null`, held to the rules of an optional input. A loop variable may not be named `secrets`. It may also call `platform.hasAPI`, `platform.hasClass`, `platform.domain` and `platform.fact`, which ask the `PackageBuild.Platform` given to `Expand` (nil is a cluster that states nothing); every argument is a literal string, except `domain`'s first, which may be an input of type `class` whose classes are Gateway or IngressClass, and a class type, alias or well-known fact name that does not exist is refused here (a `custom/` name is taken as written). A model has no data files and calls none of the four: it gets the answer as a property. It holds inputs, locals, checks and components to a model's rules, and refuses an entry with `forEach` whose `name` does not read the loop variable, or whose variable is named `files`, `filesBase64` or `platform`. A refusal names the package. `platform.domain` without a default, asked for an alias that no route class serves, fails with an `oam.ErrMissingClass`. A `Platform.Domain` that returns an error fails the expression, also where it gives a default: the cluster cannot tell which class the alias comes to. |
| `(*Package).Questions()` | The `platform.` questions the expressions can ask, read from their text, each once, sorted by function and then by what they name; those of an entry a condition switches off are among them. A `Question` holds the function, its literal arguments without a default (`hasClass` always a type and an alias, `""` for none), for a `domain` over an input of type `class` the input's path, and whether every call of it gives a default. |
| `(*Package).Possible(path)` | What the expression at `path`, such as `spec.components[0].properties.storage.class`, can come to, as far as its shape says: a string literal, a conditional of two bounded branches, or a read of an input of type `class`, which gives that input's path. The condition is not judged. `bounded` is false for a path with no expression and for every other shape. |
| `(*Package).InputSchema(path)` | A copy of the declaration of the input at a path as `Possible` and `Questions` name it: dotted, with a key that holds a dot or a bracket, or is `*`, quoted in brackets. A key of an open map has the map's entry schema, and a path that names nothing the zero schema. |
| `(*Package).ClassInputs()` | Copies of the declarations of type `class` among the inputs, at any depth, by path; the items of a list are written `[]` after it and the entries of an open map `.*`. |
| `(*Package).UnreadInputs()` | The paths, such as `inputs.database.size`, of the declared inputs and object fields that no expression of the package reads, sorted, only the topmost of each unread part. A declaration used whole, an indexed or `in`-searched one included, is read with all below it; one that a read only passes through is looked at field by field, the items of a list and the values of a map excepted. The switch of a feature is never named. A key that holds a dot or `[` is written quoted in brackets, `["a.b"]`. |
| `(*Package).ReadFiles()`, `.ForeignImages(imageInputs)`, `.NamesWithoutSelf()` | What `kurel.Inspect` asks of the compiled expressions, with nothing evaluated: the data files they read, sorted; and the indexes in `spec.components` of the entries whose text `properties.image` reads none of `imageInputs`, and of those whose written `name` does not read `self.name`. The last two leave out an entry whose text reads a local, another entry, its loop variable or `inputs` whole. |
| `(*Package).Expand(ctx, tr, build, componentName)` | Fills `build.Inputs` with their defaults and builds the components as `(*Compiled).Expand` does, but in the order of the reads (see "Reads and order in a package"), a component that states no name taking `<application>-<id>`. Returns the components in that order and, for each, the id of its entry, which the component holds as its `ID` too: a package build writes it as the `app.kubernetes.io/component` label. `build.Files` holds the content of the files that are read; each is converted once. A hole that is one file read gives the whole file, with no program run and no charge; any other read is held to the bounds of every value. Where `build.Decided` is set, it takes what each `when` and `forEach.in` read (`ConditionRead`, the value as it prints) and the checks that passed; no value or cost changes by it. |
| `model.RefuseIndirection(n)` | Fails on the first anchor, alias or merge key of a YAML node tree, naming its line. It is the check `Load` makes, for a loader of another document with the same rule (`pkg/kurel`). |
| `model.RefuseNullElements(n, doc)` | Fails on a null element of a typed list of the content node `n` (the root of a document, not the document node), which decodes into the type `doc`, and on two keys of free-form content that YAML reads as one. A null element inside free-form content is kept. It is the check `Load` makes, for the same use. |

`Load` returns the first failure. The YAML, `apiVersion` and `kind` checks come first. Then come the
null and duplicate-key checks, the metadata, the inputs in alphabetical order of
their names (a Go map keeps no document order), `spec.exclusive`, the locals, the checks and the entries of
`spec.components` in document order, `spec.traitsTo`, then the output keys in alphabetical order.
