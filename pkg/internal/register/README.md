# Document Registration

Package `register` (internal to `pkg`) puts the component types and traits that a set
of documents declares on a transformer. The caller reads the documents and names each;
an error quotes that name. A refusal of one document is a `*DocumentError` with the name,
so a caller that knows where the document stands can word it its own way.

- `Models(t, ships, what, docs)` takes `kind: Model` and `kind: Trait` documents and
  registers each after the documents its components, their traits and its carrier
  traits name (go-kure/launcher#1873). Otherwise the documents keep the order given.
  Documents that name each other in a cycle are refused. A caller that cannot read a
  document sets its `Err`, which `Models` returns when it comes to it.
- `Definitions(t, ships, what, defs, hint)` takes loaded `ComponentDefinition`
  handlers, orders them so that a type name another definition's identity answers to is
  registered first, and gives each hint of a definition to `hint`.

A document that names a type launcher ships (go-kure/launcher#1735) is refused by both.
A name a built-in holds, and one name declared twice, are refused by the registration
of the library. A refusal can leave `t` with the documents before it registered.

The kind of a document is read from its node tree (`go.yaml.in/yaml/v3`), before any decode.
