# shop

A web front, an API, a worker and their database in one package. It teaches how one part gets the
address and the login of another. The `ghcr.io/example/shop-*` images stand for your own.
[All examples](/examples/README.md).

Each part has an example of its own: [`notes`](/examples/notes/README.md) for a web service with
PostgreSQL, [`portal`](/examples/portal/README.md) for a web application over HTTPS,
[`mailer`](/examples/mailer/README.md) for a worker and its Secret.

## Build it

Run it from the top of a checkout of launcher: see [Build one](/examples/README.md#build-one).

```bash
kurel build examples/shop --profile examples/cluster-profiles/prod.yaml -n shop
```

`kurel` also tells you what to do before you apply:

```text {shows="messages"}
Put these values in store "vault" before you apply:
  put password and username at apps/shop/shop/db in store vault   (Login for the database; the username must be app)
A change to these Secrets does not restart the workload named; restart it yourself
  shop-db  read by Deployment shop-api, Deployment shop-worker
```

The username is `app`, the owner that CloudNativePG creates the database with.

## What comes out

It writes: `ExternalSecret`, `Cluster`, `Deployment`, `Service`, `ServiceAccount`, `HTTPRoute`, `NetworkPolicy`.

The `Cluster` is the database. Each of the other three parts is a `Deployment`; the web front and the API
have a `Service`, and the web front has a route. The `NetworkPolicy` lets the gateway reach the web front.

<details><summary>All manifests</summary>

```yaml {shows="stdout"}
apiVersion: external-secrets.io/v1
kind: ExternalSecret
metadata:
  labels:
    app.kubernetes.io/instance: shop
    app.kubernetes.io/managed-by: kurel
    app.kubernetes.io/name: shop.example.org
    app.kubernetes.io/version: 1.0.0
    launcher.gokure.dev/application: shop
  name: shop-db
  namespace: shop
spec:
  data:
  - remoteRef:
      key: apps/shop/shop/db
      property: password
    secretKey: password
  - remoteRef:
      key: apps/shop/shop/db
      property: username
    secretKey: username
  refreshInterval: 1h0m0s
  secretStoreRef:
    kind: ClusterSecretStore
    name: vault
  target:
    name: shop-db
---
apiVersion: postgresql.cnpg.io/v1
kind: Cluster
metadata:
  labels:
    app.kubernetes.io/component: db
    app.kubernetes.io/instance: shop
    app.kubernetes.io/managed-by: kurel
    app.kubernetes.io/name: shop.example.org
    app.kubernetes.io/version: 1.0.0
    launcher.gokure.dev/application: shop
    launcher.gokure.dev/component: shop-db
    launcher.gokure.dev/part: shop-db
  name: shop-db
  namespace: shop
spec:
  affinity: {}
  bootstrap:
    initdb:
      secret:
        name: shop-db
  enablePDB: false
  imageName: ghcr.io/cloudnative-pg/postgresql:16
  instances: 1
  postgresql:
    syncReplicaElectionConstraint:
      enabled: false
  primaryUpdateStrategy: unsupervised
  resources: {}
  storage:
    size: 5Gi
    storageClass: ssd
---
apiVersion: apps/v1
kind: Deployment
metadata:
  labels:
    app.kubernetes.io/component: api
    app.kubernetes.io/instance: shop
    app.kubernetes.io/managed-by: kurel
    app.kubernetes.io/name: shop.example.org
    app.kubernetes.io/version: 1.0.0
    launcher.gokure.dev/application: shop
    launcher.gokure.dev/component: shop-api
    launcher.gokure.dev/part: shop-api
  name: shop-api
  namespace: shop
spec:
  replicas: 1
  selector:
    matchLabels:
      launcher.gokure.dev/application: shop
      launcher.gokure.dev/component: shop-api
      launcher.gokure.dev/part: shop-api
  strategy: {}
  template:
    metadata:
      labels:
        app.kubernetes.io/component: api
        app.kubernetes.io/instance: shop
        app.kubernetes.io/name: shop.example.org
        launcher.gokure.dev/application: shop
        launcher.gokure.dev/component: shop-api
        launcher.gokure.dev/part: shop-api
    spec:
      containers:
      - env:
        - name: DATABASE_HOST
          value: shop-db-rw
        - name: DATABASE_USER
          valueFrom:
            secretKeyRef:
              key: username
              name: shop-db
        - name: DATABASE_PASSWORD
          valueFrom:
            secretKeyRef:
              key: password
              name: shop-db
        image: ghcr.io/example/shop-api:1.0.0
        name: shop-api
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
      serviceAccountName: shop-api
---
apiVersion: v1
kind: Service
metadata:
  labels:
    app.kubernetes.io/component: api
    app.kubernetes.io/instance: shop
    app.kubernetes.io/managed-by: kurel
    app.kubernetes.io/name: shop.example.org
    app.kubernetes.io/version: 1.0.0
    launcher.gokure.dev/application: shop
    launcher.gokure.dev/component: shop-api
    launcher.gokure.dev/part: shop-api
  name: shop-api
  namespace: shop
spec:
  ports:
  - name: http
    port: 8080
    protocol: TCP
    targetPort: 8080
  selector:
    launcher.gokure.dev/application: shop
    launcher.gokure.dev/component: shop-api
    launcher.gokure.dev/part: shop-api
  type: ClusterIP
---
apiVersion: v1
automountServiceAccountToken: false
kind: ServiceAccount
metadata:
  labels:
    app.kubernetes.io/component: api
    app.kubernetes.io/instance: shop
    app.kubernetes.io/managed-by: kurel
    app.kubernetes.io/name: shop.example.org
    app.kubernetes.io/version: 1.0.0
    launcher.gokure.dev/application: shop
    launcher.gokure.dev/component: shop-api
    launcher.gokure.dev/part: shop-api
  name: shop-api
  namespace: shop
---
apiVersion: apps/v1
kind: Deployment
metadata:
  labels:
    app.kubernetes.io/component: worker
    app.kubernetes.io/instance: shop
    app.kubernetes.io/managed-by: kurel
    app.kubernetes.io/name: shop.example.org
    app.kubernetes.io/version: 1.0.0
    launcher.gokure.dev/application: shop
    launcher.gokure.dev/component: shop-worker
    launcher.gokure.dev/part: shop-worker
  name: shop-worker
  namespace: shop
spec:
  replicas: 1
  selector:
    matchLabels:
      launcher.gokure.dev/application: shop
      launcher.gokure.dev/component: shop-worker
      launcher.gokure.dev/part: shop-worker
  strategy: {}
  template:
    metadata:
      labels:
        app.kubernetes.io/component: worker
        app.kubernetes.io/instance: shop
        app.kubernetes.io/name: shop.example.org
        launcher.gokure.dev/application: shop
        launcher.gokure.dev/component: shop-worker
        launcher.gokure.dev/part: shop-worker
    spec:
      containers:
      - env:
        - name: DATABASE_HOST
          value: shop-db-rw
        - name: DATABASE_USER
          valueFrom:
            secretKeyRef:
              key: username
              name: shop-db
        - name: DATABASE_PASSWORD
          valueFrom:
            secretKeyRef:
              key: password
              name: shop-db
        image: ghcr.io/example/shop-worker:1.0.0
        name: shop-worker
        resources:
          limits:
            memory: 128Mi
          requests:
            cpu: 100m
            memory: 128Mi
      serviceAccountName: shop-worker
---
apiVersion: v1
automountServiceAccountToken: false
kind: ServiceAccount
metadata:
  labels:
    app.kubernetes.io/component: worker
    app.kubernetes.io/instance: shop
    app.kubernetes.io/managed-by: kurel
    app.kubernetes.io/name: shop.example.org
    app.kubernetes.io/version: 1.0.0
    launcher.gokure.dev/application: shop
    launcher.gokure.dev/component: shop-worker
    launcher.gokure.dev/part: shop-worker
  name: shop-worker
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
      - env:
        - name: API_URL
          value: http://shop-api:8080
        image: ghcr.io/example/shop-web:1.0.0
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
---
apiVersion: gateway.networking.k8s.io/v1
kind: HTTPRoute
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
  hostnames:
  - shop.apps.example.internal
  parentRefs:
  - name: internal
    namespace: gateway-system
  rules:
  - backendRefs:
    - name: shop-web
      port: 8080
---
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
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
  name: shop-web-allow-ingress-traffic
  namespace: shop
spec:
  ingress:
  - from:
    - namespaceSelector:
        matchLabels:
          kubernetes.io/metadata.name: gateway-system
      podSelector:
        matchLabels:
          app.kubernetes.io/name: envoy
    ports:
    - port: 8080
      protocol: TCP
  podSelector:
    matchLabels:
      launcher.gokure.dev/application: shop
      launcher.gokure.dev/component: shop-web
  policyTypes:
  - Ingress
```

</details>

## How the parts find each other

- **The database's address.** The API and the worker read `components.db.rw_service.name`, the Service
  that CloudNativePG creates for writing, so `DATABASE_HOST` is `shop-db-rw`.
- **The API's address.** The web front reads `components.api.service.name`, so `API_URL` is
  `http://shop-api:8080`.
- **The login.** One Secret, `shop-db`. The database takes its owner's login from it
  (`credentialsSecret`), and the `secret` trait of the API and of the worker reads it.

A part that reads another comes after it in the manifests: the database before the API and the worker,
the API before the web front. This is the order of the output; applying it waits for nothing. To set an
order that no read gives, see [dependency rules](/pkg/oam/builtin/policies/README.md).

## The package

- `inputs`: the three images, who reaches the web front (`exposure`) and the host name.
- `components`: a `postgresql`, two `webservice` and a `worker`.
- `traits`: `expose` gives the web front its route, `secret` gives the login to the API and the worker.
- `examples`: the builds that `kurel validate` runs.

<details><summary>package.yaml</summary>

```yaml {file="examples/shop/package.yaml"}
# A shop: a web front, an API, a worker and their database, in one package.
# Builds on dev and prod of examples/cluster-profiles/; the other shared profiles name no PostgreSQL.
apiVersion: launcher.gokure.dev/v1alpha1
kind: Package
metadata:
  name: shop.example.org
  version: v1.0.0
  description: A web front, an API, a worker and a PostgreSQL database.
spec:
  inputs:
    apiImage:
      type: image
      default: {registry: ghcr.io, repository: example/shop-api, tag: 1.0.0}
    webImage:
      type: image
      default: {registry: ghcr.io, repository: example/shop-web, tag: 1.0.0}
    workerImage:
      type: image
      default: {registry: ghcr.io, repository: example/shop-worker, tag: 1.0.0}
    exposure:
      type: class
      of:
        - gateway.networking.k8s.io/v1/Gateway
        - networking.k8s.io/v1/IngressClass
      default: internal
    host:
      type: string
      description: Host name; default shop.<domain of the exposure>

  locals:
    - name: host
      expr: "${ inputs.host != null ? inputs.host : 'shop.' + platform.domain(inputs.exposure, 'localtest.me') }"

  components:
    - id: db
      type: postgresql@v1
      properties:
        storageSize: 5Gi
        credentialsSecret: "${ secrets.db.name }"

    - id: api
      type: webservice@v1
      properties:
        image: "${ inputs.apiImage.ref }"
        port: 8080
        env:
          - name: DATABASE_HOST
            value: "${ components.db.rw_service.name }"
      traits:
        - type: secret@v1
          properties:
            name: db
            description: Login for the database; the username must be app
            keys:
              - key: username
                env: DATABASE_USER
              - key: password
                env: DATABASE_PASSWORD

    - id: web
      type: webservice@v1
      properties:
        image: "${ inputs.webImage.ref }"
        port: 8080
        env:
          - name: API_URL
            value: "${ 'http://' + components.api.service.name + ':8080' }"
      traits:
        - type: expose@v1
          properties:
            class: "${ inputs.exposure }"
            hostnames:
              - "${ locals.host }"

    - id: worker
      type: worker@v1
      properties:
        image: "${ inputs.workerImage.ref }"
        env:
          - name: DATABASE_HOST
            value: "${ components.db.rw_service.name }"
      traits:
        - type: secret@v1             # the same Secret as the API's
          properties:
            name: db
            description: Login for the database; the username must be app
            keys:
              - key: username
                env: DATABASE_USER
              - key: password
                env: DATABASE_PASSWORD

  examples:
    internal:
      profile: examples/cluster-profile.yaml
```

</details>

## Cluster profiles

It builds on `dev` and `prod`. It does not build on the others:

- `minimal`, `getting-started`, `nginx-certmanager-vault`: they offer a public route only, so
  `no Gateway or IngressClass class of the Cluster Profile serves "internal"`, and they have no
  PostgreSQL operator.
- `gateway-certmanager-aws`: no PostgreSQL operator, so the profile
  `does not serve postgresql.cnpg.io/v1/Cluster`.

For your own cluster, [write a platform file](/site/content/getting-started/write-a-platform-file.md).

## Try a change

**A new release of the API.**

```bash
kurel build examples/shop --profile examples/cluster-profiles/prod.yaml -n shop --set apiImage.tag=1.1.0
```

```yaml {shows="part"}
        image: ghcr.io/example/shop-api:1.1.0
```

**Your own host name.** The cluster must accept it: on `prod`'s internal route it ends in
`.apps.example.internal`.

```bash
kurel build examples/shop --profile examples/cluster-profiles/prod.yaml -n shop \
  --set host=store.apps.example.internal
```

```yaml {shows="part"}
  - store.apps.example.internal
```

**A public address.** Set it only if you want the shop reachable from outside.

```bash
kurel build examples/shop --profile examples/cluster-profiles/prod.yaml -n shop --set exposure=public
```

```yaml {shows="part"}
  - shop.example.com
```
