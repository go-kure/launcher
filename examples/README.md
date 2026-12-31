# Examples

Every directory here except `cluster-profiles/` is a kurel package. A package says what an application
needs. A cluster profile says what a cluster offers. `kurel build` puts the two together and writes the
Kubernetes manifests.

A profile lists the cluster's *classes*: the things the cluster offers under a name, such as a storage
class or an ingress class. A class *serves* a word such as `public` or `internal`, and a package asks
for a class by that word.

## Which package builds on which cluster profile

The profiles are the files in [`cluster-profiles/`](cluster-profiles/).

| Package | What it shows | Builds on | Builds on, when you add | Does not build on |
|---|---|---|---|---|
| [`custom-component`](custom-component/) | a component type for your own custom resource | none of these: use its own profile | nothing | `dev`, `gateway-certmanager-aws`, `getting-started`, `minimal`, `nginx-certmanager-vault`, `prod`: none offers the `BatchJob` API |
| [`custom-model`](custom-model/) | a component type written in YAML | `dev`, `gateway-certmanager-aws`, `getting-started`, `minimal`, `nginx-certmanager-vault`, `prod` | nothing | none |
| [`custom-trait`](custom-trait/) | a trait type written in YAML | `dev`, `gateway-certmanager-aws`, `getting-started`, `minimal`, `nginx-certmanager-vault`, `prod` | nothing | none |
| [`hello-web`](hello-web/) | a small web service with a configuration file and one route | `dev`, `gateway-certmanager-aws`, `prod` | `--values examples/hello-web/examples/production.yaml` on `getting-started`, `minimal`, `nginx-certmanager-vault` | none |
| [`notes`](notes/) | a web service with PostgreSQL, a volume, secrets and monitoring | `dev`, `prod` | nothing | `getting-started`, `minimal`, `nginx-certmanager-vault`: no class serves `internal`, and no storage class serves `shared`. `gateway-certmanager-aws`: no PostgreSQL operator and no storage class |
| [`redis-trait`](redis-trait/) | a trait that adds a Redis container to a web service | `dev`, `gateway-certmanager-aws`, `getting-started`, `minimal`, `nginx-certmanager-vault`, `prod` | nothing | none |

## Build one

