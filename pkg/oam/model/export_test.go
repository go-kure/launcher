package model

import (
	"time"

	"github.com/go-kure/launcher/pkg/oam"
)

// SupportsType is the match of a trait's spec.supports against the types of its carrier.
var SupportsType = supportsType

// QueryOutputsWith returns sc with the query of a part's outputs replaced, so a test sees which
// parts the Transformer is asked about.
func QueryOutputsWith(sc Scope, q func(*oam.Component, func(oam.NameRequest) (string, bool)) ([]oam.Output, error)) Scope {
	sc.queryOutputs = q
	return sc
}

// FilledMaps is the number of maps the record of sc holds.
func FilledMaps(sc Scope) int {
	if sc.filled == nil {
		return 0
	}
	return len(sc.filled.maps)
}

// ExpandedParts expands c and returns what a document may read (the bound outputs of each entry of
// spec.components) and the ids of the entries whose outputs the build published.
func ExpandedParts(c *Compiled, tr *oam.Transformer, sc Scope) (map[string]map[string]any, map[string]bool, error) {
	exp, err := c.expand(tr, sc, nil, nil)
	if err != nil {
		return nil, nil, err
	}
	published := make(map[string]bool, len(exp.published))
	for id := range exp.published {
		published[id] = true
	}
	return exp.components, published, nil
}

// CheckInputs checks the inputs of a document as a load does, and returns them as the
// engine reads them.
func CheckInputs(inputs map[string]oam.PropertySchema) (map[string]oam.PropertySchema, error) {
	return validateInputs(inputs)
}

// SetBuildClock replaces the time source of the build deadline and returns the undo.
func SetBuildClock(f func() time.Time) func() {
	old := buildClock
	buildClock = f
	return func() { buildClock = old }
}

// SetBuildCostLimit replaces the cost limit of a build and returns the undo.
func SetBuildCostLimit(n int64) func() {
	old := buildCostLimit
	buildCostLimit = n
	return func() { buildCostLimit = old }
}
