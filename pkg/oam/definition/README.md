# Component definitions

[![Go Reference](https://pkg.go.dev/badge/github.com/go-kure/launcher/pkg/oam/definition.svg)](https://pkg.go.dev/github.com/go-kure/launcher/pkg/oam/definition)

A `ComponentDefinition` declares a component type for one custom resource kind, with no Go code.
It names the kind it emits and a CustomResourceDefinition file, pinned by SHA-256. `kurel build`
loads the documents of `<app dir>/definitions/` (see the
[kurel CLI reference](https://github.com/go-kure/launcher/blob/main/pkg/cmd/kurel/README.md#component-definitions)); a library caller uses
this package directly.

```go
h, err := definition.Load("definitions/batchjob.yaml") // reads the CRD and checks its digest
if err != nil { /* refused: names the file and the reason */ }
err = definition.Register(transformer, h)              // the type is now authorable
```

`LoadFS(fsys, name)` is `Load` for a definition in a file system, with its CRD read from the same
file system, relative to the definition's directory. It runs every check `Load` runs. It is how the
definitions embedded in the binary load (see [shipped definitions](https://github.com/go-kure/launcher/blob/main/pkg/oam/shipped/README.md)).

A `Handler` does not change after the load, and `PropertySchema` returns a copy, so one handler may
be registered on several transformers and used by them at once.

`Load` refuses a document with a field it does not know, a `crd` path that leaves the definition's
directory (by `..`, an absolute path or a symlink), a digest that differs, a CRD whose `spec.scope` is neither `Namespaced` nor `Cluster`, a CRD that does not define the emitted kind in a served
version, and a schema that is not structural. `Register` refuses a type name the transformer
already holds (the error names the declared type that holds it), and an identity that would take
over a registered type, a handler or a lowering rule: its short name or its qualified name is the
plain name of one, and no declared type claims that name. A name a declared type claims is not
refused here: it resolves to that type, or is reported ambiguous where a document uses it. A declared
type of the same qualified name is another version, which is accepted. It then declares the type's identity, `<kind>.<group>@<version>`, so a model can name it. It uses `Transformer.RegisterAuthoredComponent`, so a document may author the type.

A component of the type takes the resource's `spec` as its properties. The object is checked
against the CRD's schema, unknown fields included, and emitted by the `passthrough` handler,
which applies its own per-object rules. The CRD's `spec.scope` decides whether the object is
namespaced.

The scope reaches the object kind policy too. `Handler.DeclaredKindScope` (`oam.KindScopeDeclarer`)
states the kind the definition emits and the scope its CRD gives it. The transform hands the object kind
check that scope only for a handler marked with `Transformer.MarkScopeTrusted` (`shipped.Load` marks the
definitions launcher ships) or for a kind the policy names in the optional `oam.TrustedScopePolicy`
(`TrustedScopeKinds()`, matched like `AllowedObjectKinds()`). A definition an author supplies, registered
with `Register` alone, is neither: its declaration is ignored, so it cannot relax a policy the author does
not own (go-kure/launcher#1758). Under a policy that does not allow cluster-scoped objects, an object of a
kind that counts passes when the CRD is namespaced and is refused when it is cluster-scoped, whatever
component or trait emits it, an opted-in kind included (go-kure/launcher#1744). A kind no counted
definition describes stays of unknown scope and is refused. This holds for a caller that passes an object
kind policy and loads the definition, a library caller: `kurel build` passes no object kind policy and runs no
object kind check.

## What the check is

The API server's structural schema check, run offline: types, required fields, enums, bounds,
patterns, formats, array items, `additionalProperties`, int-or-string values and
`x-kubernetes-preserve-unknown-fields`. Not done:

- CEL rules (`x-kubernetes-validations`) are not evaluated.
- Defaults are not applied.
- Only the version the document names is read, from a local file or, for `LoadFS`, from the file
  system it is given. Nothing is fetched.
- An explicit `null` on a property is refused, so a CRD's `nullable` is not reachable.
- A CRD whose `spec` is open (`additionalProperties` or `x-kubernetes-preserve-unknown-fields`
  on `spec` itself) is refused: the published properties are the declared ones. Open
  properties further down are accepted.
- A CRD with a field marked `x-kubernetes-embedded-resource` is refused: the API server checks
  that field's apiVersion, kind and metadata apart from the schema, and this loader does not.
- A definition file and a pinned CRD file each hold one YAML document; a second is refused.
- No policy reads the pod settings a resource embeds (go-kure/launcher#1705).
