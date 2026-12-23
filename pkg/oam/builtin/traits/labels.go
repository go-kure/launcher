package traits

import (
	"maps"

	"github.com/go-kure/launcher/pkg/oam"
)

// componentLabels returns the labels a trait's generated objects carry and its
// selectors match on, as a fresh map on every call (see the Conventions section
// of this package's README: no two objects share one label map): set, what the
// trait's Apply read off the trait (oam.Trait.SelectorLabels: the application
// and the component label), else, for a config built by hand, the component
// label of componentName alone under the default domain.
//
// Each value is oam.ComponentLabelValue of a name, never the raw name: a name
// may be up to 253 characters and a label value at most 63
// (go-kure/launcher#572). The component kinds put the same labels on their pods,
// so a trait's selector (the PDB, the NetworkPolicy podSelector) matches the
// pods it targets.
func componentLabels(set map[string]string, componentName string) map[string]string {
	if len(set) == 0 {
		return (&oam.Trait{}).SelectorLabels(componentName)
	}
	return maps.Clone(set)
}
