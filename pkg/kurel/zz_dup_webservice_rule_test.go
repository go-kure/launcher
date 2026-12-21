package kurel

import (
	"github.com/go-kure/launcher/pkg/oam"
)

// webserviceApp is an authored Application holding one webservice component
// "web" with the given properties and traits, in namespace "ns".
func webserviceApp(props map[string]any, traits ...oam.Trait) *oam.Application {
	return &oam.Application{
		APIVersion: oam.SupportedAPIVersion,
		Kind:       "Application",
		Metadata:   oam.Metadata{Name: "app", Namespace: "ns"},
		Spec: oam.ApplicationSpec{Components: []oam.Component{{
			Name: "web", Type: "webservice", Properties: props, Traits: traits,
		}}},
	}
}
