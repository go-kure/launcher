---
title: "Quickstart"
weight: 3
---

Build Kubernetes manifests from a kurel package and the platform file of a cluster.

Building a package is in **development** (see the [status words](../../#status-words)): it is on
`main`, and no published release carries it yet. Build `kurel` from a checkout; the
[install guide](install/) shows how.

## 1. A package

A package is a directory with one `Package` document. `hello/package.yaml`, a single web service:

```yaml {check="build" profile="examples/cluster-profiles/minimal.yaml"}
apiVersion: launcher.gokure.dev/v1alpha1
kind: Package
metadata:
  name: hello.example.org
  version: v1.0.0
spec:
  components:
    - id: web
      type: webservice@v1
      properties:
        image: nginx:1.27
        port: 80
```

## 2. A platform file

`profile.yaml`, a `ClusterProfile` with minimal platform choices:

```yaml {check="snippet"}
apiVersion: launcher.gokure.dev/v1alpha1
kind: ClusterProfile
metadata:
  name: minimal
spec: {}
```

## 3. Build

```bash
# Manifests to stdout; what you have to know goes to stderr
kurel build hello --profile profile.yaml

# …or to a file
kurel build hello --profile profile.yaml -f hello.yaml
```

The package and the platform file give a Deployment, a Service and a ServiceAccount, each named
`hello-web`, in the namespace `default` unless you give `-n`.

## 4. A fuller package: hello-web

[`docs/kurel/examples/hello-web`](https://github.com/go-kure/launcher/tree/main/docs/kurel/examples/hello-web)
adds inputs, a configuration file and a route, and builds on two reference platforms. From a checkout:

```bash
kurel build docs/kurel/examples/hello-web/kurel \
  --profile docs/kurel/examples/profiles/dev.yaml -n hello-dev

kurel build docs/kurel/examples/hello-web/kurel \
  --profile docs/kurel/examples/profiles/prod.yaml \
  --values docs/kurel/examples/hello-web/values/prod.yaml -n hello-prod

# Build every example the package holds
kurel validate docs/kurel/examples/hello-web/kurel
```

Tested version: CI builds the package of step 1, and hello-web on both platforms, from the same
source revision as this site.

## Next steps

- Add traits (ingress, certificate, scaler) — see the [Trait Handlers](../api-reference/oam-traits/).
- Explore component types — see the [Component Handlers](../api-reference/oam-components/).
- Declare component ordering and tier placement with
  application policies (dependency, placement) — see the
  [Policy Handlers](../api-reference/oam-policies/). `kurel build` validates them, but its
  manifest output does not show their effect: they shape the bundle tree a caller renders
  into Flux resources.
- Inputs, `--values` and `--set` — see the full [kurel CLI reference](../api-reference/kurel-cli/).
- Browse runnable [Examples](examples/).
