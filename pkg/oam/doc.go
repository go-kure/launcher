// Package oam provides the OAM data model, YAML parser, semantic validator, and
// lowering engine for launcher Application documents
// (apiVersion: launcher.gokure.dev/v1alpha1). The lowering engine (lowering.go)
// rewrites the components, traits and policies that only a lowering rule handles into
// base ones, inside a transform; see docs/oam/design-lowering-engine.md for the design
// rationale.
package oam
