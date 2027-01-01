# Launcher architecture

A map of the code as it is on `main`. Read this first, then follow the links. It describes what exists, not
what is planned. A change that touches the Map, the flows, the rules or the boundaries below updates this
file in the same pull request.

## What this is

Launcher turns an application written as an OAM-style document (`apiVersion: launcher.gokure.dev/v1alpha1`)
into plain Kubernetes manifests. It builds the objects with the [kure](https://github.com/go-kure/kure)
library. It ships as a Go library (`pkg/oam`) and as the `kurel` command line tool. Its output is one stream
of YAML; applying or delivering that YAML is not its job.

## Map

Every directory under `pkg/` and `cmd/` that holds Go source has one row. A test keeps this table complete
(see the rules below). "Must not" is given only where the code or its documentation states it.

| Path | What it owns | Must not | More |
|---|---|---|---|
| `cmd/kurel` | The `main` of the `kurel` binary. It calls `Execute()` and nothing else. | Hold logic. | [README](cmd/kurel/README.md) |
| `pkg/cmd/kurel` | The command tree (`build`, `describe`, `images`, `init`, `profile check`, `profile discover`, `profile tune`, `validate`, `completion`, `version`) and what a build needs around it: flags, the files the operator names, where the YAML goes, what stderr says. It calls `pkg/kurel` to load and build a package. | Hold the build itself, or register a built-in handler (that is `pkg/kurel`). | [README](pkg/cmd/kurel/README.md) |
| `pkg/cmd/shared` | Cobra building blocks for the CLI (completion, version). | Be used as a standalone API. | [README](pkg/cmd/shared/README.md) |
| `pkg/discover` | A draft platform file (a `ClusterProfile`) from what was read from a cluster: the list of kinds to fetch (`Resources`), and `FromCluster`, which turns them into the draft and the notes a person has to check. `kurel profile discover` calls it. | Hold a Kubernetes client or read a cluster; read a Secret. | [README](pkg/discover/README.md) |
| `pkg/discover/cluster` | `Read`: the server's version, API discovery and the objects of those kinds, from a running cluster, for `pkg/discover`. | Send anything but a `GET`; ask for a Secret. | [README](pkg/discover/cluster/README.md) |
| `pkg/errors` | Structured error types and wrapping helpers. | | [README](pkg/errors/README.md) |
| `pkg/internal/addrcheck` | The check that refuses a build's own fetch (a `manifests` or `crd` url, a chart render) a connection to a non-public address. | Be imported outside `pkg`. | [README](pkg/internal/addrcheck/README.md) |
| `pkg/internal/classrepair` | The words that tell a person to add a class the platform file lacks. | Be imported outside `pkg`. | [README](pkg/internal/classrepair/README.md) |
| `pkg/internal/hostname` | The one rule for a host name written into an object, for the route traits, the platform file and `pkg/discover`. | Be imported outside `pkg`. | [README](pkg/internal/hostname/README.md) |
| `pkg/internal/register` | Registers `Model`, `Trait` and `ComponentDefinition` documents on a `Transformer`, in the order they need each other, for the package build. | Read files; import `pkg/kurel`; replace a shipped type. | [README](pkg/internal/register/README.md) |
| `pkg/kurel` | The build `kurel build` runs, as a library. `Load` and `LoadDocuments` read a kurel package (one `Package` document in any file layout, with its data files) and give it a content digest that does not depend on the layout; `Build` expands and builds it. `NewBuiltinTransformer` registers every built-in on a `Transformer`, and is the one place that does. `Render` takes a parsed `Application` and returns the objects and their YAML; no `kurel` command calls it. Its tests are the end-to-end tests of the library: every fixture under `testdata/` that holds an `app.yaml` is an `Application` document with its expected output. | Import `pkg/cmd`; read flags, environment or the host's files (`Load` reads the file system it is given), print, or exit. | [README](pkg/kurel/README.md) |
| `pkg/oam` | The core: data model, parser, validator, lowering engine, `Transformer`, `EnvironmentPolicy`. | Import the built-in handlers; write to stdout or stderr; exit. | [README](pkg/oam/README.md) |
| `pkg/oam/model` | Component models defined in YAML and CEL: load, compile, expand. A package build registers the package's `Model` documents, after the shipped ones. | | [README](pkg/oam/model/README.md) |
| `pkg/oam/definition` | Component types declared by a ComponentDefinition document and a CRD file it pins by digest: load, check against the CRD's structural schema, register. A package build registers the package's `ComponentDefinition` documents, after the shipped ones. The scope its CRD pins is the one the object kind check reads for the kind it emits (`oam.KindScopeDeclarer`), for a shipped definition, and for an author's only where the policy names the kind (`oam.TrustedScopePolicy`). The paths it lists reach the environment policy through the passthrough config: `podSpecs` for the pods, and `markers` with `markerClasses` for the secret, image, URL, replica, storage, volume, resource-requirement and claim-spec fields (go-kure/launcher#1818, go-kure/launcher#1833). `Handler.Hints` lists what the CRD shows and the definition does not cover (no check changes); a package build reports them as warnings. | Evaluate CEL rules, apply defaults, fetch a CRD: it reads one from a local file or the file system it is given. | [README](pkg/oam/definition/README.md) |
| `pkg/oam/shipped` | The definitions and models that launcher ships in the binary (embedded, with their pinned CRDs): register them on a `Transformer`, and refuse an application's type that names one. A package build registers them before the package's own. | Hold the loaders (they are `pkg/oam/definition` and `pkg/oam/model`); replace a shipped type. | [README](pkg/oam/shipped/README.md) |
| `pkg/oam/jsonschema` | Writes the property schemas and type facts of a `Transformer`'s registered types as JSON Schema 2020-12; `Share` holds a finished schema's equal parts once, under `$defs`. | Decide what a document may hold: the validator is in `pkg/oam`. | [README](pkg/oam/jsonschema/README.md) |
| `pkg/oam/netpol` | Shared NetworkPolicy types. They live outside `pkg/oam` so that the engine and the routing traits can both import them without a cycle. | | [README](pkg/oam/netpol/README.md) |
| `pkg/oam/builtin` | Decoding helpers the built-in handlers use, and the built-ins' contract version. | | [README](pkg/oam/builtin/README.md) |
| `pkg/oam/builtin/components` | The handlers of the built-in terminal component types, each building kure objects, and the lowering rules for `webservice`, `worker`, `helm`, `postgresql` and `oci`, which rewrite those types into terminal ones (the registry lists the two sets apart). One more rule, `DerivedDefaultsRule`, builds six higher-level types (`tls-certificate` and the `hardened-*` workloads) from a table of default rows over one kind each. | | [README](pkg/oam/builtin/components/README.md) |
| `pkg/oam/builtin/traits` | One handler per built-in trait, plus one lowering rule (`expose`). | | [README](pkg/oam/builtin/traits/README.md) |
| `pkg/oam/builtin/policies` | Handlers for the `dependency` and `placement` policies. | Build resources. Carry delivery policies (those are for a consumer to register). | [README](pkg/oam/builtin/policies/README.md) |
| `pkg/oam/builtin/registry` | Every built-in handler and lowering rule as a map. `kurel` registers exactly these. | | [README](pkg/oam/builtin/registry/README.md) |
| `pkg/oam/builtin/probe` | Probe documents and checks that compare a run's fill report with what a document triggers. | | [README](pkg/oam/builtin/probe/README.md) |
| `pkg/oam/internal/fluxduration` | The check for Flux's duration form. | Be imported outside `pkg/oam`. | [README](pkg/oam/internal/fluxduration/README.md) |
| `pkg/oam/internal/ingressnginx` | How ingress-nginx reads the paths of a host name on which one Ingress rewrites: the pattern for a path, and the annotations refused beside patterns. | Be imported outside `pkg/oam`. | [README](pkg/oam/internal/ingressnginx/README.md) |
| `pkg/oam/internal/requiredfields` | The check that refuses a required field a document left out. | Be imported outside `pkg/oam`. | [README](pkg/oam/internal/requiredfields/README.md) |
| `pkg/oam/internal/routeclaim` | The addresses an Ingress or an HTTPRoute takes (`oam.RouteClaim`), which `Transform` compares across an application. | Be imported outside `pkg/oam`. | [README](pkg/oam/internal/routeclaim/README.md) |
| `pkg/patch` | Standalone JSONPath patching of Kubernetes resources (TOML and YAML). | Be part of `kurel build`; no other package here imports it. | [README](pkg/patch/README.md) |

Outside the code: `docs/` (design and OAM notes), `examples/` (example packages and cluster profiles),
`site/` (the documentation site and `docs-map.yaml`), `scripts/` (CI and release helpers).

## How data moves

**1. `kurel build`, from a package to YAML.** The code is `runBuild` in `pkg/cmd/kurel/build.go`, which reads
the files and flags, and `Build` in `pkg/kurel/build.go` (steps 2 to 5).

1. `runBuild` loads the package directory with `kurel.Load`, reads the `--values` files and the `--profile`
   file (`oam.ParseClusterProfile`), and calls `kurel.Build` with them and `--set`, `--name` and `--namespace`.
2. `Build` makes a `Transformer` with every built-in (`NewBuiltinTransformer`) and the shipped types.
3. The expansion (`pkg/kurel/engine.go`, `Expand` for a caller of its own) registers the package's documents,
   compiles its expressions, checks the values, and turns the package into one `oam.Application`.
4. `Transformer.ValidateAuthoredPropertiesForTargetWithGates` checks each property against the schema its
   handler declares, and `Transformer.Transform` rewrites higher-level kinds into base ones (the lowering
   engine), asks each component's handler for its kure objects, applies the policies and traits, and returns a
   kure `*stack.Cluster`.
5. `oam.GenerateApplications` asks each application for its objects, `oam.CheckInDocumentCollisions` looks for
   two of them with one identity, `Transformer.CheckPackageObjects` adds the refusals of a package build,
   `oam.SetRestartChecksums` writes the restart checksums, and the objects are encoded with kure's `pkg/io`.
6. `runBuild` writes the YAML to stdout or to the `-f` file, and prints the report to stderr.

`kurel validate` loads the package and runs the same build for every entry of `spec.examples`. `kurel describe`
runs the same build once and prints its report and the names of its objects instead of the YAML.

**2. A library consumer.** It does what steps 2 to 5 do, with its own additions.

1. Call the `registry` functions. Each returns a fresh map, so the caller may add, replace or delete entries.
2. Build a `Transformer` as `NewBuiltinTransformer` does, and register extra handlers
   (`RegisterComponent`, `RegisterTrait`, `RegisterPolicy`) or lowering rules.
3. Put the consumer's own `oam.EnvironmentPolicy` in `TransformContext`.
4. Call `TransformWithPolicy` for the cluster and the `PolicyResult`, or `TransformWithProvenance` for the
   fill report too.
5. Call `GenerateApplications` and `CheckInDocumentCollisions` on the result. `Transform` does not compare
   objects across applications.
6. A package build adds three refusals: `TransformContext.PackageBuild`, which `Transform` answers
   before any handler renders or fetches; `Transformer.CheckPackageObjects` on the result of
   step 5; and `oam.SetRestartChecksums`, which writes the restart checksums on the objects and refuses two
   contents that need one annotation, or an annotation that is already there. `kurel.Build` does all three
   before it encodes the objects, and refuses the tier annotation also on the expanded application, before
   lowering can drop it from a component that a model expands.

## Rules the code keeps

| Rule | Where it is enforced |
|---|---|
| Launcher imports kure, and kure does not import launcher. | Review only. Go allows module requirement cycles, so the module graph does not enforce it, and the kure side is in another repository. |
| Launcher never newly leads kure on a direct dependency both use. | `site/scripts/check-kure-dep-sync.sh` (`make check-kure-dep-sync`, CI `validate`). |
| The set of built-in handlers is pinned: adding, removing or changing one is a visible test change. | `TestBuiltinRegistries_TypesUnchanged` in `pkg/kurel/builtin_registries_test.go`. |
| Every built-in handler declares a property schema. A handler a consumer registers may omit one, and the properties only that handler owns are then not checked. | `TestNewBuiltinTransformer_HandlerSchemaParity` in `pkg/kurel/builtin_test.go`. The check itself is `ValidateAuthoredPropertiesForTargetWithGates`. |
| A lowering rule is pure: no clock, environment, file, network or randomness. | `forbidigo` in `.golangci.yml`, scoped to the built-in components and traits and the `lowering*.go` files; the runtime tests `TestLoweringPurity_*` in `pkg/kurel/lowering_purity_test.go`. |
| `pkg/oam/internal` is imported only from below `pkg/oam`, and `pkg/oam` never imports the built-in handlers (they import it). | The Go compiler (the `internal` rule and the import cycle rule). |
| Every built-in or shipped type and every `kurel` command belongs to a function in `docs/functions.yaml`, or stands under its `internal`. | `TestEveryTypeAndCommandBelongsToAFunction` and `TestFunctionSurfacesAreCurrent` in `pkg/cmd/kurel/functions_doc_test.go`. |
| Code and its documentation change in one pull request; every public package is in `site/docs-map.yaml`. | CI job `doc-gate`, and `check-doc-sync` in job `docs-build`. |
| Issue references name their repository; no downstream project is named. | CI job `issue-refs`, and the forbidden-terms check in job `docs-build`. |
| Test coverage stays at or above 80 percent. | `scripts/check-coverage.sh`, run by `mise run verify` and by CI job `coverage-check`, which enforces it only when the coverage artifact is available: a missing artifact is recorded as a warning and the job passes. |
| `pkg/kurel` imports `pkg/oam`, its built-ins, `pkg/errors` and `pkg/internal/register`, and never `pkg/cmd`; `pkg/internal/register` imports the first three only. | `TestKurelLibraryImportRule` in `architecture_map_test.go`. |
| Every directory under `pkg/` and `cmd/` that holds Go source has a row in the Map above, and every row names a real directory. | `TestArchitectureMapListsEveryPackage` in `architecture_map_test.go`. |
| Errors come from `pkg/errors`, not `fmt.Errorf`. | Review only. `pkg/oam/parser.go` and `pkg/oam/builtin/traits/networkpolicy_auto.go` still call `fmt.Errorf`. |
| `pkg/oam` writes nothing to stdout or stderr and does not exit. Warnings go through `Transformer.SetWarningHandler`. | Review only. (The CLI packages print and `pkg/cmd/kurel/cmd.go` exits; `pkg/patch` prints.) |

## Boundaries

- **kure.** Launcher imports `pkg/stack`, `pkg/kubernetes` and its per-family sub-packages, `pkg/io`,
  `pkg/manifest`, `pkg/stack/layout` and `pkg/stack/helm`; `pkg/patch` also imports `pkg/logger`. The bridge type is `stack.ApplicationConfig`,
  which `ComponentHandler.ToApplicationConfig` returns (`pkg/oam/handler.go`). `Transform` returns a
  `*stack.Cluster` (`pkg/oam/transform.go`).
- **The command line.** `kurel build`, `describe`, `images`, `init`, `profile check`, `profile discover`, `profile tune` and `validate` and their flags
  (`pkg/cmd/kurel`); `completion` and `version`. There are no global flags and no config file.
- **Documents.** All use `apiVersion: launcher.gokure.dev/v1alpha1`. `Package` (`pkg/kurel/package.go`, read by
  `kurel.Load`), with `Model` (`pkg/oam/model`), `Trait` and `ComponentDefinition` (`pkg/oam/definition`)
  documents beside it; `ClusterProfile` (`pkg/oam/profile.go`, its served APIs and classes in
  `pkg/oam/profile_classes.go`); and `Application` (`pkg/oam/parser.go`), which the library takes and the
  command does not. The binary
  also ships definitions and models of its own (`pkg/oam/shipped`), registered before a package's.
- **What a consumer extends.** `ComponentHandler` and `TraitHandler` (`pkg/oam/handler.go`),
  `PolicyHandler` (`pkg/oam/pipeline.go`), the lowering rule interfaces (`pkg/oam/lowering.go`), the `EnvironmentPolicy`
  interface (`pkg/oam/policy.go`) and `PolicyResult.Extensions`.
- **Output.** One YAML stream. No OCI artifact, and launcher wraps the application in no delivery object of its
  own. A Flux object an author writes as a component is generated like any other component
  ([docs/delivery-scope.md](docs/delivery-scope.md)).
- **Releases.** Signed `kurel` binaries from the release workflow, never from a hand-pushed tag.

## Where to start reading

1. [`docs/oam/model-and-layers.md`](docs/oam/model-and-layers.md): documents to objects, with a traced example.
2. `runBuild` in [`pkg/cmd/kurel/build.go`](pkg/cmd/kurel/build.go), then `Build` in
   [`pkg/kurel`](pkg/kurel/build.go): the whole pipeline on one screen.
3. [`pkg/oam/handler.go`](pkg/oam/handler.go) and [`pkg/oam/pipeline.go`](pkg/oam/pipeline.go): the
   interfaces a handler implements. Then `Transform` in [`pkg/oam/transform.go`](pkg/oam/transform.go).
4. [`pkg/oam/builtin/registry/registry.go`](pkg/oam/builtin/registry/registry.go): how the built-ins are
   exported and registered.
5. [`docs/design.md`](docs/design.md): what launcher and `kurel` are, and which page describes each part.
   The code and this file win where they differ.
