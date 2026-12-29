# Patch - Declarative Resource Patching

[![Go Reference](https://pkg.go.dev/badge/github.com/go-kure/launcher/pkg/patch.svg)](https://pkg.go.dev/github.com/go-kure/launcher/pkg/patch)

The `patch` package provides a JSONPath-based system for declaratively modifying Kubernetes resources. It supports both TOML and YAML patch file formats with structure-preserving modifications and variable substitution.

## Scope and Status

`pkg/patch` is a supported, standalone library for callers that want to modify Kubernetes
resources in Go. It is **not** part of `kurel build`, and no other package in this repository
imports it. `kurel` has no patch subcommand (its commands are `build`, `config`, `completion` and
`version`), and no implicit patch step is planned. Unlike a Flux Kustomization patch or a Helm
post-renderer, it does not run in a cluster or in a render pipeline: the caller loads the
resources, applies the patches and writes the result.

### What is validated, and where

The `kurel build` pipeline checks authored input in its own stages, none of which use this
package:

1. A package's expressions are evaluated with the input values, which gives the application.
2. `ValidateAuthoredPropertiesForTargetWithGates` checks the authored properties: the keys, their types,
   required fields and, when the profile names a Kubernetes version, feature gates, with
   the profile's `spec.featureGates` overriding the release default (`ValidateAuthoredPropertiesForTarget`
   is the same call with no overrides). It
   returns the validated copy.
3. `Transform` runs on that copy, then manifest generation and the in-document collision check.

A handler may also declare a `PropertySchema` for an out-of-process validator; see the scope note
in `pkg/oam/property_validate.go`.

`pkg/patch` checks patch syntax in two stages. Loading a TOML file or a list of targeted YAML
entries checks the field segments of each path up to its selector. That check first trims the dots
at the start and at the end of that part, so `containers..[0]` reads as `containers[0]`. A TOML
header also loses repeated dots: `[deployment.myapp.spec..template]` means the same as
`[deployment.myapp.spec.template]`.
After that, an empty segment in that part is refused. A selector is split off the path when the
line is parsed, and so is the path written after a selector in the middle of a path
(`containers[0].resources..cpu`). Both are read when the patch is applied. After a replacement
selector such as `[0]`, that read trims the dots at the start and at the end of the path
(`containers[0]..image.` reaches `image`). After an insertion selector (one that starts with `+` or
`-`, such as `[+0]`), the text is kept as written, so `containers[+0]..image.` inserts a map whose
key is `.image.`. No path check refuses an empty segment after the selector. A key can hold more
than one selector. The first one must be a replacement selector, and each next one selects an item
in the list that the one before it selected: `containers[0].ports[name=http].containerPort` sets the
port of the first container. A selector right after a selector (`ports[0][1]`) is not supported.
Loading also
substitutes variables: a TOML file in its values, a YAML file in its keys and values, a strategic
patch in its payload values. It does not check them, and a reference that no variable defines stays
as written. A path in a flat YAML mapping is parsed at load, but the check of its segments up to
the selector (the trim and the empty-segment refusal above) runs only when the set is built.
Building the set and applying a patch check the target and that part of the path. It does not check
a value against a schema, and it does not run the `kurel build` checks above. Kubernetes admission
is the check that sees the final object.

## Overview

Patches allow you to modify Kubernetes manifests without rewriting them. The system uses JSONPath expressions to target specific fields and applies changes while preserving the original YAML structure (comments, ordering, formatting).

## Patch File Formats

### TOML Format (`.kpatch`)

The header `[kind.name]` names the resource. Each line under it is `path: value`, split at
the first colon, so a value may contain colons (`nginx:1.27`). It is not TOML `key = value`:
a line without a colon is refused.

A value has no type of its own in this format. A value in double quotes is a string, whatever
it holds (`"8080"`, `"true"`), and its escapes are read as in Go (`"a\tb"`). An unquoted value is
a bool when it reads `true` or `false`, in any case, and an integer when the last part of its
path is a known integer field (`replicas`, `port`, `containerPort`, and similar). Any other
unquoted value stays a string. A whole `${values.x}` reference keeps the type of the variable.
The path is the header path plus the key, so a key of only dots (`.: 3` under
`[deployment.app.spec.replicas]`) sets the field the header names and gives the integer 3.

```toml
# Target a resource by kind and name
[deployment.myapp]
spec.replicas: 3
metadata.labels.env: production

# A section after the name maps to the Kubernetes path: "containers" on a
# Deployment is spec.template.spec.containers. A last part of name=value
# selects the list item with that name.
[deployment.myapp.containers.name=myapp]
image: nginx:1.27
resources.requests.cpu: 200m
resources.requests.memory: 256Mi

# A last part that is a number selects the list item by index.
[deployment.myapp.containers.0]
imagePullPolicy: Always
```

### YAML Format

The loader reads a YAML patch file in one of two shapes, chosen by the first node. A file that
holds anything else is refused. It holds one document: the file is read to its end, only empty
and null documents may follow the first, and any other is an error that names its line.

`LoadPatchFile` reads a file as TOML when its first line that is neither blank nor a comment
starts as a header does, with `[`, a kind and a dot (`[deployment.app]`), and holds `]`. The
kind may be a `${…}` variable and holds none of `: { } [ ] " ' # & * ! ? ,`. Every other file
is read as YAML, so `[deployment]` gets the YAML reader's error.

A mapping is a flat list of `path: value` entries. A path whose first part is a resource name
picks that resource (`myapp.spec.replicas`; `kind.name` is not accepted here, because the path is
split at every dot). A path with no resource name applies to the one resource that accepts it.
Loading the file does not check that: `NewPatchableAppSet` and `NewPatchableAppSetWithStructure`
fail when none or several resources accept the path.

```yaml
myapp.spec.replicas: 3
myapp.metadata.labels.env: production
```

A YAML value keeps the type YAML gave it: `8080` is an integer, `"8080"` is a string, and
`"true"` is a string. The loader does not infer a type from the key. A mapping value, or a list
of mappings, is substituted and applied like one in the targeted shape below. A mapping with a
non-string key is substituted in its values like any other mapping. Its keys are not substituted.

A sequence is a list of targeted entries. Each has a `target` (a resource name, `kind.name`, or
`namespace/kind.name`) and a `patch` mapping of paths relative to that resource. A list index is
written `[0]`, as in `containers[0].image`.

```yaml
- target: deployment.myapp
  patch:
    spec.replicas: 3
    spec.template.spec.containers[0].image: nginx:1.27
- target: deployment.myapp
  patch:
    metadata.labels.env: production
```

An entry with `type: strategic` holds a partial resource in `patch` and is merged as described
under Strategic Merge Patch below. Any other `type` is refused.

## Quick Start

Load the patches and the manifests, build the set, and write the patched file. The manifests are
loaded with their layout, so the output keeps comments and key order:

```go
import (
    "os"

    "github.com/go-kure/launcher/pkg/patch"
)

func patchFile() error {
    pf, err := os.Open("patches/customize.kpatch")
    if err != nil {
        return err
    }
    defer pf.Close()
    specs, err := patch.LoadPatchFile(pf) // TOML or YAML, detected
    if err != nil {
        return err
    }

    mf, err := os.Open("base/deployment.yaml")
    if err != nil {
        return err
    }
    defer mf.Close()
    docs, err := patch.LoadResourcesWithStructure(mf)
    if err != nil {
        return err
    }

    set, err := patch.NewPatchableAppSetWithStructure(docs, specs)
    if err != nil {
        return err
    }
    // WriteToFile resolves and applies the patches itself.
    return set.WriteToFile("output.yaml")
}
```

`WriteToFile` needs the layout, so it fails with "no document set available" on a set built by
`NewPatchableAppSet`. To patch objects in memory, resolve and apply each one, then read its
`Base`:

```go
resources, err := patch.LoadResourcesFromMultiYAML(manifests)
if err != nil {
    return err
}
set, err := patch.NewPatchableAppSet(resources, specs)
if err != nil {
    return err
}
resolved, err := set.Resolve()
if err != nil {
    return err
}
for _, r := range resolved {
    if err := r.Apply(); err != nil {
        return err
    }
    // r.Base is the patched *unstructured.Unstructured
}
```

## Key Features

### Variable Substitution

Patches support `${values.<key>}` and `${features.<flag>}` references that resolve against a
`VariableContext`. A reference to a name the context does not hold is left as written, and
with a nil context nothing is substituted.

A value that is one whole reference (`${values.replicas}`) takes the type of the variable: an
`int` stays an `int`, and a string `"3"` stays a string. A reference inside longer text
(`n${values.a}`, or two references) gives a string.

```toml
[deployment.myapp]
spec.replicas: ${values.replicas}

[deployment.myapp.containers.name=myapp]
image: ${values.registry}/${values.image}:${values.tag}
```

```go
varCtx := &patch.VariableContext{
    Values: map[string]any{
        "registry": "docker.io",
        "image":    "myapp",
        "tag":      "v1.0.0",
        "replicas": 3,
    },
    Features: map[string]bool{"debug": true},
}
specs, err := patch.LoadPatchFileWithVariables(file, varCtx)
```

### List Selectors

Target items in a list with the last part of a TOML header:

```toml
# By index
[deployment.myapp.containers.0]
image: updated:latest

# By field value (name selector)
[deployment.myapp.containers.name=myapp]
image: updated:latest
```

A header may also spell the start of a shorthand path. `[deployment.myapp.spec.template.spec.containers.0]` means the same as `[deployment.myapp.containers.0]`, and the spelled part is not repeated. Under a container item, `ports` is the container field, so `[deployment.myapp.containers.0.ports]` does not become the Service `spec.ports`.

To append to a list, end the path with `[-]`. The value is a mapping, so use the YAML form:

```yaml
- target: deployment.myapp
  patch:
    spec.template.spec.containers[-]:
      name: sidecar
      image: envoy:v1.28
```

### Structure Preservation

When using `NewPatchableAppSetWithStructure`, the original YAML document structure is preserved through patching, maintaining comments, key ordering, and formatting. A field or key that a patch deletes is removed from the document, with its comments. A comment behind a scalar value stays, also where the patch sets another scalar; a value that changes its shape (scalar, block collection, flow or empty collection) loses its line comment, as does a key inside a flow mapping (`{…}`). One limit: a line comment on a key whose flow value stands on the next line (`a: # note`, then `{x: y}`) is written behind the next entry. Each write-back loads the merged text again and compares its data with the patched resource. Where they differ, or the text does not load, it writes the patched resource as it stands: the document loads, and all its comments are lost. A timestamp that no patch changes is written back in its authored style: `created: 2026-11-07` stays plain, and an explicit `!!timestamp` tag stays. A timestamp that a patch sets is a string in the resource, so it is written quoted (`created: "2026-12-01"`), also when it has the same text as before. Three limits affect the quoting style only, never a value. A patch that adds, replaces or inserts a list item by index or by key leaves every timestamp in that list quoted. After a delete, items that pair by position (mapping items with no merge key, and lists inside a list) may stay quoted. Where one list holds the same text in two styles, such as `"2026-11-07"` and a plain timestamp, a delete can leave the survivor in the style of the removed item. Pairing the scalar items of a list with their authored items takes time linear in the list length; the package test holds this by counting the authored items the pairing reads, not by timing it.

`LoadResourcesWithStructure` finds the documents with the YAML decoder, so it reads the same resources as `LoadResourcesFromMultiYAML`: a separator line may hold a comment, a tag or the document itself, and a `%YAML` directive belongs to the document after it. Where the text of one document reads differently alone than in the stream, as `yaml.v3` does for some inputs with a U+FEFF, the load fails and names the document. Each `YAMLDocument.Original` is the text of its document, with `CR LF` turned into `LF` (except in a text with two adjacent `CR`) and without its last `LF`, so a block scalar at its end reads one line break short when `Original` is loaded alone. A bare `---` line that ends in `LF` is left out; a separator line that holds more is kept, and so is what stands before the first separator. `Order` counts every document of the stream, empty ones included. An empty document is not loaded, and the write-back does not keep its comments, nor a `%YAML` or `%TAG` directive line. Two inputs load through `LoadResourcesFromMultiYAML` and are refused here: an alias to an anchor of an earlier document, and a UTF-16 stream with more than one document.

### Value Types in Loaded Resources

`LoadResourcesFromMultiYAML` and `LoadResourcesWithStructure` turn the YAML values of a base resource into types that `Unstructured.DeepCopy` accepts, so `PatchableAppSet.Resolve` can copy the resource:

- An unquoted integer becomes `int64`. One from `2^63` to `2^64-1` becomes a `json.Number` with the same digits, because an unstructured object cannot hold a `uint64` (go-kure/launcher#2131).
- A quoted scalar (`"true"`, `"8080"`) keeps its authored string type, in both loaders.
- A plain timestamp keeps its authored text and loads as a string, not as a `time.Time`. An explicit `!!timestamp` tag is treated the same way when the text parses as a time.
- A mapping with a non-string key (`1: a`, `0x10: b`) loads as a string-keyed mapping. The key is its `fmt.Sprint` spelling. A write-back keeps a plain key as authored (`0x10`, `.nan`, `1.0`) and writes no second key for the converted spelling. An alias key (`*k`) is kept as the alias, and a timestamp under it keeps its authored style. The same holds for a key in a list item, at any depth. One exception: when a patch adds a key with the text of an authored key (the string `"0x10"` beside `0x10`), the authored key takes its converted spelling (`16`) and the new key is written quoted, so that the document still loads. A key takes its authored text unless another key of the item holds that text after the other keys took theirs. A tagged key (`!!binary MHgxMA==`, which reads `0x10`) and a plain key (`0x10`, which reads `16`) in one item both keep their authored text. The known limits below name the keys it does not keep.
- Two keys of one mapping that read the same after that conversion are an error: `0x10` and `"16"`, or `0x10` and `16`. Both loaders refuse the document. For `0x10` and `16` the YAML decoder would otherwise merge the two into one entry and drop the first value, so the loaders check the keys before the decode. The loaders decode each key into the key type the YAML decoder gives its mapping, and compare the results. A key and an alias of it read the same in every mapping, the root included. An alias value is followed to its anchored mapping and checked where it is used, so a mapping defined where the decoder never reads it (a merged entry the mapping overrides, a field a patch entry does not declare) is still refused when an alias reads it. An anchor that no alias reads is not read, and its document loads. The keys of a merge source (`<<`) are decoded into the mapping that names it, and a merged entry that the mapping already holds is skipped, as the decoder skips it. The root mapping of a document is read into a string-keyed map, so `0x10` and `16` at the root load as two keys. A write-back pairs a root key by the text the loader reads: a plain key keeps its authored text, and an alias to a tagged key (`!!binary YWJj`) pairs as its decoded text (`abc`). So do the keys of a merge source that a string-keyed mapping names. A `.nan` key keeps its value.
- A patch file is checked the same way when it loads, in the simple form and in the list form, and the file is not used: two keys that decode to one value (`0x10` and `16`) are refused at load. Two keys of different types that read the same only after conversion (`0x10` and `"16"`) load, and are refused when the patch is applied. A `PatchOp` that code builds by hand is refused when the patch is applied, and the resource is not changed.
- A key that is a list or a mapping is an error where the loader reads it and a merge key (`<<`) applies to it: in the mapping that has the `<<`, or in a mapping that the `<<` merges. Every loader of this package returns an error there. Where the YAML decoder cannot hash the key, the error names the line of the key; another error of the decoder about such a key keeps its own text. Write the key as text.

#### Known limits

- A decimal integer from `2^64` on, or from `2^63` on written with a `+`, is a `float64` as the YAML decoder reads it, so a write after a patch can round it.
- A list with no merge key pairs two items by position only when the written list has as many items as the authored one and the two items hold the same data. The data compare as the resource reads them: the float `1.0` equals the int `1`, `.nan` equals `.nan`, and a plain timestamp equals its text. An item that uses a merge entry (`<<`) pairs with nothing, and the write-back does not read the entry. After an add, a delete, a reorder or a change of the item, its keys take the converted spelling (`"16"`), and the document still loads. An item that is paired by position takes no comment, with one exception: where every item of the list holds the data it held, a scalar item keeps its comments. So a change to one scalar item loses the comments of all items of that list. A scalar item in a list inside a list, or beside keyed mappings in one list, keeps no comment. The same holds for items that share one merge-key value, in a list below an item and in a list directly under a field: none of them pairs, and none keeps its authored key text or its comments. A value that repeats in the written list counts the same as one that repeats in the authored list: if a patch adds a second item with the merge-key value of an authored item, neither item takes the authored key text or comments.
- The merge-key value of a list item compares as the resource reads it: an authored `port: 0x50` and the written `port: 80` are one value, and so are `80.0` and `80`. The type is not part of the value, so a quoted `"80"` and a plain `80` read alike. A null or an empty value pairs nothing. Two authored items whose values read alike count as one shared value.
- A patch can add a key with the text of a tagged key (`!!binary`), and the tagged key would then take a spelling that another key of the mapping holds. The write-back then writes the patched resource as it stands. The document loads, and all its comments are lost.
- A patch can move a list item that holds an alias key (`*k`) before the item that declares its anchor (`&k`). The merged text would then not load. A document can also declare one anchor name twice, and a patch that swaps the items that declare it moves an alias to the other declaration, so the text loads to other data. In both cases the write-back writes the patched resource as it stands. The document loads, and all its comments are lost.
- An alias key (`*k`) can read an anchor that sits on a scalar value (`source: &k 0x10`). A write-back keeps that anchor when the value keeps its data, so the merged text loads and the comments stay. The anchored value is written with its converted spelling (`source: &k 16`), as every scalar is. If a patch changes the value, the anchor is dropped, because an alias key that read it would read the new value. The write-back then writes the patched resource as it stands: the document loads, the data is right, and all its comments are lost.
- An anchor on a scalar inside a list (`- &k 0x10`) is not kept. The list paths replace an item whole, so an alias key that reads the anchor finds nothing. The write-back then writes the patched resource as it stands: the document loads, the data is right, and all its comments are lost.
- A patch that sets the key `<<` in a mapping whose authored text has a merge key there cannot keep that merge key: the next load would merge the new value, not keep it as the value of a key `<<`. The write-back then writes the patched resource as it stands, with the key quoted (`"<<"`). The document loads, and all its comments are lost.
- A patch that deletes a key which a merge key (`<<`) brings in cannot keep that merge key, because the next load would bring the key back. The write-back then writes the patched resource as it stands: all comments of the document are lost.
- A key that is not UTF-8 (`!!binary /w==`) cannot stand beside a text key of the same bytes (`/w==`): the patched resource does not load as written, so the apply returns an error and `WriteToFile` writes no file.
- A strategic patch goes through JSON, which cannot carry a string or a key that is not UTF-8, so a resource or a patch that holds one is refused (see [Strategic Merge Patch](#strategic-merge-patch)). A field patch keeps the bytes.

### Strategic Merge Patch

For broad document-level changes, strategic merge patch (SMP) deep-merges a partial YAML document into the target resource. Known Kubernetes kinds merge lists by key (e.g. containers by `name`); unknown kinds fall back to JSON merge patch (RFC 7386). On an unknown kind a nil patch changes nothing, the resource included; on a known kind the resource is normalized as for any patch, as described below. With a patch, both paths read a nil `map[string]any` or `[]any` in the resource or in the patch, through chains of those two types, as an empty one, so only an explicit `null` deletes a field, and a chain nested more than 1000 levels deep, or containing itself, is an error, in the resource as in the patch, which then stays unchanged; any other container type is left to `encoding/json`, so a nil `map[string]string` is `null`. On an unknown kind a nil map in a patch used to delete its field and now keeps it, as it does on a known kind; a patch nested deeper than 1000 levels used to merge there and is now refused, as it is on a known kind. On an unknown kind a nil `[]any` or `map[string]any` in the resource used to come out as `null` and now comes out empty, as on a known kind; a resource nested deeper than 1000 levels is now refused there too.

On a known kind, a field whose Go type holds free-form JSON has no struct to merge by: `apiextensionsv1.JSON`, `runtime.RawExtension`, an interface type such as `any`, or a map with string keys whose values are one of those, for example a Flux `HelmRelease`'s `spec.values` or a VictoriaMetrics `spec.vpa`. Below such a field the patch merges as JSON merge patch (RFC 7386): maps merge key by key, `null` deletes a key, and a list or a scalar replaces the old value. Strategic merge applies everywhere else in the same patch. Such a patch used to be refused with `unable to find api field in struct JSON` as soon as it reached a map or a list the resource already held there. A field's own merge tags still apply to the field itself. Differences from the JSON merge fallback of an unknown kind:

- The directives `$patch` and `$retainKeys` keep their strategic meaning below such a field, as `$patch` already did one level below it, so `values: {$patch: replace, …}` replaces the whole of `values`; the fallback reads them as plain keys. `$setElementOrder/…` and `$deleteFromPrimitiveList/…` act on a list by a merge key or by its items, and a list that is, or holds, free-form JSON has neither, so they are refused there, with the field named. A `$retainKeys` that is not a list of field names is refused on any kind, with its path named. A panic inside apimachinery's merge on an authored patch comes back as an error, and the resource is left as it was.
- A `null` inside a list item follows strategic merge. It is dropped when the key is new or held a scalar, as in the fallback. It is kept where the resource held a list and the patch sets one, which the fallback drops, and dropped where the resource held a map and the patch sets a list, which the fallback keeps.
- `DetectSMPConflicts` compares maps and scalars below such a field. It cannot compare a list there, whose old and new values replace one another, so two patches that set the same list below such a field give an error that names it, as before. The same holds for a list of free-form items that has no merge key (a VictoriaMetrics `VMAlertmanagerConfig`'s `spec.route.routes`): a list with a merge key is compared by it. For that one shape the error is new where the two lists differ in length: a conflict report used to come back from the lengths alone, and the caller now gets an error that names the list, so the resolve with conflict check returns no resolved set. The pair is refused either way, and no pair is passed that was refused before.

A field the Go struct does not describe, and that is not free-form, is refused when the resource and the patch both hold a map or a list at it, and the error names its path, for example `strategic merge has no schema for the field spec.bogus`. As before, an added key, a scalar or a changed type never looks the field up.

On both paths, known kind and JSON merge fallback alike, the merged object holds only the types of a decoded JSON document, so it can be deep-copied. Whole numbers are `int64`, even when written as `80.0` or `8e1`, and keep every digit up to `1e21` (`9007199254740993.0` is `9007199254740993`). Fractions are `float64`, and a whole number from `2^63` up to `1e21`, and a plain integer of any size beyond the `int64` range, is a `json.Number` that keeps its digits. Written with a point or an exponent, a whole number from `1e21` is a `float64`. A number written with a point or an exponent is read for its digits only up to 64 bytes (`maxNumberLiteral`, about twice the longest literal that matters, so that a very long literal costs no more than its length to copy); a longer one stays the `json.Number` it was, with its text unchanged, and is never rounded to a `float64`. A nil `[]any` or `map[string]any` becomes an empty one, at any depth through chains of those two types only, and an explicit `null` stays `null`; a nil map that is the whole document stays nil. Any other container type, and whatever it holds, goes to `encoding/json` as it is, so a nil `[]string` or `map[string]string` is `null`, and so is a nil `[]any` inside an array or a typed slice: patches reach this path decoded from YAML, which yields only `[]any` and `map[string]any`. A value that cannot be serialized to JSON is an error, and the resource is left unchanged. JSON has no `NaN` and no infinity, so a `NaN` or an infinity (`.nan`, `.inf` or `-.inf` in YAML) in the resource or in the patch is refused on both paths. The error names the number and its field path, for example `the resource holds the non-finite number NaN at spec.extra[1].value`. A path joins keys with a dot and writes a list index as `[n]`, and the first number in sorted key order is the one named. The resource is read before the patch, and an input that nests too deeply or contains itself gets that error before any number in it is named. A string or a key that is not UTF-8 (`!!binary /w==`) is refused the same way, because `encoding/json` would write U+FFFD for each such byte and say nothing: `the resource holds a text that is not UTF-8 at data.k`. The path quotes such a key and an empty one. The refusal prints no text of a value; `WriteToFile` still names the resource it failed on. On an unknown kind a number used to come out as a `float64`, which rounded an integer beyond `2^53`; it now has the type a known kind gives it.

```yaml
- target: deployment.my-app
  type: strategic
  patch:
    spec:
      template:
        spec:
          containers:
          - name: main
            resources:
              limits:
                cpu: "500m"
          - name: sidecar
            image: envoy:v1.28
```

```go
// Enable kind-aware merging
lookup, _ := patch.DefaultKindLookup()
patchSet.KindLookup = lookup

// Detect conflicts before applying
resolved, reports, err := patchSet.ResolveWithConflictCheck()
```

SMP patches are applied before field-level patches. See [DESIGN.md](https://github.com/go-kure/launcher/blob/main/pkg/patch/DESIGN.md) for full specification.

## API Reference

### Loading Patches

| Function | Description |
|----------|-------------|
| `LoadPatchFile(r)` | Load with automatic format detection |
| `LoadPatchFileWithVariables(r, ctx)` | Load with variable substitution |
| `LoadTOMLPatchFile(r, ctx)` | Load TOML-format patches |
| `LoadYAMLPatchFile(r, ctx)` | Load YAML-format patches |

### Applying Patches

| Function | Description |
|----------|-------------|
| `NewPatchableAppSet(resources, patches)` | Create patchable set |
| `NewPatchableAppSetWithStructure(docSet, patches)` | Create with structure preservation |
| `ParsePatchLine(path, value)` | Parse a single patch operation |

### Strategic Merge Patch

| Function | Description |
|----------|-------------|
| `ApplyStrategicMergePatch(resource, patch, lookup)` | Apply SMP to a single resource |
| `DefaultKindLookup()` | Create a KindLookup from the built-in scheme |
| `DetectSMPConflicts(patches, lookup, gvk)` | Check pairwise conflicts among patches |
| `ResolveWithConflictCheck()` | Resolve patches with conflict detection |

`DetectSMPConflicts` compares every patch pair exactly once (`O(n²)` in the
number of patches targeting one resource) rather than sampling, so it stays
accurate; a resource's authored patch list is expected to stay small, which is
what keeps the quadratic cost unnoticeable in practice.

## Error Handling

Individual patch *operation* failures (`op.go` — `replace`, `delete`, `insert`, and the other
per-line ops applied to a document) and patch-target resolution failures are returned as
[`*errors.PatchError`](https://pkg.go.dev/github.com/go-kure/launcher/pkg/errors#PatchError)
(`github.com/go-kure/launcher/pkg/errors`), carrying the failed operation, target path, resource
name, and the underlying cause where one exists:

```go
var pe *errors.PatchError
if errors.As(err, &pe) {
    // inspect pe.Operation, pe.Path, pe.ResourceName, pe.Reason
}
```

`errors.As(err, &pe)` also matches failures from `PatchableAppSet.Resolve()`'s target-lookup check
and `ResourceWithPatches.Apply()` (both build on the same `NewPatchError` calls above) even where a
caller in `set.go` wraps them again with `errors.Wrap` or `errors.Wrapf` — the wrap preserves the chain.

Three call paths do not produce a `*errors.PatchError`, so `errors.As(err, &pe)` will not match
them: direct use of `ApplyStrategicMergePatch` (and its `applyJSONMergePatch`/`applyTypedSMP`
helpers in `strategic.go`), `YAMLDocument.ApplyStrategicPatchesToDocument`, and
`YAMLDocument.UpdateDocumentFromResource` (both in `yaml_preserve.go`). They return plain wrapped
errors (`errors.Wrap`/`errors.Wrapf`). So do the resource loaders and the patch file loader when two
keys of one mapping read the same after conversion (`loader.go`, `op.go`; see Value Types in Loaded
Resources). The files of this package build these plain errors with `Wrap`, `Wrapf`, `Errorf` and
`New` from `pkg/errors`; their text is the same as before.

`YAMLDocument.ApplyPatchesToDocument` is not one of them. It applies each field patch with the same
operation code as above and wraps a failure with `%w`. So a failed field patch matches
`errors.As(err, &pe)`, also through `PatchableAppSet.WriteToFile`, whose per-document apply loop
wraps with `%w` too. Two failures carry a `*errors.ValidationError` and no `*errors.PatchError`: an
unknown `Op`, and a bad `Selector` on an array replace (`applyArrayReplace` in `op.go`).

The strategic apply in the `WriteToFile` loop wraps with `%w` as well, so `errors.Is` and
`errors.As` still reach the underlying error. That path never builds a `*errors.PatchError`, so
`errors.As(err, &pe)` finds none. `pkg/patch/patcherror_paths_test.go` pins these paths. Do not
assume every error out of this package is a `*errors.PatchError`. Check the call path.

### A target that matches no resource

A patch target that names no resource in the base resources is a `*patch.TargetNotFoundError`, from
`ResolveTargetKey` and from `NewPatchableAppSet`. `Target` holds the target as written. `Explicit`
is true for the `target` of a field patch, whose message reads "explicit target not found", and false
for a strategic patch's target and for a direct `ResolveTargetKey` lookup, whose message reads "not
found in base resources". Test for it with `errors.As`; the text is for people. A target that is
ambiguous is a plain error, not this type.

```go
var nf *patch.TargetNotFoundError
if errors.As(err, &nf) {
    // inspect nf.Target, nf.Explicit
}
```

`PatchableAppSet.WritePatchedFilesWithOptions` skips a patch file, with a warning, only when the
failure to build its set is this type, whatever wraps it.

## Related Packages

- [pkg/oam](https://pkg.go.dev/github.com/go-kure/launcher/pkg/oam) - the `kurel build` pipeline; independent of this package (see Scope and Status above)
- [pkg/errors](https://pkg.go.dev/github.com/go-kure/launcher/pkg/errors) - structured error types, including `PatchError`
- [kure pkg/io](https://pkg.go.dev/github.com/go-kure/kure/pkg/io) - YAML parsing for patch targets
