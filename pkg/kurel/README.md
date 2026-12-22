# kurel

[![Go Reference](https://pkg.go.dev/badge/github.com/go-kure/launcher/pkg/kurel.svg)](https://pkg.go.dev/github.com/go-kure/launcher/pkg/kurel)

The build that `kurel build` runs, as a library. It takes parsed documents, not flags or files.
`pkg/cmd/kurel` reads the flags, files and environment, and calls it.

```go
t := kurel.NewBuiltinTransformer()   // every built-in registered, type identities declared
res, err := kurel.Render(t, kurel.RenderInput{
    Application: app,                // parsed with oam.ParseWithExtraTypes
    Profile:     profile,            // parsed with oam.ParseClusterProfile
    ClusterID:   "local",
})
// res.Applications, res.Objects, res.YAML
```

`Render` is the transitional entry point that the moved tests and the command share, and a later `Build`
may replace it.

## What it does

`Render`, in order: sets the capability definitions, strictness and warning handler on the transformer;
evaluates the profile; checks the authored properties against the schema each handler declares
(`ValidateAuthoredPropertiesForTargetWithGates`); transforms; refuses a layout augmenter a handler cannot
honour; generates the applications; checks them for two objects with one identity; warns for forced volumes;
and encodes the objects as YAML. The errors keep the texts `kurel build` prints, which name a
Component Kind, a Trait Kind or a Policy Kind (`docs/terms.md`).

`RenderInput.Warn` receives each warning (nil drops them). The package prints nothing, reads no file and
never exits.

## What it must not do

Import `pkg/cmd`. `TestKurelLibraryImportRule` in `architecture_map_test.go` holds the rule: this package
imports `pkg/oam`, the built-ins under it and `pkg/errors`.

## Tests

The end-to-end tests of the library live here and call `NewBuiltinTransformer` and `Render` (through the
helpers in `build_helpers_test.go`), not the command. `TestFixtures` builds every directory under
`testdata/` that holds an `app.yaml` and compares the output with its `expected.yaml`
(`UPDATE_GOLDEN=1 go test ./pkg/kurel -run TestFixtures` rewrites them). The architecture-rule tests (type
identity, naming, object ownership, the kind lists) sit here too, and so do the tests of the shipped
workload, datastore and s3-access models that build one application document. The tests of flags, files,
exit codes and output destinations stay in `pkg/cmd/kurel`. So do the tests that read a package
directory (a `models/` or `definitions/` directory, an environment, the trait documents, the example
directories): the directory is read by the command today, so they move when the library has an entry
point that loads one.
