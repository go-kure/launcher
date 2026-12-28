package components

import "github.com/go-kure/launcher/pkg/oam"

// CloneSchemas is the copy the schema cache hands out.
var CloneSchemas = cloneSchemas

// The table of nested required fields, the kinds it applies to and the walk
// over a type's fields, for the test of what the schemas publish.
var (
	APIRequired   = apiRequired
	APIUnchecked  = apiUnchecked
	APIDepthKinds = apiDepthKinds
	APIFields     = apiFields
	// The descriptions of a node declared for its fixed set alone.
	ListedValueText  = listedValueText
	ListedValuesText = listedValuesText
	OwnFieldTexts    = ownFieldTexts
	BaseType         = baseType
	EachJSONField    = eachJSONField
)

// IssuerUnsetPaths is the nodes of an issuer below which the schemas drop every
// set.
var IssuerUnsetPaths = issuerUnsetPaths

// CRDRefusesEmpty is the rule the schemas are held to.
var CRDRefusesEmpty = refusedEmpty

// MonitoringServerUnmarked is the fields the server kinds publish without the
// required mark their type has.
var MonitoringServerUnmarked = monitoringServerUnmarked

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
