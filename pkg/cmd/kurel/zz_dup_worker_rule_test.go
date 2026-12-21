package kurel

import (
	"github.com/go-kure/launcher/pkg/oam"

	stderrors "errors"
)

// errOriginSeen stops the transform once originProbeRule has recorded what it
// was handed; the tests below only need the lowering round, not the build.
var errOriginSeen = stderrors.New("origin probe: seen")

// originProbeRule is a trait lowering rule that records the component it is
// attached to, as the engine hands it over (LoweringContext.Component).
type originProbeRule struct{ seen *oam.Component }

func (originProbeRule) TraitType() string { return "origin-probe" }

func (r originProbeRule) LowerTrait(_ *oam.Trait, lctx oam.LoweringContext) (oam.LoweringResult, error) {
	*r.seen = *lctx.Component
	return oam.LoweringResult{}, errOriginSeen
}

// workerApp is an authored Application holding one worker component "w" with the
// given properties and traits, in namespace "ns".
func workerApp(props map[string]any, traits ...oam.Trait) *oam.Application {
	return &oam.Application{
		APIVersion: oam.SupportedAPIVersion,
		Kind:       "Application",
		Metadata:   oam.Metadata{Name: "app", Namespace: "ns"},
		Spec: oam.ApplicationSpec{Components: []oam.Component{{
			Name: "w", Type: "worker", Properties: props, Traits: traits,
		}}},
	}
}
