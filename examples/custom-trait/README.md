# custom-trait

A web service with a trait of its own: a ConfigMap next to the service and a label on the service's objects.
Start from it when you want to add the same extra to several applications, without Go code.
[All examples](/examples/README.md).

## Build it

Run it from the top of a checkout of launcher: see [Build one](/examples/README.md#build-one).

```bash
kurel build examples/custom-trait --profile examples/cluster-profiles/minimal.yaml -n shop
```

## What comes out

It writes: `ConfigMap`, `Deployment`, `Service`, `ServiceAccount`.

The `ConfigMap` comes from the trait. The other three are the web service. The trait also adds the
label `tier: frontend` to each of those three.

<details><summary>All manifests</summary>

```yaml {shows="stdout"}
apiVersion: v1
data:
  component: shop-web
  tier: frontend
kind: ConfigMap
metadata:
  labels:
    app.kubernetes.io/component: web
    app.kubernetes.io/instance: shop
    app.kubernetes.io/managed-by: kurel
    app.kubernetes.io/name: shop.example.org
    app.kubernetes.io/version: 1.0.0
    launcher.gokure.dev/application: shop
    launcher.gokure.dev/component: shop-web
    launcher.gokure.dev/part: shop-web-info
  name: shop-web-info
  namespace: shop
---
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
    tier: frontend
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
      - image: myregistry/shop:v1.0.0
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
    tier: frontend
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
    tier: frontend
  name: shop-web
  namespace: shop
```

</details>

## The package

The `webservice` carries the trait by its full identity, `stamp.example.org@v1`. A short name is
refused.

```yaml {file="examples/custom-trait/package.yaml"}
# A package that holds a trait document (models/stamp.yaml) and puts its trait on a web service.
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
        repository: myregistry/shop
        tag: v1.0.0

  components:
    - id: web
      type: webservice@v1
      properties:
        image: "${ inputs.image.ref }"
        port: 8080
        replicas: 1
      traits:
        # The trait is written by its full identity, name@version. A short name is refused.
        - type: stamp.example.org@v1
          properties:
            tier: frontend

  examples:
    minimal:
      profile: examples/cluster-profile.yaml
```

The trait is a `kind: Trait` document in the package's `models/` directory. It adds a component next to
the service, and asks for a built-in trait that stamps the label.
[Trait documents](/site/content/api-reference/oam/trait-documents.md) describes the format.

```yaml {file="examples/custom-trait/models/stamp.yaml"}
apiVersion: launcher.gokure.dev/v1alpha1
kind: Trait
metadata:
  name: stamp.example.org
  version: v1
spec:
  # The component types the trait fits, as written in package.yaml; ["*"] fits every type.
  supports: [webservice]
  inputs:
    tier:
      type: string
      default: web
  components:
    # An object added next to the component that carries the trait. `self` is that component.
    - id: info
      name: info
      type: configmap@v1
      properties:
        data:
          component: "${ self.name }"
          tier: "${ inputs.tier }"
  carrierTraits:
    # A built-in trait asked for on the carrier: it stamps a label on the objects of the web service.
    - id: stamp
      type: metadata.launcher.gokure.dev@v1
      properties:
        labels:
          tier: "${ inputs.tier }"
```

## Cluster profiles

It builds on all six shared profiles. For your own cluster,
[write a platform file](/site/content/getting-started/write-a-platform-file.md).

## Try a change

**Your own image.**

```bash
kurel build examples/custom-trait --profile examples/cluster-profiles/minimal.yaml -n shop \
  --set image=registry.example.com/shop:v2.0.0
```

```yaml {shows="part"}
      - image: registry.example.com/shop:v2.0.0
```

**A second install under another name.**

```bash
kurel build examples/custom-trait --profile examples/cluster-profiles/minimal.yaml -n shop --name store
```

Every object takes the name, the trait's `ConfigMap` too:

```yaml {shows="part"}
  name: store-web-info
```
