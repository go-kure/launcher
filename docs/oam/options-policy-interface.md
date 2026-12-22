# Design: Policy Interface

*Status: published prerelease (Option A selected) | Issue go-kure/launcher#38*

Names on this page are the ones of the decision: the interface `oam.Policy` is now `oam.EnvironmentPolicy`, and `EnvironmentPolicy` / `*api.EnvironmentPolicy` here means a downstream runtime's own type that implements it.

| Version | Date | Summary |
|---|---|---|
| 1.1 | 2026-05-14 | Record decision (Option A); add framing section; rename options A/B; remove Option B |
| 1.0 | 2026-04-19 | Initial draft — compared typed accessor (Option A) and opaque marker (Option B) |

**Decision:** `oam.Policy` is a typed accessor interface with 23 methods. Reason:
compile-time verification, no type assertions in handler code, and explicit `NoopPolicy`
behaviour (no limits, no defaults, security-sensitive boolean flags default-deny) are more
important than the flexibility of a marker interface for future policy types. The two
container-capability accessors (`AllowedContainerCapabilities`/
`ForbiddenContainerCapabilities`, go-kure/launcher#305) are the one default-allow exception —
see the Framing section below.

**Scope:** The `Policy` and `Enforceable` interface definitions in `pkg/oam`, how a
downstream runtime's `EnvironmentPolicy` type satisfies `Policy`, and how handler
code uses the interface. This does not cover `TransformContext`, handler registration,
or the pipeline execution loop.

---

## Framing

### Policy vs ClusterProfile

These are separate concerns with different owners:

- **ClusterProfile** — describes how the platform implements each trait (which ingress
  controller, which certificate issuer). Written once per cluster by a platform operator.
  Covered in `design-cluster-profile.md`.
- **Policy** — describes enforcement constraints and defaults applied to application
  components (max replicas, allowed registries, memory limits). Written per environment by
  a platform or security operator. Covered here.

The two inputs are orthogonal. A cluster profile says "ingress means Gateway API here";
a policy says "no component may request more than 2 replicas in staging". ClusterProfile
values flow into trait rendering; Policy values flow into component configuration
enforcement.

### Policy is launcher-native from day one

The intended design is that `kurel build` accepts a `--policy` flag pointing to a policy
document, which makes the `oam.Policy` interface a first-class launcher abstraction from
Phase 1, not solely a downstream compatibility seam. **Not implemented:** `kurel build`
defines no `--policy` flag today; a downstream runtime supplies its own `Policy`.

When no policy is supplied, launcher passes `NoopPolicy` — a concrete type that satisfies
`oam.Policy` with the following semantics:
- **No enforced limits** — all limit methods return nil or empty string
- **No defaults applied** — all default methods return nil or empty string
- **Security-sensitive boolean flags denied by default** — all security flag methods return false

This is intentional default-deny behaviour for security-sensitive boolean flags, not a "permit
everything" stance. Handlers always receive a non-nil `Policy` value; nil checks in handler code
are not needed or intended.

The two container-capability accessors, `AllowedContainerCapabilities()` and
`ForbiddenContainerCapabilities()`, are the one deliberate exception: `NoopPolicy` returns nil
for both, meaning **no restriction** on Linux capabilities a container may add
(go-kure/launcher#305). This mirrors `AllowedRegistries`' existing default-allow shape rather
than the boolean flags' default-deny — a nil/empty `Allowed` list imposes no restriction and a
nil/empty `Forbidden` list imposes no forbids, while an explicit `Forbidden` entry always wins
over an `Allowed` one. The rationale: `capabilities.add` is a working, golden-file-covered `kurel
build` feature with no `--policy` flag to satisfy an allowlist, so default-deny would make it
permanently unusable from the CLI rather than merely gated behind a policy document.

### Downstream compatibility

A downstream runtime's `EnvironmentPolicy` is an existing concrete policy type. Such a
runtime wires it into launcher by satisfying the `oam.Policy` interface. The question is how.

The interface must be rich enough to serve both a downstream `EnvironmentPolicy` and future
launcher-native policy document types that may have different enforcement semantics.

---

## Background

### Current state in the downstream runtime

```go
// downstream policy package (illustrative)
type Enforceable interface {
    ApplyPolicy(policy *api.EnvironmentPolicy) error
}
```

Component config types (e.g. `RoleDeploymentConfig`, `StatefulsetConfig`) implement this interface.
The transformer calls `ApplyPolicy` after parsing each component, passing the environment
policy from the request.

```go
// downstream api types (abbreviated)
type EnvironmentPolicy struct {
    Enforced     EnforcedLimits         // MaxReplicas, MaxCPU, MaxMemory, MaxStorageSize, AllowedRegistries
    Defaults     DefaultValues          // Replicas, CPURequest, MemoryRequest, CPULimit, MemoryLimit, StorageSize, ScalerMinReplicas, ScalerMaxReplicas
    Security     SecurityPolicy         // AllowHostNetwork, AllowPrivileged, AllowHostPID, AllowHostIPC, AllowHostPathVolumes
    Placement    *PlacementRules        // optional
    Capabilities *CapabilityConstraints // Allowed, Forbidden, Required
    // OAM trait-type capabilities (Capabilities above), not Linux container
    // capabilities — see the accessor pair below.
    ContainerCapabilities *ContainerCapabilityConstraints // Allowed, Forbidden
}
```

### Goal after migration

```go
// launcher/pkg/oam/policy.go
type Enforceable interface {
    ApplyPolicy(policy Policy) error
}
```

Where a downstream `*api.EnvironmentPolicy` satisfies `Policy` — so that migrated handlers
compile without the import path change breaking anything beyond the type signature.

### Compatibility scope

The compatibility requirement is **behavioral**, not **zero code change**: migrated OAM
fixtures must produce identical manifest output. Handler code will be updated as part of
the migration (Phase 4 in the roadmap). The question is what shape the interface takes.

---

## Option A — Typed Accessor Interface

### Interface definition

`Policy` exposes typed getter methods corresponding to every piece of data that handlers
currently access via `*api.EnvironmentPolicy`.

```go
// launcher/pkg/oam/policy.go

// Policy provides environment-level constraints and defaults for OAM handlers.
// Handlers call its methods to apply limits and defaults; they must not type-assert.
type Policy interface {
    // Enforced limits — nil / empty string means no limit
    MaxReplicas() *int32
    MaxCPU() string
    MaxMemory() string
    MaxStorageSize() string
    AllowedRegistries() []string

    // Defaults — nil / empty string means "no default; leave OAM value as-is"
    DefaultReplicas() *int32
    DefaultCPURequest() string
    DefaultMemoryRequest() string
    DefaultCPULimit() string
    DefaultMemoryLimit() string
    DefaultStorageSize() string
    DefaultScalerMinReplicas() *int32
    DefaultScalerMaxReplicas() *int32

    // Security flags — false is the zero value (default-deny)
    AllowHostNetwork() bool
    AllowPrivileged() bool
    AllowHostPID() bool
    AllowHostIPC() bool
    AllowHostPathVolumes() bool

    // Capability constraints — nil means unconstrained
    AllowedCapabilities() []string
    ForbiddenCapabilities() []string
    RequiredCapabilities() []string

    // Container capability constraints — Linux capabilities on a container's
    // securityContext.capabilities.add, NOT the OAM trait-type strings the three
    // methods above gate. Default-allow, mirroring AllowedRegistries: nil or empty
    // Allowed means no restriction; nil or empty Forbidden means no forbids.
    // Forbidden wins when both are set and overlap.
    AllowedContainerCapabilities() []string
    ForbiddenContainerCapabilities() []string
}

// Enforceable is implemented by component configs that accept policy enforcement.
type Enforceable interface {
    ApplyPolicy(policy Policy) error
}
```

### NoopPolicy

```go
// NoopPolicy is used when no policy is configured.
// No enforced limits, no defaults applied, security-sensitive boolean flags denied by default.
// Security flags return false — intentional default-deny, not "permit everything".
// The two container-capability accessors are the exception: default-allow, like
// AllowedRegistries — nil leaves capabilities unconstrained absent an explicit Forbidden list.
type NoopPolicy struct{}

func (*NoopPolicy) MaxReplicas() *int32          { return nil }
func (*NoopPolicy) MaxCPU() string               { return "" }
func (*NoopPolicy) MaxMemory() string            { return "" }
func (*NoopPolicy) MaxStorageSize() string       { return "" }
func (*NoopPolicy) AllowedRegistries() []string  { return nil }
func (*NoopPolicy) DefaultReplicas() *int32      { return nil }
func (*NoopPolicy) DefaultCPURequest() string    { return "" }
func (*NoopPolicy) DefaultMemoryRequest() string { return "" }
func (*NoopPolicy) DefaultCPULimit() string      { return "" }
func (*NoopPolicy) DefaultMemoryLimit() string   { return "" }
func (*NoopPolicy) DefaultStorageSize() string       { return "" }
func (*NoopPolicy) DefaultScalerMinReplicas() *int32 { return nil }
func (*NoopPolicy) DefaultScalerMaxReplicas() *int32 { return nil }
func (*NoopPolicy) AllowHostNetwork() bool       { return false }
func (*NoopPolicy) AllowPrivileged() bool        { return false }
func (*NoopPolicy) AllowHostPID() bool           { return false }
func (*NoopPolicy) AllowHostIPC() bool           { return false }
func (*NoopPolicy) AllowHostPathVolumes() bool   { return false }
func (*NoopPolicy) AllowedCapabilities() []string   { return nil }
func (*NoopPolicy) ForbiddenCapabilities() []string { return nil }
func (*NoopPolicy) RequiredCapabilities() []string  { return nil }
func (*NoopPolicy) AllowedContainerCapabilities() []string   { return nil }
func (*NoopPolicy) ForbiddenContainerCapabilities() []string { return nil }
```

### How a downstream runtime satisfies Policy

The downstream runtime adds accessor methods to `*api.EnvironmentPolicy`. No adapter or
wrapper struct is needed — the existing type grows a method set:

```go
// downstream policy_impl.go (new file, illustrative)
package api

import "github.com/go-kure/launcher/pkg/oam"

// Verify at compile time that *EnvironmentPolicy satisfies oam.Policy.
var _ oam.Policy = (*EnvironmentPolicy)(nil)

func (p *EnvironmentPolicy) MaxReplicas() *int32          { return p.Enforced.MaxReplicas }
func (p *EnvironmentPolicy) MaxCPU() string               { return p.Enforced.MaxCPU }
func (p *EnvironmentPolicy) MaxMemory() string            { return p.Enforced.MaxMemory }
func (p *EnvironmentPolicy) MaxStorageSize() string       { return p.Enforced.MaxStorageSize }
func (p *EnvironmentPolicy) AllowedRegistries() []string  { return p.Enforced.AllowedRegistries }
func (p *EnvironmentPolicy) DefaultReplicas() *int32      { return p.Defaults.Replicas }
func (p *EnvironmentPolicy) DefaultCPURequest() string    { return p.Defaults.CPURequest }
func (p *EnvironmentPolicy) DefaultMemoryRequest() string { return p.Defaults.MemoryRequest }
func (p *EnvironmentPolicy) DefaultCPULimit() string      { return p.Defaults.CPULimit }
func (p *EnvironmentPolicy) DefaultMemoryLimit() string   { return p.Defaults.MemoryLimit }
func (p *EnvironmentPolicy) DefaultStorageSize() string        { return p.Defaults.StorageSize }
func (p *EnvironmentPolicy) DefaultScalerMinReplicas() *int32  { return p.Defaults.ScalerMinReplicas }
func (p *EnvironmentPolicy) DefaultScalerMaxReplicas() *int32  { return p.Defaults.ScalerMaxReplicas }
func (p *EnvironmentPolicy) AllowHostNetwork() bool       { return p.Security.AllowHostNetwork }
func (p *EnvironmentPolicy) AllowPrivileged() bool        { return p.Security.AllowPrivileged }
func (p *EnvironmentPolicy) AllowHostPID() bool           { return p.Security.AllowHostPID }
func (p *EnvironmentPolicy) AllowHostIPC() bool           { return p.Security.AllowHostIPC }
func (p *EnvironmentPolicy) AllowHostPathVolumes() bool   { return p.Security.AllowHostPathVolumes }

func (p *EnvironmentPolicy) AllowedCapabilities() []string {
    if p.Capabilities == nil { return nil }
    return p.Capabilities.Allowed
}
func (p *EnvironmentPolicy) ForbiddenCapabilities() []string {
    if p.Capabilities == nil { return nil }
    return p.Capabilities.Forbidden
}
func (p *EnvironmentPolicy) RequiredCapabilities() []string {
    if p.Capabilities == nil { return nil }
    return p.Capabilities.Required
}

func (p *EnvironmentPolicy) AllowedContainerCapabilities() []string {
    if p.ContainerCapabilities == nil { return nil }
    return p.ContainerCapabilities.Allowed
}
func (p *EnvironmentPolicy) ForbiddenContainerCapabilities() []string {
    if p.ContainerCapabilities == nil { return nil }
    return p.ContainerCapabilities.Forbidden
}
```

### How handler code changes

The change is mechanical: the parameter type changes from `*api.EnvironmentPolicy` to
`oam.Policy`, and field accesses become method calls:

```go
// Before (downstream):
func (c *RoleDeploymentConfig) ApplyPolicy(p *api.EnvironmentPolicy) error {
    if p == nil { return nil }
    c.Replicas = policy.ApplyDefaultReplicas(c.Replicas, c.explicitReplicas, p.Defaults.Replicas)
    if err := policy.EnforceMaxReplicas(c.Replicas, p.Enforced.MaxReplicas); err != nil {
        return err
    }
    if err := policy.EnforceAllowedRegistries(c.Image, p.Enforced.AllowedRegistries); err != nil {
        return err
    }
    return nil
}

// After (launcher-migrated):
func (c *RoleDeploymentConfig) ApplyPolicy(p oam.Policy) error {
    // nil check not needed — caller always passes at least NoopPolicy
    c.Replicas = policy.ApplyDefaultReplicas(c.Replicas, c.explicitReplicas, p.DefaultReplicas())
    if err := policy.EnforceMaxReplicas(c.Replicas, p.MaxReplicas()); err != nil {
        return err
    }
    if err := policy.EnforceAllowedRegistries(c.Image, p.AllowedRegistries()); err != nil {
        return err
    }
    return nil
}
```

No type assertions. No imports of the downstream `api` package in handler code.

### Interface growth

If `EnvironmentPolicy` gains a new field (e.g. `MaxPodCount`), `Policy` must be explicitly
extended with a new method, and `NoopPolicy` must implement it. This is an intentional
gate — it ensures new policy fields are consciously exposed to the public interface.

The `var _ oam.Policy = (*EnvironmentPolicy)(nil)` compile check in the downstream file
catches any omission immediately.

### Summary

- 23 methods (as defined above)
- the downstream type gains ~23 accessor methods on `EnvironmentPolicy` (pure boilerplate, no logic)
- Handler code: method calls, no type assertions, no adapter imports
- Compiler verifies the contract at the downstream build time
- Interface must grow manually as `EnvironmentPolicy` grows

---

## Why Not an Opaque Marker Interface

The rejected alternative defined `Policy` as a single marker method (`oamPolicy()`),
with all data access via type assertions in handler code. It was rejected because:

- Handler code requires type assertions (to the adapter type or to local sub-interfaces) — no compiler verification of coverage
- `NoopPolicy` has no data methods; enforcement is silently skipped by failed assertions rather than by explicit zero-value returns — the "no policy = no constraints" behaviour is implicit, not self-documenting
- A nil pointer wrapped in the interface (`(*NoopPolicy)(nil)`) silently skips all enforcement without error
- The `Policy` interface never grows, so the adapter accumulates data silently as `EnvironmentPolicy` evolves — no compile-time gate

The explicit interface growth of the typed accessor approach (every new policy field
requires a new method and a `NoopPolicy` stub) is an intentional gate, not a burden —
it ensures new policy data is consciously exposed to the public API surface.
