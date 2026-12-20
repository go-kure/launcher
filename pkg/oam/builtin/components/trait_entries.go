package components

import (
	corev1 "k8s.io/api/core/v1"

	"github.com/go-kure/launcher/pkg/errors"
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
func ParseEnvEntry(entry map[string]any) (corev1.EnvVar, error) {
	// The component's parser reads `value` as a string or as absent, because its document
	// check has already refused any other type. A trait entry can be merged from a profile
	// rendering, which that check never saw, so a number there would build an empty value.
	if v, ok := entry["value"]; ok && !oam.IsNullValue(v) {
		if _, isString := v.(string); !isString {
			return corev1.EnvVar{}, errors.Errorf("env[0].value must be a string, got %T", v)
		}
	}
	// parseEnv reads a `valueFrom` that is not an object as absent, for the same reason.
	if v, ok := entry["valueFrom"]; ok && !oam.IsNullValue(v) {
		if _, isObject := v.(map[string]any); !isObject {
			return corev1.EnvVar{}, errors.Errorf("env[0].valueFrom must be an object, got %T", v)
		}
	}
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
