# Design: Capability Rendering Schema

> **Superseded for the Cluster Profile format** by [Kurel Design](https://github.com/go-kure/launcher/blob/main/docs/kurel/design.md).
> Launcher builds what this page describes until the new format is released.

*Status: published prerelease | Issue: [go-kure/launcher#60](https://github.com/go-kure/launcher/issues/60)*

| Version | Date | Summary |
|---|---|---|
| 1.1 | 2026-07-10 | §3.2: rendering vocabulary is the shared `PropertySchema` type (flat subset; rich fields rejected at decode). |
| 1.0 | 2026-05-16 | Initial — records built-in struct pattern and custom CapabilityDefinition plan |

---

## 1. Scope

This document answers two questions deferred from `design-cluster-profile.md §2`:

1. **Built-in handlers** — where does the schema of accepted rendering keys live, and how
   is it validated?
2. **Custom capabilities** — how does a downstream consumer declare the rendering schema
   for a non-built-in handler?

**Out of scope here:**
- App-facing property schema for custom traits or components (application developer concern,
  different ownership boundary from rendering schema)
- Plugin-style external handler dispatch (Phase 4+)
- Editor integration for `cluster.yaml` (future; enabled by the `PropertySchema` publishing
  described in §2.3)

---

## 2. Built-in Handler Rendering Schema

### 2.1 Typed Go structs as the authoritative schema

Each built-in handler defines a typed Go struct in `pkg/oam/builtin/` that represents the
rendering keys it accepts. The struct is the single source of truth — it is both the schema
declaration and the parse target. There is no separate schema file to maintain.

Structs carry dual `yaml:` and `json:` tags so the same type serves the YAML decoder
(`gopkg.in/yaml.v3`) and, historically, a JSON Schema generator (`github.com/invopop/jsonschema`)
— that generator is no longer used (see §2.3); the `json:` tags remain for any future consumer
that wants them, but nothing in the current codebase reads them.

```go
// pkg/oam/builtin/expose.go

// ExposeRendering defines the platform values for the expose capability.
// All fields are valid rendering keys; unknown fields are a build error.
type ExposeRendering struct {
    // ControllerType selects the ingress implementation.
    // Required. Must be "ingress" or "gateway".
    ControllerType string `yaml:"controllerType" json:"controllerType"`

    // IngressClassName is the Kubernetes IngressClass name.
    // Required when ControllerType is "ingress".
    IngressClassName string `yaml:"ingressClassName,omitempty" json:"ingressClassName,omitempty"`

    // GatewayName is the name of the Gateway API Gateway resource.
    // Required when ControllerType is "gateway".
    GatewayName string `yaml:"gatewayName,omitempty" json:"gatewayName,omitempty"`

    // GatewayNamespace is the namespace of the Gateway resource.
    // Optional when ControllerType is "gateway"; defaults to "gateway-system".
    GatewayNamespace string `yaml:"gatewayNamespace,omitempty" json:"gatewayNamespace,omitempty"`
}
```

### 2.2 The `ValidateAndApplyDefaults` interface

All built-in trait handlers that accept rendering keys implement:

```go
// ValidateAndApplyDefaults is implemented by handlers whose rendering keys have a
// defined schema. The ClusterProfile loader calls it for each capability at
// profile evaluation time.
//
// The method must:
//   - Reject unknown keys (via yaml.v3 KnownFields strict decode)
//   - Apply conditional defaults in Go code for missing optional keys
//   - Return a semantic validation error for invalid value combinations
//
// The returned map replaces the original rendering map; the caller must use it.
type ValidateAndApplyDefaults interface {
    ValidateAndApplyDefaults(rendering map[string]any) (map[string]any, error)
}
```

Validation and defaulting happen in a single pass at **ClusterProfile evaluation time** —
before any Application is processed. This gives immediate feedback when `cluster.yaml` is
loaded, not when a specific trait is dispatched.

A shared `decodeStrict[T]` helper handles the strict YAML decode for all handlers:

```go
// decodeStrict decodes src into T using yaml.v3 KnownFields mode.
// Unknown keys in src produce an error.
func decodeStrict[T any](src map[string]any) (*T, error) {
    data, err := yaml.Marshal(src)
    if err != nil {
        return nil, fmt.Errorf("internal: marshal rendering: %w", err)
    }
    dec := yaml.NewDecoder(bytes.NewReader(data))
    dec.KnownFields(true)
    var out T
    if err := dec.Decode(&out); err != nil {
        return nil, err
    }
    return &out, nil
}
```

Example implementation, the expose trait's real current handler (`ExposeRule`, a value
receiver — not the `*ExposeHandler` this section originally showed; `ExposeHandler` was
deleted and replaced by `ExposeRule`, `pkg/oam/builtin/traits/expose_rule.go`, when the
expose trait moved from a directly-dispatched `TraitHandler` to a `TraitLoweringRule`):

```go
func (ExposeRule) ValidateAndApplyDefaults(rendering map[string]any) (map[string]any, error) {
    r, err := builtin.DecodeStrict[builtin.ExposeRendering](rendering)
    if err != nil {
        return nil, errors.Wrap(err, "expose rendering")
    }
    if r.ControllerType == "" {
        return nil, errors.New("expose rendering: controllerType is required")
    }
    if r.ControllerType != "ingress" && r.ControllerType != "gateway" {
        return nil, errors.Errorf("expose rendering: controllerType %q must be \"ingress\" or \"gateway\"", r.ControllerType)
    }
    // Conditional defaults: only meaningful in the relevant branch
    if r.ControllerType == "gateway" && r.GatewayNamespace == "" {
        rendering["gatewayNamespace"] = "gateway-system"
    }
    return rendering, nil
}
```

(Simplified for illustration — the real method also validates several other
`controllerType`-conditional fields; see `ExposeRule.ValidateAndApplyDefaults` in
`expose_rule.go` for the full body.)

**Note on conditional constraints:** Mutual exclusivity and conditional required fields
(e.g. "gatewayName is required when controllerType is gateway") are expressed as Go code
inside `ValidateAndApplyDefaults`. The struct tags themselves cannot express these
constraints. The published `PropertySchema` (§2.3) is authoritative for simple
required/optional constraints and does not express conditional ones at all.

**Note on defaults:** Defaults are conditional Go logic, not declarative struct annotations.
A default is only applied when the relevant condition is true. Applying a gateway default
when the controller type is ingress would be wrong; the handler's method handles this
naturally with an `if` statement.

### 2.3 Machine-readable schema publishing

This section originally described a per-handler `RenderingSchema() *jsonschema.Schema`
method, generated from the rendering struct via `github.com/invopop/jsonschema`. That
mechanism was never wired to a consumer and is absent from the codebase today — no handler
implements it, and `invopop/jsonschema` is not imported anywhere in `pkg/oam`.

What launcher actually built instead, as part of the lowering engine (D4,
`docs/oam/design-lowering-engine.md`), is `PropertySchemaProvider`: a handler declares its
full user-facing property vocabulary — not just the rendering keys, and using the package's
own `PropertySchema` type (`schema.go`), not a JSON-Schema struct reflection — and the engine
both validates emitted properties against it and publishes it via
`Transformer.HandlerSchemas()`. `ExposeRule` is a concrete instance:

```go
func (ExposeRule) PropertySchema() map[string]oam.PropertySchema {
    return map[string]oam.PropertySchema{
        "controllerType": {Type: oam.PropertyTypeString, Enum: []any{"ingress", "gateway"}, PlatformReserved: true, ...},
        // ...
    }
}
```

(`ExposeRule.PropertySchema` in `expose_rule.go` has the full field list.)
`PropertySchema.PlatformReserved` marks a field as capability-injected only (D3) — a concern the original `RenderingSchema()` design
never had, since it only ever covered rendering keys, not the full authored-property
vocabulary.

### 2.4 Handlers with no rendering keys

A built-in handler that accepts no rendering keys (e.g. `configmap`, `networkpolicy`) must
still implement `ValidateAndApplyDefaults` with an empty struct:

```go
type ConfigmapRendering struct{} // no fields

func (h *ConfigmapHandler) ValidateAndApplyDefaults(rendering map[string]any) (map[string]any, error) {
    if _, err := decodeStrict[ConfigmapRendering](rendering); err != nil {
        return nil, errors.Wrap(err, "configmap rendering")
    }
    return rendering, nil
}
```

`KnownFields(true)` on an empty struct rejects any key the operator accidentally provides.
This is a build error, not a silent pass-through — consistent with the strict-by-default
principle in `design-gvk.md`.

### 2.5 Startup assertion

Every handler that implements `CapabilityAware` (i.e. where `CapabilityRequired()` can
return `true`) must also implement `ValidateAndApplyDefaults`. This invariant is enforced by
a registry-level startup assertion: if a `CapabilityAware` handler is registered without
`ValidateAndApplyDefaults`, the binary panics at startup. This catches omissions during
development, not at runtime or in production.

### 2.6 Universal scope

The typed struct pattern and `ValidateAndApplyDefaults` interface apply uniformly across
all handler input types — not only capability rendering. The same approach governs:

- **Capability rendering** (ClusterProfile → handler, platform operator concern)
- **Trait properties** (Application → handler, application developer concern)
- **Component properties** (Application → handler, application developer concern)

All handler inputs are decoded via `decodeStrict[T]` into their respective typed structs.
The principle — typed struct as authoritative schema, strict decode, validate-and-default
in one pass — applies uniformly across all handler input types. The specific interface
methods for component and trait property validation (as distinct from capability rendering)
are follow-on design work, not specified here.

### 2.7 Consumed-capability surfacing

`resolveCapability` (`pkg/oam/transform.go`) is the one place a trait's capability key is
actually resolved against `ctx.Capabilities` — a real `ClusterProfile` match, as opposed to
every syntactically possible key a trait could name. `TransformWithPolicy` records every key
it resolves into `PolicyResult.ConsumedCapabilities` (sorted, deduped): the authoritative
signal a downstream consumer can use for capability-dependent ordering, replacing an interim
derivation that had to guess from trait syntax alone.

A match counts on key resolution alone, not on whether the capability had any non-empty
`Rendering` payload — a capability declared in the profile with no rendering values is still
a real dependency the app requires to exist. Both of `resolveCapability`'s call sites record
a match: `applyTraits` (the dispatch path, for a directly-dispatched `TraitHandler`) and
`lowerDocumentBody` (the lowering path, for a trait consumed inside a `TraitLoweringRule`
before it settles into its terminal type). A trait is resolved at most once per pipeline run
regardless of `sealed` re-dispatch through the fixpoint: both call sites already guard their
capability-processing step on `!trait.sealed`, since a sealed trait was emitted by an earlier
lowering round that already merged its own rendering — the same guard that prevents a
double-merge prevents a double-count for free. A trait a component rule writes by hand has
merged nothing, so a rule that implements `AuthoredTraitEmitter` (a model's rule) leaves it
unsealed and it goes through that step.

A lowering rule's own read counts too (go-kure/launcher#686). A component, trait,
document or policy rule reads a capability only through `LoweringContext.Capability(key)`,
which returns the binding and records a key the profile binds into the same set; a key the
profile does not bind is not recorded, matching the trait path. The context has no exported
capabilities map, so no read bypasses the record. A rule that renders a capability into its
output, or decides what to emit from one, depends on that capability as much as a trait
that resolves against it, and a consumer ordering applications by this set must see it.
Migration for a downstream rule author: `lctx.Capabilities[k]` becomes
`binding, ok := lctx.Capability(k)`; a test driver that set the `Capabilities` field to
call a rule directly uses `lctx.WithCapabilities(m)`, whose reads are recorded nowhere.
A `RawDocumentLoweringRule`'s read under `LowerRaws` is not recorded either: `LowerRaws`
returns no `PolicyResult`, and the capabilities the rewritten document's traits resolve
against are recorded when `TransformWithPolicy` runs on it.

`ConsumedCapabilities` is populated only by `TransformWithPolicy`, never by the plain
`Transform` entry point, which discards `PolicyResult` — see the `site/content/api-reference/oam/transform-and-lowering.md`
"Transform & extension" section for the field's shape. The per-value counterpart, which
source supplied each property leaf, is populated only by `TransformWithProvenance`; the
same README section describes it. A key in `ConsumedCapabilities` says a binding was read,
not which values of it survived the merge with the authored properties.

The provenance report has one documented limit. Values that a Go caller or handler builds
in shapes YAML or JSON cannot express (a NaN, a map with non-string keys, a func or chan
field, a collection re-typed from the one it was given) may report a less specific
source, for example a missing `Detail` or a filler's capability key in place of the
original one. A pointer, and the exported fields of a struct, are copied for the
comparison, so a handler that changes what a pointer points to in place is seen, and the
copy of a pointer of a defined type (`type P *int`) keeps that type, so a step that hands
back a plain pointer to an equal value has changed the value. An unexported field, a func and a chan are compared as they are, so a change made in place to
what an unexported field holds reads as having left it unchanged.

---

## 3. Custom Capability Schema

### 3.1 Schema ≠ implementation

A custom capability is a trait type implemented by a handler registered by a downstream
consumer — not one of the built-in handlers in `pkg/oam/builtin/`. This document addresses
the *schema* of custom capability rendering (what rendering keys the operator provides in
`cluster.yaml`). The *implementation* (the `TraitHandler` Go code that produces Kubernetes
manifests) is a separate concern.

Downstream consumers register custom handlers TODAY via library embedding — launcher is
designed to be consumed as a library, and consumers register additional `TraitHandler`
implementations at startup. What is deferred to Phase 4+ is plugin-style or
launcher-native external dispatch (external binaries, gRPC plugins). See
`dot-github/docs/design/kure-launcher-architecture.md` for the extension model.

A `CapabilityDefinition` document (§3.2) validates the rendering map for a registered
custom handler. Without a registered handler, the build still fails with `ErrUnknownTrait`
at dispatch — the `CapabilityDefinition` does not replace the handler.

### 3.2 CapabilityDefinition document kind

The `CapabilityDefinition` document kind is implemented in `v0.2.0-beta.5` (`pkg/oam/types.go`,
`pkg/oam/capability.go`). It declares the
rendering schema for a custom capability in the same vocabulary used by `kurel.yaml`
parameters (`type`, `required`, `default`, `description`).

> **Schema vocabulary.** Internally that vocabulary is the shared `PropertySchema`
> type, restricted here to its flat subset: the rich fields (`enum`, nested `properties`,
> `items`, `additionalProperties`, `additionalPropertiesSchema`) are rejected at decode time, so capability rendering does
> not silently gain nested or enum semantics. The accepted wire format below is unchanged.

```yaml
apiVersion: launcher.gokure.dev/v1alpha1
kind: CapabilityDefinition
metadata:
  name: redis-sidecar    # IS the trait type — no separate spec.traitType field
spec:
  description: "Injects a Redis sidecar container alongside the main workload."
  rendering:
    properties:
      image:
        type: string
        required: true
        description: "Redis image, e.g. redis:7"
      maxMemory:
        type: string
        required: false
        default: "256Mi"
        description: "Memory limit for the Redis container"
```

**`metadata.name` is the trait type.** There is no `spec.traitType` field — following the
same convention as `Package` and `ClusterProfile`, where `metadata.name` is the primary
semantic identifier.

**Scope:** `CapabilityDefinition` covers rendering schema only — the platform-facing
`spec.capabilities.<type>.rendering` values. App-facing property schema for custom traits
(what the application developer writes in `app.yaml`) is a separate concern with a
different owner; it is not in scope for this document kind.

### 3.3 Package layout and discovery

A package author ships `CapabilityDefinition` files in a `definitions/` directory alongside
`kurel.yaml` and `app.yaml`:

```
my-redis-app/
├── kurel.yaml
├── app.yaml
└── definitions/
    └── redis-sidecar.yaml    # CapabilityDefinition
```

`kurel build` discovers `CapabilityDefinition` files via:

1. **Auto-discovery** — any `*.yaml` file in `<package-dir>/definitions/` with
   `kind: CapabilityDefinition` is loaded automatically.
2. **Explicit flag** — `--capability-def path/to/def.yaml`; repeatable.

Built-in handlers do NOT use `CapabilityDefinition` files — their schema lives in typed Go
structs (§2). The `CapabilityDefinition` document format applies exclusively to custom
(non-built-in) handlers.

### 3.4 Validation timing and behavior

**When a `CapabilityDefinition` is found** for a given trait type: validate that capability
binding unconditionally at ClusterProfile evaluation time — before any Application
processing begins. This is consistent with the strict-by-default principle in `design-gvk.md`.

**When no `CapabilityDefinition` is found** for a custom capability that is actually used
in the current build (the trait appears in an Application being built AND a handler is
registered for it): emit a warning that rendering is passing through unvalidated.
`--strict-capabilities` upgrades this warning to a build error.

The warning is scoped to capabilities **actually dispatched** in the current build. Unused
capability entries sitting in a shared `cluster.yaml` do not trigger warnings — a
multi-cluster platform profile with entries for capabilities not used by the package being
built remains quiet.

**`ErrUnknownTrait` is a separate error** from schema warnings. If no handler is registered
for a trait type used in an Application, the build fails at dispatch regardless of whether
a `CapabilityDefinition` exists. A definition alone supplies schema
validation for its profile rendering (a definition-only type). Using the type as a
component or trait still needs a registered handler or lowering rule.

### 3.5 Conflict resolution

If two packages in the same build ship `CapabilityDefinition` for the same trait type:

- **Identical schemas** (same properties, types, required flags): de-duplicated silently.
- **Differing schemas**: build error naming both source files. There is no merge or
  last-writer-wins behavior.

### 3.6 Naming: CapabilityBinding vs CapabilityDefinition

The per-slot entry in `ClusterProfile.spec.capabilities` is named `CapabilityBinding` in
`pkg/oam` — not `CapabilityDefinition`. The binding is the operator's configuration
attachment (what rendering values to inject); the definition is the schema document (what
keys are accepted). These are distinct concepts with distinct Go types.

The per-slot struct was renamed from `CapabilityDefinition` to `CapabilityBinding`, and
`v0.2.0-beta.5` carries the rename (`pkg/oam/profile.go`).

---

## 4. What Is Deferred

| Concern | Deferred to |
|---|---|
| App-facing property schema for custom traits | Future (separate document kinds). Built-in handlers already declare theirs through `PropertySchemaProvider`. |
| Plugin-style external handler dispatch | Phase 4+ |
| Editor integration for `cluster.yaml` (schema publishing) | Phase 3+ (enabled by `PropertySchema()` output, published via `Transformer.HandlerSchemas()`) |
