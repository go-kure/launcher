# Expected results of the reference packages

What a build of the two reference packages (`examples/hello-web`, `examples/notes`) has to do, written by hand, and
the manifests of two Helm charts that do the same job. `../../expect_checker_test.go` compares a set
of Kubernetes objects with an expectation by behaviour, not by bytes; `../../expect_test.go` shows it
on the Helm renders and on mutated renders, and `../../conformance_test.go` holds the output of
`kurel.Build` against it (`../conformance`).

- `<package>-<profile>/expect.yaml`: the expectation, from the package's build report and the render
  beside it.
- `<package>-<profile>/helm.yaml`: the Helm render, byte for byte.
- `refusals.yaml`: the builds that must be refused, with what each refusal has to name.
  `../../expect_test.go` builds them and holds the same names against the reports.

## What is compared

Objects by kind; per workload its images, replicas, ports, env, mounts, storage, and the Secrets and
ConfigMaps it reads; for a database, its name and owner; per Service its ports and which workload's
pods its selector matches, where a route and a scrape reach a TCP port only; routes, a backend of
weight 0 among them; who may reach which port of which pods; metrics scrapes; ExternalSecrets; the
Secrets the user has to create.

The names of the objects in a set are not compared, with two exceptions: Secret names, because the
user creates those Secrets, and a name inside an env value (`DATABASE_HOST: notes-db-rw` holds the
Cluster's name). Names of what the cluster already provides are compared: the Gateway, the
IngressClass, the certificate issuer, the StorageClasses and the secret store. The number of
NetworkPolicies is not compared either. Also not compared: the namespace of an object;
labels and the Deployment's own selector; annotations other than the certificate issuer; command and
arguments; probes; security context; resources; image pull policy; ConfigMap values; and the name of
the TLS Secret an Ingress names, only that it names one.

Egress is not modelled, so an egress rule is a difference, as is a kind the expectation does not
list. So are a route match that is not a path prefix, an Ingress TLS entry without a `secretName`,
and a claim mounted read-only.

The expectations also list omitted policies and unread inputs, which no object shows. The
conformance suite compares them, and the Secrets to create, with the report of the build.

## The Helm renders

Charts `hello` 1.0.0 (application 1.4.0) and `notes` 1.0.0 (application 3.2.0), rendered with Helm
v4.3.2:

```bash
helm template <release> <chart> -n <namespace> -f <values>
```

with release `hello` or `notes` and namespace `<release>-<profile>`. The prod renders add
`--api-versions operator.victoriametrics.com/v1beta1/VMServiceScrape`. The charts are not part of
this repository.

Every value each render sets over the chart defaults:

| Render | Values |
|---|---|
| hello-web-dev | `ingress`: `enabled: true`, `className: nginx`, `host: hello.dev.example.internal`, annotation `cert-manager.io/cluster-issuer: office-ca` |
| hello-web-prod | `replicaCount: 2`; `httpRoute`: `enabled: true`, `host: hello.example.com`, `parentRefs` `gateway-system/public`; `networkPolicy`: `enabled: true`, `from` the gateway |
| notes-dev | `ingress` as for hello-web-dev, with `host: notes.dev.example.internal` |
| notes-prod | `replicaCount: 2`; `persistence`: `size: 100Gi`, `storageClass: cephfs`, `accessMode: ReadWriteMany`; `postgresql`: `instances: 3`, `size: 50Gi`, `storageClass: ssd`; `externalSecrets`: `enabled: true`, `storeName: vault`, `db.remoteKey: apps/notes-prod/notes/db`, `app.remoteKey: apps/notes-prod/notes/app`; `httpRoute`: `enabled: true`, `host: notes.example.com`, `parentRefs` `gateway-system/public`; `networkPolicy`: `enabled: true`, `from` the gateway, `metricsFrom` the collector |

"The gateway" is the pods labelled `app.kubernetes.io/name: envoy` in namespace `gateway-system`,
and "the collector" those labelled `app.kubernetes.io/name: vmagent` in namespace `monitoring`.

### A defect of the comparison chart

The `notes` chart gives its database pods the same name and instance labels as the application. Its
Service therefore selects the database pods too, and on prod its NetworkPolicy applies to them and
admits only the port named `http`, which they do not have: the application cannot reach its database
where policies are enforced. The renders stay as the chart makes them. The tests expect exactly these
differences for the Helm renders; a build of the package must have none.
