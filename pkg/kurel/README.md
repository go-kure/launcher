# kurel

[![Go Reference](https://pkg.go.dev/badge/github.com/go-kure/launcher/pkg/kurel.svg)](https://pkg.go.dev/github.com/go-kure/launcher/pkg/kurel)

The build that `kurel build` runs, as a library. It takes a loaded package or parsed documents, not flags or
paths. `pkg/cmd/kurel` reads the flags and the files the operator names, and calls it.

```go
t := kurel.NewBuiltinTransformer()   // every built-in registered, type identities declared
res, err := kurel.Render(t, kurel.RenderInput{
    Application: app,                // parsed with oam.ParseWithExtraTypes
    Profile:     profile,            // parsed with oam.ParseClusterProfile
    ClusterID:   "local",
})
// res.Applications, res.Objects, res.YAML
```

`Render` takes a parsed `Application`; no `kurel` command calls it. A package is built with `Build` (below,
"Building a package"), which runs the same pipeline.

A package is one `Package` document. `Load` and `LoadDocuments` read it, `Expand` turns it and the values
into an `Application`, and `CheckValues` checks values alone.

`RenderInput.PackageName` and `PackageVersion` are the package an application was built from. With a name
set, the objects carry the plain `app.kubernetes.io/*` labels;
without one, none.

## What it does

`Render`, in order: sets the warning handler on the transformer;
checks the authored properties against the schema each handler declares
(`ValidateAuthoredPropertiesForTargetWithGates`); transforms with the profile's `classes`
(go-kure/launcher#2074) and `metrics`, from which a component with `monitoring` behind a NetworkPolicy gets
`<component>-allow-metrics` (go-kure/launcher#2077); refuses a layout augmenter a handler cannot
honour; generates the applications; checks them for two objects with one identity; warns for forced volumes;
and encodes the objects as YAML. The errors name a Component Kind, a Trait Kind or a Policy Kind
(`docs/terms.md`).

`RenderInput.Warn` receives each warning (nil drops them). The package prints nothing and never exits.
`Render` reads no file.

## Loading a package

`Load` reads a kurel package from a file system, in any file layout. `LoadDocuments` reads one stored as YAML
documents, with its data files inline. Both give the same `*Package`. `kurel build` and `kurel validate` use
`Load`.

```go
pkg, err := kurel.Load(ctx, os.DirFS("./hello"))
// pkg.Metadata, pkg.Spec, pkg.Files, pkg.Digest
```

`Digest` identifies the content, as `sha256:<64 hex>` (the format is `docs/kurel/design.md` §9 item 7). It
covers every package document and data file. Comments, key order, block or flow style, the name of the file a
document sits in, and inline against on disk do not change it; the path of a data file does. A number or a boolean
counts as it is written, so `1.5` and `1.50` differ. A date or a time is its text, quoted or not.

- A **package document** is a YAML document with `apiVersion: launcher.gokure.dev/v1alpha1` and kind `Package`,
  `Model`, `Trait` or `ComponentDefinition`, in a `.yaml`, `.yml` or `.json` file. A file that holds one holds
  nothing else. A package holds exactly one `Package`. `PackagePart` and `Schema` are refused: they are not
  supported yet.
- Every other file is a **data file** of at most 1 MiB. `spec.files` holds data files inline, each a string or
  `{base64: ...}`. A path is on disk or inline, never both.
- A file or directory whose name starts with `.` is not part of the package. A symlink or any other special
  file is refused.
- A `ClusterProfile` document stands only in a data file that an example names as its `profile`.
- A `.yaml` file that does not parse is a data file, unless it names `launcher.gokure.dev`.
- In a package document anchors, aliases, merge keys, keys that are not strings, tags of its own, NaN and Inf
  are refused. An unquoted number, boolean or date key counts as a key that is not a string, also in a `Model`
  or `Trait` document, although `model.Load` and `model.LoadTrait` read such a key as its text.
  The `Package` is also decoded strictly: an unknown field is refused, one of an input declaration included,
  and so is `annotations` on a component: the `metadata` trait gives a component its labels and annotations.
  The input declarations of the `Package` are held to their rules (see "Checking values", step 1), so a bad
  one, an image default included, fails the load; `Spec.Inputs` keeps them as written. A document of another kind
  is checked for its group, kind, name and path annotation only; `Expand` reads the rest (see "The package's own
  types"). No expression is evaluated.
- Two documents of one kind and name are refused. The `launcher.gokure.dev/path` annotation of a document
  must be a path inside the package.
- The entries of `spec.checks` have the shape of a model's (`model.Check`). The load keeps them as written;
  `Expand` holds them to the rules.
- An inline `.yaml`, `.yml` or `.json` file is data too: one that holds a package document is refused. So is
  any file, on disk or inline, that writes the `apiVersion` or `kind` of this group through an alias or a merge
  key.
- A file system error ends the load at once. Otherwise the error joins every failure the load found, ordered
  by path and line. A `Package` that fails a check of its YAML is not decoded, so fixing it can show more.

## Checking values

`CheckValues` reports whether what a user gives fits a loaded package. It builds nothing.

```go
err := kurel.CheckValues(ctx, pkg,
    kurel.Values{
        Files: []kurel.ValuesFile{{Name: "values/prod.yaml", Data: data}},
        Set:   []string{"replicas=3"},
    },
    kurel.ProfileSource{Name: "production.yaml", Profile: profile}, // a nil Profile is the empty profile
)
```

It holds, in this order:

1. The input declarations of the package to the rules of a model's inputs, in the same words. Settings groups and
   features are read as a model reads them: a feature is switched by `enabled`, as in
   `--set database.enabled=true`. An input cannot be named `facts`, `presets` or `secrets`, which are keys of the
   values. A package input may also have the type `image` (below); a model input may not. `Load` holds the same
   rules, so this step refuses only a `Package` built by hand. A `default` has the type its input states, and
   for an `integer` is inside the 64-bit range.
2. Each values file: a mapping or nothing, one document, at most 1 MiB, at most 10000 keys in one mapping at any
   depth, no anchors, aliases or merge keys (as in a package document), no NaN or Inf. The key and alias rules
   bound the time to read a file: the YAML library compares every pair of keys of a mapping, again for each
   alias of it. A date or a time is its text, quoted or not, and so is a number or boolean key. Every other key is
   refused: one with a tag, a null, a mapping or a list, as are two keys of one text. A path is at most 4096
   bytes, the keys from the top and one for each level, lists included: a check writes the path of every value.
3. The files and then each `Set` entry, merged. The key `presets` is refused: not supported yet.
4. The facts of the values: a well-known name or `facts.custom.<name>`, a non-empty string, and none that the
   profile states, even with the same value. Then the key `secrets` (below, "Secrets"): each name a `secret` trait
   of the package declares, each entry a mapping of `store`, `secretName`, `remoteKey` and `properties`.
5. The merged values to the declarations and `spec.exclusive`, as `oam.ValidateInputValues` does. A default
   written on an object applies only while nobody writes that object: writing one key of it drops the
   whole default. Put the default on each field to keep it. An image input is the exception: see below.

### Image inputs

An input of `type: image` holds one container image as the parts `registry`, `repository`, `tag` and `digest`.
It states `type`, `default`, `required` and `description` only. A default is a map of parts and a whole image:
a `repository`, and a `tag` or a `digest`.

- An expression reads each part, `null` where unset, and `ref`, the reference the parts compose. A value may
  not write `ref`.
- A value is a map, merged part by part over the default, or one string, which replaces every part: nothing of
  the default stays, and a later `null` does not bring a default part back. `--set image=nginx:1.27` gives the
  string, `--set image.tag=1.28` one part.
- A string is split as written. No registry, `library/` prefix or `latest` tag is added.
- A new `tag` written without a `digest` is refused where a digest is still in force from the default, an earlier
  file or a whole string: the digest would decide the image, not the tag. All `Set` entries together count as one
  file, so `--set image=nginx@<digest>` followed by `--set image.tag=2` is refused too.
- An optional image with no default is `null` until a value gives it, so test `inputs.image != null`.
- A part that does not exist (`inputs.image.tga`) is refused where an expression is evaluated, not at load.

The registry part is the host the policy limit `allowedRegistries` reads at a build; an image with no registry
counts as `docker.io`.

The merge and `--set` rules are `docs/kurel/design.md` §4. The first failure is returned. A file that is not read is
named, with the line where one is known. Any other refusal names the path and, where a file or a `Set` entry wrote
it, which one; a group inside an object names none. No refusal prints a value the user gave, which may be a
credential written in the wrong place (go-kure/launcher#1878), with one exception: a refused change of a stated fact
prints both values.

## Inspecting a package

`Inspect` reports what a package author should look at and no build says. It builds nothing and reads no values.

```go
findings, err := kurel.Inspect(ctx, pkg)
```

A `Finding` has a `Path`, a `Text` and `Error`, which is false for a warning. It reports:

- as an error, each `.yaml`, `.yml` or `.json` file, on disk or inline, that is no package document and that none
  names. A document names a data file as a `values` or `profile` path of an example, as `files['<path>']` or
  `filesBase64['<path>']` in an expression, or as the `spec.schema.crd` of a `ComponentDefinition`;
- as a warning, a component whose text `properties.image` reads no input of `type: image`;
- as a warning, a component whose written `name` does not read `self.name`.

Neither warning is given for a text that reads a local, another component, its loop variable or `inputs` whole:
the text does not say where the value comes from. An image written in a trait or inside a `Model` is not looked
at. A package whose documents or expressions do not compile is refused.

## Expanding a package

`Expand` turns a loaded package and its values into an OAM Application. It builds no objects.

```go
t := kurel.NewBuiltinTransformer()
exp, err := kurel.Expand(ctx, t, pkg, "shop", "apps", values, profile)
// exp.Application, which t.Transform takes
```

The caller gives the Transformer, with its kinds registered and declared, and both names: the name a DNS-1123
subdomain, the namespace a DNS-1123 label. In this order:

1. The input declarations are checked, the package's own types are registered (below), every expression is
   compiled and `spec.policies` is read, all before the values. A policy is a `dependency` with a name of its own, a DNS-1123 subdomain, and `rules` that name
   components by `id`. An expression reads `inputs.*`, `locals.*`, the loop variable, `self.name`
   (the application name), `self.namespace`, `self.package.name`, `self.package.version`, the outputs of
   another component without `forEach` (and, in a component's traits, its own), the data files of the
   package (below), the name of a Secret as `secrets.<name>.name` (below), and it asks the Cluster Profile through
   the four `platform.` functions (below). The
   reads order the locals and the components (`pkg/oam/model/README.md`, "Reads and order in a package").
2. The values are checked as `CheckValues` does.
3. The locals that read no component, then `spec.checks`, each failing one reported on its own line, then
   the other locals and the components, each after what it reads and otherwise in document order. The
   Application lists the components by `id`, those of one `forEach` in the order of the list, wherever the
   package writes them. A component
   whose `when` is false is left out. A component that states no name takes
   `<name>-<id>`; each name is a DNS-1123 subdomain that no other component has. The name of a component with
   `forEach` must read the loop variable, and not a variable of the same name that a comprehension or
   `cel.bind` binds: one without it, or with no name, is refused when compiled. So is a loop variable named
   `files`, `filesBase64` or `platform`.
4. In the policies, each id becomes the names of its components: every one of a `forEach` entry, and none of a
   switched-off one, whose rule or policy goes when nothing is left of it. Where one component reads another,
   `Expand` adds a `dependency` policy after the package's own that states those reads, named `reads`, or
   `reads-2` and so on where the package takes the name. So a read gives the same ordered groups as a written
   rule, and the Transformer needs the `dependency` policy handler for a package with a read. A written rule
   that would reverse a read is refused, naming both. `Transform` orders what else the policies say, and
   refuses a cycle among them.

**The package's own types.** A `ComponentDefinition` document declares a component type
(`pkg/oam/definition/README.md`), a `Model` or `Trait` document one of the types of `pkg/oam/model/README.md`.
`Expand`, `Images` and `Build` register them on the Transformer, the definitions first; a document registers
after the documents it names, whatever file holds it, and documents that name each other in a cycle are refused.

- The CRD of a definition is a data file of the package, on disk or in `spec.files`. `spec.schema.crd` is its
  path from the package root, wherever the definition stands.
- A component names such a type by its identity, `name@version`, as every type in a package: a definition's
  is `<kind>.<group>@<version>` of what it emits, its kind in lower case.
- A type with the identity of a built-in or of a shipped type is refused, and so is one with the name of a
  shipped definition. A model whose short name is a built-in's is taken: the short name then names two
  types, and a reference by it is refused as ambiguous.
- A refusal names the document by its file and the line it starts at. The loader of its kind reads a
  rewritten copy of it, and the refusal says so: any other line it gives counts in that copy, not in the
  file.
- The objects of such a type are checked as any other object of a package build.
- Use a fresh Transformer for each package. A second call on one, for a package with such documents, is
  refused; an error of such a package can leave the Transformer with some of its types.
- The hints of a definition are warnings, at the name of its type.
- `CheckValues` and `InputImages` register nothing, so they pass a package whose own document `Expand` refuses.

**Peers of a `networkpolicy` trait.** A peer written `component: <id>` names an entry of `spec.components`, and
`Expand` turns it into the names of the components the entry gave, one peer each; `Transform` then writes their
selectors (`pkg/oam/builtin/traits/README.md`). An unknown id is refused. Where the entry gave none, the peer is
left out, and a rule left with no peer is left out with it, so it never allows every source or destination; the
rule list stays, so the policy still isolates that direction. `Expansion.Omitted` lists what was left out, equal
lines once. A peer adds no order between components.

**Data files.** `files['conf/nginx.conf']` is the text of a data file of the package, and
`filesBase64['conf/nginx.conf']` its bytes, base64-encoded. The path is written as a literal and the two maps are
used in no other way, so a path that names no data file is refused when the package is compiled. A file is binary
where its bytes are not UTF-8, on disk and inline alike; `files` refuses a binary file. A file is never
evaluated. A hole that is one such read and nothing else gives the whole file. A read
inside a larger expression or in text, or taken from a local, is held to the bound of every value, 1,000,000
bytes, which a data file (at most 1 MiB) and its base64 form can pass.

**Questions to the platform.** `profile` is the cluster; with no `Profile` it states nothing, and the only facts are
those of the values.

| Function | Answer |
| --- | --- |
| `platform.hasAPI('<group>[/<version>[/<Kind>]]')` | Whether the profile serves the API. A kind is answered as `ClusterProfileSpec.ServesAPI` does; a group or group/version is true when something under it is served. A profile does not list a kind that the API server serves alone, such as `apps/v1/Deployment`, so the answer for one is false, unless `apis` lists it, its group or its group/version, or the type of a class has its group and version. NetworkPolicy is one a profile can list, and it counts only with its exact entry. |
| `platform.hasClass('<API kind>'[, '<alias>'])` | Whether the profile has a class of the type, with an alias one that serves it. A default that would stand in does not count. |
| `platform.domain('<alias>'[, '<default>'])` | The domain of the Gateway or IngressClass class that takes the alias: its `preferred` wildcard, or its only one, without `*.`. An alias that no class serves gives the default of the call or the error (an `oam.ErrMissingClass`), never the default class. Where an IngressClass and a Gateway both serve the alias, the default route class picks the type; with none the question fails, also where the call gives a default. The first argument may also be an input of type `class` whose `of` holds only those two, written with dots (`inputs.a.b`, not `inputs.a['b']`); an optional one that no value and no `default` sets takes the default class. A settings group that nobody wrote reads its defaults. A read below another object that is still absent once the defaults are filled in, or at a key that an open map does not hold, fails. |
| `platform.fact('<name>'[, '<default>'])` | The fact from the profile, or from the values where the profile does not state it. A custom fact is `custom/<name>`. The build report lists a fact as stated, so a fact is no place for the value of a secret. |

A `domain` or a `fact` that the platform does not have fails the build, unless the call gives a default; `||` and
`&&` pass over that failure where the other side decides the result. Every argument but the
input of `domain` is a literal string. A class type, an alias or a well-known fact name that does not exist is refused
when the package is compiled; a `custom/` name is taken as written, and an API is held to its form only, so a mistyped
group answers false.

**Secrets.** A package declares a secret with a `secret` trait on the component that reads it
(`docs/kurel/design.md` §7). No package and no values file holds a secret value.

- `name` is plain text and `optional` is `true` or `false` as written, so the secrets of a package are known
  before any value. A package does not write `store`, `secretName`, `remoteKey` or `properties`: `CheckValues` and
  `Expand` refuse each and name the values key that does. `Load` holds none of these rules.
- The values say where one application's secret lives, under `secrets.<name>`: `store`, `secretName`,
  `remoteKey`, and `properties`, a map of the secret's keys to their names in the store. They reach every trait of
  that name. Refused, naming the file or the `--set` entry: a name no trait declares, another field, a value that
  is no non-empty string, and a property of a key the secret does not declare.
- `secrets.<name>.name` in an expression is the name of the Secret, the values' `secretName` or
  `<application>-<name>`. Nothing else of `secrets` is read. A name with a hyphen is written in backticks:
  ``secrets.`oidc-client`.name``. The name is known whether or not the component that declares the secret is built.
- A secret that every declaration marks `optional` is built only when the values name it, with an empty entry
  (`smtp: {}`) or with settings; `smtp: null` does not name it. Unnamed, it has no name, and its read is `null`
  as an optional input nobody wrote is.
- A key under `properties` is one a trait of the name declares, a trait that a `when` switches off included;
  the property of a key that only such a trait declares says nothing. Where a trait computes its keys,
  `CheckValues` refuses none, and a build that keeps a trait of the name refuses one that no built or
  plain-text key matches.
- What a person has to provide comes from the build, not from `Expand`: `TransformWithPolicy` on
  `exp.Application` returns it as `PolicyResult.Secrets`. An optional secret the values do not name is
  not built and not listed.

**Warnings.** `exp.Warnings` names, by path and sorted, each declared input or object field that no expression
of the package reads, such as `inputs.database.size`; only the topmost of an unread part is named. Every
expression counts, those of a switched-off component too. A field passed on inside a whole object is read, and
so is every field of an object that is indexed or searched with `in`, even by a literal key
(`inputs.db['name']`). The items of a list and the values of a map are not looked at, and the switch of a
feature is never named. A key that holds a dot or `[` is written quoted in brackets, `inputs.db["tls.name"]`.
A warning fails nothing and quotes no value.

A failed expression prints no value of an input and no content of a data file. Some refusals are not held to
that (go-kure/launcher#2131). Asking a component without `forEach` for its outputs can fail in words that quote
what a property holds: its kind's own refusal, or that of an invalid `objectName`, label or annotation, or of a
generated name for a component whose type is a model. And a refusal of a read of an output can list the output keys
that the component declares, which can hold a volume name.

A package gives at most 50 components (`model.MaxComponents`), and at least one. A component whose type is a
model is lowered later, by `Transform`, under that build's own limits. `Expand` has no limit over the whole
expansion: each expression has its own cost limit, and a done `ctx` stops a comprehension of the package at its
next check, every 100 steps, so a service that expands packages it does not trust sets a deadline. Where the type
of a component without `forEach` is a model with outputs, `Expand` also renders that model to learn them, under
the model build's own time limit and not under `ctx`.

## Building a package

`Build` turns a loaded package into objects, YAML and a report.

```go
res, err := kurel.Build(ctx, kurel.BuildInput{
    Package: pkg,
    Name:    "shop",
    Values:  values,
    Profile: kurel.ProfileSource{Name: "production.yaml", Profile: profile},
    // Namespace "" is "default", Domain "" is kurel's label domain
})
// res.Objects, res.YAML, res.Report
```

It expands the package as `Expand` does, with every built-in handler and the shipped types registered, and runs
the pipeline of `Render` as a package build: it refuses a `url` to fetch, the Helm kinds and Flux's Helm
objects, a namespaced object of another namespace or of none, an API the profile does not serve, and the
`<domain>/tier` annotation (`pkg/oam/README.md`, "Package build refusals"). An error gives no result.
`kurel build` and `kurel validate` call `Build`. A caller with kinds of its own uses `Expand` and its own
pipeline.

**Host access.** `Build` and `Render` take their environment policy from the profile's `spec.policy`: each of
`allowHostNetwork`, `allowPrivileged`, `allowHostPID`, `allowHostIPC` and `allowHostPathVolumes` allows what the
`oam.EnvironmentPolicy` method of its name allows, and is false when not written. A refusal for want of one names
the field: "(a platform file allows it with spec.policy.allowHostNetwork: true)". Nothing else of the policy
interface is read from the profile yet. A package cannot set them, and neither can a values file. They hold what
the build reads, not the pods a controller or Flux makes later on the cluster: a custom resource written as it
is can ask for the host network (go-kure/launcher#2246). Nor do they judge what a CSI or FlexVolume driver
reaches on the node. A trait's refusal over a chart with `secretValues` is withheld whole and names no field:
render with placeholder values in `values` to read it.

**Order.** The objects come in the order of `docs/kurel/design.md` §9 item 6: by dependency level, within a
level by component `id`, wherever the package writes its components.

**Same bytes.** The same input gives the same output, with one exception: the YAML library does not order all
keys that hold digits consistently, such as `x001`, `x00a` and `x01`, or two keys with digit runs of 19 digits
or more. Where one mapping of an object, such as the data of a ConfigMap or the annotations of a workload, has
such keys, they can be written in another order on another build (go-kure/launcher#2131).

A model render has a wall-clock limit and a `cronjob` with a `timeZone` is checked against the host's time zone
database: either can fail a build on one host, neither changes the bytes of one that passes. `ctx` stops a
build as it stops `Expand` and as `oam.TransformContext.Cancellation` stops a transform.

**Restart on change.** A Deployment, StatefulSet or DaemonSet that reads a ConfigMap or Secret of the same
build gets `checksum/<object name>` on its pod template (`docs/kurel/design.md` §8.4), so a changed value
restarts its pods (not under `OnDelete`, and not while a rollout is paused or partitioned). A
`kubernetes.io/service-account-token` Secret is the exception: the cluster fills it, so it is not hashed. The annotation is an
unsalted SHA-256 of all the values the object holds under `data` and `binaryData`, a Secret's `stringData` taking
the place of `data` under one key: whoever can read the workload can test guesses at a Secret's values against it. A value that can be guessed belongs in a `secret` trait, with no component of the package writing that
Secret: it is then filled outside the build and never hashed.

**The report** (`BuildReport`) holds the components built, by `id`, those of one `forEach` in list order, each
with the `when` and `forEach` its entry declares and what they read, each component with the traits of its entry
that have a `when`, added or left out, and the entries that gave none; in `Checks` the package's `spec.checks`, all
of which held, those inside its own `Model` and `Trait` documents not among them; in `Features` each feature of the
package, on or off, with the values file or `--set` path that wrote its `enabled`, else `default`; the class each class
property got; in `Objects` each object as it is applied, the members of a `kind: List` in place of the list, and their
API kinds; in `Hosts` the host names the `ingress` and `httproute` routes answer on, by component (the
`PolicyResult.Hosts` of a pipeline a consumer runs itself also takes those of its own `RouteClaimer`); the Secrets or
store keys to fill, each with the components that declare it; in `UnrestartedSecrets` each Secret whose change restarts no pod of a workload that reads it,
with those workloads, and every `secret` trait's Secret that the build does not write or does not hash; in `ReadsEachRun` the Jobs and CronJobs that read a
ConfigMap or Secret, which read the current content at each run; the generated
NetworkPolicies and peers left out; and the warnings. No field is a copy of the
values given, but for whether a feature is on, the answer to a fact that a values file or a `--set` path states and
what a condition read: `ValueSources` names the
values files and the paths set. A field that the package writes from an input can include that input's value: a name, a secret's
description, a class alias, a warning that quotes a property. The `When` and `ForEach` of an entry are its expressions
as the package writes them, so a value written into one of those is in the report. A fact is listed as stated, so it is
no place for a secret.

**What a condition read** (`Reads`, a `ConditionRead` each: a name and the value as it prints) is each `inputs.` and
`locals.` name the text of a `when` or `forEach.in` holds, a member as it is selected (`locals.cfg.enabled`), and
each platform question it ran to, with what the call gave, a default of the call included (`Questions` says whether
the platform had an answer), or `(none)` where it gave nothing. A boolean, a number,
an `enum` value, a class alias and a platform answer, a domain or a fact included, are shown; a value that is null or
absent is `not set`; a list or a map gives its number of entries; every other text, a local's included, is `(text)` or
`(empty text)`. A secret given as a number or a boolean is shown. Reads of `self` and of `components` are not listed.

`Questions` lists what the expressions asked the platform, each question once, by function and then by what it
named: the function, its arguments without a default, the answer, whether the platform had one, and for a fact
who states it. A question that no expression ran to, such as one behind a condition that was false, is not
listed.

**Secrets in the output.** The YAML and the objects hold, in clear form, what the package or its values give a
`secret` component or an s3-access `credentials.values`. A refusal of one of those quotes no value; another
refusal after the expansion can quote what a property holds (go-kure/launcher#2131).

## Describing a package

`Describe` reads what a loaded package declares. It lists the choices, secrets and questions a build can meet; it
does not say whether a build succeeds. Only a build is the authority. A `Refusal` is conditional: what a build says
if it needs the thing. It takes no values and runs no expression.

```go
d, err := kurel.Describe(ctx, kurel.DescribeInput{
    Package: pkg,
    Name:    "shop", // "" is written {name}
    Profile: kurel.ProfileSource{Name: "production.yaml", Profile: profile},
    // Namespace "" is written {namespace}
})
```

It returns the inputs as declared, with each feature's default state, and the exclusive groups; the images of
the image inputs that have a default; the class inputs and class properties with the aliases each can come to;
the entries and traits under a `when` or a `forEach`; the secrets with their keys, Secret names and store
keys; the platform questions; the documents of the package and their files; and the warnings. It uses the
built-in handlers and the shipped types. It refuses a package whose inputs or own documents a build refuses,
whose secret traits do not write their names as plain text, whose expressions do not compile, or whose written
`classType` of `expose` is no legal value, and with a `Name` one with a secret that makes no valid Secret name from
it. It runs no `check` and no other check of a component or trait.

- **Without a profile** no class is chosen and no question answered, and a secret has the key that a store
  with no pattern takes, `<name>/<secret>`. This differs from `Build`, to which no profile is the
  empty one.
- **With a profile**, each alias has the class it gets, or what a build says if it refuses it, the class's host
  names, and for an `expose` trait on an Ingress the zones of the ClusterIssuer that signs for it. Each question
  has its answer, or what a failing call says. A secret has the default store and the key in it.
- **A class property** is listed where a component or trait writes it, where its type declares it in an object
  that is there, and inside an object that one expression writes. An object that nothing writes is there where its
  default gives it, and directly in `properties` where it declares fields and is not required, as a `Model`'s
  settings group is. A property not written takes its declared default, as does one whose expression comes to
  nothing. An expression is bounded in the three shapes of `model.Package.Possible`; any other is given with
  `Bounded` false and every alias the property takes. A computed `classType` leaves both route types, so a choice
  is the one among both.
- **Not listed:** a class named by a plain string property; an alias that the default of an enclosing object gives
  a field whose own `enum` does not allow it; the class properties and images that a `Model`, a `Trait` or a
  built-in uses inside itself; and anything of the policies and examples.
- A package that `Describe` accepts can still fail to build: a condition is not judged, a value is not checked,
  and two declarations of one secret are not compared.

## Listing images

`InputImages` and `Images` list the container images a package uses, with the values and profile a caller
gives. Each reference is listed once, the list sorted by reference.

```go
images, err := kurel.InputImages(ctx, pkg, values, profile)
images, err = kurel.Images(ctx, t, pkg, "shop", "apps", values, profile)
// each Image: Reference, the image inputs in Inputs, and in Models the components whose type chose it
```

`InputImages` lists what the image inputs give. It builds nothing and holds the values as `CheckValues` does.
An input is listed whether or not a component reads it; an optional one that neither a value nor a default
supplies is not.

`Images` adds the image a component's type chooses for a component that names none: `postgresql` takes
`ghcr.io/cloudnative-pg/postgresql:<version>` where `imageName` is not written. It expands the package, so it
takes the arguments of `Expand`, leaves out a component that `when` switches off, names a `forEach` component by
its `id`, and fails where `Expand` fails. It builds no objects. It takes no policy, so it does not judge whether
a build's policy accepts an image; where the image comes from `version`, it refuses a `version` that forms no
image reference.

Neither lists an image a component writes itself, such as a literal `image` property: take an image from an
`image` input to have it listed. Also not listed are an image a component's model or definition uses inside
itself, and one an operator chooses on the cluster.

## What it must not do

Read the host's files on its own (`Load` reads the file system it is given), or import `pkg/cmd`. `TestKurelLibraryImportRule` in `architecture_map_test.go` holds the rule: this package
imports `pkg/oam`, the built-ins under it, `pkg/errors` and `pkg/internal/register`, which imports
no more than the first three.

## Tests

The end-to-end tests of the library live here and call `NewBuiltinTransformer` and `Render` (through the
helpers in `build_helpers_test.go`), not the command. `TestFixtures` builds every directory under
`testdata/` that holds an `app.yaml` and compares the output with its `expected.yaml`
(`UPDATE_GOLDEN=1 go test ./pkg/kurel -run TestFixtures` rewrites them). The architecture-rule tests (type
identity, naming, object ownership, the kind lists) sit here too, and so do the tests of the shipped
workload, datastore and s3-access models that build one application document. The tests of flags, files,
exit codes and output destinations stay in `pkg/cmd/kurel`. `load_test.go` tests `Load` and `LoadDocuments` on packages built in
memory and on `examples/hello-web` and `examples/notes`; `digest_test.go` tests the digest,
`values_test.go` tests `CheckValues`, `engine_test.go` tests `Expand`, `build_test.go` tests `Build`,
`describe_test.go` tests `Describe` and `image_list_test.go` tests `InputImages` and `Images`.

`conformance_test.go` is the conformance suite of `Build`. Each directory of `testdata/conformance` is one build: a
`case.yaml` names the package, the install name and namespace, the profile and the values files, with paths
relative to that directory, and `expected.yaml` or `error.txt` holds the output or the refusal. A `case.yaml` without
a namespace fails the test. A new case is a new directory, and `UPDATE_GOLDEN=1 go test ./pkg/kurel -run TestConformance` writes its result for review. Every case
is built twice, with a default HTTP transport that refuses each request. A case with `expect` also has to meet a
hand-written expectation of `testdata/reference` by behaviour, so an output that misses it cannot be recorded as a
pass. The four cases build the two example packages on the two example profiles.
