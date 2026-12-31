---
title: "What a build does"
weight: 10
---

## What a build does

`kurel build` turns a package into Kubernetes objects. This page says what comes out, what the
build adds, what it refuses and which warnings it gives. The command and its flags are on
[kurel CLI](/pkg/cmd/kurel/README.md#kurel-build).

## What comes out

The output is the application's objects. The build adds nothing of its own to deliver them to a
cluster: applying them, or publishing them for a tool such as Flux, is your step. A component
whose type delivers from a source, such as `oci`, writes the Flux objects that do so.

When two parts of a package would each deploy the same object (same API group, kind, namespace
and name), the build stops, names the object and both producers, and writes nothing. A copy marked
with the annotation `config.kubernetes.io/local-config`, unless its value is `"false"`, is not
counted: it is written like any other object.

The `prune-protection` and `force-replace` traits say how an object should be delivered. The
output has no place for that, so it holds no trace of the two traits.

## What a build adds

A package names **types**: a component type says what to make, and a trait type adds something
to a component. A component or trait type is written `name@version`, such as `webservice@v1`. A
name without a version is refused, and so is a version that is not registered.

The built-in types are listed under
[component types](/pkg/oam/builtin/components/README.md#component-types) and
[trait types](/pkg/oam/builtin/traits/README.md). `kurel` carries more types as documents, such
as `vm-rule`: see the [shipped list](/pkg/oam/shipped/README.md).

A package may add types of its own, as documents beside its `Package` document:

| Document | What it declares | Read | Example |
|---|---|---|---|
| `Model` | A component type that expands to other components, written with CEL expressions. | [Component models](https://pkg.go.dev/github.com/go-kure/launcher/pkg/oam/model) | [`examples/custom-model`](/examples/custom-model/README.md) |
| `Trait` | A trait type written in YAML. | [Trait documents](/site/content/api-reference/oam/trait-documents.md) | [`examples/custom-trait`](/examples/custom-trait/README.md) |
| `ComponentDefinition` | A component type for one custom resource, checked against its CRD (the resource's schema), which the document pins by digest. | [Component definitions](/pkg/oam/definition/README.md) | [`examples/custom-component`](/examples/custom-component/README.md) |

A document with the name or identity of a type that `kurel` ships is refused: a shipped type is
never replaced.

Every object a component owns carries the label `launcher.gokure.dev/component`.

## What a build refuses

A refusal ends the build and writes nothing. It says where it is, what is wrong and, where that is
known, how to repair it. These are three you are likely to meet.

**A property the type does not have.**

```text
Error: the package does not build

  package.yaml, line 13
  component shop-web
    unsupported field "imutable"
    repair: remove it in package.yaml, line 13, or use an allowed name.
    allowed:
      annotations
      binaryData
      data
      immutable
      labels
      objectName
```

Correct the spelling, or use one of the names in the list.

**A value of the wrong type.**

```text
Error: the package does not build

  package.yaml, line 12
  component shop-web
    port: expected integer, got string
    repair: change the value in package.yaml, line 12.
```

Give the property the type the message names. Here `port: 8080` is right and `port: "8080"`
is not.

**Access to the node** (host network, privileged, host PID, host IPC, host path) that the
platform file does not allow.

```text
Error: the package does not build

  component shop-web
    template.spec: hostNetwork is not allowed by environment policy (a platform file allows it with spec.policy.allowHostNetwork: true)
```

If this cluster allows that access, turn on the setting the message names in the platform file.
The message writes it as a path; [host
access](/site/content/getting-started/write-a-platform-file.md#6-host-access) shows the YAML.

The build also refuses:

- a `url` to fetch, the Helm kinds and Flux's Helm objects, so a build reads no network and
  needs no chart;
- a namespaced object in a namespace other than the build's, or with none;
- an object of an API that is neither Kubernetes' own nor declared in the platform file
  (Kubernetes' NetworkPolicy is the exception: it needs its own entry,
  `networking.k8s.io/v1/NetworkPolicy`, under `apis`);
- a policy other than `dependency`;
- with `spec.kubernetesVersion` set in the platform file, a property that `kurel` holds behind a
  feature gate (a Kubernetes on/off switch) which is off, and a Service name that starts with a
  digit while the gate for such names is off (by default, below 1.36). `spec.featureGates` says
  where your cluster differs from its release.

The rules that only a package build has (Helm, namespaces, APIs) are under
[package build refusals](/pkg/oam/README.md#package-build-refusals).
A custom resource that a package writes as it is, is held to the platform file only where
`kurel` reads it.

## Warnings

A warning goes to stderr, and the build goes on.

- A PersistentVolume or PersistentVolumeClaim that turns on Flux's force option
  (`kustomize.toolkit.fluxcd.io/force: enabled`, as an annotation or a label: Flux then deletes
  and creates it again when a fixed field changes), or that the `force-replace` trait covers:
  one warning for each.
- A platform file that says the cluster enforces no NetworkPolicy: one warning for each
  NetworkPolicy the build leaves out.

## For contributors

- How types are registered and how one expands into others:
  [transform and lowering](/site/content/api-reference/oam/transform-and-lowering.md).
- The build as a Go library: [`pkg/kurel`](https://github.com/go-kure/launcher/blob/main/pkg/kurel/README.md#building-a-package).
- How a property is checked:
  [schemas and contract](/site/content/api-reference/oam/schemas-and-contract.md).
