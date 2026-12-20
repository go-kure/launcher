package components

import (
	corev1 "k8s.io/api/core/v1"

	"github.com/go-kure/launcher/pkg/oam"
)

// The env and envFrom traits (pkg/oam/builtin/traits) each carry one entry of the
// component's own `env` or `envFrom` property. They read that entry with the
// component's parser and publish its schema, so the two cannot drift: an entry means
// the same thing on a component and in a trait. This file is the whole of what the
// traits take from here.

// ParseEnvEntry parses one entry of the `env` property: {name, value, valueFrom}, as the
// component's own parser reads it. A refusal names the entry as env[0], the one entry
// the parser was given.
//
// The entry must already have been held to EnvEntrySchema, as a document's is: the parser
// reads a `value` that is not a string and a `valueFrom` that is not an object as absent,
// and drops a key the schema does not declare. A trait gets that check from
// oam.ValidateTraitProperties, which covers a profile rendering merged into the entry.
func ParseEnvEntry(entry map[string]any) (corev1.EnvVar, error) {
	vars, err := parseEnv(map[string]any{"env": []any{entry}})
	if err != nil {
		return corev1.EnvVar{}, err
	}
	return vars[0], nil
}

// ParseEnvFromEntry parses one entry of the `envFrom` property: {prefix, configMapRef,
// secretRef}, exactly one of the two refs, as the component's own parser reads it. A
// refusal names the entry as envFrom[0].
func ParseEnvFromEntry(entry map[string]any) (corev1.EnvFromSource, error) {
	sources, err := parseEnvFrom(map[string]any{"envFrom": []any{entry}})
	if err != nil {
		return corev1.EnvFromSource{}, err
	}
	return sources[0], nil
}

// EnvEntrySchema is the schema of one entry of the `env` property. Each call returns a
// new value.
func EnvEntrySchema() oam.PropertySchema {
	return *schemaEnv(false).Items
}

// EnvFromEntrySchema is the schema of one entry of the `envFrom` property, with the
// group that holds it to one of its two refs. Each call returns a new value.
func EnvFromEntrySchema() oam.PropertySchema {
	return *schemaEnvFrom(false).Items
}
