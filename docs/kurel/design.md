# Design: kurel, the package format and the command-line tool

This page is the design of kurel's package format and of `kurel build`. Not all of it is built:
`kurel build` and `kurel validate` take the package format, and §12.1 says what is built. A pull request
that builds a part of this design, or that settles or changes a line of it, updates this page in the
same pull request. Epic: go-kure/launcher#1723.

The rule behind every feature: **a feature either removes work from the package author or prevents a
real mistake.** A line marked "To settle in the build" is decided in the pull request that builds it,
against the code.

---

## 1. Purpose and scope

kurel turns three things into plain Kubernetes YAML, and does nothing else:

```
package (what the application is)  ─┐
values  (what this user wants)     ─┼─►  kurel build  ─►  YAML on stdout
platform file (what the cluster    ─┘
               offers)
```

A user runs `kurel build ./shop --values prod.yaml --profile cluster.yaml | kubectl apply -f -`.
The same build is a Go library, so a platform service that deploys packages gets the same output as
the command.

**In scope**

| Goal | What it means |
|---|---|
| YAML out, nothing else | The output is a stream of Kubernetes objects. kurel never applies them. |
| Deterministic | The same package, values, platform file, name and namespace give the same bytes. |
| As flexible as a Helm chart, with less to learn | Typed inputs, features switched on and off (`enabled`), objects switched on and off (`when`), one object per list entry (`forEach`), reusable parts (models), one expression language. |
| Portable | A package names a need with an alias from launcher's fixed list (`fast` storage, `public` exposure). The platform file says which real class of this cluster serves each alias. |
| Restarts on change | A workload restarts when a ConfigMap or Secret it reads changes, with no author work where kurel can see the content (§8.4). |

**Out of scope**

| Not in kurel | Why |
|---|---|
| Helm charts, in any form | kurel is a package format of its own. Somebody who wants a chart uses Helm. A package build refuses every kind that renders or installs a chart (§9). |
| Cluster or network access during a build | A build that reads something outside its inputs is not repeatable. |
| Applying, waiting, hooks, release history, rollback | That is the job of `kubectl`, a GitOps engine or a platform service. |
| Generated passwords, keys and certificates | The user provides the secret outside kurel, in a secret store or as a Secret (§7). |
| Options outside the values | Everything a user chooses is a value. The command has no option that changes what is built, except the application name, the namespace and the platform file. |
| Templates inside values (Helm `tpl`) | A value is data. It is never evaluated. |

---

## 2. Words

kurel uses launcher's names.

| Name | What it is | Example |
|---|---|---|
| **OAM Application** | The document that lists components, traits and policies. It is the engine's own input format. | `kind: Application` |
| **OAM Component**, **Component Kind** | One entry of that list, which becomes one or more Kubernetes objects; and its type, the `type:` key, written with its version. | `type: webservice@v1` |
| **Go Component**, **Go Trait**, **Go Policy** | A kind written in Go inside launcher. | `webservice`, `expose` |
| **Component Model** | A Component Kind written as data: a YAML document with inputs and a list of components. It is the unit of reuse, like a subchart. | `kind: Model` |
| **Trait Model** | A Trait Kind written as data. The counterpart of a Component Model. | `kind: Trait` |
| **Component Definition** | A base kind declared as data by naming one CRD. | `kind: ComponentDefinition` |
| **Base** / **Composite Component** | One Kubernetes kind with its full spec / built from other components. | `deployment` / `webservice` |
| **Trait**, **Trait Kind** | A behaviour added to a component (exposure, scaling, labels, a volume) and its type. | `- type: expose@v1` |
| **Policy**, **Policy Kind** | An entry in `policies:` and its type. A package has one Policy Kind, the output order of components (§3.6). | `dependency` |
| **Cluster Profile** | The document that says what one cluster offers. A **platform file** is a file that holds one. | `kind: ClusterProfile` |
| **Served API** | An API group, version or kind the cluster accepts and acts on (§5.1). | `cert-manager.io/v1` |
| **Class** | One real instance on the cluster, named by its real name, whose **type** is a full API kind (`group/version/Kind`). The profile lists the classes (§5.1). | `nvme-local`, type `storage.k8s.io/v1/StorageClass` |
| **Alias** | A word from launcher's fixed list that a package or a value writes instead of a real class name. Each class says which aliases it `serves` (§5.1). | `fast`, `public` |
| **Class property** | A trait property, a model property or a package input, of the declared type `type: class`, with the API kinds it takes (`of`). Only a class property is resolved through the profile (§3.3, §6.3). | `class` on `pvc@v1` |
| **Cluster fact** | Something true of the cluster that no object can tell (§5.1). | `clusterName: prod-eu-1` |
| **Domain** | A host name, or a `*.` wildcard, that a Gateway class accepts and an issuer class can prove (§5.1). | `*.apps.example.com` |
| **Feature** | A settings group that can be switched on or off. It declares `enabledByDefault`, and the user switches it with `enabled` (§3.3). | `database`, `metrics` |
| **Preset**, **preset group** | A named set of values the package ships; a group of presets of which the user picks at most one. The value `presets` picks one per group (§3.6). | `presets.size: large` |
| **Package** | One application, ready to build: a `Package` document plus the models and data files it uses. Models and other kinds a package brings are its **package kinds**. | `kind: Package` |
| **Package part** | A document that holds some sections of the `Package` spec, so a large package can be split into files (§3.8). | `kind: PackagePart` |
| **Packed package** | The whole package as one YAML stream, made by `kurel pack` (§3.9). | `shop.kurel.yaml` |
| **Input**, **Values** | A typed parameter a package or model declares; the plain data a user gives for the inputs. | `replicas: 3` |
| **Image input** | An input of the built-in type `image`: registry, repository, tag and digest of one container image (§3.3.1). | `type: image` |
| **Schema** | A named object type a package declares once and uses as the type of several inputs (§3.3.2). | `kind: Schema` |
| **Local**, **Check** | A named expression computed once; a rule over several inputs that must hold (§3.6). | `spec.locals`, `spec.checks` |
| **Vocabulary** | The one table in launcher of every alias, per API kind, and every well-known fact, with its meaning (§5.1). | `pkg/oam/vocabulary.go` |
| **Secret trait** | A trait on a component that says: this component reads a Kubernetes Secret with these keys (§7). | `type: secret@v1` |
| **Platform function** | One of four functions an expression calls to ask the platform file a question (§5.3). | `platform.hasAPI('...')` |
| **Application name** | The name given to one build (`--name`, `self.name`). | `shop` |
| **Inner trait**, **outer trait** | A trait the model author writes inside a model; a trait the package author writes on a model component (§6). | |

---

## 3. The package

### 3.1 Layout: any layout

A package is a directory tree of regular files. No directory name is reserved. Two rules decide what
each file is:

1. **A package document** is a YAML document with `apiVersion: launcher.gokure.dev/v1alpha1` and
   `kind` `Package`, `PackagePart`, `Schema`, `Model`, `Trait` or `ComponentDefinition`. Every file
   that holds one or more of them (separated by `---`) is part of the package. There is exactly one
   `Package`, and no two named package documents share a `kind` and a name: that is a load error (a
   `PackagePart` has no name, and several are allowed, §3.8). The
   package format and the kurel command know this API group and no other.
2. **Every other file is data.** Its content reaches the build only when a package document names
   it by a literal relative path (§3.7). The digest covers every data file (§9 item 7).

```
shop/
├── shop.yaml                    # kind: Package   (any file name)
├── inputs.yaml                  # kind: PackagePart, the inputs only (§3.8)
├── database.yaml                # kind: Model, and a kind: Trait after "---"
├── schemas/db-connection.yaml   # kind: Schema (§3.3.2)
├── conf/nginx.conf              # data, read as files['conf/nginx.conf']
├── examples/prod.yaml           # data: values, named in spec.examples
└── examples/kind-profile.yaml   # kind: ClusterProfile, named in spec.examples
```

Smaller rules, each closing one trap:

- A package document is looked for in `.yaml`, `.yml` and `.json` files only. A file that holds one
  holds nothing else.
- A file or directory whose name starts with `.` is not part of the package, and no inline path may
  hold such a name. A symlink or any other special file is refused.
- A `.yaml` file that does not parse is a data file, unless it names `launcher.gokure.dev`. A file,
  on disk or inline, that writes the `apiVersion` or `kind` of this group through an alias or a merge
  key is refused.
- A `.yaml`, `.yml` or `.json` file that is neither a package document nor named by one is an error
  in `kurel validate`. This catches a model whose `apiVersion` has a typo.
- In a package document anchors, aliases, merge keys, keys that are not strings, tags of its own,
  NaN and Inf are refused, each with its line. A document with an anchor, an alias or a merge key
  gets one error for that, for the first of them, and its other values are judged once it has none.
  Its path annotation is still checked, and the name of a document that is no `Package`; either can
  add more errors. Where such a construct hides what `apiVersion` or `kind` reads as, the document
  gets that error alone.
- The errors of a load are collected and ordered by path and line.
- A `ClusterProfile` document may sit in a package only at a path that an example names (§3.2). It
  is loaded as a profile for that example, never as part of the package. For the digest it is a
  data file (§9 item 7); in a packed file it is an inline file (§3.9).
- The whole package can be one file: a YAML stream with the `Package` and its models, with the data
  files inline (§3.7). That is the form a service that stores documents works with. `kurel pack` and
  `kurel unpack` convert between the two forms (§3.9).

### 3.2 The `Package` document

A package is "a Component Model that can be built on its own, plus a header". It uses the same
engine as a model.

The smallest package:

```yaml {check="snippet"}
apiVersion: launcher.gokure.dev/v1alpha1
kind: Package
metadata:
  name: hello.example.org        # <name>.<domain>; "hello" is the default application name
  version: v1.0.0
spec:
  inputs:
    image:
      type: image                # registry, repository, tag, digest (§3.3.1)
      required: true
  components:
    - id: web
      type: webservice@v1
      properties:
        image: "${ inputs.image.ref }"
        port: 8080
```

`kurel build ./hello --set image=example.org/hello:1.0.0` prints a Deployment, a Service and a
ServiceAccount named `hello-web`.

| Field | Meaning | Also in a Model? |
|---|---|---|
| `metadata.name`, `.version`, `.description` | Identity. The name of every package document is a string that holds no space. The version is `v<major>.<minor>.<patch>`. | yes |
| `spec.inputs`, `spec.exclusive` | Input name to schema (§3.3); groups of inputs of which a user sets at most one, or exactly one (§3.6). | yes |
| `spec.presets` | Groups of named value sets; the value `presets` picks one per group (§3.6). | no |
| `spec.files` | Inline data files (§3.7). | no |
| `spec.locals`, `spec.checks` | Locals are entries with `name` and `expr`, each computed once, in the order their reads need (§3.8); a local may read `components.<id>` (§3.5). Checks are entries with `expr` and `message`, rules that must hold (§3.6). | yes |
| `spec.components` | The components (§3.5). | yes |
| `spec.policies` | `dependency` policies: output order. They name components by `id` (§3.6). | no |
| `spec.examples` | Named example builds: a list of `values` paths, a `profile` path, and an optional `name` and `namespace`. `kurel validate` builds each one. | no |
| `spec.outputs`, `spec.traitsTo` | Names a model publishes; where outer traits go (§6). | model only |

```yaml {check="snippet"}
examples:
  laptop:
    values:
      - examples/laptop.yaml
    profile: examples/kind-profile.yaml
    namespace: shop-dev           # optional; the default is "default"
```

No document has a `celEnv` field any more; §8.3 says why. Classes are aliases (§5.1), a secret is a
trait (§7), and the platform is asked through functions (§5.3), so the `Package` has no
`spec.classes`, `spec.secrets` or `spec.platform`.

A model stays portable: it calls no platform function, carries no `secret` trait and reads no data
file. The package does that and passes the answer down as a property, or puts the `secret` trait on
the model component as an outer trait (§6.2). Loading is strict: an unknown field is an error with
its line.

### 3.3 Inputs

`spec.inputs` is the schema of the package. A value with no declared input is an error. `kurel
validate`, which prints the warnings of its builds, is to warn for a declared input field, at any depth, that no
expression reads; `Expand` returns these warnings with the Application today, one for the topmost
unread field only. A field passed on
inside a whole object is read, and so is every field of an object that is indexed or searched with
`in`. The items of a list and the values of a map are not looked at field by field, and the switch
of a feature is never named.

```yaml {check="snippet"}
inputs:
  image:
    type: image                   # a container image (§3.3.1)
    required: true
    description: The API image
  replicas:
    type: integer
    default: 2
  mode:
    type: string
    default: single
    enum:
      - single
      - ha
  exposure:                       # the user picks a class by its alias
    type: class
    of:
      - gateway.networking.k8s.io/v1/Gateway
      - networking.k8s.io/v1/IngressClass
    default: internal
  api:                            # configuration: always there
    type: object
    properties:
      cpu:
        type: string
        default: 250m
      memory:
        type: string
        default: 512Mi
  database:                       # a feature, off unless the user switches it on
    type: object
    enabledByDefault: false
    properties:
      size:
        type: string
        default: 10Gi
      version:
        type: string
        default: "17"
      instances:
        type: integer
        default: 1
  smtp:                           # a feature with a required field
    type: object
    enabledByDefault: false
    properties:
      host:
        type: string
        required: true            # required only while smtp.enabled is true
      port:
        type: integer
        default: 587
      user:
        type: string              # neither: null unless written
  metrics:                        # a feature, on unless the user switches it off
    type: object
    enabledByDefault: true
    properties:
      port:
        type: integer
        default: 9090
  workers:                        # a repeated thing is a list of objects
    type: array
    default: []                   # the empty list: the one flow form kept
    items:
      type: object
      properties:
        name:
          type: string
          required: true
        replicas:
          type: integer
          default: 1
```

**Rule 1: every field is in exactly one of three states.** The rule holds at every depth, in list
items too, and before any expression runs.

| Declared | The user wrote nothing | In an expression |
|---|---|---|
| `default: <value>` | the default | always a value |
| `required: true` | the build stops: "write smtp.host" | always a value |
| neither | `null` | test with `inputs.smtp.user == null` |

