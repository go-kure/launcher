# search

A search index on several nodes, each with its own name and its own volume. It teaches `statefulset`,
which takes the Kubernetes StatefulSet spec, with a headless `service` beside it. The image
`ghcr.io/example/search` stands for your own. [All examples](/examples/README.md).

## Build it

Run it from the top of a checkout of launcher: see [Build one](/examples/README.md#build-one).

```bash
kurel build examples/search --profile examples/cluster-profiles/minimal.yaml -n search
```

## What comes out

It writes: `Service`, `StatefulSet`.

The `Service` has `clusterIP: None`: it is a
[headless Service](https://kubernetes.io/docs/concepts/services-networking/service/#headless-services),
which gives each node a DNS name. The
[`StatefulSet`](https://kubernetes.io/docs/concepts/workloads/controllers/statefulset/) numbers its nodes
from `search-node-0` and makes a volume claim for each from `volumeClaimTemplates`. `FIRST_NODE` tells
every node the address of the first one.

<details><summary>All manifests</summary>

```yaml {shows="stdout"}
apiVersion: v1
kind: Service
metadata:
  labels:
    app.kubernetes.io/component: peers
    app.kubernetes.io/instance: search
    app.kubernetes.io/managed-by: kurel
    app.kubernetes.io/name: search.example.org
    app.kubernetes.io/version: 1.0.0
    launcher.gokure.dev/application: search
    launcher.gokure.dev/component: search-peers
    launcher.gokure.dev/part: search-peers
  name: search-peers
  namespace: search
spec:
  clusterIP: None
  ports:
  - name: http
    port: 9200
    protocol: TCP
    targetPort: 9200
  selector:
    app: search
  type: ClusterIP
---
apiVersion: apps/v1
kind: StatefulSet
metadata:
  labels:
    app.kubernetes.io/component: node
    app.kubernetes.io/instance: search
    app.kubernetes.io/managed-by: kurel
    app.kubernetes.io/name: search.example.org
    app.kubernetes.io/version: 1.0.0
    launcher.gokure.dev/application: search
    launcher.gokure.dev/component: search-node
    launcher.gokure.dev/part: search-node
  name: search-node
  namespace: search
spec:
  persistentVolumeClaimRetentionPolicy:
    whenDeleted: Retain
    whenScaled: Retain
  replicas: 3
  selector:
    matchLabels:
      app: search
  serviceName: search-peers
  template:
    metadata:
      labels:
        app: search
        app.kubernetes.io/component: node
        app.kubernetes.io/instance: search
        app.kubernetes.io/name: search.example.org
        launcher.gokure.dev/application: search
        launcher.gokure.dev/component: search-node
        launcher.gokure.dev/part: search-node
    spec:
      containers:
      - env:
        - name: FIRST_NODE
          value: search-node-0.search-peers
        image: ghcr.io/example/search:4.0.0
        name: search
        ports:
        - containerPort: 9200
          name: http
        resources:
          limits:
            memory: 512Mi
          requests:
            cpu: 100m
            memory: 512Mi
        volumeMounts:
        - mountPath: /var/lib/search
          name: data
  updateStrategy: {}
  volumeClaimTemplates:
  - metadata:
      name: data
    spec:
      accessModes:
      - ReadWriteOnce
      resources:
        requests:
          storage: 10Gi
    status: {}
```

</details>

## The package

- `inputs`: the image, the number of nodes and the size of each volume.
- `components`: a `service` with no cluster address, and a `statefulset` that names it as its
  `serviceName`. A `statefulset` writes no Service of its own.
- `examples`: the builds that `kurel validate` runs.

<details><summary>package.yaml</summary>

```yaml {file="examples/search/package.yaml"}
# A search index on several nodes. Each node keeps its own volume and its own name.
# Builds on every profile in examples/cluster-profiles/.
apiVersion: launcher.gokure.dev/v1alpha1
kind: Package
metadata:
  name: search.example.org
  version: v1.0.0
  description: A search index on several nodes, each with its own volume.
spec:
  inputs:
    image:
      type: image
      default:
        registry: ghcr.io
        repository: example/search
        tag: 4.0.0
    nodes:
      type: integer
      default: 3
    size:
      type: string
      default: 10Gi

  components:
    - id: peers                        # the headless Service that gives each node its name
      type: service@v1
      properties:
        clusterIP: None
        selector:
          app: "${ self.name }"
        ports:
          - name: http
            port: 9200

    - id: node
      type: statefulset@v1             # the apps/v1 StatefulSet spec, as Kubernetes has it
      properties:
        replicas: "${ inputs.nodes }"
        serviceName: "${ components.peers.name }"
        # What happens to a node's volume when you scale down, or delete the StatefulSet.
        persistentVolumeClaimRetentionPolicy:
          whenScaled: Retain
          whenDeleted: Retain
        selector:
          matchLabels:
            app: "${ self.name }"
        template:
          metadata:
            labels:
              app: "${ self.name }"
          spec:
            containers:
              - name: search
                image: "${ inputs.image.ref }"
                env:
                  - name: FIRST_NODE     # a fixed address: the first node, by name
                    value: "${ self.name + '-node-0.' + components.peers.name }"
                ports:
                  - name: http
                    containerPort: 9200
                resources:
                  requests:
                    cpu: 100m
                    memory: 512Mi
                  limits:
                    memory: 512Mi
                volumeMounts:
                  - name: data
                    mountPath: /var/lib/search
        volumeClaimTemplates:            # one volume for each node
          - metadata:
              name: data
            spec:
              accessModes:
                - ReadWriteOnce
              resources:
                requests:
                  storage: "${ inputs.size }"
  examples:
    three-nodes:
      profile: examples/cluster-profile.yaml
```

</details>

## What happens to the volumes

The package sets
[`persistentVolumeClaimRetentionPolicy`](https://kubernetes.io/docs/concepts/workloads/controllers/statefulset/#persistentvolumeclaim-retention)
to `Retain` twice: scaling down leaves the volume claims in place, and so does deleting the
StatefulSet. Removing a claim is yours to do.

## Cluster profiles

It builds on every shared profile: it needs no route and no operator. `prod` names a storage class for
the claims. `minimal` names none, so the cluster's default StorageClass applies, if it has one. On
`prod`:

```bash
kurel build examples/search --profile examples/cluster-profiles/prod.yaml -n search
```

```yaml {shows="part"}
      storageClassName: ssd
```

## Try a change

**More nodes.**

```bash
kurel build examples/search --profile examples/cluster-profiles/minimal.yaml -n search --set nodes=5
```

```yaml {shows="part"}
  replicas: 5
```

**Larger volumes.**

```bash
kurel build examples/search --profile examples/cluster-profiles/minimal.yaml -n search --set size=50Gi
```

```yaml {shows="part"}
          storage: 50Gi
```

**Another image tag.**

```bash
kurel build examples/search --profile examples/cluster-profiles/minimal.yaml -n search \
  --set image.tag=4.1.0
```

```yaml {shows="part"}
        image: ghcr.io/example/search:4.1.0
```
