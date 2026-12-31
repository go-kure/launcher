---
title: "Examples"
weight: 7
---

The [`examples/`](https://github.com/go-kure/launcher/tree/main/examples) directory holds packages for
`kurel`, and the cluster profiles to build them on. A release of `kurel` does not hold them: check out
launcher and run the commands from the top of the checkout.

```bash
git clone https://github.com/go-kure/launcher
cd launcher
kurel build examples/hello-web --profile examples/cluster-profiles/dev.yaml
```

These commands were tried with kurel v0.2.0-beta.32. The
[releases page](https://github.com/go-kure/launcher/releases) lists the published prereleases; see
the [status words](../../#status-words).

## Packages

| Package | Shows |
|---------|-------|
| `hello-web` | a small web service with a configuration file and one route |
| `notes` | a web service with PostgreSQL, a volume, secrets and monitoring |
| `custom-trait` / `redis-trait` | a trait written as a `Trait` document |
| `custom-model` | component types written as `Model` documents |
| `custom-component` | a component type for your own custom resource, from a `ComponentDefinition` and its CRD |

Not every package builds on every cluster profile. The
[table in the examples' README](https://github.com/go-kure/launcher/blob/main/examples/README.md#which-package-builds-on-which-cluster-profile)
says which does, what it needs there, and why a pair does not build. A test in CI holds that table to
what `kurel` does.

## Cluster profiles

[`cluster-profiles/`](https://github.com/go-kure/launcher/tree/main/examples/cluster-profiles) holds
the profiles of example clusters. Each file begins with what its cluster offers.

## Application documents

The Go library reads `Application` documents, which `kurel build` does not take. Its examples of them
are in
[`pkg/kurel/testdata/applications`](https://github.com/go-kure/launcher/tree/main/pkg/kurel/testdata/applications).

See the [Component Handlers](../api-reference/oam-components/),
[Trait Handlers](../api-reference/oam-traits/) and
[Policy Handlers](../api-reference/oam-policies/) references for the full set of types
and their properties.
