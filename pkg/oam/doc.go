// Package oam provides the OAM data model, YAML parser, semantic validator, and
// lowering engine for launcher Application documents
// (apiVersion: launcher.gokure.dev/v1alpha1). The lowering engine (lowering.go)
// rewrites what only a lowering rule handles into base Application documents. Inside
// a transform it lowers authored documents, components, traits and policies — see
// docs/oam/design-lowering-engine.md for the design rationale.
package oam
