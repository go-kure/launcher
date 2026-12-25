# pkg/oam/jsonschema

Writes launcher's property schemas, and what launcher holds about each type, as JSON Schema 2020-12, for an
editor, a form or another program to read. It changes nothing about which documents launcher accepts.

```go
import "github.com/go-kure/launcher/pkg/oam/jsonschema"

all, err := jsonschema.Types(transformer) // every type registered on the transformer
expose := all.Traits["expose"]            // by registered key; also all.Components and all.Policies

object, err := jsonschema.Object(properties, exclusive, atLeastOne) // a declared property map and its key groups
property, err := jsonschema.Property(schema)                        // one oam.PropertySchema

shared, err := jsonschema.Share(object) // the same document, equal parts held once
```

`Types` covers the types of `Transformer.TypeCatalog`, so what a program registers (handlers, lowering rules,
definitions, models) comes out with the rest. A type that declares no property schema is an open object; a type
that declares an empty one accepts no property.

The result is `map[string]any` and `[]any` all the way down, new on every call: a caller may add its own facts and
change what it gets.

## Equal parts once

`Types`, `Object` and `Property` write every part out where it stands, so a type that holds the same part many
times, as a kind with several workloads does, has a large schema. `Share` takes a finished document and returns one
that says the same and holds equal parts once, under `$defs`:

```json
{"$defs": {"a": {"description": "…", "type": "string"}},
 "properties": {"a": {"$ref": "#/$defs/a"}, "b": {"$ref": "#/$defs/a"}},
 "type": "object"}
```

What a reader of the result can rely on:

- A reference that `Share` writes is exactly `{"$ref": "#/$defs/<name>"}`: nothing stands beside it, and a name is
  made of letters, digits, `.`, `_` and `-`, so the pointer needs no escaping.
- `Share` writes a `$ref` only as a value of `properties`, as `items` or as `additionalProperties`. What stands
  under `allOf`, `anyOf`, `oneOf`, `not`, `if`, `then` or `else` is written out.
- `Share` writes `$defs` at the root only. A part in it may refer to another; no part refers to itself through them.
- Not every repeat moves: a short part stays written out. A document that sharing would not shorten comes back
  without `$defs`.
- The same document gets the same names on every run. A name may change with the document or with launcher's
  version: do not store one.

What it asks of a caller and a reader:

- Add your own keys before calling `Share`. Two parts are one where their JSON is equal, every key counting, so two
  that differ in a `description` or an `x-` key stay two.
- A reader resolves `$ref` where it reads a field. A JSON pointer into the document as `Types` wrote it may not
  lead anywhere in the shared one.
- `Share` leaves its argument as it was. It refuses a document that already holds `$ref`, `$defs` or
  `$dynamicRef`, or `$id` below its root. It looks at the root and at every schema under `properties`, `items`,
  `additionalProperties`, `allOf`, `anyOf`, `oneOf`, `not`, `if`, `then` and `else`. What stands under any other
  keyword, `patternProperties` for one, is copied as it is, unread.

## The keys

JSON Schema keywords carry types, descriptions, defaults, enums, properties, required keys, items, open and closed
objects, key groups and conditionally required keys (`allOf`). What no keyword states is under an extension key; a
validator ignores those. Each has a constant in the package.

On a type:

| Key | Value |
|---|---|
| `x-launcher-type` | `name`, the qualified type name; `level`, `base` or `composite`, where the type states one |
| `x-launcher-contract` | `family`, `version` and `deprecationMessage` of the handler's contract, each where stated |
| `deprecated` | the standard keyword, `true` where the contract says so |
| `x-launcher-api-kinds` | the API kinds the type's needs state, as sorted `group/version/Kind` strings: `oam.PlatformNeed.Kinds` of each need without a `When`. A built-in trait states every kind it can write outside Kubernetes' own groups, so one use may write fewer. Of the built-ins only traits state any; absent where there is none |

`Transformer.CanFill(traitType, clusterProfileSpec)` says what a profile lacks for a trait. A program that holds only
the schemas asks the same of them: each top-level property with `x-launcher-of` needs a class whose `type` is one of
those kinds, unless it has `x-launcher-of-optional`, and each kind under `x-launcher-api-kinds` needs to be served. A kind is served by an entry of the
profile's `apis` that is its group, its group/version or the kind itself, or by a class whose `type` has the same group
and version (`networking.k8s.io/v1/NetworkPolicy` only by its own entry, and no built-in trait states it).

A gap can be too strict: `monitoring` without rules, on a component with a Service, writes only a `VMServiceScrape`,
yet a profile that lists only that kind gets `VMRule` and `VMPodScrape` as gaps.

