# Design: kurel, the package format and the command-line tool

This page is the design of kurel's package format and of `kurel build`. Most of it is not built yet:
launcher builds what the older kurel pages describe until the new format is released. A pull request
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
| **Class property** | A trait property, or a package input, of the declared type `type: class`, with the API kinds it takes (`of`). Only a class property is resolved through the profile (§3.3, §6.3). | `class` on `pvc@v1` |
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
   `Package`, and no two package documents share a `kind` and a name: that is a load error. The
   package format and the kurel command know this API group and no other.
2. **Every other file is data.** It is read only when a package document names it by a literal
   relative path (§3.7).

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

- A `.yaml`, `.yml` or `.json` file that is neither a package document nor named by one is an error
  in `kurel validate`. This catches a model whose `apiVersion` has a typo.
- A `ClusterProfile` document may sit in a package only at a path that an example names (§3.2). It
  is loaded as a profile for that example, never as part of the package. For the digest it is a
  data file (§9 item 7); in a packed file it is an inline file (§3.9).
- The whole package can be one file: a YAML stream with the `Package` and its models, with the data
  files inline (§3.7). That is the form a service that stores documents works with. `kurel pack` and
  `kurel unpack` convert between the two forms (§3.9).

Today kurel reads fixed names: `kurel.yaml`, `app.yaml`, `models/*.yaml`, `definitions/*.yaml`
(`pkg/cmd/kurel/models.go`, `pkg/cmd/kurel/definitions.go`).

### 3.2 The `Package` document

A package is "a Component Model that can be built on its own, plus a header". It uses the same
engine as a model. The old `Package` (a flat parameter list for `${name}` substitution into
`app.yaml`, `pkg/oam/package.go`) is replaced in place: nothing is released, so no migration.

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
| `metadata.name`, `.version`, `.description` | Identity. The version is `v<major>.<minor>.<patch>`. | yes |
| `spec.inputs`, `spec.exclusive` | Input name to schema (§3.3); groups of inputs of which a user sets at most one, or exactly one (§3.6). | yes |
| `spec.presets` | Groups of named value sets; the value `presets` picks one per group (§3.6). | no |
| `spec.files` | Inline data files (§3.7). | no |
| `spec.locals`, `spec.checks` | A list of entries with `name` and `expr`, each computed once, in the order their reads need (§3.8); a local may read `components.<id>` (§3.5); rules that must hold (§3.6). | yes |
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
validate` warns for a declared input field, at any depth, that no expression reads.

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
missing. Today only top-level defaults are applied, and a nested `default` is accepted and then
ignored (`pkg/oam/model/rule.go`, `scopeInputs`); a top-level input with neither is already
nullable and tested with `== null` (`pkg/oam/model/schematype.go`).

**Rule 2: a group is always there. A group that is a feature declares `enabledByDefault`.**

- `enabledByDefault: false` (off unless switched on) or `true` (on unless switched off) gives the
  group a boolean field `enabled` with that default.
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

Every container image a package runs comes from an input of the
built-in type `image`. So a reader, `kurel images` (§10) and an update bot see every image from the
inputs alone, without building.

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
| `digest` | `sha256:...`; where both are given the reference carries both, and the runtime uses the digest | |
| `ref` | Read only: `registry/repository:tag@digest`, the parts that are set | computed |

**The user may write either form.** A string is split into the parts when the values are read, and
it replaces every part: a part the string does not hold is unset, never kept from the default
(`mirror/shop/api@sha256:...` over a default `tag: 2.3.1` does not keep the tag). Only a map merges part by part, so a user can change only the tag:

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
  by `kurel images` too, with the model as its source: `ghcr.io/cloudnative-pg/postgresql:17
  (model postgresql@v1, component db)`.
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
| The route objects of an `expose` trait, which has no name: the HTTPRoute, Ingress or ListenerSet | `<component>` | `shop-web-app` |
| The Certificate of an `expose` trait, and its Secret | `<component>-tls` | `shop-web-app-tls` |
| A listener of that ListenerSet | the host name, dots as dashes | `shop-example-com` |
| A NetworkPolicy launcher synthesizes for an exposed component (§6.4) | `<component>-allow-ingress-traffic`, as today | `shop-api-allow-ingress-traffic` |

Today the `configmap` trait uses the name the author wrote, as written
(`pkg/oam/builtin/traits/configmap.go`), so two applications in one namespace that each write
a ConfigMap `config` overwrite each other. The rule above makes that impossible.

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
      instances: "${ inputs.database.instances }"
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
    name: "${ self.name }-${ w.name }"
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
| **Every trait takes `when`**, with the same rules as a component's. Launcher has it already: `PartTrait.When` (`pkg/oam/model/types.go`) and `CarrierTrait.When` (`pkg/oam/model/trait_types.go`). | "A certificate only where cert-manager runs" needs no second component. |
| A component or a local may read `components.<id>.name` (and its outputs) of a conditional component only where that condition holds, in one of the four guard places of §3.3 (the `when`, the true branch of `? :`, the right side of `!g \|\|` or of `g &&`), where the test holds every top-level `&&` term of that `when`. The terms are compared as text, so they are written the same way in both places (`pkg/oam/model/README.md`). | No read of something that is not there. |
| **A read of `components.<id>` orders `<id>` first**. The reading component comes after `<id>` in the output; a local that reads it passes that order on to every component that reads the local. A read cycle is a load error that names each read. | The order follows the reads, so the author never repeats them in a policy. |
| **Inside a component's own traits, `components.<own id>` is readable**: its name and its outputs, such as `components.db.rw_service.name` (`pkg/oam/model/README.md`). Such a read adds no order. | A trait does not rebuild the name by hand. *To settle in the build: that a component's outputs depend only on its name, because the traits run before its objects are finished.* |
| A peer named in a traffic rule (§6.4) adds no order. | Two components that talk to each other both ways are no cycle. |
| The loop variable has to be part of the name. No other component can read a looped component. | Names must be unique. |

```yaml {check="snippet"}
# a local read by two components: written once. Each guard holds the when of what it reads.
locals:
  - name: database
    expr: >-
      ${ inputs.database.enabled
         ? {'addr': components.db.name + '-rw:5432', 'name': 'app'}
         : (inputs.externalDatabase.enabled
            ? {'addr': inputs.externalDatabase.host + ':' + string(inputs.externalDatabase.port),
               'name': inputs.externalDatabase.database}
            : {'addr': '', 'name': ''}) }
components:
  - id: api
    type: webservice@v1
    properties:
      env:
        DATABASE_ADDR: "${ locals.database.addr }"     # api comes after db: the local reads components.db
        DATABASE_NAME: "${ locals.database.name }"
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
the same field. The schema alone can relate only sibling fields (`pkg/oam/schema.go`).

**Order of components: reads first, then the `dependency` policy.** Most order needs no policy: a
component that reads `components.db.name` already comes after `db` (§3.5). The `dependency` policy
adds an order that no read states. It is launcher's existing policy shape
(`pkg/oam/property_validate_authored_test.go`):

```yaml {check="snippet"}
policies:
  - name: order
    type: dependency
    properties:
      components:            # each comes after the one above it in the output
        - migrate
        - api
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
a load error. A data file is never evaluated. It holds at most 1 MiB, the limit of a ConfigMap.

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
| Text (valid UTF-8 on disk, or an inline string) | The text | The same bytes, base64-encoded |
| Binary (not UTF-8 on disk, or an inline `base64:` entry) | An error at load: "binary file, use filesBase64" | The bytes, base64-encoded |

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
| `metadata` | Only in the `Package`. A part has no `metadata`. | One identity. |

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

