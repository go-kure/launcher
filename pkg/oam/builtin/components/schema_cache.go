package components

import (
	"maps"
	"sync"

	"github.com/go-kure/launcher/pkg/oam"
)

// A derived schema is built by reflection over a whole API type, and it is read
// often: at every build of the registry and several times for each component of
// a render. It depends on the kind alone, so it is built once per process and
// every reader gets a copy of it (go-kure/launcher#2069).

// schemaCache holds, by kind, the function that derives the kind's schema once.
var schemaCache sync.Map

// derivedSchema is a copy of the schema derive gives for kind. derive runs once
// per process.
func derivedSchema(kind string, derive func() map[string]oam.PropertySchema) map[string]oam.PropertySchema {
	once, ok := schemaCache.Load(kind)
	if !ok {
		once, _ = schemaCache.LoadOrStore(kind, sync.OnceValue(derive))
	}
	return cloneSchemas(once.(func() map[string]oam.PropertySchema)())
}

// cloneSchemas copies a map of schemas, so that no change to the copy reaches the
// original.
func cloneSchemas(in map[string]oam.PropertySchema) map[string]oam.PropertySchema {
	out := maps.Clone(in)
	for name, s := range out {
		out[name] = s.Clone()
	}
	return out
}
