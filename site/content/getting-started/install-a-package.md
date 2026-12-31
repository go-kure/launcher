---
title: "Install a package"
weight: 6
---

You have a package that somebody else wrote, and a cluster to run it on. This page goes from the
package to manifests you can apply, and on to a later change.

Building a package is a **published prerelease** (see the [status words](../../#status-words)).

**This page shows the steps. It does not give you a running application.** It uses the example
package [`notes`](/examples/notes/README.md), and the application image that `notes` names cannot be
pulled, so its pod will not start. For a real install, use your own package.

## Before you start

- A **package** is one application, written once and built for each cluster.
- A **platform file** says what one cluster offers: which ingress class, storage and secret store it
  has. [Write a platform file](write-a-platform-file/) shows how.
- A **values file** holds your own settings for one install.

[Terms](../concepts/terms/) lists the other words. You need `kurel` ([install](install/) it) and
`kubectl`. The example package is not part of a release: the commands below run from the `examples`
folder of a checkout of launcher, and were tried with kurel v0.2.0-beta.32. Your own files go in a
folder outside that checkout:

```bash
git clone https://github.com/go-kure/launcher
cd launcher/examples
kurel version
mkdir ../../notes-install
```

The page builds for `cluster-profiles/dev.yaml`, the platform file of a small example cluster. For
your cluster, use the platform file of your cluster.

## 1. See what the package can do

```bash
kurel describe ./notes
```

It lists the settings you can change, their defaults, and the Secrets the application reads. Part of
the output:

```text
Inputs
  attachments       object
    size            string   default 10Gi
  database          feature  on by default
...
  Exactly one of: database, externalDatabase
```

A **feature** is a part that you switch on or off. Here you choose a database that the package runs,
or an external one. [What describe prints](../api-reference/kurel-cli/#kurel-describe) explains
each section.

## 2. See which images it uses

```bash
kurel images ./notes --profile cluster-profiles/dev.yaml
```

```text
ghcr.io/cloudnative-pg/postgresql:17
ghcr.io/example/notes:3.2.0
```

Make sure your cluster can pull them. An image that a package writes itself, outside its settings,
is not listed.

## 3. Ask if it can go to your cluster

```bash
kurel validate ./notes --profile cluster-profiles/dev.yaml
```

```text
build: ok, 6 objects
...
```

`kurel` answers from the platform file only; it does not look at a cluster. Without `--profile`,
`validate` builds the examples that the package keeps, which is a check for its author.

## 4. Write a values file

`notes` builds with no values at all, so here a values file is optional. Save this as
`../../notes-install/my-values.yaml`:

```yaml {check="snippet"}
memory: 512Mi
```

You can also set one value on the command line with `--set`. See
[how values are applied](../api-reference/kurel-cli/#kurel-build).

## 5. See what this install makes

```bash
kurel describe ./notes --profile cluster-profiles/dev.yaml \
  --values ../../notes-install/my-values.yaml -n notes-dev
```

`-n` names the Kubernetes namespace. Part of the output:

```text
Create these Secrets in namespace notes-dev before you apply (no secret store in the platform file):
  notes-app with sessionKey   (Session signing key)   read by notes-app
  notes-db with password and username   (Login for the database; with the bundled PostgreSQL the username must be app)   read by notes-app
...
API kinds
  apps/v1/Deployment
  networking.k8s.io/v1/Ingress
  postgresql.cnpg.io/v1/Cluster
  v1/PersistentVolumeClaim
  v1/Service
  v1/ServiceAccount
```

Read the warnings too. They say what `kurel` had to choose for you, or could not do.

## 6. Build

```bash
kurel build ./notes --profile cluster-profiles/dev.yaml \
  --values ../../notes-install/my-values.yaml -n notes-dev \
  -f ../../notes-install/notes.yaml
```

The manifests go to the file. What you have to do, such as the Secrets to create, is written to the
terminal. A build that fails leaves the file as it was.

## 7. Create the namespace and the Secrets

`notes` holds no password. With no secret store in the platform file, you create the two Secrets.
Do not type a password on a command line, where the shell keeps it in its history. Make your folder
readable by you only:

```bash
chmod 700 ../../notes-install
```

Then write two files with a text editor, each value without quotes.

`../../notes-install/db.env`, with `username` set to `app` for the database that the package runs:

```text
username=app
password=your-long-random-password
```

`../../notes-install/app.env`:

```text
sessionKey=your-long-random-key
```

```bash
kubectl create namespace notes-dev
kubectl create secret generic notes-db -n notes-dev \
  --type=kubernetes.io/basic-auth --from-env-file=../../notes-install/db.env
kubectl create secret generic notes-app -n notes-dev \
  --from-env-file=../../notes-install/app.env
rm ../../notes-install/db.env ../../notes-install/app.env
```

The keys are what counts. The type of `notes-db` is the one that CloudNativePG, the database
operator, gives the database Secrets it makes itself. Never commit the two files.

## 8. Check that the cluster knows every kind

Each line under `API kinds` in step 5 must be a kind your cluster serves. Some come with plain
Kubernetes. The others need an **operator**, a program in the cluster that acts on them: `notes`
needs the one that serves `postgresql.cnpg.io/v1`.

```bash
kubectl api-resources --api-group=postgresql.cnpg.io
```

An empty list means the operator is missing. `kurel` installs no operator. This check does not show
that the operator runs, or that the classes named in the platform file exist on the cluster.

## 9. Apply

Apply by hand:

```bash
kubectl apply -f ../../notes-install/notes.yaml
```

Or commit `notes.yaml` to a folder of a Git repository that a GitOps tool applies. A **GitOps tool**
is a program in the cluster that keeps the cluster equal to what is in Git. Look for secrets in the
file before you commit it: some packages write them into the manifests, `notes` does not. The
namespace and the Secrets of step 7 must exist in both cases.

## 10. Change something later

Build again with the new value, then apply the file again:

```bash
kurel build ./notes --profile cluster-profiles/dev.yaml \
  --values ../../notes-install/my-values.yaml --set image.tag=3.3.0 -n notes-dev \
  -f ../../notes-install/notes.yaml
```

A `--set` that you leave out is gone at the next build. Write a lasting change in the values file.

A change to these two Secrets does not restart the application. After you change one, restart it:

```bash
kubectl rollout restart deployment notes-app -n notes-dev
```

The database takes a new password when the operator next checks the `Cluster`, not at once.

### What a change removes

**`kurel` deletes nothing.** An object that the new output no longer holds stays on the cluster.

For example, to move `notes` to an external database, write this in the values file. All three
database settings are needed:

```yaml {check="snippet"}
memory: 512Mi
database:
  enabled: false
externalDatabase:
  enabled: true
  host: db.example.org
```

Then build with the command of step 6. The new output holds no `Cluster`, the object of the
database. The `Cluster` `notes-db` stays on the cluster with its data until you delete it. No step here copies data to the other server. The
`notes-db` Secret must then hold the login of that server, and the old `Cluster` still reads that
Secret, so copy the data you need before you change it.

**A GitOps tool that deletes what left the folder, often called pruning, deletes the `Cluster`.**
Deleting a `Cluster` deletes its volumes too, and the data is lost unless the storage class keeps
released volumes.

## A production cluster

`cluster-profiles/prod.yaml` has a secret store, and `notes/examples/production.yaml` holds the settings
for that cluster: two copies of the application on a public address, and three database instances
with more storage.

```bash
kurel describe ./notes --profile cluster-profiles/prod.yaml \
  --values notes/examples/production.yaml -n notes-prod
```

```text
...
Put these values in store "vault" before you apply:
  put sessionKey at apps/notes-prod/notes/app in store vault   (Session signing key)   read by notes-app
  put password and username at apps/notes-prod/notes/db in store vault   (Login for the database; with the bundled PostgreSQL the username must be app)   read by notes-app
...
```

```bash
kurel build ./notes --profile cluster-profiles/prod.yaml \
  --values notes/examples/production.yaml -n notes-prod \
  -f ../../notes-install/notes-prod.yaml
```

Put the values in the store with the store's own tool. The output holds an `ExternalSecret` for each
Secret, so you create none by hand. Check the kinds as in step 8 and create the namespace
`notes-prod`. Then apply the production file:

```bash
kubectl apply -f ../../notes-install/notes-prod.yaml
```

## Other commands

- `kurel init` starts a new package: see [Write a package](write-a-package/).
- `kurel completion bash` prints a shell completion script; `zsh`, `fish` and `powershell` work too.

The [kurel CLI reference](../api-reference/kurel-cli/) describes each command that works on a
package: its flags, and what goes to the terminal and what to the file.
