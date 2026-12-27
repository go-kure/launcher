# OAM Built-in Policy Handlers

[![Go Reference](https://pkg.go.dev/badge/github.com/go-kure/launcher/pkg/oam/builtin/policies.svg)](https://pkg.go.dev/github.com/go-kure/launcher/pkg/oam/builtin/policies)

Package `policies` implements `oam.PolicyHandler` for the built-in application policy
types. A policy is an entry in an Application's `spec.policies`; it builds no resources of
its own. Its handler validates the entry and records its effect on the shared
`oam.PolicyResult`, and the transform applies that result to the cluster tree it builds:
tiers and dependency edges are two of the three declarations that order an application's
components (the third is a lowering rule's own order, see `pkg/oam`), and the order decides
how components are grouped into bundles and which bundle depends on which.

Handlers are registered with the transformer (in `pkg/kurel`, as by any consumer) via
`RegisterPolicy(type, handler)`, from `PolicyHandlers()` in `pkg/oam/builtin/registry`. A
Policy Kind with no
registered handler and no lowering rule fails the transform with `no handler for Policy Kind "<kind>" (policy
"<name>")`. Every
handler also implements `oam.PropertySchemaProvider` (`PropertySchema()`), with a
`Description` on every node, so a consumer can publish and check the property surface;
`Transformer.HandlerSchemas()` returns each registered policy's schema under `Policies`.
Every handler implements `oam.ContractDescriber` too (go-kure/launcher#789): family is the
Policy Kind, version is `builtin.ContractVersion` (`v1alpha1`), and
`Transformer.HandlerContracts()` returns it under `Policies`.

## Policy catalog

| `type` | Records | Properties |
|--------|---------|------------|
| `dependency` | `PolicyResult.Dependencies` | `rules[]` (required, non-empty): `component` (required), `dependsOn[]` (required, non-empty) |
| `placement` | `PolicyResult.TierOverrides` | `component` (required), `tier` (required: `infra`, `services` or `apps`) |

### A component lowered into parts

Both policies name components as the document writes them. A component a model such as
`datastore` lowers leaves no component of its name, only its parts, and the written name
then stands for them (go-kure/launcher#2080). The `Transformer` resolves it, for a handler
whose `PropertySchema` marks where a property names a component (`ComponentRef`): where a
policy holds such a name at a marked property, written as a document writes it (strings,
`[]any`, `map[string]any`, the declared property names), the handler is told it beside the
components' names, and what is recorded under it is recorded for the parts, so
`PolicyResult.Dependencies` and `PolicyResult.TierOverrides` hold part names. A handler that
marks no property is told the components' names alone. `PolicyResult.Extensions` is left as
the handler wrote it.

- A name some component still carries is resolved to no parts: it means that component, as
  before.
- The written name does not stand for a generated source, which the application bundle holds
  ahead of every group. A component whose parts are all generated sources stays unknown.
- A component cannot depend on a part of itself.
- A part placed by its own name in another tier than the whole is refused.
- Another cycle that only closes through a part is refused naming the parts
  (`components cannot be ordered: ...`).

### `dependency`

Orders components of the same application. Every component a rule names, on either
side, must exist in the application or be [lowered into parts](#a-component-lowered-into-parts);
a component may not depend on itself; and the graph must be acyclic. Several `dependency` policies accumulate into one graph, and the cycle
check runs over all of it, so a cycle split across two policies is still rejected. A
rejected policy records none of its edges, so the graph holds only accepted policies. A
cycle is reported as the walk that reached it, which starts from the alphabetically first
component with dependencies (`circular dependency detected: a -> b -> c -> a`), so the
same document always gives the same message. The published schema marks `rules[].component`
and each entry of `rules[].dependsOn` as naming a component (`x-launcher-component-ref`,
go-kure/launcher#2167).

A rule orders the application (go-kure/launcher#783). The application bundle then gets
ordered child groups, the levels of the declared order: the first group holds every
component that waits on nothing, each further group the components whose predecessors
are all in earlier groups, and each group's bundle depends on the one before it. With
`web` depending on `jobs`, and a `db` nothing orders, application `shop` has the groups
`shop-00` (`db`, `jobs`) and `shop-01` (`web`). There is no bundle per component. Without
any ordering declaration the application is one flat bundle.

Dependency edges combine with the tier order of `placement`: both are edges of one
graph. An edge against the tier order (a component placed in `infra` depending on one
placed in `apps`) cannot hold and fails the transform, naming both declarations.

When several `oci` components share one Flux source (the same OCI artifact, version, interval
and registry access), the source is a generated one (go-kure/launcher#784): it is emitted once and
applied with the application bundle, ahead of every group, so no rule can put a consumer
before it. A rule naming an `oci` component orders its Kustomization only. An `oci`
component alone on its artifact keeps its source with it: a rule orders both objects.

```yaml
policies:
  - name: deploy-order
    type: dependency
    properties:
      rules:
        - component: web
          dependsOn: [api]
        - component: api
          dependsOn: [db]
```

### `placement`

Places a component in a tier, replacing the tier its `<domain>/tier` annotation names, if
any. The tier must be one of `infra`, `services`, `apps`, and the component must exist or be
[lowered into parts](#a-component-lowered-into-parts). A
second `placement` policy for the same component is an error if it names a different
tier, rather than silently overriding the first; repeating the same tier is accepted.
The published schema marks `component` as naming a component (`x-launcher-component-ref`,
go-kure/launcher#2167).

A package build refuses `placement`, and the `<domain>/tier` annotation: it orders components by
what they read and declare (`TransformContext.PackageBuild`, go-kure/launcher#2080, which
`kurel.Build` sets).

Tiers deploy in order, `infra`, then `services`, then `apps`: every component of a
populated tier comes after every component of the populated tier before it. A tier whose
components make up a whole group names it, `<application>-<tier>`; the group depends on
the group before it.

**A component nothing places is in no tier** (go-kure/launcher#783): no component type
has a default tier. It is ordered after no tier, so placing one component alone orders
nothing and the application stays one flat bundle. To order two components, place both,
or declare the edge with a `dependency` policy.

A Flux source a lowering rule generates for its own component (the `helm` component's
inline source, the source several `oci` components share) is applied with the application
bundle, ahead of every group. Placing it in any tier is refused. The source of an `oci`
component alone on its artifact is not one: placing the component places both its objects.

```yaml
policies:
  - name: cache-in-infra
    type: placement
    properties:
      component: redis-cache
      tier: infra
```

## Delivery policies are not built in

`reconciliation` and `health-checks` configured how Flux delivers an application: the
reconciliation parameters of its Kustomizations and extra health-check entries. Launcher
sets no Flux delivery field on the bundles it returns (go-kure/launcher#781; see
`docs/delivery-scope.md`), so it has no handler for either Policy Kind and `kurel build` fails a
document using one:

```text
no handler for Policy Kind "reconciliation" (policy "<name>"): it configures delivery, which launcher leaves to the consumer that delivers the application; a consumer that delivers through Flux registers its own handler
```

A consumer that delivers through Flux registers its own handler for the type
(`RegisterPolicy`). The handler records what it read under a key it owns in
`PolicyResult.Extensions`, a `map[string]any` launcher neither reads nor changes, and the
consumer reads it back from the result `TransformWithPolicy` returns and applies it to the
delivery objects it generates.

## Validation

Validation happens in two places, and both name the policy.

`kurel build` first checks every authored policy's properties against its handler's
`PropertySchema` (`Transformer.ValidateAuthoredProperties`, after components and traits):
a key the schema does not declare (`teir: infra`), a value of the wrong type
(`component: 5`) or a `tier` outside its allowed values is a build error. A required
property that is left out is not reported here; the handler reports it.

Each handler then checks what it reads when the transform dispatches the policy: a
required property that is missing or empty, an empty `rules` or `dependsOn` list,
an unknown tier or component, a self-dependency or a cycle is an error. A caller that drives
`Transform` without calling `ValidateAuthoredProperties` first gets only this second
check, in which a key the handler does not read is ignored. A wrongly typed value
the handler does read is still an error there.

The transform names the policy in this second check, once, in front of what the handler
reports:

```text
policy "order": rules[0].dependsOn must not be empty
policy "cache-in-infra": references unknown component "cache"
```

A handler's own error does not carry the name, so a caller of `Apply` outside the
transform adds it.

## What `kurel build` shows

`kurel build` prints the objects each component generates, not the bundles that group
them. A document with these policies builds and is validated, but the groups and
dependencies they produce live on the `stack.Cluster` the transform returns, and appear
only where a caller delivers that tree.

## `app-dependency` is not built in

A policy that orders one application after other applications has no meaning inside a
single-application build, which is what launcher performs: there is nothing to order the
application against, and `PolicyResult.AppDependsOn` is not read by the transform.
Registering a handler for it would accept the policy and drop it silently, so `kurel build`
keeps rejecting it with `no handler for Policy Kind "app-dependency" (policy "<name>")`. A caller that
orchestrates several applications registers its own handler for that Kind and reads
`AppDependsOn` itself.

See [pkg.go.dev](https://pkg.go.dev/github.com/go-kure/launcher/pkg/oam/builtin/policies)
for the full exported surface.
