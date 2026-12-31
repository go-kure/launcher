---
title: "Quickstart"
weight: 3
---

Build Kubernetes manifests from a kurel package and the platform file of a cluster.

Building a package is a **published prerelease** (see the [status words](../../#status-words)).
Use `kurel` from `v0.2.0-beta.29` or later; the [install page](install/) shows how to get it.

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

[`examples/hello-web`](https://github.com/go-kure/launcher/tree/main/examples/hello-web)
adds inputs, a configuration file and a route. The package is not part of a release: get it with a
checkout of launcher, and run these from the top of the checkout:

```bash
kurel build examples/hello-web \
  --profile examples/cluster-profiles/dev.yaml -n hello-dev

kurel build examples/hello-web \
  --profile examples/cluster-profiles/prod.yaml \
  --values examples/hello-web/examples/production.yaml -n hello-prod

# Build every example the package holds
kurel validate examples/hello-web
```

[The examples' README](https://github.com/go-kure/launcher/blob/main/examples/README.md) says which
package builds on which cluster profile.

Tested version: CI builds the package of step 1, and hello-web on both platforms, from the same
source revision as this site. The commands above were also tried with kurel v0.2.0-beta.32.

## Next steps

- [Write a package](write-a-package/) of your own, and
  [write a platform file](write-a-platform-file/) for your cluster.
- [Install a package](install-a-package/) that somebody else wrote, and change it later.
- Add traits (ingress, certificate, scaler) — see the [Trait Handlers](../api-reference/oam-traits/).
- Explore component types — see the [Component Handlers](../api-reference/oam-components/).
- Set the output order of components with a `dependency` policy — see the
  [Policy Handlers](../api-reference/oam-policies/).
- Inputs, `--values` and `--set` — see the full [kurel CLI reference](../api-reference/kurel-cli/).
- Browse the [example packages](examples/).