`default` together with `required: true` is refused by `validate`: a field with a default is never
missing, and so is a default that leaves out a `required` field. This rule is built
(`pkg/oam/model/fill.go`, go-kure/launcher#2072). A default also has the type its schema states, and for
an `integer` is inside the 64-bit range, which a value of a values file is held to as well. That is built
(`oam.ValidateInputDefault`, go-kure/launcher#2081). A field that is null only because nobody wrote it
is read by expressions and is not written into a component's properties, so an object passed on
whole adds no `key: null` to an object the target leaves open.

**Rule 2: a group is always there. A group that is a feature declares `enabledByDefault`.** A group
is an input that is an object with declared fields; an object below an input is not one. This rule is
built (`pkg/oam/model/feature.go`, go-kure/launcher#2072).

- `enabledByDefault: false` (off unless switched on) or `true` (on unless switched off) gives the
  group a boolean field `enabled`, which has the default `true` where the feature is on.
- A feature that is off by default and written says which it is: `enabled: true` or
  `enabled: false`, an empty group included. Without it the document check and the build refuse, so
  written settings are never left out in silence.
- A test for the presence of a group (`inputs.<group> == null`, `'field' in inputs.<group>`) is
  refused when the model is registered, since its answer never changes; a model reads
  `inputs.<group>.enabled`.
- What the build does with it:
  1. A `required` field of the group is required only while `enabled` is true. Launcher adds the
     `requiredWhen` itself; that mechanism exists today (`pkg/oam/schema.go`).
  2. A preset may not write `enabled`; only the user's values switch a feature (§3.6).
  3. `kurel describe` lists the group as a feature, on or off by default.
  4. `exclusive` between two features counts the enabled ones (§3.6).
- A read of a field that is required only while `enabled` is true must sit behind
  `inputs.<group>.enabled`. `validate` checks this with the guard rule of §3.5, which accepts four
  places:

  | Guard | Example |
  |---|---|
  | the `when` of the component or trait | `when: "${ inputs.smtp.enabled }"` |
  | the true branch of `? :` | `inputs.smtp.enabled ? inputs.smtp.host : ''` |
  | the right side of `!g \|\|` | `!inputs.smtp.enabled \|\| !inputs.smtp.host.contains(':')` |
  | the right side of `g &&` | `inputs.smtp.enabled && inputs.smtp.host.endsWith('.org')` |

  The test is compared as text, so it is written the same way everywhere.
- `enabled` is reserved: a group without `enabledByDefault` may not declare a field named `enabled`.

The four kinds of group, and what the user writes:

| Group | Declaration | The user wrote nothing | To switch it |
|---|---|---|---|
| `api` | no `enabledByDefault` | always there, defaults | cannot be switched |
| `smtp` | `enabledByDefault: false`, a required `host` | off; `host` is null and not required | `enabled: true` plus `host` |
| `database` | `enabledByDefault: false`, only defaults | off | `enabled: true` |
| `metrics` | `enabledByDefault: true` | on | `enabled: false` |

```yaml {check="snippet"}
# values/prod.yaml
api:
  memory: 1Gi
smtp:
  enabled: true
  host: mail.example.org
database:
  enabled: true
metrics:
  enabled: false
```

With these values `inputs.api` is `cpu: 250m`, `memory: 1Gi`; `inputs.smtp` is `enabled: true`,
`host: mail.example.org`, `port: 587`, `user: null`; `inputs.database` is `enabled: true`,
`size: 10Gi`, `version: "17"`, `instances: 1`. With `smtp.enabled: true` and no `host`, the build
stops with "write smtp.host, smtp is enabled".

**A class input** has the declared type `class` and the API kinds it takes (`of`). Its value is an
alias, never a real class name, so one values file works on every cluster. The alias list comes from
launcher's vocabulary, so the author does not copy it. `kurel validate` checks that the default and
every written value is an alias of one of the kinds, and that an input wired into a class property
takes the same kinds (an `exposure` input in a `pvc` class is an error).

- **A repeated thing is a list with `default: []`.** A loop ranges over a list, never over a map
  (a map has no fixed order).

#### 3.3.1 Container images: the input type `image`

A container image a package chooses comes from an input of the
built-in type `image`. So a reader, `kurel images` (§10) and an update bot see it from the inputs
alone, without building. A built-in model that picks its own image is the exception (below).

```yaml {check="snippet"}
# package
inputs:
  apiImage:
    type: image
    description: The API server
    default:
      registry: registry.example.org
      repository: shop/api
      tag: 2.3.1
  webImage:
    type: image
    default:
      registry: registry.example.org
      repository: shop/web
      tag: 2.3.1
components:
  - id: api
    type: webservice@v1
    properties:
      image: "${ inputs.apiImage.ref }"     # registry.example.org/shop/api:2.3.1
```

| Part | Meaning | Required |
|---|---|---|
| `registry` | Host of the registry, with a port if any | no; without it the image name has no host, and the container runtime's default applies |
| `repository` | The path in the registry, without the host | yes |
| `tag` | The version | one of `tag` and `digest` |
| `digest` | `sha256:...`, or another form the reference parser takes; where both are given the reference carries both, and the runtime uses the digest | |
| `ref` | Read only: `registry/repository:tag@digest`, the parts that are set | computed |

**The user may write either form.** A string is split into the parts when the values are read, and
it replaces every part: a part the string does not hold is unset, never kept from the default
(`mirror/shop/api@sha256:...` over a default `tag: 2.3.1` does not keep the tag), and a later `null`
for such a part does not bring the default back. Only a map merges part by part, so a user can change
only the tag. Where a digest is in force from the default, an earlier values file or a whole string, a
new `tag` written without a `digest` is refused, since the digest would still decide the image (all
`--set` entries together count as one file):

```yaml {check="snippet"}
# values: the whole reference
apiImage: mirror.example.net/shop/api:2.3.2
---
# values: only the tag
apiImage:
  tag: 2.3.2
```

Rules:

- **A default is data, never an expression.** The reference is not composed in the `default`,
  because a default is plain data like every value (§4). The type computes `ref` instead, so the
  composition is written once, in launcher, for every package.
- `kurel validate` warns when a component's `image` property is not read from an `image` input: such
  an image is hidden from `kurel images` and from update bots. A model property fed from
  `inputs.<x>.ref` counts as read from an image input.
- A built-in model that picks its own image (the `postgresql` model, from its `version`) is listed
  by `kurel images` too. Its lines are bare references, such as
  `ghcr.io/cloudnative-pg/postgresql:17`; `-o yaml` names the model and the component as the source
  (§10).
- The policy limit `allowedRegistries` (§5.6) checks the `registry` part.
- **Update bots.** The part names `registry`, `repository` and `tag` are the layout Renovate's Helm
  values manager reads ("a map with `repository` and `tag` keys, plus an optional `registry` key").
  That manager reads files named `values.yaml` by default; for a package, a repository points it at
  the package files with a file pattern. Whether it finds the map below `inputs.<name>.default` is
  not tested (§13). If it does not, a Renovate custom regex manager over `type: image` blocks
  works, and a kurel manager in Renovate is a later option.

#### 3.3.2 Object types used by several inputs: `Schema`

Some objects come back in several inputs: a database connection, a mail server. A package declares
such a type once, as a `Schema` document, and uses its name as the `type` of an input, like a
component uses a Component Kind. This is reuse inside one package:

```yaml {check="snippet"}
apiVersion: launcher.gokure.dev/v1alpha1
kind: Schema
metadata:
  name: db-connection.example.org
  version: v1.0.0
spec:
  type: object
  properties:
    host:
      type: string
      required: true
    port:
      type: integer
      default: 5432
    database:
      type: string
      required: true
---
apiVersion: launcher.gokure.dev/v1alpha1
kind: Package
# metadata as in §3.2
spec:
  inputs:
    mainDatabase:
      type: db-connection.example.org@v1       # always there: its required fields are required
    reportingDatabase:
      type: db-connection.example.org@v1
      enabledByDefault: false                  # this input is a feature; the Schema says nothing about it
```

- A `Schema` holds a schema in the input format of §3.3: defaults, `required`, `enum`, nested
  objects. An input of that type gets all of it.
- **`enabledByDefault` is written on the input, never in a `Schema`**. A
  `Schema` is a shape; whether one input of that shape can be switched off is that input's choice. A
  `Schema` that writes `enabledByDefault` is a load error.
- A `Schema` has no field that names a `secret` trait: a secret trait's name and `secrets.<name>`
  are literals (§7), so such a field could never be used.
- A `Model` may use a package's `Schema` too, so a model and the package that calls it agree on the
  shape.
- **Step 1 is this, and only this.** Later, each only when a real package needs it (§12.3):
  launcher ships well-known schemas in its vocabulary, and a package can use the schemas of another
  package once dependencies between packages exist. Shared schemas and packages are then stored and
  shared as **OCI artifacts in a registry** (§3.9), the same way container images are.

### 3.4 Names

| Object | Name | Example |
|---|---|---|
| A package component | `<application>-<id>` | `shop-api` |
| A part of a model | `<component>-<part>` | `shop-web-app` |
| A part of a Trait Model | `<component>-<part>` | `shop-db-backup` |
| An object a trait creates (`configmap`, `pvc`, `certificate`) | `<component>-<trait name>` | `shop-web-app-config`, `shop-api-uploads` |
| The route objects of an `expose` trait: the HTTPRoute, Ingress or ListenerSet | `<component>`, or `<component>-<name>` for a trait with a `name` | `shop-web-app`, `shop-web-app-admin` |
| The Certificate of an `expose` trait, and its Secret | `<component>-tls`, or `<component>-<name>-tls` for a trait with a `name` | `shop-web-app-tls` |
| A listener of that ListenerSet | the host name, dots as dashes | `shop-example-com` |
| A NetworkPolicy launcher synthesizes for an exposed component (§6.4) | `<component>-allow-ingress-traffic`, as today | `shop-api-allow-ingress-traffic` |
| The CiliumNetworkPolicy for a class that names an entity (§5.1) | `<component>-allow-ingress-entity` | `shop-api-allow-ingress-entity` |

The `configmap`, `secret`, `pvc`, `certificate` and `cilium-networkpolicy` traits follow the
rule for an object a trait creates (built, `pkg/oam/builtin/traits/authored_name.go`), so two
applications whose components have different names and that each write a ConfigMap `config`
do not overwrite each other. A reference writes the whole name.

A component's `name` defaults to `"${ self.name }-<id>"`, where `self.name` is the application name
(`--name`). Two components that ask for one name fail the build. `kurel validate` warns when a name
does not contain `self.name`. Even then the selectors cannot collide, because they also carry the
application (§9 item 9).

### 3.5 Components, conditions and loops

A component has `id`, `type`, and optionally `name`, `when`, `forEach`, `properties` and `traits`. It
has no `annotations` field: labels and annotations on its objects come only from the `metadata`
trait, which reaches every object of the component. (Today a component's annotations are
instructions to launcher itself, read and copied in some places and dropped in others:
`pkg/oam/classify.go`, `service.go`.)

```yaml {check="snippet"}
components:
  - id: db
    type: postgresql@v1
    when: "${ inputs.database.enabled }"       # switched on by a feature
    properties:
      storageSize: "${ inputs.database.size }"
      replicas: "${ inputs.database.instances }"
    traits:
      - type: metadata@v1
        properties:
          annotations:
            shop.example.org/owner: team-shop
      - type: certificate@v1
        when: "${ platform.hasClass('cert-manager.io/v1/ClusterIssuer', 'internal') }"
        properties:
          name: tls
          class: internal
  - id: worker
    name: "${ self.name }-${ string(w.name) }"   # a field of the loop entry is untyped: convert it
    type: worker@v1
    forEach:                                    # one component per list entry
      as: w
      in: "${ inputs.workers }"
    properties:
      image: "${ inputs.image.ref }"
      replicas: "${ w.replicas }"
```

| Rule | Why |
|---|---|
| A component whose `when` is false generates nothing, and its expressions are not evaluated. | A disabled feature cannot fail. |
| **Every trait takes `when`**, with the same rules as a component's. Launcher has it already: `ComponentTrait.When` (`pkg/oam/model/types.go`) and `CarrierTrait.When` (`pkg/oam/model/trait_types.go`). | "A certificate only where cert-manager runs" needs no second component. |
| A component or a local may read `components.<id>.name` (and its outputs) of a conditional component only where that condition holds, in one of the four guard places of §3.3 (the `when`, the true branch of `? :`, the right side of `!g \|\|` or of `g &&`), where the test holds every top-level `&&` term of that `when`, or in the properties of a trait whose `when` passes that test. The terms are compared as CEL parses them, so write them the same way in both places; a component whose own `when` holds a comprehension or a map literal is read by no other entry and no local, under a guard or not; its own traits may read it (`pkg/oam/model/README.md`). | No read of something that is not there. |
| **A read of `components.<id>` orders `<id>` first**. The reading component comes after `<id>` in the output; a local that reads it passes that order on to every component that reads the local. A read cycle is a load error that names each read. | The order follows the reads, so the author never repeats them in a policy. |
| **Inside a component's own traits, `components.<own id>` is readable**: its name and its outputs, such as `components.db.rw_service.name` (`pkg/oam/model/README.md`). Such a read adds no order. An entry with `forEach` reads none. The component is asked for its outputs before its traits are built and again with them, and a build where its traits change its outputs is refused. | A trait does not rebuild the name by hand. |
| A peer named in a traffic rule (§6.4) adds no order. | Two components that talk to each other both ways are no cycle. |
| The loop variable has to be part of the name. No other component can read a looped component. | Names must be unique. |

```yaml {check="snippet"}
# a local read by two components: written once. Each guard holds the when of what it reads.
locals:
  - name: database
    expr: >-
      ${ inputs.database.enabled
         ? {'addr': components.db.rw_service.name + ':5432', 'name': 'app'}
         : (inputs.externalDatabase.enabled
            ? {'addr': inputs.externalDatabase.host + ':' + string(inputs.externalDatabase.port),
               'name': inputs.externalDatabase.database}
            : {'addr': '', 'name': ''}) }
components:
  - id: api
    type: webservice@v1
    properties:
      env:
        - name: DATABASE_ADDR
          value: "${ locals.database.addr }"     # api comes after db: the local reads components.db
        - name: DATABASE_NAME
          value: "${ locals.database.name }"
```

A `>-` block holds one expression on several lines; the result is still exactly one `${ ... }`.
`app` is the database the PostgreSQL operator creates when none is named.

### 3.6 Values that depend on each other

The problem: a user asks for high availability and also leaves `replicas` at 1. A package has four
tools for this. Use the first that fits; the check is the last resort.

**Tool 1: make the bad combination impossible to write, and derive the rest.** The user answers one
question; the package computes what follows from it. `replicas` is then not an input at all.

```yaml {check="snippet"}
inputs:
  mode:
    type: string
    default: single
    enum:
      - single
      - ha
locals:
  - name: replicas
    expr: "${ inputs.mode == 'ha' ? 3 : 1 }"       # "if ha then 3, otherwise 1"
components:
  - id: web
    type: webservice@v1
    properties:
      replicas: "${ locals.replicas }"
```

With more answers a lookup table reads better: `"${ {'single': 1, 'ha': 3, 'large': 5}[inputs.mode] }"`.
A true/false input works the same way, `{true: 3, false: 1}[inputs.ha]` (CEL allows true and false
as map keys; not yet run in launcher, §13).

**Tool 2: `exclusive`, for inputs of which at most one, or exactly one, may be set.** It is
launcher's existing shape, a group with `keys` and an optional `required`
(`pkg/oam/schema.go`). An input that only has its default does not count as set
(`pkg/oam/model/types.go`); a feature counts as set when it is enabled.

```yaml {check="snippet"}
exclusive:
  - keys:
      - database
      - externalDatabase
    required: true          # exactly one of the two is enabled
```

**Tool 3: presets, "a file with values that is included when asked for".** A preset is a named set
of ordinary values that the package ships. Presets come in **groups**: each group answers one
question (how big? how available? which extras?), and the user picks at most one preset per group,
with a value, like any other choice. Single values still override a preset.

```yaml {check="snippet"}
spec:
  presets:
    size:                          # group 1: how big
      default: small               # optional; without it the group applies nothing unless picked
      sets:
        small:
          replicas: 1
          database:
            size: 5Gi
        large:
          replicas: 3
          database:
            size: 50Gi
    availability:                  # group 2: unrelated to size
      sets:
        single: {}                 # an empty set: the only flow form kept, it means "nothing"
        ha:
          database:
            instances: 3
          spread: true
```

```yaml {check="snippet"}
# values
presets:
  size: large
  availability: ha
database:
  enabled: true
replicas: 5          # still wins over the preset
```

- `presets` is a reserved value name: a map from group name to preset name. Both are checked by the
  schema, so a typo is an error; a package cannot declare an input named `presets`.
- **A preset fills a feature; it never switches one on.** Which features are on is decided first,
  from the user's values and the declared `enabledByDefault` only. A preset that writes `enabled` is
  a load error. A preset path inside a feature that is off is skipped, with a report line:

  ```
  presets  availability=ha   spread: true
                             database.instances: 3   skipped, database is not enabled
  ```

- **Two groups never set the same value.** When the package loads, kurel compares the value paths
  every group can set (`database.size`, `database.instances`, ...). A path that two groups set is a
  load error that names both. So the order in which groups apply does not matter, and no preset can
  silently undo another. Inside one group the presets may of course set the same paths.
- Order: schema defaults, then which features are on (user's values and `enabledByDefault`), then
  the selected preset of each group, then the user's other values, then `exclusive`, the `when`
  conditions and the checks see the result (§4). The `presets` value is read first, from the user's
  values only, so a preset can never select a preset.
- A preset is plain data, checked against the schema when the package loads. `kurel describe` lists
  every group, its presets and their content.
- No command-line option selects a preset; `--set presets.size=large` is an ordinary value.

**Tool 4: a check, for what remains.** A user selects `mode: ha` and leaves the database off. A
check refuses the build with the author's own message:

```yaml {check="snippet"}
checks:
  - expr: "${ inputs.mode != 'ha' || inputs.database.enabled }"
    message: "ha mode needs a database; set database.enabled: true"
```

Each `expr` gives true or false. Checks run after defaults, presets and values are merged, and
before anything is generated. A false result fails the build with the message. **Every check runs,
and the build reports every one that fails**, not only the first. Models and Trait Models get
the same field; there a check reads the inputs, `self` and the locals, and no component
([model README](https://github.com/go-kure/launcher/blob/main/pkg/oam/model/README.md)). The schema alone can relate only sibling fields
(`pkg/oam/schema.go`).

**Order of components: reads first, then the `dependency` policy.** Most order needs no policy: a
component that reads `components.db.name` already comes after `db` (§3.5). The `dependency` policy
adds an order that no read states. It is launcher's existing policy shape
(`pkg/oam/property_validate_authored_test.go`):

```yaml {check="snippet"}
policies:
  - name: order
    type: dependency
    properties:
      rules:
        - component: api     # a component id; api comes after migrate in the output
          dependsOn:
            - migrate
```

- **Output order only, never a wait**. kurel writes YAML and stops.
  `kubectl apply -f -` sends every object at once, so the API's pods may start before the migration
  Job has finished, whatever the order. A package whose component must not start before another is
  done says so in the component itself: the API waits for its schema at startup, or an init
  container waits. A GitOps engine can apply in stages; that is the engine's setting, outside the
  package.
- The order is a promise about the YAML only: a reader, a diff and a tool that applies in stream
  order see it.
- A component that makes nothing in this build (its `when` is false) is dropped from the order, with
  a line in the report; it is never an error.
- A policy that contradicts the reads (a cycle) is a load error that names the reads and the policy.

### 3.7 Files that are not package documents

`files['conf/nginx.conf']` gives the text of that file. The path is a literal, so a missing file is
a load error. A data file is never evaluated. It holds at most 1 MiB, the limit of a ConfigMap, on
disk and inline alike. A path is relative, with no `.` or `..` element and no control character. An
inline `.yaml`, `.yml` or `.json` file that holds a package document is refused.

`files` and `filesBase64` are used in no other way than with a literal path, and no `forEach` names its variable
`files`, `filesBase64` or `platform`. A hole that is one read and nothing else gives the whole file. A read inside
a larger expression or in text, or through a local, is a value like any other and holds at most 1,000,000 bytes.

A file is on disk in the package directory, or inline for a package stored as one document. A path
may exist in one of the two places only.

```yaml {check="snippet"}
spec:
  files:
    conf/nginx.conf: |                      # text
      server { listen 8080; }
    img/logo.png:                           # binary
      base64: iVBORw0KGgo=
```

| The file is | `files['<path>']` gives | `filesBase64['<path>']` gives |
|---|---|---|
| Text (valid UTF-8, on disk or inline, an inline `base64:` entry included) | The text | The same bytes, base64-encoded |
| Binary (not UTF-8) | An error at load: "binary file, use filesBase64" | The bytes, base64-encoded |

The base64 read is what a ConfigMap's `binaryData` wants:

```yaml {check="snippet"}
binaryData:
  logo.png: "${ filesBase64['img/logo.png'] }"
```

So a directory package can be flattened into one document and expanded again without loss. Only the
`Package` reads files; a model gets the text as a property.

### 3.8 Splitting a large package: `PackagePart`

Models, Trait Models and Schemas are already documents of their own,
in any file. What still grows is the `Package` itself: many inputs, many presets, many components. A
`PackagePart` document holds any of the `Package`'s spec sections, and the loader merges every part
into the one `Package`. Parts are found by the same rule as every package document (§3.1): no
include list.

```
shop/
├── package.yaml          # kind: Package: metadata, and whatever is not elsewhere
├── inputs.yaml           # kind: PackagePart: spec.inputs, spec.exclusive
├── presets/size.yaml     # kind: PackagePart: spec.presets.size
├── presets/ha.yaml       # kind: PackagePart: spec.presets.availability
├── components/api.yaml   # kind: PackagePart: spec.components (api, its worker)
└── components/web.yaml   # kind: PackagePart: spec.components (web)
```

```yaml {check="snippet"}
# presets/size.yaml
apiVersion: launcher.gokure.dev/v1alpha1
kind: PackagePart
spec:
  presets:
    size:
      default: small
      sets:
        small:
          replicas: 1
        large:
          replicas: 3
```

| Section | How parts merge | Why |
|---|---|---|
| `inputs`, `presets` (per group), `files`, `examples` | By key. A key in two documents is a load error that names both files. | No silent override; the result does not depend on file names. |
| `components`, `locals`, `checks`, `policies`, `exclusive` | Appended. A component `id` or a local `name` in two documents is a load error. | They are lists of named entries. |
| `metadata` | Only in the `Package`. A part has no `metadata` of its own; the path annotation `pack` writes (§3.9) is the one exception. | One identity. |

- **Order never depends on files.** A local may read a local of another part, so locals are
  computed in the order their reads need (a read cycle is a load error), not in document order. The
  output order of components is fixed by §9 item 6: the reads and the declared dependencies, then
  the component `id`. Document order and file paths never count, so moving a component to another part
  or another file never changes the output. A part has no name, so the component `id` is the last
  tie breaker.
- `kurel describe` names, for each input, preset group and component, the file it came from.
- **Alternative not taken:** an explicit `spec.include` list of files. It shows the reader where
  everything is, but it is one more list to keep in step with the directory, and the any-layout rule
  already finds every document.

### 3.9 One directory or one file: `kurel pack` and `kurel unpack`

This is built later, after the package format settles (§12.3). A package exists in two forms with
the same content:

| Form | What it is | How a tool knows it is a kurel package |
|---|---|---|
| Directory | Any layout (§3.1): package documents and data files | It holds exactly one document with `apiVersion: launcher.gokure.dev/v1alpha1`, `kind: Package` |
| Packed file | One YAML stream: the `Package` first, then every other package document. Every data file, example values and example profiles included, sits inline in the `Package`'s `spec.files` (§3.7), byte for byte (an example profile is no document of the stream). Suggested name `<name>.kurel.yaml` | Its first document is that same `Package`; every other document is a launcher package kind |

```
kurel pack ./shop -o shop.kurel.yaml       # directory -> one file
kurel unpack shop.kurel.yaml -o ./shop     # one file  -> directory
```

```yaml {check="snippet"}
# shop.kurel.yaml (shortened)
apiVersion: launcher.gokure.dev/v1alpha1
kind: Package
metadata:
  name: shop.example.org
  version: v1.4.0
  annotations:
    launcher.gokure.dev/path: package.yaml        # where unpack puts it back
spec:
  files:
    conf/nginx.conf: |
      server { listen 8080; }
  # inputs, components ...
---
apiVersion: launcher.gokure.dev/v1alpha1
kind: Model
metadata:
  name: web.example.org
  annotations:
    launcher.gokure.dev/path: models/web.yaml
spec:
  # ...
```

- `pack` writes each document's path as the annotation `launcher.gokure.dev/path`; `unpack` puts the
  document back there, and each inline file at its own path. Documents of one file stay together and
  in order. A packed file with no path annotations unpacks into one file per document, named after the
  kind and name.
- **One digest for both forms** (§9 item 7: every data file, inline or on disk, and every example
  file is a `file` line). So `pack`, then `unpack`, gives the same digest, and a
  service that stores the packed file can compare it with a directory in git.
- **Not an archive, for now.** A `.tar.gz` or zip adds a second format that cannot be read or
  diffed as text, and a packed file already holds binary data as base64 (§3.7). When packages are
  distributed, the form is an **OCI artifact in a registry** with its own media type (§12.3).

---

## 4. Values

A values file is plain YAML. Its top-level keys are the names of inputs, plus three reserved keys:
`presets` (§3.6), `secrets` (§7) and `facts` (§5.1). Values are the only way a user changes what is
built.

**A values file never names a real cluster class.** Where the package offers a class input
(`type: class`, §3.3), the user writes an alias (`exposure: public`), and the platform file says
which real class serves it. The one real class name a values file may write is a secret store, per
secret (§7.2), because which store holds the data is the user's business, not the application's.

```yaml {check="snippet"}
image: registry.example.org/shop:2.3.1     # an image input, written as one string (§3.3.1)
exposure: public                           # a class input: an alias
presets:
  size: large
replicas: 3
database:
  enabled: true                            # a feature switched on
  size: 20Gi
workers:
  - name: mail
  - name: export
    replicas: 2
```

| Rule | Detail |
|---|---|
| Order | Schema default, then which features are on, then the presets picked by the value `presets`, then each `--values` file, then each `--set`. The later one wins. For `facts` there is no order: the values may only add a fact the platform file does not state; a value for a fact the platform file states stops the build (§5.1). |
| Merge | Maps merge key by key. A list or a scalar replaces. An explicit `null` removes the key, so the default applies again. A default written on an object applies only while nobody writes that object: writing one key of it drops the whole default, so put the default on each field to keep it. An image input merges part by part over its default; a string replaces every part, and a later `null` does not bring a default part back (§3.3.1). |
| `--set path=value` | The schema gives the type, so there is one flag and not Helm's four (below). |
| Check | The merged values are checked against the schema, then the checks run, before anything is generated. |
| Plain data | A value is never evaluated. The `secrets` key renames a Secret or a store key (§7); it never holds a secret value. |
| Refusals | A refusal names the path and the file or `--set` path that wrote it (a group inside an object names none), and never prints the value of an input: a credential written in the wrong place would reach a log. A stated fact is the one value printed (§5.1). |
| A file | A mapping or nothing, one document, at most 1 MiB, at most 10000 keys in one mapping at any depth, no anchors, aliases or merge keys, no NaN or Inf. A date or a time, and a number or boolean key, is the text written; a key with a tag, a null, a mapping or a list as a key, and two keys of one text are refused. A path is at most 4096 bytes: the keys from the top and one for each level, lists included. |

`--set` reads its argument by these rules:

- The path ends at the first `=` and splits at every dot; `a.b=1` merges as the map `{a: {b: 1}}`, by the merge
  rule of a file. So a key that holds a dot, such as a label `app.kubernetes.io/name`, cannot be given this way,
  and neither can an element of a list, a list or a whole object: use a values file. A `[` in the path is read as
  the start of a list element, so a key that holds one needs a values file too.
- The declared type reads the text: a string as written, an integer in base 10, a finite decimal number, `true`
  or `false`, a class alias as written. Where several types are declared, integer, number and boolean are tried
  in that order and string last, whatever the order in the declaration.
- In an object with open keys, the value schema types a key; a key with no schema takes a string.
- `x=null` removes the key, and `x=` is the empty string.

---

## 5. The platform file

### 5.1 What a Cluster Profile states

A package is portable only if it says *what it needs* and something else says *what that is on this
cluster*. That something else is the Cluster Profile:

| Layer | Field | Question it answers | Example |
|---|---|---|---|
| Kubernetes release | `kubernetesVersion`, `featureGates` | Which built-in fields may be used? | `"1.35"` |
| Served APIs | `apis`, and the type of every class | Which extra API kinds does the cluster accept and act on? | `postgresql.cnpg.io` |
| Classes | `classes` | Which real instances (StorageClasses, Gateways, issuers, secret stores) does the cluster have, of which API kind, with what settings; which aliases does each serve; which is the default? | `nvme-local` serves `fast` |
| Domains | `hostnames`, `zones` on a class | Which host names can an application be exposed on, and get a certificate for? | `*.example.com` |
| Reloader | `reloader` | Which program restarts pods when a Secret changes, and which annotation does it read? | Stakater Reloader |
| Metrics collector | `metrics` | Where does the program that scrapes metrics connect from? | `vmagent` pods in `monitoring` |
| Cluster facts | `facts` | What is true of this cluster that no object can tell? | `clusterName: prod-eu-1` |
| Policy | `policy` | Which limits and defaults apply to every build for this cluster? (§5.6) | `maxReplicas: 10` |

```yaml {check="snippet"}
apiVersion: launcher.gokure.dev/v1alpha1
kind: ClusterProfile
metadata:
  name: production
spec:
  kubernetesVersion: "1.35"
  apis:                                         # only what no class type covers
    - postgresql.cnpg.io                        # any version, any kind
    - operator.victoriametrics.com/v1beta1/VMServiceScrape   # one kind only
  classes:
    - name: ssd-replicated
      type: storage.k8s.io/v1/StorageClass
      default: true                             # the cluster's default StorageClass
    - name: nvme-local
      type: storage.k8s.io/v1/StorageClass
      serves:
        - fast
    - name: hdd-bulk
      type: storage.k8s.io/v1/StorageClass
      serves:
        - bulk
    - name: cephfs
      type: storage.k8s.io/v1/StorageClass
      serves:
        - shared
    - name: internal
      type: gateway.networking.k8s.io/v1/Gateway
      namespace: gateway-system                 # a Gateway lives in a namespace
      default: true
      serves:
        - internal
      tls: gateway                              # the Gateway's own listener has the certificate
      hostnames:                                # the hostname of each listener
        - "*.apps.example.internal"
    - name: public
      type: gateway.networking.k8s.io/v1/Gateway
      namespace: gateway-system
      serves:
        - public
      tls: listenerSet                          # each application brings its own listener
      hostnames:
        - "*.example.com"
        - shop.example.net
    - name: office-ca
      type: cert-manager.io/v1/ClusterIssuer
      default: true
      serves:
        - internal
    - name: letsencrypt
      type: cert-manager.io/v1/ClusterIssuer
      serves:
        - public
      zones:                                    # the DNS zones the issuer can prove
        - example.com
        - example.net
    - name: vault
      type: external-secrets.io/v1/ClusterSecretStore
      default: true                             # stores have no aliases
      keyPattern: "apps/{namespace}/{name}/{secret}"     # optional (§7)
    - name: vault-team-a
      type: external-secrets.io/v1/ClusterSecretStore
  reloader:
    name: stakater
    annotation: secret.reloader.stakater.com/reload
    value: names
  metrics:                                      # the metrics collector
    trafficFrom:
      - namespace: monitoring
        podSelector:
          matchLabels:
            app.kubernetes.io/name: vmagent
  facts:
    clusterName: prod-eu-1
    environment: production
    region: eu-west
    baseDomain: example.com
    provider: hetzner
    custom:                                     # facts a package author defines
      costCenter: cc-4711
```

**Served APIs.** An entry has one of three precisions: `group`, `group/version` or
`group/version/Kind`. Listing an API means a controller acts on its objects, not only that the CRD
is installed. A Kubernetes kind that the API server alone serves is never listed; a Kubernetes kind
that only an add-on acts on is listed when one does (see "Capabilities that are no CRD" below). Today
the profile has no such field, and what
a component needs is reported but never checked (`pkg/oam/pipeline.go`: "Nothing is enforced").
A tool that writes `apis` from what it found (an installed CRD, a rendered release) writes a promise the
profile owner makes: it may list a found kind where it knows a controller acts on it.

A question less precise than an entry is true when something under it is served:
`platform.hasAPI('postgresql.cnpg.io')` is true on a profile that lists only `postgresql.cnpg.io/v1`,
and so is a question for a group that only the type of a class names
(`ClusterProfileSpec.HasAPI`, go-kure/launcher#2071).

**A class's type is a served API.** It needs no line in `apis`. The objects the build writes for a
class are covered by the API group and version of that class's type:

| The build writes | For a class of type | Covered because |
|---|---|---|
| `ExternalSecret` | `external-secrets.io/v1/ClusterSecretStore` | the same API, `external-secrets.io/v1` |
| `Certificate` | `cert-manager.io/v1/ClusterIssuer` | the same API, `cert-manager.io/v1` |
| `HTTPRoute`, `ListenerSet` | `gateway.networking.k8s.io/v1/Gateway` | the same API, `gateway.networking.k8s.io/v1` |
| `VMServiceScrape` | (no class) | the `apis` line |

The rule is "same API group and version", never a table of words that imply other words. An object
of another version of the group (a `TLSRoute` in `v1alpha2`) still needs its own `apis` line.

**One exception: a kind that only an add-on acts on is never implied.**
`networking.k8s.io/v1/NetworkPolicy` counts only with that exact `group/version/Kind` entry
in `apis`. Nothing else implies it: not a class whose type shares its group and version (an
IngressClass is `networking.k8s.io/v1/IngressClass`), and not a `group` or `group/version` entry
(`networking.k8s.io` or `networking.k8s.io/v1`). Launcher keeps the list of such kinds; the list starts with
`networking.k8s.io/v1/NetworkPolicy`.

| The profile has | NetworkPolicy enforced? |
|---|---|
| a class of type `networking.k8s.io/v1/IngressClass` | no |
| `apis: [networking.k8s.io/v1]` | no |
| `apis: [networking.k8s.io/v1/NetworkPolicy]` | yes |

**Capabilities that are no CRD: the same `apis` list.** Some Kubernetes kinds do nothing unless an add-on acts on them. A NetworkPolicy is the common case: the API
server stores it, and only the network plugin enforces it. Such a kind is listed in `apis` when an
add-on on the cluster acts on it. The profile states what a package can count on, never which plugin
is installed: there is no `networkPlugin` fact.

```yaml {check="snippet"}
# profile of a cluster whose network plugin enforces NetworkPolicies and serves its own kinds
apis:
  - networking.k8s.io/v1/NetworkPolicy   # enforced: an add-on acts on it
  - cilium.io/v2                         # the plugin's own kinds
```

```yaml {check="snippet"}
# profile of a cluster whose network plugin does not enforce NetworkPolicies
apis: []
```

The exact entries follow what the add-on is configured to provide. The same plugin may serve more or
fewer kinds depending on its configuration (for example its chart values), so the entries are written
from that configuration, never from the plugin's name.

**A cluster that does not enforce NetworkPolicies: `spec.networkPolicies`.** A NetworkPolicy the cluster stores and nobody enforces is a false promise of
isolation. So the build never writes one silently. The profile owner states the cluster's case:

```yaml {check="snippet"}
# profile of a dev cluster without NetworkPolicy enforcement
spec:
  apis: []
  networkPolicies: unenforced      # the profile owner accepts that synthesized policies are omitted
```

| The profile has | The build generates a NetworkPolicy | Result |
|---|---|---|
| the exact entry `networking.k8s.io/v1/NetworkPolicy` | any | built as usual |
| `networkPolicies: unenforced` | one launcher synthesizes (§6.4), its CiliumNetworkPolicy for an entity included | omitted; the report lists each with its reason: "shop-api-allow-ingress-traffic omitted: the profile says networkPolicies: unenforced" |
| `networkPolicies: unenforced` | one the author wrote (`networkpolicy` trait, raw YAML) | **build error**: only synthesized policies may be omitted. The author guards the trait with `when: "${ platform.hasAPI('networking.k8s.io/v1/NetworkPolicy') }"` where the policy is optional |
| neither | any | **build error**: "this build generates NetworkPolicies; the profile lists neither networking.k8s.io/v1/NetworkPolicy nor networkPolicies: unenforced" |
| both | | **profile error**: the two keys contradict each other |

- **A package's own requirement wins.** A package that needs enforcement says so in a check:
  `expr: "${ platform.hasAPI('networking.k8s.io/v1/NetworkPolicy') }"`. `unenforced` makes
  `platform.hasAPI` false, so that check fails the build: the profile owner cannot override what an
  application states it needs.
- `kurel profile discover` never states `unenforced`: it cannot see whether a plugin enforces
  policies, and accepting the omission is the profile owner's choice. Its draft holds the line as a
  suggestion, which the owner switches on (§5.5).

**Classes: one list of entries.** A class is one real instance on the cluster, named by its real
name, whose type is a full API kind. That is how Kubernetes already uses the word: a StorageClass and
an IngressClass are objects of an API, each with a name. The profile lists every class once, as an
entry; one list can hold a StorageClass `standard` and an IngressClass `standard`.

| Field of an entry | Meaning |
|---|---|
| `name` | The real name of the instance on the cluster. With `type` (and `namespace` where the kind is namespaced) it is unique. |
| `type` | The full API kind of the instance, `group/version/Kind`. |
| `serves` | The aliases from launcher's list that this class answers. An alias is served by at most one class of each type; two is a load error. An IngressClass and a Gateway may both serve one (below the alias table). |
| `default: true` | The class used where a package writes no class, and where an alias falls back (table below). At most one per set of types that one class property accepts (§6.3). |
| The settings of the type | Only what the type needs beside its name: a Gateway's `namespace`, `tls`, `hostnames`, `preferred` and `trafficFrom`; an IngressClass's `hostnames`, `preferred`, `trafficFrom`, `auth` (external sign-in: `url`, `signinURL`, `responseHeaders`; it works only with the ingress-nginx controller, so it needs `controller`; only `expose` with `allowedGroups` uses it) and `controller` (only `ingress-nginx`; `auth` needs it, and so does `expose` with `redirectTo` or `stripPath` on an IngressClass; without it launcher writes no HTTPS redirect annotation on an Ingress with TLS), all optional except a Gateway's `namespace` and `tls: gateway`; an issuer's `zones`; a store's `keyPattern`; a snapshot class's `copyStorageClass`; a StorageClass's and a snapshot class's `driver`. A StorageClass needs nothing: its name is the value kurel writes. |

**Names are checked when the file is read** (go-kure/launcher#2131). A value that Kubernetes would
refuse in the object it goes to is refused with its path in the file, so it does not wait for the
first application that meets it: a class's `name` (a DNS-1123 subdomain); every `namespace` (a
DNS-1123 label); a `hostnames` entry (`"*"`, or a subdomain, or one behind `*.`); a `zones` entry and
`facts.baseDomain` (a subdomain, without `*.`); the keys and values of a `trafficFrom` entry's
`podSelector.matchLabels`. An IP address is refused where a host name is meant. These checks cover
neither `keyPattern`, which is no name, nor the other facts.

The list has one entry per instance, with its full API kind as `type`. There is no group word of our
own per kind of class:

```yaml {check="snippet"}
classes:
  - name: nvme-local
    type: storage.k8s.io/v1/StorageClass
    serves:
      - fast
  - name: vault
    type: external-secrets.io/v1/ClusterSecretStore
    default: true
```

No key has a dot in it, and the `rendering` wrapper of today's profile is gone: the settings sit in
the entry.

**Aliases: launcher's fixed names.** Two people write about classes, and neither knows the other:

| | Class | Alias |
|---|---|---|
| Who writes it | The platform file (by hand, or `kurel profile discover`) | Launcher, once, for everybody; the package author or the user picks one |
| Its name | The real name on that cluster: anything (`nvme-local`) | A word from the fixed list below (`fast`, `bulk`, `public`) |
| Who connects the two | The `serves` list of the class | |

A package writes only aliases; the platform file says which of its classes serves each one, once per
cluster, for every package. A trait whose class property is not written gets the cluster's
`default`.

```yaml {check="snippet"}
components:
  - id: db
    type: postgresql@v1
    traits:
      - type: pvc@v1
        properties:
          name: data
          size: 20Gi
          class: fast                    # an alias, never a real class name
      - type: pvc@v1
        properties:
          name: backup
          size: 500Gi
          class: bulk
```

**Where the names come from.** Helm charts share
no class names. Every chart takes the cluster's real class name as a value
(`persistence.storageClass`, `ingress.className`, an issuer name in an annotation), and an empty
value means "the cluster's default". So a chart user has to know the cluster's names; kurel moves
that knowledge into the platform file once. What clusters do share are the axes their own names
follow: managed clouds name StorageClasses by speed or price (`standard`, `premium`, `gp3`) and by
access (`-rwo` for one node, `-rwx` for many), and their Gateway classes by reach (`internal`,
`external`). Issuers are commonly named after the CA, with a production and a staging one
(`letsencrypt-prod`, `letsencrypt-staging`). The fixed list follows these axes: `fast` and
`bulk` for speed and price, `shared` for many-node access, `public` and `internal` for reach and for
trust. `local` adds one more: a disk of one node, for an application that keeps its own copies.
`public` is kept over the cloud word `external`, because "external" can mean "outside the
cluster but still private", and the difference matters for the fallback rule.

**The fixed list per API kind, and what happens on a cluster that does not serve an alias.** A
cluster with one StorageClass must still run every package, so an alias about quality falls back to
the default, and so does `local`: an application that keeps its own copies also runs on the default. An alias about what works, or about who can reach the application, never falls back:
guessing there breaks the application or exposes it.

| API kind | Alias | Means | No class of the cluster serves it |
|---|---|---|---|
| `storage.k8s.io/v1/StorageClass` | `fast` | Low latency: databases, queues | The default, with a line in the build report |
| `storage.k8s.io/v1/StorageClass` | `bulk` | Large and cheap, may be slow: backups, media | The default, with a line in the build report |
| `storage.k8s.io/v1/StorageClass` | `local` | On a disk of one node: the pod stays on that node, and the data is lost with the node; for an application that keeps its own copies | The default, with a line in the build report |
| `storage.k8s.io/v1/StorageClass` | `shared` | Mounted by many pods at once. It also sets `accessModes` to ReadWriteMany, unless the author wrote `accessModes`; ReadWriteMany with another alias is an error, "ReadWriteMany needs class shared" | A build error: a single-pod class cannot do it |
| `gateway.networking.k8s.io/v1/Gateway`, `networking.k8s.io/v1/IngressClass` | `public` | Reachable from the internet | A build error: the default might be internal, and the application would be unreachable |
| `gateway.networking.k8s.io/v1/Gateway`, `networking.k8s.io/v1/IngressClass` | `internal` | Reachable only inside the organisation | A build error: the default might be public, and the application would be exposed |
| `cert-manager.io/v1/ClusterIssuer` | `public` | Trusted by browsers | A build error: browsers trust a private CA only where it is installed |
| `cert-manager.io/v1/ClusterIssuer` | `internal` | From the organisation's own CA; an ACME issuer may serve it too, as an internal host can lie in a public DNS zone | The default, with a line in the build report |
| `external-secrets.io/v1/ClusterSecretStore` | (none) | Stores have no aliases: the profile marks one `default: true`, and the user may pick another per secret in the values (§7.2) | |
| `snapshot.storage.k8s.io/v1/VolumeSnapshotClass` | (none) | Snapshot classes have no aliases: the profile marks one `default: true`, a trait may name another, each may name the StorageClass of a backup's copy (`copyStorageClass`), and each may state its storage `driver`, as a StorageClass may. A backup that names none takes the one of the driver of its volume's StorageClass, and the default where no driver is known | |
| any | no class written | The cluster's default for the types the property accepts | A build error only for a trait that cannot work without a class (`certificate`, `expose`), as today |

**One alias for an IngressClass and a Gateway.** A cluster that runs an Ingress controller and a
Gateway names both for `public` and both for `internal`. There is still one default route class over
the two types.

| Written | The class an alias that both serve gives |
|---|---|
| `ingress` | the IngressClass |
| `httproute` | the Gateway |
| `expose`, or any property that takes both types | the one of the default route class's type |
| `expose` with `classType: ingress` or `classType: gateway` | the one of that type |
| `platform.domain('<alias>')` | the domain of the one of the default route class's type |
| no default route class | a build error that names both classes and `classType`; `ingress`, `httproute` and an `expose` with `classType` still build. `platform.domain` is an error, also where the call gives a default |

`classType` names a type, never a class, and chooses for one application. A type that serves the
alias with no class is an error that names the class that does. `platform.domain` takes no type: a
package that sets `classType` writes its host itself where the two classes have different domains.

**The vocabulary is maintained in one place.** One table in launcher (suggested file
`pkg/oam/vocabulary.go`) holds every alias with its API kinds, its meaning and its fallback, and
every well-known fact with its meaning (below). Three things read that table and nothing else:

- `kurel validate` refuses an alias or a well-known fact name that is not in it, and an alias that is
  not listed for the kinds a class property takes;
- the docs page "Vocabulary" is generated from it, so the documentation cannot drift;
- `kurel profile discover` writes its suggested `serves` words and fact lines from it (§5.5).

Adding a name is a launcher pull request that changes the table, and with it the generated page.
Renaming or removing a name after the first stable release needs a new `apiVersion`; before then
nothing is released, so the list can still change freely. The initial list is the table above.

- The values file never names a real class, except a secret store (§7.2). A user picks among aliases where the package offers a
  class input (§3.3); the result is still checked against the list.
- `kurel describe ./shop --profile cluster.yaml` prints every class property and class input with
  the class each alias it may take gets on that profile, by `serves` or by a fallback. With
  `--values` as well, it prints the one class each property gets in this install, and why (§10).

Today the built-in `class` properties are for StorageClasses, ClusterIssuers and the two route classes:
the `pvc`, `certificate` and `expose` traits take `class`, and the engine resolves it against the profile's `classes`
(`pkg/oam/class.go`). The `external-secret` trait names a ClusterSecretStore class by its own name,
as `store`, or takes the default one. A `Model` or `Trait`
document may declare a class input and pass it to `class`, and passes a store name to `store`
through a `string` input (`pkg/oam/model`).

**Exposure and TLS: two modes per Gateway class.** An Ingress holds its host names and the name of
its TLS Secret in the application's namespace. With Gateway API, the platform team runs a Gateway,
usually in a namespace of its own; its **listeners** (one port, protocol and host name each) hold
the certificates, and an application's HTTPRoute only attaches to it. So a `Certificate` written
beside an HTTPRoute is a dead object. The profile decides, per Gateway class, which of two modes is
used; the package is the same in both.

| `tls` on the Gateway class | Who holds the certificate | What kurel writes | The host check (§5.4) |
|---|---|---|---|
| `gateway` | The Gateway's own listener, set up by the platform team | The HTTPRoute; no Certificate | Each host against the class's `hostnames` |
| `listenerSet` | The application: a ListenerSet with its own listener per host, and a Certificate, in its own namespace | A ListenerSet, a Certificate and an HTTPRoute that attaches to the ListenerSet | Each host against the `zones` of the issuer class |
| (an IngressClass class, no `tls` field) | The Ingress's own TLS Secret | An Ingress with a TLS entry and the issuer's annotation, as today; cert-manager makes the Certificate | Each host against the class's `hostnames`, and against the `zones` of the issuer class |

What kurel writes in mode `listenerSet`, for component `web-app` of application `shop`:

```yaml {check="snippet"}
apiVersion: gateway.networking.k8s.io/v1
kind: ListenerSet
metadata:
  name: shop-web-app
  namespace: shop-prod
spec:
  parentRef:
    name: public
    namespace: gateway-system
  listeners:
    - name: shop-example-com
      hostname: shop.example.com
      port: 443
      protocol: HTTPS
      tls:
        mode: Terminate
        certificateRefs:
          - name: shop-web-app-tls
---
apiVersion: cert-manager.io/v1
kind: Certificate
metadata:
  name: shop-web-app-tls
  namespace: shop-prod
spec:
  secretName: shop-web-app-tls
  dnsNames:
    - shop.example.com
  issuerRef:
    name: letsencrypt
    kind: ClusterIssuer
---
apiVersion: gateway.networking.k8s.io/v1
kind: HTTPRoute
metadata:
  name: shop-web-app
  namespace: shop-prod
spec:
  parentRefs:
    - kind: ListenerSet
      name: shop-web-app
  hostnames:
    - shop.example.com
  rules:
    - backendRefs:
        - name: shop-web-app
          port: 8080
```

- ListenerSet is stable since Gateway API v1.5 (`gateway.networking.k8s.io/v1`, Standard channel;
  GEP-1713). A Gateway accepts none by default: the platform team opts in with
  `spec.allowedListeners.namespaces.from` (`Same`, `All` or `Selector`). It is an "Extended" feature,
  so not every Gateway implementation has it.
- kurel writes a plain `Certificate`, which works with any cert-manager version; it does not use
  cert-manager's ListenerSet annotation.
- *To settle in the build: one ListenerSet listener per host name, or one per wildcard, against the
  Gateway API rules for listener conflicts.* Not checked: which Gateway implementation version a
  given cluster runs.

**Where the router's traffic comes from: `trafficFrom`.** An exposed component gets a policy that lets the router's traffic in (§6.4). Where that
traffic comes from is a fact of the cluster, so it sits on the Gateway or IngressClass class, as a
list (the trait setting `networkPolicy.trafficSources`:
`pkg/oam/builtin/traits/networkpolicy_auto.go`). Each entry names a `namespace` with an optional
`podSelector.matchLabels`, for a router that runs as pods, or `ciliumEntity: ingress`, for a router
whose traffic carries that identity. The package author writes nothing.

```yaml {check="snippet"}
classes:
  - name: public
    type: gateway.networking.k8s.io/v1/Gateway
    namespace: gateway-system
    serves:
      - public
    tls: listenerSet
    hostnames:
      - "*.example.com"
    trafficFrom:                         # the pods of the router's data plane
      - namespace: gateway-system
        podSelector:
          matchLabels:
            app.kubernetes.io/name: envoy
```

- A class with no `trafficFrom` gives no synthesized policy for its routes, and the build report
  says so. An empty list says the same on purpose.

A network plugin may send a router's traffic from an identity of its own, which no NetworkPolicy
peer selects. The traffic of Cilium's own Gateways and Ingresses arrives as the reserved entity
`ingress`:

```yaml {check="snippet"}
apis:
  - networking.k8s.io/v1/NetworkPolicy
  - cilium.io/v2/CiliumNetworkPolicy
classes:
  - name: public
    type: gateway.networking.k8s.io/v1/Gateway
    namespace: gateway-system
    serves:
      - public
    tls: gateway
    trafficFrom:
      - ciliumEntity: ingress            # Cilium's own Gateway
```

- The routes of such a class get `<component>-allow-ingress-entity`, a CiliumNetworkPolicy that lets
  the entity reach the pods and ports that `<component>-allow-ingress-traffic` names for a namespace
  entry. A class with entries of both forms gets both objects, each with its own sources. A class
  never gets a CiliumNetworkPolicy for a namespace entry.
- `spec.apis` must serve `cilium.io/v2/CiliumNetworkPolicy`, or the profile is refused.
- `ingress` is the only entity. It stands for every Gateway and Ingress Cilium runs on the cluster,
  not the one of this class, so a client inside the cluster that goes through one of them arrives as
  it too.
- An entry names a namespace or an entity, never both, and `metrics.trafficFrom` takes no entity:
  the metrics collector runs as pods.

**Where the metrics collector connects from: `metrics`.** The `monitoring` trait writes a scrape object (§6.3); the cluster's metrics collector reads it and then
connects to the component's pods on the metrics port. Once any NetworkPolicy selects those pods for
ingress, every other connection is refused, the collector's too. Which pods the collector runs as is
a fact of the cluster, so the profile states it, next to the monitoring API in `apis`, in the same
shape as a class's namespace entries: a list of a `namespace` and an optional
`podSelector.matchLabels`. The package author writes nothing.

```yaml {check="snippet"}
apiVersion: launcher.gokure.dev/v1alpha1
kind: ClusterProfile
metadata:
  name: production
spec:
  apis:
    - networking.k8s.io/v1/NetworkPolicy                      # enforced
    - operator.victoriametrics.com/v1beta1/VMServiceScrape    # the monitoring API
  metrics:
    trafficFrom:                         # the pods of the metrics collector
      - namespace: monitoring
        podSelector:
          matchLabels:
            app.kubernetes.io/name: vmagent
```

| The profile has | A component carries `monitoring`, and a NetworkPolicy the build writes selects its pods | Result |
|---|---|---|
| the NetworkPolicy entry and `metrics.trafficFrom` | yes | the allowance `<component>-allow-metrics` is written (§6.4) |
| the NetworkPolicy entry, no `metrics` | yes | **build error**: "component shop-api carries monitoring and its pods get a NetworkPolicy, but the profile has no metrics.trafficFrom: the policy would block scraping. Add metrics.trafficFrom to the profile." |
| `networkPolicies: unenforced` | (the synthesized policies are omitted) | the allowance is omitted too; the report lists it with the same reason as the policies |
| anything | no NetworkPolicy selects the pods | nothing is added; nothing blocks the collector |
| the NetworkPolicy entry, with or without `metrics` | launcher cannot tell whether a policy selects the pods | no allowance; the report names the policy (§6.4) |

- With neither the NetworkPolicy entry nor `unenforced`, the build already fails on the policies
  themselves (the table above `spec.networkPolicies`).
- An empty `trafficFrom: []` is a profile error: it says a collector exists and connects from
  nowhere. A cluster without a collector has no monitoring API, so the scrape object is never
  written and no allowance is needed.
- `kurel profile discover` does not state `metrics`: labels do not show which pods scrape, and a
  guess could open traffic to the wrong pods. It suggests the namespace `monitoring` as an example
  (§5.5).

**Domains: which host names an application can use.** The fact
`baseDomain` says only "applications here usually live under example.com". Two cluster objects say
more, and say it exactly:

| Cluster object | Field | Meaning | In the profile |
|---|---|---|---|
| A Gateway class | `spec.listeners[].hostname`: one host name per listener, or a wildcard whose only `*` is the whole leftmost label (`*.example.com`) | The Gateway accepts routes for these hosts. A listener with no hostname accepts any host. | `hostnames` on the Gateway class; `"*"` for a listener with no hostname |
| A cert-manager ACME issuer class | `spec.acme.solvers[].selector.dnsZones` (a zone and every name below it) and `.dnsNames` (exact names) | The issuer can prove these names. A solver with no selector takes any name. | `zones` on the issuer class; no `zones` means any name |

A host is **usable** for an alias such as `public` when the class that serves it accepts it: in mode
`gateway` the Gateway's `hostnames`, in mode `listenerSet` the `zones` of the issuer class that
serves `public`, and for an Ingress both the IngressClass's `hostnames` and the issuer's `zones`,
each where it is stated. `hostnames` are matched by Gateway API's own rule:
`*.example.com` holds every name below `example.com`, at any depth, and not `example.com` itself.
An issuer's zone holds its own name and every name below it. Case does not count, and a wildcard
host passes only where every name it stands for does.

```
kurel describe ./shop --profile production.yaml
  hosts you can use for "public" (Gateway public, mode listenerSet, issuer letsencrypt):
    example.com, example.net   any name directly or deeper under these zones
```

- A package asks for the **domain** of an alias: `platform.domain('public')` gives `example.com`
  (§5.3). That is how a package builds a default host such as `shop.example.com` without
  `baseDomain`. The order of the list never decides it. The answer is:

  | The route class serving the alias has | `platform.domain('public')` gives |
  |---|---|
  | (an IngressClass and a Gateway serve it, and there is no default route class) | a build error, also where the package gives a default (§5.1) |
  | exactly one wildcard in `hostnames` | that wildcard without its `*.` |
  | several wildcards, and `preferred` names one of them | the `preferred` wildcard without its `*.` |
  | several wildcards and no `preferred`, or no wildcard | a build error, unless the package gives a default: `platform.domain('public', 'example.org')` |

  ```yaml {check="snippet"}
  # profile: a Gateway class with two wildcards, one marked as the domain packages get
  classes:
    - name: public
      type: gateway.networking.k8s.io/v1/Gateway
      namespace: gateway-system
      serves:
        - public
      tls: gateway
      hostnames:
        - "*.example.com"
        - "*.example.net"
      preferred: "*.example.com"      # must be one of the wildcards above
  ```

  A `preferred` that is not one of the class's wildcards is a profile error.

  An IngressClass class may carry `hostnames` and `preferred` the same way: `platform.domain`
  reads them, and an Ingress's hosts are held to them as well as to the issuer's `zones`. An
  IngressClass class without `hostnames` gives the package's default, or the build error.
- The user may write any host in the values; the build checks it against the list (§5.4). A miss is
  an error that prints the list: "shop.other.org is not usable for public on this cluster; use one
  of: *.example.com, shop.example.net".
- Where no list judges a host (no `hostnames` in mode `gateway`, no `zones` in mode
  `listenerSet`, neither of the two for an Ingress) it is not checked, and the build report says
  so in one line.
- `baseDomain` stays a well-known fact, for uses that are not a route (a mail domain, a cookie
  domain).

**Reloader: a section of its own.** A reloader is a program on the cluster, not an instance of an
API, so it is no class. The profile has at most one, with two fields beside its name:

```yaml {check="snippet"}
reloader:
  name: stakater
  annotation: secret.reloader.stakater.com/reload
  value: names        # names: the Secret names, sorted, joined by commas
                      # true:  the text "true", for a reloader in auto mode
```

**Cluster facts.** `facts` is a map of names to strings: what belongs to the cluster and not to the
application. So that every package author reads the same name for the same thing, the well-known
facts are part of the vocabulary:

| Fact | Means | Example |
|---|---|---|
| `clusterName` | The cluster's own name, unique in the organisation | `prod-eu-1` |
| `environment` | The stage this cluster serves; leave it out when the cluster serves several stages | `production`, `staging`, `dev` |
| `region` | Where the cluster runs, in the provider's words | `eu-west` |
| `baseDomain` | The DNS domain under which applications on this cluster usually live | `example.com` |
| `provider` | Who runs the machines | `hetzner`, `aws`, `on-prem` |

- **A custom fact goes under `facts.custom`**: `facts.custom.costCenter`. A later well-known fact can
  so never collide with a custom one, and the key stays plain: the alternative, a domain prefix in
  the key (`example.org/costCenter`), gives a key with dots and a slash. A well-known name outside the vocabulary is an error, in the
  profile, in the values and in a `platform.fact` call. The values write it the same way, and an
  expression reads it as `platform.fact('custom/costCenter')`:

  ```yaml {check="snippet"}
  # values, for a cluster whose profile states no costCenter
  facts:
    custom:
      costCenter: cc-0000
  ```
- **Who owns a fact.** The profile owner (the platform team) owns every fact, well-known and custom.
  A package only reads facts (`platform.fact`); it never sets one. A user may fill in a fact the
  profile does not state, for one build. The build report lists a fact as stated, so a fact is no
  place for the value of a secret.
- **The values may add a fact, never change one.** The values'
  `facts` may supply a fact that the profile does not state. A value for a fact that the profile
  states stops the build, and the error names both sources. The build report says for each fact
  where it came from.

  ```yaml {check="snippet"}
  # profile: production.yaml
  facts:
    environment: production
  ---
  # values/prod.yaml
  facts:
    environment: dev
  ```

  ```
  error: fact environment is stated by the profile production.yaml (production);
         values/prod.yaml may not change it (dev)
  ```

  A cluster whose profile does not state `environment` still builds a package that needs it, with
  `facts.environment: staging` in the values. So a package that requires a secret store in
  production cannot be made to skip that check by a values file.
- **Policy is not a fact.** `spec.policy` (§5.6) comes only from the platform file; the values can
  never override it.

### 5.2 One profile, usable by a platform service as it is

The Go type `ClusterProfileSpec` (`pkg/oam/profile.go`) is the whole contract. A platform service
that has a wider profile of its own embeds this struct and adds its fields beside it, so no
conversion function exists on either side. The format and its names belong to launcher; a service
derives the content.

With no platform file a build uses an empty profile: plain workloads build, anything more fails
and says what is missing.

### 5.3 How a package reads the platform

**What it is for.** Most of a package does not care which cluster it lands on: the platform file
fills in classes by itself (§5.1). Sometimes the package's own logic must depend on the cluster:
"create a monitoring object, but only where the monitoring operator runs", or "the host name is
`shop.` plus this cluster's public domain". For that, an expression asks the platform file a question
with one of four functions:

| Function | Answers | Example |
|---|---|---|
| `platform.hasAPI('<group>[/<version>[/<Kind>]]')` | true or false: does the profile serve this API, through `apis` or through the type of a class? An entry of lower precision covers it, except for a kind that only an add-on acts on, such as NetworkPolicy, which needs its exact entry (§5.1). | `platform.hasAPI('operator.victoriametrics.com/v1beta1/VMServiceScrape')` |
| `platform.hasClass('<API kind>'[, '<alias>'])` | true or false: does the profile have a class of this type, or does one of its classes of this type serve this alias? A fallback to the default does not count. | `platform.hasClass('storage.k8s.io/v1/StorageClass', 'shared')`, `platform.hasClass('external-secrets.io/v1/ClusterSecretStore')` |
| `platform.domain('<alias>'[, '<default>'])` or `platform.domain(inputs.<class input>[, '<default>'])` | The domain of the Gateway or IngressClass class that serves this alias, without its `*.`: its only wildcard, or the one its `preferred` names (§5.1). No wildcard, or several without `preferred`, is a build error, unless a default is given. Where an IngressClass and a Gateway both serve the alias, the default route class picks the type; with none it is a build error also with a default. The first argument may be a class input: the alias the user chose. | `platform.domain('public')` gives `example.com`; `platform.domain(inputs.exposure, 'localtest.me')` |
| `platform.fact('<name>'[, '<default>'])` | The string for that fact, from the profile, or from the values where the profile does not state it (§5.1). A missing fact is a build error, unless a default is given. A custom fact is read as `custom/<name>`. | `platform.fact('clusterName')`, `platform.fact('custom/costCenter', 'none')` |

```yaml {check="snippet"}
# in the Package
inputs:
  host:
    type: string                  # neither default nor required: null unless the user sets it
locals:
  - name: host
    expr: "${ inputs.host == null ? 'shop.' + platform.domain('public', 'example.org') : inputs.host }"
components:
  - id: scrape
    type: vmservicescrape@v1beta1
    when: "${ platform.hasAPI('operator.victoriametrics.com/v1beta1/VMServiceScrape') }"
    properties:
      labels:
        cluster: "${ platform.fact('clusterName') }"
  - id: web
    type: webservice@v1
    properties:
      image: "${ inputs.image.ref }"
    traits:
      - type: expose@v1
        properties:
          class: public
          hostnames:
            - "${ locals.host }"
```

The same package on two clusters:

| | Cluster A: production | Cluster B: a laptop, empty platform file |
|---|---|---|
| The profile has | VMServiceScrape served; fact `clusterName: prod-eu-1`; Gateway class `public` serves `public`, with hostnames `*.example.com` and `shop.example.net` | nothing |
| `platform.hasAPI('.../VMServiceScrape')` | true: the VMServiceScrape `shop-scrape` is generated | false: component `scrape` generates nothing, and its expressions are not evaluated (§3.5) |
| `platform.fact('clusterName')` | `prod-eu-1` | never read: it sits inside the switched-off component. Read anywhere else, it would fail the build with "the platform file has no fact clusterName" |
| `platform.domain('public', 'example.org')` | `example.com`: host `shop.example.com` | `example.org`: host `shop.example.org`. The `expose` trait then fails: the laptop has no class that serves `public` (§5.1) |
| The user writes `host: shop.example.net` | Used; it is in the list | Not checked: no class |

Rules:

- **Every argument is a literal string, with one exception.** The compiler refuses
  `platform.fact(inputs.x)`. So `kurel describe` can list every question a package asks, with no
  values and no cluster; with a profile it also gives each answer, and the build report lists each
  with its answer. Which questions a given install actually asks (one inside a switched-off
  component is never asked) needs the values too (§10).
- **The exception: the first argument of `platform.domain` may be a class input**. A class input's
  values are a closed list of aliases (§3.3), so `describe` lists one question per alias:
  `platform.domain(inputs.exposure)` with aliases `public` and `internal` is listed as the two
  questions `platform.domain('public')` and `platform.domain('internal')`. Any other expression as
  the argument, a local included, is still refused. Without the exception, every package with a class
  input for its exposure would write one branch per alias:

  ```yaml {check="snippet"}
  locals:
    - name: host
      expr: "${ inputs.host != null ? inputs.host : 'notes.' + platform.domain(inputs.exposure, 'localtest.me') }"
  ```
- **A literal from a closed list is checked when the package is compiled**: the class type of
  `hasClass` and the alias it takes, the alias of `domain`, the name of a fact (a well-known one or
  `custom/<name>`). The API of `hasAPI` is held to its form only, so a mistyped group answers false.
  A class input of `domain` is one whose `of` holds only Gateway and IngressClass.
- **`domain` answers for the class that an `expose` without `classType` takes for that alias.** Where
  an IngressClass and a Gateway both serve it, an `ingress` or `httproute` trait, or a `classType`, may
  take the other one, with another domain (§5.1). An unset class input takes the default route class.
  An alias that no class serves gives the given default or the error, never the default class: neither
  `public` nor `internal` lets a default stand in. An alias with a stand-in, if a route ever gets one,
  would answer for the class that stands in. A hostname `*` is no domain, and a wildcard that a class
  lists twice counts once.
- Only a `Package` calls these functions. A model gets the answer as a property, so it stays
  portable.
- An expression cannot read a class's settings or the Kubernetes version. The package says "expose
  this"; the platform says how.

### 5.4 What a build checks against the profile

A package never lists what it needs. The build reads it from what was generated.

| Check | Against | A miss is |
|---|---|---|
| Each generated object outside Kubernetes' own groups | `apis`, the API group and version of a class's type, or a CRD the same build generates | An error that lists every uncovered kind with its component |
| Each generated object of a kind that only an add-on acts on (`networking.k8s.io/v1/NetworkPolicy`) | Only its exact `group/version/Kind` entry in `apis`: never a class's type, a `group` or a `group/version` entry; or `networkPolicies: unenforced` (§5.1) | An error; with `unenforced`, a synthesized policy is omitted with a report line and an authored one is still an error (§5.1) |
| Each class value (a literal, an input or an expression): an alias, looked up in the `serves` lists of the classes whose type the property accepts (`of`) | `classes` | The fallback table of §5.1: the default with a report line, or an error that names the classes the profile has |
| Each host of a route (`expose`, `ingress`, `httproute`) | Mode `gateway`: the Gateway class's `hostnames`. Mode `listenerSet`: the issuer class's `zones`. An Ingress: the IngressClass's `hostnames`, and for `expose` also the issuer's `zones` | An error that prints the usable hosts; a host that no list judges is not checked, with a report line |
| Each field behind a feature gate | `kubernetesVersion`, `featureGates` | An error, as today |
| Each `platform.fact` call | The profile's `facts`, then the values' `facts` for a fact the profile does not state | An error (a fact call may give a default); a well-known name outside the vocabulary is a load error |
| Each fact in the values | The profile's `facts` | An error that names both sources, where the profile states that fact |
| Each limit of the policy | `policy`, from the platform file only | An error |

A miss is never a silent skip; the only fallbacks are the class fallbacks of §5.1 and the omitted
NetworkPolicies of `unenforced`, and each one is a line in the build report. A package states "optional" by guarding the component or the trait with
`when: "${ platform.hasAPI('...') }"`.

### 5.5 Writing a platform file from a running cluster

`kurel profile discover` writes a first draft of a platform
file by asking a cluster what it has. It is the only kurel command that talks to a cluster; a build never does. It is read-only and uses the
current context of the user's kubeconfig (or `--context`). It reads as much as it can, and it writes
each class with the exact `type` of the object it found.

**Built:** the library `pkg/discover` turns what was read into the draft. It takes the objects, the
server version and the result of API discovery as data and holds no cluster client; the list of
kinds to fetch, and the fields it reads of each, is data too (`discover.Resources`). The package
`pkg/discover/cluster` reads them from a cluster, with `GET` requests only, and `kurel profile
discover` calls both.

A server that cannot be reached or does not tell its version, a refused login, and API discovery that
fails as a whole are errors, and no draft is written. Anything else that cannot be read, a kind the
user may not list for one, is named in the draft and costs only itself. A kind the server does not
serve is nothing.

No Secret is read or asked for: an input that holds one is refused, and no value of a Secret can
reach a draft. The draft copies only the fields the table below names.

A draft is finished by removing `#` characters. A comment line has one of two forms: `##` and an
explanation, or `#` directly before YAML. Without that `#` the line is part of the file, at the
right place. Such a line is a **suggestion**; lines that stand next to each other are one, and an
indented one needs the `#` line it stands under. The draft as written is a valid platform file, and
so is the draft with any one suggestion switched on, or with all that do not exclude each other.
What the cluster shows for certain is stated; a guess, and what only a person knows, is suggested.

`kurel profile check <file>` says what such a file, or one written by hand, still leaves open. It
reads the file only. An **open point** is something the file has and leaves incomplete, so that
a build of some package misses it on any cluster; what the file does not have at all is listed apart,
since that is right for a cluster without it. It judges nothing else and refuses nothing a build
accepts: a field with an absence that changes no build, or one only a person can judge, has no entry.
Where the file holds a `#` suggestion for an entry, the entry names its line.

`kurel profile tune <file>` goes through the open points, and what else has a `#` suggestion, with a
person, one answer at a time: it switches a `#` line on, or writes the value the person takes or
types, on that line, in place of the value a key has, or on a line it adds. It keeps no rules of its
own about what is open, changes only the lines it was asked about, and writes only after a yes at the
end. A value the file marks `(example)` it does not offer to
take, the words of `serves` apart: a person types their own.

| It reads | It writes |
|---|---|
| The server version | `kubernetesVersion` |
| API discovery: each served group, version and kind outside Kubernetes' own groups | `apis`, last in `spec`, one `group/version/Kind` entry each, except the kinds a class type already covers. An installed API proves only that the kind exists, not that a controller acts on it, so the draft says `## guess: found, check` above the list; the profile owner removes a kind no controller acts on |
| StorageClasses | One class entry each, `type: storage.k8s.io/v1/StorageClass`; the one with the annotation `storageclass.kubernetes.io/is-default-class` (or its `beta` form) gets `default: true` |
| IngressClasses | One class entry each, `type: networking.k8s.io/v1/IngressClass`, the default one marked; `controller: ingress-nginx` where it is that controller's, suggested where the controller's name only starts like it; `trafficFrom` with the namespace `ingress-nginx`, suggested |
| Ingresses | `hostnames` of their IngressClass, suggested: the wildcard of each host's parent domain, and `preferred` for the one with the most hosts. An Ingress that names no class is the default class's. A class that no host names gets an example |
| Gateways with an HTTP or HTTPS listener | One class entry each, `type: gateway.networking.k8s.io/v1/Gateway`, with its `namespace`; `hostnames` from the `hostname` of each such listener (`"*"` for a listener with none); `tls: gateway`, with a note where its `allowedListeners` admits, or by a selector may admit, other namespaces (`listenerSet` is not built, §14); `trafficFrom` with the Gateway's namespace and no pod selector, suggested (the data plane may run elsewhere); where it has several wildcards, `preferred`, suggested: the one most Ingress hosts lie under, else the first |
| cert-manager ClusterIssuers, where that API exists | One class entry each, `type: cert-manager.io/v1/ClusterIssuer`; `zones` from every ACME solver's selector: its `dnsNames` where it has them (those that lie in its `dnsZones`, where it has both), else its `dnsZones` as written, suggested instead of stated where a name had to be left out of the list; none where a solver names no domain or the issuer is not ACME; no class at all where the selectors admit no name; a note names the `matchLabels` of a solver, which zones do not show; a note names the `dnsNames` entries, since a zone also holds the names below it; where it is the only issuer that gets a class, it gets `default: true`; a note names an issuer that gets none, and an ACME issuer with no solver. The suggested `serves` word is `public` for Let's Encrypt's production directory and `internal` for a `selfSigned` or `ca` issuer; none for Let's Encrypt's staging directory |
| External Secrets ClusterSecretStores, where that API exists | One class entry each, `type: external-secrets.io/v1/ClusterSecretStore`; with exactly one, it gets `default: true` |
| VolumeSnapshotClasses, where that API exists | One class entry each, `type: snapshot.storage.k8s.io/v1/VolumeSnapshotClass`; the one annotated as the default gets `default: true`; `driver` from the object's `driver` (a StorageClass entry takes its `provisioner`); no `copyStorageClass`, which no object states |
| A Deployment of a known reloader (Stakater Reloader), where found | A note: a platform file has no `reloader` section yet |
| Node labels for region, where set | `facts.region`, suggested, where the nodes agree |
| The Gateways' hostnames | `facts.baseDomain`, suggested: the longest suffix they share, of two labels at least; a listener with no `hostname` is not counted |

Where several objects of one kind are marked as the default, none is written. A type with classes
and no default gets `default: true` suggested on each, of which one is switched on. The draft never
states `networkPolicies` or `metrics`. It suggests both NetworkPolicy statements, of which one is
switched on, since a build that writes a NetworkPolicy fails until one of them is there (§5.1). Every
well-known fact is suggested, with the value found or an example, and so are
`policy.allowHostNetwork` and `metrics`, with the namespace `monitoring` as an example. An
explanation is wrapped at 100 characters.

The draft goes to stdout, and nothing else does; the user finishes it by hand. Three limits:

- **Discovery cannot know which class serves `fast` or `public`.** It suggests the words of the
  class's type under `serves`, for the user to keep those that are true.
- **Discovery sees an installed CRD, not a running controller.** The user removes an API nothing
  acts on.
- **Facts and policy are mostly not on the cluster.** A suggestion marked as an example is not true
  until the user has written the value.

An unedited draft states no `trafficFrom`, so a route built against it adds no NetworkPolicy rule
for its traffic.

### 5.6 Policy

Launcher already has an environment policy, as a Go interface only (`oam.EnvironmentPolicy` in
`pkg/oam/policy.go`). With no policy the transform takes `oam.NoopPolicy`: no limit is set, and
every host access switch is off for the pods the transform reads. What it does not read is not held:
what a CSI or FlexVolume driver reaches on the node, the pods a controller makes from a custom
resource launcher has no typed component for, or from one written in another API version than
that component reads, those of a chart Flux renders on the cluster, and what backs a claim that
already exists. A raw object of a kind with a typed component is held for the host access that
component refuses. `spec.policy` is the document form of
exactly what that interface and two of its optional companions (`oam.ExplicitSecretPolicy`,
`oam.ObjectKindPolicy`) hold today. Nothing is added for any consumer.

Built today: the pod security switches, which a kurel build takes from the platform file
(`pkg/kurel/policy.go`). The other groups are not built, and a profile that writes one is refused.

| Group | Fields of `spec.policy` (each named after its Go method) |
|---|---|
| Limits | `maxReplicas`, `maxCPU`, `maxMemory`, `maxStorageSize`, `allowedRegistries` |
| Defaults | `defaultReplicas`, CPU and memory request and limit, `defaultStorageSize`, scaler minimum and maximum |
| Pod security switches | `allowHostNetwork`, `allowPrivileged`, `allowHostPID`, `allowHostIPC`, `allowHostPathVolumes` |
| Allowed, forbidden, required | Trait kinds; Linux capabilities of a container; object kinds and cluster-scoped objects |
| Secret values written in a document | `allowExplicitSecrets` |

Example: with `policy.maxReplicas: 10` a package that asks 20 replicas fails the build (once the
limits are built).

---

## 6. Traits

### 6.1 Inner and outer traits

A trait can be written in two places, by two different people:

```yaml {check="snippet"}
kind: Model                          # web.example.org
spec:
  components:
    - id: app
      type: webservice@v1
      traits:
        - type: expose@v1            # INNER: written by the model author
          properties:
            hostnames:
              - "${ inputs.host }"
---
kind: Package
spec:
  components:
    - id: shop
      type: web.example.org@v1       # a component whose kind is that model
      traits:
        - type: sidecar@v1           # OUTER: written by the package author
          properties:
            name: proxy
            image: "${ inputs.proxyImage.ref }"
```

An outer trait is something the model author did not foresee: a team label, a log shipper, one
extra environment variable. Both work today, outer traits since go-kure/launcher#2058: a model has
several components, so the model has to say which one an outer trait belongs to.

### 6.2 How an outer trait reaches a model's components

Two rules:

1. **The model names its target.** `spec.traitsTo` lists the components that may carry outer traits.
   Exactly one of them must be generated in a build; that one gets every outer trait.
2. **Object-wide traits go everywhere.** `metadata` (labels and annotations), `prune-protection` and
   `force-replace` apply to any object, so they go to every generated component of the model. They
   work on every model, also one with no `traitsTo`.

```yaml {check="snippet"}
kind: Model
spec:
  traitsTo:                     # the model generates one of these, by its "mode" input
    - svc
    - wrk
  components:
    - id: claim
      type: persistentvolumeclaim@v1
      when: "${ inputs.volume.enabled }"
    - id: svc
      type: webservice@v1
      when: "${ inputs.mode == 'service' }"
    - id: wrk
      type: worker@v1
      when: "${ inputs.mode == 'worker' }"
```

| Outer trait on this model, in `mode: service` | Goes to | Result |
|---|---|---|
| `env` | `svc` | The variable is on the container. |
| `metadata` with a label | `svc` and `claim` | Every object carries the label. |
| `expose` | `svc` | A route to the Service. In `mode: worker` it fails as on a plain `worker`: no Service. |

Why this shape: the target is usually a Go Component such as `webservice`, which already routes
each trait to the right object. This section is built (go-kure/launcher#2058).

Limits:

- A target cannot have `forEach`. A model with no `traitsTo` refuses every outer trait that is not
  object-wide. A target that is itself a model forwards again by its own `traitsTo`.
- An outer trait that clashes with an inner one (an inner and an outer `expose` trait) is refused by the
  same checks as two traits on a plain component; the message does not say which of the two the
  model wrote (as built in go-kure/launcher#2058).
- A model that writes a field itself refuses an outer trait that would set it: the shipped workload
  model refuses `scaler`, because it writes the replicas; its `scaling` input does that job.
- An outer `metadata` trait reaches the target whole; every other component gets it without
  `podMetadata`. A model with no `traitsTo` refuses a `metadata` trait that sets `podMetadata`,
  because no component is the one that runs the pods.
- The rule "exactly one target is generated" holds in every build, also when the component carries
  no outer trait, so a model with a broken `traitsTo` fails at its first build.
- A consumer's emit hook still reports the traits the model wrote, not the forwarded ones; the
  forwarded ones are on the component the consumer authored.
- A trait still meets the rules of the kind it lands on: `scaler` is refused on a `job`
  (`pkg/oam/validate.go`).

**Future extensions, not built now.** If one target per model proves too little, there are two known
next steps. This note stays in the documentation, and a code comment at the routing site names the
first one.

| Extension | What the model would say | Example |
|---|---|---|
| A routing table per trait kind | Which component gets which kind of outer trait | `traitsTo` as a map: `expose` to `gateway`, `env` to `app`, `"*"` to `app` |
| Routing by role | Each component states a role; a trait kind goes to the role it needs | `role: workload` gets pod traits, `role: service` gets exposure |

### 6.3 Which traits fit which components, and their class properties

Pod traits (`env`, `volume`, `sidecar`, `scaler`) need a workload. Exposure traits (`expose`,
`ingress`, `httproute`) need a Service with a port. Object-wide traits need nothing. Companion
traits (`certificate`, `pvc`, `configmap`, `external-secret`) build an object of their own, named
`<component>-<trait name>` (§3.4). The `secret` trait (§7) is both: a pod trait for the delivery,
and a companion trait for the `ExternalSecret` where the cluster has a store. (Full list:
`pkg/oam/builtin/traits/README.md`.) Every trait takes `when` (§3.5).

With `mountPath`, the `pvc` trait also mounts its claim on the component's containers, as
`configmap` does with its ConfigMap. A non-RWX claim (ReadWriteOnce or ReadWriteOncePod without
ReadWriteMany) holds a Deployment it is mounted into to one pod, as a component volume does
(`pkg/oam/builtin/traits/pvc_mount.go`).

**The `monitoring` trait** is a companion trait that exists today
(`pkg/oam/builtin/traits/monitoring.go`): it writes a VictoriaMetrics `VMServiceScrape` for the
component's Service, with `path`, `port` and `interval`, and optional alert rules. It selects the
selector labels of §9 item 9, like every other selector. One change:

| Change | Today | In this design |
|---|---|---|
| Its NetworkPolicy allowance | none: a NetworkPolicy on the component blocks the scrape | `<component>-allow-metrics` from the profile's `metrics.trafficFrom`, wherever a NetworkPolicy the build writes selects the component's pods (§5.1, §6.4) |

It has no class property: the monitoring API is an `apis` line, and a package guards the trait with
`when: "${ platform.hasAPI('operator.victoriametrics.com/v1beta1/VMServiceScrape') }"`.

**A class property is declared in the trait's schema**, as `type: class` with the API kinds it takes.
The key name does not matter; a property of another type that happens to be called `class` is never
looked up in the profile.

```yaml {check="snippet"}
# the schema of the pvc trait (built-in, shown as YAML)
class:
  type: class
  of:
    - storage.k8s.io/v1/StorageClass
---
# the schema of the expose trait: two kinds of class are accepted
class:
  type: class
  of:
    - gateway.networking.k8s.io/v1/Gateway
    - networking.k8s.io/v1/IngressClass
```

| Trait | Its class property takes |
|---|---|
| `pvc` | `storage.k8s.io/v1/StorageClass` |
| `expose` | `gateway.networking.k8s.io/v1/Gateway`, `networking.k8s.io/v1/IngressClass`; its `classType` takes one of the two alone (§5.1) |
| `ingress` | `networking.k8s.io/v1/IngressClass` |
| `httproute` | `gateway.networking.k8s.io/v1/Gateway` |
| `certificate` | `cert-manager.io/v1/ClusterIssuer` |
| `external-secret`, `secret` | `external-secrets.io/v1/ClusterSecretStore` (the store; chosen by the profile default or the values, §7.2) |
| `volsync` | `snapshot.storage.k8s.io/v1/VolumeSnapshotClass` (`volumeSnapshotClassName`) |

A model's own schema declares its class properties the same way: the `postgresql` model declares
`storage.class` as `type: class` (launcher's `postgresql` type has it, resolved by the type's own lowering rule). Any expression is allowed in a class property, because its result
is typed and checked (§5.4), and `kurel describe` lists every class property with its kinds and the
aliases it can become:

```
kurel describe ./shop
  classes
    api / expose           Gateway or IngressClass   input exposure (public | internal, default internal)
    api / pvc uploads      StorageClass              input storageTier (fast | bulk | local | shared, default bulk)
    api / pvc cache        StorageClass              computed: fast | bulk | local | shared
```

Without values this is what is possible: a computed class shows every alias it may become. With
`--values` and `--profile`, `describe` shows the one class each property gets (§10).

A **Trait Model** (`kind: Trait`) is a package's own shorthand: objects added beside a component and
built-in traits put on it, written once and used on many components. The built-in traits it puts on
its carrier go in launcher's existing field `spec.carrierTraits` (`pkg/oam/model/trait_types.go`);
the list `supports` (which component types the trait fits) is required (`trait_types.go`).

```yaml {check="snippet"}
apiVersion: launcher.gokure.dev/v1alpha1
kind: Trait
metadata:
  name: nightly-backup.example.org
  version: v1.0.0
spec:
  supports:
    - postgresql
  inputs:
    schedule:
      type: string
      default: "0 2 * * *"
  components:
    - id: backup
      type: cronjob@v1
      properties:
        schedule: "${ inputs.schedule }"
  carrierTraits:
    - id: stamp
      type: metadata@v1
      properties:
        annotations:
          backup.example.org/schedule: "${ inputs.schedule }"
```

### 6.4 Traffic between components

Three kinds of policy reach a component's pods:

| Kind | Who writes it | Its peers |
|---|---|---|
| **Synthesized**, for every component a route (`expose`, `ingress`, `httproute`) sends traffic to: `<component>-allow-ingress-traffic` where the class names a namespace, and `<component>-allow-ingress-entity`, a CiliumNetworkPolicy, where it names an entity | launcher (`pkg/oam/netpol_synthesis.go`) | the `trafficFrom` of the class that serves the route (§5.1) |
| **Authored**: the `networkpolicy` trait | the package author | other components, by id; a namespace or pod selector for anything outside the package |
| **Synthesized for a trait's controller**: `<component>-allow-metrics` | launcher, for a component that carries `monitoring` where a policy of either kind above selects its pods | the profile's `metrics.trafficFrom` (§5.1), on the metrics port only |

An authored rule names a component of the same package by its id, and launcher writes the
selector labels of §9 item 9. The author never spells out a label domain or a model's part name:

```yaml {check="snippet"}
traits:
  - type: networkpolicy@v1
    when: "${ platform.hasAPI('networking.k8s.io/v1/NetworkPolicy') }"   # optional on a cluster without enforcement
    properties:
      name: ingress
      ingress:
        - from:
            - component: web             # launcher writes the application and component labels of web's pods
          ports:
            - port: 8080
              protocol: TCP
```

- `component: <id>` names a component of the package, and it stands alone in its peer. Where
  `<id>` is looped, it means every component the entry gave. Where it is a Component Model, it
  means every pod the model makes; a package cannot name a part of it.
- **In a Component Model**, `component` in a `networkpolicy` trait names an id of that model's
  `spec.components`, meaning that part's pods alone (every component a looped entry gave, every
  pod of a part that is a model), and the policy selects the pods of the trait's own part. A part
  whose pods carry no launcher label, such as an operator's database, can be a peer but not carry
  the trait: such pods also need the operator's own traffic let in, which this rule does not know.
  A component of the application is no peer there: write that rule on the model's component from
  outside, or use a `podSelector`.
- What launcher writes follows the pods. Pods launcher labels get the application and component
  labels. Pods an operator makes, such as a database's, get the selectors the component's
  endpoints declare. A chart release gets both. A component with no pods, one whose pod labels
  launcher cannot tell, and one that runs pods outside the application's namespace are refused.
- The component a `networkpolicy` trait sits on is selected by launcher's labels alone, so the build
  refuses one whose pods do not carry them, where the policy would select nothing: pods an operator
  makes (unless the object's own field puts both labels on them), pods launcher cannot tell, no
  pods, and a release outside the application's namespace. A component of several parts builds where
  one is labelled and no release or workload launcher reads runs elsewhere, with a warning where an operator's pods
  beside it are not labelled.
- Pods an operator starts from a custom resource carry no launcher label, so a peer that must
  reach them needs the chart's `endpoints` or a `podSelector`. Where the component runs other
  pods too, the build does not know and gives no warning.
- A component whose `when` is false is dropped from the peer list, with a report line
  (`Expansion.Omitted`); a rule left with no peer is dropped too, never widened to "from
  anywhere". The rule's direction stays, so the policy still isolates it.
- **A peer adds no order** (§3.5). `api` may let `web` in while `web` reads `components.api.name`
  for its upstream: one read, one peer, no cycle.
- On a cluster with `networkPolicies: unenforced` the synthesized policies are omitted and an
  authored one fails the build unless its `when` switches it off (§5.1).
- A synthesized policy comes after the objects of its level (§9 item 6);
  `<component>-allow-metrics` comes last, after `<component>-allow-ingress-traffic` and
  `<component>-allow-ingress-entity`.

**A trait whose controller connects to the pods brings its own allowance.** A NetworkPolicy that selects a pod for ingress refuses every connection it does not name.
The `monitoring` trait asks a controller outside the application, the metrics collector, to connect
to the pods; so the trait that asks for that connection also writes the rule that lets it in. The
package author never writes it, and never learns the collector's namespace:

```yaml {check="snippet"}
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: notes-app-allow-metrics
spec:
  podSelector:
    matchLabels:
      gokure.dev/application: notes
      gokure.dev/component: notes-app
  policyTypes:
    - Ingress
  ingress:
    - from:                              # the profile's metrics.trafficFrom
        - namespaceSelector:
            matchLabels:
              kubernetes.io/metadata.name: monitoring
          podSelector:
            matchLabels:
              app.kubernetes.io/name: vmagent
      ports:
        - port: 8080                     # the pod port the scrape targets
          protocol: TCP
```

- **The port is the pod port the scrape targets**, the one the trait already resolves from the
  Service port (`resolvePodPort`, `monitoring.go`): a NetworkPolicy matches the pod's port, not the
  Service's.
- **It is a policy of its own, never a rule added to another policy.** NetworkPolicies add up, so a
  separate policy changes no other one, and the report names it.
- **It follows the policies it complements**: written where one of them is written, omitted with a
  report line where `unenforced` omits them, and a build error where the profile has no
  `metrics.trafficFrom` (§5.1).
- **Which policies count.** The ones launcher synthesizes, the `networkpolicy` trait, the
  `networkpolicy` and `passthrough` kinds, and the NetworkPolicies of `manifests` and
  `helmtemplate` output, each only in the namespace of the scraped pods; the Cilium policies of
  the same sources too, a cluster-wide one in every namespace. A `url` source is fetched during
  the transform for this. A policy a chart release creates on the cluster, and one written outside
  this application, are not read.
- **The allowance selects the scraped pods alone**, so it isolates no pod that was not isolated.
- **Where launcher cannot tell whether a policy selects the pods**, because the policy uses a label
  launcher does not know of them or an expression, and no other policy settles it, no allowance is
  written and the report names the policy (a policy rendered with secret values is not named).
- **A Cilium policy with ingress rules** that launcher did not synthesize never brings an allowance.
  It is reported the same way, unless the `matchLabels` of each such rule's `endpointSelector` (keys
  bare, `any:` or `k8s:`) surely rule the pods out; under `unenforced` too, which speaks of
  NetworkPolicy alone. Launcher's own `<component>-allow-ingress-entity` counts as its NetworkPolicy
  allowance does, and `unenforced` omits it with the other synthesized policies.
- **A scrape object written as a component brings no allowance.** A `vmservicescrape@v1beta1`
  component is an object the author wrote; the author lets the collector in with a `networkpolicy`
  rule, or uses the `monitoring` trait instead.

---

## 7. Secrets

kurel never generates a secret value and never holds one. A package says exactly *which secret a
component reads*, on that component, with the **`secret` trait**. What the build does with it
depends on the cluster, and the user chooses nothing:

| The platform file has a class of type `external-secrets.io/v1/ClusterSecretStore` | The build | The user |
|---|---|---|
| Yes | Writes one `ExternalSecret`. The External Secrets operator on the cluster then creates the Secret from the store. | Puts the values in the secret store, under the key kurel prints. |
| No | Writes nothing for the secret, and prints the Secret to create. | Creates the Secret in the namespace before applying. |

In both cases the workload reads a Secret with the same name and keys, so the rest of the build is
the same.

### 7.1 The trait

```yaml {check="snippet"}
components:
  - id: api
    type: webservice@v1
    properties:
      image: "${ inputs.image.ref }"
    traits:
      - type: secret@v1
        properties:
          name: db                           # the secret's name inside the package
          description: Login for the database
          keys:
            - key: password
              env: PGPASSWORD                # as an environment variable
            - key: ca.crt
              file: /etc/db/ca.crt           # as a mounted file
              required: false
```

A secret belongs where it is used: on the component that reads it, like a volume or an
environment variable.

- **Two components that read one secret** each carry a `secret` trait with the same `name`. There
  is one Secret: with a store the build writes one `ExternalSecret`, without a store the user
  creates the Secret once. Each trait delivers the keys to its own component. **What defines the Secret must be equal in every declaration**: `name`, `description`,
  `optional`, and each key with its `required`. **How each component reads it** (`env`, `file`, or
  not at all) is its own choice. A difference in the first group, among the `secret` traits the
  build keeps (a component or a trait that a `when` switches off is left out), stops the build with
  an error that names both components. The shared `ExternalSecret` goes with the first component that declares it,
  in build order (§9 item 6). It carries the application labels only (`<domain>/application`,
  `app.kubernetes.io/name`, `instance`, `version`, `managed-by`): no `<domain>/component` label and no
  component's `metadata` trait content, so moving a declaration never changes the object.
  In a build ordered in groups the `ExternalSecret` is in no group: it is applied with the root,
  ahead of every group, because a component of an earlier group may read the Secret, as a database
  does its login. Under a consumer that waits for the root's objects to be ready, one that never
  becomes ready holds every group, and the store and its operator must be in the cluster before the
  application is applied.
- **On a model component** the `secret` trait is an outer trait: it goes to the model's `traitsTo`
  target like any pod trait (§6.2). A `Model` or `Trait` does not carry a `secret` trait itself:
  the package decides which secrets exist, so a model stays usable in packages with other secret
  layouts. A model that needs the Secret's name takes it as a property:
  `secretName: "${ secrets.db.name }"`.
- A key with no `env` and no `file` is not delivered; it is still part of the Secret.
- **`name` and `optional` are written as they are**, never as an expression: a name is plain text and
  `optional` is `true` or `false`. So every secret of a package is known before any value is read.
- A secret with `optional: true` is delivered only when the user's values name it
  (a `secrets.smtp` entry, empty or not; `smtp: null` does not name it); without that it generates nothing.
- A component that a `when` leaves out takes its declaration with it: the secret is built while one
  component that declares it is.
- **Relation to today's code.** Launcher has an `external-secret` trait that writes an
  `ExternalSecret` with `data` entries of `remoteRef` key and property, takes its store from the
  profile's classes, and delivers the whole Secret through `envFrom` or `mountPath`
  (`pkg/oam/builtin/traits/external_secret.go`).
  `secret@v1` builds on that code for the store case. Delivering single keys as `env` and `file`
  is new: the existing trait has no per-key delivery. The `external-secret` trait stays for an author who wants to write the `ExternalSecret`
  in full.

### 7.2 The names kurel assumes, and how to change them

| What | Default | Changed by the platform file | Changed by the values |
|---|---|---|---|
| The store | The profile's `ClusterSecretStore` class with `default: true` | which store is the default | `store`: another store class of the profile, by its name |
| The Secret the workload reads | `<application name>-<secret name>`: `shop-db` | | `secretName` |
| The key in the store | `<application name>/<secret name>`: `shop/db` | `keyPattern` on the store class | `remoteKey` |
| The property of each key in the store | the key's own name: `password` | | `properties` |

The **key pattern** belongs to the store, because how a vault is laid out is a property of the
cluster, not of the package or of one application. It is a string with three placeholders,
`{namespace}`, `{name}` (the application name) and `{secret}`:

```yaml {check="snippet"}
# platform file
classes:
  - name: vault
    type: external-secrets.io/v1/ClusterSecretStore
    default: true
    keyPattern: "apps/{namespace}/{name}/{secret}"      # shop in namespace prod: apps/prod/shop/db
```

**Several stores.** A cluster may have more than one secret store. The profile lists each as a
class of type `external-secrets.io/v1/ClusterSecretStore`, each with its own optional `keyPattern`,
and marks at most one `default: true` (§5.1). The package author never names a store: where the data
lives is the user's business, not the application's. A user who keeps one application's secrets in
another store says so per secret in the values. An unknown store name is a build error that lists
the profile's stores. This is the one place where a values file names a real class.

**The values change it for one application**, for a secret that already exists elsewhere, under
the reserved key `secrets`:

```yaml {check="snippet"}
# values
secrets:
  db:
    store: vault-team-a                    # another store of this profile (only with a store)
    secretName: legacy-db-login            # the Secret the workload reads
    remoteKey: teams/web/postgres          # the store key (only with a store)
    properties:
      password: pg_pass                    # the store property for key "password"
```

Order of the store key, first match wins: the values' `remoteKey`, then the `keyPattern` of the store
in use, then the default. The library gives the list of what to provide as data with the build
(`PolicyResult.Secrets`), and `Describe` gives it without values. `kurel describe` and the report of
a build say it in plain words:

```
# no secret store in the platform file
Create these Secrets in namespace prod before you apply (no secret store in the platform file):
  shop-db with ca.crt (optional) and password   (Login for the database)

# with the secret store "vault"
Put these values in store "vault" before you apply:
  put ca.crt (may be empty) and password at apps/prod/shop/db in store vault   (Login for the database)
```

`kurel describe` takes `--name` and `-n`, as `build` does, with the same defaults where it has values.
Without values and without those flags, it prints the pattern with the placeholder left in:
`apps/{namespace}/{name}/db`.

Rules:

- kurel cannot check that the Secret or the store key is there: a build reads no cluster.
- **With a store, every declared key needs its property in the store, an optional one too.** An empty
  value is enough; the pod then gets an empty variable or an empty file. A missing property can fail
  the sync of the whole Secret (§7.3).
- A `keyPattern` without `{secret}` is accepted, and then the secrets of an application that use one
  store and write no `remoteKey` read one store entry: two keys of one name get the same value unless
  `properties` sets them apart.
- `platform.hasClass('external-secrets.io/v1/ClusterSecretStore')` answers whether the profile has
  any store at all.
- A Secret a workload reads changes outside the build, so its pods restart only where the cluster
  has a reloader (§8.4).
- A package never writes `store`, `secretName`, `remoteKey` or `properties` on the trait: where a
  secret lives is the user's to say. Checking the values, and so a build, refuses each and names the
  values key.
- A `secrets` entry in the values is refused when no trait declares its name, with the names there are.
  So is another field, a value that is no non-empty string, and a property of a key the secret does not
  declare. A key is declared by any trait of the name, one that a `when` switches off included; the
  property of a key that only such a trait declares says nothing. Where a trait computes its keys, only
  the build can refuse one, and only while it builds a trait of the name. `store`, `remoteKey` and
  `properties` say something only where the profile has a store: the build refuses them where it has none.
- `secrets.<name>.name` in an expression gives the Secret's name after the overrides. Nothing else of
  `secrets` is read. A name with a hyphen is written in backticks, as CEL writes such a field:

  ```yaml {check="snippet"}
  env:
    - name: OIDC_SECRET
      value: "${ secrets.`oidc-client`.name }"
  ```

  The name is known whether or not the component that declares the secret is built. An optional secret
  that the values do not name has none: its read is `null`, under the rules of an optional input nobody
  wrote. So its own trait, where it reads the name, needs `when: "${ secrets.smtp.name != null }"`.

### 7.3 Worked example: where the values of an ExternalSecret come from

The `ExternalSecret` only says where the data is. The values themselves are put into the store by
the user, once, out of band; the External Secrets operator then copies them into the Secret. Here
is every step for application `shop` in namespace `prod`.

The package, on the component that reads the secret:

```yaml {check="snippet"}
traits:
  - type: secret@v1
    properties:
      name: db
      description: Login for the database
      keys:
        - key: password
          env: PGPASSWORD
        - key: ca.crt
          file: /etc/db/ca.crt
          required: false
```

The platform file (two stores, `vault` is the default and has a key pattern):

```yaml {check="snippet"}
classes:
  - name: vault
    type: external-secrets.io/v1/ClusterSecretStore
    default: true
    keyPattern: "apps/{namespace}/{name}/{secret}"
  - name: vault-team-a
    type: external-secrets.io/v1/ClusterSecretStore
```

The values: none needed. What the build writes:

```yaml {check="snippet"}
apiVersion: external-secrets.io/v1
kind: ExternalSecret
metadata:
  name: shop-db
  namespace: prod
spec:
  secretStoreRef:
    name: vault
    kind: ClusterSecretStore
  refreshInterval: 1h0m0s
  target:
    name: shop-db
  data:
    - secretKey: ca.crt
      remoteRef:
        key: apps/prod/shop/db
        property: ca.crt
    - secretKey: password
      remoteRef:
        key: apps/prod/shop/db
        property: password
```

What the build prints:

```
Put these values in store "vault" before you apply:
  put password and ca.crt (may be empty) at apps/prod/shop/db in store vault   (Login for the database)
```

Each field, and where it comes from:

| Field of the ExternalSecret | Comes from, first match wins |
|---|---|
| `metadata.name`, `spec.target.name` | The values' `secrets.db.secretName`, else `<application>-<secret>`: `shop-db` |
| `spec.secretStoreRef` | The store class that `secrets.db.store` names, else the profile's `default: true` store: its `name`, and the `Kind` of its `type` |
| `spec.data[].secretKey` | Each key the trait declares, sorted by key: `ca.crt`, `password` |
| `spec.data[].remoteRef.key` | The values' `secrets.db.remoteKey`, else the store's `keyPattern` filled in, else `<application>/<secret>` |
| `spec.data[].remoteRef.property` | The values' `secrets.db.properties[<key>]`, else the key's own name |
| `spec.refreshInterval` | `1h`, as the `external-secret` trait writes |
| An optional key (`required: false`) | Its `data` entry is written like any other, so the store needs its property too; an empty value is enough |

**Why an optional key still needs its property.** At the `external-secrets` revision launcher builds
against (`a82d14894fbc`), `GetProviderSecretData`
(`pkg/controllers/externalsecret/externalsecret_controller_secret.go`) skips a `data` entry only on
`NoSecretErr`, and the Vault provider returns a plain error for a missing property
(`providers/v1/vault/client_get.go`, `getSecretValue`). With that provider one missing property
therefore fails the whole sync. Leaving optional keys out of the `ExternalSecret` would mean they never arrive.

With these values:

```yaml {check="snippet"}
secrets:
  db:
    store: vault-team-a
    remoteKey: teams/web/postgres
    properties:
      password: pg_pass
```

the same build writes `secretStoreRef.name: vault-team-a`, `remoteRef.key: teams/web/postgres` on
both entries and `property: pg_pass` for `password`, and prints "put pg_pass and ca.crt (may be empty)
at teams/web/postgres in store vault-team-a".

The apiVersion `external-secrets.io/v1` is the one the existing trait imports
(`pkg/oam/builtin/traits/external_secret.go`, `externalsecrets/v1`).

#### How the Secret and the workload are connected

One `secret@v1` trait writes both halves, and both halves use one name: `shop-db`
(`<application>-<secret>`, or `secrets.db.secretName` from the values, which changes both halves at
once).

| Half | When | What the build writes |
|---|---|---|
| 1. Where the Secret comes from | Only when the profile has a store | An `ExternalSecret` with `target.name: shop-db`; the operator creates and refreshes Secret `shop-db`. Without a store the build writes nothing here, and the user creates Secret `shop-db`. |
| 2. How the workload reads it | Always | In the workload's pod template: for an `env` key, `env[].valueFrom.secretKeyRef` with `name: shop-db` and `key: password`; for a `file` key, a volume `secret.secretName: shop-db` with `items` and a `volumeMount`; and, where the profile has a reloader, its annotation naming `shop-db` (§8.4). |

```yaml {check="snippet"}
# half 1: ExternalSecret (store case)
kind: ExternalSecret
metadata:
  name: shop-db
spec:
  target:
    name: shop-db               # <── the shared name
  data:
    - secretKey: password       # <── the key
    - secretKey: ca.crt
---
# half 2: the Deployment's pod template
spec:
  containers:
    - name: app
      env:
        - name: PGPASSWORD
          valueFrom:
            secretKeyRef:
              name: shop-db     # <── the shared name
              key: password     # <── the key
      volumeMounts:
        - name: secret-db
          mountPath: /etc/db/ca.crt
          subPath: ca.crt
  volumes:
    - name: secret-db
      secret:
        secretName: shop-db     # <── the shared name
        items:
          - key: ca.crt
            path: ca.crt
        optional: true          # ca.crt is optional
```

- **Two components with the same secret name**: one `ExternalSecret`, and both workloads point at
  `shop-db`.
- **An optional key** sets `optional: true` on its `secretKeyRef` or on its volume. A trait with
  required and optional file keys writes two volumes, `secret-db` and `secret-db-optional`, because
  `optional` is set per volume and would otherwise hide a missing required key.
- **An optional file key that the Secret lacks** (a Secret created without a store): the kubelet
  skips the key in the volume (`k8s.io/api` v0.37.4, `core/v1/types.go`, `SecretVolumeSource.Items`
  and `Optional`) and, for the missing `subPath`, makes an **empty directory** at the file's path
  (Kubernetes v1.37.4, `pkg/kubelet/kubelet_pods.go`, lines 361-382). An application must treat that
  path as "not set".
- A file is mounted with `subPath`, so the files the image holds beside it stay visible. A `subPath`
  mount does not receive updates of a changed Secret; the pod sees them when it restarts.
- The volume name is `secret-<name>`; the build refuses it where the workload already has a volume of
  that name, as it refuses a mount path or a variable already in use.

The trait holds no value. A document that carries the values writes a `secret` component instead.

---

## 8. Expressions

### 8.1 What an expression is

An expression is a small formula in a package, written between `${` and `}`. kurel computes it
during the build and puts the result in its place. `replicas: "${ inputs.replicas }"` becomes
`replicas: 3`. The formula language is CEL, the same small language Kubernetes uses for its own
validation rules. It can compare, calculate, pick from lists and maps, and nothing more: it cannot
loop forever, read a clock, make a random number, or reach the environment or the cluster.

- A string that is exactly one `${ ... }` keeps the type of the result (a number stays a number). A
  string with text around it is a string: `"${ self.name }-web"`. `$${` writes a literal `${`.
- An expression stands in a *value*, never in a key. So it can never break the YAML structure:
  there is no indentation to manage and no quoting to get wrong.

What an expression can read:

| Name | Holds |
|---|---|
| `inputs.<name>` | An input, typed by its schema. Every declared field is there at every depth: its value, its default, or `null` (§3.3). A feature has `enabled`. An `image` input also has `.ref` (§3.3.1). A class input holds an alias. |
| `locals.<name>` | A local. |
| `secrets.<name>.name` | The name of the Secret of a `secret` trait, after the overrides (§7). |
| `platform.hasAPI(...)`, `platform.hasClass(...)`, `platform.domain(...)`, `platform.fact(...)` | Questions to the platform file, with literal arguments; `platform.domain` also takes a class input (§5.3). `Package` only. |
| `self.name`, `self.namespace`, `self.package.name`, `self.package.version` | The build and the package. |
| `components.<id>.name` | The name of the object component `<id>` generates, where its type publishes an object of its own. Every other output is read under its own key, such as `components.db.rw_service.name`, the read-write Service of a `postgresql` component. The read orders `<id>` first; inside a component's own traits it reads its own and adds no order (§3.5). Readable from components and locals. |
| `files['<path>']`, `filesBase64['<path>']` | A data file (§3.7). |
| the loop variable | Inside a component with `forEach`. |

**The function list.** Today launcher enables CEL's standard library, cel-go's optional values
(version 0) and six cel-go extensions: strings (version 5), lists (version 3), bindings (version 1),
encoders (version 2), math (version 3) and regex (version 0), each pinned so that a cel-go upgrade
cannot change what a document means (`pkg/oam/model/celenv.go`, `newEnv`). cel-go v0.33.5, the
version launcher requires (`go.mod`), ships more extensions in its `ext` directory, among them
`sets.go`, `network.go` and `comprehensions.go`. Kubernetes has
its own CEL libraries (`k8s.io/apiserver/pkg/cel/library`: quantity, semver, URLs, IP and CIDR,
format), but they are built on the old cel-go module path: `quantity.go` imports
`github.com/google/cel-go/cel`, while launcher uses `cel.dev/cel-go`. A Kubernetes function therefore
cannot be plugged in; it has to be ported. Quantities are ported that way. Launcher's own are also
`json.encode`, `yaml.encode` and `sha256`.

The list below compares with what a Helm chart author uses (Helm's template functions and the Sprig
library). Every function keeps the build deterministic.

| A Helm author writes | In kurel | Where it comes from |
|---|---|---|
| `default`, `empty`, `coalesce` | Defaults in the schema; `x == null ? a : x` for a field that may stay unset | §3.3 |
| `ternary`, `if` | `cond ? a : b`; `when` on a component or a trait; `enabled` on a feature | CEL; §3.3, §3.5 |
| `required`, `fail` | `required: true` on an input; `spec.checks` | §3.3, §3.6 |
| `upper`, `lower`, `trim`, `replace`, `split`, `join`, `substr`, `contains`, `hasPrefix`, `hasSuffix`, `quote`, `printf` | `upperAscii`, `lowerAscii`, `trim`, `replace`, `split`, `join`, `substring`, `contains`, `startsWith`, `endsWith`, `strings.quote`, `format` | Today: standard library and strings v5 |
| `first`, `last`, `rest`, `uniq`, `sortAlpha`, `concat`, `until`, `has` on a list | `x[0]`, `x[size(x) - 1]`, `slice`, `distinct`, `sort`, `+`, `lists.range`, `in` | Today: indexing and lists v3 (exact list in `pkg/oam/model/testdata/celenv1-functions.txt`) |
| `regexMatch` | `matches` | Today: standard library |
| `regexFind`, `regexFindAll`, `regexReplaceAll` | `regex.extract`, `regex.extractAll`, `regex.replace` | Today: cel-go Regex (`ext/regex.go`) |
| `max`, `min`, `floor`, `ceil`, `round`, `abs` | `math.greatest`, `math.least`, `math.floor`, `math.ceil`, `math.round`, `math.abs` | Today: cel-go Math (`ext/math.go`) |
| `b64enc`, `b64dec` | `base64.encode`, `base64.decode` (`encode` takes bytes and gives text, `decode` the reverse: `base64.encode(bytes(s))`) | Today: cel-go Encoders (`ext/encoders.go`) |
| `fromYaml`, `fromJson` | `yaml.parse`, `json.parse`; a second argument, only `list` or `map`, asks for that kind | Today: cel-go Encoders, version 2 |
| `toJson`, `toYaml` | `json.encode`, `yaml.encode`, map keys sorted | Today: **launcher's own**. cel-go's write map entries in the map's iteration order (`ext/encoders.go`, `jsonEncodeMap`), which is not a fixed order |
| `sha256sum` | `sha256(string or bytes)`, 64 hex characters | Today: launcher's own |
| `dict`, `merge`, `pick`, `omit`, `keys`, `values`, `dig` | map literals, `filter`, `map`, `transformMap`, `transformList` | Today: macros; **add** cel-go two-variable comprehensions (`ext/comprehensions.go`) |
| `semverCompare` (Sprig) | Later | A port, when a package needs it |
| (Kubernetes CEL) `quantity` | `quantity('20Gi').isGreaterThan(quantity('10Gi'))`, `add`, `sub`, and `string(quantity)`, which gives Kubernetes' standard text form (`resource.Quantity.String()`): `string(quantity('80Gi').add(quantity('80Gi')))` gives `160Gi` | Today: **launcher's own**, a port of the Kubernetes library (its functions: `k8s.io/apiserver@v0.37.4/pkg/cel/library/quantity.go`, which has no way back to text); `string(quantity)` is launcher's addition |
| (Kubernetes CEL) `ip`, `cidr` | `cidr('10.0.0.0/8').containsIP(ip(inputs.lbIP))` | **Add**: cel-go Network (`ext/network.go`) |
| (none) | `sets.contains`, `sets.intersects`, `sets.equivalent` | **Add**: cel-go Sets (`ext/sets.go`): "every feature asked for is supported" |
| `.Files.Get` | `files['p']`, `filesBase64['p']` | §3.7 |
| `.Files.Glob`, `.AsConfig`, `.AsSecrets` | Later: one map of every file under a literal directory | When a package needs a ConfigMap of a whole directory |
| `toToml`, `urlParse`, `base`, `dir`, `ext`, `kebabcase`, `snakecase`, `indent`, `nindent` | Later, one by one, when a real package needs one. `indent` is never needed: an expression stands in a value, never in YAML text | |
| `now`, `date`, `randAlphaNum`, `uuidv4`, `genPrivateKey`, `genCA`, `genSelfSignedCert`, `htpasswd`, `derivePassword`, `encryptAES` | **Never**: not deterministic, or it makes a secret | §1 |
| `lookup`, `getHostByName`, `env`, `expandenv` | **Never**: reads the cluster, the network or the environment | §9 |
| `tpl`, `include` | **Never**: a value is data; models replace `include` | §1 |

- An input needs neither `has()` nor CEL's optional-field syntax: every declared field is present,
  with `null` where it may stay unset (§3.3). The optional syntax is refused. Encoders version 2 and
  Regex give optional values, so the environment has `cel.OptionalTypes()`: end such a value with
  `.orValue(x)`, because a document cannot hold it. A property is the exception: where one
  expression is its whole value it may give an optional value, and `none` leaves the property out.
- `json.encode` and `yaml.encode` write map keys in byte order at every depth, so the output is
  stable.
- Each added library is pinned to a version, as today, and the stored function list
  (`pkg/oam/model/testdata/celenv1-functions.txt`) is updated in the same change and fails on any
  later drift.
- A test builds each function twice and compares bytes: same content, same text, same hash.

### 8.2 What changes for an author

The story: a package has a database feature. Its input `database` declares `enabledByDefault:
false`, with `size` (default `10Gi`), `version` (default `"17"`) and `backupBucket` (neither default
nor required). The user wrote `database.enabled: true` and `database.size: 20Gi`.

| The author wants | Today | With this design |
|---|---|---|
| The database version, 17 if the user gave none | Built: `inputs.database.version` gives `"17"`, whether `database` was written or not | `inputs.database.version` gives `"17"` |
| To know whether the user asked for a database | Built: `inputs.database.enabled` | `inputs.database.enabled` |
| The backup bucket if given, otherwise an empty string | Built: `inputs.database.backupBucket == null ? '' : inputs.database.backupBucket`, once `database` is written | `inputs.database.backupBucket == null ? '' : inputs.database.backupBucket` |
| To name a computed value and the parts of a model | Built: `spec.locals` with `locals.x`; `spec.components` with `components.web` | The same words in a `Package`, a `Model` and a `Trait` |

Why `locals` and not `values`: in a package, "values" already means the user's values files,
which fill the inputs (§4). With both, `values.replicas` could mean the number the author computed or
the number the user wrote. `locals` names only the first; "values" keeps meaning only the second.

Nothing else changes. One engine serves `Package`, `Model` and `Trait`.

### 8.3 Why no document writes `celEnv`

A "CEL environment" is the list of functions an expression may call (`size()`, `filter()`,
`startsWith()` and so on). The functions come from cel-go, Google's CEL library: its standard
library plus its strings, lists and bindings extensions. The choice of extensions is launcher's
own (`pkg/oam/model/celenv.go`).

No kind has a `celEnv` field, models and packages alike: a `Model` or `Trait` that writes it is
refused for an unknown field. The function list is part of the
document format, so the `apiVersion` of the document already pins it: `launcher.gokure.dev/v1alpha1`
now, and `v1` freezes it at the first stable release. A later change of what an expression means is
a new `apiVersion`, never a field. The test that compares the function list with a stored copy
(`pkg/oam/model/testdata/celenv1-functions.txt`) stays and fails on any change.

Every expression is compiled and type-checked when the package loads, without values.

**Where it is documented.** The exact expression rules are in the model package's README
(`pkg/oam/model/README.md`, section "CEL environment"), which the docs site publishes as its
Component Models reference. The "Expressions" page of the site (`docs/kurel/expressions.md`) is for
an author: what an expression can read, every function with an example, and the Helm comparison of
§8.1, for what works today. A test evaluates its examples. The three field states and `enabled`,
the guard rule of §3.5 and the examples of §8.2 join the page with what they describe (§12.1).

### 8.4 Restart when a ConfigMap or Secret changes

A Deployment does not restart its pods when a ConfigMap or Secret it reads changes. The usual fix is
an annotation on the pod template that holds a hash of the content: new content, new hash, new
pods. kurel does this itself, where it can.

| What the workload reads | Who knows the content | What the build does |
|---|---|---|
| A ConfigMap or Secret the same build generates (a `configmap` trait, a component, a data file) | kurel | Adds `checksum/<object name>: <sha256>` to the pod template of each Deployment, StatefulSet and DaemonSet that reads it (a Secret the cluster fills excepted, below). No author work. |
| A Secret of a `secret` trait (§7), created by the user or by the External Secrets operator | Nobody at build time | Where the profile has a `reloader` section, adds its `annotation` to each workload that reads the Secret, with the value its `value` field names (§5.1). Otherwise the build report says that a change to shop-db does not restart a workload, and names each such workload. The `reloader` section is not built yet (§14), so today the report says it under every profile. |
| Anything else (a ConfigMap made outside the package) | Nobody | Nothing; the author may write a `checksum/...` annotation with `sha256(...)` where the content is known. A Secret made outside the package is in the report where a workload of a kind below, a Job or CronJob excepted, reads it. |

**What reads content.** `envFrom` and `env.valueFrom` in containers and init containers, and
`configMap`, `secret` and `projected` volumes, `optional` ones too. A volume counts whether or not a
container of the template mounts it, because a container injected later may. `imagePullSecrets` and a
volume driver's secret reference are not content a pod reads. A workload written as it stands (a
`manifests` or `passthrough` component) is read like any other. A list counts by its members, and an
object that Kustomize leaves out (`config.kubernetes.io/local-config`) not at all.

**Which workloads get it.** A Job's pod template cannot be changed after the Job is created, so a
changed checksum would make the next apply fail:

| Kind | `checksum/...` | Reloader annotation | Build report |
|---|---|---|---|
| Deployment, StatefulSet, DaemonSet | yes | yes | Secrets the build does not write or does not hash; under `OnDelete`, every Secret |
| Job, CronJob | no | no | "each run reads the current content" |
| Pod, ReplicaSet, ReplicationController | no | no | "Secrets whose change restarts nothing" |
| Any other kind (an operator's object) | no | no | not read: of what it reads, only a `secret` trait's Secret is in the report |

So a ConfigMap the build writes that only an operator's object or a bare Pod reads gets no line, and
so does a Secret the build writes that only an operator's object reads. A Job or CronJob is never in
a Secret's line: it has its own.

**Where the annotation does not restart at once.** A StatefulSet or DaemonSet with the `OnDelete`
update strategy gets the annotation, and its Secrets are in the report all the same: its pods change
only when somebody deletes them. A paused Deployment, or a `rollingUpdate.partition`, holds this
change back as it holds any change to the template.

**A Secret the cluster fills.** A `kubernetes.io/service-account-token` Secret gets its token in the
cluster, so the build does not know its content: it is never hashed, and it is in the report as a
Secret made outside the package is.

**The key.** `checksum/<object name>`; a name over 63 characters is shortened as every name kurel
generates is. Where one pod template reads a ConfigMap and a Secret of one name, both of the build,
the keys are `checksum/configmap.<name>` and `checksum/secret.<name>`. A template that already has a
key the build would write is refused: a value written by hand would not change with the content.

**The exact bytes.** The checksum is the SHA-256, in lowercase hex, of compact JSON with sorted keys,
no spaces, UTF-8: `{"binaryData":{...},"data":{...}}`. An empty map is `{}`. A ConfigMap's `data` is
text and its `binaryData` values are base64. A Secret's values are all base64 under `data`, with
`stringData` merged over `data` as the API server does, and its `binaryData` is `{}`. So a Secret
value written either way gives one checksum. Every key counts, also one no container reads;
metadata, `type` and `immutable` do not. Strings are escaped as Go's `encoding/json` does with HTML
escaping off: `<`, `>` and `&` stand as themselves, U+2028 and U+2029 are written `\u2028` and
`\u2029`. A null value is written `null`, not as an empty one, so a value that changes between the two
changes the checksum. So the value is the same in every build, and in every tool that writes these
bytes.

**What the hash shows.** The annotation is an unsalted SHA-256 of all the Secret's values. Whoever can
read the workload can test guesses against it, also without the right to read Secrets. A value that can
be guessed belongs in a `secret` trait, with no other component of the package writing that Secret:
it is then filled outside the build and never hashed.

An author never needs the functions of §8.1 for the common case; they are there for content kurel
does not generate itself.

---

## 9. Build guarantees

These are guarantees of the package build, `kurel.Build` (`pkg/kurel/build.go`, row 10 of §12.1).
`kurel build` and `kurel validate` call it. They settle these points too:

- A package build refuses the `placement` policy and the `<domain>/tier` annotation: components are
  ordered by what they read and declare (item 6).
- A namespaced object with no namespace is refused, as one with another namespace is. An object of
  unknown scope may have none, unless a CRD among the generated objects declares its kind
  namespaced.
- A CRD the package brings does not make its API served: the profile lists it in `apis`.
- Under `networkPolicies: unenforced`, `Transform` leaves out the policies it generates when it is
  told the cluster's case (`TransformContext.NetworkPolicies`) and lists them in
  `PolicyResult.OmittedNetworkPolicies`. Every other `NetworkPolicy` is refused (§5.1).

A `networkpolicy` peer by component id is written out, and dropped where its component is
switched off (§6.4).

`Transform` also writes `<component>-allow-metrics` (§6.4) from `TransformContext.Metrics`, which
`kurel build` passes from the profile.

1. **A pure function.** A build depends only on the package, the merged values, the Cluster
   Profile, the application name, the namespace and, through the library, the label domain
   (item 9). No config file, no environment variable.
   Without `-n` the namespace is `default`, as kubectl does, with a line in the report.
2. **No network.** A component that would fetch at build time (`manifests` or `crd` with a `url`)
   is refused, also inside a model. Such content is copied into the package.
3. **No Helm.** The kinds `helm` and `helmtemplate` are refused in a package build
   (`pkg/oam/builtin/registry/registry.go` registers both). So is any generated object of Flux's
   Helm API (HelmRelease, HelmRepository, HelmChart), whatever wrote it, raw YAML included.
4. **One namespace.** Every namespaced object is in the build's namespace; an object that carries
   another one is an error. Cluster-scoped objects are allowed.
5. **Deterministic limits.** A cost and size budget bounds a build. Two things depend on the host:
   a model render has a wall-clock limit as well, and a `cronjob` with a `timeZone` is checked
   against the host's time zone database. Either can fail a build on one host that passes on
   another; neither changes the bytes of a build that passes.
6. **Stable order.** The edges are the reads of `components.<id>` (§3.5), the declared dependencies
   (§3.6) and the order a lowering rule sets. Document order and file paths never count: a
   `PackagePart` has no name, and moving a component to another file must not change the output.
   The objects come in this order:
   - first, the sources a lowering rule generates that something waits for;
   - then the components by level: one that waits for nothing is at level 0, any other is one above
     the highest level it waits for;
   - within a level, by package `id`; the entries of one `forEach` in the order of the list; the
     parts one entry lowers into in the order its rule emits them;
   - the objects of a component's traits follow its own, in the order the traits are written. Inside
     a component, its objects come in the order its code writes them, and a test pins that order.

   Two kinds of object stand apart. The one `ExternalSecret` that several `secret` traits share
   belongs to no component. In a build of one level with no generated source it stands with the
   first component, in output order, that declares it, at that trait's place. In any other build it
   comes after the generated sources and before level 0; several of them by the level of the first
   component that declares each, then that component's place, then the order of its traits. A
   synthesized NetworkPolicy comes after the objects of its level, and in a build of one level after
   all objects. The order of several policies of one level is fixed, and no short rule reads it from
   the package.
7. **A package digest.** SHA-256 over sorted lines, each ending in a newline: one line
   `doc <kind> <name> <sha256 of the document as compact JSON with sorted keys>` per package
   document (a `PackagePart`, which has no name, writes `-` as its name), without the
   `launcher.gokure.dev/path` annotation and, for the `Package`, without `spec.files`, and one line
   `file <path> <sha256 of the file's bytes>` per data file. A data file
   is a `file` line wherever it sits, on disk or inline in `spec.files` (an inline text is hashed as
   its UTF-8 bytes, a `base64:` entry as its decoded bytes), and an example's values and profile are
   data files in both forms. Comments, key order, block or flow style, and which file a document sits
   in do not change it. Lines and object keys are sorted by their bytes, lists keep their order, and
   every hash is 64 lowercase hex digits. The compact JSON is UTF-8 with no space between tokens. In
   a string, `"` and `\` are written `\"` and `\\`; backspace, form feed, newline, carriage return and
   tab as `\b`, `\f`, `\n`, `\r` and `\t`; any other character below U+0020, and U+2028 and U+2029,
   as `\u` and four lowercase hex digits; every other character stands as itself, `<`, `>` and `&`
   included. A null is `null`. A date or a time is a string, quoted or not, as in every document
   launcher reads. A number or a boolean stands as its YAML type, a space and its
   text as written (`!!int 0x1A`, `!!float 1.50`, `!!bool True`), because the same text loads
   differently into a text field and a number field. So `0x1A` and `26` differ. That text is the
   scalar as YAML reads it, without quotes and with its escapes resolved: `!!int "\x31"` stands as
   `!!int 1`. The type is the one `go.yaml.in/yaml/v3` gives the scalar, or the tag written on it, in
   its short form (`!!int`) also where the long form is written; a
   value tagged `!!merge`, which a plain `<<` is, counts as a string. `metadata.annotations` of any
   document, and `spec` of the `Package`, are left out where they are empty or null, or held only
   what is removed. The digest is written `sha256:<64 hex>`. No name or path holds a newline or
   another control character, so no line can be read as two; a space in a path does no harm, as the
   hash at the end has a fixed length. `Load` computes the digest while it reads the package, so every loaded package
   has one, in the first release; `pack` and `unpack` come later. So a directory and its packed file
   have the same digest (§3.9). Because output order never depends on files (item 6), two packages
   with the same digest give the same output for the same values, profile, name, namespace and label domain.
8. **All or nothing.** An error prints nothing to stdout.
9. **Selectors that cannot collide.** Launcher writes three selector labels, and only launcher
   writes them.

   | Label | Value | Unique because |
   |---|---|---|
   | `<domain>/application` | the application name: `shop` | one application name per namespace: two builds with one name are the same application |
   | `<domain>/component` | the component name: `shop-api` | launcher refuses two components with one value inside an application |
   | `<domain>/part` | the name of the component launcher emitted: `shop-api`, or `shop-db-store` for a model's part | emitted names are distinct inside one build |

   A selector that means one part's pods (on a workload, a Service, a PodDisruptionBudget, a
   monitoring object, a pod anti-affinity or spread term) uses all three. A selector that means a
   whole component (a NetworkPolicy and its peers, `ComponentEndpoints`, a model's
   `self.selector`) uses the application and component labels; a `networkpolicy` trait written in a
   model is the exception, and its policy and peers are parts (§6.4). A Service with no `selector`, and a
   trait's selector on a part that runs no pods, takes the pods of its own name, else the one part
   with pods emitted beside it, else the one part with pods of the component. An object a trait
   emits takes the pods that trait emitted (its own before those of the traits it emitted), else
   those of the part the trait is on; a component a trait emitted that is itself split is searched
   first. More than one is a build error that names them; where what is searched may run pods launcher cannot see (a Helm chart, a passthrough
   object), it selects the component.

   The domain is `gokure.dev` by default; a platform that builds through the library may give its own.
   `app.kubernetes.io/version` is the package version without its `v`; the image tag can
   differ and is not a label.
   Launcher treats all three keys as its own and refuses another value under them (the authoritative rule
   of today's component label, `pkg/oam/transform.go`, go-kure/launcher#790). The recommended
   `app.kubernetes.io/*` labels are written as plain labels, and launcher writes none of them into a
   selector; a peer selector the profile gives is written as it stands. No `app` label is written.

   ```yaml {check="snippet"}
   apiVersion: apps/v1
   kind: Deployment
   metadata:
     name: shop-api
     labels:
       gokure.dev/application: shop          # selector
       gokure.dev/component: shop-api        # selector
       app.kubernetes.io/name: shop          # the package
       app.kubernetes.io/instance: shop      # this install
       app.kubernetes.io/component: api      # the component id
       app.kubernetes.io/version: 1.0.0      # the package version without "v"
       app.kubernetes.io/managed-by: kurel
   spec:
     selector:
       matchLabels:
         gokure.dev/application: shop
         gokure.dev/component: shop-api
     template:
       metadata:
         labels:
           gokure.dev/application: shop
           gokure.dev/component: shop-api
           app.kubernetes.io/name: shop
           app.kubernetes.io/instance: shop
           app.kubernetes.io/component: api
   ---
   apiVersion: networking.k8s.io/v1
   kind: NetworkPolicy
   metadata:
     name: shop-api-ingress
   spec:
     podSelector:
       matchLabels:
         gokure.dev/application: shop
         gokure.dev/component: shop-api
     ingress:
       - from:
           - podSelector:                    # written from "component: web" (§6.4)
               matchLabels:
                 gokure.dev/application: shop
                 gokure.dev/component: shop-web
   ```

   Why: before go-kure/launcher#2075 workloads and Services selected on `app: <component>` and the
   generated NetworkPolicies on the component label alone, while uniqueness is checked only inside
   one application (`pkg/oam/component_label.go`). In a shared namespace a Deployment `web` of one
   application and a StatefulSet `web` of another built without an error, and each one's Service, PDB
   and NetworkPolicies also selected the other's pods. A selector cannot be changed after a workload
   is created, so this lands before the first release; nothing is released, so no migration is needed.

---

## 10. Commands

| Command | Reads | Writes |
|---|---|---|
| `kurel build <package>` | The package, `--values`, `--set`, `--profile` | YAML to stdout, or to `-f <file>`; to stderr the Secrets or store keys to fill and the Secrets whose change restarts nothing |
| `kurel validate <package>` | The package: checks it, then builds every entry of `spec.examples`, each with its profile, name and namespace | Findings to stderr; exit code |
| `kurel describe <package>` | The package, `--profile`, `--values`, `--set`, `--name`, `-n` | Two modes. **Without values: what is possible.** Inputs (features with their default state, class inputs with their kinds and aliases), preset groups, every class property with its kinds and the aliases it may take, every `secret` trait with the feature or condition it depends on, every component that depends on a `when` with that condition, the platform questions, the file each part came from (§3.8); with `--profile` also the class each possible alias gets, the hosts usable for each exposure alias (§5.1) and the answer to each platform question. **With values and a profile: what this install produces, and why.** Each component on or off, with the condition and the value that decided it; each class property with the one class it gets and the rule (`serves`, or which fallback); each Secret or store key to fill, with `{namespace}` and `{name}` filled where `-n` and `--name` are given; each fact with its source. It builds nothing to stdout. Both modes are in the first release. The command prints what the library returns (§11): without values `Describe`; with values and a profile the build report of `Build`, the same pipeline as `kurel build`, with no object written. |
| `kurel images <package>` | The package, `--values`, `--set`, `--profile` | Each image once, one reference per line, after the values: what every `image` input gives and what a built-in model picks for a component; `-o yaml` gives the parts, the inputs and the components (§3.3.1). Without `--profile`, a package that asks the platform for something it gives no default for is refused, and the refusal names the flag. |
| `kurel pack <dir>` (later, §12.3) | A package directory | The packed file, to `-o <file>` or stdout (§3.9) |
| `kurel unpack <file>` (later, §12.3) | A packed file | The directory `-o <dir>`; refuses a directory that is not empty (§3.9) |
| `kurel explain <kind>` | Nothing, or `--package <dir>` | The schema of a kind, or of a package's `Schema` |
| `kurel profile check <file>` | A platform file (§5.5) | What it leaves open, to stdout; `-o yaml` gives each entry, with its line and the places that can take it where there are any. Exit 0 with no open point, 2 with open points, 1 for a file that is refused. |
| `kurel profile discover` | A cluster, read-only (§5.5) | A draft platform file to stdout |
| `kurel profile tune <file>` | A platform file (§5.5), and answers on a terminal | The same file with the accepted `#` lines switched on and the typed values written, after a yes. Exit 0 when written or with no open point, 2 when nothing is written and open points are left, 1 for a file that is refused or no terminal. |
| `kurel init <dir> --name <package name>` | Nothing | The smallest package of §3.2 (one `image` input and one `webservice` component), a `values.yaml` with that image, and one example with an empty profile. Nothing else. The directory is made where there is none, and holds nothing but hidden entries; no file is written over. |

Every command that reads a package takes either form, a directory or a packed file.

A command that builds names in one run each mistake it can find, not only the first: every value that the
declarations refuse, and every refused property and component of a build. A mistake that could follow from
another is left out, and the report then says that more may show up. The order is that of the documents,
and the exit code is that of one mistake.

`kurel build` flags: `--name` (default: the first label of the package name), `-n/--namespace`
(default `default`), `--values <file>` and `--set <path>=<value>` (repeatable, in order),
`--profile <file>` (default: the empty profile), `-f <file>`. Every choice about the application is a
value; the flags only give values, the build's identity and the platform file.

`kurel validate --values ... --profile ...` runs one full build and discards the output: it says
whether a package can go to a given cluster.

In both forms, and for a package with no examples, `validate` first reports what it reads in the
package without building it (`Inspect`, `pkg/kurel/inspect.go`): a `.yaml`, `.yml` or `.json` file that
is neither a package document nor named by one as an error (§3.1), and as warnings a component's image that is not read from
an `image` input (§3.3.1) and a component's name without `self.name` (§3.4). Neither warning is given
where the text does not say where the value comes from: it reads a local, another component, its loop
variable or `inputs` whole. An error stops no build, and the command exits with 1.

Of these commands, `build`, `validate`, `init`, `images` and `describe` are built
(go-kure/launcher#2081). `describe` with `--values`, `--set` or `--defaults` says what one install
produces; `--defaults` is the install with the package's defaults only. Without one of the three it
says what the package can do, as `Describe` (§11) returns it: it lists no preset groups, which are not
built, and names the package's documents, not the file of each input and component.

With values `describe` prints the package and version, the install name and namespace, the platform file and
the value sources; each feature of the package, on or off, with who decided it (the default, a values
file or a `--set` path); each component built, with its type, its name and the `when` and `forEach` of its
entry and what they read, each entry's traits that have a `when`, added or left out, and each entry not
built, by `id`, with its `when`, `forEach` and reads; the package's checks, all passed; the class of each class property
and its rule; the
platform questions with their answers, and who states a fact; the host names the routes answer on, by
component; the Secrets or store keys to fill, each with the components that declare it; the
Secrets whose change restarts nothing; the Jobs and CronJobs that read at each run; the peers left
out, the warnings, the API kinds, and the objects by kind and name, the members of a `kind: List` in
place of the list.

A component that reads a Secret without declaring it is not named as a reader: a `postgresql`
component that takes a declared Secret as its `credentialsSecret` reads it, and only the components
with the `secret` trait are listed. A route that another object writes, such as one of a `manifests`
component, names no host, and neither does a `grpcroute` or a `tlsroute` component: the hosts are those
of `ingress` and `httproute` routes. A host is listed for the address a route takes: a canary Ingress takes none of
its own, so its component has no row, and the default backend of an Ingress that also has rules adds no
`every host name` row. A read shows a boolean, a number, an `enum` value, a class alias or a platform
answer, and any other text as `(text)`; a secret given as a number or a boolean is shown. The report does not
hold the following, so they are not printed: the checks and conditions inside the package's `Model` and `Trait`
documents, the file a part came from, and preset paths. `build` prints
the Secrets or store keys to fill, the Secrets whose change restarts nothing and the warnings.

---

## 11. Library surface for a platform service

A platform service calls the library, not the command. The package `pkg/kurel` exists with a
transitional `Render` (`pkg/kurel/render.go`). This design adds:

| Call | Does |
|---|---|
| `Load(fs.FS)` and `LoadDocuments([][]byte)` | Reads a package from files, or from documents a service stores. Returns the package and its digest (§9 item 7), computed while loading (first release). |
| `Describe(ctx, input)` | Inputs schema, exclusive groups, the class inputs and class properties with their kinds and aliases, the conditions, the `secret` traits with their assumed Secret names and store keys, the platform questions (every `platform.*` call with its literal argument, a `platform.domain` over a class input listed once per alias), the image of every `image` input that has a default, and the documents of the package; with a profile, the class each alias gets and the answer to each question. A class property that an expression writes has its own aliases where the expression is a string literal, a conditional of those, or a read of a class input, and otherwise every alias the property takes. No values. First release: `kurel describe` prints its result and computes nothing of its own. |
| `Pack(pkg)`, `Unpack(documents)` | The two forms of §3.9. *Later (§12.3).* |
| `Expand(ctx, transformer, pkg, name, namespace, values, profile)` | Checks the values and evaluates the package into an OAM Application. The caller gives the `oam.Transformer`, with its kinds registered and declared. |
| `InputImages(ctx, pkg, values, profile)` and `Images(ctx, transformer, pkg, name, namespace, values, profile)` | The images of §3.3.1, each once. `InputImages` gives those of the `image` inputs and builds nothing. `Images` adds the ones a built-in model picks for a component; it evaluates the package as `Expand` does, so it needs the same arguments. |
| `Build(...)` | `Expand`, the pipeline with every built-in registered, the checks on the final objects. Returns the objects and a report. |
| `Transformer.CanFill(traitType, profileSpec)` | Says what a profile lacks for a trait type, nothing when it can fill it: each top-level class property needs a class with a `type` in its `of` list, and each API kind the trait states needs to be served, by `apis` or by a class of the same group and version (a `networking.k8s.io/v1/NetworkPolicy` only by its own `apis` entry). A built-in states every kind it can write outside Kubernetes' own groups, and none of those groups, so none is asked for. A gap can be too strict: `monitoring` without rules, on a component with a Service, writes only a VMServiceScrape, yet a profile that lists only that kind gets VMRule and VMPodScrape as gaps. A need of one use only is not checked. |
| A JSON Schema conversion | Turns a property schema, and the whole schema of a trait or a component, into JSON Schema 2020-12 (below). |

**The JSON Schema.** Launcher publishes the JSON Schema of what it defines, so a consumer copies no
schema field by field. Launcher publishes the facts it owns under `x-launcher-*` keys, each a constant
of `pkg/oam/jsonschema`. The facts:

- the type's qualified name and level;
- the contract's family, version and deprecation;
- the platform-reserved flag, on exactly the nodes where launcher enforces it (a declared property,
  an object's value schema and an array item's properties), `BoundedBy`, `Derived` and `DerivedKind`;
- a class property's `of` (`x-launcher-of`), and a trait's API kinds (`x-launcher-api-kinds`): the
  `group/version/Kind`s its needs state, for a built-in trait those it can write outside Kubernetes'
  own groups; a need of one use only is left out.

JSON Schema has no class type, so a class property appears as `type: string` plus the key that
carries its `of` list. A consumer adds its own facts by walking the output, under its own keys.

What a service can rely on:

1. **Same inputs, same output, through `Build`.** A conformance suite pins it: each case is a
   package, values, a profile and the expected YAML or error. One exception today: the YAML library does
   not order all keys that hold digits consistently (`x001`, `x00a` and `x01`, or digit runs of 19 digits
   or more), so such keys of one mapping of an object can be written in another order
   (go-kure/launcher#2131).
2. **`Expand` gives the same OAM Application.** A service that runs it through its own pipeline
   changes the objects only by its own settings. The refusals of §9 (network, Helm) belong to
   `Build`; such a service decides them for itself.
3. **The report says what the build depended on:** every feature and who decided it, what each
   condition of a component or trait read, every check passed, every platform
   question with its answer, every class property and the class it got (by `serves` or by fallback),
   every API kind needed, the host names of the routes (with the gaps of §10), every Secret or store key to fill with
   the components that declare it, every Secret whose change does not restart a workload that reads it, every preset path skipped,
   every synthesized NetworkPolicy written or omitted. `kurel describe` with values and a profile
   prints this report (§10), so the command and a service read the same answers; the command leaves out a
   condition or a fact that holds a value of a Secret. `Build`'s report
   holds these today except the preset paths (presets are not built); a written policy is in the
   objects.

**A library option, not part of the package format: a consumer's own API group.** The package
format and the kurel command accept `launcher.gokure.dev` only. A service that uses launcher as a
library may keep documents of its own in its own API group (`apiVersion: apps.example.org/v1`): the
library's parser takes the accepted group as a parameter, so the service reuses launcher's types
and does not copy them. kurel does not read such a document. Today the validator accepts launcher's
group only (`pkg/oam/validate.go`). The label domain of §9 item 9 is the other library option.

---

## 12. What changes in launcher

### 12.1 The list

| # | Area | Change | Today |
|---|---|---|---|
| 1 | Model engine | Rename `spec.values` to `spec.locals` and `spec.parts` to `spec.components` in `Model` and `Trait`, the shipped models, examples and docs. Remove `spec.celEnv`. | built: the two renames and the `celEnv` removal (`pkg/oam/model/types.go`, `load.go`) |
| 2 | Model engine | Every declared field present at every depth, in list items too: its value, its default, or `null`. `default` with `required` refused. | `pkg/oam/model/rule.go`, `schematype.go` |
| 3 | Model engine | Features: the group key `enabledByDefault`, the reserved field `enabled`, the implied `requiredWhen` on the group's required fields, the guard check for reads of those fields, `exclusive` counting enabled features. | built (go-kure/launcher#2072), `pkg/oam/model/feature.go`, `guard.go` |
| 4 | Model engine | `spec.checks` in `Model`, `Trait` and `Package`. | built (`pkg/oam/model/checks.go`) |
| 5 | Models | `spec.traitsTo`; forward outer traits; object-wide traits to every component of any model. A code comment at the routing site names the routing table per trait kind as the planned extension (§6.2). | built (go-kure/launcher#2058), `pkg/oam/model/traits.go` |
| 6 | Profile | Add `apis` (three precisions) and `facts` (well-known, and `custom`); replace `capabilities` by `classes`, a list of entries with `name`, full `type`, `serves`, `default` and the type's settings (`namespace`, `tls`, `hostnames` on a Gateway; `zones` on an issuer; `keyPattern` on a store); a class's type counts as a served API; the `reloader` section; the `metrics` section with `trafficFrom`; remove `gitopsEngine`. | partly: `apis`, `facts`, `classes` and `metrics` are built, and `capabilities` and `gitopsEngine` are gone; the profile has no `reloader` section yet (`pkg/oam/profile.go`) |
| 7 | Traits, schema | The schema type `class` with `of`, on trait properties, model properties and package inputs. Each built-in trait declares its class property this way; `scope` and the `CapabilityDefaults` key lists go. Aliases from the vocabulary per API kind; the fallback table; an alias outside the list is a load error. Alias `shared` sets ReadWriteMany unless `accessModes` is written. The `pvc` trait gains `mountPath` and mounts its claim, as `configmap` does. `postgresql` gains `storage.class`. | the class properties of the built-in traits (go-kure/launcher#2076) and `storage.class` of `postgresql` (go-kure/launcher#2079) are built, and `scope` and the key lists are gone, `pkg/oam/class.go`; `pkg/oam/transform.go`, `pkg/oam/builtin/components/persistentvolumeclaim.go`; the `pvc` trait's mount is in `pkg/oam/builtin/traits/pvc_mount.go` |
| 8 | Build | Check final objects against `apis` and the class types; one namespace; refuse fetches, the Helm kinds and Flux's Helm objects in a package build; check each route host against the Gateway class's `hostnames` or the issuer class's `zones`, by TLS mode. | built for `Build` (`pkg/oam/package_build.go`, `pkg/oam/builtin/traits/expose_rule.go`), where a Gateway class with `tls: listenerSet` is still refused; `kurel build` and `kurel validate` call it |
| 9 | Package | The new `Package` document; the any-layout loader; the `platform.hasAPI`, `platform.hasClass` (API kind and alias), `platform.domain` and `platform.fact` functions with literal arguments; `files` (text and base64, inline and on disk), `examples` (with profile, name and namespace), `self.*`; preset groups selected by the value `presets`, with the no-overlap check, and presets that fill only enabled features; the `secrets` value with `store`, `secretName`, `remoteKey` and `properties`; the `facts` value, which may add a fact the profile does not state and is refused for a fact the profile states, with the source of each fact in the report. | built (`pkg/kurel`, `pkg/oam/model`), except preset groups: the value `presets` is refused as not supported yet (`pkg/kurel/values.go`); and the report gives the source of a fact only where an expression asked for that fact with `platform.fact` |
| 10 | Library | `Load` (with the digest, row 25), `LoadDocuments`, `Describe`, `Expand`, `Build`, the report, the conformance suite; the fill check. `kurel describe` consumes `Describe` and the report. | built: `Load`, `LoadDocuments`, `Describe`, `Expand`, `Build` with its report, the fill check and the conformance suite (`pkg/kurel/testdata/conformance`) are in `pkg/kurel` and `pkg/oam/canfill.go`; `kurel describe` is row 31 |
| 11 | Command | `build` takes a package only; new `validate`, `describe` (with `--name`, `-n`), `explain`, `init`. | partly: `build` takes a package only, and `validate`, `init` and `describe` are built (`pkg/cmd/kurel/`); `explain` is new |
| 12 | Removed | `${name}` substitution into `app.yaml`, the two-file package, `kind: EnvironmentSet` and `--environment`, `--model`, `--capability-def`, `kurel config`; a component's `annotations` field. | gone: `${name}` substitution, the two-file package, `kind: EnvironmentSet` and `--environment`, `--model`, `--capability-def`, `kurel config`, and the `annotations` of a `Package` component; a component of an `Application` or of a `Model` still has the field (`pkg/oam/types.go`, `pkg/oam/model/types.go`) |
| 13 | Docs | A terms page with the names of §2; `EnvironmentPolicy`, `base` and `composite` as names in code. | built (`docs/terms.md`) |
| 14 | Profile | `spec.policy`: the document form of the existing policy interface (§5.6). | partly: the pod security switches (`pkg/oam/profile.go`, `pkg/kurel/policy.go`); the other groups are not built |
| 15 | Command | `kurel profile discover`, writing each class with its exact type and the TLS mode of each Gateway (§5.5). | built: `pkg/discover`, `pkg/discover/cluster`, `pkg/cmd/kurel/profile.go` |
| 16 | Library | The accepted API group as a parser parameter (§11). | `pkg/oam/validate.go` |
| 17 | Model engine | Enable cel-go's Encoders, Math, Regex, Sets, Network and two-variable comprehensions at pinned versions, with optional types; launcher's own `sha256`, sorted `json.encode`, and `quantity` with `string(quantity)`; the stored function list updated; a twice-built byte comparison per function (§8.1). | `pkg/oam/model/celenv.go`, `testdata/celenv1-functions.txt` |
| 18 | Build | The automatic `checksum/<name>` pod annotation for a ConfigMap or Secret the build generates, over the exact bytes of §8.4, on Deployments, StatefulSets and DaemonSets only; the `reloader` section for `secret` traits; the report lines for Jobs and for a Secret whose change restarts nothing (§8.4). | built for `Build` (`pkg/oam/package_restart.go`), except the `reloader` section |
| 19 | Docs | An "Expressions" page on the docs site, with the Helm comparison (§8.3). | built (`docs/kurel/expressions.md`) |
| 20 | Traits | The `secret@v1` trait: one Secret per name, the equality rule for two declarations, per-key `env` and `file` delivery, an `ExternalSecret` through the existing `external-secret` code where the profile has a store, the printed list otherwise; the store chosen by the values or the profile default; the key order values, `keyPattern`, default; the printed "put ... at ... in store ..." line (§7). It replaces today's `secret` trait, which writes a Secret from values in the document. | partly: the trait is in `pkg/oam/builtin/traits/secret.go`, a package's values, reads and optional secrets in `pkg/kurel/secrets.go` and `pkg/oam/model/secrets.go`; the list as data is `PolicyResult.Secrets`; `build` and `describe` print the list and lines (`pkg/cmd/kurel/report.go`) |
| 21 | Vocabulary | One table of aliases (API kinds, meaning, fallback) and well-known facts; `kurel validate` checks against it; the docs page "Vocabulary" is generated from it (§5.1). | built (`pkg/oam/vocabulary.go`) |
| 22 | Inputs | The built-in input type `image`: parts, `.ref`, a string split into parts, merge by part; the `allowedRegistries` check on the `registry` part; `kurel images`; the `validate` warning for an image not read from an image input (§3.3.1). | built: the input type (`pkg/oam/model`), `kurel images` (`pkg/cmd/kurel/images.go`), the `validate` warning (`pkg/kurel/inspect.go`) and the `allowedRegistries` check on image registries (`pkg/oam/builtin/components/enforce.go`), which runs for a caller of the transformer whose environment policy lists registries (a `kurel build` lists none) |
| 23 | Package | The `Schema` kind, usable as an input type in a `Package` and a `Model` (§3.3.2). | new |
| 24 | Package | `PackagePart` and its merge rules; locals computed in the order their reads need; component order by level over reads and declared dependencies, within a level by `id`, `forEach` entries in list order, never by document or file (§3.8, §9 item 6). | `PackagePart` new; a package's locals and entries are read in the order their reads need (`readOrder`, `pkg/oam/model/package.go`), and `Build` orders the components (`pkg/kurel/engine.go`, `pkg/oam/ordering.go`) |
| 25 | Library | The content digest of §9 item 7, computed in `Load`. `kurel pack` and `kurel unpack`, `Pack` and `Unpack` (§3.9) come later (§12.3). | built (`pkg/kurel/digest.go`) |
| 26 | Labels | Every selector on `<domain>/application` plus `<domain>/component`, and `<domain>/part` beside them where it means one part's pods, in every built-in kind; the synthesized NetworkPolicies and their component peers on the first two (a peer selector the profile gives is written as it stands); the authoritative rule for the application and part keys; `app.kubernetes.io/*` as plain labels; no `app` label; `TransformContext.ComponentLabelKey` removed (it has no partner for the application key) (§9 item 9). | `pkg/oam/builtin/components/common.go`, `pkg/oam/netpol_synthesis.go`, `pkg/oam/transform.go` |
| 27 | Traits | An object a trait creates is named `<component>-<trait name>` (§3.4). | built (go-kure/launcher#2075), `pkg/oam/builtin/traits/authored_name.go` |
| 28 | Traits | Exposure through a Gateway in mode `gateway` (HTTPRoute only) or `listenerSet` (ListenerSet, Certificate, HTTPRoute on the ListenerSet) (§5.1). | partly: mode `gateway` is built, `listenerSet` is not (`pkg/oam/profile_classes.go`) |
| 29 | Model engine | `components.<own id>` readable in a component's own traits (§3.5). | built in a package (go-kure/launcher#2073), `pkg/oam/model/order.go`; a model reads earlier entries only |
| 30 | Profile | A kind that only an add-on acts on (`networking.k8s.io/v1/NetworkPolicy`) counts only with its exact `apis` entry, never through a class type, a `group` or a `group/version` entry; launcher keeps that list (§5.1, §5.4). The domain of a Gateway class: its only wildcard, or `preferred` (§5.1, §5.3). | built (`pkg/oam/profile_classes.go`) |
| 31 | Command | `kurel describe` in two modes: without values (what is possible) and with values and a profile (what this install produces, and why) (§10). Both print what the library returns: `Describe`, or the report of `Build`. | built: with values `pkg/cmd/kurel/describe.go`, without values `describe_package.go`, which lists the documents, not the file of each input and component |
| 32 | Profile, build | `spec.networkPolicies: unenforced`; the five cases of §5.1 (synthesized omitted with a report line, authored an error, neither an error, both a profile error); `platform.hasAPI` false under `unenforced`. | built (`pkg/oam/package_build.go`) |
| 33 | Profile, traits | `trafficFrom` on Gateway and IngressClass classes, replacing the trait setting `networkPolicy.trafficSources`; `discover` suggests it (§5.1, §5.5); peers by `component: <id>` in the `networkpolicy` trait (§6.4). | built: the class field (`pkg/oam/profile_classes.go`) and the component peers (`pkg/oam/builtin/traits/networkpolicy.go`); a draft suggests it for a Gateway and an IngressClass class (`pkg/discover`) |
| 34 | Model engine | `components.<id>` readable from locals; the implied order edge of a read, none from own traits or peers; the read-cycle error; the four guard places (§3.3, §3.5). | built in a package (go-kure/launcher#2073), `pkg/oam/model/order.go`, `pkg/kurel/order.go` |
| 35 | Build | Every failing check reported (§3.6); the shared Secret's labels (§7.1); the `expose` object and listener names (§3.4); `app.kubernetes.io/version` from the package version (§9 item 9). | partly: the failing checks of a document are reported together, except a check that cannot be evaluated after a failed local and the checks a build limit stops before (`pkg/oam/model/checks.go`), the shared Secret carries the application labels only (`pkg/oam/component_ownership.go`), the `expose` objects take the names of §3.4 (`pkg/oam/builtin/traits/expose_rule.go`) and the version label is written unless no label value can hold the version in its label form, without a leading v and with an underscore for a plus sign (`pkg/oam/plain_labels.go`); the listener names come with mode `listenerSet` (row 28) |
| 36 | Inputs | `enabledByDefault` on the input only, refused in a `Schema` (§3.3.2); an image string replaces every part (§3.3.1); `kurel images` lists a built-in model's own image (§3.3.1). | partly: `enabledByDefault` below an input is refused (`pkg/oam/model/load.go`), an image string replaces every part and `kurel images` lists a built-in model's own image (`pkg/kurel/images.go`); there is no `Schema` kind yet (row 23) |
| 37 | Traits, build | The `monitoring` trait selects by the selector labels; the synthesized `<component>-allow-metrics` from the profile's `metrics.trafficFrom` on the scrape's pod port, wherever a written NetworkPolicy selects the component's pods; omitted with a report line under `unenforced`; a build error without `metrics.trafficFrom`; `trafficFrom: []` a profile error (§5.1, §6.3, §6.4). | `pkg/oam/builtin/traits/monitoring.go`, `pkg/oam/netpol_metrics.go` |
| 38 | Package | `platform.domain` takes a class input as its first argument; `describe` lists it once per alias (§5.3). | built (`pkg/oam/model/platform.go`) |
| 39 | Library | The JSON Schema conversion with its `x-launcher-*` keys (§11). The class step adds `x-launcher-of` for a class property's `of` and `x-launcher-api-kinds` for a trait's API kinds, and the fill check `Transformer.CanFill`. | built (`pkg/oam/jsonschema/jsonschema.go`) |

### 12.2 Order

| Step | Content (rows of 12.1) | Needs |
|---|---|---|
| 1 | Renames and the `celEnv` removal (1) | Nothing. Do it first: every later example uses the new names. |
| 2 | Inputs and expressions: field states, features, checks, the new functions, own-component reads, reads from locals and their order, the Expressions page (2, 3, 4, 17, 19, 29, 34) | Step 1 |
| 2a | The JSON Schema conversion (39), with no class part | Nothing; it comes before the class step |
| 3 | The vocabulary (21), profile and classes (6, 7, 30), the final-object checks (8), the NetworkPolicy cases and `trafficFrom` (32, 33), the selector labels (26), trait object names (27), the `monitoring` trait and its allowance (37) | Nothing |
| 4 | Outer traits on models (5): done, go-kure/launcher#2058 | Nothing |
| 5 | The package and the library (9, 10, 38), the `secret` trait (20), the two TLS modes (28), image inputs, `Schema`, `PackagePart` (22, 23, 24, 36), the build details (35), the digest in `Load` (25) | Steps 1 to 4 |
| 6 | Restart on change (18) | Steps 2 and 5 |
| 7 | The commands and the removals (11, 12, 13), the two modes of `describe` over the library (31) | Step 5 |
| 8 | Policy in the profile (14) | Step 5 |
| 9 | `kurel profile discover` (15) | Step 3; done |
| 10 | The API group parameter (16) | Independent |

Steps 1 to 4 each improve models on their own and can merge before the package exists. The selector
change (26) goes before the first release, because a selector cannot change on a live workload. The
terms page (row 13) exists for the names in use today (go-kure/launcher#2050).

### 12.3 Later, on purpose

| Not now | Comes back when |
|---|---|
| A converter from a Helm chart to a kurel package | Users ask for help moving a chart. kurel itself never reads a chart. |
| More aliases or well-known facts in the vocabulary (§5.1) | A real package needs a distinction the list lacks. |
| A map of every file under a directory; `semver`, `toml.encode` and the other "Later" functions of §8.1 | A real package needs one. |
| A routing table per trait kind, routing by role (§6.2) | One target per model proves too little. |
| Distribution, dependencies between packages, a package inside a package (go-kure/launcher#35): packages and shared schemas as **OCI artifacts in a registry**, with their own media type (§3.3.2, §3.9) | After the format is stable. |
| Launcher-shipped schemas (a database connection, a mail server) in the vocabulary; schemas from another package (§3.3.2) | Two real packages need the same object, or package dependencies exist. |
| A kurel manager in Renovate, if its Helm values manager does not find image inputs (§3.3.1) | The first package repository wants automatic image updates. |
| `kurel pack` and `kurel unpack` (§3.9) | The package format has settled. The digest of §9 item 7 is built now, in `Load`, so both forms will compare. `pack` cannot write a parsed YAML tree as it is: `go.yaml.in/yaml/v3` adds a line break inside a folded `>-` text. |
| `madeBy: <component id>` on the `secret` trait: a Secret another component of the build makes, such as the database operator's login Secret | Users ask for dev installs with nothing to create by hand. |
| A `default` member of an `exclusive` group, switched off when another member is enabled | Switching between two members takes users more than the lines the build error names. |
| The other "later" rows of §14 (Gateway mode `listenerSet`, the `reloader` section, Sets and Network functions, `explain`, the API group parameter, presets, `Schema`, `PackagePart`, policy in the profile) | The event in each row of §14. |
| A function that returns every usable domain of a class as a list (§5.3) | A package needs more than one domain of a class. |
| A new `apiVersion` with another function list (§8.3) | A function must change meaning after the first stable release. |

---

## 13. To settle in the build

Each line is decided in the pull request that builds it, against the code.

- Whether Renovate's Helm values manager finds an image map below `inputs.<name>.default` (§3.3.1).
- The file `unpack` writes for a `PackagePart` that has no path annotation: a part has no name
  (§3.9).
- A metrics collector whose traffic has no namespace or pod to select (`metrics.trafficFrom`,
  §5.1).
- One ListenerSet listener per host name or per wildcard (§5.1).

---

## 14. First release

The test for each feature is the rule at the top of this page. A second test makes "useful"
concrete: the first release must build the two reference packages, a simple web application with
exposure and configuration ([`hello-web`](https://github.com/go-kure/launcher/tree/main/examples/hello-web))
and a realistic application with a database, persistent storage, secrets and monitoring
([`notes`](https://github.com/go-kure/launcher/tree/main/examples/notes)). The `shop`
application in this page's examples is not the measure: it uses every feature on purpose, and a
normal package uses a subset.

| Feature | Decision | Why | § |
|---|---|---|---|
| Renames (`locals`, `components`), no `celEnv` | **first** | one word per thing in every kind; cheap now, a breaking change later | 8.2, 8.3 |
| Three field states, defaults at every depth | **first** | removes the hand-repeated defaults (`'version' in x ? ... : '17'`) | 3.3 |
| Features: `enabledByDefault`, `enabled`, implied `requiredWhen`, the guard check | **first** | removes the on/off plumbing; prevents a read of an unset field | 3.3 |
| `when`, `forEach`, `exclusive`, `spec.checks` (every failure reported) | **first** | the core of a package; checks prevent a bad combination | 3.5, 3.6 |
| Locals, also reading `components.<id>`; order from reads | **first** | a value written once (the database address); no order to repeat by hand | 3.5 |
| `dependency` policy, output order only | **first** | exists today; the order a reader and a diff see | 3.6 |
| `image` input type, `kurel images` | **first** | every image visible to a reader and an update bot | 3.3.1 |
| Data files: `files`, `filesBase64` | **first** | a config file stays a file | 3.7 |
| Examples, `kurel validate`, a warning for an input field no expression reads | **first** | catches an input that reaches nothing, such as a database name no expression reads | 3.2, 3.3 |
| Profile: `apis`, classes with full type, aliases, the vocabulary, well-known and custom facts | **first** | the portability itself: one package on every cluster | 5.1 |
| `platform.hasAPI`, `hasClass`, `fact`, `domain`; `hostnames` and the host check | **first** | removes per-cluster values; prevents an unreachable host | 5.1, 5.3, 5.4 |
| `platform.domain` with a class input as its argument | **first** | removes a local with one branch per alias, which both reference packages would need for a default host | 5.3 |
| Exposure: Ingress, and Gateway mode `gateway` | **first** | both reference packages expose a component | 5.1 |
| Gateway mode `listenerSet` | later | an Extended Gateway API feature that a Gateway must opt into; mode `gateway` covers the reference packages | 5.1 |
| Selector labels on application and component; no `app` label | **first** | a selector cannot change on a live workload; prevents two applications selecting each other's pods | 9 item 9 |
| NetworkPolicy rules, `unenforced`, `trafficFrom`, peers by component id | **first** | prevents a false promise of isolation; synthesized policies need a source once `rendering` goes | 5.1, 6.4 |
| `monitoring` trait on the selector labels; the metrics collector allowance from the profile's `metrics.trafficFrom` | **first** | the realistic package needs monitoring; prevents a production NetworkPolicy that silently blocks scraping | 5.1, 6.3, 6.4 |
| `secret` trait, ExternalSecret, the printed list | **first** | the realistic package needs secrets; prevents secret values in values files | 7 |
| Automatic `checksum/` for ConfigMaps and Secrets the build makes | **first** | removes the annotation every Helm chart writes by hand | 8.4 |
| The `reloader` section | later | needs a reloader on the cluster; the report already names the Secrets that restart nothing | 8.4 |
| Expression functions: Encoders, Math, Regex, `quantity`, `sha256`, sorted `json.encode` | **first** | the Helm functions real charts use most; each one pinned and tested | 8.1 |
| Sets, Network, two-variable comprehensions | later | only the shop needs them; added when a package does | 8.1 |
| Outer traits on models, Trait Models, `carrierTraits` | **first** | built (go-kure/launcher#2058) or existing | 6 |
| `kurel build`, `validate`, `describe` without values, `init`; the build report | **first** | the build report already says what this install produced and why | 10 |
| `describe` with values and a profile | **first** | reuses the build report: the same pipeline, nothing written; a user asks "what will this install do" before building | 10, 11 |
| `kurel explain` | later | it prints a schema the author wrote or the reference pages hold | 10 |
| `kurel profile discover` | built | removes the platform owner's work, not the author's; a person finishes the draft | 5.5, 10 |
| `kurel profile check` | built | tells the platform owner what is left to finish, before a package's build does | 5.5, 10 |
| Library: `Load`, `Expand`, `Build`, the report, the conformance suite | **first** | a platform service builds through it | 11 |
| Library: `Describe`, consumed by `kurel describe` | **first** | one implementation: the command and a service give the same answers | 11 |
| Library: the JSON Schema conversion with its `x-launcher-*` keys, and the fill check | **first** | a consumer publishes launcher's schemas without copying them field by field | 11 |
| Library: the API group parameter | later | when a service asks | 11 |
| Presets (groups, no-overlap check) | later | a user can pass two values files; presets mostly save the user work, not the author | 3.6 |
| `Schema` | later | removes work only when two inputs share a shape; the reference packages have none | 3.3.2 |
| `PackagePart` | later | the reference packages fit in one `Package`; models already sit in files of their own | 3.8 |
| Package digest, computed in `Load` | **first** | every loaded package has an identity from the start; a service can tell two packages apart | 9 item 7, 11 |
| `pack`, `unpack` | later | needed once packages are distributed as one file | 3.9 |
| Policy in the profile | pod security switches built; the rest later | a kurel build sets no limit today; a platform service passes its own | 5.6 |
| `madeBy` on the `secret` trait | later | removes the hand-made database login on dev installs; the printed list already says what to create | 7, 12.3 |
| A default member of an `exclusive` group | later | saves one line when switching to the external database; the build error already names it | 3.6, 12.3 |

No decided feature fails the rule outright: every "later" row removes work or prevents a mistake for
some package, just not for the two reference packages. A "later" feature comes back on the event in
§12.3, and the format already leaves room for it, so none of them changes what a first-release
package means.

**What the cut saves.** Rows of §12.1 that leave the first release: 14 (policy), 16
(API group), 23 (`Schema`), and parts of 6 (the `reloader` section), 9 (presets), 11 (`explain`),
17 (three libraries), 18 (the reloader), 36 (the `Schema` check), 24
(`PackagePart`), 25 (`pack` and `unpack`; the digest stays) and 28 (`listenerSet`). Rows 31
(`describe`, both modes), 37 (`monitoring` and its allowance) and 38 (`platform.domain` over a class
input) are first release in full, and so is row 39 (the JSON Schema conversion).