Neither answer covers a need that only one use of a type has: the built-in `expose` publishes no kinds, and `CanFill`
answers nothing for it on a profile without the Gateway API. A trait type that states a need with a capability
and no kinds publishes none either, while `CanFill` still asks `apis` for that capability.

On a property:

| Key | `oam.PropertySchema` field |
|---|---|
| `x-launcher-platform-reserved` | `PlatformReserved`: launcher refuses it from a user on a component or a trait, not on a policy. Not written on an `items` schema itself: launcher reserves no list element |
| `x-launcher-gate`, `x-launcher-gated-paths`, `x-launcher-value-gated-paths`, `x-launcher-value-gates` | `Gate`, `GatedPaths`, `ValueGatedPaths`, `ValueGates` |
| `x-launcher-bounded-by` | `BoundedBy` |
| `x-launcher-component-ref` | `ComponentRef`, `true` on a string that names a component of the application: its name, or in a package its id in `spec.components`. A field that names a component carries the mark, and its description says "name of a component" (or "of the component", "of a sibling component") or "a component of the application" |
| `x-launcher-derived`, `x-launcher-derived-kind` | `Derived`, `DerivedKind` |
| `x-launcher-of` | `Of`: the API kinds a `class` property may name a class of. Such a property is written as a `string` whose `enum` is the aliases of those kinds (`oam.ClassSchemaAliases`), unless the schema sets an `enum` of its own, which is then the one written; an `of` it refuses, as one naming a kind with no alias, is an error and no schema is written. A `string` property with `of`, such as the `external-secret` trait's `store`, takes a class by its own name: it is written with `x-launcher-of` and no `enum` of aliases, only one the schema sets itself, and one that does not name exactly one class type is an error (`oam.CheckNamedClassSchema`) |
| `x-launcher-of-optional` | `OfOptional`, on a `string` with `of`: the trait can do without the class. Unwritten on a profile that lists no class of the kind, the property stays out; a written name, and classes with no default, are held as without it |
| `x-launcher-enabled-by-default` | `EnabledByDefault`: the object is a feature that its `enabled` property switches, and the value is the switch while nobody writes it |

Two rules read more than what is written. An exclusive group counts a feature while it is on: written
`enabled: true`, or on by default and not written `enabled: false`. A conditional requirement whose `const` is the key's default holds
while the key is not written, or is written `null`.

A number in `default`, `enum` or a condition's `const` is a `json.Number`, so that it keeps its exact text. A caller
that writes the schema as YAML uses `sigs.k8s.io/yaml`, which goes through JSON and writes a number (an integer
above the `uint64` range loses digits). `gopkg.in/yaml.v3` writes a `json.Number` as a quoted string.

## Where the schema and launcher differ

A schema holds one element of a document as written. Passing it is not passing a build: the handler's own checks,
the environment policy and the version gates come after. The two tables are the known differences between the published
schema and the build, not a complete list; the build decides.

The schema **refuses** what launcher accepts:

| Written | Why |
|---|---|
| `null` at an optional key that has a type or an enum, or under a map key whose value schema has one | launcher treats it as not written |
| a required key, or a feature's `enabled: false` beside another key of its exclusive group, in another letter case, on an open object a handler decodes into an API type | launcher reads it as the declared key; JSON Schema has no case-insensitive names |
| a required key left out that a component's capability default would supply | the schema describes the whole element |
| no key of a required exclusive group, or of an at-least-one group, at the top level of a type | as above |
| on a trait, a key beside an unwritten on-by-default feature of its exclusive group, where a capability switches the feature off | as above |
| `scope`, a string or `null`, on a trait whose closed schema does not declare it | launcher reads it on any trait to pick a capability binding; the `pvc`, `certificate`, `external-secret`, `expose`, `ingress`, `httproute` and `volsync` traits then refuse it when they are built |
| a Go time handed in at a field that takes no string, decoded into an API type and declaring no enum | only authored validation accepts it, and the handler's decode refuses it, as the schema does |

The schema **accepts** what launcher refuses:

| Written | Why |
|---|---|
| a platform-reserved key | the same schema describes the platform's own rendering, which writes it; read `x-launcher-platform-reserved` |
| a property a version gate refuses at build | the refusal comes from the cluster profile, which the schema does not have; read the gate keys |
| an unsigned integer above `math.MaxInt` | launcher cannot hold it; the schema states no bound |
| a wrong value, or a second key of a group, under a key in another letter case on such an object | the schema sees a key the object leaves open |
| a `scope` that is neither a string nor `null`, on a trait that declares no schema | launcher reads `scope` as a string on any trait |
| `ReadWriteMany` in `accessModes` beside a StorageClass `class` alias other than `shared` | launcher refuses the pair; the schema states no rule between the two keys |
