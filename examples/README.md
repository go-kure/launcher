# Examples

This directory contains two kinds of example, each with the ClusterProfiles needed to build it: OAM
`Application` documents, which the Go library renders, and kurel packages, which `kurel build` builds.
All commands assume the working directory is the **repo root** and the binary is at `bin/kurel` (built
with `mise run build`).

## Quick start

```bash
mise run build
bin/kurel build examples/hello-web/kurel \
  --profile examples/cluster-profiles/dev.yaml
```

Most of these examples are schema-validated in CI (`make validate-manifests`), which renders or builds
each one and checks the generated manifests against [fluxcd/flux-schema](https://github.com/fluxcd/flux-schema)'s
`default` (embedded) and `ecosystem` (schemas.fluxoperator.dev) catalogs.

## Application examples

These are library input: `kurel build` takes a package and refuses them. `make validate-manifests`
renders them through the library (`internal/tools/renderapp`).

| # | File | Components | Traits | Profile |
|---|------|-----------|--------|---------|
| 01 | [01-webservice-minimal.yaml](01-webservice-minimal.yaml) | webservice | — | minimal |
| 02 | [02-webservice-with-expose.yaml](02-webservice-with-expose.yaml) | webservice | expose | minimal |
| 03 | [03-webservice-with-tls.yaml](03-webservice-with-tls.yaml) | webservice | expose, certificate | nginx-certmanager-vault |
| 04 | [04-webservice-full.yaml](04-webservice-full.yaml) | webservice | expose, certificate, external-secret, scaler | nginx-certmanager-vault |
| 05 | [05-worker-minimal.yaml](05-worker-minimal.yaml) | worker | — | minimal |
| 06 | [06-worker-with-traits.yaml](06-worker-with-traits.yaml) | worker | external-secret, configmap | nginx-certmanager-vault |
| 07 | [07-cronjob-minimal.yaml](07-cronjob-minimal.yaml) | cronjob | — | minimal |
| 08 | [08-cronjob-full.yaml](08-cronjob-full.yaml) | cronjob | external-secret | nginx-certmanager-vault |
| 09 | [09-postgresql-minimal.yaml](09-postgresql-minimal.yaml) | postgresql | — | minimal |
| 10 | [10-postgresql-ha.yaml](10-postgresql-ha.yaml) | postgresql | — | minimal |
| 11 | [11-helm.yaml](11-helm.yaml) | helm | — | minimal |
| 12 | [12-daemonset.yaml](12-daemonset.yaml) | daemonset | — | minimal |
| 13 | [13-statefulset.yaml](13-statefulset.yaml) | statefulset, service (headless) | — | minimal |
| 14 | [14-full-stack.yaml](14-full-stack.yaml) | webservice×3, worker, cronjob, postgresql, helm, daemonset, statefulset, service | expose (classes `public` and `internal`), certificate, external-secret, configmap, scaler | gateway-certmanager-aws |
| 15 | [15-passthrough-minimal.yaml](15-passthrough-minimal.yaml) | passthrough (SparkApplication CRD + cluster-scoped ClusterRole) | — | minimal |
| 16 | [16-expose-paths.yaml](16-expose-paths.yaml) | webservice×2 | expose (`path`, `stripPath`, `redirectTo`) | nginx-certmanager-vault or gateway-certmanager-aws |

**Profile compatibility notes:**
- Examples 03–04, 06, 08 and 14 also work with `gateway-certmanager-aws.yaml`
- Examples 01, 05, 07, 09–11, 13, 15 work with any profile
- Example 16 builds with `nginx-certmanager-vault.yaml` and `gateway-certmanager-aws.yaml`, not with `minimal.yaml`,
  whose class names no controller that can redirect
- Example 12 does not build with any profile, by design: it mounts a `hostPath` volume, and
  none is supplied, so the default-deny `NoopPolicy` rejects it
  (`volume "host-proc": hostPath volumes are not allowed by environment policy`). It stays in
  the corpus as the node-agent shape; `make validate-manifests` excludes it for this reason

## Cluster profiles

| File | Profile name | Capabilities and classes | Use for |
|------|-------------|-------------|---------|
| [minimal.yaml](cluster-profiles/minimal.yaml) | `staging-minimal` | a `public` IngressClass class (Traefik) | dev/staging with no TLS or secrets |
| [nginx-certmanager-vault.yaml](cluster-profiles/nginx-certmanager-vault.yaml) | `prod-nginx` | a `public` IngressClass class (NGINX), a `public` ClusterIssuer class (Let's Encrypt), a default ClusterSecretStore class (Vault) | production with NGINX and Vault |
| [gateway-certmanager-aws.yaml](cluster-profiles/gateway-certmanager-aws.yaml) | `prod-gateway` | a `public` Gateway class, an `internal` IngressClass class (NGINX), an `internal` ClusterIssuer class (internal CA), a default ClusterSecretStore class (AWS Secrets Manager) | production with Gateway API and AWS |
| [dev.yaml](cluster-profiles/dev.yaml) | `dev-1` | a default StorageClass, an `internal` IngressClass class (ingress-nginx), an `internal` ClusterIssuer class, NetworkPolicies not enforced | the reference packages on a development cluster |
| [prod.yaml](cluster-profiles/prod.yaml) | `prod-eu-1` | three StorageClasses, a `public` and an `internal` Gateway class, a default ClusterSecretStore class, a metrics collector | the reference packages on a production cluster |

## Reference packages

Directories: [`hello-web/`](hello-web/) and [`notes/`](notes/)

```bash
bin/kurel build examples/notes/kurel \
  --profile examples/cluster-profiles/prod.yaml \
  --values examples/notes/values/prod.yaml -n notes-prod
```

These two follow the [Kurel Design](../docs/kurel/design.md). `kurel build` and `kurel validate` read
this format, through the library's `kurel.Build`. The build reports are the expected output, written
by hand; a test checks that they carry the refusals `Build` gives.

| Path | What it holds |
|---|---|
| [`hello-web/`](hello-web/) | A small web application with its configuration and one route. |
| [`notes/`](notes/) | A web application with PostgreSQL, a persistent volume, secrets and monitoring. |
| [`cluster-profiles/dev.yaml`](cluster-profiles/dev.yaml), [`prod.yaml`](cluster-profiles/prod.yaml) | Two Cluster Profiles both packages build against: a development and a production cluster. |

Each package directory holds:

| Path | What it holds |
|---|---|
| `kurel/` | The package: `package.yaml`, and under `examples/` the values and profile that `kurel validate` builds. |
| `values/` | What a user writes to install the package on each of the two clusters. |
| `build-report.txt` | What `kurel describe` prints for the package and for an install on each cluster, run by a test, and the refusals. |

## S3 access example

Directory: [`s3-access/`](s3-access/)

```bash
make build-renderapp
bin/renderapp examples/s3-access/app.yaml examples/cluster-profiles/minimal.yaml
```

| File | Purpose |
|------|---------|
| [`app.yaml`](s3-access/app.yaml) | Application whose one component has the type of the model that ships in the binary, `s3-access.launcher.gokure.dev@v1`: a ConfigMap of the settings of an S3 bucket and an ExternalSecret that gives the credentials the keys VolSync's restic repository reads |

The model needs no model document of the application's own. Its inputs, the three credentials routes and the keys each
`format` writes are in the [shipped definitions and models](../pkg/oam/shipped/README.md#the-s3-access-model).

## Shipped workload model example

Directory: [`workload-model/`](workload-model/)

```bash
make build-renderapp
bin/renderapp examples/workload-model/app.yaml examples/cluster-profiles/minimal.yaml
```

| File | Purpose |
|------|---------|
| [`app.yaml`](workload-model/app.yaml) | Three components of the model that ships in the binary, `workload@v1`: a service with every optional part, a worker and a job |

The model is part of the binary. Its inputs and components
are in [Shipped definitions and models](../pkg/oam/shipped/README.md#the-workload-model).

## Custom component model example

Directory: [`custom-model/`](custom-model/)

```bash
bin/kurel build examples/custom-model \
  --profile examples/custom-model/examples/cluster-profile.yaml
```

| File | Purpose |
|------|---------|
| [`package.yaml`](custom-model/package.yaml) | Package whose one component has a model's type, `queue-consumers.example.org@v1` |
| [`models/queue-consumer.yaml`](custom-model/models/queue-consumer.yaml) | A component model: a ConfigMap and a worker that reads the queue name from it |
| [`models/consumers.yaml`](custom-model/models/consumers.yaml) | A model that names the other one, once for each queue; its file name sorts first, and it still registers second |
| [`examples/cluster-profile.yaml`](custom-model/examples/cluster-profile.yaml) | ClusterProfile with one IngressClass |

A component model adds a component type without Go code. A package build registers the package's
`Model` documents, each after the models it names, whatever the files are called.
[Component Models](../pkg/oam/model/README.md) describes the format and the limits a model is evaluated
under.

## Custom trait example

Directory: [`custom-trait/`](custom-trait/)

```bash
bin/kurel build examples/custom-trait \
  --profile examples/custom-trait/examples/cluster-profile.yaml
```

| File | Purpose |
|------|---------|
| [`package.yaml`](custom-trait/package.yaml) | Package whose `webservice` carries a trait by its full identity, `stamp.example.org@v1` |
| [`models/stamp.yaml`](custom-trait/models/stamp.yaml) | A `kind: Trait` document: a ConfigMap next to the carrier, and a `metadata` trait that stamps a label on the carrier's objects |
| [`examples/cluster-profile.yaml`](custom-trait/examples/cluster-profile.yaml) | ClusterProfile with one IngressClass |

A trait document adds a trait type without Go code. A package writes the trait by its full identity:
a short name is refused. [Trait documents](../site/content/api-reference/oam/trait-documents.md)
describes the format.

## Redis trait example

Directory: [`redis-trait/`](redis-trait/)

```bash
bin/kurel build examples/redis-trait \
  --profile examples/redis-trait/examples/cluster-profile.yaml
```

| File | Purpose |
|------|---------|
| [`package.yaml`](redis-trait/package.yaml) | Package whose `webservice` carries a trait by its full identity, `redis.example.org@v1` |
| [`models/redis.yaml`](redis-trait/models/redis.yaml) | A `kind: Trait` document that asks for a built-in `sidecar` trait on its carrier: the Deployment gains a `redis` container |
| [`examples/cluster-profile.yaml`](redis-trait/examples/cluster-profile.yaml) | ClusterProfile with one IngressClass |

A trait document cannot write into a pod, but it can ask for a built-in trait that does. The
five built-in traits that change a workload are in
[Workload traits](../site/content/api-reference/oam/workload-traits.md). The trait ships nothing in the
binary: it is a file in the package, as `custom-trait` is.

## Custom component example

Directory: [`custom-component/`](custom-component/)

```bash
bin/kurel build examples/custom-component \
  --profile examples/custom-component/examples/cluster-profile.yaml
```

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
