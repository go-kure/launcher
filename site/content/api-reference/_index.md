---
title: "API Reference"
weight: 30
---

Reference documentation for launcher's public Go packages. Each page below is
auto-synced from the package `README.md`.

For the full Go API, see
[pkg.go.dev/github.com/go-kure/launcher](https://pkg.go.dev/github.com/go-kure/launcher).

<!-- The tables below are generated from site/docs-map.yaml. Do not edit by hand;
     run: bash site/scripts/gen-docs-tables.sh -->
<!-- BEGIN GENERATED: api-reference-nav (source: site/docs-map.yaml) -->
## CLI

| Package | Description | Reference |
|---------|-------------|-----------|
| [kurel CLI](kurel-cli) | kurel command tree, flags, and usage | [pkg.go.dev](https://pkg.go.dev/github.com/go-kure/launcher/pkg/cmd/kurel) |

## OAM

| Package | Description | Reference |
|---------|-------------|-----------|
| [OAM Model](oam) | OAM data model, parser, and transform pipeline | [pkg.go.dev](https://pkg.go.dev/github.com/go-kure/launcher/pkg/oam) |
| [Component Models](oam-models) | Configuration-defined component models: document format and loader | [pkg.go.dev](https://pkg.go.dev/github.com/go-kure/launcher/pkg/oam/model) |
| [Component Handlers](oam-components) | Built-in component types (webservice, worker, cronjob, helm, helmrelease, helmtemplate, …) | [pkg.go.dev](https://pkg.go.dev/github.com/go-kure/launcher/pkg/oam/builtin/components) |
| [Component Definitions](oam-definitions) | Component types declared by a pinned CRD: document format and loader | [pkg.go.dev](https://pkg.go.dev/github.com/go-kure/launcher/pkg/oam/definition) |
| [Trait Handlers](oam-traits) | Built-in traits (ingress, certificate, scaler, externalsecret, …) | [pkg.go.dev](https://pkg.go.dev/github.com/go-kure/launcher/pkg/oam/builtin/traits) |
| [Shipped Definitions](oam-shipped) | Definitions and models that launcher ships in the binary, and the refusal of a clash | [pkg.go.dev](https://pkg.go.dev/github.com/go-kure/launcher/pkg/oam/shipped) |
| [Policy Handlers](oam-policies) | Built-in application policies (dependency, placement) | [pkg.go.dev](https://pkg.go.dev/github.com/go-kure/launcher/pkg/oam/builtin/policies) |
| [JSON Schema Export](oam-jsonschema) | The property schemas and type facts of registered types as JSON Schema 2020-12 | [pkg.go.dev](https://pkg.go.dev/github.com/go-kure/launcher/pkg/oam/jsonschema) |
| [Built-in Registry](oam-registry) | Every built-in handler and lowering rule, for registering the builtins | [pkg.go.dev](https://pkg.go.dev/github.com/go-kure/launcher/pkg/oam/builtin/registry) |
| [Fill Probes](oam-probe) | Probe documents and checks a consumer runs against its own transformer, for the fills the provenance report names | [pkg.go.dev](https://pkg.go.dev/github.com/go-kure/launcher/pkg/oam/builtin/probe) |

## Libraries

| Package | Description | Reference |
|---------|-------------|-----------|
| [Errors](errors) | Structured error types and wrapping helpers | [pkg.go.dev](https://pkg.go.dev/github.com/go-kure/launcher/pkg/errors) |
| [Patch Engine](patch) | Declarative JSONPath patching (TOML/YAML, strategic merge) | [pkg.go.dev](https://pkg.go.dev/github.com/go-kure/launcher/pkg/patch) |
| [Cluster Discovery](discover) | A draft platform file from the objects of a cluster | [pkg.go.dev](https://pkg.go.dev/github.com/go-kure/launcher/pkg/discover) |
| [Cluster Reading](discover-cluster) | Reads what a draft platform file is written from, from a running cluster | [pkg.go.dev](https://pkg.go.dev/github.com/go-kure/launcher/pkg/discover/cluster) |
<!-- END GENERATED: api-reference-nav -->
