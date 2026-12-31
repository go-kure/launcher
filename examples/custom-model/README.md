# custom-model

Two queue consumers from a component type written in YAML: for each queue a worker and its settings.
Start from it when you repeat the same group of objects, without Go code.
[All examples](/examples/README.md).

## Build it

Run it from the top of a checkout of launcher: see [Build one](/examples/README.md#build-one).

```bash
kurel build examples/custom-model --profile examples/cluster-profiles/minimal.yaml -n shop
```

## What comes out

It writes: `ConfigMap`, `Deployment`, `ServiceAccount`.

One of each for the queue `orders`, and one of each for the queue `invoices`.

<details><summary>All manifests</summary>

```yaml {shows="stdout"}
apiVersion: v1
data:
  queue: orders
kind: ConfigMap
metadata:
  labels:
    app.kubernetes.io/component: shop
    app.kubernetes.io/instance: order-processing
    app.kubernetes.io/managed-by: kurel
    app.kubernetes.io/name: order-processing.example.org
    app.kubernetes.io/version: 1.0.0
    launcher.gokure.dev/application: order-processing
    launcher.gokure.dev/component: order-processing-shop
    launcher.gokure.dev/part: order-processing-shop-orders-settings
  name: order-processing-shop-orders-settings
  namespace: shop
---
apiVersion: apps/v1
kind: Deployment
metadata:
  labels:
    app.kubernetes.io/component: shop
    app.kubernetes.io/instance: order-processing
    app.kubernetes.io/managed-by: kurel
    app.kubernetes.io/name: order-processing.example.org
    app.kubernetes.io/version: 1.0.0
    launcher.gokure.dev/application: order-processing
    launcher.gokure.dev/component: order-processing-shop
    launcher.gokure.dev/part: order-processing-shop-orders-app
  name: order-processing-shop-orders-app
  namespace: shop
spec:
  replicas: 1
  selector:
    matchLabels:
      launcher.gokure.dev/application: order-processing
      launcher.gokure.dev/component: order-processing-shop
      launcher.gokure.dev/part: order-processing-shop-orders-app
  strategy: {}
  template:
    metadata:
      annotations:
        checksum/order-processing-shop-orders-settings: 9c38dfbf4f4e853d5e90d6b575e2e4bd6d162056e29d5a85b30ac84ebc2c5bcc
      labels:
        app.kubernetes.io/component: shop
        app.kubernetes.io/instance: order-processing
        app.kubernetes.io/name: order-processing.example.org
        launcher.gokure.dev/application: order-processing
        launcher.gokure.dev/component: order-processing-shop
        launcher.gokure.dev/part: order-processing-shop-orders-app
    spec:
      containers:
      - env:
        - name: QUEUE
          valueFrom:
            configMapKeyRef:
              key: queue
              name: order-processing-shop-orders-settings
        image: myregistry/consumer:v1.0.0
        name: order-processing-shop-orders-app
        resources:
          limits:
            memory: 128Mi
          requests:
            cpu: 100m
            memory: 128Mi
      serviceAccountName: order-processing-shop-orders-app
---
apiVersion: v1
automountServiceAccountToken: false
kind: ServiceAccount
metadata:
  labels:
    app.kubernetes.io/component: shop
    app.kubernetes.io/instance: order-processing
    app.kubernetes.io/managed-by: kurel
    app.kubernetes.io/name: order-processing.example.org
    app.kubernetes.io/version: 1.0.0
    launcher.gokure.dev/application: order-processing
    launcher.gokure.dev/component: order-processing-shop
    launcher.gokure.dev/part: order-processing-shop-orders-app
  name: order-processing-shop-orders-app
  namespace: shop
---
apiVersion: v1
data:
  queue: invoices
kind: ConfigMap
metadata:
  labels:
    app.kubernetes.io/component: shop
    app.kubernetes.io/instance: order-processing
    app.kubernetes.io/managed-by: kurel
    app.kubernetes.io/name: order-processing.example.org
    app.kubernetes.io/version: 1.0.0
    launcher.gokure.dev/application: order-processing
    launcher.gokure.dev/component: order-processing-shop
    launcher.gokure.dev/part: order-processing-shop-invoices-settings
  name: order-processing-shop-invoices-settings
  namespace: shop
---
apiVersion: apps/v1
kind: Deployment
metadata:
  labels:
    app.kubernetes.io/component: shop
    app.kubernetes.io/instance: order-processing
    app.kubernetes.io/managed-by: kurel
    app.kubernetes.io/name: order-processing.example.org
    app.kubernetes.io/version: 1.0.0
    launcher.gokure.dev/application: order-processing
    launcher.gokure.dev/component: order-processing-shop
    launcher.gokure.dev/part: order-processing-shop-invoices-app
  name: order-processing-shop-invoices-app
  namespace: shop
spec:
  replicas: 1
  selector:
    matchLabels:
      launcher.gokure.dev/application: order-processing
      launcher.gokure.dev/component: order-processing-shop
      launcher.gokure.dev/part: order-processing-shop-invoices-app
  strategy: {}
  template:
    metadata:
      annotations:
        checksum/order-processing-shop-invoices-settings: b6199586ecb9cc68872cabbf6c682edba676d1433373e90b79499192417adcce
      labels:
        app.kubernetes.io/component: shop
        app.kubernetes.io/instance: order-processing
        app.kubernetes.io/name: order-processing.example.org
        launcher.gokure.dev/application: order-processing
        launcher.gokure.dev/component: order-processing-shop
        launcher.gokure.dev/part: order-processing-shop-invoices-app
    spec:
      containers:
      - env:
        - name: QUEUE
          valueFrom:
            configMapKeyRef:
              key: queue
              name: order-processing-shop-invoices-settings
        image: myregistry/consumer:v1.0.0
        name: order-processing-shop-invoices-app
        resources:
          limits:
            memory: 128Mi
          requests:
            cpu: 100m
            memory: 128Mi
      serviceAccountName: order-processing-shop-invoices-app
---
apiVersion: v1
automountServiceAccountToken: false
kind: ServiceAccount
metadata:
  labels:
    app.kubernetes.io/component: shop
    app.kubernetes.io/instance: order-processing
    app.kubernetes.io/managed-by: kurel
    app.kubernetes.io/name: order-processing.example.org
    app.kubernetes.io/version: 1.0.0
    launcher.gokure.dev/application: order-processing
    launcher.gokure.dev/component: order-processing-shop
    launcher.gokure.dev/part: order-processing-shop-invoices-app
  name: order-processing-shop-invoices-app
  namespace: shop
```

</details>

## The package

It has one component, of the type `queue-consumers.example.org@v1`, with two queues.

```yaml {file="examples/custom-model/package.yaml"}
# A package whose one component has the type of a model it holds. The models are in models/.
# Builds on every profile in examples/cluster-profiles/, and on its own examples/cluster-profile.yaml.
apiVersion: launcher.gokure.dev/v1alpha1
kind: Package
metadata:
  name: order-processing.example.org
  version: v1.0.0
spec:
  inputs:
    image:
      type: image
      default:
        repository: myregistry/consumer
        tag: v1.0.0

  components:
    - id: shop
      type: queue-consumers.example.org@v1
      properties:
        image: "${ inputs.image.ref }"
        queues:
          - orders
          - invoices

  examples:
    minimal:
      profile: examples/cluster-profile.yaml
```

The type is a `kind: Model` document in the package's `models/` directory. It names a second model
once for each queue:

```yaml {file="examples/custom-model/models/consumers.yaml"}
# A model that names another model: one queue-consumer for each queue. Its file name
# sorts first, and kurel still registers it after queue-consumer.yaml, the model it names.
apiVersion: launcher.gokure.dev/v1alpha1
kind: Model
metadata:
  name: queue-consumers.example.org
  version: v1
spec:
  inputs:
    image: {type: string, required: true}
    queues:
      type: array
      required: true
      items: {type: string}
  outputs: {}
  components:
    - id: consumer
      name: "${ queue }"
      type: queue-consumer.example.org@v1
      forEach:
        as: queue
        in: "${ inputs.queues }"
      properties:
        image: "${inputs.image}"
        queue: "${ queue }"
```

That second model is one `ConfigMap` and one worker that reads the queue name from it:

```yaml {file="examples/custom-model/models/queue-consumer.yaml"}
# A component model: the type queue-consumer.example.org@v1 is one ConfigMap and
# one worker that reads the queue name from it. See pkg/oam/model/README.md.
apiVersion: launcher.gokure.dev/v1alpha1
kind: Model
metadata:
  name: queue-consumer.example.org
  version: v1
spec:
  inputs:
    image: {type: string, required: true}
    queue: {type: string, required: true}
    replicas: {type: integer, default: 1}
  outputs: {}
  components:
    - id: settings
      type: configmap@v1
      properties:
        data:
          queue: "${inputs.queue}"
    - id: app
      type: worker.launcher.gokure.dev@v1
      properties:
        image: "${inputs.image}"
        replicas: "${inputs.replicas}"
        env:
          - name: QUEUE
            valueFrom:
              configMapKeyRef:
                # The name the build gives the ConfigMap of the entry above.
                name: "${components.settings.name}"
                key: queue
```

A package build registers each model after the models it names, whatever the files are called.
[Component Models](/pkg/oam/model/README.md) describes the format and its limits.

## Cluster profiles

It builds on all six shared profiles. For your own cluster,
[write a platform file](/site/content/getting-started/write-a-platform-file.md).

## Try a change

**Your own image.**

```bash
kurel build examples/custom-model --profile examples/cluster-profiles/minimal.yaml -n shop \
  --set image=registry.example.com/shop:v2.0.0
```

Both workers run it:

```yaml {shows="part"}
        image: registry.example.com/shop:v2.0.0
```

**A second install under another name.**

```bash
kurel build examples/custom-model --profile examples/cluster-profiles/minimal.yaml -n shop --name store
```

```yaml {shows="part"}
  name: store-shop-orders-app
```
