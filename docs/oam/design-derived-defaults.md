# Design: derived defaults for required kind fields

Status: proposal for the maintainer (go-kure/launcher#1631). Nothing on this page is decided
and nothing is built. Each choice is listed under "Decisions for the maintainer" at the end, with a
recommendation. The page reads the code at the commit it was written against; a cite names a file and
the function or text to find, not a line.

## Problem

A kind component (`certificate`, `deployment`, `cnpg-pooler`) takes the upstream API's required
fields as required. Several of them have an obvious value that follows from the component. A
cert-manager `Certificate` needs `secretName`, and the usual value is the component name plus `-tls`.
The author writes it every time.

The kind level keeps no launcher opinion (`design-operator-cr-components.md`, "No launcher opinions
on the kind"), so a derived default cannot live in the kind. It belongs to a higher-level type that
builds on the kind. The issue also asks that such a type usually keep the kind's short name, and the
resolver then reads that short name as ambiguous. The page answers the four questions of the issue:
which kinds and fields, which mechanism, whether one declarative table can be that mechanism, and how
two types with one short name are named, published and told apart.

Two kinds of value are in play, and the page keeps them apart:

- **A derived value**: computed from the component (its name, its namespace, another field). Example:
  `secretName`.
- **A constant default**: the same value for every component of the kind that meets one condition. The
  maintainer's comment of 2026-11-19 on the issue asks for one: `automountServiceAccountToken: false`
  on pods that name no service account. The condition matters: the role members of `webservice` and
  `worker` already fill it this way and leave the field alone beside an authored `serviceAccountName`
  (`podspec.go`, `buildPodSpec`; `TestBuildPodSpec_AutomountDefault`). Launcher set it on
  `deployment`, `statefulset`, `daemonset`, `job` and `cronjob` until go-kure/launcher#1629 dropped
  it, so these kinds follow the upstream default as `pod` does.
  This comment's ask is marked "constant" everywhere below, so the maintainer can split it from the
  derived values if he prefers.

## What exists today

### The kind level fills almost nothing

The five raw workload kinds (`deployment`, `daemonset`, `statefulset`, `job`, `cronjob`) take the
upstream spec as authored. Since go-kure/launcher#1629 they fill nothing
(`pkg/oam/builtin/components/builtin_defaults.go`, header). Other kinds do write a value the Go type
cannot leave unset, and the page keeps that apart from a launcher opinion: it materializes the
upstream default, as `cnpg-cluster` does for `instances` (`cnpg_cluster.go`) and `cnpg-database` for
`ensure` (`cnpg_database.go`; `design-operator-cr-components.md`, "No launcher opinions on the kind").
A field the API requires and the Go type would write empty is refused when unauthored: `refuseUnauthoredRequired`, called from the kind's own
parse (`kind_policy_free.go`, `policyFreeKind.config`). The paths are generated from the API
(`kind_required.go`, `zz_generated_kind_required.go`), so they are the list of fields this design
can act on.

### Lowering rules

A role-named type is a lowering rule that expands into kind components and writes its opinions as
the kinds' properties (`design-operator-cr-components.md`, "Semantic components as lowering rules").
Precedents:

- `webservice` and `worker` (`components/webservice.go`, `worker.go`) are rules, not handlers.
  `webservice` defaults `port` to 80, `replicas` to 1 and `topologySpread` to true. Both write a
  same-name ServiceAccount with `automountServiceAccountToken: false` (unless `serviceAccountName` is
  authored) and a `topology-spread` trait. `worker` declares no `port`.
- `postgresql` derives the image tag from `version`, a `1Gi` storage fallback, `enablePDB` from the
  replica count, and names its pooler `<component-name>-pooler`.

A rule writes the kind's properties before the kind parses them, so a rule can satisfy a required
field.

### Traits

A trait decorates the object a kind builds, after the kind parsed. The `certificate` trait
(`traits/certificate.go`) defaults `issuerRef.kind`, `duration` and `renewBefore`, and reports each
fill (`reportFill`). It requires `secretName` and derives nothing. A trait cannot carry a derived
default for a required field: the kind has already refused the unauthored field by then. A trait
fits an opinion that reads the post-policy object, such as `topology-spread`.

### Configuration models

A `Model` document declares inputs, computes values with CEL and lists parts
(`pkg/oam/model/README.md`). `self.name` is the component name, so a model can already compute
`${ self.name + '-tls' }`. Launcher ships three models (`pkg/oam/shipped`): `workload`, `datastore`
and `s3-access`. Three costs apply to a model that wraps one kind:

- Its inputs are a schema it declares itself, so the model repeats every top-level field of the kind
  it wraps (`certificate` publishes 24).
- A model input cannot declare `boundedBy`, so the bounds the kind publishes are lost on the wrapper.
- A part is named `<component>-<part>` and `objectName` is refused on it, so the object no longer
  carries the component's name.

A component definition (`pkg/oam/definition`) declares a type from a pinned CRD. It applies no
defaults (its package comment says the API server's defaults are not applied), so it is another place
a table could act, and not a mechanism of its own.

### What the reader sees

A config that fills a value reports it, and the provenance report names it as source `builtin`
(`BuiltinDefaultReporter`, `pkg/oam/policy.go`; `recordBuiltinDefaults`, `pkg/oam/provenance.go`).
Only a config reports: `provenance.go` reads configs, and `lowering.go` has no fill reporting. A
lowering rule has no such way. The kind receives a value a rule wrote as an authored property. The
report does not call it authored: it names a property a rule emitted as `rendered` or `copied`, with
the rule as its reference (`ruleInput.sourceOf`, `provenance.go`). What a rule cannot do is mark a
value as a default, which is the `builtin` attribution.

## Which kinds and fields

The rows below come from the generated required lists and the issue. Kinds not listed were not judged.
The candidate kinds of go-kure/launcher#1637 are not read here, so the table can grow once they land.

| Kind | Field | Class | Value |
|---|---|---|---|
| `certificate` | `secretName` | derived | component name + `-tls` |
| `deployment`, `statefulset`, `daemonset`, `job` | pod template `automountServiceAccountToken` | constant, guarded | `false` unless the pod names a service account (`serviceAccountName` or its alias) |
| `cronjob` | job template's pod template `automountServiceAccountToken` | constant, guarded | `false` unless the pod names a service account (`serviceAccountName` or its alias) |
| `cnpg-pooler`, `cnpg-scheduledbackup` | `cluster.name` | wiring | names another component |
| `cnpg-database` | `cluster` | wiring | names another component |

A **wiring** field refers to another component. The component alone cannot derive it, and
`postgresql` already writes these fields from the one place that knows both sides. The page keeps
wiring out of any table and leaves it to rules. The `automountServiceAccountToken` rows are the
2026-11-19 ask. The paths are the upstream API's: the pod spec sits under `template.spec` for the
first four kinds and under `jobTemplate.spec.template.spec` for `cronjob`.

## Mechanism

### Option 1: a Go lowering rule for each higher-level type

The `postgresql` and `webservice` shape. Full control, and policy and endpoints stay on the kind it
lowers onto. Each default is code, and each type needs its own copy of the kind's schema.

### Option 2: a shipped model for each higher-level type

Works today for derived values (`self.name`). It repeats the kind's schema, loses the declared bounds
and renames the object (see "Configuration models"). It fits a composition of several kinds (the
shipped `workload` and `datastore`). It is a poor fit for one kind plus a default.

### Option 3: a trait

Excluded for required fields: the kind refuses the unauthored field first. It stays the right place
for an opinion that needs the post-policy object.

### Option 4: one declarative table and one rule (the generic candidate, evaluated first)

One table row says: for this higher-level type, over this kind, at this path, fill this value when
the author left it out. One rule applies the rows of its type and emits the kind component with the
same name.

```
type:    <higher-level identity>
kind:    certificate
rows:
  - path: secretName
    from:  name            # constant | name | namespace
    suffix: "-tls"
  - path: template.spec.automountServiceAccountToken     # a row of another kind
    from:  constant
    value: false
    unless: serviceAccount                               # the one guard: the pod names an account (name or alias)
```

How it works:

1. The rule copies the authored properties. For each row whose path is absent or null (a null is
   absence, as everywhere else) it writes the value. It writes nowhere else.
2. It emits one kind component with the component's name, without an authored `objectName`, which the
   rule names through the naming hook. The kind parses the result, so its own checks, policy and bounds
   apply unchanged, and nothing is repeated. Endpoints are the exception: the rule delegates the
   endpoint query to the kind (see the open points).
3. The published schema is the kind's schema with each row's path made optional and its description
   saying how it is derived. A test holds every row's path to a field of the kind, as the coverage
   tests of the kinds hold their own schema.
4. The documentation table of derived defaults is generated from the rows, so it cannot drift.

Fit against the inventory above: both `secretName` and the five constants are rows. The wiring fields
are not, and nothing in the table tries to read another component.

Limits to keep it small:

- Three derivations only: a constant, the component name (with a prefix or suffix), the namespace.
  `field` (another authored field of the same component) is the fourth the issue names. It is the one
  to leave out until a row needs it.
- A row addresses a map path. It fills only where the parent map is authored: the pod template of
  the five workload kinds is required, so the parent exists in every valid document, and the table
  never conjures a half-built parent that the kind would then refuse for another reason.
- One guard: a row may name the pod's service account and stop when the pod names one (`unless`). The
  constant rows need it, because the 2026-11-19 ask is conditional on the pod naming no service
  account. The guard reads the effective name, as the existing fill does
  (`tokenAutomountIsBuiltin`: an empty `serviceAccountName`, no automount set): a key written as `""`
  or null names none and does not stop the row, and the deprecated alias `serviceAccount`, which the
  raw workload kinds still take (`DeploymentConfig.ServiceAccountName`), names one and does stop it.
  A presence test on one key would get both wrong. A second kind of condition is where the table turns
  into a language, so it is the reason to leave the table.
- No cross-component reads and nothing that needs the post-policy object. Those stay rules and
  traits.
- A new default is a row. A new higher-level type is one registration line plus its rows, because the
  type has to be declared and registered like any other.

Open points a build must settle, and which this page does not decide:

- The rule must carry the kind's declared bounds onto its own schema, or the policy contract loses
  them (`DeclareBounds`).
- The rule's key cannot be the kind's: a name is a handler or a rule, never both (`design-gvk.md`,
  "Two Axes of a Type"). The identity carries the short name, a different key carries the dispatch, as
  a declared definition's type name already differs from its identity.
- A fill must read as a default. See "What the reader sees": a rule has no way to report a fill, so
  the report shows a derived value as `rendered` by the rule, not as `builtin`. Either a rule gains a
  way to name the paths it filled, which the provenance report reads as `builtin`, or the page accepts
  the `rendered` attribution.
- The rule must answer the endpoint query itself. Emitting a kind does not inherit the kind's
  endpoints: the query asks the authored type's rule and reads no endpoints unless that rule
  implements an endpoint-provider interface (`componentEndpoints`, `pkg/oam/transform.go`). The rule
  delegates to the kind's own provider after it applies its rows.
- The rule must keep the object name. A component that a rule emitted refuses an authored `objectName`
  and skips the normal object-name hook (`pkg/oam/object_name.go`), so copying the properties would
  not give the output the kind gives. The rule removes `objectName` from the properties it emits and
  names the member through `LoweringContext.ResolveMemberName`, as `webservice` does for its members.
- The `unless` guard reads the effective service account, not a key. See the guard in the limits.

**KISS reading.** Option 4 is the smallest mechanism that covers the inventory: the rows are data, and
there is one code path. Option 1 repeats one rule per type and Option 2 one model per type with a
copied schema. Option 4 stops being the smallest if the vocabulary grows past the three derivations
and the one guard.

## Naming and resolving a higher-level type

Today a type claims the leading label of its name as its short name. A short name resolves only when
exactly one registered type claims it, and registration refuses a short name equal to another type's
qualified name (`pkg/oam/typeid.go`, `TypeRegistry.Register` and `resolveName`; the rules are in the
"Type identity" part of the parsing reference). The kind `certificate` is `certificate.cert-manager.io@v1`
and claims `certificate`.

### Option A: the same short name, told apart by qualified name (the issue's proposal)

A higher-level `certificate.launcher.gokure.dev@v1` also claims `certificate`. The short name then
refuses as ambiguous ("use a qualified name") in `typeIdentities.resolve` for every document that
writes `type: certificate`, and `componentKey` finds no key for it. Every existing document and
example then needs the qualified name of the kind. Before the first stable GA release a change may
newly reject a document, with a `format` entry in the changelog (`AGENTS.md`, Git Workflow), so it is
allowed. It also contradicts the statement "every short name in the type allowlists stays valid" in
the parsing reference. A shipped model has the same effect, since a model claims its leading label too.

### Option B: the same short name, and the higher-level type wins it

The resolver gains a precedence among claimants of one short name, and the kind stays reachable by its
qualified name. Documents that wrote the required field keep building the same output, if the rule
keeps the object name and the endpoints as option 4 states. The change touches `typeid.go` (`shorts`, `Register`, `resolveName`),
the tests that today expect ambiguity (`pkg/oam/model/shortname_test.go`) and the documents' meaning
of the bare name: `certificate` would stop being the opinion-free kind. It would be another change to
the short-name rules, after go-kure/launcher#1716, go-kure/launcher#1718 and go-kure/launcher#1720,
which each added a registration refusal.

### Option C: a role name

The naming rule of `design-gvk.md` says a type that projects exactly one kind without opinions takes
the kind's name, and any other type takes a role name; a vendor prefix is added only when the bare
name is taken. A higher-level type adds an opinion, so by the rule it takes a role name of its own.
No resolver change, no ambiguity, no document breaks, and `certificate` keeps meaning the kind with
no opinion. The cost is the one the issue names: the author types a longer or different name. The
page does not pick the names; each type gets one when its rows are chosen.

### How a reader tells which one a document uses

- The document says it in `type:`. With option C the two never share a short name, so the text is
  enough.
- `Transformer.ResolveTypes` writes each type as its identity, `name@version`, so a tool can print the
  unambiguous form.
- The fill report names a derived value as `builtin` once the attribution point above is settled;
  until then it names it as `rendered` by the rule.
- The kinds reference gets a column or a table, generated from the rows, listing each higher-level
  type, its kind and the paths it fills.

## What changes, if anything, in resolution

- Option C: nothing in the resolver. A rule registers under its own key and declares an identity whose
  leading label is its role name.
- Option B: a precedence rule in `typeid.go`, a changed test and a changed sentence in the type
  identity reference.
- Option A: no resolver code. Every document that writes the bare short name changes.

## Consequences

- For a required field (`secretName`) a higher-level type is a superset of its kind, on the condition
  that the rule keeps the object name and the endpoints (option 4): any document that wrote the field
  builds the same object, and a document that left it out was refused before and now builds.
- The constant rows differ. Their field is optional on the kind, and a document that leaves it out
  builds today with the field unset (`TestDeploymentHandler_FillsNothing` and the matching cases of
  the other four kinds). A row therefore changes the output of documents that already build. It
  is a document-format change, which launcher may make before its first stable GA release with a
  `format` changelog entry and a disclosure in the pull request (`AGENTS.md`, Git Workflow).
- Opinions stay in one place each: the kind keeps none, the rows hold the derived defaults, rules and
  traits hold the rest.
- The five constant rows are an opinion about the kind's pods. They are the maintainer's ask of
  2026-11-19 and can be taken out of the table.

## What this page does not cover

- Wiring fields, conditions beyond the one guard, and values that need the post-policy object.
- The kinds that go-kure/launcher#1637 may add.
- Any change to the resolver beyond what each option above states. No code is written.

## Decisions for the maintainer

1. **Scope of the first rows.** Take `certificate.secretName` (derived) and the constant
   `automountServiceAccountToken: false` rows together, or split the constants off. The constants
   need the guard and change the output of documents that build today; `secretName` needs neither.
   Recommendation: together, in one table, with the constants marked, because the guard is the
   only condition and the format change is allowed before GA.
2. **Mechanism.** One declarative table and one rule (option 4), or a rule or model per type.
   Recommendation: the table, limited to a constant, the name, the namespace and the one guard.
3. **Naming.** A role name (C), the kind's short name won by the higher-level type (B), or the shared
   short name that turns ambiguous (A). Recommendation: C, because it needs no resolver change and
   keeps the kind's name opinion-free.
4. **Fill attribution.** Let a rule name the paths it filled, so the report shows `builtin`, or accept
   that the report shows a derived value as `rendered` by the rule. Recommendation: let the rule name
   them.
5. **Which further kinds get rows.** Decide after the candidate kinds of go-kure/launcher#1637 are
   known. Recommendation: no further rows until a kind needs one.
6. **Implementation ticket.** Whether to file one after the answers above. Recommendation: one ticket
   per chosen mechanism, filed only once the maintainer has chosen.
