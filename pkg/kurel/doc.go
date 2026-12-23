// Package kurel is the build that `kurel build` runs, as a library. It takes
// parsed documents, not flags or files, and returns the objects and their YAML.
//
// NewBuiltinTransformer returns an oam.Transformer with every built-in handler
// and lowering rule registered and their type identities declared. Render
// validates an application against a cluster profile, transforms it, and
// encodes the result.
//
// Render is the transitional entry point that the moved tests and the command
// share, and a later Build may replace it.
//
// Load and LoadDocuments read a kurel package: one Package document, in any file
// layout, with its data files, and give it a content digest. The command does
// not use them yet.
//
// The package imports pkg/oam, the built-ins under it and pkg/errors, and never
// pkg/cmd. The end-to-end tests of the library live here: each fixture under
// testdata that holds an app.yaml is an Application document with the output it
// must build to.
package kurel
