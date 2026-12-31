# notes

A team notes service: one web process, a PostgreSQL database, a volume for attached files and two
Secrets. Start from it when your application keeps data. The image `ghcr.io/example/notes` stands for
your own. [All examples](/examples/README.md).

## Build it

Run it from the top of a checkout of launcher: see [Build one](/examples/README.md#build-one).

```bash
kurel build examples/notes --profile examples/cluster-profiles/dev.yaml -n notes
```

`kurel` also tells you what to do before you apply:

```text {shows="messages"}
Create these Secrets in namespace notes before you apply (no secret store in the platform file):
  notes-app with sessionKey   (Session signing key)
  notes-db with password and username   (Login for the database; with the bundled PostgreSQL the username must be app)
A change to these Secrets does not restart the workload named; restart it yourself
  notes-app  read by Deployment notes-app
  notes-db   read by Deployment notes-app
warning: component "notes-app" trait "expose": the class "nginx" states no trafficFrom, so the trait adds no NetworkPolicy rule for its traffic
warning: component "notes-app" trait "pvc": no StorageClass class of the Cluster Profile serves "bulk"; the default class "local-path" stands in
warning: component "notes-db": no StorageClass class of the Cluster Profile serves "fast"; the default class "local-path" stands in
```

## What comes out

It writes: `Cluster`, `Deployment`, `Service`, `ServiceAccount`, `PersistentVolumeClaim`, `Ingress`.

The `Cluster` is the database. The `Deployment`, `Service` and `Ingress` serve the web process at
`https://notes.dev.example.internal`. The `PersistentVolumeClaim` holds the attached files.

<details><summary>All manifests</summary>

```yaml {shows="stdout"}
apiVersion: postgresql.cnpg.io/v1
kind: Cluster
metadata:
  labels:
    app.kubernetes.io/component: db
    app.kubernetes.io/instance: notes
    app.kubernetes.io/managed-by: kurel
    app.kubernetes.io/name: notes.example.org
    app.kubernetes.io/version: 1.0.0
    launcher.gokure.dev/application: notes
    launcher.gokure.dev/component: notes-db
    launcher.gokure.dev/part: notes-db
  name: notes-db
  namespace: notes
spec:
  affinity: {}
  bootstrap:
    initdb:
      secret:
        name: notes-db
  enablePDB: false
  imageName: ghcr.io/cloudnative-pg/postgresql:17
  instances: 1
  postgresql:
    syncReplicaElectionConstraint:
      enabled: false
  primaryUpdateStrategy: unsupervised
  resources: {}
  storage:
    size: 5Gi
    storageClass: local-path
---
apiVersion: apps/v1
kind: Deployment
metadata:
  labels:
    app.kubernetes.io/component: app
    app.kubernetes.io/instance: notes
    app.kubernetes.io/managed-by: kurel
    app.kubernetes.io/name: notes.example.org
    app.kubernetes.io/version: 1.0.0
    launcher.gokure.dev/application: notes
    launcher.gokure.dev/component: notes-app
    launcher.gokure.dev/part: notes-app
  name: notes-app
  namespace: notes
spec:
  replicas: 1
  selector:
    matchLabels:
      launcher.gokure.dev/application: notes
      launcher.gokure.dev/component: notes-app
      launcher.gokure.dev/part: notes-app
  strategy:
    type: Recreate
  template:
    metadata:
      labels:
        app.kubernetes.io/component: app
        app.kubernetes.io/instance: notes
        app.kubernetes.io/name: notes.example.org
        launcher.gokure.dev/application: notes
        launcher.gokure.dev/component: notes-app
        launcher.gokure.dev/part: notes-app
    spec:
      containers:
      - env:
        - name: BASE_URL
          value: https://notes.dev.example.internal
        - name: DATABASE_HOST
          value: notes-db-rw
        - name: DATABASE_NAME
          value: app
        - name: DATABASE_PORT
          value: "5432"
        - name: DATABASE_SSLMODE
          value: disable
        - name: STORAGE_PATH
          value: /var/lib/notes
        - name: DATABASE_USER
          valueFrom:
            secretKeyRef:
              key: username
              name: notes-db
        - name: DATABASE_PASSWORD
          valueFrom:
            secretKeyRef:
              key: password
              name: notes-db
        - name: SESSION_SECRET
          valueFrom:
            secretKeyRef:
              key: sessionKey
              name: notes-app
        image: ghcr.io/example/notes:3.2.0
        name: notes-app
        ports:
        - containerPort: 8080
          name: http
          protocol: TCP
        resources:
          limits:
            memory: 256Mi
          requests:
            cpu: 100m
            memory: 256Mi
        volumeMounts:
        - mountPath: /var/lib/notes
          name: attachments
      serviceAccountName: notes-app
      volumes:
      - name: attachments
        persistentVolumeClaim:
          claimName: notes-app-attachments
---
apiVersion: v1
kind: Service
metadata:
  labels:
    app.kubernetes.io/component: app
    app.kubernetes.io/instance: notes
    app.kubernetes.io/managed-by: kurel
    app.kubernetes.io/name: notes.example.org
    app.kubernetes.io/version: 1.0.0
    launcher.gokure.dev/application: notes
    launcher.gokure.dev/component: notes-app
    launcher.gokure.dev/part: notes-app
  name: notes-app
  namespace: notes
spec:
  ports:
  - name: http
    port: 8080
    protocol: TCP
    targetPort: 8080
  selector:
    launcher.gokure.dev/application: notes
    launcher.gokure.dev/component: notes-app
    launcher.gokure.dev/part: notes-app
  type: ClusterIP
---
apiVersion: v1
automountServiceAccountToken: false
kind: ServiceAccount
metadata:
  labels:
    app.kubernetes.io/component: app
    app.kubernetes.io/instance: notes
    app.kubernetes.io/managed-by: kurel
    app.kubernetes.io/name: notes.example.org
    app.kubernetes.io/version: 1.0.0
    launcher.gokure.dev/application: notes
    launcher.gokure.dev/component: notes-app
    launcher.gokure.dev/part: notes-app
  name: notes-app
  namespace: notes
---
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  labels:
    app.kubernetes.io/component: app
    app.kubernetes.io/instance: notes
    app.kubernetes.io/managed-by: kurel
    app.kubernetes.io/name: notes.example.org
    app.kubernetes.io/version: 1.0.0
    launcher.gokure.dev/application: notes
    launcher.gokure.dev/component: notes-app
    launcher.gokure.dev/part: notes-app
  name: notes-app-attachments
  namespace: notes
spec:
  accessModes:
  - ReadWriteOnce
  resources:
    requests:
      storage: 10Gi
  storageClassName: local-path
---
apiVersion: networking.k8s.io/v1
kind: Ingress
metadata:
  annotations:
    cert-manager.io/cluster-issuer: office-ca
    nginx.ingress.kubernetes.io/force-ssl-redirect: "true"
    nginx.ingress.kubernetes.io/ssl-redirect: "true"
  labels:
    app.kubernetes.io/component: app
    app.kubernetes.io/instance: notes
    app.kubernetes.io/managed-by: kurel
    app.kubernetes.io/name: notes.example.org
    app.kubernetes.io/version: 1.0.0
    launcher.gokure.dev/application: notes
    launcher.gokure.dev/component: notes-app
    launcher.gokure.dev/part: notes-app
  name: notes-app
  namespace: notes
spec:
  ingressClassName: nginx
  rules:
  - host: notes.dev.example.internal
    http:
      paths:
      - backend:
          service:
            name: notes-app
            port:
              number: 8080
        path: /
        pathType: Prefix
  tls:
  - hosts:
    - notes.dev.example.internal
    secretName: notes-app-tls
```

</details>

## The package

- `inputs`: what you may change, most with a default.
- `exclusive`: the bundled database or your own server, exactly one.
- `locals`: values worked out once, such as the host name.
- `checks`: refuses a bundled database smaller than 5Gi.
- `components`: `db` is the database, `app` is the web service. `when` leaves a part out.
- `traits` of `app`: the Secrets, the volume, the address from outside and, where the cluster runs
  VictoriaMetrics, the collection of metrics.
- `examples`: the builds that `kurel validate` runs.

<details><summary>package.yaml</summary>

```yaml {file="examples/notes/package.yaml"}
# Kurel package format, design docs/kurel/design.md: `kurel build` and `kurel validate` read it.
# Reference package 2: a realistic application with a database, persistent storage, secrets and
# monitoring. Uses only first-release features (design section 14).
# Builds on dev and prod of examples/cluster-profiles/; the other shared profiles lack what it asks for.
apiVersion: launcher.gokure.dev/v1alpha1
kind: Package
metadata:
  name: notes.example.org
  version: v1.0.0
  description: A team notes service - one web process, PostgreSQL, file attachments, metrics.
spec:
  inputs:
    image:
      type: image
      default:
        registry: ghcr.io
        repository: example/notes
        tag: 3.2.0
    replicas:
      type: integer
      default: 1
    memory:
      type: string
      default: 256Mi
    exposure:
      type: class
      of:
        - gateway.networking.k8s.io/v1/Gateway
        - networking.k8s.io/v1/IngressClass
      default: internal
    host:
      type: string
      description: Host name; default notes.<domain of the exposure>
    attachments:
      type: object
      properties:
        size:
          type: string
          default: 10Gi
    database:                         # in-cluster PostgreSQL, on unless switched off
      type: object
      enabledByDefault: true
      properties:
        instances:
          type: integer
          default: 1
        size:
          type: string
          default: 5Gi
        version:
          type: string
          default: "17"
    externalDatabase:                 # an existing server instead
      type: object
      enabledByDefault: false
      properties:
        host:
          type: string
          required: true              # required only while externalDatabase.enabled is true
        port:
          type: integer
          default: 5432
        name:
          type: string
          default: notes
        sslMode:
          type: string
          default: require
          enum:
            - disable
            - require
            - verify-full
    metrics:
      type: boolean
      default: true
      description: Scrape /metrics where the cluster runs VictoriaMetrics

  exclusive:
    - keys:
        - database
        - externalDatabase
      required: true                  # exactly one of the two is enabled

  locals:
    - name: host                      # platform.domain takes the class input itself
      expr: "${ inputs.host != null ? inputs.host : 'notes.' + platform.domain(inputs.exposure, 'localtest.me') }"
    - name: db                        # written once, read by the app; reads components.db: after db
      # Each feature's fields are read behind that feature's own switch (3.3). The exclusive group
      # makes the last branch unreachable, but the guard check reads expressions, not groups.
      expr: >-
        ${ inputs.database.enabled
           ? {'host': components.db.rw_service.name, 'port': 5432, 'name': 'app', 'sslMode': 'disable'}
           : inputs.externalDatabase.enabled
             ? {'host': inputs.externalDatabase.host, 'port': inputs.externalDatabase.port,
                'name': inputs.externalDatabase.name, 'sslMode': inputs.externalDatabase.sslMode}
             : {'host': '', 'port': 0, 'name': '', 'sslMode': ''} }

  checks:
    - expr: "${ !inputs.database.enabled || !quantity(inputs.database.size).isLessThan(quantity('5Gi')) }"
      message: "database.size must be at least 5Gi"

  components:
    - id: db
      type: postgresql@v1
      when: "${ inputs.database.enabled }"
      properties:
        version: "${ inputs.database.version }"
        replicas: "${ inputs.database.instances }"
        storageSize: "${ inputs.database.size }"
        storage:
          class: fast
        credentialsSecret: "${ secrets.db.name }"

    - id: app
      type: webservice@v1
      properties:
        image: "${ inputs.image.ref }"
        replicas: "${ inputs.replicas }"
        port: 8080
        resources:
          requests:
            memory: "${ inputs.memory }"
        env:
          - name: BASE_URL
            value: "${ 'https://' + locals.host }"
          - name: DATABASE_HOST
            value: "${ locals.db.host }"
          - name: DATABASE_NAME
            value: "${ locals.db.name }"
          - name: DATABASE_PORT
            value: "${ string(locals.db.port) }"
          - name: DATABASE_SSLMODE
            value: "${ locals.db.sslMode }"
          - name: STORAGE_PATH
            value: /var/lib/notes
      traits:
        - type: secret@v1
          properties:
            name: db
            description: Login for the database; with the bundled PostgreSQL the username must be app
            keys:
              - key: username
                env: DATABASE_USER
              - key: password
                env: DATABASE_PASSWORD
        - type: secret@v1
          properties:
            name: app
            description: Session signing key
            keys:
              - key: sessionKey
                env: SESSION_SECRET
        - type: pvc@v1                # more than one pod needs a volume they can share
          properties:
            name: attachments
            size: "${ inputs.attachments.size }"
            mountPath: /var/lib/notes
            class: "${ inputs.replicas > 1 ? 'shared' : 'bulk' }"
        - type: expose@v1
          properties:
            class: "${ inputs.exposure }"
            hostnames:
              - "${ locals.host }"
        - type: monitoring@v1         # VictoriaMetrics scrape, where the cluster has it; the build adds
                                      # the collector's NetworkPolicy allowance from the profile (design 6.4)
          when: "${ inputs.metrics && platform.hasAPI('operator.victoriametrics.com/v1beta1/VMServiceScrape') }"
          properties:
            path: /metrics

  examples:
    laptop:
      values:
        - examples/laptop.yaml
      profile: examples/kind-profile.yaml
    production:
      values:
        - examples/production.yaml
      profile: examples/production-profile.yaml
```

</details>

## Cluster profiles

It builds on `dev` and `prod`. It does not build on the others:

- `getting-started`, `minimal`, `nginx-certmanager-vault`: no class serves `internal`, no storage class
  serves `shared`, and there is no PostgreSQL operator.
- `gateway-certmanager-aws`: no PostgreSQL operator, so it does not serve
  `postgresql.cnpg.io/v1/Cluster`, and no storage class serves `shared`.

With your own database server and a public address, one replica builds on those four too. On
`minimal`:

```bash
kurel build examples/notes --profile examples/cluster-profiles/minimal.yaml -n notes \
  --set exposure=public --set database.enabled=false \
  --set externalDatabase.enabled=true --set externalDatabase.host=db.example.com
```

The same settings work on `getting-started`, `nginx-certmanager-vault` and `gateway-certmanager-aws`.
`exposure=public` picks the cluster's public route: set it only if you want that. It gives no address
of your own. On `minimal` the address is `notes.localtest.me`, served over HTTP only; `--set host=...`
sets yours.
For your own cluster, [write a platform file](/site/content/getting-started/write-a-platform-file.md).

## Try a change

**A bigger volume for attached files.**

```bash
kurel build examples/notes --profile examples/cluster-profiles/dev.yaml -n notes --set attachments.size=50Gi
```

The claim asks for more:

```yaml {shows="part"}
      storage: 50Gi
```

**Your own host name.** The cluster must accept it: on `dev` it ends in `.dev.example.internal`.

```bash
kurel build examples/notes --profile examples/cluster-profiles/dev.yaml -n notes --set host=team.dev.example.internal
```

The `Ingress` gets your name:

```yaml {shows="part"}
  - host: team.dev.example.internal
```

**A production install.** A values file holds the settings:

```yaml {file="examples/notes/examples/production.yaml"}
# What a user writes to install notes on a production cluster, such as the one of production-profile.yaml.
# Two replicas make the attachments volume "shared" (cephfs, ReadWriteMany) by themselves.
exposure: public
replicas: 2
database:
  instances: 3
  size: 50Gi
attachments:
  size: 100Gi
```

```bash
kurel build examples/notes --profile examples/cluster-profiles/prod.yaml \
  --values examples/notes/examples/production.yaml -n notes-prod
```

The web service runs twice and the database three times:

```yaml {shows="part"}
  replicas: 2
```

```yaml {shows="part"}
  instances: 3
```

The Secrets come from the cluster's secret store:

```yaml {shows="part"}
kind: ExternalSecret
```
