# Vocabulary

<!-- Written by `mise run gen-vocabulary` from pkg/oam/vocabulary.go. Do not edit. -->

The names that mean the same on every cluster: the aliases an application can ask a class by, and the facts
a cluster states about itself. A Cluster Profile is refused when it uses another alias or fact name. A build
resolves the aliases, and a package reads a fact with `platform.fact`.

## Class aliases

| API kind | Alias | Means | No class of the cluster serves it |
|---|---|---|---|
| `storage.k8s.io/v1/StorageClass` | `fast` | Low latency: databases, queues | The default class, with a line in the build report |
| `storage.k8s.io/v1/StorageClass` | `bulk` | Large and cheap, may be slow: backups, media | The default class, with a line in the build report |
| `storage.k8s.io/v1/StorageClass` | `local` | On a disk of one node: the pod stays on that node, and the data is lost with the node; for an application that keeps its own copies | The default class, with a line in the build report |
| `storage.k8s.io/v1/StorageClass` | `shared` | Mounted by many pods at once | Build error: a single-pod class cannot do it |
| `gateway.networking.k8s.io/v1/Gateway`, `networking.k8s.io/v1/IngressClass` | `public` | Reachable from the internet | Build error: the default might be internal, and the application would be unreachable |
| `gateway.networking.k8s.io/v1/Gateway`, `networking.k8s.io/v1/IngressClass` | `internal` | Reachable only inside the organisation | Build error: the default might be public, and the application would be exposed |
| `cert-manager.io/v1/ClusterIssuer` | `public` | Trusted by browsers | Build error: browsers trust a private CA only where it is installed |
| `cert-manager.io/v1/ClusterIssuer` | `internal` | From the organisation's own CA; an ACME issuer may serve it too, as an internal host can lie in a public DNS zone | The default class, with a line in the build report |

`external-secrets.io/v1/ClusterSecretStore` has no aliases.

A cluster may name an IngressClass and a Gateway for one alias: `ingress` takes the IngressClass,
`httproute` the Gateway, and `expose` the one of the default route class's type, or of the type its
`classType` names. With no default route class, an `expose` without `classType` and
`platform.domain` stop the build.

## Well-known cluster facts

| Fact | Means | Example |
|---|---|---|
| `clusterName` | The cluster's own name, unique in the organisation | `prod-eu-1` |
| `environment` | The stage this cluster serves; leave it out when the cluster serves several stages | `production` |
| `region` | Where the cluster runs, in the provider's words | `eu-west` |
| `baseDomain` | The DNS domain under which applications on this cluster usually live | `example.com` |
| `provider` | Who runs the machines | `hetzner` |
