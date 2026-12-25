# Examples

This directory contains runnable OAM Application YAMLs paired with the ClusterProfiles needed
to build them. All commands assume the working directory is the **repo root** and the binary is
at `bin/kurel` (built with `mise run build`).

## Quick start

```bash
mise run build
bin/kurel build examples/01-webservice-minimal.yaml \
  --profile examples/cluster-profiles/minimal.yaml
```

Most of these examples are schema-validated in CI (`make validate-manifests`), which builds each
one and checks the generated manifests against [fluxcd/flux-schema](https://github.com/fluxcd/flux-schema)'s
`default` (embedded) and `ecosystem` (schemas.fluxoperator.dev) catalogs.
`custom-capability/app.yaml` is excluded from this — see
["Why this example cannot be run with `kurel build`"](#why-this-example-cannot-be-run-with-kurel-build)
below.

## Application examples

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

**Profile compatibility notes:**
- Examples 03–04, 06, 08 and 14 also work with `gateway-certmanager-aws.yaml`
- Examples 01, 05, 07, 09–11, 13, 15 work with any profile
- Example 12 does not build with any profile, by design: it mounts a `hostPath` volume, and
  `kurel build` supplies no `EnvironmentPolicy`, so the default-deny `NoopPolicy` rejects it
  (`volume "host-proc": hostPath volumes are not allowed by environment policy`). It stays in
  the corpus as the node-agent shape; `make validate-manifests` excludes it for this reason

## Cluster profiles

| File | Profile name | Capabilities and classes | Use for |
|------|-------------|-------------|---------|
| [minimal.yaml](cluster-profiles/minimal.yaml) | `staging-minimal` | a `public` IngressClass class (Traefik) | dev/staging with no TLS or secrets |
| [nginx-certmanager-vault.yaml](cluster-profiles/nginx-certmanager-vault.yaml) | `prod-nginx` | a `public` IngressClass class (NGINX), a `public` ClusterIssuer class (Let's Encrypt), a default ClusterSecretStore class (Vault) | production with NGINX and Vault |
| [gateway-certmanager-aws.yaml](cluster-profiles/gateway-certmanager-aws.yaml) | `prod-gateway` | a `public` Gateway class, an `internal` IngressClass class (NGINX), an `internal` ClusterIssuer class (internal CA), a default ClusterSecretStore class (AWS Secrets Manager) | production with Gateway API and AWS |
| [custom-capability.yaml](cluster-profiles/custom-capability.yaml) | `staging-with-redis-sidecar` | a `public` IngressClass class (NGINX), redis-sidecar (custom) | custom-capability library example only |

## Custom component model example

Directory: [`custom-model/`](custom-model/)

```bash
bin/kurel build examples/custom-model --profile examples/cluster-profiles/minimal.yaml
```

| File | Purpose |
|------|---------|
| [`app.yaml`](custom-model/app.yaml) | Application whose one component has a model's type, `queue-consumers.example.org@v1` |
| [`models/queue-consumer.yaml`](custom-model/models/queue-consumer.yaml) | A component model: a ConfigMap and a worker that reads the queue name from it |
| [`models/consumers.yaml`](custom-model/models/consumers.yaml) | A model that names the other one, once for each queue; its file name sorts first, and it still registers second |

A component model adds a component type without Go code. `kurel build` loads every `*.yaml` file
of the package's `models/` directory and each `--model <file>`, and registers a model after the
models it names, whatever the files are called. [Component models](../pkg/cmd/kurel/README.md#component-models)
describes the load order, the refusals and the limits a model is evaluated under.

## Custom trait example

Directory: [`custom-trait/`](custom-trait/)

```bash
bin/kurel build examples/custom-trait --profile examples/cluster-profiles/minimal.yaml
```

| File | Purpose |
|------|---------|
| [`app.yaml`](custom-trait/app.yaml) | Application whose `webservice` carries a trait by its full identity, `stamp.example.org@v1` |
| [`models/stamp.yaml`](custom-trait/models/stamp.yaml) | A `kind: Trait` document: a ConfigMap next to the carrier, and a `metadata` trait that stamps a label on the carrier's objects |

A trait document adds a trait type without Go code. It goes in the same places as a model, and an
application writes the trait by its full identity: a short name is refused.
[Trait documents](../pkg/cmd/kurel/README.md#trait-documents) describes the load order and the limits.

## Redis trait example

Directory: [`redis-trait/`](redis-trait/)

```bash
bin/kurel build examples/redis-trait --profile examples/cluster-profiles/minimal.yaml
```

| File | Purpose |
|------|---------|
| [`app.yaml`](redis-trait/app.yaml) | Application whose `webservice` carries a trait by its full identity, `redis.example.org@v1` |
| [`models/redis.yaml`](redis-trait/models/redis.yaml) | A `kind: Trait` document that asks for a built-in `sidecar` trait on its carrier: the Deployment gains a `redis` container |

A trait document cannot write into a pod, but it can ask for a built-in trait that does. The
five built-in traits that change a workload are in
[Workload traits](../site/content/api-reference/oam/workload-traits.md). The trait ships nothing in the
binary: it is a file in the package, as `custom-trait` is.

## S3 access example

Directory: [`s3-access/`](s3-access/)

```bash
bin/kurel build examples/s3-access --profile examples/cluster-profiles/minimal.yaml
```

| File | Purpose |
|------|---------|
| [`app.yaml`](s3-access/app.yaml) | Application whose one component has the type of the model that ships in the binary, `s3-access.launcher.gokure.dev@v1`: a ConfigMap of the settings of an S3 bucket and an ExternalSecret that gives the credentials the keys VolSync's restic repository reads |

The model needs no `models/` directory. Its inputs, the three credentials routes and the keys each
`format` writes are in the [shipped definitions and models](../pkg/oam/shipped/README.md#the-s3-access-model).

## Shipped workload model example

Directory: [`workload-model/`](workload-model/)

```bash
bin/kurel build examples/workload-model --profile examples/cluster-profiles/minimal.yaml
```

| File | Purpose |
|------|---------|
| [`app.yaml`](workload-model/app.yaml) | Three components of the model that ships in the binary, `workload@v1`: a service with every optional part, a worker and a job |

The package has no `models/` directory: the model is part of the binary. Its inputs and components
are in [Shipped definitions and models](../pkg/oam/shipped/README.md#the-workload-model).

## Custom component example

Directory: [`custom-component/`](custom-component/)

A component type for a custom resource, declared by a `ComponentDefinition` and checked against a
CRD pinned by digest. Unlike the example below, `kurel build` runs it:

```bash
bin/kurel build examples/custom-component --profile examples/custom-component/cluster.yaml
```

| File | Purpose |
|------|---------|
| [`app.yaml`](custom-component/app.yaml) | Application with one `batch-job` component; its properties are the `BatchJob` spec |
| [`definitions/batchjob.yaml`](custom-component/definitions/batchjob.yaml) | ComponentDefinition: the type, the kind it emits, the CRD file and its SHA-256 |
| [`definitions/crds/batchjob.yaml`](custom-component/definitions/crds/batchjob.yaml) | The pinned CRD, a small one written for this example |
| [`cluster.yaml`](custom-component/cluster.yaml) | ClusterProfile with no capability bound |

The check is structural: CRD CEL rules are not evaluated and API-server defaults are not applied
to the emitted object; the environment policy alone reads the object with the CRD's defaults.
See [Component definitions](../pkg/cmd/kurel/README.md#component-definitions). This example is
outside `make validate-manifests`, which builds the numbered examples only.

## Custom capability extension example

Directory: [`custom-capability/`](custom-capability/)

| File | Purpose |
|------|---------|
| [`app.yaml`](custom-capability/app.yaml) | Application using the custom `redis-sidecar` trait alongside `expose` |
| [`definitions/redis-sidecar.yaml`](custom-capability/definitions/redis-sidecar.yaml) | CapabilityDefinition schema: validates `image` (required), `maxMemory`, `port` |
| [`cluster-profiles/custom-capability.yaml`](cluster-profiles/custom-capability.yaml) | ClusterProfile that supplies rendering values for the `redis-sidecar` capability |

### Why this example cannot be run with `kurel build`

Running the following command will fail:

```bash
bin/kurel build examples/custom-capability/app.yaml \
  --profile examples/cluster-profiles/custom-capability.yaml \
  --capability-def examples/custom-capability/definitions/redis-sidecar.yaml
# Error: transforming application: no handler for Trait Kind "redis-sidecar" (on component "api")
```

**Two separate mechanisms are involved:**

1. **CapabilityDefinition** (`definitions/redis-sidecar.yaml`) — declares the *schema* for the
   trait's rendering configuration: required fields, types, and default values. This runs at
   profile evaluation time to validate and fill defaults on the rendering values coming from the
   ClusterProfile. It is pure data — no code.

2. **TraitHandler** — a Go struct with an `Apply` method that actually generates Kubernetes
   objects (Deployments, ConfigMaps, annotations, sidecar containers, etc.) from the resolved
   trait properties. This must be registered with the Transformer at runtime.

`kurel build` only registers the built-in handlers. When the Transformer reaches
`type: redis-sidecar` it finds no registered handler and returns the error above.

### Using custom traits from Go

This example is intended for developers building on the kurel library. The workflow:

1. Implement `oam.TraitHandler`:

```go
type RedisSidecarHandler struct{}

func (h *RedisSidecarHandler) CanHandle(traitType string) bool { return traitType == "redis-sidecar" }

func (h *RedisSidecarHandler) Apply(trait *oam.Trait, app *stack.Application, bundle *stack.Bundle) error {
    image := trait.Properties["image"].(string)
    // inject sidecar container into the bundle...
    return nil
}
```

2. Optionally implement `oam.CapabilityAware` if the trait must fail when no matching capability
   exists in the ClusterProfile.

3. Register the handler and wire capability definitions:

```go
transformer := oam.NewTransformer(componentHandlers, nil)
transformer.RegisterTrait("redis-sidecar", &RedisSidecarHandler{})

capDefs, _ := oam.LoadCapabilityDefinitions(defPaths, definitionsDir)
transformer.SetCapabilityDefs(capDefs)
```

### Future work

The `passthrough` component type (see example 15) already emits arbitrary CRDs and
non-standard objects with no Go handler, and a [component model](#custom-component-model-example)
adds a component type as data. Broader config-driven extensibility — custom *traits* and
component types checked against a CRD, without Go code — is tracked in
[issue go-kure/launcher#102](https://github.com/go-kure/launcher/issues/102).
