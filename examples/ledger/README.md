# ledger

A PostgreSQL database that backs itself up to object storage, and a new database from those backups
with the same package. It teaches `backup` and `recovery` of the `postgresql` component. For a small
database behind an application, see [`notes`](/examples/notes/README.md). [All examples](/examples/README.md).

The cluster needs CloudNativePG and its Barman Cloud plugin, as the
[`postgresql` entry](/pkg/oam/builtin/components/README.md) says. You need a bucket, and keys that may
read, write and delete in it: the 30-day retention deletes old backups.

## Build it

Run it from the top of a checkout of launcher: see [Build one](/examples/README.md#build-one).

```bash
kurel build examples/ledger --profile examples/cluster-profiles/prod.yaml -n ledger
```

`kurel` also tells you what to do before you apply:

```text {shows="messages"}
Put these values in store "vault" before you apply:
  put accessKeyId and secretAccessKey at apps/ledger/ledger/backup in store vault   (Keys that may read, write and delete in the bucket)
A change to these Secrets does not restart the workload named; restart it yourself
  ledger-backup  launcher sees no workload to restart
```

The bucket `s3://example-backups/ledger` stands for yours: set it with `--set bucket=...`. For a store
that is compatible with S3, set `endpoint` too.

## What comes out

It writes: `Cluster`, `ObjectStore`, `ExternalSecret`, `ScheduledBackup`.

The `Cluster` is the database, with three instances. The `ObjectStore` names the bucket and the keys.
The `Cluster` sends its write-ahead log there, and the `ScheduledBackup` asks for a base backup on the
schedule in the package: every night at 03:00. It also asks for one backup at once (`immediate: true`).
The `ExternalSecret` fetches the keys from the cluster's secret store.

<details><summary>All manifests</summary>

```yaml {shows="stdout"}
apiVersion: postgresql.cnpg.io/v1
kind: Cluster
metadata:
  labels:
    app.kubernetes.io/component: db
    app.kubernetes.io/instance: ledger
    app.kubernetes.io/managed-by: kurel
    app.kubernetes.io/name: ledger.example.org
    app.kubernetes.io/version: 1.0.0
    launcher.gokure.dev/application: ledger
    launcher.gokure.dev/component: ledger-db
    launcher.gokure.dev/part: ledger-db
  name: ledger-db
  namespace: ledger
spec:
  affinity: {}
  enablePDB: true
  imageName: ghcr.io/cloudnative-pg/postgresql:17
  instances: 3
  plugins:
  - isWALArchiver: true
    name: barman-cloud.cloudnative-pg.io
    parameters:
      barmanObjectName: ledger-db
      serverName: first
  postgresql:
    syncReplicaElectionConstraint:
      enabled: false
  primaryUpdateStrategy: unsupervised
  resources: {}
  storage:
    size: 20Gi
    storageClass: ssd
---
apiVersion: barmancloud.cnpg.io/v1
kind: ObjectStore
metadata:
  labels:
    app.kubernetes.io/component: db
    app.kubernetes.io/instance: ledger
    app.kubernetes.io/managed-by: kurel
    app.kubernetes.io/name: ledger.example.org
    app.kubernetes.io/version: 1.0.0
    launcher.gokure.dev/application: ledger
    launcher.gokure.dev/component: ledger-db
    launcher.gokure.dev/part: ledger-db
  name: ledger-db
  namespace: ledger
spec:
  configuration:
    destinationPath: s3://example-backups/ledger
    s3Credentials:
      accessKeyId:
        key: accessKeyId
        name: ledger-backup
      secretAccessKey:
        key: secretAccessKey
        name: ledger-backup
  instanceSidecarConfiguration:
    resources: {}
  retentionPolicy: 30d
---
apiVersion: external-secrets.io/v1
kind: ExternalSecret
metadata:
  labels:
    app.kubernetes.io/instance: ledger
    app.kubernetes.io/managed-by: kurel
    app.kubernetes.io/name: ledger.example.org
    app.kubernetes.io/version: 1.0.0
    launcher.gokure.dev/application: ledger
  name: ledger-backup
  namespace: ledger
spec:
  data:
  - remoteRef:
      key: apps/ledger/ledger/backup
      property: accessKeyId
    secretKey: accessKeyId
  - remoteRef:
      key: apps/ledger/ledger/backup
      property: secretAccessKey
    secretKey: secretAccessKey
  refreshInterval: 1h0m0s
  secretStoreRef:
    kind: ClusterSecretStore
    name: vault
  target:
    name: ledger-backup
---
apiVersion: postgresql.cnpg.io/v1
kind: ScheduledBackup
metadata:
  labels:
    app.kubernetes.io/component: db
    app.kubernetes.io/instance: ledger
    app.kubernetes.io/managed-by: kurel
    app.kubernetes.io/name: ledger.example.org
    app.kubernetes.io/version: 1.0.0
    launcher.gokure.dev/application: ledger
    launcher.gokure.dev/component: ledger-db
    launcher.gokure.dev/part: ledger-db-nightly
  name: ledger-db-nightly
  namespace: ledger
spec:
  backupOwnerReference: self
  cluster:
    name: ledger-db
  immediate: true
  method: plugin
  pluginConfiguration:
    name: barman-cloud.cloudnative-pg.io
  schedule: 0 0 3 * * *
```

</details>

## The package

- `inputs`: the number of instances, the size of each volume, the bucket, its address, the folder this
  database writes, and `recovery`, which is empty for a new database.
- `components`: one `postgresql`. `backup` says where and when, `recovery` says what to start from.
- `traits`: `secret` names the keys of the bucket. The package holds no value of them.
- `examples`: the builds that `kurel validate` runs.

<details><summary>package.yaml</summary>

```yaml {file="examples/ledger/package.yaml"}
# PostgreSQL that backs itself up to object storage, and comes back from it.
# Builds on dev and prod of examples/cluster-profiles/; the other shared profiles name no PostgreSQL.
apiVersion: launcher.gokure.dev/v1alpha1
kind: Package
metadata:
  name: ledger.example.org
  version: v1.0.0
  description: A PostgreSQL database with backups to object storage.
spec:
  inputs:
    instances:
      type: integer
      default: 3
    size:
      type: string
      default: 20Gi
    bucket:
      type: string
      default: s3://example-backups/ledger
      description: Where the backups go, on S3 or a compatible store
    endpoint:
      type: string
      description: Address of an S3-compatible store; unset for AWS S3
    folder:
      type: string
      default: first
      description: The folder in the bucket this database writes
    recovery:
      type: object
      description: Set only to start a new database from another one's backups
      properties:
        source:
          type: object
          properties:
            serverName: {type: string, required: true}
            objectStoreName: {type: string, required: true}

  components:
    - id: db
      type: postgresql@v1
      properties:
        version: "17"
        replicas: "${ inputs.instances }"
        storageSize: "${ inputs.size }"
        backup:
          serverName: "${ inputs.folder }"
          retentionPolicy: 30d
          objectStore:
            destinationPath: "${ inputs.bucket }"
            endpointURL: "${ inputs.endpoint }"
            s3Credentials:
              accessKeyId:
                name: "${ secrets.backup.name }"
                key: accessKeyId
              secretAccessKey:
                name: "${ secrets.backup.name }"
                key: secretAccessKey
          schedules:
            - name: nightly
              schedule: "0 0 3 * * *"   # six fields, seconds first: every day at 03:00
        recovery: "${ inputs.recovery }"
      traits:
        - type: secret@v1
          properties:
            name: backup
            description: Keys that may read, write and delete in the bucket
            keys:
              - key: accessKeyId
              - key: secretAccessKey

  examples:
    daily:
      profile: examples/cluster-profile.yaml
    restore:
      values:
        - examples/restore.yaml
      profile: examples/cluster-profile.yaml
```

</details>

## A new database from the backups

A restore makes a new database. It does not rewind the one that runs
([CloudNativePG recovery](https://cloudnative-pg.io/docs/current/recovery)). So build it into a new
namespace, with this values file:

```yaml {file="examples/ledger/examples/restore.yaml"}
# Start a new database from the backups of the old one. Build it into a new namespace:
#   kurel build examples/ledger --profile <file> -n ledger-restored --values examples/ledger/examples/restore.yaml
folder: second              # the new database writes a folder of its own
recovery:
  source:
    serverName: first       # the folder the old database wrote
    # The ObjectStore this package writes in the new namespace. Leave it: with this name, kurel refuses
    # a build that would write the folder it reads; with another name it cannot compare the two.
    objectStoreName: ledger-db
```

```bash
kurel build examples/ledger --profile examples/cluster-profiles/prod.yaml -n ledger-restored \
  --values examples/ledger/examples/restore.yaml
```

The new namespace needs its own keys for the bucket. The build prints where to put them:

```text {shows="messages"}
Put these values in store "vault" before you apply:
  put accessKeyId and secretAccessKey at apps/ledger-restored/ledger/backup in store vault   (Keys that may read, write and delete in the bucket)
A change to these Secrets does not restart the workload named; restart it yourself
  ledger-backup  launcher sees no workload to restart
```

The database starts from a backup:

```yaml {shows="part"}
  bootstrap:
    recovery:
      source: ledger-db-recovery-source
```

It reads the folder `first` through the `ObjectStore` `ledger-db`, which this same package writes in the
new namespace:

```yaml {shows="part"}
  externalClusters:
  - name: ledger-db-recovery-source
    plugin:
      name: barman-cloud.cloudnative-pg.io
      parameters:
        barmanObjectName: ledger-db
        serverName: first
```

It writes its own backups to the folder `second`. Leave `objectStoreName` as it is. With that name,
`kurel` refuses a build that would write the folder it reads; with another name it cannot compare the
two. The new database finds the old backups in the bucket of its own build, so give it the same `bucket`
and `endpoint` as the old one.

## A cluster with no secret store

There you make the Secret yourself, and `kurel` tells you which:

```bash
kurel build examples/ledger --profile examples/cluster-profiles/dev.yaml -n ledger
```

```text {shows="messages"}
Create these Secrets in namespace ledger before you apply (no secret store in the platform file):
  ledger-backup with accessKeyId and secretAccessKey   (Keys that may read, write and delete in the bucket)
A change to these Secrets does not restart the workload named; restart it yourself
  ledger-backup  launcher sees no workload to restart
```

## Cluster profiles

It builds on `dev` and `prod`. It does not build on the others:

- `minimal`, `getting-started`, `nginx-certmanager-vault`, `gateway-certmanager-aws`: no PostgreSQL
  operator, so the profile `does not serve postgresql.cnpg.io/v1/Cluster`, and no Barman Cloud plugin.

For your own cluster, [write a platform file](/site/content/getting-started/write-a-platform-file.md)
that lists `postgresql.cnpg.io/v1` and `barmancloud.cnpg.io/v1` under `apis`.

## Try a change

**One instance with a larger volume.**

```bash
kurel build examples/ledger --profile examples/cluster-profiles/prod.yaml -n ledger \
  --set instances=1 --set size=100Gi
```

```yaml {shows="part"}
  instances: 1
```

```yaml {shows="part"}
    size: 100Gi
```

**A store that is compatible with S3.**

```bash
kurel build examples/ledger --profile examples/cluster-profiles/prod.yaml -n ledger \
  --set endpoint=https://s3.example.internal
```

```yaml {shows="part"}
    endpointURL: https://s3.example.internal
```
