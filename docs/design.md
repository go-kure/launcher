# Launcher — Design Document

*Status: published prerelease*

What launcher and `kurel` are, how a package becomes manifests, and which page describes each part.
For a map of the code, read
[ARCHITECTURE.md](https://github.com/go-kure/launcher/blob/main/ARCHITECTURE.md).

---

## Vision

**Launcher** is a Go library that translates OAM-style application documents into Kubernetes objects,
and `kurel`, the command-line tool on it, is an OAM-inspired package manager for Kubernetes: a
semantically richer alternative to Helm.

Where Helm renders Go template files with a `values.yaml`, launcher describes a deployment with OAM
concepts (components, traits and policies) in a `Package` document. Application structure is explicit
and typed, what an application needs is separate from how a cluster provides it, and the output is
static Kubernetes manifests.

Launcher defines its own application model under `launcher.gokure.dev/v1alpha1`. OAM is the
conceptual inspiration, not the API contract: launcher does not claim compatibility with
`core.oam.dev/v1beta1`, the API group of KubeVela's runtime.

Launcher builds its Kubernetes objects with the [kure](https://github.com/go-kure/kure) library.

---

## The package and the platform file

A **package** is one application, ready to build: a `Package` document with the inputs a person may
set and the components it builds, plus the models and data files it uses. `kurel init` writes a first
one.

Building it takes two sets of parameters:

- **Values** say what this instance needs: image, replica count, host names, which features are on.
  They are given per build, in values files and `--set`.
- The **platform file** holds a `ClusterProfile`: what one cluster offers. It states the APIs the
  cluster serves, facts about it and its classes, such as the Gateway, the certificate issuer and the
  secret store. The platform team writes it once per cluster.

A package says what it needs (`class: public`); the platform file says what that is on this cluster.
A package that names a class by alias leaves the choice of the real instance to each cluster.

The package format is specified in
[Kurel Design](https://github.com/go-kure/launcher/blob/main/docs/kurel/design.md), and the platform
file on [Cluster Profile](https://github.com/go-kure/launcher/blob/main/docs/oam/design-cluster-profile.md).

---

## Architecture

```
Package + values                      platform file (ClusterProfile)
        │                                   │
        ▼                                   │
  load and check values      pkg/kurel   ◄──┤
        │                                   │
        ▼                                   │
  expansion: expressions     pkg/kurel,     │
  and models                 pkg/oam/model ◄┤
        │  one Application                  │     (a library caller can start here,
        ▼                                   │      with an Application document)
  transform: lowering rules, pkg/oam     ◄──┘
  handlers, traits, policies
        │  objects built with kure
        ▼
  checks, restart checksums, encoding
        │
        ▼
  static Kubernetes manifests
```

Launcher does not deploy the manifests. Apply them yourself, or commit them to a Git repository that a
GitOps engine reconciles into the cluster.

[Model and Layers](https://github.com/go-kure/launcher/blob/main/docs/oam/model-and-layers.md) follows
one document through the transform to its objects.

---

## Relationship to kure

Launcher imports kure; kure does not import launcher.

| Concern | Lives in |
|---|---|
| Kubernetes and custom resource builders | kure (`pkg/kubernetes`) |
| GitOps engine objects (Flux, Argo CD) | kure (`pkg/stack/fluxcd`, `pkg/stack/argocd`) |
| Package format, loading and input evaluation | launcher (`pkg/kurel`) |
| Component and trait models, expressions | launcher (`pkg/oam/model`) |
| OAM types, handlers, platform file | launcher (`pkg/oam`) |
| Patching resources after a build (standalone library) | launcher (`pkg/patch`) |
| Command-line tool | launcher (`kurel`) |

---

## Comparison with Helm

| Aspect | Helm | Launcher / Kurel |
|---|---|---|
| Package format | Go templates + `values.yaml` | `Package` document with typed inputs |
| Platform and application settings | One set of values | Values for the application, a platform file for the cluster |
| Semantics | Arbitrary YAML generation | OAM components and traits (typed intent) |
| Platform customization | Values and conditional templates | Classes, served APIs and facts of the platform file |
| Output | Applies to the cluster | Static manifests |
| Cluster runtime component | Tiller (Helm 2), none (Helm 3) | None |
| Composability | Subcharts | Component and trait models; `when` and `forEach` on components, `when` on traits |

---

## Comparison with KubeVela

[KubeVela](https://kubevela.io/) is the reference OAM runtime.

| Aspect | KubeVela | Launcher / Kurel |
|---|---|---|
| Runtime model | Live reconciler (CRD controller in cluster) | Compiler (offline, static output) |
| Cluster dependency | Requires KubeVela CRDs installed | No cluster-side component |
| Audit trail | Live CRD state | Git history of generated manifests |
| GitOps | Via VelaUX addon or GitOps integration | Native: output is GitOps-ready |

Launcher targets teams committed to a GitOps-first workflow who want OAM semantics without a
cluster-side controller.

---

## Documents

All use `apiVersion: launcher.gokure.dev/v1alpha1`. They are files that the library and `kurel` read,
not custom resources.

| `kind` | What it is |
|---|---|
| `Package` | A package: its inputs and components |
| `ClusterProfile` | What the platform states about a cluster |
| `Model` | A component kind written as data |
| `Trait` | A trait kind written as data |
| `ComponentDefinition` | A component kind that names one custom resource kind and pins its CRD |
| `Application` | Components, traits and policies. The library takes it; `kurel` builds packages |

The words are defined on [Terms](https://github.com/go-kure/launcher/blob/main/docs/terms.md). The
component, trait and policy types built into launcher are listed on
[Component, Trait and Policy Types](https://github.com/go-kure/launcher/blob/main/docs/oam/design-kurel-package.md).

---

## Environment policy

`oam.EnvironmentPolicy` is the interface through which a program that uses launcher puts limits and
defaults on what it builds. `kurel build` passes none, so `NoopPolicy` applies: no limits and no
defaults, and the security flags (privileged containers, host network, host PID, host IPC, host path
volumes) are off. Added container capabilities are not restricted.

The methods are in
[`pkg/oam/policy.go`](https://github.com/go-kure/launcher/blob/main/pkg/oam/policy.go), with the
optional interfaces for constraints added since. The reasons for the typed interface are on
[Policy Interface Options](https://github.com/go-kure/launcher/blob/main/docs/oam/options-policy-interface.md).

---

## What Launcher does not do

| Concern | Who owns it |
|---------|------------|
| Delivery of an application: the objects that apply it (Flux `Kustomization`s and their sources), health checks, reconciliation settings, patches | the consumer that delivers it; see [Launcher delivery scope](delivery-scope.md) |
| Multi-OCI artifact splitting (per-app, per-layer) | a downstream delivery runtime (multi-layer Flux hierarchy) |
| Platform component catalog | a downstream platform runtime + component registry |
| Environment-specific enforcement (registry allowlist, replica limits) | a downstream policy consumer (its own type implements `oam.EnvironmentPolicy`) |
| Cluster provisioning and lifecycle | a downstream cluster-lifecycle tool |
| GitOps engine (running in cluster) | FluxCD (external) |

Publishing and pulling packages as OCI artifacts is not built
([go-kure/launcher#35](https://github.com/go-kure/launcher/issues/35), deferred). Parts of the package
format that are designed and not built are marked so on
[Terms](https://github.com/go-kure/launcher/blob/main/docs/terms.md).

---

## Decisions that still bind

| Decision | Where |
|---|---|
| Parsing is strict: an unknown field is a build error | [Parser strictness](https://github.com/go-kure/launcher/blob/main/docs/oam/design-gvk.md#parser-strictness) |
| A type name in use by a dialect that extends launcher's model is reserved | [Type-name reservation](https://github.com/go-kure/launcher/blob/main/docs/oam/design-gvk.md#type-name-reservation-covenant) |
| No document format stability is promised before the first stable GA release | [Document-format lifecycle](https://github.com/go-kure/launcher/blob/main/docs/oam/design-gvk.md#document-format-lifecycle) |
| `pkg/patch` stays a supported standalone library, outside `kurel build` | [`pkg/patch`](https://github.com/go-kure/launcher/blob/main/pkg/patch/README.md) |

---

## How it got here

Launcher started as `pkg/launcher` in kure, a file-based prototype that composed manifests from
patches. It moved to its own repository for its own users and release cycle, and the design changed to
OAM concepts; `pkg/launcher` is gone and `pkg/patch` remained. The first package design was then
replaced by the `Package` document. The changelog and the git history hold the steps.
