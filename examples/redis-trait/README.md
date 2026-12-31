# redis-trait

A web service with a Redis cache in the same pod, added by a trait written in YAML. Start from it when
an application needs a helper container. [All examples](/examples/README.md).

## Build it

Run it from the top of a checkout of launcher: see [Build one](/examples/README.md#build-one).

```bash
kurel build examples/redis-trait --profile examples/cluster-profiles/minimal.yaml -n shop
```

## What comes out

It writes: `Deployment`, `Service`, `ServiceAccount`.

The `Deployment` runs two containers in one pod: the web service and `redis`.

<details><summary>All manifests</summary>

```yaml {shows="stdout"}
apiVersion: apps/v1
kind: Deployment
metadata:
  labels:
    app.kubernetes.io/component: web
    app.kubernetes.io/instance: shop
    app.kubernetes.io/managed-by: kurel
    app.kubernetes.io/name: shop.example.org
    app.kubernetes.io/version: 1.0.0
    launcher.gokure.dev/application: shop
    launcher.gokure.dev/component: shop-web
    launcher.gokure.dev/part: shop-web
  name: shop-web
  namespace: shop
spec:
  replicas: 1
  selector:
    matchLabels:
      launcher.gokure.dev/application: shop
      launcher.gokure.dev/component: shop-web
      launcher.gokure.dev/part: shop-web
  strategy: {}
  template:
    metadata:
      labels:
        app.kubernetes.io/component: web
        app.kubernetes.io/instance: shop
        app.kubernetes.io/name: shop.example.org
        launcher.gokure.dev/application: shop
        launcher.gokure.dev/component: shop-web
        launcher.gokure.dev/part: shop-web
    spec:
      containers:
      - image: ghcr.io/example/shop:v1.0.0
        name: shop-web
        ports:
        - containerPort: 8080
          name: http
          protocol: TCP
        resources:
          limits:
            memory: 128Mi
          requests:
            cpu: 100m
            memory: 128Mi
      - args:
        - --maxmemory
        - 128mb
        image: docker.io/library/redis:7.4-alpine
        name: redis
        ports:
        - containerPort: 6379
          name: redis
          protocol: TCP
        resources:
          limits:
            memory: 128Mi
          requests:
            cpu: 100m
            memory: 128Mi
      serviceAccountName: shop-web
---
apiVersion: v1
kind: Service
metadata:
  labels:
    app.kubernetes.io/component: web
    app.kubernetes.io/instance: shop
    app.kubernetes.io/managed-by: kurel
    app.kubernetes.io/name: shop.example.org
    app.kubernetes.io/version: 1.0.0
    launcher.gokure.dev/application: shop
    launcher.gokure.dev/component: shop-web
    launcher.gokure.dev/part: shop-web
  name: shop-web
  namespace: shop
spec:
  ports:
  - name: http
    port: 8080
    protocol: TCP
    targetPort: 8080
  selector:
    launcher.gokure.dev/application: shop
    launcher.gokure.dev/component: shop-web
    launcher.gokure.dev/part: shop-web
  type: ClusterIP
---
apiVersion: v1
automountServiceAccountToken: false
kind: ServiceAccount
metadata:
  labels:
    app.kubernetes.io/component: web
    app.kubernetes.io/instance: shop
    app.kubernetes.io/managed-by: kurel
    app.kubernetes.io/name: shop.example.org
    app.kubernetes.io/version: 1.0.0
    launcher.gokure.dev/application: shop
    launcher.gokure.dev/component: shop-web
    launcher.gokure.dev/part: shop-web
  name: shop-web
  namespace: shop
```

</details>

## The package

The `webservice` carries the trait by its full identity, `redis.example.org@v1`.

```yaml {file="examples/redis-trait/package.yaml"}
# A package whose trait document (models/redis.yaml) asks for a `sidecar` on the web service.
# Builds on every profile in examples/cluster-profiles/, and on its own examples/cluster-profile.yaml.
apiVersion: launcher.gokure.dev/v1alpha1
kind: Package
metadata:
  name: shop.example.org
  version: v1.0.0
spec:
  inputs:
    image:
      type: image
      default:
        registry: ghcr.io
        repository: example/shop
        tag: v1.0.0

  components:
    - id: web
      type: webservice@v1
      properties:
        image: "${ inputs.image.ref }"
        port: 8080
        replicas: 1
      traits:
        # A trait document is written by its full identity, name@version.
        - type: redis.example.org@v1
          properties:
            maxMemory: 128mb

  examples:
    minimal:
      profile: examples/cluster-profile.yaml
```

The trait is a `kind: Trait` document in the package's `models/` directory. A trait document cannot
write into a pod, but it can ask for a built-in trait that does: here `sidecar`.
[Workload traits](/site/content/api-reference/oam/workload-traits.md) lists the built-in traits that
change a workload.

```yaml {file="examples/redis-trait/models/redis.yaml"}
apiVersion: launcher.gokure.dev/v1alpha1
kind: Trait
metadata:
  name: redis.example.org
  version: v1
spec:
  # The trait fits a webservice, which builds one workload, so the sidecar below needs no
  # `workload`: it goes to that Deployment.
  supports: [webservice]
  inputs:
    image:
      type: string
      default: docker.io/library/redis:7.4-alpine
    maxMemory:
      type: string
      default: 64mb
  # The trait adds no object of its own. It asks the carrier for a `sidecar` trait, which adds
  # the cache container to the carrier's pod.
  carrierTraits:
    - id: cache
      type: sidecar.launcher.gokure.dev@v1
      properties:
        name: redis
        image: "${ inputs.image }"
        args: ["--maxmemory", "${ inputs.maxMemory }"]
        ports:
          - {name: redis, containerPort: 6379}
```

## Cluster profiles

It builds on all six shared profiles. For your own cluster,
[write a platform file](/site/content/getting-started/write-a-platform-file.md).

## Try a change

**Your own image.**

```bash
kurel build examples/redis-trait --profile examples/cluster-profiles/minimal.yaml -n shop \
  --set image=registry.example.com/shop:v2.0.0
```

```yaml {shows="part"}
      - image: registry.example.com/shop:v2.0.0
```

**A second install under another name.**

```bash
kurel build examples/redis-trait --profile examples/cluster-profiles/minimal.yaml -n shop --name store
```

```yaml {shows="part"}
  name: store-web
```
