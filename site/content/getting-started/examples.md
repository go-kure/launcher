---
title: "Examples"
weight: 7
---

The [`examples/`](https://github.com/go-kure/launcher/tree/main/examples) directory
contains cluster profiles, `Application` documents for the Go library, and packages for `kurel`.
Build a package with:

```bash
kurel build examples/custom-trait \
  --profile examples/custom-trait/examples/cluster-profile.yaml
```

The numbered examples are `Application` documents: the library renders them, and `kurel build`
takes a package.

Tested version: CI renders 15 of the 16 numbered examples with the library from the same source
revision as this site, and checks the generated manifests against the Flux schemas. It does
not render `12-daemonset`, because that example needs a policy. The
[releases page](https://github.com/go-kure/launcher/releases) lists the published prereleases; see
the [status words](../../#status-words).

## Application examples

| Example | Shows |
|---------|-------|
| `01-webservice-minimal` / `02-…-with-expose` / `03-…-with-tls` / `04-…-full` | webservice from minimal to full (expose, TLS, probes, volumes) |
| `05-worker-minimal` / `06-worker-with-traits` | background workers |
| `07-cronjob-minimal` / `08-cronjob-full` | scheduled jobs |
| `09-postgresql-minimal` / `10-postgresql-ha` | CloudNativePG databases |
| `11-helm` | Helm chart via Flux |
| `12-daemonset` / `13-statefulset` | node daemons and stateful workloads |
| `14-full-stack` | a multi-component application |
| `15-passthrough-minimal` | emit an arbitrary object verbatim |
| `16-expose-paths` | two components on one host name: a path, a stripped prefix and a redirect |

## Packages

| Example | Shows |
|---------|-------|
| `custom-component` | a Component Kind from a `ComponentDefinition` and its CRD |
| `custom-model` | Component Kinds from two `Model` documents |
| `custom-trait` / `redis-trait` | a trait defined in a `Trait` document |
| `hello-web` | a small web application with its configuration and one route; the package is in `examples/hello-web/kurel` |
| `notes` | a web application with PostgreSQL, a volume, secrets and monitoring; the package is in `examples/notes/kurel` |

`hello-web` and `notes` build against the profiles `examples/cluster-profiles/dev.yaml` and
`examples/cluster-profiles/prod.yaml`.

## Cluster profiles

- [`cluster-profiles/`](https://github.com/go-kure/launcher/tree/main/examples/cluster-profiles)
  — platform profiles (minimal, cert-manager + vault, gateway + AWS, …).

See the [Component Handlers](../api-reference/oam-components/),
[Trait Handlers](../api-reference/oam-traits/) and
[Policy Handlers](../api-reference/oam-policies/) references for the full set of types
and their properties.
