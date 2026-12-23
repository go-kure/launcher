package components

import "github.com/go-kure/launcher/pkg/oam"

// CloneSchemas is the copy the schema cache hands out.
var CloneSchemas = cloneSchemas

// APIFieldsCalls counts the derivations of a struct type's fields so far.
func APIFieldsCalls() uint64 { return apiFieldsCalls.Load() }

// UncachedSchema derives the schema of a handler anew, past the cache. The
// second result is false for a handler whose schema is not cached.
func UncachedSchema(handler any) (map[string]oam.PropertySchema, bool) {
	h, ok := handler.(interface {
		schema() map[string]oam.PropertySchema
	})
	if !ok {
		return nil, false
	}
	return h.schema(), true
}
