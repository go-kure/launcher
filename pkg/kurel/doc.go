// Package kurel is the build that `kurel build` runs, as a library. It takes a
// loaded package or parsed documents, not flags or paths, and returns the
// objects and their YAML.
//
// Load and LoadDocuments read a kurel package: one Package document, in any file
// layout, with its data files, and give it a content digest. Build expands and
// builds it, and reports what it decided.
//
// NewBuiltinTransformer returns an oam.Transformer with every built-in handler
// and lowering rule registered and their type identities declared. Render
// validates a parsed application against a cluster profile, transforms it, and
// encodes the result.
//
// The package imports pkg/oam, the built-ins under it and pkg/errors, and never
// pkg/cmd. The end-to-end tests of the library live here: each fixture under
// testdata that holds an app.yaml is an Application document with the output it
// must build to.
package kurel