You need a checkout of launcher and the `kurel` command: take one from a
[release](https://github.com/go-kure/launcher/releases), or run `mise run build` and use `bin/kurel`.
These examples were tried with v0.2.0-beta.31. Run the commands from the top of the checkout.

```bash
kurel build examples/custom-component --profile examples/custom-component/examples/cluster-profile.yaml

kurel build examples/custom-model --profile examples/cluster-profiles/minimal.yaml

kurel build examples/custom-trait --profile examples/cluster-profiles/minimal.yaml

kurel build examples/hello-web --profile examples/cluster-profiles/dev.yaml

kurel build examples/notes --profile examples/cluster-profiles/prod.yaml \
  --values examples/notes/examples/production.yaml -n notes-prod

kurel build examples/redis-trait --profile examples/cluster-profiles/minimal.yaml
```

`kurel describe` tells you what a package asks for, and with a profile what the build would do:

```bash
kurel describe examples/notes

kurel describe examples/notes --profile examples/cluster-profiles/prod.yaml \
  --values examples/notes/examples/production.yaml -n notes-prod
```

`kurel validate examples/notes` builds every example that the package keeps.

## What is in a package

| Path | What it holds |
|---|---|
| `package.yaml` | The package. Its head comment names the profiles it builds on. |
| `examples/` | The values files and profiles that `kurel validate` builds. |
| `models/`, `definitions/` | The package's own types, where it has them. |

`hello-web` and `notes` each keep two examples: `laptop`, for a [kind](https://kind.sigs.k8s.io/)
cluster, and `production`, on a copy of [`cluster-profiles/prod.yaml`](cluster-profiles/prod.yaml). They
follow the [Kurel Design](../docs/kurel/design.md).

### custom-model

| File | Purpose |
|------|---------|
| [`package.yaml`](custom-model/package.yaml) | Package whose one component has a model's type, `queue-consumers.example.org@v1` |
| [`models/queue-consumer.yaml`](custom-model/models/queue-consumer.yaml) | A component model: a ConfigMap and a worker that reads the queue name from it |
| [`models/consumers.yaml`](custom-model/models/consumers.yaml) | A model that names the other one, once for each queue; its file name sorts first, and it still registers second |

A component model adds a component type without Go code. A package build registers the package's
`Model` documents, each after the models it names, whatever the files are called.
[Component Models](../pkg/oam/model/README.md) describes the format and the limits a model is evaluated
under.

### custom-trait

| File | Purpose |
|------|---------|
| [`package.yaml`](custom-trait/package.yaml) | Package whose `webservice` carries a trait by its full identity, `stamp.example.org@v1` |
| [`models/stamp.yaml`](custom-trait/models/stamp.yaml) | A `kind: Trait` document: a ConfigMap next to the carrier, and a `metadata` trait that stamps a label on the carrier's objects |

A trait document adds a trait type without Go code. A package writes the trait by its full identity:
a short name is refused. [Trait documents](../site/content/api-reference/oam/trait-documents.md)
describes the format.

### redis-trait

| File | Purpose |
|------|---------|
| [`package.yaml`](redis-trait/package.yaml) | Package whose `webservice` carries a trait by its full identity, `redis.example.org@v1` |
| [`models/redis.yaml`](redis-trait/models/redis.yaml) | A `kind: Trait` document that asks for a built-in `sidecar` trait on its carrier: the Deployment gains a `redis` container |

A trait document cannot write into a pod, but it can ask for a built-in trait that does. The
five built-in traits that change a workload are in
[Workload traits](../site/content/api-reference/oam/workload-traits.md). The trait ships nothing in the
binary: it is a file in the package, as `custom-trait` is.

### custom-component

| File | Purpose |
|------|---------|
| [`package.yaml`](custom-component/package.yaml) | Package with one component of the type `batchjob.example.gokure.dev@v1alpha1`; its properties are the `BatchJob` spec |
| [`definitions/batchjob.yaml`](custom-component/definitions/batchjob.yaml) | ComponentDefinition: the type, the kind it emits, the CRD file and its SHA-256 |
| [`definitions/crds/batchjob.yaml`](custom-component/definitions/crds/batchjob.yaml) | The pinned CRD, a small one written for this example |
| [`examples/cluster-profile.yaml`](custom-component/examples/cluster-profile.yaml) | ClusterProfile that lists the `BatchJob` API, which a package build asks for |

A component type for a custom resource is declared by a `ComponentDefinition` and checked against a
CRD pinned by digest. The check is structural: CRD CEL rules are not evaluated and API-server defaults
are not applied to the emitted object; the environment policy alone reads the object with the CRD's
defaults. See [Component definitions](../pkg/oam/definition/README.md).

## Cluster profiles

| File | Profile name | What it offers |
|------|-------------|----------------|
| [minimal.yaml](cluster-profiles/minimal.yaml) | `staging-minimal` | a `public` IngressClass class (Traefik) |
| [getting-started.yaml](cluster-profiles/getting-started.yaml) | `my-cluster` | a `public` IngressClass class (Traefik), a `public` ClusterIssuer class, a default ClusterSecretStore class (Vault) |
| [nginx-certmanager-vault.yaml](cluster-profiles/nginx-certmanager-vault.yaml) | `prod-nginx` | a `public` IngressClass class (NGINX), a `public` ClusterIssuer class (Let's Encrypt), a default ClusterSecretStore class (Vault) |
| [gateway-certmanager-aws.yaml](cluster-profiles/gateway-certmanager-aws.yaml) | `prod-gateway` | a `public` Gateway class, an `internal` IngressClass class (NGINX), an `internal` ClusterIssuer class (internal CA), a default ClusterSecretStore class (AWS Secrets Manager) |
| [dev.yaml](cluster-profiles/dev.yaml) | `dev-1` | a default StorageClass, an `internal` IngressClass class (ingress-nginx), an `internal` ClusterIssuer class, NetworkPolicies not enforced |
| [prod.yaml](cluster-profiles/prod.yaml) | `prod-eu-1` | three StorageClasses, a `public` and an `internal` Gateway class, a default ClusterSecretStore class, a metrics collector |

## Application documents

The Go library reads OAM `Application` documents, which `kurel build` refuses. Its examples of them are
test input, in [`pkg/kurel/testdata/applications`](../pkg/kurel/testdata/applications/README.md).
