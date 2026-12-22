---
title: "Trait documents"
weight: 9
---

A trait document defines a trait in YAML instead of Go. It is a `kind: Trait` file that an author
puts in a package next to `app.yaml`. `kurel build` reads it, and an application then attaches
the trait to a component like any other trait. This page says how to write one, where it goes,
and what it does not do. The full field rules are in the
[Component Models](../oam-models.md#trait-document) reference.

## An example

The package is
[`examples/custom-trait`](https://github.com/go-kure/launcher/tree/main/examples/custom-trait).
The trait adds a ConfigMap next to the component that carries it, and stamps a label on the
objects of that component:

```yaml
apiVersion: launcher.gokure.dev/v1alpha1
kind: Trait
metadata:
  name: stamp.example.org
  version: v1
spec:
  celEnv: "1"
  supports: [webservice]
  inputs:
    tier:
      type: string
      default: web
  components:
    - id: info
      name: info
      type: configmap@v1
      properties:
        data:
          component: "${ self.name }"
          tier: "${ inputs.tier }"
  carrierTraits:
    - id: stamp
      type: metadata.launcher.gokure.dev@v1
      properties:
        labels:
          tier: "${ inputs.tier }"
```

The application attaches it by its full identity, `<name>@<version>`:

```yaml
spec:
  components:
  - name: web
    type: webservice
    properties: {image: myregistry/shop:v1.0.0, port: 8080}
    traits:
    - type: stamp.example.org@v1
      properties: {tier: frontend}
```

`kurel build` then adds a ConfigMap named `web-info` and puts the label `tier: frontend` on the
objects the `web` component generates.

## Where the file goes

A trait document goes in the same two places as a component model: every `*.yaml` file of the
`models/` directory next to `app.yaml`, and each `--model <file>`. The `kind` of the file says
which loader reads it. Files load together, in the order the names require: a trait registers
after the models its components name and the Trait Kinds its components and carrier traits ask for,
and a model that puts the trait on one of its components registers after the trait. Documents that name each
other in a cycle are refused, naming the files. A file is read as written: `kurel.yaml`
parameters are not substituted in it.

## What the document says

- `spec.supports` is required. It lists the Component Kinds the trait fits, as a Kind is written
  in `app.yaml` (`webservice`) or as a member Component Kind (`role-deployment`). The one entry `"*"`
  fits every Kind. A carrier that is not on the list is refused when the trait is lowered, with
  an error that names the carrier and the list.
- `spec.components` are components the trait adds. `spec.carrierTraits` are traits the trait asks for
  on its carrier: a built-in one such as `metadata`, which stamps labels and annotations, or
  another trait document's. Each type must be declared by the time the document registers. A document
  needs at least one component or one carrier trait. A trait has no `outputs`. A document cannot write
  into the pod of its carrier, but it can ask for a [workload trait](workload-traits.md) that does:
  [`examples/redis-trait`](https://github.com/go-kure/launcher/tree/main/examples/redis-trait) asks
  for a `sidecar`.
- `self.name` is the name of the carrier, `self.application` the name of its document, and
  `self.appLabel` the value of the `app` label its pods carry.
- A trait publishes its `inputs` as the schema of its properties, so an author who writes a
  property the trait does not declare is refused.

## The name is a full identity

A trait is named `<name>.<domain>@<version>`, and an application and a policy list write it that
way. A short name, such as `stamp.example.org` or `stamp`, is refused, and the refusal names the
identity to write. `@v1` and `@v1.0.0` are the same identity.

## What the environment policy judges

The policy's forbid, allow and require lists judge the trait an author wrote, and also each
built-in trait the document asks for, as they judge the traits of a model's components. A policy that
forbids `metadata` therefore refuses an application that reaches it through a trait document. A
policy that allows only some Trait Kinds must allow what the trait writes as well as the trait.
The objects a trait adds are held to the limits of the policy and to the object kind policy, as
any object is. A built-in or library trait that writes a container or a volume into the pod of
the carrier is held to the pod gates of the policy when the carrier generates, and a refusal names that
trait and this document (go-kure/launcher#102). `kurel build` takes no policy flag, so the lists
reach a build through the library only.

A list entry names a built-in trait by its plain name (`metadata`) or by its full identity
(`metadata.launcher.gokure.dev@v1`): the two spellings act alike.

## Limits

- **A cluster profile binding must use the canonical key.** A profile names a trait by the key it
  is registered under, the identity with the full version, such as `stamp.example.org@v1.0.0`. A
  binding written `stamp.example.org@v1` does not reach it. The trait is then built on the values
  its author wrote, and a trait whose input the profile must supply is refused as missing.
- **A trait on an added component is sealed.** A trait that an entry of `spec.components` asks for takes no profile
  binding, so a trait that needs a value the cluster profile supplies, such as the ingress class
  of `expose`, fails there unless the document writes every such value itself.
- **Bounds of built-in traits are not derived for carrier traits.** The environment bounds that
  launcher derives for an input that is the whole value of one property of an entry of `spec.components` are not derived
  for an input a carrier trait uses. Such an input publishes none.
- **A trait on a component of a model type lands on the model's components**: on the entry the model names
  in `spec.traitsTo`, and, for an object-wide trait, on every entry (go-kure/launcher#2051). A model
  that names no target refuses every other trait.
- **No trait ships in the binary yet.** The route exists: launcher can embed a `kind: Trait`
  document and register it before an application's own files, and refuse an application's trait
  of the same identity. The embedded set holds none.
- A built-in Go trait is not converted into a trait document. The built-in traits stay Go.
