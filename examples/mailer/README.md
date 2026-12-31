# mailer

A worker that sends queued mail. It teaches a process that serves nothing, so it gets no `Service` and
nothing calls it, and that reads a setting and a Secret. The image `ghcr.io/example/mailer` stands for
your own. [All examples](/examples/README.md).

## Build it

Run it from the top of a checkout of launcher: see [Build one](/examples/README.md#build-one).

```bash
kurel build examples/mailer --profile examples/cluster-profiles/getting-started.yaml -n mailer
```

`kurel` also tells you what to do before you apply:

```text {shows="messages"}
Put these values in store "vault" before you apply:
  put password and username at mailer/smtp in store vault   (Login for the mail server)
A change to these Secrets does not restart the workload named; restart it yourself
  mailer-smtp  read by Deployment mailer-worker
```

## What comes out

It writes: `Deployment`, `ServiceAccount`, `ExternalSecret`.

The `Deployment` runs the worker. The `ExternalSecret` fetches the login for the mail server from the
cluster's secret store and puts it in the Secret `mailer-smtp`.

<details><summary>All manifests</summary>

```yaml {shows="stdout"}
apiVersion: apps/v1
kind: Deployment
metadata:
  labels:
    app.kubernetes.io/component: worker
    app.kubernetes.io/instance: mailer
    app.kubernetes.io/managed-by: kurel
    app.kubernetes.io/name: mailer.example.org
    app.kubernetes.io/version: 1.0.0
    launcher.gokure.dev/application: mailer
    launcher.gokure.dev/component: mailer-worker
    launcher.gokure.dev/part: mailer-worker
  name: mailer-worker
  namespace: mailer
spec:
  replicas: 1
  selector:
    matchLabels:
      launcher.gokure.dev/application: mailer
      launcher.gokure.dev/component: mailer-worker
      launcher.gokure.dev/part: mailer-worker
  strategy: {}
  template:
    metadata:
      labels:
        app.kubernetes.io/component: worker
        app.kubernetes.io/instance: mailer
        app.kubernetes.io/name: mailer.example.org
        launcher.gokure.dev/application: mailer
        launcher.gokure.dev/component: mailer-worker
        launcher.gokure.dev/part: mailer-worker
    spec:
      containers:
      - env:
        - name: MAIL_SERVER
          value: smtp.example.internal
        - name: MAIL_SENDER
          value: noreply@example.com
        - name: MAIL_USER
          valueFrom:
            secretKeyRef:
              key: username
              name: mailer-smtp
        - name: MAIL_PASSWORD
          valueFrom:
            secretKeyRef:
              key: password
              name: mailer-smtp
        image: ghcr.io/example/mailer:1.2.0
        name: mailer-worker
        resources:
          limits:
            memory: 128Mi
          requests:
            cpu: 100m
            memory: 128Mi
      serviceAccountName: mailer-worker
---
apiVersion: v1
automountServiceAccountToken: false
kind: ServiceAccount
metadata:
  labels:
    app.kubernetes.io/component: worker
    app.kubernetes.io/instance: mailer
    app.kubernetes.io/managed-by: kurel
    app.kubernetes.io/name: mailer.example.org
    app.kubernetes.io/version: 1.0.0
    launcher.gokure.dev/application: mailer
    launcher.gokure.dev/component: mailer-worker
    launcher.gokure.dev/part: mailer-worker
  name: mailer-worker
  namespace: mailer
---
apiVersion: external-secrets.io/v1
kind: ExternalSecret
metadata:
  labels:
    app.kubernetes.io/instance: mailer
    app.kubernetes.io/managed-by: kurel
    app.kubernetes.io/name: mailer.example.org
    app.kubernetes.io/version: 1.0.0
    launcher.gokure.dev/application: mailer
  name: mailer-smtp
  namespace: mailer
spec:
  data:
  - remoteRef:
      key: mailer/smtp
      property: password
    secretKey: password
  - remoteRef:
      key: mailer/smtp
      property: username
    secretKey: username
  refreshInterval: 1h0m0s
  secretStoreRef:
    kind: ClusterSecretStore
    name: vault
  target:
    name: mailer-smtp
```

</details>

## The package

- `inputs`: the image, the number of copies, and two settings: the mail server and the sender.
- `components`: one `worker`. The settings reach it as environment variables.
- `traits`: `secret` says which Secret the worker reads and under which names. The package holds no
  value of it.
- `examples`: the builds that `kurel validate` runs.

<details><summary>package.yaml</summary>

```yaml {file="examples/mailer/package.yaml"}
# A worker that sends queued mail. It serves nothing, so it has no Service.
# Builds on every profile in examples/cluster-profiles/.
apiVersion: launcher.gokure.dev/v1alpha1
kind: Package
metadata:
  name: mailer.example.org
  version: v1.0.0
  description: A worker that sends queued mail.
spec:
  inputs:
    image:
      type: image
      default:
        registry: ghcr.io
        repository: example/mailer
        tag: 1.2.0
    replicas:
      type: integer
      default: 1
    mailServer:
      type: string
      default: smtp.example.internal
      description: Host name of the mail server
    sender:
      type: string
      default: noreply@example.com
      description: Address the mail comes from

  components:
    - id: worker
      type: worker@v1
      properties:
        image: "${ inputs.image.ref }"
        replicas: "${ inputs.replicas }"
        env:
          - name: MAIL_SERVER
            value: "${ inputs.mailServer }"
          - name: MAIL_SENDER
            value: "${ inputs.sender }"
      traits:
        - type: secret@v1
          properties:
            name: smtp
            description: Login for the mail server
            keys:
              - key: username
                env: MAIL_USER
              - key: password
                env: MAIL_PASSWORD

  examples:
    store:
      profile: examples/cluster-profile.yaml
```

</details>

## A cluster with no secret store

There you make the Secret yourself, and `kurel` tells you which:

```bash
kurel build examples/mailer --profile examples/cluster-profiles/minimal.yaml -n mailer
```

```text {shows="messages"}
Create these Secrets in namespace mailer before you apply (no secret store in the platform file):
  mailer-smtp with password and username   (Login for the mail server)
A change to these Secrets does not restart the workload named; restart it yourself
  mailer-smtp  read by Deployment mailer-worker
```

Put each value in a file of its own, with no newline at the end, and make the Secret in the namespace of
the application. Where that namespace does not exist yet, make it first:

```bash {run="never"}
kubectl create namespace mailer
kubectl create secret generic mailer-smtp --from-file=username --from-file=password -n mailer
```

## Cluster profiles

It builds on every shared profile: a worker needs no route. The profile decides only where the Secret
comes from. For your own cluster,
[write a platform file](/site/content/getting-started/write-a-platform-file.md).

## Try a change

**More copies.**

```bash
kurel build examples/mailer --profile examples/cluster-profiles/getting-started.yaml -n mailer \
  --set replicas=3
```

```yaml {shows="part"}
  replicas: 3
```

**Another mail server.**

```bash
kurel build examples/mailer --profile examples/cluster-profiles/getting-started.yaml -n mailer \
  --set mailServer=mail.example.com
```

```yaml {shows="part"}
          value: mail.example.com
```
