# Examples

Each example is a kurel package. A package says what an application needs. A cluster profile says what
a cluster offers. `kurel build` puts the two together and writes the Kubernetes manifests.

## Which package builds on which cluster profile

| Package | What it shows | minimal | getting-started | nginx-certmanager-vault | gateway-certmanager-aws | dev | prod |
|---|---|---|---|---|---|---|---|
| [`hello-web`](/examples/hello-web/README.md) | a small web service with a configuration file and one route | [with values](/examples/hello-web/README.md#cluster-profiles) | [with values](/examples/hello-web/README.md#cluster-profiles) | [with values](/examples/hello-web/README.md#cluster-profiles) | yes | yes | yes |
| [`notes`](/examples/notes/README.md) | a web service with PostgreSQL, a volume, secrets and monitoring | [no](/examples/notes/README.md#cluster-profiles) | [no](/examples/notes/README.md#cluster-profiles) | [no](/examples/notes/README.md#cluster-profiles) | [no](/examples/notes/README.md#cluster-profiles) | yes | yes |
| [`portal`](/examples/portal/README.md) | a web application over HTTPS, with the cluster's certificate or your own | yes | yes | yes | yes | [with values](/examples/portal/README.md#cluster-profiles) | yes |
| [`mailer`](/examples/mailer/README.md) | a worker with no Service, a setting and a Secret | yes | yes | yes | yes | yes | yes |
| [`report`](/examples/report/README.md) | a job that runs on a schedule | yes | yes | yes | yes | yes | yes |
| [`ledger`](/examples/ledger/README.md) | a PostgreSQL database with backups to object storage, and its restore | [no](/examples/ledger/README.md#cluster-profiles) | [no](/examples/ledger/README.md#cluster-profiles) | [no](/examples/ledger/README.md#cluster-profiles) | [no](/examples/ledger/README.md#cluster-profiles) | yes | yes |
| [`search`](/examples/search/README.md) | a stateful application: several nodes, each with its own volume | yes | yes | yes | yes | yes | yes |
| [`shop`](/examples/shop/README.md) | a web front, an API, a worker and their database in one package | [no](/examples/shop/README.md#cluster-profiles) | [no](/examples/shop/README.md#cluster-profiles) | [no](/examples/shop/README.md#cluster-profiles) | [no](/examples/shop/README.md#cluster-profiles) | yes | yes |
| [`custom-trait`](/examples/custom-trait/README.md) | a trait type written in YAML | yes | yes | yes | yes | yes | yes |
| [`redis-trait`](/examples/redis-trait/README.md) | a trait that adds a Redis container to a web service | yes | yes | yes | yes | yes | yes |
| [`custom-model`](/examples/custom-model/README.md) | a component type written in YAML | yes | yes | yes | yes | yes | yes |
| [`custom-component`](/examples/custom-component/README.md) | a component type for your own custom resource | [no](/examples/custom-component/README.md#cluster-profiles) | [no](/examples/custom-component/README.md#cluster-profiles) | [no](/examples/custom-component/README.md#cluster-profiles) | [no](/examples/custom-component/README.md#cluster-profiles) | [no](/examples/custom-component/README.md#cluster-profiles) | [no](/examples/custom-component/README.md#cluster-profiles) |

`yes`: it builds with its default values. `with values`: the default values do not build, and the
values file named on the package's page does. `no`: neither the default values nor, where the package
has them, its production values build; the page says why. A `yes` says nothing about production values.

New here? Read [`hello-web`](/examples/hello-web/README.md) first, then
[`notes`](/examples/notes/README.md).

## Build one

You need the repository and the `kurel` command. Get `kurel` from a
[release](https://github.com/go-kure/launcher/releases), or run `mise run build` and use `bin/kurel`.
A release does not hold the examples.

```bash
git clone https://github.com/go-kure/launcher
cd launcher
kurel build examples/hello-web --profile examples/cluster-profiles/dev.yaml -n hello
```

`kurel describe` tells you what a package asks for:

```bash
kurel describe examples/notes
```

`kurel validate` builds every example that a package keeps:

```bash
kurel validate examples/notes
```

## What is in a package

| Path | What it holds |
|---|---|
| `package.yaml` | The package. Its head comment names the profiles it builds on. |
| `examples/` | The values files and profiles that `kurel validate` builds. |
| `models/`, `definitions/` | The package's own types, where it has them. |

`hello-web` and `notes` each keep two examples: `laptop`, for a [kind](https://kind.sigs.k8s.io/)
cluster, and `production`, on a copy of the `prod` profile. They follow the
[Kurel Design](/docs/kurel/design.md).

## Cluster profiles

A profile lists the cluster's *classes*: things it offers under a name, such as a kind of storage or a
route from outside. A class *serves* a word such as `public` or `internal`, and a package asks by that
word. The guides call this file a platform file. These profiles are made up, to show different clusters.

| Profile | Route from outside | Certificates | Secrets | Storage and database |
|---|---|---|---|---|
| [`minimal`](https://github.com/go-kure/launcher/blob/main/examples/cluster-profiles/minimal.yaml) | public (Traefik) | none | none | none |
| [`getting-started`](https://github.com/go-kure/launcher/blob/main/examples/cluster-profiles/getting-started.yaml) | public (Traefik) | public (Let's Encrypt) | Vault | none |
| [`nginx-certmanager-vault`](https://github.com/go-kure/launcher/blob/main/examples/cluster-profiles/nginx-certmanager-vault.yaml) | public (NGINX) | public (Let's Encrypt) | Vault | none |
| [`gateway-certmanager-aws`](https://github.com/go-kure/launcher/blob/main/examples/cluster-profiles/gateway-certmanager-aws.yaml) | public (Gateway), internal (NGINX) | on the Gateway, private CA for internal | AWS Secrets Manager | none |
| [`dev`](https://github.com/go-kure/launcher/blob/main/examples/cluster-profiles/dev.yaml) | internal (NGINX) | private CA | none | one storage class, PostgreSQL with backups |
| [`prod`](https://github.com/go-kure/launcher/blob/main/examples/cluster-profiles/prod.yaml) | public and internal (Gateway) | on the Gateway | Vault | three storage classes, PostgreSQL with backups, metrics |

For your own cluster, [write a platform file](/site/content/getting-started/write-a-platform-file.md).

## Application documents

The Go library reads OAM `Application` documents, which `kurel build` refuses. Its examples of them
are in
[`pkg/kurel/testdata/applications`](https://github.com/go-kure/launcher/tree/main/pkg/kurel/testdata/applications).

## Change an example

A test holds every file and output on these pages to the real one. After a change, renew them with
`go test ./pkg/cmd/kurel -run TestExamplePages -update-examples`. The short excerpts under "Try a
change" are not renewed: the test names a stale one, and you edit it.
