---
title: "Write a package"
weight: 4
---

A package is one application, written once and built for each cluster. This page starts with the
smallest package and ends with one that has settings, a switch, a Secret and a public address.

Writing and building a package is a **published prerelease** (see the
[status words](../../#status-words)). Use `kurel` from `v0.2.0-beta.29` or later; the
[install page](install/) shows how to get it.

## 1. Start a package

```bash
kurel init hello --name hello.example.org
```

The directory `hello` now holds three files:

- `package.yaml`, the package;
- `values.yaml`, the values a person gives to a build;
- `profile.yaml`, an empty platform file. A platform file says what one cluster offers; see
  [Write a platform file](write-a-platform-file/).

`hello/package.yaml`:

```yaml {check="snippet"}
apiVersion: launcher.gokure.dev/v1alpha1
kind: Package
metadata:
  name: hello.example.org
  version: v1.0.0
spec:
  inputs:
    image:
      type: image
      required: true
  components:
    - id: web
      type: webservice@v1
      properties:
        image: "${ inputs.image.ref }"
        port: 8080
  examples:
    default:
      values:
        - values.yaml
      profile: profile.yaml
```

- An **input** is a setting the package takes. This one is a container image, and it is required.
- A **component** is one part of the application. `webservice@v1` is a Deployment with a Service.
- `"${ ... }"` is an expression. Here it reads the inputs.

`hello/values.yaml` gives the image:

```yaml {check="snippet"}
image: example.org/hello:1.0.0
```

Build it:

```bash
kurel build hello --values hello/values.yaml
```

The manifests go to stdout. They are a ServiceAccount, a Deployment and a Service, each named
`hello-web`.

## 2. Add a setting

Add an input below `image`, and read it in the component:

```yaml {check="snippet"}
spec:
  inputs:
    image:
      type: image
      required: true
    replicas:
      type: integer
      default: 1
      description: How many copies of the web component run
  components:
    - id: web
      type: webservice@v1
      properties:
        image: "${ inputs.image.ref }"
        port: 8080
        replicas: "${ inputs.replicas }"
```

An input can have a `default` or be `required: true`. A plain setting with neither is `null`
until a person sets it. A person changes `replicas` in a values file, or with `--set`:

```bash
kurel build hello --values hello/values.yaml --set replicas=2
```

A file of your own works the same way. Put `replicas: 3` in `prod.yaml` and add it:
`--values hello/values.yaml --values prod.yaml`. Values are applied in this order: the defaults,
the `--values` files in the order given, then `--set`.

A misspelled input name is an error:

```text
Error: the package does not build

  value from --set replica
    inputs: unsupported field "replica"
    repair: remove it, or use an allowed name.
    allowed:
      image
      replicas
```

## 3. Give the image a default

With this default, `hello` builds with no values at all. Here the image is written in parts, so
that a person can change only the tag (`--set image.tag=1.0.1`). `kurel images` lists it.

This is the package, apart from `examples`: keep that block at the end of `spec`, as `init` wrote
it.

```yaml {check="build" profile="examples/cluster-profiles/minimal.yaml"}
apiVersion: launcher.gokure.dev/v1alpha1
kind: Package
metadata:
  name: hello.example.org
  version: v1.0.0
spec:
  inputs:
    image:
      type: image
      default:
        registry: example.org
        repository: hello
        tag: 1.0.0
    replicas:
      type: integer
      default: 1
      description: How many copies of the web component run
  components:
    - id: web
      type: webservice@v1
      properties:
        image: "${ inputs.image.ref }"
        port: 8080
        replicas: "${ inputs.replicas }"
```

`kurel build hello` now needs no `--values`. A values file that sets `image` still wins over the
default.

## 4. Add a part that can be switched on

A group of settings with `enabledByDefault` is a **feature**: a person switches it on or off with
`enabled`. A component with `when` is built only when the expression is true. A **check** is a
rule the values must meet.

Add `worker` under `inputs`, beside `image` and `replicas`, and add `checks` under `spec`:

```yaml {check="snippet"}
spec:
  inputs:
    # image and replicas stay here
    worker:
      type: object
      enabledByDefault: false
      properties:
        replicas:
          type: integer
          default: 1
  checks:
    - expr: "${ inputs.replicas >= 1 }"
      message: "replicas must be at least 1"
```

Add this to `spec.components`:

```yaml {check="snippet"}
    - id: worker
      type: worker@v1
      when: "${ inputs.worker.enabled }"
      properties:
        image: "${ inputs.image.ref }"
        replicas: "${ inputs.worker.replicas }"
```

```bash
# Without the worker
kurel build hello

# With it: also a Deployment and a ServiceAccount named hello-worker
kurel build hello --set worker.enabled=true
```

`worker` is off by default, so once you write one of its settings, write `enabled` too:
`--set worker.replicas=2` alone is refused.

A value that breaks a check stops the build. With `--set replicas=0`:

```text
Error: package hello.example.org: replicas must be at least 1 (spec.checks[0])
```

## 5. Ask for a Secret and a public address

A **trait** adds something to one component. `secret@v1` says that the component reads a Secret
with these keys; here the package holds no secret value. `expose@v1` makes the component reachable on
a host name. `class: public` says who may reach it; the platform file says how.

This is the whole package now, apart from `examples`: keep that block as `init` wrote it.

```yaml {check="build" profile="examples/cluster-profiles/minimal.yaml"}
apiVersion: launcher.gokure.dev/v1alpha1
kind: Package
metadata:
  name: hello.example.org
  version: v1.0.0
spec:
  inputs:
    image:
      type: image
      default:
        registry: example.org
        repository: hello
        tag: 1.0.0
    replicas:
      type: integer
      default: 1
      description: How many copies of the web component run
    worker:
      type: object
      enabledByDefault: false
      properties:
        replicas:
          type: integer
          default: 1
    host:
      type: string
      default: hello.example.com
  checks:
    - expr: "${ inputs.replicas >= 1 }"
      message: "replicas must be at least 1"
  components:
    - id: web
      type: webservice@v1
      properties:
        image: "${ inputs.image.ref }"
        port: 8080
        replicas: "${ inputs.replicas }"
      traits:
        - type: secret@v1
          properties:
            name: api
            description: The token the web component reads
            keys:
              - key: token
                env: API_TOKEN
        - type: expose@v1
          properties:
            class: public
            hostnames:
              - "${ inputs.host }"
    - id: worker
      type: worker@v1
      when: "${ inputs.worker.enabled }"
      properties:
        image: "${ inputs.image.ref }"
        replicas: "${ inputs.worker.replicas }"
```

To build it, the platform file must have an ingress or Gateway class that serves `public`. In a checkout of
launcher, `examples/cluster-profiles/minimal.yaml` has one:

```bash
kurel build hello --profile examples/cluster-profiles/minimal.yaml
```

`kurel` writes what you have to do to stderr:

```text
namespace "default": no -n given
Create these Secrets in namespace default before you apply (no secret store in the platform file):
  hello-api with token   (The token the web component reads)
A change to these Secrets does not restart the workload named; restart it yourself
  hello-api  read by Deployment hello-web
...
```

The lines left out are warnings about HTTP, host names and network rules: this platform file
says little about its ingress class.

### Names

In `hello`, `kurel` names the objects after the application:

- the objects of a component: `<application>-<id>`, so `hello-web` and `hello-worker`;
- the Secret: `<application>-<secret name>`, so `hello-api`.

The application name is the first label of the package name, or `--name`. Inside the package it
is `self.name`.

A second install in the same namespace needs its own `--name`, so that the object names differ,
and its own `host`, so that the two do not ask for one address.

## 6. Keep examples that are built

`spec.examples` names builds that must work: values files, a platform file, and optionally a name
and a namespace. Paths are relative to the package. `kurel validate` builds each one:

```bash
kurel validate hello
```

The example that `init` wrote now fails, because its platform file is empty and the package asks
for a `public` class:

```text
example default: failed

  component hello-web, trait expose, property class
    no Gateway or IngressClass class of the Cluster Profile serves "public", and the default does not stand in: the default might be internal, and the application would be unreachable; the Cluster Profile lists no Gateway or IngressClass class
    repair: add a Gateway or IngressClass class with serves: [public] under spec.classes in the cluster profile.
...
Error: 1 of 1 examples failed
```

Give `hello/profile.yaml` that class, and it passes:

```yaml {check="snippet"}
spec:
  classes:
    - name: traefik
      type: networking.k8s.io/v1/IngressClass
      default: true
      serves:
        - public
```

[Write a platform file](write-a-platform-file/) explains each line.

## Leave a property out

A setting that has no default and is not required is `null` until a person sets it, and
`"${ inputs.endpoint }"` then leaves its property out. To decide with a condition, for example for
a mapping that the package builds, write `optional.none()` to leave the property out and
`optional.of(...)` to give the value. `null` beside such a mapping is refused.

This database starts from another one's backups only where a person sets `restoreFrom`:

```yaml {check="snippet"}
spec:
  inputs:
    restoreFrom:
      type: string
      description: The database to start from; unset for a new one
  components:
    - id: db
      type: postgresql@v1
      properties:
        version: "17"
        storageSize: 10Gi
        recovery: >-
          ${ inputs.restoreFrom == null ? optional.none() : optional.of(
          {'source': {'serverName': inputs.restoreFrom, 'objectStoreName': 'shop-store'}}) }
```

The expression must be the whole value of the property. In a list, `none` does not drop the item:
it is a null item, as an unset setting is, and the build refuses that in a list that a property
declares. [Expressions](https://github.com/go-kure/launcher/blob/main/docs/kurel/expressions.md#leaving-a-property-out)
has the full rule.

## Next

- `kurel describe hello` lists the settings, features, classes and Secrets of a package.
- [Write a platform file](write-a-platform-file/) for your cluster.
- Component types: [Component Handlers](../api-reference/oam-components/). Trait types:
  [Trait Handlers](../api-reference/oam-traits/).
- A larger package: [`examples/notes`](/examples/notes/README.md).
  The reasons behind the format: the
  [Kurel Design](https://github.com/go-kure/launcher/blob/main/docs/kurel/design.md).
