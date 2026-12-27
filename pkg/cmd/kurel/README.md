# kurel CLI Reference

[![Go Reference](https://pkg.go.dev/badge/github.com/go-kure/launcher/pkg/cmd/kurel.svg)](https://pkg.go.dev/github.com/go-kure/launcher/pkg/cmd/kurel)

`kurel` is an OAM-native package manager for Kubernetes. A package is a directory with one `Package`
document, in any file layout (design:
[`docs/kurel/design.md`](https://github.com/go-kure/launcher/blob/main/docs/kurel/design.md)); a build
takes the package, the values a person gives and the platform file of a cluster, and writes static,
GitOps-ready Kubernetes manifests.

This package defines the `kurel` command tree (`NewKurelCommand`) and entry point
(`Execute`). The completion and version subcommands are provided by
[`pkg/cmd/shared`](https://pkg.go.dev/github.com/go-kure/launcher/pkg/cmd/shared).

## Command tree

```
kurel
├── build <package>                         Build a package into Kubernetes manifests
├── describe <package>                      Say what one install of a package produces
├── images <package>                        List the images a package uses
├── init <dir>                              Start a package in an empty directory
├── validate <package>                      Check a package, build its examples and report what fails
├── completion [bash|zsh|fish|powershell]   Generate a shell completion script
└── version                                 Print version information
```

There are no global flags and no config file.

## `kurel init`

```bash
kurel init ./hello --name hello.example.org
```

Writes the smallest package into the directory: `package.yaml` with one `image` input and one
`webservice` component, `values.yaml` with an image, and `profile.yaml`, the empty platform file of
the one example. `kurel validate ./hello` passes, and `kurel build ./hello --values ./hello/values.yaml`
builds it; stderr prints both commands. `--name` is required.

The directory is made where there is none. One that holds an entry that is not hidden is refused, so
no file is written over; `.git` and `.gitignore` of a new repository do not count.

## `kurel images`

```bash
kurel images ./notes
kurel images ./notes --values prod.yaml --set image.tag=3.3.0 --profile prod-cluster.yaml -o yaml
```

Prints each image of the package once, one reference per line, sorted: what its `image` inputs give
after the values, and what the type of a component chooses, such as the database image of
`postgresql`. A component that is switched off is left out. An image that a component writes itself,
not read from an image input, is **not** listed.

| Flag | Description |
|------|-------------|
| `--values` | A values file. Repeatable, applied in order. |
| `--set path=value` | Set one value. Repeatable, applied after the files. |
| `--profile` | The platform file. Without it, a package that asks the platform for something it gives no default for is refused. |
| `-o, --output yaml` | Each image with its `registry`, `repository`, `tag` and `digest`, the `inputs` that give it and the `models` (type and component) that choose it. |

The command builds no manifests. It takes no `--name` and `-n`: it reads the package as the default
name in the namespace `default`.

## `kurel build`

```bash
kurel build ./hello --profile dev.yaml
kurel build ./hello --profile prod.yaml --values values/prod.yaml --set replicas=3 -n hello -f hello.yaml
```

| Flag | Description |
|------|-------------|
| `--name` | Application name (default: the first label of the package name, `hello` for `hello.example.org`). |
| `-n, --namespace` | Namespace of the objects (default `default`, and stderr says so). |
| `--profile` | The platform file, a `ClusterProfile`. Without it the build uses the empty profile. |
| `--values` | A values file. Repeatable, applied in order. |
| `--set path=value` | Set one value. Repeatable, applied after the files. |
| `-f, --output-file` | Write the manifests to this file instead of stdout. |

How values and `--set` are read is in the library README,
[Checking values](https://github.com/go-kure/launcher/blob/main/pkg/kurel/README.md#checking-values).

**Streams.** The YAML goes to stdout or to the `-f` file, and everything a person reads goes to stderr:

- `namespace "default": no -n given`;
- the values to put in a secret store before applying, one line per secret with its keys, or, where the
  platform file names no store, the Secrets to create in the namespace;
- the Secrets whose change does not restart a workload, each with those workloads, which you restart yourself;
- `omitted: …` for each peer a generated NetworkPolicy left out;
- `warning: …`, which names each generated NetworkPolicy left out whole, with the reason.

The report holds no value of a secret. A Secret's description is the package's text with its
expressions expanded: where it holds a value that the build writes into a Secret, the line says that
the description is left out. A value that the package changes first (encoded, cut, joined from parts)
is not recognised. Only descriptions are checked: a package that puts a secret input into a name or
a path (a host, a path, an object, a key, a remoteKey, a store setting) can show it on stderr. The
manifests do hold the values that the package or the inputs give a `secret` component or an
s3-access credential.

**A build that fails** exits with 1, writes nothing to stdout and leaves the file of `-f` as it was.
Only a stdout that cannot be written, such as a full disk behind a redirect, can leave part of the
stream there.

**`-f`.** The file is replaced in one step: written beside itself and renamed. A symlink is followed. A
new file is owner-only (`0600`), since the stream can carry Secret values; an existing file keeps its
mode. The directory has to exist. Refused: a path that is no regular file, the `--values` or `--profile`
file, a path inside the package (the next build would read it), and an empty value. A build with no
object writes an empty file, so the file never keeps an earlier build's manifests.

**What the command does not build.** An `app.yaml`, with or without `kurel.yaml`, is refused. The
`--environment`, `--environments`, `--cluster-id`, `--model`, `-o/--output` and `--dry-run` flags and the
`config` command do not exist. The library still renders a parsed `Application`
([`pkg/kurel`](https://pkg.go.dev/github.com/go-kure/launcher/pkg/kurel), `Render`).

## `kurel describe`

```bash
kurel describe ./hello
kurel describe ./hello --profile prod.yaml
kurel describe ./hello --profile prod.yaml --values values/prod.yaml -n hello
kurel describe ./hello --profile dev.yaml --defaults
```

It takes the flags of `build` but `-f`, and `--defaults`. Without `--values`, `--set` or `--defaults` it says
what the package can do; with one of them, what one install produces. It writes no manifests, and a refusal
writes nothing to stdout. Examples of both:
[notes](https://github.com/go-kure/launcher/blob/main/examples/notes/build-report.txt),
[hello-web](https://github.com/go-kure/launcher/blob/main/examples/hello-web/build-report.txt).

### What a package can do

Without values nothing is built and no expression is run. The sections, each left out where it has nothing
to say:

- the package, its version and description, and the platform file;
- `Inputs`: each setting and feature with its type, its default or whether a feature is on, its allowed
  values and description, `[]` for what an item of an array is and `*` for what a value of an open map is,
  whether an object takes other keys, which of its fields go together or are required only with another,
  and which inputs exclude each other;
- `Classes`: each place that takes a class alias, its API kinds and aliases; a place that an expression
  computes says so, with every alias it takes. With `--profile`, below each place, what each alias gets on
  that cluster, and what a place with no alias gets: the class, its kind, the rule, and the host names it
  takes;
- `Depends on a condition`: the components and traits with a `forEach` or a `when`, as written;
- `Secrets`: each Secret a build can ask to fill, its keys, the store entry that holds it, and what reads it;
- `Platform questions`, with the answers of the platform file;
- warnings, and the package's documents.

`--name` and `-n` fill in the Secret names and store keys; a part not given stays `{name}` or `{namespace}`.
A line `if needed, a build says: ...` names a refusal a build can give for that class, store or platform
call: only a build says whether it does.
The descriptions, defaults and conditions are the package's own text: one that would break its line is
quoted, a Secret's description is put on one line, an image default is shown as its reference, and a
default that is a list or a map as JSON.

### What one install produces

The package is built as `build` builds it, and what that build decided is written in place of the manifests.
`--defaults` is the install with the package's defaults only, and goes with neither `--values` nor `--set`.
What the library refuses to build is refused here with the same words. The sections, each left out where it
has nothing to say:

- the package and its version, the install name and namespace, the platform file and the value sources;
- `Features`: each feature of the package, `on` or `off`, and who decided it: `default`, the values file, or the
  `--set` path that wrote its `enabled`;
- `Components`: each one built, by `id`, with its type, its name, the `forEach` and `when` its entry
  declares and, after `because`, what they read. Under it each trait of the entry that has a `when`, `added` or
  `left out`, the same way; `#2` says it is the entry's second trait of that type. `Not built`: the entries that
  gave none;
- `Checks`: the message of each of the package's `spec.checks`, all of which `passed`;
- `Classes`: each class property, its API kind, the alias, the class it got and how (`serves`, `default`,
  `fallback`, `named` or `copyStorageClass`). A line that repeats an earlier one is left out;
- `Platform questions`: what the package asked, the answer, and for a fact who states it;
- `Hosts`: the host names the install's routes answer on, by component, or `every host name`. A route that a
  `manifests` component or a custom resource writes is not read, and neither is a `grpcroute` or `tlsroute`
  component: the hosts are those of `ingress` and `httproute` routes. A canary Ingress takes no address of its
  own, so its component has no row, and the default backend of an Ingress that also has rules adds no
  `every host name` row;
- the Secrets or store keys to fill, each with `read by` and the components that declare it, and the Secrets
  whose change does not restart a workload. A component that reads a Secret without declaring it, as a database
  takes its `credentialsSecret`, is not named;
- `Read at each run` (Jobs and CronJobs that read a ConfigMap or Secret), peers left out, warnings, the API
  kinds and the objects by kind and name. The members of a `kind: List` in a `manifests` component are listed
  in place of the list.

A value a condition read is shown for a boolean, a number, an `enum` value, a class alias and a platform answer;
any other text prints as `(text)`, so a secret given as a number or a boolean is shown. It does not print the file
a part came from, preset paths, or the checks and conditions inside the package's `Model` and `Trait` documents:
the build report does not hold them. A description, a condition and what it read, a check's message, the answer to a fact, a feature's name or
source, a host name, a component's name in `Hosts` or `read by`, an API kind, or an object's kind or name that
holds a value the build writes into a Secret is left out, with the limit of `build`'s messages: a value that the package changes first or spells another
way, as with an escape in a condition, is not recognised.

## `kurel validate`

`validate` builds every entry of `spec.examples` with its profile, values, name and namespace, in the
order of their names, and writes no manifests. One that fails does not stop the others:

```text
example laptop: ok, 5 objects
example prod: failed: <why>
Error: 1 of 2 examples failed
```

A package with no examples is loaded and nothing is built; the command says so, and exits with 0 unless
the check below finds an error or the package does not compile. With
`--values` or `--profile` it runs one build with those instead of the examples, and says whether the
package can go to a given cluster.

Before the builds, in both forms and for a package with no examples too, it prints what it finds in the package
without building it:

```text
error: stray.yaml: is neither a package document nor named by one
warning: spec.components[0].name: the name does not hold self.name, so two installs in one namespace ask for the same name
warning: spec.components[0].properties.image: the image is not read from an input of type image, so `kurel images` and update bots do not see it
```

An error stops no build, and the command exits with 1. A warning does not change the exit status. What each
finding covers is in the library README,
[Inspecting a package](https://github.com/go-kure/launcher/blob/main/pkg/kurel/README.md#inspecting-a-package).

## What a build does

All built-in component and trait handlers are registered automatically (by `NewBuiltinTransformer` in
`pkg/kurel`, through `builtinComponentHandlers()` / `builtinTraitHandlers()`, which return the library's
exported sets from `pkg/oam/builtin/registry`, unfiltered; `pkg/kurel/testdata/builtin-registries.txt`
pins the set, `TestBuiltinRegistries_TypesUnchanged`), alongside the built-in lowering rules: the trait-position ones
(`builtinTraitLoweringRules()` — currently just `expose`, registered via
`RegisterBuiltinTraitLowering` rather than `RegisterBuiltinTrait`) and the
component-position ones (`builtinComponentLoweringRules()` — `worker`,
`webservice`, `postgresql`, `helm` and `oci`, registered via `RegisterBuiltinComponentLowering`).
`worker` lowers to a `role-deployment` component plus, unless `topologySpread: false`, a
synthesized `topology-spread` trait. `webservice` lowers to a same-name `role-deployment`
and `service` pair, deployed as one component, with the same `topology-spread`
treatment on the `role-deployment`. Unless `serviceAccountName` is authored, both also
emit a same-name `serviceaccount` member for the component's ServiceAccount, and
turn each claim a `pvc` volume describes into a synthesized `pvc` trait on the
`role-deployment` member (go-kure/launcher#702), so `builtinComponentHandlers()` must
register `serviceaccount` and the `pvc` trait handler must be registered. `postgresql` lowers to a `cnpg-cluster`
(plus `cnpg-objectstore` for a backup and for an inline recovery source, `cnpg-pooler`, one `cnpg-database` per database
and one `cnpg-scheduledbackup` per backup schedule when authored), with a post-policy step on the `cnpg-cluster` for the values
postgresql derives after the policy; nothing besides the rule needs registering
for it. `helm` lowers to a `helmrelease` (plus a generated
`helmrepository`, `ocirepository`, `gitrepository` or `bucket` for an inline
source, shared within the document)
or, under `delivery: template`, to a `helmtemplate`. `oci` lowers to an
`ocirepository` and a `fluxcd-kustomization` (go-kure/launcher#784): a same-name
pair deployed as one component, or, when several `oci` components in the document
use the same artifact, version and interval with the same registry access, one
shared `ocirepository` they all reference. So `builtinComponentHandlers()` must register `ocirepository` and
`fluxcd-kustomization`, the kind-named projection of the Flux `Kustomization`,
authorable on its own; the `oci` fixture under `pkg/kurel/testdata/` builds the pair. The built-in application policy
handlers are registered too (`builtinPolicyHandlers()` — `dependency` and `placement`,
registered via `RegisterPolicy`). Every registered handler and rule
declares a `PropertySchema` for its user-facing properties, so every authored
component's, trait's and policy's properties are validated against it before dispatch
(a misspelt policy key such as `teir` fails the build). A Policy Kind with no built-in handler —
including `app-dependency`, which orders one application after others and has nothing to
order against in a single-application build — fails with `no handler for Policy Kind`.
The `reconciliation` and `health-checks` policies and the `fluxcd-patches` and
`fluxcd-postbuild` traits configure how Flux delivers an application, which launcher leaves
to the consumer that delivers it (go-kure/launcher#781): `build` has no handler for them, and
the `no handler for Policy Kind` or `no handler for Trait Kind` error says so.
Policies shape the bundle tree, which `kurel build`'s manifest
output does not include; see
[Policy Handlers](https://pkg.go.dev/github.com/go-kure/launcher/pkg/oam/builtin/policies).
See
[Component Handlers](https://pkg.go.dev/github.com/go-kure/launcher/pkg/oam/builtin/components)
and [Trait Handlers](https://pkg.go.dev/github.com/go-kure/launcher/pkg/oam/builtin/traits)
for the full catalogue; the `deployment` component — the kind-named projection
of `appsv1.Deployment`, since go-kure/launcher#1629 the whole `DeploymentSpec`
strictly decoded (the reshaped form belongs to the role-named `webservice` and
`worker`; the `daemonset` component takes the whole `DaemonSetSpec` the same way) —
the `service` component — the kind-named projection of `corev1.Service`,
emitting only a Service in front of pods another component owns —
the `job` component — a run-to-completion workload, since go-kure/launcher#1629 the
whole `JobSpec` strictly decoded, as `cronjob` is the whole `CronJobSpec` — and the
`security-context` trait were added in this release. The `topology-spread`
trait (launcher's default spread constraints on any typed Deployment a
component generates, from its post-policy replica count, or the matching
`scaler`'s `minReplicas` under a `scaler`) is registered the
same way. The `force-replace` trait (opt-in: it lets the delivering engine
replace an object on an immutable-field change, e.g. so a `job`
can be updated in place) is registered in both `builtinTraitHandlers()` and
`pkg/oam`'s trait allowlist, and `force_replace_build_test.go` builds a `job`
with and without it. The kind-named Flux source components — `helmrepository`,
`ocirepository`, `gitrepository` and `bucket` (go-kure/launcher#347), and
`helmchart` (go-kure/launcher#351), each emitting exactly one source CR — are
registered in both `builtinComponentHandlers()` and `pkg/oam`'s component
allowlist; the `flux-sources` fixture under `pkg/kurel/testdata/` builds all five. The `cnpg-cluster` component — the full-fidelity,
opinion-free projection of a CloudNativePG `Cluster` — is registered in
`builtinComponentHandlers()` and `pkg/oam`'s component allowlist; the
`cnpg-cluster-minimal` and `cnpg-cluster-full` fixtures build it. Its siblings
`cnpg-pooler`, `cnpg-database` and `cnpg-objectstore` (one CloudNativePG
`Pooler`, `Database` or Barman Cloud `ObjectStore` each) are registered the same
way; the `cnpg-<kind>-minimal` and `cnpg-<kind>-full` fixtures build each. The
kind components `serviceaccount`, `persistentvolumeclaim` and `configmap`
(go-kure/launcher#702) are registered the same way. The `secret` trait
(go-kure/launcher#786), which emits one `Secret` beside its component, is
registered in both `builtinTraitHandlers()` and `pkg/oam`'s trait allowlist;
`helm_secret_values_test.go` builds it authored and as the `helm` component's
`secretValues` lowering. Fixtures with the same names
build each one, and the `pvc-volume-claimname` fixture mounts a
`persistentvolumeclaim` through a `pvc` volume's `claimName`.

A package names every type in full, `name@version`: `webservice@v1`, `deployment.apps@v1`,
`batchjob.example.gokure.dev@v1alpha1`. A plain name is refused, and a reference that names no
registered type or version, such as `webservice@v9`, refuses the build with an error that names the
registered version (`v1`). The tables below name each type without its version.

The kind components of go-kure/launcher#790 are registered the same way. Each
but `secret` is built by the fixture named after it, `<type>-component`. The
table has one row per type, in the order of the types; a new kind's row goes
at its position.

| `type` | What the fixture builds |
|---|---|
| `alertmanager` | An Alertmanager in the build namespace, and nothing else, since the operator runs the pods. What its spec says of those pods is held to the environment policy; no capability is required to build it. |
| `apiservice` | Two APIServices with no namespace, one named by the component, `<version>.<group>`, and one by `objectName`, each handing its group and version to a Service of the `metrics` namespace. Only the environment policy's object kind rules apply to it. |
| `artifactgenerator` | Two ArtifactGenerators in the build namespace, no Flux namespace being set for the build, one named by `objectName`, with a `pathPattern`, a source of another namespace, a `serviceAccountName`, an `inputsFrom` and an `optional` copy; one artifact names a literal namespace and one a `{capture}` placeholder. No capability is required to build it. |
| `backendtlspolicy` | A BackendTLSPolicy in the build namespace. No capability is required of the cluster profile to build it. |
| `certificate` | A Certificate in the build namespace. No capability is required of the cluster profile to build it; the `certificate` trait, which shares the kind's name, takes its issuer from the profile's `cert-manager.io/v1/ClusterIssuer` classes. |
| `cilium-bgpadvertisement` | A CiliumBGPAdvertisement with no namespace. No capability is required to build it. |
| `cilium-bgpclusterconfig` | A CiliumBGPClusterConfig with no namespace. No capability is required to build it. |
| `cilium-bgpnodeconfigoverride` | A CiliumBGPNodeConfigOverride with no namespace. No capability is required to build it. |
| `cilium-bgppeerconfig` | A CiliumBGPPeerConfig with no namespace. No capability is required to build it. |
| `cilium-cidrgroup` | A CiliumCIDRGroup with no namespace. No capability is required to build it. |
| `cilium-clusterwidenetworkpolicy` | Two CiliumClusterwideNetworkPolicy objects with no namespace, one with a rule for nodes under `spec`, one named by `objectName` with two rules for endpoints under `specs`. No capability is required to build it. |
| `cilium-egressgatewaypolicy` | A CiliumEgressGatewayPolicy with no namespace. No capability is required to build it. |
| `cilium-loadbalancerippool` | A CiliumLoadBalancerIPPool with no namespace. No capability is required to build it. |
| `cilium-localredirectpolicy` | A CiliumLocalRedirectPolicy in the build namespace. No capability is required to build it. |
| `cilium-networkpolicy` | The authored `spec` and `specs`. The kind refuses a policy Cilium would reject when it reads it. |
| `cilium-nodeconfig` | A CiliumNodeConfig in the build namespace. No capability is required to build it. |
| `clusterexternalsecret` | A ClusterExternalSecret with no namespace. No capability is required of the cluster profile to build it, and it does not read the profile's ClusterSecretStore classes, which give the `external-secret` trait its store. |
| `clusterissuer` | A ClusterIssuer with no namespace. No capability is required of the cluster profile to build it. |
| `clusterrole` | A ClusterRole with a rule of non-resource URLs and an aggregated one. No capability is required to build it, and no environment policy restricts what it grants. `TestObjectName_CollidesWithAGeneratedName` holds that a component of this type and an `rbac` trait that names the same object are refused. |
| `clusterrolebinding` | A ClusterRoleBinding with no namespace. No capability is required to build it, and no environment policy restricts what it grants. `TestObjectName_CollidesWithAGeneratedName` holds that a component of this type and an `rbac` trait that names the same object are refused. |
| `clustersecretstore` | A ClusterSecretStore with no namespace. No capability is required of the cluster profile to build it, and it does not read the profile's ClusterSecretStore classes, which give the `external-secret` trait its store. |
| `cnpg-backup` | Two Backup objects in the build namespace, the second named by `objectName`. No capability is required to build it. |
| `cnpg-clusterimagecatalog` | Two ClusterImageCatalog objects with no namespace, the second named by `objectName`. No capability is required to build it. |
| `cnpg-databaserole` | Two DatabaseRole objects in the build namespace, the second named by `objectName`. The fixture authors a `validUntil` with an offset and expects it in UTC. No capability is required to build it. |
| `cnpg-imagecatalog` | Two ImageCatalog objects in the build namespace, the second named by `objectName`. No capability is required to build it. |
| `cnpg-publication` | Two Publication objects in the build namespace, the second named by `objectName`. No capability is required to build it. |
| `cnpg-scheduledbackup` | Two ScheduledBackup objects in the build namespace, the second named by `objectName`. No capability is required to build it. |
| `cnpg-subscription` | Two Subscription objects in the build namespace, the second named by `objectName`. No capability is required to build it. |
| `csidriver` | Each component emits one object, named after the component unless `objectName` names it, with no namespace. |
| `endpointslice` | A Service named by `objectName`, an EndpointSlice in the build namespace whose authored `kubernetes.io/service-name` label holds that name as a literal, and a slice that authors only its address type. |
| `externalsecret` | An ExternalSecret in the build namespace. No capability is required of the cluster profile to build it, and it does not read the profile's ClusterSecretStore classes, which give the `external-secret` trait its store. |
| `fluxcd-alert` | Two Alerts in the build namespace, no Flux namespace being set for the build, one named by `objectName` and reading the events of another namespace's Kustomizations. No capability is required to build it. |
| `fluxcd-provider` | Two Providers in the build namespace, no Flux namespace being set for the build, a chat provider and a git provider named by `objectName`, with its three Secrets, an address, a commit status expression and a timeout of ninety minutes, written `90m0s`. No capability is required to build it. |
| `fluxcd-receiver` | Two Receivers in the build namespace, no Flux namespace being set for the build, a GitHub receiver with its Secret and a `generic-oidc` receiver named by `objectName`, reconciling every labelled OCIRepository of another namespace, with an OIDC provider and an interval of two hours, written `2h0m0s`. No capability is required to build it. |
| `garage-bucket` | A GarageBucket in the build namespace. No capability is required of the cluster profile to build it. |
| `garage-key` | A GarageKey in the build namespace. No capability is required of the cluster profile to build it. |
| `gateway` | A Gateway in the build namespace. No capability is required of the cluster profile to build it. |
| `gatewayclass` | A GatewayClass with no namespace. No capability is required of the cluster profile to build it. |
| `grpcroute` | A GRPCRoute in the build namespace attaching to a Gateway of another namespace, one rule matching a method and one splitting its traffic over two backends. No capability is required of the cluster profile to build it. |
| `horizontalpodautoscaler` | A HorizontalPodAutoscaler in the build namespace, holding what was authored. |
| `httproute` | The authored object and, unlike the trait of the same name, no NetworkPolicy allow rule. |
| `imagepolicy` | Two ImagePolicies in the build namespace, no Flux namespace being set for the build, one named by `objectName` and selecting from the ImageRepository of another namespace. No capability is required to build it. |
| `imagerepository` | Two ImageRepositories in the build namespace, no Flux namespace being set for the build, one named by `objectName`, with its three Secrets, an ACL that opens it to the namespaces of one team and a timeout of ninety minutes, written `90m0s`. No capability is required to build it. |
| `imageupdateautomation` | Two ImageUpdateAutomations in the build namespace, no Flux namespace being set for the build, one named by `objectName`, committing through the GitRepository of another namespace with a signing key and pushing to a branch of its own. No capability is required to build it. |
| `ingress` | The authored object and, unlike the trait of the same name, no NetworkPolicy allow rule. |
| `ingressclass` | Each component emits one object, named after the component unless `objectName` names it, with no namespace. |
| `issuer` | An Issuer in the build namespace. No capability is required of the cluster profile to build it. |
| `limitrange` | |
| `listenerset` | A ListenerSet in the build namespace. No capability is required of the cluster profile to build it. |
| `mariadb` | A three-replica Galera MariaDB (`k8s.mariadb.com/v1alpha1`) with an image, storage, resources and the images of the Galera agent and init container, in the build namespace (`pkg/kurel/testdata/mariadb-component`). No capability is required to build it. |
| `mariadb-backup` | A scheduled mariadb-operator Backup that names its MariaDB and a claim to write to, in the build namespace. No capability is required to build it. |
| `mariadb-physicalbackup` | A mariadb-operator PhysicalBackup that names its MariaDB and a claim to write to. No capability is required to build it. |
| `mariadb-restore` | A mariadb-operator Restore from a named Backup. No capability is required to build it. |
| `mariadb-sqljob` | A mariadb-operator SqlJob that runs one statement against a named MariaDB. No capability is required to build it. |
| `metallb-bfdprofile` | Two BFDProfile objects in the build namespace, one with every field, an authored `echoMode: false` among them, and one that authors nothing but its `objectName`. No capability is required to build it. |
| `metallb-bgpadvertisement` | Three BGPAdvertisement objects in the build namespace: one that rolls addresses up, one with a service selector alone, and one that authors nothing but its `objectName`. No capability is required to build it. |
| `metallb-bgppeer` | Two BGPPeer objects in the build namespace, at `metallb.io/v1beta2`: one with its address, its timers and the Secret of its password, and an unnumbered one named by `objectName`, which is written with the `passwordSecret: {}` the upstream type always encodes. No capability is required to build it. |
| `metallb-community` | Two Community objects in the build namespace, one with three aliases, one of them a value the writer quotes (`64512:10`, which YAML 1.1 reads as a base-60 number where it is not quoted), and one that authors nothing but its `objectName`. No capability is required to build it. |
| `metallb-ipaddresspool` | Two IPAddressPool objects in the build namespace, one with every field, one named by `objectName` with its addresses alone. No capability is required to build it. |
| `metallb-l2advertisement` | Two L2Advertisement objects in the build namespace, one with every field, one named by `objectName` that authors nothing else and is written with an empty spec. No capability is required to build it. |
| `mutatingadmissionpolicy` | Two MutatingAdmissionPolicies with no namespace: one with a parameter kind, a selector, a match condition, a variable and an apply-configuration mutation, and one named by `objectName` with a JSON patch. Only the environment policy's object kind rules apply to it. |
| `mutatingadmissionpolicybinding` | Two MutatingAdmissionPolicyBindings with no namespace: one with a named parameter and a match that excludes a rule, and one named by `objectName` that holds only its `policyName`. Only the environment policy's object kind rules apply to it. |
| `mutatingwebhookconfiguration` | Two MutatingWebhookConfigurations with no namespace: a pod-injecting webhook with every field the fixture authors, `reinvocationPolicy` among them, and one named by `objectName` that holds no webhook. Only the environment policy's object kind rules apply to it. |
| `namespace` | |
| `networkpolicy` | The authored spec. Unlike the trait of the same name, the kind selects every pod of the namespace when no `podSelector` is written. |
| `persistentvolume` | |
| `pod` | The authored spec and the selector labels. Not one of the five pod kinds named below. |
| `poddisruptionbudget` | A PodDisruptionBudget in the build namespace, holding what was authored. |
| `podmonitor` | A PodMonitor in the build namespace. No capability is required of the cluster profile to build it. |
| `podtemplate` | The authored template and the selector labels. Not one of the five pod kinds named below. |
| `priorityclass` | Each component emits one object, named after the component unless `objectName` names it, with no namespace. |
| `prometheus` | A Prometheus in the build namespace, its `externalLabels` under the spec's own name, a Thanos sidecar image, and an excluded-from-enforcement entry with no group written with the operator's one group. Its pods, those of every shard, are held to the environment policy as the Alertmanager's are; no capability is required to build it. |
| `prometheus-probe` | A Probe in the build namespace. No capability is required of the cluster profile to build it. |
| `prometheusrule` | A PrometheusRule in the build namespace. No capability is required of the cluster profile to build it. |
| `referencegrant` | A ReferenceGrant in the build namespace. No capability is required of the cluster profile to build it. |
| `replicaset` | The authored spec, with the selector labels on the pod template. Not one of the five pod kinds named below. |
| `replicationcontroller` | The authored spec, with the selector labels on the pod template. Not one of the five pod kinds named below. |
| `replicationdestination` | Two ReplicationDestination objects in the build namespace, a Restic restore and an rsync-over-TLS receiver. No capability is required of the cluster profile to build them. |
| `replicationsource` | Two ReplicationSource objects in the build namespace, a Restic backup on a schedule and a Syncthing source. No capability is required of the cluster profile to build them. |
| `resourcequota` | |
| `resourcesetinputprovider` | Two ResourceSetInputProviders in the build namespace, no Flux namespace being set for the build, a GitHub pull-request provider with its Secret, a filter and a schedule whose window of ninety minutes is written `1h30m0s`, and an `ExternalArtifact` provider named by `objectName`, listing the labelled ExternalArtifacts of every namespace. No capability is required to build it. |
| `role` | A Role with two rules and one that authors none (`rules: null`). No capability is required to build it, and no environment policy restricts what it grants. `TestObjectName_CollidesWithAGeneratedName` holds that a component of this type and an `rbac` trait that names the same object are refused. |
| `rolebinding` | Two RoleBindings in the build namespace, one of them without `roleRef.apiGroup` (written `apiGroup: ""`). No capability is required to build it, and no environment policy restricts what it grants. `TestObjectName_CollidesWithAGeneratedName` holds that a component of this type and an `rbac` trait that names the same object are refused. |
| `runtimeclass` | Each component emits one object, named after the component unless `objectName` names it, with no namespace. |
| `secret` | No fixture, which would be a Secret manifest with entries: `secret_twin_test.go` builds it through the library instead. The kind is the `secret` trait's twin: it emits the same Secret from the same properties, under the component's name, and is refused under a policy that forbids explicit secrets. |
| `secretstore` | A SecretStore in the build namespace. No capability is required of the cluster profile to build it, and it does not read the profile's ClusterSecretStore classes, which give the `external-secret` trait its store. |
| `servicecidr` | A ServiceCIDR with no namespace, holding what was authored. |
| `servicemonitor` | A ServiceMonitor in the build namespace. No capability is required of the cluster profile to build it. |
| `storageclass` | Each component emits one object, named after the component unless `objectName` names it, with no namespace. |
| `tcproute` | Two TCPRoutes in the build namespace, one with a single backend, one named by `objectName` that attaches to a Gateway of another namespace and splits its traffic over two backends, one of them in another namespace. No capability is required of the cluster profile to build them. |
| `thanosruler` | A ThanosRuler in the build namespace, its Prometheus external labels authored as `externalLabels` and its own labels as `labels`, and an excluded-from-enforcement entry with no group written with the operator's one group. Its pods are held to the environment policy as the Alertmanager's are; no capability is required to build it. |
| `tlsroute` | Two TLSRoutes as the `tcproute` fixture's, each naming its host names, one of them a wildcard. No capability is required of the cluster profile to build them. |
| `udproute` | Two UDPRoutes as the `tcproute` fixture's. No capability is required of the cluster profile to build them. |
| `validatingadmissionpolicy` | Two ValidatingAdmissionPolicies with no namespace: one with a parameter kind, a selector, a match condition, a variable, a validation and an audit annotation, and one named by `objectName` that holds only an audit annotation. Only the environment policy's object kind rules apply to it. |
| `validatingadmissionpolicybinding` | Two ValidatingAdmissionPolicyBindings with no namespace: one with a named parameter and a namespace selector, and one named by `objectName` whose parameters a selector chooses. Only the environment policy's object kind rules apply to it. |
| `validatingwebhookconfiguration` | Two ValidatingWebhookConfigurations with no namespace: one whose webhook a Service serves, with a rule, a selector and a match condition, and one named by `objectName` whose webhook a URL serves. Only the environment policy's object kind rules apply to it. |
| `vl-agent` | Each component emits one VLAgent of the VictoriaMetrics operator, named after the component unless `objectName` names it, in the build namespace, with the authored spec as written and no label of the handler's. |
| `vl-cluster` | Each component emits one VLCluster of the VictoriaMetrics operator, named after the component unless `objectName` names it, in the build namespace, with the authored spec as written and no label of the handler's. |
| `vl-distributed` | Each component emits one VLDistributed of the VictoriaMetrics operator, named after the component unless `objectName` names it, in the build namespace, with the authored spec as written and no label of the handler's. |
| `vl-single` | Each component emits one VLSingle of the VictoriaMetrics operator, named after the component unless `objectName` names it, in the build namespace, with the authored spec as written and no label of the handler's. |
| `vm-agent` | Each component emits one VMAgent of the VictoriaMetrics operator, named after the component unless `objectName` names it, in the build namespace, with the authored spec as written and no label of the handler's. |
| `vm-alert` | Each component emits one VMAlert of the VictoriaMetrics operator, named after the component unless `objectName` names it, in the build namespace, with the authored spec as written and no label of the handler's. |
| `vm-alertmanager` | Each component emits one VMAlertmanager of the VictoriaMetrics operator, named after the component unless `objectName` names it, in the build namespace, with the authored spec as written and no label of the handler's. |
| `vm-alertmanager-config` | Each component emits one VMAlertmanagerConfig of the VictoriaMetrics operator, named after the component unless `objectName` names it, in the build namespace, with the authored spec as written and no label of the handler's. |
| `vm-anomaly` | Each component emits one VMAnomaly of the VictoriaMetrics operator, named after the component unless `objectName` names it, in the build namespace, with the authored spec as written and no label of the handler's. |
| `vm-auth` | Each component emits one VMAuth of the VictoriaMetrics operator, named after the component unless `objectName` names it, in the build namespace, with the authored spec as written and no label of the handler's. |
| `vm-cluster` | Each component emits one VMCluster of the VictoriaMetrics operator, named after the component unless `objectName` names it, in the build namespace, with the authored spec as written and no label of the handler's. |
| `vm-distributed` | Each component emits one VMDistributed of the VictoriaMetrics operator, named after the component unless `objectName` names it, in the build namespace, with the authored spec as written and no label of the handler's. |
| `vm-estimator` | Each component emits one VMEstimator of the VictoriaMetrics operator, named after the component unless `objectName` names it, in the build namespace, with the authored spec as written and no label of the handler's. |
| `vm-single` | Each component emits one VMSingle of the VictoriaMetrics operator, named after the component unless `objectName` names it, in the build namespace, with the authored spec as written and no label of the handler's. |
| `volumeattributesclass` | Each component emits one object, named after the component unless `objectName` names it, with no namespace. |
| `vt-agent` | Each component emits one VTAgent of the VictoriaMetrics operator, named after the component unless `objectName` names it, in the build namespace, with the authored spec as written and no label of the handler's. |
| `vt-cluster` | Each component emits one VTCluster of the VictoriaMetrics operator, named after the component unless `objectName` names it, in the build namespace, with the authored spec as written and no label of the handler's. |
| `vt-single` | Each component emits one VTSingle of the VictoriaMetrics operator, named after the component unless `objectName` names it, in the build namespace, with the authored spec as written and no label of the handler's. |

The
`webservice-pvc-volumes` and `worker-pvc-volumes` fixtures pin the claims both
role components generate, byte-identical to before the `serviceaccount` member
and the synthesized `pvc` traits. The five pod kinds generate no ServiceAccount
and no claim: their fixtures emit the workload alone, with
`automountServiceAccountToken: false` on the pod when no account is authored.

`TestLabelReach_EveryFieldIsHeldOrListed` (`label_reach_test.go`) holds the kind
components to the component label and the reserved metadata keys of
go-kure/launcher#790. It walks the API type of the object each kind builds from its
fixture and finds every field through which labels and annotations reach what the
cluster creates from the object: one that holds `labels` and `annotations`, and a map
of strings named for labels or annotations. Each such field is either refused through
by both checks, which a passthrough object of the kind shows; or refused through by the
reserved keys alone, as metadata an operator copies onto objects that are no pods, and
listed in `labelReachReservedOnly` with what it reaches; or listed in
`labelReachNotRead` with its reason. A field a dependency bump adds fails the test until
it is one of them, and so does a listed field no kind has any more. A field whose name and type say neither is not found; the
test lists those by hand.

`build` checks the properties of the expanded application, after every expression has its value,
with `ValidateAuthoredPropertiesForTargetWithGates` and the profile's
`spec.kubernetesVersion` and `spec.featureGates`, so a component or trait property that neither its handler or
lowering rule declares nor the engine reads itself (`objectName`, `labels` and
`annotations` on a component whose type declares an object) is a build
error naming the field and the allowed set, rather than being silently dropped
(go-kure/launcher#408). A type that declares no schema keeps its own properties
unchecked. With a version set, a property whose Kubernetes feature gate
is off by default at that release is refused too, naming the property, the gate, the
release where it turns on and the profile's version (go-kure/launcher#1183); with no
version nothing is checked, as before. The profile's `spec.featureGates`, which needs
`spec.kubernetesVersion`, overrides a gate's state in both directions, so a cluster that
differs from its release's defaults says so (go-kure/launcher#1231); a refusal it causes
names `spec.featureGates`. The call returns the document it validated, a
copy with each explicit nested `null` stripped and each value normalized under the
schema-declared fields, and `build` transforms that copy; the parsed application is
never edited (go-kure/launcher#1282). A key accepted through `AdditionalProperties`
is left as authored, as before. The
bindings are what let a trait leave a nested required key to the capability
rendering (go-kure/launcher#765):

```text
Error: validating package shop.example.org: component "shop-web": trait "expose": properties: unsupported field "tls" (allowed: allowedGroups, annotations, class, classType, hostnames, httpsRedirect, name, path, redirectTo, rules, secretName, serviceName, servicePort, stripPath)
```

The same check type-checks every declared property, so a value of the wrong YAML
type fails the build instead of being coerced. A handler that reads a string
property with a lenient type assertion turns a non-string into `""` and then treats
it as absent, so on such a handler alone a wrongly typed value silently becomes the
default. Through `build` it is rejected (go-kure/launcher#325):

```text
Error: validating package shop.example.org: component "podinfo" (type "helmrelease"): properties.interval: expected string, got int
```

See the OAM model's Property schemas section for what the check does and does not cover.

`build` also hands the profile's `spec.kubernetesVersion` to the transformer as its
target version, with `spec.featureGates` beside it: a gate set there replaces the
release's answer for the Service name check too. Below Kubernetes 1.36, where the `RelaxedServiceNameValidation` feature
gate is off by default, the build refuses an application that would generate a Service
name starting with a digit: a core Service, the Services a CloudNativePG Pooler or
Cluster declares, and the `spec.serviceName` of a Prometheus, PrometheusAgent,
Alertmanager or ThanosRuler. The error names the object, the field and the name, and
is a violation of the component that owns the object. From 1.36 on, or with no version
set, nothing is checked (go-kure/launcher#1230).

### The package's own types, and the shipped ones

A package may add Component Kinds and Trait Kinds of its own, as documents beside its `Package`
document: `Model`, `Trait` and `ComponentDefinition`. `kurel build` registers them after the types that
ship in the binary. A document of a shipped type's name or identity is refused, naming both: a shipped
type is never replaced. Order, refusals and paths are in the library README,
[The package's own types](https://github.com/go-kure/launcher/blob/main/pkg/kurel/README.md#expanding-a-package).

| Document | What it declares | Reference | Example |
|---|---|---|---|
| `Model` | A Component Kind that expands to other components, with CEL. | [Component Models](https://pkg.go.dev/github.com/go-kure/launcher/pkg/oam/model) | [`examples/custom-model`](https://github.com/go-kure/launcher/tree/main/examples/custom-model) |
| `Trait` | A trait type defined in YAML. | [Trait documents](https://github.com/go-kure/launcher/blob/main/site/content/api-reference/oam/trait-documents.md) | [`examples/custom-trait`](https://github.com/go-kure/launcher/tree/main/examples/custom-trait), [`examples/redis-trait`](https://github.com/go-kure/launcher/tree/main/examples/redis-trait) |
| `ComponentDefinition` | A Component Kind for one custom resource, checked offline against a CRD pinned by digest. | [Component definitions](https://github.com/go-kure/launcher/blob/main/pkg/oam/definition/README.md) | [`examples/custom-component`](https://github.com/go-kure/launcher/tree/main/examples/custom-component) |

What ships in the binary, with no file of the package's own, is listed in
[`pkg/oam/shipped`](https://github.com/go-kure/launcher/blob/main/pkg/oam/shipped/README.md): the
definitions, the `workload@v1` model and `s3-access.launcher.gokure.dev@v1`.

The environment policy's lists judge each trait a document writes; `kurel build` has no policy flag, so
the lists reach a build through the library only.

**What a package build refuses.** A `url` to fetch, the Helm kinds and Flux's Helm objects, a namespaced
object of another namespace or of none, an API the profile does not serve, and the
`launcher.gokure.dev/tier` annotation. So a build reads no network and needs no chart. The catalogue
above names types the library builds and a package build refuses; see
[Building a package](https://github.com/go-kure/launcher/blob/main/pkg/kurel/README.md#building-a-package).

### Platform key domain

kurel derives its platform label/annotation keys under the **`launcher.gokure.dev`**
domain: the tier annotation is `launcher.gokure.dev/tier`, and synthesized
NetworkPolicies select pods via `launcher.gokure.dev/component`, valued at the
component's label value (the name itself at 63 characters or fewer, a projection beyond —
`ComponentLabelValue` in the OAM model). Every object a component owns and each of its
pod templates carries that label in the build output, and a `HelmRelease` carries a
post-renderer that sets it on the chart's pod templates, so a synthesized policy selects
its component's pods as emitted (go-kure/launcher#788); a generated source shared by the
application carries none. This is kurel's fixed
choice over the launcher library default (`gokure.dev`); other embedders set their own
domain through `TransformContext.Domain`. See the
[OAM model](https://pkg.go.dev/github.com/go-kure/launcher/pkg/oam) for the derivation
and precedence rules. kurel leaves `TransformContext.GroupsWaitForFluxObjects` unset: its
delivery is the default, so a late maker of anything a Flux object requires, a trait or a
component, and a late component making the source a Flux object names, are admitted.

### The generated objects

`build` generates the manifests it outputs directly from the transform result
(`oam.GenerateApplications`), each application once, and refuses the package when two of its
applications generate the same object (API group, kind, namespace and name): a component and another
component's trait, two components, or two traits, which would each deploy that object, the last applied
winning. The error names the object and both producers, and nothing is written (go-kure/launcher#646).
That generation never constructs or walks a kure `layout.ManifestLayout`, so a component whose config
implements `layout.LayoutAugmenter` fails the build, naming the component, unless it also implements
`oam.LayoutAugmentationCoverage` and its `GenerateCoversAugmentLayout()` returns `true`.

### Warnings

A build that renders no objects warns `no resources generated` on stderr. A build also warns, on stderr
and with unchanged output, once per PersistentVolume or PersistentVolumeClaim that carries the Flux
force annotation itself or that the `force-replace` trait covers. One that carries the
annotation is force-applied: Flux deletes and recreates it on an immutable-field change, and
the warning lists the trait's intent as a second reason where both hold. One under the
trait's intent alone gets a conditional warning: the output carries no mapping of that
intent, so the warning describes what a consumer's delivery workflow would do where it maps
the intent, not what the output does (go-kure/launcher#720; `force_warning_test.go`).

### No delivery output

`build` writes the application's objects and nothing that delivers them. The
`--oci-repository` and `--oci-tag` flags are gone, with the per-bundle artifact directories
and the Flux `OCIRepository` and `Kustomization` objects they wrote
(go-kure/launcher#781): how an application is delivered belongs to the consumer that
delivers it, see `docs/delivery-scope.md`.

The `prune-protection` and `force-replace` traits state a delivery intent on the
application (`Application.Delivery`, go-kure/launcher#782), which this output has no
place for: the two traits no longer show in it. A consumer that applies the output
through a Kustomization of its own loses the effect; to keep it, it builds through the
library and reads `Application.Delivery`.

The package comment in `doc.go` gives the one-paragraph summary of the command's parts.
