# Application documents

OAM `Application` documents: input of the Go library, not of `kurel build`, which takes a package and
refuses them. The tests of the library read them, and `make validate-manifests` renders them through the
library (`internal/tools/renderapp`) and checks the manifests against
[fluxcd/flux-schema](https://github.com/fluxcd/flux-schema). The profiles are those of
[`examples/cluster-profiles`](../../../../examples/cluster-profiles/).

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
| 12 | [12-daemonset.yaml](12-daemonset.yaml) | daemonset | — | none, see below |
| 13 | [13-statefulset.yaml](13-statefulset.yaml) | statefulset, service (headless) | — | minimal |
| 14 | [14-full-stack.yaml](14-full-stack.yaml) | webservice×4, worker, cronjob, postgresql, helm, daemonset, statefulset, service | expose (classes `public` and `internal`), certificate, external-secret, configmap, scaler, ingress, httproute | gateway-certmanager-aws |
| 15 | [15-passthrough-minimal.yaml](15-passthrough-minimal.yaml) | passthrough (a SparkApplication object + a cluster-scoped ClusterRole) | — | minimal |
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

## Shipped models

```bash
make build-renderapp
bin/renderapp pkg/kurel/testdata/applications/s3-access/app.yaml examples/cluster-profiles/minimal.yaml
bin/renderapp pkg/kurel/testdata/applications/workload-model/app.yaml examples/cluster-profiles/minimal.yaml
```

| File | Purpose |
|------|---------|
| [`s3-access/app.yaml`](s3-access/app.yaml) | One component of the type of the model that ships in the binary, `s3-access.launcher.gokure.dev@v1`: a ConfigMap of the settings of an S3 bucket and an ExternalSecret that gives the credentials the keys VolSync's restic repository reads |
| [`workload-model/app.yaml`](workload-model/app.yaml) | Three components of the model that ships in the binary, `workload@v1`: a service with every optional part, a worker and a job |

Neither needs a model document of its own. The inputs, the routes and the keys are in the
[shipped definitions and models](../../../oam/shipped/README.md).
